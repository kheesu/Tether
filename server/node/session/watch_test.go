package session

import (
	"context"
	"fmt"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"connectrpc.com/connect/v2"

	nodev1 "github.com/kheesu/tether/server/gen/tether/node/v1"
	"github.com/kheesu/tether/server/node/driver"
	"github.com/kheesu/tether/server/node/store"
)

type staticWS string

func (w staticWS) Path(string) (string, error) { return string(w), nil }

type fakeClock struct {
	mu  sync.Mutex
	now time.Time
}

func newFakeClock(start time.Time) *fakeClock {
	return &fakeClock{now: start}
}

func (c *fakeClock) Now() time.Time {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.now
}

func (c *fakeClock) Advance(d time.Duration) {
	c.mu.Lock()
	c.now = c.now.Add(d)
	c.mu.Unlock()
}

func openTestMgr(t *testing.T, dbPath string, d *fakeDriver) *Manager {
	t.Helper()
	st, err := store.Open(dbPath)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { st.Close() })
	m, err := NewManager(context.Background(), st, func(*nodev1.Event) {}, staticWS(t.TempDir()), nil, map[string]driver.Driver{"fake": d}, []string{"fake"})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(m.Close)
	m.SetLocalNodeID("local")
	m.SetCLIEnv("/usr/bin/tether-node", "/tmp/node.sock")
	return m
}

func waitIdle(t *testing.T, m *Manager, name string) *nodev1.GetSessionViewResponse {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		s, err := m.Get(name)
		if err != nil {
			t.Fatal(err)
		}
		v, err := s.View(context.Background(), 0)
		if err != nil {
			t.Fatal(err)
		}
		if v.Session.State == nodev1.SessionState_SESSION_STATE_IDLE {
			return v
		}
		time.Sleep(15 * time.Millisecond)
	}
	t.Fatalf("session %s did not become idle", name)
	return nil
}

func waitAttention(t *testing.T, s *Session) {
	t.Helper()
	deadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		v, err := s.View(context.Background(), 0)
		if err == nil && v.Session.Attention {
			return
		}
		time.Sleep(15 * time.Millisecond)
	}
	t.Fatalf("session %s did not raise attention", s.id)
}

func watchNoticeItems(t *testing.T, m *Manager, parentName string) []*nodev1.UserMessage {
	t.Helper()
	ps, err := m.Get(parentName)
	if err != nil {
		t.Fatal(err)
	}
	v, err := ps.View(context.Background(), 0)
	if err != nil {
		t.Fatal(err)
	}
	var out []*nodev1.UserMessage
	for _, it := range v.Items {
		if u := it.GetUser(); u != nil && len(u.WatchCallbacks) > 0 {
			out = append(out, u)
		}
	}
	return out
}

func waitWatchNotices(t *testing.T, m *Manager, parentName string, count int) []*nodev1.UserMessage {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		msgs := watchNoticeItems(t, m, parentName)
		if len(msgs) >= count {
			return msgs
		}
		time.Sleep(15 * time.Millisecond)
	}
	t.Fatalf("parent %s got %d watch notices, want >= %d", parentName, len(watchNoticeItems(t, m, parentName)), count)
	return nil
}

func approvalPrompt(id, title string) driver.Upsert {
	return driver.Upsert{Item: &nodev1.Item{
		Id: id,
		Body: &nodev1.Item_Prompt{Prompt: &nodev1.Prompt{
			Kind:  nodev1.PromptKind_PROMPT_KIND_TOOL_APPROVAL,
			State: nodev1.PromptState_PROMPT_STATE_PENDING,
			Title: title,
			Options: []*nodev1.PromptOption{
				{Id: "allow", Label: "仅允许本次", Kind: nodev1.PromptOptionKind_PROMPT_OPTION_KIND_ALLOW_ONCE},
				{Id: "deny", Label: "拒绝", Kind: nodev1.PromptOptionKind_PROMPT_OPTION_KIND_DENY},
			},
		}},
	}}
}

func TestObservePureFunction(t *testing.T) {
	base := time.Date(2026, 12, 2, 10, 0, 0, 0, time.UTC)

	if obs := observe(nil, 1, stallAfter, base); obs.kind != obsTerminal || obs.outcome != nodev1.WatchOutcome_WATCH_OUTCOME_INTERRUPTED {
		t.Fatalf("deleted child obs = %+v", obs)
	}

	// Idle before armed turn starts -> Quiet.
	if obs := observe(&watchSnapshot{State: nodev1.SessionState_SESSION_STATE_IDLE, TurnSeq: 1}, 2, stallAfter, base); obs.kind != obsQuiet {
		t.Fatalf("pre-turn idle obs = %+v, want Quiet", obs)
	}

	// Terminal takes precedence over pending prompts and stall.
	termSnap := &watchSnapshot{
		State:           nodev1.SessionState_SESSION_STATE_IDLE,
		TurnSeq:         2,
		LastTurnOutcome: nodev1.TurnOutcome_TURN_OUTCOME_COMPLETED,
		PendingPrompts:  []*nodev1.PendingQuestionSummary{{ItemId: "p1", Title: "Approve"}},
		LastProgress:    base.Add(-30 * time.Minute),
	}
	if obs := observe(termSnap, 2, stallAfter, base); obs.kind != obsTerminal || obs.outcome != nodev1.WatchOutcome_WATCH_OUTCOME_COMPLETED {
		t.Fatalf("terminal priority obs = %+v", obs)
	}

	// NeedsInput takes precedence over Stalled.
	askSnap := &watchSnapshot{
		State:          nodev1.SessionState_SESSION_STATE_RUNNING,
		TurnSeq:        1,
		PendingPrompts: []*nodev1.PendingQuestionSummary{{ItemId: "p1", Title: "Run tests"}},
		LastProgress:   base.Add(-20 * time.Minute),
	}
	if obs := observe(askSnap, 1, stallAfter, base); obs.kind != obsNeedsInput || obs.fingerprint != "needs_input:p1" {
		t.Fatalf("needs_input priority obs = %+v", obs)
	}

	// Stalled when running >= 15m without progress; Quiet at 14m59s.
	runSnap := &watchSnapshot{
		State:        nodev1.SessionState_SESSION_STATE_RUNNING,
		TurnSeq:      1,
		LastProgress: base,
	}
	if obs := observe(runSnap, 1, stallAfter, base.Add(14*time.Minute+59*time.Second)); obs.kind != obsQuiet {
		t.Fatalf("before stall threshold obs = %+v, want Quiet", obs)
	}
	stalled := observe(runSnap, 1, stallAfter, base.Add(15*time.Minute))
	if stalled.kind != obsStalled || stalled.outcome != nodev1.WatchOutcome_WATCH_OUTCOME_STALLED || !strings.Contains(stalled.detail, "15 分钟") {
		t.Fatalf("stalled obs = %+v", stalled)
	}
}

