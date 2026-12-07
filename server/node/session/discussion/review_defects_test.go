package discussion

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"sync"
	"testing"
	"time"

	nodev1 "github.com/kheesu/tether/server/gen/tether/node/v1"
	"github.com/kheesu/tether/server/node/driver"
)

// Defect 1: Wall-time expiration must transition cleanly into synthesis and let
// the chair complete without the expired wall timer immediately killing synthesis.
func TestDefect1_WallTimeoutTransitionsToSynthesisAndCompletes(t *testing.T) {
	fb := newFakeBackend()
	var clockMu sync.Mutex
	now := time.Date(2026, 12, 2, 10, 0, 0, 0, time.UTC)
	getNow := func() time.Time {
		clockMu.Lock()
		defer clockMu.Unlock()
		return now
	}

	cfg := &nodev1.DiscussionConfig{
		Preset: "committee",
		Participants: []*nodev1.DiscussionParticipant{
			{Id: "p1", Name: "Alice", Agent: "claude", Role: "member"},
			{Id: "p2", Name: "Bob", Agent: "codex", Role: "member"},
		},
		ChairParticipantId: "p1",
		MaxRounds:          3,
		MaxWallSeconds:     1,
	}

	synthStarted := make(chan struct{}, 1)
	fb.onSend = func(p *fakeParticipant, text string, _ int64) {
		if strings.Contains(text, `phase="主席总结"`) {
			synthStarted <- struct{}{}
			// Slight delay to ensure the loop re-arms timers in stateAwaiting while inSynthesis=true.
			time.Sleep(30 * time.Millisecond)
			fb.complete(p, "超时后完成的主席总结", 40, 0.01)
			return
		}
		// Round 1: stay running until wall timeout triggers (1s wall timer).
	}

	conn, err := newTestConn(t, Options{
		RoomSession: "sessions/wall",
		Workspace:   "workspaces/1",
		Config:      cfg,
		Backend:     fb,
		Clock:       getNow,
	})
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	fb.conn = conn

	// Advance fake clock past MaxWallSeconds after dispatch enters stateAwaiting.
	go func() {
		time.Sleep(50 * time.Millisecond)
		clockMu.Lock()
		now = now.Add(2 * time.Second)
		clockMu.Unlock()
	}()

	if err := conn.Send(driver.Input{Text: "讨论超时转总结"}); err != nil {
		t.Fatal(err)
	}

	events, end := collectUntilTurnEnd(t, conn)
	if end.Err != nil {
		t.Fatalf("expected synthesis to succeed after wall timeout, got error: %v", end.Err)
	}
	select {
	case <-synthStarted:
	default:
		t.Fatal("expected chair synthesis to have been dispatched")
	}
	var gotSynth bool
	for _, ev := range events {
		if u, ok := ev.(driver.Upsert); ok {
			if e := u.Item.GetDiscussion(); e != nil && e.Kind == nodev1.DiscussionEntryKind_DISCUSSION_ENTRY_KIND_SYNTHESIS {
				gotSynth = true
			}
		}
	}
	if !gotSynth {
		t.Fatal("missing synthesis DiscussionEntry after wall timeout")
	}
}

