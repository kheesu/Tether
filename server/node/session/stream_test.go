package session

import (
	"slices"
	"sync"
	"testing"
	"time"

	nodev1 "github.com/kheesu/tether/server/gen/tether/node/v1"
	"github.com/kheesu/tether/server/node/driver"
)

// Text streamed in quick succession goes out as one event per item, before
// whatever happens next, and views agree with the events.
func TestStreamedTextGathers(t *testing.T) {
	d := &fakeDriver{catalog: testCatalog()}
	m, p := startManager(t, openStore(t), d)
	eventually(t, "the probe", func() bool {
		a, _ := m.agent("fake")
		return len(a.Models) > 0
	})
	s, _ := create(t, m, &nodev1.CreateSessionRequest{Text: "long"})
	eventually(t, "running SessionChanged with turn_start_time", func() bool {
		return len(p.matching(func(ev *nodev1.Event) bool {
			sc := ev.GetSession().GetSession()
			return sc != nil && sc.State == nodev1.SessionState_SESSION_STATE_RUNNING && sc.TurnStartTime != nil
		})) > 0
	})
	c := d.conn(0)
	text := func(id string) *nodev1.Item {
		return &nodev1.Item{Id: id, Body: &nodev1.Item_Text{Text: &nodev1.AssistantText{Streaming: true}}}
	}
	c.emit(
		driver.Upsert{Item: text("a")},
		driver.Upsert{Item: text("b")},
		driver.Delta{Item: "a", Text: "one "},
		driver.Delta{Item: "b", Text: "x"},
		driver.Delta{Item: "a", Text: "two "},
		driver.Delta{Item: "a", Text: "three"},
	)
	deltas := func() []*nodev1.ItemDelta {
		var out []*nodev1.ItemDelta
		for _, ev := range p.matching(func(ev *nodev1.Event) bool { return ev.GetDelta() != nil }) {
			out = append(out, ev.GetDelta())
		}
		return out
	}
	eventually(t, "the streamed text", func() bool { return len(deltas()) == 2 })
	got := deltas()
	if got[0].Item != "a" || got[0].Text != "one two three" || got[1].Item != "b" || got[1].Text != "x" || got[1].Rev != got[0].Rev+1 {
		t.Fatalf("deltas %v", got)
	}
	view, err := s.View(t.Context(), 0)
	if err != nil {
		t.Fatal(err)
	}
	if view.Session.Rev != got[1].Rev {
		t.Errorf("view at rev %d, last delta at %d", view.Session.Rev, got[1].Rev)
	}

	// Text still gathering goes out before the next change, not after it.
	c.emit(driver.Delta{Item: "a", Text: "!"}, driver.Upsert{Item: text("c")})
	var order []string
	eventually(t, "the next item", func() bool {
		order = order[:0]
		for _, ev := range p.matching(func(ev *nodev1.Event) bool { return ev.GetDelta() != nil || ev.GetItems() != nil }) {
			switch {
			case ev.GetDelta() != nil:
				order = append(order, "delta "+ev.GetDelta().Text)
			default:
				order = append(order, "item "+ev.GetItems().Upsert[0].Id)
			}
		}
		return len(order) > 0 && order[len(order)-1] == "item c"
	})
	if len(order) < 2 || order[len(order)-2] != "delta !" {
		t.Errorf("events end %v", order)
	}
	view, err = s.View(t.Context(), 0)
	if err != nil {
		t.Fatal(err)
	}
	for _, it := range view.Items {
		if it.Id == "a" && it.GetText().Text != "one two three!" {
			t.Errorf("item a %q", it.GetText().Text)
		}
	}
}

