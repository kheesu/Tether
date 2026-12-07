package session

import (
	"context"
	"errors"
	"maps"
	"path/filepath"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"connectrpc.com/connect/v2"
	"google.golang.org/protobuf/proto"

	nodev1 "github.com/kheesu/tether/server/gen/tether/node/v1"
	"github.com/kheesu/tether/server/node/driver"
	"github.com/kheesu/tether/server/node/store"
)

func effortOption() *nodev1.AgentOption {
	return &nodev1.AgentOption{
		Id:           "effort",
		Role:         nodev1.OptionRole_OPTION_ROLE_REASONING,
		Choices:      []*nodev1.OptionChoice{{Id: "low"}, {Id: "high"}, {Id: "max"}},
		DefaultValue: "high",
	}
}

// testCatalog is what the fake agent's Probe reports: opus has effort and
// fast, sonnet only effort, and the agent has a switch of its own.
func testCatalog() *nodev1.Agent {
	return &nodev1.Agent{
		Models: []*nodev1.AgentModel{
			{Id: "opus", Options: []*nodev1.AgentOption{effortOption(), {Id: "fast", DefaultValue: "false"}}},
			{Id: "sonnet", Options: []*nodev1.AgentOption{effortOption()}},
		},
		Modes:        []*nodev1.AgentMode{{Id: "default"}, {Id: "auto"}},
		Options:      []*nodev1.AgentOption{{Id: "web", DefaultValue: "false"}},
		DefaultModel: "opus",
		DefaultMode:  "default",
		SupportsPlan: true,
	}
}

// fakeDriver records what the manager asks of an agent. Its conversations
// end a turn at once unless the message is "long".
type fakeDriver struct {
	catalog *nodev1.Agent
	// gate, when set, holds Probe until it is closed.
	gate   chan struct{}
	probes atomic.Int32

	mu        sync.Mutex
	specs     []driver.Spec
	conns     []*fakeConn
	sendErr   error
	applyErr  error
	answerErr error
	onStart   func()
}

func (d *fakeDriver) Agent(ctx context.Context) *nodev1.Agent {
	return &nodev1.Agent{Id: "fake", Title: "Fake", Version: "1.0"}
}

func (d *fakeDriver) Probe(ctx context.Context) (*nodev1.Agent, error) {
	d.probes.Add(1)
	if d.gate != nil {
		select {
		case <-d.gate:
		case <-ctx.Done():
			return nil, ctx.Err()
		}
	}
	return proto.Clone(d.catalog).(*nodev1.Agent), nil
}

func (d *fakeDriver) Start(ctx context.Context, spec driver.Spec) (driver.Conn, error) {
	d.mu.Lock()
	hook := d.onStart
	d.mu.Unlock()
	if hook != nil {
		hook()
	}
	c := &fakeConn{d: d, events: make(chan driver.Event), done: make(chan struct{})}
	d.mu.Lock()
	defer d.mu.Unlock()
	d.specs = append(d.specs, spec)
	d.conns = append(d.conns, c)
	return c, nil
}

func (d *fakeDriver) Interactive() []string { return nil }

func (d *fakeDriver) conn(i int) *fakeConn {
	d.mu.Lock()
	defer d.mu.Unlock()
	return d.conns[i]
}

func (d *fakeDriver) spec(i int) driver.Spec {
	d.mu.Lock()
	defer d.mu.Unlock()
	return d.specs[i]
}

type recordedAnswer struct {
	itemID string
	option string
	text   string
}

type fakeConn struct {
	d      *fakeDriver
	events chan driver.Event
	done   chan struct{}
	wg     sync.WaitGroup

	// Guarded by d.mu.
	applied []driver.Settings
	sent    []driver.Input
	answers []recordedAnswer
	closed  bool
}

func (c *fakeConn) Events() <-chan driver.Event { return c.events }
func (c *fakeConn) Err() error                  { return nil }

// emit delivers events in order from another goroutine, as a driver does.
func (c *fakeConn) emit(evs ...driver.Event) {
	c.wg.Go(func() {
		for _, ev := range evs {
			select {
			case c.events <- ev:
			case <-c.done:
				return
			}
		}
	})
}