// Defect 3: A stale WatchCallback from an earlier turn must be ignored and must
// not prematurely settle the currently armed turn.
func TestDefect3_StaleTurnCallbackIgnored(t *testing.T) {
	fb := newFakeBackend()
	cfg := &nodev1.DiscussionConfig{
		Preset: "committee",
		Participants: []*nodev1.DiscussionParticipant{
			{Id: "p1", Name: "Alice", Agent: "claude", Role: "member"},
			{Id: "p2", Name: "Bob", Agent: "codex", Role: "member"},
		},
		ChairParticipantId: "p1",
		MaxRounds:          2,
	}

	round2Dispatched := make(chan *fakeParticipant, 2)
	fb.onSend = func(p *fakeParticipant, text string, seq int64) {
		if strings.Contains(text, `phase="独立盲答"`) {
			fb.complete(p, "R1\n<!-- discussion-meta -->\nSTANCE: "+p.spec.ParticipantID+"\nSTATUS: CONTINUE", 20, 0.01)
			return
		}
		if strings.Contains(text, `phase="交叉质询"`) {
			round2Dispatched <- p
			return
		}
		fb.complete(p, "主席总结", 20, 0.01)
	}

	conn, err := newTestConn(t, Options{
		RoomSession: "sessions/stale-cb",
		Workspace:   "workspaces/1",
		Config:      cfg,
		Backend:     fb,
	})
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	fb.conn = conn

	_ = conn.Send(driver.Input{Text: "测试过期 turn callback"})

	pA := <-round2Dispatched
	pB := <-round2Dispatched
	time.Sleep(30 * time.Millisecond)

	// Deliver a stale FAILED callback carrying turn_seq=1 while round 2 armedTurn=2.
	conn.DeliverWatch([]*nodev1.WatchCallback{{
		NodeId:  "local",
		Session: pA.session,
		Outcome: nodev1.WatchOutcome_WATCH_OUTCOME_FAILED,
		TurnSeq: 1,
	}})
	time.Sleep(30 * time.Millisecond)

	// Now complete both round-2 turns cleanly with TurnSeq=2.
	fb.complete(pA, "R2-A\n<!-- discussion-meta -->\nSTANCE: 共识\nSTATUS: PASS", 20, 0.01)
	fb.complete(pB, "R2-B\n<!-- discussion-meta -->\nSTANCE: 共识\nSTATUS: PASS", 20, 0.01)

	events, end := collectUntilTurnEnd(t, conn)
	if end.Err != nil {
		t.Fatalf("unexpected run error: %v", end.Err)
	}
	// Verify pA's round-2 reply was actually recorded (not failed by stale turn 1 callback).
	var gotR2A bool
	for _, ev := range events {
		if u, ok := ev.(driver.Upsert); ok {
			if e := u.Item.GetDiscussion(); e != nil && e.Round == 2 && e.ParticipantId == pA.spec.ParticipantID && strings.Contains(e.Text, "R2-A") {
				gotR2A = true
			}
		}
	}
	if !gotR2A {
		t.Fatal("stale turn_seq=1 callback corrupted round 2 armed_turn=2")
	}
}

// Defect 5: Steer sent when no subsequent discussion round can consume it (during
// synthesis, last round, or single-direct) must return an error so Session can
// fall back to queuing instead of silently dropping the message.
func TestDefect5_SteerRejectedWhenUnconsumable(t *testing.T) {
	fb := newFakeBackend()
	cfg := &nodev1.DiscussionConfig{
		Preset: "committee",
		Participants: []*nodev1.DiscussionParticipant{
			{Id: "p1", Name: "Alice", Agent: "claude", Role: "member"},
			{Id: "p2", Name: "Bob", Agent: "codex", Role: "member"},
		},
		ChairParticipantId: "p1",
		MaxRounds:          1,
	}

	inR1 := make(chan *fakeParticipant, 2)
	inSynth := make(chan *fakeParticipant, 1)
	fb.onSend = func(p *fakeParticipant, text string, _ int64) {
		if strings.Contains(text, `phase="主席总结"`) {
			inSynth <- p
			return
		}
		inR1 <- p
	}

	conn, err := newTestConn(t, Options{RoomSession: "sessions/steer-rej", Workspace: "workspaces/1", Config: cfg, Backend: fb})
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	fb.conn = conn

	_ = conn.Send(driver.Input{Text: "单轮讨论"})
	pA := <-inR1
	pB := <-inR1
	time.Sleep(20 * time.Millisecond)

	// Last discussion round (MaxRounds=1) has no future discussion round -> must return ErrSteerQueue!
	if err := conn.Steer(driver.Input{Text: "最后一轮插话"}); !errors.Is(err, driver.ErrSteerQueue) {
		t.Fatalf("expected ErrSteerQueue on last discussion round, got %v", err)
	}
	fb.complete(pA, "R1-A\n<!-- discussion-meta -->\nSTANCE: A\nSTATUS: CONTINUE", 20, 0.01)
	fb.complete(pB, "R1-B\n<!-- discussion-meta -->\nSTANCE: B\nSTATUS: CONTINUE", 20, 0.01)

	chair := <-inSynth
	time.Sleep(20 * time.Millisecond)

	// Steering during synthesis cannot be consumed -> must return ErrSteerQueue!
	if err := conn.Steer(driver.Input{Text: "这条插话绝不能被静默丢弃"}); !errors.Is(err, driver.ErrSteerQueue) {
		t.Fatalf("expected ErrSteerQueue during synthesis, got %v", err)
	}
	fb.complete(chair, "总结完成", 20, 0.01)
	_, end := collectUntilTurnEnd(t, conn)
	if end.Err != nil {
		t.Fatal(end.Err)
	}

	// Steering during single-direct (@Bob) must also return ErrSteerQueue!
	directStarted := make(chan *fakeParticipant, 1)
	fb.onSend = func(p *fakeParticipant, _ string, _ int64) {
		directStarted <- p
	}
	_ = conn.Send(driver.Input{Text: "@Bob 单独提问"})
	bob := <-directStarted
	time.Sleep(20 * time.Millisecond)
	if err := conn.Steer(driver.Input{Text: "单人定向插话"}); !errors.Is(err, driver.ErrSteerQueue) {
		t.Fatalf("expected ErrSteerQueue during single-direct, got %v", err)
	}
	fb.complete(bob, "Bob 单独回复", 20, 0.01)
	_, end2 := collectUntilTurnEnd(t, conn)
	if end2.Err != nil {
		t.Fatal(end2.Err)
	}
}