func TestWatchCoalescesAndWakesParentWhenIdle(t *testing.T) {
	ctx := context.Background()
	d := &fakeDriver{catalog: testCatalog()}
	m := openTestMgr(t, filepath.Join(t.TempDir(), "state.db"), d)

	// Start parent in a long-running turn so it is busy when children finish.
	parent, err := m.Create(ctx, &nodev1.CreateSessionRequest{Workspace: "workspaces/w1", Agent: "fake", Text: "long"})
	if err != nil {
		t.Fatal(err)
	}
	child1, err := m.Create(ctx, &nodev1.CreateSessionRequest{
		Workspace: "workspaces/w1", Agent: "fake", Title: "Audit auth",
		Parent: &nodev1.SessionParent{NodeId: "local", Session: parent.Name},
		Text:   "long",
	})
	if err != nil {
		t.Fatal(err)
	}
	child2, err := m.Create(ctx, &nodev1.CreateSessionRequest{
		Workspace: "workspaces/w1", Agent: "fake", Title: "Audit db",
		Parent: &nodev1.SessionParent{NodeId: "local", Session: parent.Name},
		Text:   "long",
	})
	if err != nil {
		t.Fatal(err)
	}

	w1, err := m.Watch(ctx, &nodev1.WatchSessionRequest{Session: child1.Name, NotifyNodeId: "local", NotifySession: parent.Name})
	if err != nil || w1.State != nodev1.WatchRegistrationState_WATCH_REGISTRATION_STATE_WATCHING {
		t.Fatalf("watch1 = %+v, err=%v", w1, err)
	}
	w2, err := m.Watch(ctx, &nodev1.WatchSessionRequest{Session: child2.Name, NotifyNodeId: "local", NotifySession: parent.Name})
	if err != nil || w2.State != nodev1.WatchRegistrationState_WATCH_REGISTRATION_STATE_WATCHING {
		t.Fatalf("watch2 = %+v, err=%v", w2, err)
	}

	// Both children finish while parent is still busy.
	d.conn(1).emit(driver.TurnEnded{})
	d.conn(2).emit(driver.TurnEnded{})
	waitIdle(t, m, child1.Name)
	waitIdle(t, m, child2.Name)

	// Now finish parent's turn -> watch callbacks must coalesce into one wakeup turn.
	d.conn(0).emit(driver.TurnEnded{})
	notices := waitWatchNotices(t, m, parent.Name, 1)
	if len(notices[0].WatchCallbacks) != 2 {
		t.Fatalf("callbacks = %+v, want 2 coalesced", notices[0].WatchCallbacks)
	}
	if notices[0].WatchCallbacks[0].Title != "Audit auth" || notices[0].WatchCallbacks[1].Title != "Audit db" {
		t.Fatalf("unexpected callbacks: %+v", notices[0].WatchCallbacks)
	}
}

