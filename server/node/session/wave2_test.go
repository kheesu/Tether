package session

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	nodev1 "github.com/1molchuan/trizano/server/gen/trizano/node/v1"
	"github.com/1molchuan/trizano/server/node/driver"
	"github.com/1molchuan/trizano/server/node/store"
)

type steerFakeConn struct {
	mu          sync.Mutex
	events      chan driver.Event
	sent        []string
	steered     []string
	interrupted int
	rolledBack  int
	forkID      string
	nativeSteer bool
	closeOnce   sync.Once
}

func newSteerFakeConn(nativeSteer bool) *steerFakeConn {
	return &steerFakeConn{
		events:      make(chan driver.Event, 32),
		nativeSteer: nativeSteer,
	}
}

func (c *steerFakeConn) Events() <-chan driver.Event { return c.events }
func (c *steerFakeConn) Err() error                  { return nil }
func (c *steerFakeConn) Send(in driver.Input) error {
	c.mu.Lock()
	c.sent = append(c.sent, in.Text)
	c.mu.Unlock()
	return nil
}
func (c *steerFakeConn) Interrupt() error {
	c.mu.Lock()
	c.interrupted++
	c.mu.Unlock()
	c.events <- driver.TurnEnded{}
	return nil
}
func (c *steerFakeConn) Answer(*nodev1.Item, string, string) error { return nil }
func (c *steerFakeConn) Apply(driver.Settings) <-chan error {
	ch := make(chan error, 1)
	ch <- nil
	return ch
}
func (c *steerFakeConn) Close() error {
	c.closeOnce.Do(func() { close(c.events) })
	return nil
}

// steerCapableConn wraps steerFakeConn and implements driver.Steerer/Forker/Rollbacker.
type steerCapableConn struct{ *steerFakeConn }

func (c *steerCapableConn) Steer(in driver.Input) error {
	c.mu.Lock()
	c.steered = append(c.steered, in.Text)
	c.mu.Unlock()
	return nil
}
func (c *steerCapableConn) Fork(context.Context) (string, error) {
	return c.forkID, nil
}
func (c *steerCapableConn) Rollback(_ context.Context, n int) error {
	c.mu.Lock()
	c.rolledBack += n
	c.mu.Unlock()
	return nil
}

type steerFakeDriver struct {
	id          string
	nativeSteer bool
	mu          sync.Mutex
	conns       []*steerFakeConn
}

func (d *steerFakeDriver) Agent(context.Context) *nodev1.Agent {
	return &nodev1.Agent{Id: d.id, Title: d.id, Version: "1.0"}
}
func (d *steerFakeDriver) Probe(context.Context) (*nodev1.Agent, error) {
	return d.Agent(context.Background()), nil
}
func (d *steerFakeDriver) Interactive() []string { return []string{d.id} }
func (d *steerFakeDriver) Start(context.Context, driver.Spec) (driver.Conn, error) {
	fc := newSteerFakeConn(d.nativeSteer)
	fc.forkID = "forked-native-1"
	d.mu.Lock()
	d.conns = append(d.conns, fc)
	d.mu.Unlock()
	if d.nativeSteer {
		return &steerCapableConn{fc}, nil
	}
	return fc, nil
}

type wave2WS string

func (w wave2WS) Path(string) (string, error) { return string(w), nil }