// Defect 7: NormalizeAndValidateConfig must clear client-supplied Session and LastSeenRev.
func TestDefect7_NormalizeClearsClientSessionAndCursor(t *testing.T) {
	cfg, err := NormalizeAndValidateConfig(&nodev1.DiscussionConfig{
		Preset: "committee",
		Participants: []*nodev1.DiscussionParticipant{
			{Agent: "claude", Name: "A", Session: "sessions/victim", LastSeenRev: 42, SeenEntryIds: []string{"e1"}},
			{Agent: "codex", Name: "B", Session: "sessions/victim2", LastSeenRev: 99, SeenEntryIds: []string{"e2"}},
		},
	}, mustBuiltinMode(t, "committee"), "local", func(id string) (string, error) { return id, nil })
	if err != nil {
		t.Fatal(err)
	}
	for _, p := range cfg.Participants {
		if p.Session != "" {
			t.Errorf("participant %s kept client-supplied session %q", p.Id, p.Session)
		}
		if p.LastSeenRev != 0 {
			t.Errorf("participant %s kept client-supplied last_seen_rev %d", p.Id, p.LastSeenRev)
		}
		if len(p.SeenEntryIds) != 0 {
			t.Errorf("participant %s kept client-supplied seen_entry_ids %v", p.Id, p.SeenEntryIds)
		}
	}
}