// Scenario 1 + user note preservation: needs_input -> answer -> completed without re-watching.
func TestWatchPersistsAcrossNeedsInputToCompletion(t *testing.T) {
	ctx := context.Background()
	d := &fakeDriver{catalog: testCatalog()}
	m := openTestMgr(t, filepath.Join(t.TempDir(), "state.db"), d)

	parent, _ := m.Create(ctx, &nodev1.CreateSessionRequest{Workspace: "workspaces/w1", Agent: "fake", Text: "hello"})
	waitIdle(t, m, parent.Name)

	child, _ := m.Create(ctx, &nodev1.CreateSessionRequest{
		Workspace: "workspaces/w1", Agent: "fake", Title: "Refactor auth",
		Parent: &nodev1.SessionParent{NodeId: "local", Session: parent.Name},
		Text:   "long",
	})
	const userNote = "review before merge"
	wres, err := m.Watch(ctx, &nodev1.WatchSessionRequest{
		Session:       child.Name,
		NotifyNodeId:  "local",
		NotifySession: parent.Name,
		Note:          userNote,
	})
	if err != nil || wres.State != nodev1.WatchRegistrationState_WATCH_REGISTRATION_STATE_WATCHING {
		t.Fatalf("Watch = %+v, err=%v", wres, err)
	}

	// Child asks for approval -> parent receives needs_input, watch stays active.
	d.conn(1).emit(approvalPrompt("perm-1", "Run go test"))
	notices := waitWatchNotices(t, m, parent.Name, 1)
	cb1 := notices[0].WatchCallbacks[0]
	if cb1.Outcome != nodev1.WatchOutcome_WATCH_OUTCOME_NEEDS_INPUT {
		t.Fatalf("first callback outcome = %v, want NEEDS_INPUT", cb1.Outcome)
	}
	if cb1.Note != userNote {
		t.Fatalf("first callback note = %q, want %q", cb1.Note, userNote)
	}
	if !strings.Contains(cb1.Detail, "perm-1") || !strings.Contains(cb1.Detail, "Run go test") || !strings.Contains(cb1.Detail, "allow") || !strings.Contains(cb1.Detail, "不需要重新 watch") {
		t.Fatalf("needs_input detail missing expected prompt info: %q", cb1.Detail)
	}
	if !strings.Contains(notices[0].Text, "perm-1") || !strings.Contains(notices[0].Text, "allow") {
		t.Fatalf("formatted notice missing prompt info: %q", notices[0].Text)
	}
	waitIdle(t, m, parent.Name)

	// Watch MUST still exist with delivered fingerprint recorded.
	watches := m.ListWatches(parent.Name)
	if len(watches) != 1 || watches[0].Delivered != "needs_input:perm-1" {
		t.Fatalf("watches after needs_input = %+v", watches)
	}

	// Answer child prompt without re-watching; then child completes.
	cs, _ := m.Get(child.Name)
	if err := cs.Answer(ctx, "perm-1", "allow", "", nil); err != nil {
		t.Fatal(err)
	}
	d.conn(1).emit(driver.TurnEnded{})
	waitIdle(t, m, child.Name)

	notices = waitWatchNotices(t, m, parent.Name, 2)
	cb2 := notices[1].WatchCallbacks[0]
	if cb2.Outcome != nodev1.WatchOutcome_WATCH_OUTCOME_COMPLETED {
		t.Fatalf("second callback outcome = %v, want COMPLETED", cb2.Outcome)
	}
	if cb2.Note != userNote {
		t.Fatalf("second callback note = %q, want %q", cb2.Note, userNote)
	}
	if got := m.ListWatches(parent.Name); len(got) != 0 {
		t.Fatalf("watch should be deleted after terminal delivery, got %+v", got)
	}
}

// Scenario 2: parent is busy while child requests input, gets answered manually,
// and finishes -> parent only gets COMPLETED (never stale needs_input), keeping --note.
func TestWatchBusyParentSkipsStaleNeedsInputAndDeliversCompleted(t *testing.T) {
	ctx := context.Background()
	d := &fakeDriver{catalog: testCatalog()}
	m := openTestMgr(t, filepath.Join(t.TempDir(), "state.db"), d)

	parent, _ := m.Create(ctx, &nodev1.CreateSessionRequest{Workspace: "workspaces/w1", Agent: "fake", Text: "long"})
	child, _ := m.Create(ctx, &nodev1.CreateSessionRequest{
		Workspace: "workspaces/w1", Agent: "fake", Title: "Build API",
		Parent: &nodev1.SessionParent{NodeId: "local", Session: parent.Name},
		Text:   "long",
	})
	const userNote = "keep-me"
	if _, err := m.Watch(ctx, &nodev1.WatchSessionRequest{
		Session: child.Name, NotifyNodeId: "local", NotifySession: parent.Name, Note: userNote,
	}); err != nil {
		t.Fatal(err)
	}

	d.conn(1).emit(approvalPrompt("perm-busy", "Run migrate"))
	cs, _ := m.Get(child.Name)
	waitAttention(t, cs)
	// Give reconciler a chance to try and observe parent busy.
	m.watches.trigger()
	time.Sleep(40 * time.Millisecond)

	// Human approves child prompt and child finishes while parent is STILL busy.
	if err := cs.Answer(ctx, "perm-busy", "allow", "", nil); err != nil {
		t.Fatal(err)
	}
	d.conn(1).emit(driver.TurnEnded{})
	waitIdle(t, m, child.Name)

	// Parent finishes its turn -> must receive ONLY one COMPLETED callback.
	d.conn(0).emit(driver.TurnEnded{})
	notices := waitWatchNotices(t, m, parent.Name, 1)
	waitIdle(t, m, parent.Name)
	time.Sleep(60 * time.Millisecond)
	notices = watchNoticeItems(t, m, parent.Name)
	if len(notices) != 1 || len(notices[0].WatchCallbacks) != 1 {
		t.Fatalf("expected exactly 1 completed notice, got %+v", notices)
	}
	cb := notices[0].WatchCallbacks[0]
	if cb.Outcome != nodev1.WatchOutcome_WATCH_OUTCOME_COMPLETED || cb.Note != userNote {
		t.Fatalf("callback = %+v, want COMPLETED with note %q", cb, userNote)
	}
}