func openWave2Mgr(t *testing.T, drv *steerFakeDriver) (*Manager, string) {
	t.Helper()
	dir := t.TempDir()
	st, err := store.Open(filepath.Join(dir, "node.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { st.Close() })
	wsDir := filepath.Join(dir, "ws")
	if err := os.MkdirAll(wsDir, 0o755); err != nil {
		t.Fatal(err)
	}
	mgr, err := NewManager(t.Context(), st, func(*nodev1.Event) {}, wave2WS(wsDir), nil, map[string]driver.Driver{drv.id: drv}, []string{drv.id})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(mgr.Close)
	return mgr, wsDir
}

func waitUntil(t *testing.T, fn func() bool) {
	t.Helper()
	deadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		if fn() {
			return
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatal("condition not met before timeout")
}

func TestServerQueueAndTwoLevelSteering(t *testing.T) {
	t.Run("queue auto-drains on turn completion and supports edit/delete", func(t *testing.T) {
		drv := &steerFakeDriver{id: "codex", nativeSteer: true}
		mgr, _ := openWave2Mgr(t, drv)
		created, err := mgr.Create(t.Context(), &nodev1.CreateSessionRequest{
			Workspace: "workspaces/w",
			Agent:     "codex",
			Text:      "turn 1",
		})
		if err != nil {
			t.Fatal(err)
		}
		sess, err := mgr.Get(created.Name)
		if err != nil {
			t.Fatal(err)
		}
		// Queue two follow-up messages while turn 1 is running.
		if _, err := sess.SendWithMode(t.Context(), "queued one", nil, nodev1.SendMode_SEND_MODE_QUEUE); err != nil {
			t.Fatal(err)
		}
		if _, err := sess.SendWithMode(t.Context(), "queued two", nil, nodev1.SendMode_SEND_MODE_QUEUE); err != nil {
			t.Fatal(err)
		}
		snap := sess.snapshot()
		if len(snap.QueuedMessages) != 2 {
			t.Fatalf("queued = %d, want 2", len(snap.QueuedMessages))
		}
		edited := "queued one edited"
		if _, err := sess.UpdateQueued(t.Context(), snap.QueuedMessages[0].Id, &edited, nodev1.SendMode_SEND_MODE_UNSPECIFIED); err != nil {
			t.Fatal(err)
		}
		if _, err := sess.DeleteQueued(t.Context(), snap.QueuedMessages[1].Id); err != nil {
			t.Fatal(err)
		}
		if got := sess.snapshot().QueuedMessages; len(got) != 1 || got[0].Text != edited {
			t.Fatalf("after edit/delete: %v", got)
		}

		// Finish turn 1 -> queued message auto-drains into turn 2.
		conn := drv.conns[0]
		conn.events <- driver.Upsert{Item: &nodev1.Item{Id: "a1", Body: &nodev1.Item_Text{Text: &nodev1.AssistantText{Text: "reply 1"}}}}
		conn.events <- driver.TurnEnded{}
		waitUntil(t, func() bool {
			conn.mu.Lock()
			defer conn.mu.Unlock()
			return len(conn.sent) == 2 && conn.sent[1] == edited
		})
		if len(sess.snapshot().QueuedMessages) != 0 {
			t.Fatalf("expected queue drained")
		}
	})

	t.Run("native steer uses driver.Steerer without interrupt", func(t *testing.T) {
		drv := &steerFakeDriver{id: "codex", nativeSteer: true}
		mgr, _ := openWave2Mgr(t, drv)
		created, err := mgr.Create(t.Context(), &nodev1.CreateSessionRequest{Workspace: "workspaces/w", Agent: "codex", Text: "start"})
		if err != nil {
			t.Fatal(err)
		}
		sess, _ := mgr.Get(created.Name)
		if _, err := sess.SendWithMode(t.Context(), "change direction now", nil, nodev1.SendMode_SEND_MODE_STEER); err != nil {
			t.Fatal(err)
		}
		conn := drv.conns[0]
		conn.mu.Lock()
		defer conn.mu.Unlock()
		if len(conn.steered) != 1 || conn.steered[0] != "change direction now" || conn.interrupted != 0 {
			t.Fatalf("steered=%v interrupted=%d", conn.steered, conn.interrupted)
		}
	})

	t.Run("fallback steer interrupts and immediately resends on non-Steerer driver", func(t *testing.T) {
		drv := &steerFakeDriver{id: "acp", nativeSteer: false}
		mgr, _ := openWave2Mgr(t, drv)
		created, err := mgr.Create(t.Context(), &nodev1.CreateSessionRequest{Workspace: "workspaces/w", Agent: "acp", Text: "start"})
		if err != nil {
			t.Fatal(err)
		}
		sess, _ := mgr.Get(created.Name)
		if _, err := sess.SendWithMode(t.Context(), "urgent override", nil, nodev1.SendMode_SEND_MODE_STEER); err != nil {
			t.Fatal(err)
		}
		conn := drv.conns[0]
		waitUntil(t, func() bool {
			conn.mu.Lock()
			defer conn.mu.Unlock()
			return conn.interrupted == 1 && len(conn.sent) == 2 && conn.sent[1] == "urgent override"
		})
	})
}

func TestForkAndRewind(t *testing.T) {
	drv := &steerFakeDriver{id: "codex", nativeSteer: true}
	mgr, _ := openWave2Mgr(t, drv)
	created, err := mgr.Create(t.Context(), &nodev1.CreateSessionRequest{Workspace: "workspaces/w", Agent: "codex", Text: "first q"})
	if err != nil {
		t.Fatal(err)
	}
	sess, _ := mgr.Get(created.Name)
	conn := drv.conns[0]
	conn.events <- driver.Upsert{Item: &nodev1.Item{Id: "a1", Body: &nodev1.Item_Text{Text: &nodev1.AssistantText{Text: "first a"}}}}
	conn.events <- driver.TurnEnded{}
	waitUntil(t, func() bool { return sess.snapshot().State == nodev1.SessionState_SESSION_STATE_IDLE })

	if err := sess.Send(t.Context(), "second q", nil); err != nil {
		t.Fatal(err)
	}
	conn.events <- driver.Upsert{Item: &nodev1.Item{Id: "a2", Body: &nodev1.Item_Text{Text: &nodev1.AssistantText{Text: "second a"}}}}
	conn.events <- driver.TurnEnded{}
	waitUntil(t, func() bool { return sess.snapshot().State == nodev1.SessionState_SESSION_STATE_IDLE })

	// Fork at turn 1 (historical cutoff -> copies turn 1 items & sets pendingContext).
	forked, err := mgr.Fork(t.Context(), &nodev1.ForkSessionRequest{Session: created.Name, CutoffTurn: 1})
	if err != nil {
		t.Fatal(err)
	}
	if forked.ForkedFrom != created.Name || forked.ForkedAtTurn != 1 {
		t.Fatalf("fork metadata = %+v", forked)
	}
	fSess, _ := mgr.Get(forked.Name)
	fView, err := fSess.View(t.Context(), 0)
	if err != nil {
		t.Fatal(err)
	}
	if turns := ExtractTurns(fView.Items); len(turns) != 1 || turns[0].UserText != "first q" {
		t.Fatalf("forked turns = %+v", turns)
	}

	// Rewind original session back to turn 1 -> invokes native Rollback(1) & trims turn 2.
	_, dropped, err := sess.Rewind(t.Context(), 1)
	if err != nil {
		t.Fatal(err)
	}
	if dropped != 1 {
		t.Fatalf("dropped = %d, want 1", dropped)
	}
	conn.mu.Lock()
	rb := conn.rolledBack
	conn.mu.Unlock()
	if rb != 1 {
		t.Fatalf("native rollback calls = %d, want 1", rb)
	}
	view, err := sess.View(t.Context(), 0)
	if err != nil {
		t.Fatal(err)
	}
	if turns := ExtractTurns(view.Items); len(turns) != 1 || turns[0].UserText != "first q" {
		t.Fatalf("rewound turns = %+v", turns)
	}
}

func TestDiscoverSkills(t *testing.T) {
	home := t.TempDir()
	ws := t.TempDir()
	writeSkill := func(base, name, body string) {
		dir := filepath.Join(base, name)
		if err := os.MkdirAll(dir, 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(dir, "SKILL.md"), []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	writeSkill(filepath.Join(home, ".claude", "skills"), "review", "---\nname: review\ndescription: Global review\nargument-hint: <file>\n---\nBody\n")
	writeSkill(filepath.Join(ws, ".agents", "skills"), "review", "---\nname: review\ndescription: Workspace override\n---\nBody\n")
	writeSkill(filepath.Join(home, ".codex", "skills"), "deploy", "---\ndescription: Ship release\n---\nBody\n")

	skills := DiscoverSkills(home, ws)
	if len(skills) != 2 {
		t.Fatalf("skills = %+v, want 2", skills)
	}
	if skills[0].Name != "review" || skills[0].Source != "workspace" || !strings.Contains(skills[0].Description, "Workspace override") {
		t.Fatalf("workspace override failed: %+v", skills[0])
	}
	if skills[1].Name != "deploy" || skills[1].Source != "global" {
		t.Fatalf("global skill failed: %+v", skills[1])
	}
}
