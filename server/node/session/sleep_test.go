package session

import (
	"context"
	"slices"
	"testing"
	"time"

	nodev1 "github.com/kheesu/tether/server/gen/tether/node/v1"
	"github.com/kheesu/tether/server/node/driver"
	"github.com/kheesu/tether/server/node/store"
)

// asleep tells whether the session holds no timeline, without waking it.
func asleep(s *Session) (is bool) {
	s.look(context.Background(), func() error {
		is = s.index == nil
		return nil
	})
	return is
}

func texts(t *testing.T, s *Session) []string {
	t.Helper()
	view, err := s.View(t.Context(), 0)
	if err != nil {
		t.Fatal(err)
	}
	var out []string
	for _, it := range view.Items {
		switch {
		case it.GetUser() != nil:
			out = append(out, "user: "+it.GetUser().Text)
		case it.GetText() != nil:
			out = append(out, "text: "+it.GetText().Text)
		}
	}
	return out
}

// TestTimelineSleeps starts a node with a stored session: its timeline stays
// in the store until a view asks for it, and goes back there once the
// session was left alone. Listing and pinning the session do not wake it.
func TestTimelineSleeps(t *testing.T) {
	idle := timelineIdle
	timelineIdle = 50 * time.Millisecond
	t.Cleanup(func() { timelineIdle = idle })

	st := openStore(t)
	first := newManagerOn(t, st)
	s, created := create(t, first, &nodev1.CreateSessionRequest{Text: "hello"})
	waitState(t, s, nodev1.SessionState_SESSION_STATE_IDLE)
	want := texts(t, s)
	if !slices.Equal(want, []string{"user: hello", "text: done: hello"}) {
		t.Fatalf("timeline %q", want)
	}
	// Its agent process is still there to report into the timeline.
	time.Sleep(3 * timelineIdle)
	if asleep(s) {
		t.Error("a session with an agent process sleeps")
	}
	first.Close()

	m := newManagerOn(t, st)
	s, err := m.Get(created.Name)
	if err != nil {
		t.Fatal(err)
	}
	pinned := true
	if !asleep(s) || len(m.List()) != 1 {
		t.Error("the stored session did not start asleep")
	}
	if _, err := s.Update(t.Context(), &nodev1.UpdateSessionRequest{Name: created.Name, Pinned: &pinned}); err != nil || !asleep(s) {
		t.Errorf("pinning woke the session, or failed: %v", err)
	}
	for range 2 {
		if got := texts(t, s); !slices.Equal(got, want) || asleep(s) {
			t.Errorf("woken timeline %q, asleep %v", got, asleep(s))
		}
		eventually(t, "the session to sleep", func() bool { return asleep(s) })
	}
}

// newManagerOn starts a manager on the store whose fake agent has been probed.
func newManagerOn(t *testing.T, st *store.Store) *Manager {
	t.Helper()
	m, _ := startManager(t, st, &fakeDriver{catalog: testCatalog()})
	eventually(t, "the catalog", func() bool {
		a, _ := m.agent("fake")
		return len(a.Models) > 0
	})
	return m
}

// TestStreamedTextIsStored interrupts an agent in the middle of a text: it
// never reports that item whole, and what it streamed is in the store all
// the same once the turn ended.
func TestStreamedTextIsStored(t *testing.T) {
	st := openStore(t)
	d := &fakeDriver{catalog: testCatalog()}
	first, _ := startManager(t, st, d)
	eventually(t, "the catalog", func() bool {
		a, _ := first.agent("fake")
		return len(a.Models) > 0
	})
	s, created := create(t, first, &nodev1.CreateSessionRequest{Text: "long"})
	d.conn(0).emit(
		driver.Upsert{Item: &nodev1.Item{Id: "a", Body: &nodev1.Item_Text{Text: &nodev1.AssistantText{Streaming: true}}}},
		driver.Delta{Item: "a", Text: "half a sen"},
		driver.TurnEnded{},
	)
	waitState(t, s, nodev1.SessionState_SESSION_STATE_IDLE)
	first.Close()

	s, err := newManagerOn(t, st).Get(created.Name)
	if err != nil {
		t.Fatal(err)
	}
	if got := texts(t, s); !slices.Equal(got, []string{"user: long", "text: half a sen"}) {
		t.Errorf("stored timeline %q", got)
	}
}