// Scenario 3: prompt resolved elsewhere before delivery -> no stale needs_input, completion delivered later.
func TestWatchResolvedNeedsInputBeforeDeliveryStaysWatching(t *testing.T) {
	ctx := context.Background()
	d := &fakeDriver{catalog: testCatalog()}
	m := openTestMgr(t, filepath.Join(t.TempDir(), "state.db"), d)

	parent, _ := m.Create(ctx, &nodev1.CreateSessionRequest{Workspace: "workspaces/w1", Agent: "fake", Text: "long"})
	child, _ := m.Create(ctx, &nodev1.CreateSessionRequest{
		Workspace: "workspaces/w1", Agent: "fake", Title: "UI redesign",
		Parent: &nodev1.SessionParent{NodeId: "local", Session: parent.Name},
		Text:   "long",
	})
	const userNote = "ui-task"
	if _, err := m.Watch(ctx, &nodev1.WatchSessionRequest{
		Session: child.Name, NotifyNodeId: "local", NotifySession: parent.Name, Note: userNote,
	}); err != nil {
		t.Fatal(err)
	}

	d.conn(1).emit(approvalPrompt("perm-1", "Run npm test"))
	cs, _ := m.Get(child.Name)
	waitAttention(t, cs)
	m.watches.trigger()
	time.Sleep(40 * time.Millisecond)

	// User approves child prompt manually while parent is still running.
	if err := cs.Answer(ctx, "perm-1", "allow", "", nil); err != nil {
		t.Fatal(err)
	}

	// Parent becomes idle: must NOT receive stale needs_input.
	d.conn(0).emit(driver.TurnEnded{})
	waitIdle(t, m, parent.Name)
	m.watches.trigger()
	time.Sleep(80 * time.Millisecond)
	if got := watchNoticeItems(t, m, parent.Name); len(got) != 0 {
		t.Fatalf("parent received stale needs_input callback: %+v", got)
	}
	// UndeliveredSince should have cleared when observation returned to Quiet.
	if ws := m.ListWatches(parent.Name); len(ws) != 1 || ws[0].UndeliveredSince != nil {
		t.Fatalf("expected UndeliveredSince cleared, got %+v", ws)
	}

	// Child later completes -> parent receives COMPLETED with original note intact.
	d.conn(1).emit(driver.TurnEnded{})
	waitIdle(t, m, child.Name)
	notices := waitWatchNotices(t, m, parent.Name, 1)
	cb := notices[0].WatchCallbacks[0]
	if cb.Outcome != nodev1.WatchOutcome_WATCH_OUTCOME_COMPLETED || cb.Note != userNote {
		t.Fatalf("callback = %+v, want COMPLETED with note %q", cb, userNote)
	}
}

// Scenario 4: stall detection with injected clock (no wall-clock timeout while active,
// single stalled notice per stall window, re-notifies after progress resumes).
func TestWatchStalledAndProgressReset(t *testing.T) {
	ctx := context.Background()
	clk := newFakeClock(time.Date(2026, 12, 2, 12, 0, 0, 0, time.UTC))
	d := &fakeDriver{catalog: testCatalog()}
	m := openTestMgr(t, filepath.Join(t.TempDir(), "state.db"), d)
	m.setClock(clk.Now)

	parent, _ := m.Create(ctx, &nodev1.CreateSessionRequest{Workspace: "workspaces/w1", Agent: "fake", Text: "hello"})
	waitIdle(t, m, parent.Name)
	child, _ := m.Create(ctx, &nodev1.CreateSessionRequest{
		Workspace: "workspaces/w1", Agent: "fake", Title: "Long build",
		Parent: &nodev1.SessionParent{NodeId: "local", Session: parent.Name},
		Text:   "long",
	})
	if _, err := m.Watch(ctx, &nodev1.WatchSessionRequest{
		Session: child.Name, NotifyNodeId: "local", NotifySession: parent.Name,
	}); err != nil {
		t.Fatal(err)
	}

	// Steady progress every 10 minutes for 1 hour -> must NEVER notify.
	for i := range 6 {
		clk.Advance(10 * time.Minute)
		d.conn(1).emit(driver.Upsert{Item: &nodev1.Item{
			Id:   fmt.Sprintf("step-%d", i),
			Body: &nodev1.Item_Text{Text: &nodev1.AssistantText{Text: fmt.Sprintf("progress %d", i)}},
		}})
		// Ensure session actor processes the upsert before advancing clock.
		cs, _ := m.Get(child.Name)
		deadline := time.Now().Add(2 * time.Second)
		for time.Now().Before(deadline) {
			v, _ := cs.watchView(ctx)
			if v.LastProgress.Equal(clk.Now()) {
				break
			}
			time.Sleep(10 * time.Millisecond)
		}
		m.watches.trigger()
		time.Sleep(30 * time.Millisecond)
	}
	if got := watchNoticeItems(t, m, parent.Name); len(got) != 0 {
		t.Fatalf("active child triggered unexpected notices over 1h: %+v", got)
	}

	// No progress for 15 minutes -> single STALLED notice, watch remains active.
	clk.Advance(15 * time.Minute)
	m.watches.trigger()
	notices := waitWatchNotices(t, m, parent.Name, 1)
	cb := notices[0].WatchCallbacks[0]
	if cb.Outcome != nodev1.WatchOutcome_WATCH_OUTCOME_STALLED || !strings.Contains(cb.Detail, "15 分钟") {
		t.Fatalf("first stall callback = %+v", cb)
	}
	waitIdle(t, m, parent.Name)
	if len(m.ListWatches(parent.Name)) != 1 {
		t.Fatalf("watch disappeared after stall")
	}

	// Another 10 minutes with no progress -> must NOT spam a second stall.
	clk.Advance(10 * time.Minute)
	m.watches.trigger()
	time.Sleep(50 * time.Millisecond)
	if got := watchNoticeItems(t, m, parent.Name); len(got) != 1 {
		t.Fatalf("expected no duplicate stall notice, got %d", len(got))
	}

	// Child resumes progress, then stalls for 15 minutes again -> second STALLED notice.
	d.conn(1).emit(driver.Upsert{Item: &nodev1.Item{
		Id:   "resumed",
		Body: &nodev1.Item_Text{Text: &nodev1.AssistantText{Text: "alive again"}},
	}})
	cs, _ := m.Get(child.Name)
	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		v, _ := cs.watchView(ctx)
		if v.LastProgress.Equal(clk.Now()) {
			break
		}
		time.Sleep(10 * time.Millisecond)
	}
	clk.Advance(15 * time.Minute)
	m.watches.trigger()
	notices = waitWatchNotices(t, m, parent.Name, 2)
	if notices[1].WatchCallbacks[0].Outcome != nodev1.WatchOutcome_WATCH_OUTCOME_STALLED {
		t.Fatalf("second stall callback = %+v", notices[1].WatchCallbacks[0])
	}
	waitIdle(t, m, parent.Name)

	// Child finishes -> COMPLETED and watch removed.
	d.conn(1).emit(driver.TurnEnded{})
	waitIdle(t, m, child.Name)
	notices = waitWatchNotices(t, m, parent.Name, 3)
	if notices[2].WatchCallbacks[0].Outcome != nodev1.WatchOutcome_WATCH_OUTCOME_COMPLETED {
		t.Fatalf("final callback = %+v", notices[2].WatchCallbacks[0])
	}
	if len(m.ListWatches(parent.Name)) != 0 {
		t.Fatalf("watch not removed after completion")
	}
}