// Defect 8a & 8b: LastSeenRev must NOT advance if Send/Watch fails, and must
// reset to 0 if a participant's child session is deleted and recreated.
func TestDefect8_CursorSemanticsOnFailureAndRecreation(t *testing.T) {
	t.Run("cursor does not advance on Send failure", func(t *testing.T) {
		fb := newFakeBackend()
		cfg := &nodev1.DiscussionConfig{
			Preset: "committee",
			Participants: []*nodev1.DiscussionParticipant{
				{Id: "p1", Name: "Alice", Agent: "claude", Role: "member"},
				{Id: "p2", Name: "Bob", Agent: "codex", Role: "member"},
			},
			ChairParticipantId: "p1",
			MaxRounds:          3,
		}
		failP2Round2 := true
		var mu sync.Mutex
		var p2Round3Prompt string
		fb.onSend = func(p *fakeParticipant, text string, _ int64) {
			if p.spec.ParticipantID == "p2" && strings.Contains(text, `round="3"`) {
				mu.Lock()
				p2Round3Prompt = text
				mu.Unlock()
			}
			if strings.Contains(text, `phase="主席总结"`) {
				fb.complete(p, "总结", 10, 0.01)
				return
			}
			fb.complete(p, fmt.Sprintf("%s-reply-%d\n<!-- discussion-meta -->\nSTANCE: %s-%d\nSTATUS: CONTINUE", p.spec.ParticipantID, p.turnSeq, p.spec.ParticipantID, p.turnSeq), 10, 0.01)
		}
		// Wrap fakeBackend to fail p2 on round 2 Send.
		wfb := &sendFailBackend{
			fakeBackend: fb,
			failSend: func(p *fakeParticipant, text string) error {
				mu.Lock()
				defer mu.Unlock()
				if p.spec.ParticipantID == "p2" && strings.Contains(text, `round="2"`) && failP2Round2 {
					failP2Round2 = false
					return errors.New("simulated send failure")
				}
				return nil
			},
		}

		conn, err := newTestConn(t, Options{RoomSession: "sessions/c8a", Workspace: "workspaces/1", Config: cfg, Backend: wfb})
		if err != nil {
			t.Fatal(err)
		}
		defer conn.Close()
		fb.conn = conn

		_ = conn.Send(driver.Input{Text: "测试游标失败回退"})
		_, end := collectUntilTurnEnd(t, conn)
		if end.Err != nil {
			t.Fatal(end.Err)
		}
		mu.Lock()
		got := p2Round3Prompt
		mu.Unlock()
		if !strings.Contains(got, "p1-reply-1") {
			t.Fatalf("p2 round 3 missed p1's round-1 entry after round-2 Send failure; prompt:\n%s", got)
		}
	})

	t.Run("recreated participant resets cursor to 0", func(t *testing.T) {
		fb := newFakeBackend()
		cfg := &nodev1.DiscussionConfig{
			Preset: "committee",
			Participants: []*nodev1.DiscussionParticipant{
				{Id: "p1", Name: "Alice", Agent: "claude", Role: "member"},
				{Id: "p2", Name: "Bob", Agent: "codex", Role: "member"},
			},
			ChairParticipantId: "p1",
			MaxRounds:          2,
		}
		var runCount int
		var mu sync.Mutex
		var p2Run2Prompt string
		fb.onSend = func(p *fakeParticipant, text string, _ int64) {
			mu.Lock()
			rc := runCount
			if rc == 2 && p.spec.ParticipantID == "p2" {
				p2Run2Prompt = text
			}
			mu.Unlock()
			if strings.Contains(text, `phase="主席总结"`) {
				fb.complete(p, fmt.Sprintf("第%d次总结", rc), 10, 0.01)
				return
			}
			fb.complete(p, fmt.Sprintf("Run%d-%s\n<!-- discussion-meta -->\nSTANCE: %s-%d\nSTATUS: CONTINUE", rc, p.spec.ParticipantID, p.spec.ParticipantID, rc), 10, 0.01)
		}

		conn, err := newTestConn(t, Options{RoomSession: "sessions/c8b", Workspace: "workspaces/1", Config: cfg, Backend: fb})
		if err != nil {
			t.Fatal(err)
		}
		defer conn.Close()
		fb.conn = conn

		// Run 1: p2 gets created and its LastSeenRev advances.
		mu.Lock()
		runCount = 1
		mu.Unlock()
		_ = conn.Send(driver.Input{Text: "议题1"})
		_, end1 := collectUntilTurnEnd(t, conn)
		if end1.Err != nil {
			t.Fatal(end1.Err)
		}

		// Delete p2's session so Run 2 must recreate it.
		fb.mu.Lock()
		for k, p := range fb.sessions {
			if p.spec.ParticipantID == "p2" {
				delete(fb.sessions, k)
			}
		}
		fb.mu.Unlock()

		// Run 2 with @Bob so VisibilityOthersDelta feeds history to the newly recreated session.
		mu.Lock()
		runCount = 2
		mu.Unlock()
		_ = conn.Send(driver.Input{Text: "@Bob 接着刚才的结论继续"})
		_, end2 := collectUntilTurnEnd(t, conn)
		if end2.Err != nil {
			t.Fatal(end2.Err)
		}
		mu.Lock()
		got := p2Run2Prompt
		mu.Unlock()
		if !strings.Contains(got, "Run1-p1") {
			t.Fatalf("recreated p2 did not receive earlier transcript (cursor not reset); prompt:\n%s", got)
		}
	})
}

