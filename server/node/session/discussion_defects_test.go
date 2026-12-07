package session

import (
	"context"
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

func newDefectTestManager(t *testing.T, claudeDrv, codexDrv driver.Driver) (*Manager, *store.Store, string) {
	t.Helper()
	dir := t.TempDir()
	st, err := store.Open(filepath.Join(dir, "node.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { st.Close() })
	mgr, err := NewManager(
		context.Background(),
		st,
		func(*nodev1.Event) {},
		discTestWS{"workspaces/1": dir},
		discTestAtt{},
		map[string]driver.Driver{"claude": claudeDrv, "codex": codexDrv},
		[]string{"claude", "codex"},
	)
	if err != nil {
		t.Fatal(err)
	}
	mgr.SetLocalNodeID("local")
	mgr.SetTitleGenerator(nil)
	t.Cleanup(func() { mgr.Close() })
	return mgr, st, dir
}

// Defect 2: localDiscussionBackend.Send must fail with FailedPrecondition when
// the participant child session is already RUNNING instead of silently queuing
// onto the old turn_seq.
func TestDefect2_BackendSendRejectsBusyParticipant(t *testing.T) {
	ctx := context.Background()
	started := make(chan struct{}, 1)
	release := make(chan struct{})
	claudeDrv := &discMockDriver{
		agentInfo: &nodev1.Agent{Id: "claude", Title: "Claude", Version: "1.0", DefaultModel: "m1", DefaultMode: "default"},
		onSend: func(c *discMockConn, _ driver.Input) {
			started <- struct{}{}
			<-release
			c.events <- driver.Upsert{Item: &nodev1.Item{Id: "t1", Body: &nodev1.Item_Text{Text: &nodev1.AssistantText{Text: "done"}}}}
			c.events <- driver.TurnEnded{}
		},
	}
	codexDrv := &discMockDriver{
		agentInfo: &nodev1.Agent{Id: "codex", Title: "Codex", Version: "1.0", DefaultModel: "m2", DefaultMode: "default"},
	}
	mgr, _, _ := newDefectTestManager(t, claudeDrv, codexDrv)

	child, err := mgr.Create(ctx, &nodev1.CreateSessionRequest{
		Workspace: "workspaces/1",
		Agent:     "claude",
		Text:      "user manual turn",
	})
	if err != nil {
		t.Fatal(err)
	}
	<-started

	backend := &localDiscussionBackend{mgr: mgr}
	_, sendErr := backend.Send(ctx, "local", child.Name, "discussion prompt", nil)
	close(release)

	if connect.CodeOf(sendErr) != connect.CodeFailedPrecondition {
		t.Fatalf("backend.Send on busy participant = %v, want CodeFailedPrecondition", sendErr)
	}
	childSess, _ := mgr.Get(child.Name)
	// Wait for the original manual turn to finish cleanly before Cleanup closes the mock conn.
	deadline := time.Now().Add(3 * time.Second)
	for childSess.snapshot().State == nodev1.SessionState_SESSION_STATE_RUNNING && time.Now().Before(deadline) {
		time.Sleep(10 * time.Millisecond)
	}
	if snap := childSess.snapshot(); len(snap.QueuedMessages) != 0 {
		t.Fatalf("busy participant had prompt silently queued: %+v", snap.QueuedMessages)
	}
}

// Defect 2 (session layer): Interrupting a running discussion and immediately
// sending a follow-up topic must wait for participants to stop so the new round
// starts cleanly without getting stuck in participant QueuedMessages.
func TestDefect2_InterruptThenResendDoesNotQueueOntoStaleTurn(t *testing.T) {
	ctx := context.Background()
	startedR1 := make(chan struct{}, 2)

	newMock := func(id string) *discMockDriver {
		var mu sync.Mutex
		var turn int
		return &discMockDriver{
			agentInfo: &nodev1.Agent{Id: id, Title: id, Version: "1.0", DefaultModel: "m1", DefaultMode: "default"},
			onSend: func(c *discMockConn, in driver.Input) {
				mu.Lock()
				turn++
				n := turn
				mu.Unlock()
				if n == 1 {
					startedR1 <- struct{}{}
					// Stay running until interrupted (emits TurnEnded on Interrupt).
					return
				}
				c.events <- driver.Upsert{Item: &nodev1.Item{
					Id:   "t2",
					Body: &nodev1.Item_Text{Text: &nodev1.AssistantText{Text: "第二轮正常完成\n<!-- discussion-meta -->\nSTANCE: ok\nSTATUS: PASS"}},
				}}
				c.events <- driver.TurnEnded{}
			},
		}
	}

	mgr, _, _ := newDefectTestManager(t, newMock("claude"), newMock("codex"))
	room, err := mgr.Create(ctx, &nodev1.CreateSessionRequest{
		Workspace: "workspaces/1",
		Agent:     DiscussionAgentID,
		Title:     "中断重发测试",
		Text:      "第一个议题",
		Discussion: &nodev1.DiscussionConfig{
			Preset: "committee",
			Participants: []*nodev1.DiscussionParticipant{
				{Agent: "claude", Name: "A"},
				{Agent: "codex", Name: "B"},
			},
			MaxRounds: 1,
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	<-startedR1
	<-startedR1

	roomSess, _ := mgr.Get(room.Name)
	if err := roomSess.Interrupt(ctx); err != nil {
		t.Fatalf("Interrupt: %v", err)
	}
	// Wait until room becomes IDLE after interrupt.
	deadline := time.Now().Add(5 * time.Second)
	for roomSess.snapshot().State == nodev1.SessionState_SESSION_STATE_RUNNING {
		if time.Now().After(deadline) {
			t.Fatal("timed out waiting for room to stop after interrupt")
		}
		time.Sleep(15 * time.Millisecond)
	}

	// Immediately send a brand-new topic.
	if err := roomSess.Send(ctx, "第二个议题", nil); err != nil {
		t.Fatalf("second Send: %v", err)
	}
	deadline = time.Now().Add(8 * time.Second)
	for roomSess.snapshot().State == nodev1.SessionState_SESSION_STATE_RUNNING {
		if time.Now().After(deadline) {
			t.Fatal("timed out waiting for second discussion run")
		}
		time.Sleep(20 * time.Millisecond)
	}
	snap := roomSess.snapshot()
	if snap.State != nodev1.SessionState_SESSION_STATE_IDLE {
		t.Fatalf("second run ended in state %v err=%q", snap.State, snap.Error)
	}
	for _, p := range snap.Discussion.Participants {
		cs, _ := mgr.Get(p.Session)
		if len(cs.snapshot().QueuedMessages) != 0 {
			t.Fatalf("participant %s has stuck QueuedMessages: %+v", p.Id, cs.snapshot().QueuedMessages)
		}
	}
}

// Defect 5 (session layer): Sending SEND_MODE_STEER to a discussion room during
// synthesis must fall back cleanly to QueuedMessages (without interrupting
// synthesis or dropping the user's message) and execute after synthesis completes.
func TestDefect5_SessionSteerFallsBackToQueueDuringSynthesis(t *testing.T) {
	ctx := context.Background()
	inSynth := make(chan struct{}, 1)
	releaseSynth := make(chan struct{})
	followupRan := make(chan string, 2)

	newMock := func(id string) *discMockDriver {
		return &discMockDriver{
			agentInfo: &nodev1.Agent{Id: id, Title: id, Version: "1.0", DefaultModel: "m1", DefaultMode: "default"},
			onSend: func(c *discMockConn, in driver.Input) {
				if strings.Contains(in.Text, "排队后的新议题") {
					followupRan <- id
				}
				if strings.Contains(in.Text, `phase="主席总结"`) && !strings.Contains(in.Text, "排队后的新议题") {
					inSynth <- struct{}{}
					<-releaseSynth
				}
				c.events <- driver.Upsert{Item: &nodev1.Item{
					Id:   "msg",
					Body: &nodev1.Item_Text{Text: &nodev1.AssistantText{Text: "ok\n<!-- discussion-meta -->\nSTANCE: ok\nSTATUS: PASS"}},
				}}
				c.events <- driver.TurnEnded{}
			},
		}
	}

	mgr, _, _ := newDefectTestManager(t, newMock("claude"), newMock("codex"))
	room, err := mgr.Create(ctx, &nodev1.CreateSessionRequest{
		Workspace: "workspaces/1",
		Agent:     DiscussionAgentID,
		Title:     "总结中插话排队测试",
		Text:      "首轮议题",
		Discussion: &nodev1.DiscussionConfig{
			Preset: "committee",
			Participants: []*nodev1.DiscussionParticipant{
				{Agent: "claude", Name: "A"},
				{Agent: "codex", Name: "B"},
			},
			MaxRounds: 1,
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	<-inSynth

	roomSess, _ := mgr.Get(room.Name)
	if _, err := roomSess.SendWithMode(ctx, "排队后的新议题", nil, nodev1.SendMode_SEND_MODE_STEER); err != nil {
		t.Fatalf("SendWithMode(STEER) during synthesis: %v", err)
	}
	if q := roomSess.snapshot().QueuedMessages; len(q) != 1 || q[0].Text != "排队后的新议题" {
		t.Fatalf("expected steer during synthesis to fall back to QueuedMessages, got %+v", q)
	}

	close(releaseSynth)

	// Wait until queued follow-up runs and completes cleanly.
	select {
	case <-followupRan:
	case <-time.After(5 * time.Second):
		t.Fatal("queued steer message never ran after synthesis completed")
	}
	deadline := time.Now().Add(5 * time.Second)
	for roomSess.snapshot().State == nodev1.SessionState_SESSION_STATE_RUNNING || len(roomSess.snapshot().QueuedMessages) > 0 {
		if time.Now().After(deadline) {
			t.Fatal("timed out waiting for queued follow-up turn to finish")
		}
		time.Sleep(20 * time.Millisecond)
	}
}

// Suspicious (event-driven watch): Answering a prompt directly in the child
// session immediately cancels the proxied prompt in the discussion room via
// watchManager WATCH_OUTCOME_INPUT_CLEARED without any 300ms polling.
func TestSuspicious_DirectChildAnswerClearsProxyViaWatchEvent(t *testing.T) {
	ctx := context.Background()
	childAnswered := make(chan struct{}, 1)

	claudeDrv := &discMockDriver{
		agentInfo: &nodev1.Agent{Id: "claude", Title: "Claude", Version: "1.0", DefaultModel: "m1", DefaultMode: "default"},
		onSend: func(c *discMockConn, in driver.Input) {
			if strings.Contains(in.Text, `phase="主席总结"`) {
				c.events <- driver.Upsert{Item: &nodev1.Item{Id: "s", Body: &nodev1.Item_Text{Text: &nodev1.AssistantText{Text: "主席总结"}}}}
				c.events <- driver.TurnEnded{}
				return
			}
			c.events <- driver.Upsert{Item: &nodev1.Item{
				Id: "perm-child-1",
				Body: &nodev1.Item_Prompt{Prompt: &nodev1.Prompt{
					Kind:  nodev1.PromptKind_PROMPT_KIND_TOOL_APPROVAL,
					State: nodev1.PromptState_PROMPT_STATE_PENDING,
					Title: "读取文件",
					Body:  "cat README.md",
					Options: []*nodev1.PromptOption{
						{Id: "allow", Label: "允许", Kind: nodev1.PromptOptionKind_PROMPT_OPTION_KIND_ALLOW_ONCE},
					},
				}},
			}}
			<-childAnswered
			// Stay running briefly so we can verify proxy canceled BEFORE TurnEnded!
			time.Sleep(150 * time.Millisecond)
			c.events <- driver.Upsert{Item: &nodev1.Item{Id: "a1", Body: &nodev1.Item_Text{Text: &nodev1.AssistantText{Text: "读完了\n<!-- discussion-meta -->\nSTANCE: ok\nSTATUS: PASS"}}}}
			c.events <- driver.TurnEnded{}
		},
	}
	codexDrv := &discMockDriver{
		agentInfo: &nodev1.Agent{Id: "codex", Title: "Codex", Version: "1.0", DefaultModel: "m2", DefaultMode: "default"},
		onSend: func(c *discMockConn, _ driver.Input) {
			c.events <- driver.Upsert{Item: &nodev1.Item{Id: "b1", Body: &nodev1.Item_Text{Text: &nodev1.AssistantText{Text: "同意\n<!-- discussion-meta -->\nSTANCE: ok\nSTATUS: PASS"}}}}
			c.events <- driver.TurnEnded{}
		},
	}

	mgr, _, _ := newDefectTestManager(t, claudeDrv, codexDrv)
	room, err := mgr.Create(ctx, &nodev1.CreateSessionRequest{
		Workspace: "workspaces/1",
		Agent:     DiscussionAgentID,
		Title:     "事件驱动清除代理卡测试",
		Text:      "开始",
		Discussion: &nodev1.DiscussionConfig{
			Preset: "committee",
			Participants: []*nodev1.DiscussionParticipant{
				{Agent: "claude", Name: "Alice"},
				{Agent: "codex", Name: "Bob"},
			},
			MaxRounds: 1,
		},
	})
	if err != nil {
		t.Fatal(err)
	}

	roomSess, _ := mgr.Get(room.Name)
	var proxyID, childName string
	deadline := time.Now().Add(5 * time.Second)
	for proxyID == "" {
		view, _ := roomSess.View(ctx, 0)
		for _, it := range view.Items {
			if p := it.GetPrompt(); p != nil && p.State == nodev1.PromptState_PROMPT_STATE_PENDING {
				proxyID = it.Id
				childName = view.Session.Discussion.Participants[0].Session
			}
		}
		if time.Now().After(deadline) {
			t.Fatal("timed out waiting for proxied prompt in room")
		}
		time.Sleep(15 * time.Millisecond)
	}

	// Answer directly in child session (NOT via discussion room).
	childSess, _ := mgr.Get(childName)
	if err := childSess.Answer(ctx, "perm-child-1", "allow", "", nil); err != nil {
		t.Fatalf("direct child Answer: %v", err)
	}
	close(childAnswered)

	// Verify proxy prompt transitions to CANCELED promptly via WATCH_OUTCOME_INPUT_CLEARED.
	deadline = time.Now().Add(3 * time.Second)
	for {
		view, _ := roomSess.View(ctx, 0)
		canceled := false
		for _, it := range view.Items {
			if it.Id == proxyID && it.GetPrompt().GetState() == nodev1.PromptState_PROMPT_STATE_CANCELED {
				canceled = true
			}
		}
		if canceled {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("proxied prompt was not canceled via watch event after direct child answer")
		}
		time.Sleep(15 * time.Millisecond)
	}

	// Wait for room to complete cleanly.
	deadline = time.Now().Add(5 * time.Second)
	for roomSess.snapshot().State == nodev1.SessionState_SESSION_STATE_RUNNING && time.Now().Before(deadline) {
		time.Sleep(20 * time.Millisecond)
	}
}

// Defect 3 (session layer): An armed turn that completes with empty AssistantText
// (e.g. tool calls only) must NOT reuse the previous turn's text/PASS status.
func TestDefect3_EmptyTurnDoesNotReusePreviousTurnResult(t *testing.T) {
	ctx := context.Background()
	var turnCount int
	var mu sync.Mutex

	newMock := func(id string, emptyOnSecond bool) *discMockDriver {
		return &discMockDriver{
			agentInfo: &nodev1.Agent{Id: id, Title: id, Version: "1.0", DefaultModel: "m1", DefaultMode: "default"},
			onSend: func(c *discMockConn, in driver.Input) {
				mu.Lock()
				turnCount++
				n := turnCount
				mu.Unlock()
				if strings.Contains(in.Text, `phase="主席总结"`) {
					c.events <- driver.Upsert{Item: &nodev1.Item{Id: "s", Body: &nodev1.Item_Text{Text: &nodev1.AssistantText{Text: "主席总结"}}}}
					c.events <- driver.TurnEnded{}
					return
				}
				if strings.Contains(in.Text, `round="2"`) && emptyOnSecond {
					// Tool call only, NO assistant text in round 2!
					c.events <- driver.Upsert{Item: &nodev1.Item{
						Id:   "tool-r2",
						Body: &nodev1.Item_Tool{Tool: &nodev1.ToolCall{Name: "Read", Title: "Read file", Status: nodev1.ToolStatus_TOOL_STATUS_COMPLETED}},
					}}
					c.events <- driver.TurnEnded{}
					return
				}
				c.events <- driver.Upsert{Item: &nodev1.Item{
					Id:   "txt",
					Body: &nodev1.Item_Text{Text: &nodev1.AssistantText{Text: "R1-UNIQUE-" + id + "\n<!-- discussion-meta -->\nSTANCE: " + id + "\nSTATUS: CONTINUE"}},
				}}
				c.events <- driver.TurnEnded{}
				_ = n
			},
		}
	}

	mgr, _, _ := newDefectTestManager(t, newMock("claude", false), newMock("codex", true))
	room, err := mgr.Create(ctx, &nodev1.CreateSessionRequest{
		Workspace: "workspaces/1",
		Agent:     DiscussionAgentID,
		Title:     "空轮测试",
		Text:      "开始",
		Discussion: &nodev1.DiscussionConfig{
			Preset: "committee",
			Participants: []*nodev1.DiscussionParticipant{
				{Agent: "claude", Name: "Alice"},
				{Agent: "codex", Name: "Bob"},
			},
			MaxRounds: 2,
		},
	})
	if err != nil {
		t.Fatal(err)
	}

	roomSess, _ := mgr.Get(room.Name)
	deadline := time.Now().Add(8 * time.Second)
	for {
		snap := roomSess.snapshot()
		if snap.State != nodev1.SessionState_SESSION_STATE_RUNNING {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("timed out waiting for room")
		}
		time.Sleep(20 * time.Millisecond)
	}

	view, err := roomSess.View(ctx, 0)
	if err != nil {
		t.Fatal(err)
	}
	for _, it := range view.Items {
		if e := it.GetDiscussion(); e != nil && e.Round == 2 && e.Agent == "codex" {
			t.Fatalf("round 2 codex produced no text but recorded stale entry: %+v", e)
		}
	}
}

// Defect 4: Closing Manager while a discussion room is inside CreateParticipant
// must not deadlock on ps.snapshot() back into the room session actor.
func TestDefect4_ManagerCloseDuringCreateParticipantDoesNotDeadlock(t *testing.T) {
	dir := t.TempDir()
	st, err := store.Open(filepath.Join(dir, "node.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()

	// Workspace wrapper that pauses briefly on Path() during participant creation
	// to deterministically widen the race window with Manager.Close().
	inCreate := make(chan struct{}, 1)
	unblock := make(chan struct{})
	ws := &blockingWS{
		paths: map[string]string{"workspaces/1": dir},
		onPath: func(call int) {
			if call == 2 { // 1st is createDiscussion, 2nd is CreateParticipant -> m.Create
				select {
				case inCreate <- struct{}{}:
				default:
				}
				<-unblock
			}
		},
	}

	claudeDrv := &discMockDriver{agentInfo: &nodev1.Agent{Id: "claude", Title: "Claude", Version: "1.0", DefaultModel: "m1", DefaultMode: "default"}}
	codexDrv := &discMockDriver{agentInfo: &nodev1.Agent{Id: "codex", Title: "Codex", Version: "1.0", DefaultModel: "m2", DefaultMode: "default"}}

	mgr, err := NewManager(context.Background(), st, func(*nodev1.Event) {}, ws, discTestAtt{},
		map[string]driver.Driver{"claude": claudeDrv, "codex": codexDrv}, []string{"claude", "codex"})
	if err != nil {
		t.Fatal(err)
	}
	mgr.SetLocalNodeID("local")
	mgr.SetTitleGenerator(nil)

	_, err = mgr.Create(context.Background(), &nodev1.CreateSessionRequest{
		Workspace: "workspaces/1",
		Agent:     DiscussionAgentID,
		Title:     "关闭死锁测试",
		Text:      "开始",
		Discussion: &nodev1.DiscussionConfig{
			Preset: "committee",
			Participants: []*nodev1.DiscussionParticipant{
				{Agent: "claude", Name: "A"},
				{Agent: "codex", Name: "B"},
			},
			MaxRounds: 1,
		},
	})
	if err != nil {
		t.Fatal(err)
	}

	<-inCreate
	closeDone := make(chan struct{})
	go func() {
		mgr.Close()
		close(closeDone)
	}()
	// Give Manager.Close() time to enter room.stop() -> closeConn() -> <-loopDone before releasing ws.Path().
	time.Sleep(50 * time.Millisecond)
	close(unblock)

	select {
	case <-closeDone:
	case <-time.After(3 * time.Second):
		t.Fatal("DEADLOCK: Manager.Close() hung while CreateParticipant called back into room.snapshot()")
	}
}

type blockingWS struct {
	mu     sync.Mutex
	calls  int
	paths  map[string]string
	onPath func(call int)
}

func (b *blockingWS) Path(name string) (string, error) {
	b.mu.Lock()
	b.calls++
	n := b.calls
	b.mu.Unlock()
	if b.onPath != nil {
		b.onPath(n)
	}
	return b.paths[name], nil
}

// Defect 6: Participant child sessions must inherit the discussion room's
// Parent.HopCount instead of resetting HopCount to 0.
func TestDefect6_ParticipantsInheritParentHopCount(t *testing.T) {
	ctx := context.Background()
	newMock := func(id string) *discMockDriver {
		return &discMockDriver{
			agentInfo: &nodev1.Agent{Id: id, Title: id, Version: "1.0", DefaultModel: "m1", DefaultMode: "default"},
			onSend: func(c *discMockConn, _ driver.Input) {
				c.events <- driver.Upsert{Item: &nodev1.Item{Id: "t1", Body: &nodev1.Item_Text{Text: &nodev1.AssistantText{Text: "ok\n<!-- discussion-meta -->\nSTANCE: ok\nSTATUS: PASS"}}}}
				c.events <- driver.TurnEnded{}
			},
		}
	}
	mgr, _, _ := newDefectTestManager(t, newMock("claude"), newMock("codex"))

	room, err := mgr.Create(ctx, &nodev1.CreateSessionRequest{
		Workspace: "workspaces/1",
		Agent:     DiscussionAgentID,
		Title:     "跳数继承测试",
		Text:      "开始",
		Parent: &nodev1.SessionParent{
			NodeId:   "remote-node",
			Session:  "sessions/origin",
			HopCount: 1,
		},
		Discussion: &nodev1.DiscussionConfig{
			Preset: "committee",
			Participants: []*nodev1.DiscussionParticipant{
				{Agent: "claude", Name: "A"},
				{Agent: "codex", Name: "B"},
			},
			MaxRounds: 1,
		},
	})
	if err != nil {
		t.Fatal(err)
	}

	roomSess, _ := mgr.Get(room.Name)
	deadline := time.Now().Add(8 * time.Second)
	for {
		snap := roomSess.snapshot()
		if snap.State != nodev1.SessionState_SESSION_STATE_RUNNING {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("timed out waiting for room")
		}
		time.Sleep(20 * time.Millisecond)
	}

	snap := roomSess.snapshot()
	for _, p := range snap.Discussion.Participants {
		cs, err := mgr.Get(p.Session)
		if err != nil {
			t.Fatalf("missing child %s: %v", p.Session, err)
		}
		if got := cs.snapshot().GetParent().GetHopCount(); got != 1 {
			t.Fatalf("participant %s HopCount = %d, want 1 (inherited from room parent)", p.Id, got)
		}
	}
}

// Suspicious: On node restart after crash mid-run, Session.recover must settle
// any DiscussionProgress items left in running/needs_input/stalled state.
func TestSuspicious_RestartSettlesRunningProgressCard(t *testing.T) {
	dir := t.TempDir()
	dbPath := filepath.Join(dir, "node.db")
	st, err := store.Open(dbPath)
	if err != nil {
		t.Fatal(err)
	}

	newHanging := func(id string) *discMockDriver {
		return &discMockDriver{
			agentInfo: &nodev1.Agent{Id: id, Title: id, Version: "1.0", DefaultModel: "m1", DefaultMode: "default"},
		}
	}

	mgr1, err := NewManager(context.Background(), st, func(*nodev1.Event) {}, discTestWS{"workspaces/1": dir}, discTestAtt{},
		map[string]driver.Driver{"claude": newHanging("claude"), "codex": newHanging("codex")}, []string{"claude", "codex"})
	if err != nil {
		t.Fatal(err)
	}
	mgr1.SetLocalNodeID("local")
	mgr1.SetTitleGenerator(nil)

	room, err := mgr1.Create(context.Background(), &nodev1.CreateSessionRequest{
		Workspace: "workspaces/1",
		Agent:     DiscussionAgentID,
		Title:     "进度条残留测试",
		Text:      "开始",
		Discussion: &nodev1.DiscussionConfig{
			Preset: "committee",
			Participants: []*nodev1.DiscussionParticipant{
				{Agent: "claude", Name: "A"},
				{Agent: "codex", Name: "B"},
			},
			MaxRounds: 1,
		},
	})
	if err != nil {
		t.Fatal(err)
	}

	// Wait until progress item is persisted.
	roomSess1, _ := mgr1.Get(room.Name)
	deadline := time.Now().Add(5 * time.Second)
	for {
		view, _ := roomSess1.View(context.Background(), 0)
		hasProg := false
		for _, it := range view.Items {
			if it.GetDiscussionProgress() != nil {
				hasProg = true
			}
		}
		if hasProg {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("timed out waiting for DiscussionProgress item")
		}
		time.Sleep(20 * time.Millisecond)
	}

	// Simulate node restart.
	mgr1.Close()
	st.Close()

	st2, err := store.Open(dbPath)
	if err != nil {
		t.Fatal(err)
	}
	defer st2.Close()

	mgr2, err := NewManager(context.Background(), st2, func(*nodev1.Event) {}, discTestWS{"workspaces/1": dir}, discTestAtt{},
		map[string]driver.Driver{"claude": newHanging("claude"), "codex": newHanging("codex")}, []string{"claude", "codex"})
	if err != nil {
		t.Fatal(err)
	}
	defer mgr2.Close()

	roomSess2, _ := mgr2.Get(room.Name)
	view, err := roomSess2.View(context.Background(), 0)
	if err != nil {
		t.Fatal(err)
	}
	for _, it := range view.Items {
		if prog := it.GetDiscussionProgress(); prog != nil {
			for _, pp := range prog.Participants {
				if pp.State == "running" || pp.State == "needs_input" || pp.State == "stalled" {
					t.Fatalf("after restart, progress item %s still has stuck participant %s in state %q", it.Id, pp.ParticipantId, pp.State)
				}
			}
		}
	}
}