// Scenario 5: node restart interrupts running child (recover() writes TurnEnd{INTERRUPTED})
// and delivers INTERRUPTED to parent; also verifies legacy pending_delivery migration.
func TestWatchNodeRestartDeliversInterrupted(t *testing.T) {
	ctx := context.Background()
	dbPath := filepath.Join(t.TempDir(), "state.db")

	d1 := &fakeDriver{catalog: testCatalog()}
	m1 := openTestMgr(t, dbPath, d1)
	parent, _ := m1.Create(ctx, &nodev1.CreateSessionRequest{Workspace: "workspaces/w1", Agent: "fake", Text: "hello"})
	waitIdle(t, m1, parent.Name)
	child, _ := m1.Create(ctx, &nodev1.CreateSessionRequest{
		Workspace: "workspaces/w1", Agent: "fake", Title: "Interrupted job",
		Parent: &nodev1.SessionParent{NodeId: "local", Session: parent.Name},
		Text:   "long",
	})
	if _, err := m1.Watch(ctx, &nodev1.WatchSessionRequest{
		Session: child.Name, NotifyNodeId: "local", NotifySession: parent.Name,
	}); err != nil {
		t.Fatal(err)
	}
	m1.Close()

	// Reopen manager on the same DB -> recover() closes child turn with INTERRUPTED.
	d2 := &fakeDriver{catalog: testCatalog()}
	m2 := openTestMgr(t, dbPath, d2)

	sum, err := m2.ReadSummary(ctx, &nodev1.ReadSessionSummaryRequest{Session: child.Name, IncludeMessages: true})
	if err != nil {
		t.Fatal(err)
	}
	if len(sum.Turns) != 1 || sum.Turns[0].Outcome != nodev1.TurnOutcome_TURN_OUTCOME_INTERRUPTED {
		t.Fatalf("recovered child summary turns = %+v, want INTERRUPTED", sum.Turns)
	}

	notices := waitWatchNotices(t, m2, parent.Name, 1)
	cb := notices[0].WatchCallbacks[0]
	if cb.Outcome != nodev1.WatchOutcome_WATCH_OUTCOME_INTERRUPTED {
		t.Fatalf("restart callback = %+v, want INTERRUPTED", cb)
	}
	if len(m2.ListWatches(parent.Name)) != 0 {
		t.Fatalf("watch not removed after restart interrupted delivery")
	}

	// Legacy pending_delivery rows stored by older builds must migrate to watching
	// and reconcile cleanly on startup.
	child2, _ := m2.Create(ctx, &nodev1.CreateSessionRequest{Workspace: "workspaces/w1", Agent: "fake", Title: "Legacy", Text: "quick"})
	waitIdle(t, m2, child2.Name)
	legacyWatch := &nodev1.SessionWatch{
		Id:            "legacy-w1",
		Session:       child2.Name,
		NotifyNodeId:  "local",
		NotifySession: parent.Name,
		Status:        "pending_delivery",
		Outcome:       nodev1.WatchOutcome_WATCH_OUTCOME_COMPLETED,
	}
	if err := m2.store.PutWatch(legacyWatch.Id, idOf(child2.Name), legacyWatch); err != nil {
		t.Fatal(err)
	}
	m2.Close()

	d3 := &fakeDriver{catalog: testCatalog()}
	m3 := openTestMgr(t, dbPath, d3)
	notices = waitWatchNotices(t, m3, parent.Name, 2)
	if notices[1].WatchCallbacks[0].Outcome != nodev1.WatchOutcome_WATCH_OUTCOME_COMPLETED {
		t.Fatalf("legacy migrated callback = %+v, want COMPLETED", notices[1].WatchCallbacks[0])
	}
}