// TestStreamedTextSurvivesStop stops the node in the middle of a text: what
// the agent streamed until then is in the store.
func TestStreamedTextSurvivesStop(t *testing.T) {
	st := openStore(t)
	d := &fakeDriver{catalog: testCatalog()}
	first, _ := startManager(t, st, d)
	eventually(t, "the catalog", func() bool {
		a, _ := first.agent("fake")
		return len(a.Models) > 0
	})
	s, created := create(t, first, &nodev1.CreateSessionRequest{Text: "long"})
	d.conn(0).emit(
		driver.Upsert{Item: &nodev1.Item{Id: "a", Body: &nodev1.Item_Text{Text: &nodev1.AssistantText{Streaming: true}}}},
		driver.Delta{Item: "a", Text: "half a sen"},
	)
	want := []string{"user: long", "text: half a sen"}
	eventually(t, "the streamed text", func() bool { return slices.Equal(texts(t, s), want) })
	first.Close()

	s, err := newManagerOn(t, st).Get(created.Name)
	if err != nil {
		t.Fatal(err)
	}
	if got := texts(t, s); !slices.Equal(got, want) {
		t.Errorf("stored timeline %q", got)
	}
}

func TestArchiveClosesIdleConn(t *testing.T) {
	d := &fakeDriver{catalog: testCatalog()}
	m := newManager(t, d)

	s, created := create(t, m, &nodev1.CreateSessionRequest{Text: "hello"})
	waitState(t, s, nodev1.SessionState_SESSION_STATE_IDLE)
	conn0 := d.conn(0)
	if asleep(s) {
		t.Fatal("idle session with open conn should be awake")
	}

	yes := true
	updated, err := s.Update(t.Context(), &nodev1.UpdateSessionRequest{Name: created.Name, Archived: &yes})
	if err != nil {
		t.Fatal(err)
	}
	if updated.ArchiveTime == nil {
		t.Fatal("expected archive_time to be set")
	}
	d.mu.Lock()
	closed0 := conn0.closed
	d.mu.Unlock()
	if !closed0 {
		t.Fatal("archiving an idle session did not close its agent conn")
	}
	if !asleep(s) {
		t.Fatal("archiving an idle session did not put its timeline to sleep")
	}

	// Archiving a running session keeps its agent process alive.
	if err := s.Send(t.Context(), "long", nil); err != nil {
		t.Fatal(err)
	}
	waitState(t, s, nodev1.SessionState_SESSION_STATE_RUNNING)
	conn1 := d.conn(1)
	updated, err = s.Update(t.Context(), &nodev1.UpdateSessionRequest{Name: created.Name, Archived: &yes})
	if err != nil {
		t.Fatal(err)
	}
	if updated.ArchiveTime == nil {
		t.Fatal("expected archive_time to be set on running session")
	}
	d.mu.Lock()
	closed1 := conn1.closed
	d.mu.Unlock()
	if closed1 {
		t.Fatal("archiving a running session must not close its agent conn")
	}
	conn1.emit(driver.TurnEnded{})
	waitState(t, s, nodev1.SessionState_SESSION_STATE_IDLE)
}

// TestIdleAgentCloses lets an agent process sit idle past agentIdle: it is
// closed, and the next message starts the agent again. A session in a turn
// keeps its process however long the turn takes.
func TestIdleAgentCloses(t *testing.T) {
	idle := agentIdle
	agentIdle = 50 * time.Millisecond
	t.Cleanup(func() { agentIdle = idle })

	d := &fakeDriver{catalog: testCatalog()}
	m := newManager(t, d)
	s, _ := create(t, m, &nodev1.CreateSessionRequest{Text: "hello"})
	waitState(t, s, nodev1.SessionState_SESSION_STATE_IDLE)
	closed := func(i int) bool {
		c := d.conn(i)
		d.mu.Lock()
		defer d.mu.Unlock()
		return c.closed
	}
	eventually(t, "the idle agent to close", func() bool { return closed(0) && asleep(s) })

	if err := s.Send(t.Context(), "long", nil); err != nil {
		t.Fatal(err)
	}
	if snap := waitState(t, s, nodev1.SessionState_SESSION_STATE_RUNNING); snap.TurnStartTime == nil {
		t.Fatal("expected turn_start_time while running")
	}
	time.Sleep(3 * agentIdle)
	if closed(1) {
		t.Fatal("an agent in a turn was closed")
	}
	d.conn(1).emit(driver.TurnEnded{})
	if snap := waitState(t, s, nodev1.SessionState_SESSION_STATE_IDLE); snap.TurnStartTime != nil {
		t.Fatalf("expected turn_start_time cleared after turn, got %v", snap.TurnStartTime)
	}
	eventually(t, "the agent to close after its turn", func() bool { return closed(1) })
}
