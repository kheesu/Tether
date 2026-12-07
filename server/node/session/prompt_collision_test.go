package session

import (
	"context"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	nodev1 "github.com/1molchuan/trizano/server/gen/trizano/node/v1"
	"github.com/1molchuan/trizano/server/node/driver"
	"github.com/1molchuan/trizano/server/node/store"
)

type collisionDriver struct {
	mu          sync.Mutex
	conns       []*collisionConn
	answeredIDs []string
}

func (d *collisionDriver) Agent(context.Context) *nodev1.Agent {
	return &nodev1.Agent{Id: "acp-fake", Title: "ACP Fake", Version: "1.0"}
}
func (d *collisionDriver) Probe(context.Context) (*nodev1.Agent, error) { return testCatalog(), nil }
func (d *collisionDriver) Interactive() []string                        { return nil }

func (d *collisionDriver) Start(context.Context, driver.Spec) (driver.Conn, error) {
	c := &collisionConn{d: d, events: make(chan driver.Event, 16)}
	d.mu.Lock()
	d.conns = append(d.conns, c)
	d.mu.Unlock()
	return c, nil
}

type collisionConn struct {
	d      *collisionDriver
	events chan driver.Event
}

func (c *collisionConn) Events() <-chan driver.Event { return c.events }
func (c *collisionConn) Err() error                  { return nil }
func (c *collisionConn) Send(driver.Input) error     { return nil }
func (c *collisionConn) Interrupt() error            { return nil }
func (c *collisionConn) Apply(driver.Settings) <-chan error {
	ch := make(chan error, 1)
	ch <- nil
	return ch
}
func (c *collisionConn) Close() error { close(c.events); return nil }

func (c *collisionConn) Answer(prompt *nodev1.Item, option, text string) error {
	c.d.mu.Lock()
	c.d.answeredIDs = append(c.d.answeredIDs, prompt.Id)
	c.d.mu.Unlock()
	return nil
}