// Scenario 6: registering on ALREADY_TERMINAL short-circuits without watch;
// registering on ALREADY_NEEDS_INPUT creates watch with delivered fingerprint so
// current prompt is not duplicated and completion still fires.
func TestWatchShortCircuitsTerminalAndKeepsWatchOnNeedsInput(t *testing.T) {
	ctx := context.Background()
	d := &fakeDriver{catalog: testCatalog()}
	m := openTestMgr(t, filepath.Join(t.TempDir(), "state.db"), d)

	parent, _ := m.Create(ctx, &nodev1.CreateSessionRequest{Workspace: "workspaces/w1", Agent: "fake", Text: "hello"})
	waitIdle(t, m, parent.Name)

	doneChild, _ := m.Create(ctx, &nodev1.CreateSessionRequest{Workspace: "workspaces/w1", Agent: "fake", Text: "quick"})
	waitIdle(t, m, doneChild.Name)

	res, err := m.Watch(ctx, &nodev1.WatchSessionRequest{Session: doneChild.Name, NotifySession: parent.Name})
	if err != nil || res.State != nodev1.WatchRegistrationState_WATCH_REGISTRATION_STATE_ALREADY_TERMINAL || res.WatchId != "" {
		t.Fatalf("already terminal watch = %+v, err=%v", res, err)
	}

	askChild, _ := m.Create(ctx, &nodev1.CreateSessionRequest{Workspace: "workspaces/w1", Agent: "fake", Text: "long"})
	d.conn(2).emit(approvalPrompt("q1", "Pick one"))
	cs, _ := m.Get(askChild.Name)
	waitAttention(t, cs)

	res, err = m.Watch(ctx, &nodev1.WatchSessionRequest{Session: askChild.Name, NotifySession: parent.Name})
	if err != nil || res.State != nodev1.WatchRegistrationState_WATCH_REGISTRATION_STATE_ALREADY_NEEDS_INPUT {
		t.Fatalf("already needs_input watch = %+v, err=%v", res, err)
	}
	if res.WatchId == "" || len(res.PendingQuestions) != 1 || res.PendingQuestions[0].ItemId != "q1" {
		t.Fatalf("unexpected watch response: %+v", res)
	}

	// Must NOT duplicate-notify q1 since caller already received it in WatchSessionResponse.
	m.watches.trigger()
	time.Sleep(60 * time.Millisecond)
	if got := watchNoticeItems(t, m, parent.Name); len(got) != 0 {
		t.Fatalf("unexpected duplicate needs_input notice: %+v", got)
	}

	// Answer q1 and finish -> parent receives COMPLETED without re-watching.
	if err := cs.Answer(ctx, "q1", "allow", "", nil); err != nil {
		t.Fatal(err)
	}
	d.conn(2).emit(driver.TurnEnded{})
	waitIdle(t, m, askChild.Name)
	notices := waitWatchNotices(t, m, parent.Name, 1)
	if notices[0].WatchCallbacks[0].Outcome != nodev1.WatchOutcome_WATCH_OUTCOME_COMPLETED {
		t.Fatalf("completion callback = %+v", notices[0].WatchCallbacks[0])
	}
}

// Scenario 7: queued follow-up on running child waits for queue drain; extending armed_turn on send.
func TestWatchQueuedFollowUpWaitsForDrainAndExtendsArmedTurn(t *testing.T) {
	ctx := context.Background()
	d := &fakeDriver{catalog: testCatalog()}
	m := openTestMgr(t, filepath.Join(t.TempDir(), "state.db"), d)

	parent, _ := m.Create(ctx, &nodev1.CreateSessionRequest{Workspace: "workspaces/w1", Agent: "fake", Text: "hello"})
	waitIdle(t, m, parent.Name)
	child, _ := m.Create(ctx, &nodev1.CreateSessionRequest{
		Workspace: "workspaces/w1", Agent: "fake", Title: "Two-step task",
		Parent: &nodev1.SessionParent{NodeId: "local", Session: parent.Name},
		Text:   "long",
	})
	w1, err := m.Watch(ctx, &nodev1.WatchSessionRequest{
		Session: child.Name, NotifyNodeId: "local", NotifySession: parent.Name, ArmedTurn: 1,
	})
	if err != nil {
		t.Fatal(err)
	}

	// Send follow-up while turn 1 is still running -> queued, returns turn_seq 1.
	cs, _ := m.Get(child.Name)
	seq, err := cs.SendWithMode(ctx, "long", nil, nodev1.SendMode_SEND_MODE_UNSPECIFIED)
	if err != nil || seq != 1 {
		t.Fatalf("queued SendWithMode seq=%d err=%v, want 1", seq, err)
	}
	w2, err := m.Watch(ctx, &nodev1.WatchSessionRequest{
		Session: child.Name, NotifyNodeId: "local", NotifySession: parent.Name, ArmedTurn: seq,
	})
	if err != nil || w2.WatchId != w1.WatchId {
		t.Fatalf("expected watch reuse: w1=%+v w2=%+v err=%v", w1, w2, err)
	}

	// Finish turn 1 -> queue auto-drains turn 2 in the same actor step -> NO premature notice.
	d.conn(1).emit(driver.TurnEnded{})
	deadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		v, _ := cs.watchView(ctx)
		if v.TurnSeq == 2 && v.State == nodev1.SessionState_SESSION_STATE_RUNNING {
			break
		}
		time.Sleep(15 * time.Millisecond)
	}
	m.watches.trigger()
	time.Sleep(60 * time.Millisecond)
	if got := watchNoticeItems(t, m, parent.Name); len(got) != 0 {
		t.Fatalf("premature notification while queued turn 2 is running: %+v", got)
	}

	// Finish turn 2 -> queue drained -> parent receives COMPLETED.
	d.conn(1).emit(driver.TurnEnded{})
	waitIdle(t, m, child.Name)
	notices := waitWatchNotices(t, m, parent.Name, 1)
	if notices[0].WatchCallbacks[0].Outcome != nodev1.WatchOutcome_WATCH_OUTCOME_COMPLETED {
		t.Fatalf("callback = %+v", notices[0].WatchCallbacks[0])
	}
	waitIdle(t, m, parent.Name)

	// Send-then-watch on now-idle child arms turn 3 (fast turn finishes before Watch arrives!).
	seq3, err := cs.SendWithMode(ctx, "quick", nil, nodev1.SendMode_SEND_MODE_UNSPECIFIED)
	if err != nil || seq3 != 3 {
		t.Fatalf("turn 3 seq=%d err=%v", seq3, err)
	}
	waitIdle(t, m, child.Name)
	if _, err := m.Watch(ctx, &nodev1.WatchSessionRequest{
		Session: child.Name, NotifyNodeId: "local", NotifySession: parent.Name, ArmedTurn: seq3,
	}); err != nil {
		t.Fatal(err)
	}
	notices = waitWatchNotices(t, m, parent.Name, 2)
	if notices[1].WatchCallbacks[0].Outcome != nodev1.WatchOutcome_WATCH_OUTCOME_COMPLETED {
		t.Fatalf("fast turn callback = %+v", notices[1].WatchCallbacks[0])
	}
}