type sendFailBackend struct {
	*fakeBackend
	failSend func(p *fakeParticipant, text string) error
}

func (b *sendFailBackend) Send(ctx context.Context, nodeID, session, text string, att []driver.Attachment) (int64, error) {
	b.mu.Lock()
	p := b.sessions[session]
	b.mu.Unlock()
	if err := b.failSend(p, text); err != nil {
		return 0, err
	}
	return b.fakeBackend.Send(ctx, nodeID, session, text, att)
}

// Defect 9: Failure while bubbling pending prompts must not silently hang the discussion.
func TestDefect9_ApprovalBubblingFailureDoesNotHangDiscussion(t *testing.T) {
	fb := newFakeBackend()
	cfg := &nodev1.DiscussionConfig{
		Preset: "committee",
		Participants: []*nodev1.DiscussionParticipant{
			{Id: "p1", Name: "Alice", Agent: "claude", Role: "member"},
			{Id: "p2", Name: "Bob", Agent: "codex", Role: "member"},
		},
		ChairParticipantId: "p1",
		MaxRounds:          1,
	}

	readErrFB := &readErrBackend{fakeBackend: fb}
	fb.onSend = func(p *fakeParticipant, text string, _ int64) {
		if strings.Contains(text, `phase="主席总结"`) {
			fb.complete(p, "总结完成", 10, 0.01)
			return
		}
		if p.spec.ParticipantID == "p2" {
			readErrFB.failForSession(p.session)
			fb.conn.DeliverWatch([]*nodev1.WatchCallback{{
				NodeId:  "local",
				Session: p.session,
				Outcome: nodev1.WatchOutcome_WATCH_OUTCOME_NEEDS_INPUT,
			}})
			return
		}
		fb.complete(p, "Alice 发言\n<!-- discussion-meta -->\nSTANCE: A\nSTATUS: CONTINUE", 10, 0.01)
	}

	conn, err := newTestConn(t, Options{RoomSession: "sessions/d9", Workspace: "workspaces/1", Config: cfg, Backend: readErrFB})
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	fb.conn = conn

	_ = conn.Send(driver.Input{Text: "测试审批冒泡失败不卡死"})
	_, end := collectUntilTurnEnd(t, conn)
	if end.Err != nil {
		t.Fatalf("expected discussion to recover after p2 approval bubbling failure, got: %v", end.Err)
	}
}

type readErrBackend struct {
	*fakeBackend
	errMu  sync.Mutex
	errSet map[string]bool
}

func (b *readErrBackend) failForSession(sess string) {
	b.errMu.Lock()
	if b.errSet == nil {
		b.errSet = make(map[string]bool)
	}
	b.errSet[sess] = true
	b.errMu.Unlock()
}

func (b *readErrBackend) ReadPendingPrompts(ctx context.Context, nodeID, session string) ([]*nodev1.WatchPrompt, error) {
	b.errMu.Lock()
	fail := b.errSet[session]
	b.errMu.Unlock()
	if fail {
		return nil, errors.New("simulated read pending prompts error")
	}
	return b.fakeBackend.ReadPendingPrompts(ctx, nodeID, session)
}

// Suspicious: meta.go must not drift byte offsets when Unicode characters change
// UTF-8 byte length under strings.ToLower (e.g., Turkish 'İ' 2 bytes -> "i\u0307" 3 bytes).
func TestSuspicious_MetaUnicodeCaseLengthChange(t *testing.T) {
	// 5 copies of 'İ' grow by +5 bytes under strings.ToLower, causing ToLower-indexed slicing to cut into the body or marker!
	input := "İİİİİ 方案分析完成。\n\n<!-- discussion-meta -->\nSTANCE: 采用方案A\nCONFIDENCE: high\nSTATUS: PASS"
	got := ParseMeta(input)
	if got.Body != "İİİİİ 方案分析完成。" {
		t.Fatalf("Body corrupted by Unicode case length change: got %q, want %q", got.Body, "İİİİİ 方案分析完成。")
	}
	if got.Stance != "采用方案A" || got.Confidence != "high" || got.Status != nodev1.DiscussionVoteStatus_DISCUSSION_VOTE_STATUS_PASS {
		t.Fatalf("unexpected parsed meta: %+v", got)
	}
}