func (c *fakeConn) Send(in driver.Input) error {
	c.d.mu.Lock()
	err := c.d.sendErr
	if err == nil {
		c.sent = append(c.sent, in)
	}
	c.d.mu.Unlock()
	if err != nil {
		return err
	}
	if in.Text == "long" {
		c.emit(driver.Handle{Value: "h1"})
	} else {
		c.emit(
			driver.Handle{Value: "h1"},
			driver.Upsert{Item: &nodev1.Item{Id: "txt-" + time.Now().Format("150405.000000000"), Body: &nodev1.Item_Text{Text: &nodev1.AssistantText{Text: "done: " + in.Text}}}},
			driver.TurnEnded{Usage: driver.Usage{InputTokens: 1, OutputTokens: 2, CostUSD: 0.5}},
		)
	}
	return nil
}

func (c *fakeConn) Interrupt() error {
	c.emit(driver.TurnEnded{Err: errors.New("interrupted")})
	return nil
}

func (c *fakeConn) Answer(prompt *nodev1.Item, option, text string) error {
	c.d.mu.Lock()
	err := c.d.answerErr
	if err == nil {
		c.answers = append(c.answers, recordedAnswer{itemID: prompt.Id, option: option, text: text})
	}
	c.d.mu.Unlock()
	return err
}

func (c *fakeConn) recordedAnswers() []recordedAnswer {
	c.d.mu.Lock()
	defer c.d.mu.Unlock()
	out := make([]recordedAnswer, len(c.answers))
	copy(out, c.answers)
	return out
}

// Apply reports events before it answers, which the session must take
// while Update waits: the model it took, as drivers do, unless it refuses.
func (c *fakeConn) Apply(s driver.Settings) <-chan error {
	c.d.mu.Lock()
	c.applied = append(c.applied, s)
	err := c.d.applyErr
	c.d.mu.Unlock()
	evs := []driver.Event{driver.Context{UsedTokens: 10, WindowTokens: 100}}
	if err == nil {
		evs = append(evs, driver.Selection{Model: s.Model})
	}
	ch := make(chan error, 1)
	c.wg.Go(func() {
		for _, ev := range evs {
			select {
			case c.events <- ev:
			case <-c.done:
			}
		}
		ch <- err
	})
	return ch
}

func (c *fakeConn) Close() error {
	c.d.mu.Lock()
	c.closed = true
	c.d.mu.Unlock()
	close(c.done)
	c.wg.Wait()
	close(c.events)
	return nil
}

func (c *fakeConn) state() ([]driver.Settings, bool) {
	c.d.mu.Lock()
	defer c.d.mu.Unlock()
	return c.applied, c.closed
}

type dirs string

func (d dirs) Path(string) (string, error) { return string(d), nil }

// published collects the manager's events.
type published struct {
	mu     sync.Mutex
	events []*nodev1.Event
}

func (p *published) publish(ev *nodev1.Event) {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.events = append(p.events, proto.Clone(ev).(*nodev1.Event))
}

func (p *published) agents() [][]*nodev1.Agent {
	p.mu.Lock()
	defer p.mu.Unlock()
	var out [][]*nodev1.Agent
	for _, ev := range p.events {
		if a := ev.GetAgents(); a != nil {
			out = append(out, a.Agents)
		}
	}
	return out
}

func eventually(t *testing.T, what string, cond func() bool) {
	t.Helper()
	for deadline := time.Now().Add(5 * time.Second); !cond(); time.Sleep(5 * time.Millisecond) {
		if time.Now().After(deadline) {
			t.Fatalf("timed out waiting for %s", what)
		}
	}
}