// Scenario 8: child deletion notifies parent with INTERRUPTED (surviving store.DeleteSession);
// parent deletion removes watches targeting it.
func TestWatchChildAndParentDeletion(t *testing.T) {
	ctx := context.Background()
	d := &fakeDriver{catalog: testCatalog()}
	m := openTestMgr(t, filepath.Join(t.TempDir(), "state.db"), d)

	parent, _ := m.Create(ctx, &nodev1.CreateSessionRequest{Workspace: "workspaces/w1", Agent: "fake", Text: "long"})
	child, _ := m.Create(ctx, &nodev1.CreateSessionRequest{
		Workspace: "workspaces/w1", Agent: "fake", Title: "Doomed child",
		Parent: &nodev1.SessionParent{NodeId: "local", Session: parent.Name},
		Text:   "long",
	})
	if _, err := m.Watch(ctx, &nodev1.WatchSessionRequest{
		Session: child.Name, NotifyNodeId: "local", NotifySession: parent.Name,
	}); err != nil {
		t.Fatal(err)
	}

	// Delete child while parent is busy: watch MUST remain persisted until delivered.
	if err := m.Delete(ctx, child.Name, false); err != nil {
		t.Fatal(err)
	}
	storedWatches, err := m.store.Watches()
	if err != nil || len(storedWatches) != 1 {
		t.Fatalf("watch should remain persisted after child delete while parent busy, got %+v err=%v", storedWatches, err)
	}

	// Parent finishes its turn -> receives INTERRUPTED ("子会话已被删除").
	d.conn(0).emit(driver.TurnEnded{})
	notices := waitWatchNotices(t, m, parent.Name, 1)
	cb := notices[0].WatchCallbacks[0]
	if cb.Outcome != nodev1.WatchOutcome_WATCH_OUTCOME_INTERRUPTED || !strings.Contains(cb.Detail, "子会话已被删除") {
		t.Fatalf("child delete callback = %+v", cb)
	}
	waitIdle(t, m, parent.Name)

	// Now create another child watched by parent, then delete parent -> watch cleaned up.
	child2, _ := m.Create(ctx, &nodev1.CreateSessionRequest{
		Workspace: "workspaces/w1", Agent: "fake", Title: "Orphan child",
		Parent: &nodev1.SessionParent{NodeId: "local", Session: parent.Name},
		Text:   "long",
	})
	if _, err := m.Watch(ctx, &nodev1.WatchSessionRequest{
		Session: child2.Name, NotifyNodeId: "local", NotifySession: parent.Name,
	}); err != nil {
		t.Fatal(err)
	}
	if err := m.Delete(ctx, parent.Name, false); err != nil {
		t.Fatal(err)
	}
	if got := m.ListWatches(""); len(got) != 0 {
		t.Fatalf("watches targeting deleted parent were not removed: %+v", got)
	}
}

func TestWatchUnwatch(t *testing.T) {
	ctx := context.Background()
	d := &fakeDriver{catalog: testCatalog()}
	m := openTestMgr(t, filepath.Join(t.TempDir(), "state.db"), d)

	parent, _ := m.Create(ctx, &nodev1.CreateSessionRequest{Workspace: "workspaces/w1", Agent: "fake", Text: "hello"})
	waitIdle(t, m, parent.Name)
	child, _ := m.Create(ctx, &nodev1.CreateSessionRequest{Workspace: "workspaces/w1", Agent: "fake", Text: "long"})

	wres, err := m.Watch(ctx, &nodev1.WatchSessionRequest{
		Session: child.Name, NotifyNodeId: "local", NotifySession: parent.Name,
	})
	if err != nil || wres.WatchId == "" {
		t.Fatalf("Watch = %+v err=%v", wres, err)
	}
	ures, err := m.Unwatch(&nodev1.UnwatchSessionRequest{
		Session: child.Name, NotifyNodeId: "local", NotifySession: parent.Name,
	})
	if err != nil || !ures.Removed {
		t.Fatalf("Unwatch = %+v err=%v", ures, err)
	}
	if len(m.ListWatches(parent.Name)) != 0 {
		t.Fatalf("watch still present after Unwatch")
	}

	// Child finishes -> parent must NOT be notified.
	d.conn(1).emit(driver.TurnEnded{})
	waitIdle(t, m, child.Name)
	m.watches.trigger()
	time.Sleep(60 * time.Millisecond)
	if got := watchNoticeItems(t, m, parent.Name); len(got) != 0 {
		t.Fatalf("parent notified after Unwatch: %+v", got)
	}
}