// Suspicious: mention parsing with Chinese immediately after ASCII name and deterministic tie-break.
func TestSuspicious_MentionsChineseSuffixAndStableTieBreak(t *testing.T) {
	ps := []*nodev1.DiscussionParticipant{
		{Id: "p1", Name: "Claude"},
		{Id: "p2", Name: "Codex"},
	}
	if got := ParseMentions("@Claude请帮我分析一下", ps); len(got) != 1 || got[0] != "p1" {
		t.Fatalf("expected [p1] for '@Claude请帮我分析一下', got %v", got)
	}
	if got := ParseMentions("@ClaudeCode 不应匹配", ps); len(got) != 0 {
		t.Fatalf("expected [] for '@ClaudeCode', got %v", got)
	}
	// Tie-break: p1.Name == p2.Id ("p2"); Name should win deterministically over Id.
	tiePS := []*nodev1.DiscussionParticipant{
		{Id: "p1", Name: "p2"},
		{Id: "p2", Name: "Other"},
	}
	if got := ParseMentions("@p2 请看", tiePS); len(got) != 1 || got[0] != "p1" {
		t.Fatalf("expected name match [p1] over id [p2], got %v", got)
	}
}

// Suspicious: single-direct target init failure must fail explicitly instead of
// silently finishing with nil error and zero replies.
func TestSuspicious_SingleDirectTargetInitFailureReturnsError(t *testing.T) {
	fb := newFakeBackend()
	fb.createErrFor["p2"] = errors.New("codex unavailable")
	cfg := &nodev1.DiscussionConfig{
		Preset: "committee",
		Participants: []*nodev1.DiscussionParticipant{
			{Id: "p1", Name: "Alice", Agent: "claude", Role: "member"},
			{Id: "p2", Name: "Bob", Agent: "codex", Role: "member"},
		},
		ChairParticipantId: "p1",
	}
	conn, err := newTestConn(t, Options{RoomSession: "sessions/direct-fail", Workspace: "workspaces/1", Config: cfg, Backend: fb})
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	fb.conn = conn

	_ = conn.Send(driver.Input{Text: "@Bob 单独回答"})
	_, end := collectUntilTurnEnd(t, conn)
	if end.Err == nil {
		t.Fatal("expected explicit error when single-direct target fails initialization, got nil")
	}
}