// A view of the last turns starts at the first item of the earliest of them
// and leaves out the later steps of earlier turns.
func TestViewLastTurns(t *testing.T) {
	d := &fakeDriver{catalog: testCatalog()}
	m := newManager(t, d)
	s, _ := create(t, m, &nodev1.CreateSessionRequest{Text: "long"})
	c := d.conn(0)
	has := func(id string) func() bool {
		return func() bool {
			v, _ := s.View(t.Context(), 0)
			return slices.ContainsFunc(v.Items, func(it *nodev1.Item) bool { return it.Id == id })
		}
	}
	edit := func(id, parent, path, diff string) *nodev1.Item {
		return &nodev1.Item{Id: id, ParentToolId: parent, Body: &nodev1.Item_Tool{Tool: &nodev1.ToolCall{Name: "Edit", Detail: &nodev1.ToolCall_FileChanges{
			FileChanges: &nodev1.FileChangesDetail{Changes: []*nodev1.FileChange{{Path: path, UnifiedDiff: diff}}},
		}}}}
	}
	c.emit(
		driver.Upsert{Item: &nodev1.Item{Id: "agent", Body: &nodev1.Item_Tool{Tool: &nodev1.ToolCall{Name: "Agent"}}}},
		driver.Upsert{Item: edit("edit", "", "a.go", "--- a/a.go\n+++ b/a.go\n@@ -1 +1,2 @@\n-x\n+y\n+z\n")},
	)
	eventually(t, "the tool calls", has("edit"))
	if err := s.Interrupt(t.Context()); err != nil {
		t.Fatal(err)
	}
	waitState(t, s, nodev1.SessionState_SESSION_STATE_IDLE)
	for _, text := range []string{"two", "three"} {
		if err := s.Send(t.Context(), text, nil); err != nil {
			t.Fatal(err)
		}
		eventually(t, "turn "+text, func() bool {
			v, _ := s.View(t.Context(), 0)
			return v.Session.State == nodev1.SessionState_SESSION_STATE_IDLE &&
				slices.ContainsFunc(v.Items, func(it *nodev1.Item) bool { return it.GetText().GetText() == "done: "+text })
		})
	}
	c.emit(driver.Upsert{Item: edit("step", "agent", "b.go", "+q\n")})
	eventually(t, "the subagent's step", has("step"))

	full, err := s.View(t.Context(), 0)
	if err != nil {
		t.Fatal(err)
	}
	if turns := ExtractTurns(full.Items); len(turns) != 3 || full.EarlierTurns != 0 {
		t.Fatalf("%d turns, %d earlier", len(turns), full.EarlierTurns)
	}
	tail, err := s.View(t.Context(), 2)
	if err != nil {
		t.Fatal(err)
	}
	if tail.EarlierTurns != 1 {
		t.Errorf("earlier turns %d", tail.EarlierTurns)
	}
	if ch := tail.EarlierChanges; !slices.Equal(ch.GetPaths(), []string{"a.go", "b.go"}) || ch.GetAdditions() != 3 || ch.GetDeletions() != 1 {
		t.Errorf("earlier changes %v", ch)
	}
	second := slices.IndexFunc(full.Items, func(it *nodev1.Item) bool { return it.GetUser().GetText() == "two" })
	var want []string
	for _, it := range full.Items[second:] {
		if it.Id != "step" {
			want = append(want, it.Id)
		}
	}
	var got []string
	for _, it := range tail.Items {
		got = append(got, it.Id)
	}
	if !slices.Equal(got, want) {
		t.Errorf("items %v, want %v", got, want)
	}
	if all, _ := s.View(t.Context(), 5); all.EarlierTurns != 0 || len(all.Items) != len(full.Items) {
		t.Errorf("five of three turns: %d earlier, %d items", all.EarlierTurns, len(all.Items))
	}
}

// A reasoning item that finishes streaming live records its duration from its
// create time; a non-streaming reasoning item keeps duration unset.
func TestReasoningDuration(t *testing.T) {
	d := &fakeDriver{catalog: testCatalog()}
	m := newManager(t, d)
	var mu sync.Mutex
	now := time.Date(2026, 4, 1, 12, 0, 0, 0, time.UTC)
	m.setClock(func() time.Time {
		mu.Lock()
		defer mu.Unlock()
		return now
	})

	s, _ := create(t, m, &nodev1.CreateSessionRequest{Text: "long"})
	c := d.conn(0)
	c.emit(driver.Upsert{Item: &nodev1.Item{
		Id:   "r1",
		Body: &nodev1.Item_Reasoning{Reasoning: &nodev1.Reasoning{Streaming: true}},
	}})
	eventually(t, "streaming reasoning stored", func() bool {
		v, _ := s.View(t.Context(), 0)
		return slices.ContainsFunc(v.Items, func(it *nodev1.Item) bool { return it.Id == "r1" })
	})

	mu.Lock()
	now = now.Add(3 * time.Second)
	mu.Unlock()

	c.emit(
		driver.Upsert{Item: &nodev1.Item{
			Id:   "r1",
			Body: &nodev1.Item_Reasoning{Reasoning: &nodev1.Reasoning{Text: "thought", Streaming: false}},
		}},
		driver.Upsert{Item: &nodev1.Item{
			Id:   "r-replay",
			Body: &nodev1.Item_Reasoning{Reasoning: &nodev1.Reasoning{Text: "replayed", Streaming: false}},
		}},
	)
	eventually(t, "finished reasoning items", func() bool {
		v, _ := s.View(t.Context(), 0)
		return slices.ContainsFunc(v.Items, func(it *nodev1.Item) bool { return it.Id == "r-replay" })
	})

	v, err := s.View(t.Context(), 0)
	if err != nil {
		t.Fatal(err)
	}
	var r1, rReplay *nodev1.Reasoning
	for _, it := range v.Items {
		switch it.Id {
		case "r1":
			r1 = it.GetReasoning()
		case "r-replay":
			rReplay = it.GetReasoning()
		}
	}
	if r1 == nil || r1.Duration == nil || r1.Duration.AsDuration() != 3*time.Second {
		t.Fatalf("r1 reasoning = %v, want duration 3s", r1)
	}
	if rReplay == nil || rReplay.Duration != nil {
		t.Fatalf("r-replay reasoning = %v, want nil duration", rReplay)
	}
}