// TestCrossTurnPromptIDCollision verifies that if a driver subprocess reuses
// an approval item ID from an earlier completed turn (e.g. "perm-1" after an
// ACP/Codex restart), Session remaps it into the current turn instead of
// overwriting the old folded turn's item, and translates the ID back when
// answering the driver.
func TestCrossTurnPromptIDCollision(t *testing.T) {
	st, err := store.Open(filepath.Join(t.TempDir(), "state.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()

	drv := &collisionDriver{}
	wsDir := t.TempDir()
	mgr, err := NewManager(context.Background(), st, func(*nodev1.Event) {}, wsLookup{"workspaces/w": wsDir}, nil, map[string]driver.Driver{"acp-fake": drv}, []string{"acp-fake"})
	if err != nil {
		t.Fatal(err)
	}
	defer mgr.Close()

	ctx := context.Background()
	sess, err := mgr.Create(ctx, &nodev1.CreateSessionRequest{Workspace: "workspaces/w", Agent: "acp-fake", Text: "turn 1"})
	if err != nil {
		t.Fatal(err)
	}
	s, err := mgr.Get(sess.Name)
	if err != nil {
		t.Fatal(err)
	}
	waitPromptCond(t, func() bool {
		drv.mu.Lock()
		defer drv.mu.Unlock()
		return len(drv.conns) == 1
	})
	c := drv.conns[0]

	makePrompt := func(title string) *nodev1.Item {
		return &nodev1.Item{
			Id: "perm-1",
			Body: &nodev1.Item_Prompt{Prompt: &nodev1.Prompt{
				Kind:  nodev1.PromptKind_PROMPT_KIND_TOOL_APPROVAL,
				State: nodev1.PromptState_PROMPT_STATE_PENDING,
				Title: title,
				Options: []*nodev1.PromptOption{
					{Id: "allow", Label: "Allow", Kind: nodev1.PromptOptionKind_PROMPT_OPTION_KIND_ALLOW_ONCE},
					{Id: "deny", Label: "Deny", Kind: nodev1.PromptOptionKind_PROMPT_OPTION_KIND_DENY},
				},
			}},
		}
	}

	// Turn 1: emit perm-1, answer it, and complete Turn 1.
	c.events <- driver.Upsert{Item: makePrompt("Turn 1 command")}
	waitPromptCond(t, func() bool {
		v, err := s.View(ctx, 0)
		return err == nil && v.Session.Attention
	})
	if err := s.Answer(ctx, "perm-1", "allow", "", nil); err != nil {
		t.Fatalf("answer turn 1 prompt: %v", err)
	}
	c.events <- driver.TurnEnded{}
	waitPromptCond(t, func() bool {
		v, err := s.View(ctx, 0)
		return err == nil && v.Session.State == nodev1.SessionState_SESSION_STATE_IDLE
	})

	// Turn 2: start a new turn and emit colliding "perm-1" again!
	if err := s.Send(ctx, "turn 2", nil); err != nil {
		t.Fatal(err)
	}
	c.events <- driver.Upsert{Item: makePrompt("Turn 2 delegate command")}
	waitPromptCond(t, func() bool {
		v, err := s.View(ctx, 0)
		return err == nil && v.Session.Attention
	})

	view, err := s.View(ctx, 0)
	if err != nil {
		t.Fatal(err)
	}
	// Turn 1's perm-1 must remain ANSWERED in Turn 1, while Turn 2 gets a distinct PENDING item at the end.
	var turn1Prompt, turn2Prompt *nodev1.Item
	var turn1ID, turn2ID string
	for _, it := range view.Items {
		if it.GetUser() != nil {
			if turn1ID == "" {
				turn1ID = it.Turn
			} else {
				turn2ID = it.Turn
			}
		}
		if p := it.GetPrompt(); p != nil {
			if p.Title == "Turn 1 command" {
				turn1Prompt = it
			}
			if p.Title == "Turn 2 delegate command" {
				turn2Prompt = it
			}
		}
	}
	if turn1Prompt == nil || turn1Prompt.GetPrompt().State != nodev1.PromptState_PROMPT_STATE_ANSWERED || turn1Prompt.Turn != turn1ID {
		t.Fatalf("turn 1 prompt corrupted: %v (turn1ID=%s)", turn1Prompt, turn1ID)
	}
	if turn2Prompt == nil || turn2Prompt.GetPrompt().State != nodev1.PromptState_PROMPT_STATE_PENDING {
		t.Fatalf("turn 2 prompt missing or not pending: %v", turn2Prompt)
	}
	if turn2Prompt.Turn != turn2ID {
		t.Fatalf("turn 2 prompt landed in turn %q, want current turn %q", turn2Prompt.Turn, turn2ID)
	}
	if !strings.HasPrefix(turn2Prompt.Id, "perm-1-") {
		t.Fatalf("expected remapped id starting with perm-1-, got %q", turn2Prompt.Id)
	}

	// Answering via the remapped session item ID must forward the original "perm-1" to the driver.
	if err := s.Answer(ctx, turn2Prompt.Id, "allow", "", nil); err != nil {
		t.Fatalf("answer remapped turn 2 prompt: %v", err)
	}
	drv.mu.Lock()
	gotIDs := append([]string(nil), drv.answeredIDs...)
	drv.mu.Unlock()
	if len(gotIDs) != 2 || gotIDs[0] != "perm-1" || gotIDs[1] != "perm-1" {
		t.Fatalf("driver received answered IDs %v, want [perm-1 perm-1]", gotIDs)
	}
	view, err = s.View(ctx, 0)
	if err != nil {
		t.Fatal(err)
	}
	if view.Session.Attention {
		t.Fatalf("expected attention=false after answering turn 2 prompt")
	}
}

// TestBackgroundSubagentCrossTurnUpdateInPlace verifies that a background
// subagent's TOOL_KIND_TASK item and child trace items started in Turn 1 update
// in place (without duplicate ID remapping) after Turn 2 begins, and that new
// child items inherit the parent tool's original Turn.
func TestBackgroundSubagentCrossTurnUpdateInPlace(t *testing.T) {
	st, err := store.Open(filepath.Join(t.TempDir(), "state.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()

	drv := &collisionDriver{}
	wsDir := t.TempDir()
	mgr, err := NewManager(context.Background(), st, func(*nodev1.Event) {}, wsLookup{"workspaces/w": wsDir}, nil, map[string]driver.Driver{"acp-fake": drv}, []string{"acp-fake"})
	if err != nil {
		t.Fatal(err)
	}
	defer mgr.Close()

	ctx := context.Background()
	sess, err := mgr.Create(ctx, &nodev1.CreateSessionRequest{Workspace: "workspaces/w", Agent: "acp-fake", Text: "turn 1"})
	if err != nil {
		t.Fatal(err)
	}
	s, err := mgr.Get(sess.Name)
	if err != nil {
		t.Fatal(err)
	}
	waitPromptCond(t, func() bool {
		drv.mu.Lock()
		defer drv.mu.Unlock()
		return len(drv.conns) == 1
	})
	c := drv.conns[0]

	// Turn 1 starts a background subagent and emits its first child step, then Turn 1 ends.
	c.events <- driver.Upsert{Item: &nodev1.Item{
		Id: "sub-parent-1",
		Body: &nodev1.Item_Tool{Tool: &nodev1.ToolCall{
			Name:   "invoke_subagent",
			Kind:   nodev1.ToolKind_TOOL_KIND_TASK,
			Title:  "Research code",
			Status: nodev1.ToolStatus_TOOL_STATUS_RUNNING,
			Detail: &nodev1.ToolCall_Subagent{Subagent: &nodev1.SubagentDetail{Background: true}},
		}},
	}}
	c.events <- driver.Upsert{Item: &nodev1.Item{
		Id:           "sub-child-1",
		ParentToolId: "sub-parent-1",
		Body:         &nodev1.Item_Reasoning{Reasoning: &nodev1.Reasoning{Text: "Step 1", Streaming: true}},
	}}
	c.events <- driver.TurnEnded{}
	waitPromptCond(t, func() bool {
		v, err := s.View(ctx, 0)
		return err == nil && v.Session.State == nodev1.SessionState_SESSION_STATE_IDLE
	})

	// Start Turn 2 while Turn 1's background subagent finishes and emits a second child step.
	if err := s.Send(ctx, "turn 2", nil); err != nil {
		t.Fatal(err)
	}
	c.events <- driver.Upsert{Item: &nodev1.Item{
		Id:           "sub-child-1",
		ParentToolId: "sub-parent-1",
		Body:         &nodev1.Item_Reasoning{Reasoning: &nodev1.Reasoning{Text: "Step 1 done", Streaming: false}},
	}}
	c.events <- driver.Upsert{Item: &nodev1.Item{
		Id:           "sub-child-2",
		ParentToolId: "sub-parent-1",
		Body:         &nodev1.Item_Text{Text: &nodev1.AssistantText{Text: "Child conclusion"}},
	}}
	c.events <- driver.Upsert{Item: &nodev1.Item{
		Id: "sub-parent-1",
		Body: &nodev1.Item_Tool{Tool: &nodev1.ToolCall{
			Name:   "invoke_subagent",
			Kind:   nodev1.ToolKind_TOOL_KIND_TASK,
			Title:  "Research code",
			Status: nodev1.ToolStatus_TOOL_STATUS_COMPLETED,
			Output: "Child conclusion",
			Detail: &nodev1.ToolCall_Subagent{Subagent: &nodev1.SubagentDetail{Background: true, ToolUses: 2}},
		}},
	}}

	waitPromptCond(t, func() bool {
		v, err := s.View(ctx, 0)
		if err != nil {
			return false
		}
		for _, it := range v.Items {
			if it.Id == "sub-parent-1" && it.GetTool().GetStatus() == nodev1.ToolStatus_TOOL_STATUS_COMPLETED {
				return true
			}
		}
		return false
	})

	view, err := s.View(ctx, 0)
	if err != nil {
		t.Fatal(err)
	}
	var turn1ID string
	var parents, child1s, child2s []*nodev1.Item
	for _, it := range view.Items {
		if it.GetUser() != nil && turn1ID == "" {
			turn1ID = it.Turn
		}
		switch {
		case strings.HasPrefix(it.Id, "sub-parent-1"):
			parents = append(parents, it)
		case strings.HasPrefix(it.Id, "sub-child-1"):
			child1s = append(child1s, it)
		case strings.HasPrefix(it.Id, "sub-child-2"):
			child2s = append(child2s, it)
		}
	}
	if len(parents) != 1 || parents[0].Id != "sub-parent-1" || parents[0].Turn != turn1ID {
		t.Fatalf("expected single in-place parent in turn1=%q, got %v", turn1ID, parents)
	}
	if len(child1s) != 1 || child1s[0].Id != "sub-child-1" || child1s[0].GetReasoning().GetText() != "Step 1 done" || child1s[0].Turn != turn1ID {
		t.Fatalf("expected single in-place child1 in turn1=%q, got %v", turn1ID, child1s)
	}
	if len(child2s) != 1 || child2s[0].Id != "sub-child-2" || child2s[0].ParentToolId != "sub-parent-1" || child2s[0].Turn != turn1ID {
		t.Fatalf("expected child2 to inherit parent turn1=%q, got %v", turn1ID, child2s)
	}
}

type wsLookup map[string]string

func (w wsLookup) Path(name string) (string, error) { return w[name], nil }

func waitPromptCond(t *testing.T, cond func() bool) {
	t.Helper()
	deadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		if cond() {
			return
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatal("timed out waiting for condition")
}