// Suspicious: ExitPlanMode (PROMPT_KIND_PLAN) must keep PROMPT_KIND_PLAN on the
// proxy prompt and block execution/allow in read-only discussion rooms.
func TestSuspicious_PlanPromptPreservesKindAndBlocksExecutionInReadOnlyRoom(t *testing.T) {
	fb := newFakeBackend()
	cfg := &nodev1.DiscussionConfig{
		Preset: "committee",
		Participants: []*nodev1.DiscussionParticipant{
			{Id: "p1", Name: "Alice", Agent: "claude", Role: "member"},
			{Id: "p2", Name: "Bob", Agent: "codex", Role: "member"},
		},
		ChairParticipantId: "p1",
		MaxRounds:          1,
	}
	fb.onSend = func(p *fakeParticipant, text string, _ int64) {
		if strings.Contains(text, `phase="主席总结"`) {
			fb.complete(p, "总结", 10, 0.01)
			return
		}
		if p.spec.ParticipantID == "p1" {
			fb.needsInput(p, &nodev1.WatchPrompt{
				ItemId: "plan-1",
				Kind:   nodev1.PromptKind_PROMPT_KIND_PLAN,
				Title:  "执行计划",
				Body:   "修改 server/a.go",
				Options: []*nodev1.PromptOption{
					{Id: "allow", Label: "批准并执行", Kind: nodev1.PromptOptionKind_PROMPT_OPTION_KIND_ALLOW_ONCE},
					{Id: "deny", Label: "拒绝", Kind: nodev1.PromptOptionKind_PROMPT_OPTION_KIND_DENY},
				},
			})
			return
		}
		fb.complete(p, "Bob\n<!-- discussion-meta -->\nSTANCE: B\nSTATUS: PASS", 10, 0.01)
	}

	conn, err := newTestConn(t, Options{RoomSession: "sessions/plan-ro", Workspace: "workspaces/1", Config: cfg, Backend: fb})
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	fb.conn = conn

	_ = conn.Send(driver.Input{Text: "计划只读守卫"})
	var proxyItem *nodev1.Item
	deadline := time.After(3 * time.Second)
	for proxyItem == nil {
		select {
		case ev := <-conn.Events():
			if u, ok := ev.(driver.Upsert); ok && u.Item.GetPrompt() != nil && u.Item.GetPrompt().State == nodev1.PromptState_PROMPT_STATE_PENDING {
				proxyItem = u.Item
			}
		case <-deadline:
			t.Fatal("timed out waiting for proxied plan prompt")
		}
	}
	if proxyItem.GetPrompt().Kind != nodev1.PromptKind_PROMPT_KIND_PLAN {
		t.Fatalf("proxied prompt kind = %v, want PROMPT_KIND_PLAN", proxyItem.GetPrompt().Kind)
	}
	// Attempting to approve/execute a plan in a read-only discussion room must be rejected!
	if err := conn.Answer(proxyItem, "allow", ""); err == nil {
		t.Fatal("expected approving ExitPlanMode in read-only discussion room to be rejected")
	}
	// Denying is permitted and forwarded to the child session.
	if err := conn.Answer(proxyItem, "deny", "保持只读"); err != nil {
		t.Fatalf("expected denying plan prompt to succeed, got %v", err)
	}
}

// Defect 2b: WaitIdle errors during /summarize must surface via finishRun(err) instead of being swallowed.
func TestDefect2_WaitIdleErrorBubblesOnSummarize(t *testing.T) {
	fb := newFakeBackend()
	cfg := &nodev1.DiscussionConfig{
		Preset: "committee",
		Participants: []*nodev1.DiscussionParticipant{
			{Id: "p1", Name: "Alice", Agent: "claude", Role: "member"},
			{Id: "p2", Name: "Bob", Agent: "codex", Role: "member"},
		},
		ChairParticipantId: "p1",
		MaxRounds:          2,
	}
	dispatched := make(chan struct{}, 2)
	fb.onSend = func(_ *fakeParticipant, _ string, _ int64) {
		dispatched <- struct{}{}
	}
	wfb := &waitIdleErrBackend{fakeBackend: fb, err: errors.New("chair still busy")}
	conn, err := newTestConn(t, Options{RoomSession: "sessions/wait-err", Workspace: "workspaces/1", Config: cfg, Backend: wfb})
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	fb.conn = conn

	_ = conn.Send(driver.Input{Text: "议题"})
	<-dispatched
	<-dispatched
	time.Sleep(20 * time.Millisecond)

	if err := conn.Steer(driver.Input{Text: "/summarize"}); err != nil {
		t.Fatalf("Steer(/summarize): %v", err)
	}
	_, end := collectUntilTurnEnd(t, conn)
	if end.Err == nil || !strings.Contains(end.Err.Error(), "chair still busy") {
		t.Fatalf("expected WaitIdle error to surface on TurnEnded, got %v", end.Err)
	}
}

type waitIdleErrBackend struct {
	*fakeBackend
	err error
}

func (b *waitIdleErrBackend) WaitIdle(_ context.Context, _, _ string, _ time.Duration) error {
	return b.err
}