func TestWatchUndeliverableWindowAndUnwatchClearsIt(t *testing.T) {
	ctx := context.Background()
	clk := newFakeClock(time.Date(2026, 12, 2, 12, 0, 0, 0, time.UTC))
	d := &fakeDriver{catalog: testCatalog()}
	m := openTestMgr(t, filepath.Join(t.TempDir(), "state.db"), d)
	m.setClock(clk.Now)

	parent, _ := m.Create(ctx, &nodev1.CreateSessionRequest{Workspace: "workspaces/w1", Agent: "fake", Text: "long"})
	child, _ := m.Create(ctx, &nodev1.CreateSessionRequest{Workspace: "workspaces/w1", Agent: "fake", Text: "long"})
	if _, err := m.Watch(ctx, &nodev1.WatchSessionRequest{
		Session: child.Name, NotifyNodeId: "local", NotifySession: parent.Name,
	}); err != nil {
		t.Fatal(err)
	}

	// Child finishes while parent stays busy -> first attempt records UndeliveredSince.
	d.conn(1).emit(driver.TurnEnded{})
	waitIdle(t, m, child.Name)
	m.watches.trigger()
	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		if ws := m.ListWatches(parent.Name); len(ws) == 1 && ws[0].UndeliveredSince != nil {
			break
		}
		time.Sleep(15 * time.Millisecond)
	}
	if ws := m.ListWatches(parent.Name); len(ws) != 1 || ws[0].UndeliveredSince == nil || ws[0].Status != watchStatusWatching {
		t.Fatalf("expected watching with UndeliveredSince set, got %+v", ws)
	}

	// Exceed 6h delivery window -> marked undeliverable.
	clk.Advance(defaultDeliveryWindow + time.Minute)
	m.watches.trigger()
	deadline = time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		if ws := m.ListWatches(parent.Name); len(ws) == 1 && ws[0].Status == watchStatusUndeliverable {
			break
		}
		time.Sleep(15 * time.Millisecond)
	}
	if ws := m.ListWatches(parent.Name); len(ws) != 1 || ws[0].Status != watchStatusUndeliverable {
		t.Fatalf("expected undeliverable after 6h, got %+v", ws)
	}

	// Unwatch can also clear undeliverable watches.
	ures, err := m.Unwatch(&nodev1.UnwatchSessionRequest{
		Session: child.Name, NotifyNodeId: "local", NotifySession: parent.Name,
	})
	if err != nil || !ures.Removed || len(m.ListWatches(parent.Name)) != 0 {
		t.Fatalf("Unwatch on undeliverable = %+v err=%v remaining=%+v", ures, err, m.ListWatches(parent.Name))
	}
}

func TestHandoffLazyInjectionAndCleanTimeline(t *testing.T) {
	ctx := context.Background()
	d := &fakeDriver{catalog: testCatalog()}
	m := openTestMgr(t, filepath.Join(t.TempDir(), "state.db"), d)

	src, err := m.Create(ctx, &nodev1.CreateSessionRequest{Workspace: "workspaces/w1", Agent: "fake", Text: "build auth"})
	if err != nil {
		t.Fatal(err)
	}
	waitIdle(t, m, src.Name)

	dst, err := m.Handoff(ctx, &nodev1.HandoffSessionRequest{
		SourceSession: src.Name,
		TargetAgent:   "fake",
		TargetModel:   "sonnet",
	})
	if err != nil {
		t.Fatalf("Handoff: %v", err)
	}
	if dst.Handoff == nil || dst.Handoff.SourceSession != src.Name || dst.Handoff.CutoffTurn != 1 {
		t.Fatalf("dst.Handoff = %+v", dst.Handoff)
	}

	ds, _ := m.Get(dst.Name)
	// Slash command must NOT consume the pending handoff context.
	if err := ds.Send(ctx, "/context", nil); err != nil {
		t.Fatal(err)
	}
	waitIdle(t, m, dst.Name)
	d.mu.Lock()
	firstSent := d.conns[1].sent[0].Text
	d.mu.Unlock()
	if strings.Contains(firstSent, "<handoff_context>") {
		t.Fatalf("slash command consumed handoff context: %q", firstSent)
	}

	// First normal message receives <handoff_context> in driver.Input, while UI item stays clean.
	if err := ds.Send(ctx, "continue from here", nil); err != nil {
		t.Fatal(err)
	}
	waitIdle(t, m, dst.Name)
	d.mu.Lock()
	secondSent := d.conns[1].sent[1].Text
	d.mu.Unlock()
	if !strings.Contains(secondSent, "<handoff_context>") || !strings.Contains(secondSent, "continue from here") {
		t.Fatalf("normal message missing handoff context: %q", secondSent)
	}
	view, _ := ds.View(ctx, 0)
	for _, it := range view.Items {
		if u := it.GetUser(); u != nil && strings.Contains(u.Text, "<handoff_context>") {
			t.Fatalf("UI user item leaked raw handoff context: %q", u.Text)
		}
	}
}

func TestSessionAnswerStalePromptCancelsAndReturnsFailedPrecondition(t *testing.T) {
	ctx := context.Background()
	d := &fakeDriver{catalog: testCatalog()}
	m := openTestMgr(t, filepath.Join(t.TempDir(), "state.db"), d)

	created, err := m.Create(ctx, &nodev1.CreateSessionRequest{Workspace: "workspaces/w1", Agent: "fake", Text: "long"})
	if err != nil {
		t.Fatal(err)
	}
	d.conn(0).emit(driver.Upsert{Item: &nodev1.Item{
		Id: "perm-stale",
		Body: &nodev1.Item_Prompt{Prompt: &nodev1.Prompt{
			Kind:  nodev1.PromptKind_PROMPT_KIND_TOOL_APPROVAL,
			State: nodev1.PromptState_PROMPT_STATE_PENDING,
			Title: "Run command",
			Options: []*nodev1.PromptOption{
				{Id: "allow", Label: "仅允许本次", Kind: nodev1.PromptOptionKind_PROMPT_OPTION_KIND_ALLOW_ONCE},
			},
		}},
	}})
	s, _ := m.Get(created.Name)
	waitAttention(t, s)

	d.mu.Lock()
	d.answerErr = fmt.Errorf("prompt perm-stale: %w", driver.ErrPromptNotPending)
	d.mu.Unlock()

	err = s.Answer(ctx, "perm-stale", "allow", "", nil)
	if connect.CodeOf(err) != connect.CodeFailedPrecondition {
		t.Fatalf("Answer err = %v (code %v), want CodeFailedPrecondition", err, connect.CodeOf(err))
	}
	v, _ := s.View(ctx, 0)
	if v.Session.Attention {
		t.Fatal("Attention remained true after stale prompt Answer")
	}
	for _, it := range v.Items {
		if it.Id == "perm-stale" && it.GetPrompt().GetState() != nodev1.PromptState_PROMPT_STATE_CANCELED {
			t.Fatalf("stale prompt state = %v, want CANCELED", it.GetPrompt().GetState())
		}
	}
}