func openStore(t *testing.T) *store.Store {
	t.Helper()
	st, err := store.Open(filepath.Join(t.TempDir(), "node.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { st.Close() })
	return st
}

type fakeAttachments map[string]driver.Attachment

func (a fakeAttachments) Resolve(id string) (driver.Attachment, error) {
	att, ok := a[id]
	if !ok {
		return driver.Attachment{}, connect.Errorf(connect.CodeNotFound, "attachment %s not found", id)
	}
	return att, nil
}

func (a fakeAttachments) Remove(id string) error {
	delete(a, id)
	return nil
}

func startManager(t *testing.T, st *store.Store, d *fakeDriver) (*Manager, *published) {
	t.Helper()
	p := new(published)
	m, err := NewManager(t.Context(), st, p.publish, dirs(t.TempDir()), fakeAttachments{}, map[string]driver.Driver{"fake": d}, []string{"fake"})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(m.Close)
	return m, p
}

// newManager starts a manager whose fake agent has been probed.
func newManager(t *testing.T, d *fakeDriver) *Manager {
	t.Helper()
	m, _ := startManager(t, openStore(t), d)
	eventually(t, "the probe", func() bool {
		a, _ := m.agent("fake")
		return len(a.Models) > 0
	})
	return m
}

func create(t *testing.T, m *Manager, req *nodev1.CreateSessionRequest) (*Session, *nodev1.Session) {
	t.Helper()
	req.Workspace, req.Agent = "workspaces/w", "fake"
	data, err := m.Create(t.Context(), req)
	if err != nil {
		t.Fatal(err)
	}
	s, err := m.Get(data.Name)
	if err != nil {
		t.Fatal(err)
	}
	return s, data
}

func waitState(t *testing.T, s *Session, state nodev1.SessionState) *nodev1.Session {
	t.Helper()
	var snap *nodev1.Session
	eventually(t, state.String(), func() bool {
		snap = s.snapshot()
		return snap.State == state
	})
	return snap
}

func TestCreateValidates(t *testing.T) {
	m := newManager(t, &fakeDriver{catalog: testCatalog()})
	for name, req := range map[string]*nodev1.CreateSessionRequest{
		"unknown choice": {Options: map[string]string{"effort": "ultra"}},
		"unknown model":  {Model: "gpt"},
		"unknown mode":   {Mode: "yolo"},
		"unknown option": {Options: map[string]string{"nope": "x"}},
		"not a boolean":  {Options: map[string]string{"fast": "yes"}},
		"other model's":  {Model: "sonnet", Options: map[string]string{"fast": "true"}},
	} {
		req.Workspace, req.Agent = "workspaces/w", "fake"
		if _, err := m.Create(t.Context(), req); connect.CodeOf(err) != connect.CodeInvalidArgument {
			t.Errorf("%s: %v", name, err)
		}
	}

	_, data := create(t, m, &nodev1.CreateSessionRequest{Options: map[string]string{"effort": "max", "web": "true"}, Plan: true})
	if data.Model != "opus" || data.Mode != "default" || !data.Plan || !maps.Equal(data.Options, map[string]string{"effort": "max", "web": "true"}) {
		t.Errorf("created %v", data)
	}

	custom := testCatalog()
	custom.CustomModels, custom.SupportsPlan = true, false
	m = newManager(t, &fakeDriver{catalog: custom})
	_, data = create(t, m, &nodev1.CreateSessionRequest{Model: "gpt", Plan: true})
	if data.Model != "gpt" || data.Plan {
		t.Errorf("custom model without plan: %v", data)
	}
}

func TestModelChangePrunesOptions(t *testing.T) {
	d := &fakeDriver{catalog: testCatalog()}
	m := newManager(t, d)
	s, _ := create(t, m, &nodev1.CreateSessionRequest{Options: map[string]string{"effort": "max", "fast": "true"}})

	sonnet := "sonnet"
	if _, err := s.Update(t.Context(), &nodev1.UpdateSessionRequest{Model: &sonnet, Options: map[string]string{"fast": "true"}}); connect.CodeOf(err) != connect.CodeInvalidArgument {
		t.Errorf("fast for sonnet: %v", err)
	}
	updated, err := s.Update(t.Context(), &nodev1.UpdateSessionRequest{Model: &sonnet})
	if err != nil {
		t.Fatal(err)
	}
	if !maps.Equal(updated.Options, map[string]string{"effort": "max"}) {
		t.Errorf("options after switching to sonnet: %v", updated.Options)
	}

	// The agent starts with every option filled in.
	if err := s.Send(t.Context(), "hi", nil); err != nil {
		t.Fatal(err)
	}
	want := driver.Settings{Model: "sonnet", Mode: "default", Options: map[string]string{"effort": "max", "web": "false"}}
	if got := d.spec(0).Settings; got.Model != want.Model || got.Mode != want.Mode || !maps.Equal(got.Options, want.Options) {
		t.Errorf("started with %+v, want %+v", got, want)
	}
}

// A running agent reports the new model before Update commits; the options
// the model lacks go all the same.
func TestLiveModelChangePrunesOptions(t *testing.T) {
	d := &fakeDriver{catalog: testCatalog()}
	m := newManager(t, d)
	s, _ := create(t, m, &nodev1.CreateSessionRequest{Text: "hi", Options: map[string]string{"effort": "max", "fast": "true"}})
	waitState(t, s, nodev1.SessionState_SESSION_STATE_IDLE)

	sonnet := "sonnet"
	updated, err := s.Update(t.Context(), &nodev1.UpdateSessionRequest{Model: &sonnet})
	if err != nil {
		t.Fatal(err)
	}
	if updated.Model != "sonnet" || !maps.Equal(updated.Options, map[string]string{"effort": "max"}) {
		t.Errorf("after switching to sonnet: %v %v", updated.Model, updated.Options)
	}
	if applied, _ := d.conn(0).state(); !maps.Equal(applied[0].Options, map[string]string{"effort": "max", "web": "false"}) {
		t.Errorf("applied %+v", applied)
	}
}

func TestUpdateWaitsForApply(t *testing.T) {
	d := &fakeDriver{catalog: testCatalog()}
	m := newManager(t, d)
	s, _ := create(t, m, &nodev1.CreateSessionRequest{Text: "hi"})
	waitState(t, s, nodev1.SessionState_SESSION_STATE_IDLE)

	d.mu.Lock()
	d.applyErr = errors.New("refused")
	d.mu.Unlock()
	sonnet := "sonnet"
	if _, err := s.Update(t.Context(), &nodev1.UpdateSessionRequest{Model: &sonnet}); err == nil || err.Error() != "refused" {
		t.Errorf("refused update: %v", err)
	}
	if snap := s.snapshot(); snap.Model != "opus" {
		t.Errorf("model %q after a refused switch", snap.Model)
	}

	d.mu.Lock()
	d.applyErr = driver.ErrRestart
	d.mu.Unlock()
	updated, err := s.Update(t.Context(), &nodev1.UpdateSessionRequest{Options: map[string]string{"effort": "low"}})
	if err != nil {
		t.Fatal(err)
	}
	if updated.Options["effort"] != "low" {
		t.Errorf("options %v", updated.Options)
	}
	applied, closed := d.conn(0).state()
	if closed || len(applied) != 2 || !maps.Equal(applied[1].Options, map[string]string{"effort": "low", "fast": "false", "web": "false"}) {
		t.Errorf("applied %+v, closed %v", applied, closed)
	}

	// Only the title changes: the agent is not asked.
	title := "renamed"
	if _, err := s.Update(t.Context(), &nodev1.UpdateSessionRequest{Title: &title}); err != nil {
		t.Fatal(err)
	}
	if applied, _ := d.conn(0).state(); len(applied) != 2 {
		t.Errorf("a title change applied %+v", applied[2:])
	}

	if err := s.Send(t.Context(), "again", nil); err != nil {
		t.Fatal(err)
	}
	if _, closed := d.conn(0).state(); !closed {
		t.Error("the agent was not restarted")
	}
	if spec := d.spec(1); spec.Resume != "h1" || spec.Settings.Options["effort"] != "low" {
		t.Errorf("restarted with %+v", spec)
	}
}

func TestCreateSendFails(t *testing.T) {
	d := &fakeDriver{catalog: testCatalog(), sendErr: errors.New("broken pipe")}
	m := newManager(t, d)
	data, err := m.Create(t.Context(), &nodev1.CreateSessionRequest{Workspace: "workspaces/w", Agent: "fake", Text: "hi"})
	if err != nil {
		t.Fatal(err)
	}
	if data.State != nodev1.SessionState_SESSION_STATE_FAILED || data.Error != "broken pipe" {
		t.Errorf("session %v", data)
	}
	if len(m.List()) != 1 {
		t.Errorf("sessions %v", m.List())
	}
}

func TestTurnEnd(t *testing.T) {
	d := &fakeDriver{catalog: testCatalog()}
	m := newManager(t, d)
	s, _ := create(t, m, &nodev1.CreateSessionRequest{Text: "hi"})
	snap := waitState(t, s, nodev1.SessionState_SESSION_STATE_IDLE)
	if snap.Context.GetCostUsd() != 0.5 {
		t.Errorf("context %v", snap.Context)
	}

	if err := s.Send(t.Context(), "long", nil); err != nil {
		t.Fatal(err)
	}
	if err := s.Interrupt(t.Context()); err != nil {
		t.Fatal(err)
	}
	waitState(t, s, nodev1.SessionState_SESSION_STATE_IDLE)
	view, err := s.View(t.Context(), 0)
	if err != nil {
		t.Fatal(err)
	}
	var ends []*nodev1.TurnEnd
	for _, it := range view.Items {
		if it.GetNotice() != nil {
			t.Errorf("notice %v", it)
		}
		if end := it.GetTurnEnd(); end != nil {
			ends = append(ends, end)
		}
	}
	if len(ends) != 2 {
		t.Fatalf("turn ends %v", ends)
	}
	if first := ends[0]; first.Outcome != nodev1.TurnOutcome_TURN_OUTCOME_COMPLETED || first.InputTokens != 1 || first.OutputTokens != 2 || first.CostUsd != 0.5 || first.Duration == nil {
		t.Errorf("completed turn %v", first)
	}
	if ends[1].Outcome != nodev1.TurnOutcome_TURN_OUTCOME_INTERRUPTED {
		t.Errorf("interrupted turn %v", ends[1])
	}
}

func TestSelectionAndContext(t *testing.T) {
	d := &fakeDriver{catalog: testCatalog()}
	m := newManager(t, d)
	s, _ := create(t, m, &nodev1.CreateSessionRequest{Text: "long", Plan: true})
	off := false
	d.conn(0).emit(
		driver.Selection{ResolvedModel: "opus-5", Plan: &off, Options: map[string]string{"effort": "low"}},
		driver.Context{UsedTokens: 5, WindowTokens: 50},
	)
	eventually(t, "the selection", func() bool {
		snap := s.snapshot()
		return snap.ResolvedModel == "opus-5" && !snap.Plan && snap.Options["effort"] == "low" && snap.Model == "opus" &&
			snap.Context.GetUsedTokens() == 5 && snap.Context.GetWindowTokens() == 50
	})
}

func TestLearn(t *testing.T) {
	d := &fakeDriver{catalog: testCatalog()}
	st := openStore(t)
	m, p := startManager(t, st, d)
	eventually(t, "the probe", func() bool { return len(p.agents()) == 1 })
	create(t, m, &nodev1.CreateSessionRequest{Text: "long"})

	// opus comes without options and keeps the ones known; modes are unchanged.
	d.conn(0).emit(driver.Catalog{Models: []*nodev1.AgentModel{{Id: "opus"}, {Id: "haiku"}}})
	eventually(t, "the learned catalog", func() bool { return len(p.agents()) == 2 })
	a := p.agents()[1][0]
	if len(a.Models) != 2 || a.Models[1].Id != "haiku" || len(a.Models[0].Options) != 2 || len(a.Modes) != 2 {
		t.Errorf("learned %v", a)
	}
	catalogs, err := st.Catalogs()
	if err != nil || len(catalogs["fake"].Agent.GetModels()) != 2 {
		t.Errorf("stored %v, %v", catalogs, err)
	}

	// What a conversation runs with does not become the default.
	running := effortOption()
	running.DefaultValue = "max"
	d.conn(0).emit(driver.Catalog{
		Models:  []*nodev1.AgentModel{{Id: "opus", Options: []*nodev1.AgentOption{running, {Id: "fast", DefaultValue: "true"}}}},
		Options: []*nodev1.AgentOption{{Id: "web", DefaultValue: "true"}, {Id: "new", DefaultValue: "true"}},
	})
	eventually(t, "the second learned catalog", func() bool { return len(p.agents()) == 3 })
	a = p.agents()[2][0]
	opus := a.Models[0].Options
	if len(a.Models) != 1 || opus[0].DefaultValue != "high" || opus[1].DefaultValue != "false" ||
		a.Options[0].DefaultValue != "false" || a.Options[1].DefaultValue != "true" {
		t.Errorf("learned %v", a)
	}
}

func TestCatalogCache(t *testing.T) {
	st := openStore(t)
	first, p := startManager(t, st, &fakeDriver{catalog: testCatalog()})
	eventually(t, "the probe", func() bool { return len(p.agents()) == 1 })
	first.Close()

	// A second manager answers from the stored catalog, which is fresh.
	next := testCatalog()
	next.Models = []*nodev1.AgentModel{{Id: "haiku"}}
	d := &fakeDriver{catalog: next, gate: make(chan struct{})}
	m, p := startManager(t, st, d)
	a, _ := m.agent("fake")
	if len(a.Models) != 2 || a.CatalogTime == nil || a.Version != "1.0" {
		t.Errorf("cached agent %v", a)
	}

	// A forced refresh answers at once and probes once in the background.
	for range 2 {
		if list := m.RefreshAgents(t.Context(), true); len(list[0].Models) != 2 {
			t.Errorf("refresh %v", list)
		}
	}
	close(d.gate)
	eventually(t, "the new catalog", func() bool { return len(p.agents()) == 1 })
	if got := p.agents()[0][0]; len(got.Models) != 1 || got.Models[0].Id != "haiku" {
		t.Errorf("published %v", got)
	}
	if n := d.probes.Load(); n != 1 {
		t.Errorf("%d probes", n)
	}
}

func TestProbeFails(t *testing.T) {
	d := &fakeDriver{catalog: testCatalog(), gate: make(chan struct{})}
	m, p := startManager(t, openStore(t), d)
	m.Close()
	if got := p.agents(); len(got) != 1 || got[0][0].Warning == "" || len(got[0][0].Models) != 0 {
		t.Errorf("published %v", got)
	}
}

func TestStoredSessions(t *testing.T) {
	st := openStore(t)
	for _, s := range []*nodev1.Session{
		{Name: "sessions/a", Agent: "claude", Model: "opus", Mode: "plan", Title: "a"},
		{Name: "sessions/b", Agent: "fake", Model: "old-alias", Mode: "default", Title: "b"},
		{Name: "sessions/c", Agent: "claude", Mode: "default", Title: "c"},
	} {
		if err := st.PutSession(idOf(s.Name), s, ""); err != nil {
			t.Fatal(err)
		}
	}
	m, _ := startManager(t, st, &fakeDriver{catalog: testCatalog()})
	eventually(t, "the probe", func() bool {
		a, _ := m.agent("fake")
		return len(a.Models) > 0
	})

	a, _ := m.Get("sessions/a")
	if snap := a.snapshot(); snap.Mode != "default" || !snap.Plan {
		t.Errorf("claude plan session %v", snap)
	}
	c, _ := m.Get("sessions/c")
	if snap := c.snapshot(); snap.Model != "default" {
		t.Errorf("claude session without a model %v", snap)
	}
	// A model the catalog no longer has does not stop a rename.
	b, _ := m.Get("sessions/b")
	title := "renamed"
	if _, err := b.Update(t.Context(), &nodev1.UpdateSessionRequest{Title: &title}); err != nil {
		t.Errorf("rename: %v", err)
	}
}

func TestSendExclusiveTurnCanceledCtxNoRace(t *testing.T) {
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()

	d := &fakeDriver{
		catalog: testCatalog(),
		onStart: func() {
			cancel()
			time.Sleep(15 * time.Millisecond)
		},
	}
	m, _ := startManager(t, openStore(t), d)
	eventually(t, "the probe", func() bool {
		a, _ := m.agent("fake")
		return len(a.Models) > 0
	})
	pb, err := m.Create(t.Context(), &nodev1.CreateSessionRequest{
		Agent:     "fake",
		Workspace: "workspaces/w",
	})
	if err != nil {
		t.Fatal(err)
	}
	sess, err := m.Get(pb.Name)
	if err != nil {
		t.Fatal(err)
	}

	seq, err := sess.sendExclusiveTurn(ctx, "hello", nil, false)
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("sendExclusiveTurn err = %v, want context.Canceled", err)
	}
	if seq != 0 {
		t.Fatalf("sendExclusiveTurn seq = %d, want 0 on error", seq)
	}
	// Let the actor finish processing the in-flight Start + beginTurnLocked.
	eventually(t, "turn to settle", func() bool {
		snap, err := sess.Snapshot(t.Context())
		return err == nil && snap.TurnSeq == 1 && snap.State == nodev1.SessionState_SESSION_STATE_IDLE
	})
}