// Suspicious: Interrupted speakers must still have their spent token/cost usage accumulated.
func TestSuspicious_InterruptedSpeakerUsageAccumulated(t *testing.T) {
	fb := newFakeBackend()
	cfg := &nodev1.DiscussionConfig{
		Preset: "committee",
		Participants: []*nodev1.DiscussionParticipant{
			{Id: "p1", Name: "Alice", Agent: "claude", Role: "member"},
			{Id: "p2", Name: "Bob", Agent: "codex", Role: "member"},
		},
		ChairParticipantId: "p1",
		MaxRounds:          2,
	}
	dispatched := make(chan *fakeParticipant, 2)
	fb.onSend = func(p *fakeParticipant, text string, _ int64) {
		if strings.Contains(text, `phase="主席总结"`) {
			fb.complete(p, "总结", 10, 0.01)
			return
		}
		// Simulate partial token/cost spent before interruption.
		fb.mu.Lock()
		p.usage.TotalInputTokens += 200
		p.usage.CostUsd += 0.05
		fb.mu.Unlock()
		dispatched <- p
	}
	conn, err := newTestConn(t, Options{RoomSession: "sessions/int-usage", Workspace: "workspaces/1", Config: cfg, Backend: fb})
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	fb.conn = conn

	_ = conn.Send(driver.Input{Text: "统计中断用量"})
	<-dispatched
	<-dispatched
	time.Sleep(20 * time.Millisecond)

	_ = conn.Interrupt()
	_, end := collectUntilTurnEnd(t, conn)
	if end.Usage.InputTokens != 400 || end.Usage.CostUSD < 0.099 {
		t.Fatalf("expected interrupted usage (400 input, $0.10), got %+v", end.Usage)
	}
}

// Suspicious: parallel=False dispatches multi-speaker ask sequentially.
func TestSuspicious_SequentialPhaseDispatchesOneByOne(t *testing.T) {
	fb := newFakeBackend()
	seqMode := &nodev1.DiscussionMode{
		Id:    "seq-test",
		Title: "顺序测试",
		Roles: []*nodev1.DiscussionRole{{Id: "member", Label: "成员", MinCount: 2}},
		Defaults: &nodev1.DiscussionBudget{
			MaxRounds: 1,
		},
		Script: "seq.star",
		ScriptSource: `
def run(room):
    room.stage("顺序发言")
    room.ask(room.participants, "依次发言", see = "new", parallel = False)
`,
	}
	cfg := &nodev1.DiscussionConfig{
		Preset: "seq-test",
		Participants: []*nodev1.DiscussionParticipant{
			{Id: "p1", Name: "Alice", Agent: "claude", Role: "member"},
			{Id: "p2", Name: "Bob", Agent: "codex", Role: "member"},
		},
		ChairParticipantId: "p1",
		MaxRounds:          1,
		ModeSnapshot:       seqMode,
	}
	conn, err := newTestConn(t, Options{RoomSession: "sessions/seq", Workspace: "workspaces/1", Config: cfg, Backend: fb})
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	fb.conn = conn

	var mu sync.Mutex
	var order []string
	var p2Prompt string
	fb.onSend = func(p *fakeParticipant, text string, _ int64) {
		mu.Lock()
		order = append(order, p.spec.ParticipantID)
		if p.spec.ParticipantID == "p2" {
			p2Prompt = text
		}
		mu.Unlock()
		time.Sleep(20 * time.Millisecond)
		fb.complete(p, "SEQ-"+p.spec.ParticipantID+"\n<!-- discussion-meta -->\nSTANCE: ok\nSTATUS: PASS", 10, 0.01)
	}

	_ = conn.Send(driver.Input{Text: "顺序测试"})
	_, end := collectUntilTurnEnd(t, conn)
	if end.Err != nil {
		t.Fatal(end.Err)
	}
	mu.Lock()
	defer mu.Unlock()
	if len(order) != 2 || order[0] != "p1" || order[1] != "p2" {
		t.Fatalf("expected sequential order [p1 p2], got %v", order)
	}
	if !strings.Contains(p2Prompt, "SEQ-p1") {
		t.Fatalf("expected sequential speaker p2 to see p1's entry, prompt:\n%s", p2Prompt)
	}
}
