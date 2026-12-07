package discussion

import (
	"fmt"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	nodev1 "github.com/kheesu/tether/server/gen/tether/node/v1"
	"github.com/kheesu/tether/server/node/driver"
)

func customScriptMode(id, script string, roles []*nodev1.DiscussionRole, maxRounds int32) *nodev1.DiscussionMode {
	return &nodev1.DiscussionMode{
		Id:    id,
		Title: id,
		Roles: roles,
		Defaults: &nodev1.DiscussionBudget{
			MaxRounds:      maxRounds,
			MaxWallSeconds: 600,
		},
		Script:       id + ".star",
		ScriptSource: script,
	}
}

// 1. see 函数形式：暗信息事后通过 "new" 补发
func TestScriptSeeFnAndHiddenReveal(t *testing.T) {
	mode := customScriptMode("red-blue", `
def run(room):
    red, blue = room.by_role("red"), room.by_role("blue")
    room.stage("红队暗探")
    room.ask(red, "秘密探测", see = "none")
    room.stage("蓝队盲审")
    room.ask(blue, "独立盲审", see = lambda p: [e for e in room.entries if e.participant.role == "blue"])
    room.stage("攻防对质")
    room.ask(blue, "看到红队暗探后回应", see = "new")
`, []*nodev1.DiscussionRole{
		{Id: "red", Label: "红队", MinCount: 1},
		{Id: "blue", Label: "蓝队", MinCount: 1},
	}, 5)

	fb := newFakeBackend()
	var mu sync.Mutex
	var bluePrompts []string
	fb.onSend = func(p *fakeParticipant, text string, _ int64) {
		if p.spec.ParticipantID == "p2" {
			mu.Lock()
			bluePrompts = append(bluePrompts, text)
			mu.Unlock()
		}
		if p.spec.ParticipantID == "p1" {
			fb.complete(p, "SECRET-RED-VULN", 20, 0.01)
			return
		}
		fb.complete(p, "BLUE-REPLY", 20, 0.01)
	}

	cfg := &nodev1.DiscussionConfig{
		Preset: "red-blue",
		Participants: []*nodev1.DiscussionParticipant{
			{Id: "p1", Name: "Red", Agent: "claude", Role: "red"},
			{Id: "p2", Name: "Blue", Agent: "codex", Role: "blue"},
		},
		ChairParticipantId: "p1",
		MaxRounds:          5,
		ModeSnapshot:       mode,
	}
	conn, err := NewConn(Options{RoomSession: "sessions/rb", Workspace: "workspaces/1", Config: cfg, Backend: fb})
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	fb.conn = conn

	if err := conn.Send(driver.Input{Text: "审计认证模块"}); err != nil {
		t.Fatal(err)
	}
	_, end := collectUntilTurnEnd(t, conn)
	if end.Err != nil {
		t.Fatalf("unexpected error: %v", end.Err)
	}

	mu.Lock()
	defer mu.Unlock()
	if len(bluePrompts) != 2 {
		t.Fatalf("expected 2 prompts to blue, got %d", len(bluePrompts))
	}
	if strings.Contains(bluePrompts[0], "SECRET-RED-VULN") {
		t.Fatalf("blue blind stage leaked red entry:\n%s", bluePrompts[0])
	}
	if !strings.Contains(bluePrompts[1], "SECRET-RED-VULN") {
		t.Fatalf("blue reveal stage missed red entry via see='new':\n%s", bluePrompts[1])
	}
}

// 2. 预算耗尽进 finale
func TestScriptBudgetExhaustedRunsFinale(t *testing.T) {
	mode := customScriptMode("loop-budget", `
def run(room):
    room.stage("循环")
    while True:
        room.ask(room.participants, "继续讨论")

def finale(room):
    room.stage("最终汇总")
    room.ask(room.chair, "输出汇总", see = "all")
`, []*nodev1.DiscussionRole{
		{Id: "member", Label: "成员", MinCount: 2},
	}, 2)

	fb := newFakeBackend()
	fb.onSend = func(p *fakeParticipant, text string, seq int64) {
		if strings.Contains(text, `phase="最终汇总"`) {
			fb.complete(p, "预算触发的总结", 20, 0.01)
			return
		}
		fb.complete(p, fmt.Sprintf("reply-%s-%d", p.spec.ParticipantID, seq), 20, 0.01)
	}

	cfg := &nodev1.DiscussionConfig{
		Preset: "loop-budget",
		Participants: []*nodev1.DiscussionParticipant{
			{Id: "p1", Name: "A", Agent: "claude", Role: "member"},
			{Id: "p2", Name: "B", Agent: "codex", Role: "member"},
		},
		ChairParticipantId: "p1",
		MaxRounds:          2,
		ModeSnapshot:       mode,
	}
	conn, err := NewConn(Options{RoomSession: "sessions/budget", Workspace: "workspaces/1", Config: cfg, Backend: fb})
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	fb.conn = conn

	_ = conn.Send(driver.Input{Text: "预算测试"})
	events, end := collectUntilTurnEnd(t, conn)
	if end.Err != nil {
		t.Fatalf("unexpected error: %v", end.Err)
	}
	var entries []*nodev1.DiscussionEntry
	for _, ev := range events {
		if u, ok := ev.(driver.Upsert); ok && u.Item.GetDiscussion() != nil {
			entries = append(entries, u.Item.GetDiscussion())
		}
	}
	// 2 rounds * 2 participants + 1 finale = 5 entries.
	if len(entries) != 5 {
		t.Fatalf("got %d entries, want 5", len(entries))
	}
	last := entries[len(entries)-1]
	if last.Kind != nodev1.DiscussionEntryKind_DISCUSSION_ENTRY_KIND_SYNTHESIS || last.StageName != "最终汇总" {
		t.Fatalf("unexpected finale entry: %+v", last)
	}
}

// 3. /summarize 进 finale
func TestScriptSummarizeRunsFinale(t *testing.T) {
	mode := customScriptMode("sum-mode", `
def run(room):
    room.stage("首轮")
    room.ask(room.participants, "发言", see = "none")
    room.stage("第二轮")
    room.ask(room.participants, "等待总结")

def finale(room):
    room.stage("提前收尾")
    room.ask(room.chair, "收尾", see = "all")
`, []*nodev1.DiscussionRole{
		{Id: "member", Label: "成员", MinCount: 2},
	}, 4)

	fb := newFakeBackend()
	inSecond := make(chan struct{}, 2)
	fb.onSend = func(p *fakeParticipant, text string, _ int64) {
		switch {
		case strings.Contains(text, `phase="首轮"`):
			fb.complete(p, "首轮内容-"+p.spec.ParticipantID, 10, 0.01)
		case strings.Contains(text, `phase="第二轮"`):
			inSecond <- struct{}{}
		case strings.Contains(text, `phase="提前收尾"`):
			fb.complete(p, "提前收尾完成", 10, 0.01)
		}
	}

	cfg := &nodev1.DiscussionConfig{
		Preset: "sum-mode",
		Participants: []*nodev1.DiscussionParticipant{
			{Id: "p1", Name: "A", Agent: "claude", Role: "member"},
			{Id: "p2", Name: "B", Agent: "codex", Role: "member"},
		},
		ChairParticipantId: "p1",
		MaxRounds:          4,
		ModeSnapshot:       mode,
	}
	conn, err := NewConn(Options{RoomSession: "sessions/sum", Workspace: "workspaces/1", Config: cfg, Backend: fb})
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	fb.conn = conn

	_ = conn.Send(driver.Input{Text: "测试提前总结"})
	<-inSecond
	<-inSecond
	if err := conn.Steer(driver.Input{Text: "/summarize"}); err != nil {
		t.Fatalf("Steer(/summarize): %v", err)
	}
	events, end := collectUntilTurnEnd(t, conn)
	if end.Err != nil {
		t.Fatalf("unexpected error: %v", end.Err)
	}
	var gotFinale string
	for _, ev := range events {
		if u, ok := ev.(driver.Upsert); ok {
			if e := u.Item.GetDiscussion(); e != nil && e.Kind == nodev1.DiscussionEntryKind_DISCUSSION_ENTRY_KIND_SYNTHESIS {
				gotFinale = e.Text
			}
		}
	}
	if gotFinale != "提前收尾完成" {
		t.Fatalf("got finale %q, want 提前收尾完成", gotFinale)
	}
}

// 4. 脚本报错带回溯
func TestScriptRuntimeErrorWithBacktrace(t *testing.T) {
	mode := customScriptMode("boom-mode", `
def helper():
    return 1 // 0

def run(room):
    helper()
`, []*nodev1.DiscussionRole{
		{Id: "member", Label: "成员", MinCount: 2},
	}, 2)

	fb := newFakeBackend()
	cfg := &nodev1.DiscussionConfig{
		Preset: "boom-mode",
		Participants: []*nodev1.DiscussionParticipant{
			{Id: "p1", Name: "A", Agent: "claude", Role: "member"},
			{Id: "p2", Name: "B", Agent: "codex", Role: "member"},
		},
		ChairParticipantId: "p1",
		MaxRounds:          2,
		ModeSnapshot:       mode,
	}
	conn, err := NewConn(Options{RoomSession: "sessions/boom", Workspace: "workspaces/1", Config: cfg, Backend: fb})
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	fb.conn = conn

	_ = conn.Send(driver.Input{Text: "触发脚本异常"})
	_, end := collectUntilTurnEnd(t, conn)
	if end.Err == nil {
		t.Fatal("expected script error, got nil")
	}
	msg := end.Err.Error()
	if !strings.Contains(msg, "boom-mode.star:") || !strings.Contains(msg, "helper") {
		t.Fatalf("expected backtrace with file:line and helper frame, got:\n%s", msg)
	}
}

// 5. 取消能唤醒阻塞中的 ask
func TestScriptCancelWakesBlockedAsk(t *testing.T) {
	mode := customScriptMode("hang-ask", `
def run(room):
    room.stage("阻塞阶段")
    room.ask(room.participants, "永远不返回")
`, []*nodev1.DiscussionRole{
		{Id: "member", Label: "成员", MinCount: 2},
	}, 2)

	fb := newFakeBackend()
	started := make(chan struct{}, 2)
	fb.onSend = func(_ *fakeParticipant, _ string, _ int64) {
		started <- struct{}{}
	}
	cfg := &nodev1.DiscussionConfig{
		Preset: "hang-ask",
		Participants: []*nodev1.DiscussionParticipant{
			{Id: "p1", Name: "A", Agent: "claude", Role: "member"},
			{Id: "p2", Name: "B", Agent: "codex", Role: "member"},
		},
		ChairParticipantId: "p1",
		MaxRounds:          2,
		ModeSnapshot:       mode,
	}
	conn, err := NewConn(Options{RoomSession: "sessions/cancel-ask", Workspace: "workspaces/1", Config: cfg, Backend: fb})
	if err != nil {
		t.Fatal(err)
	}
	fb.conn = conn

	_ = conn.Send(driver.Input{Text: "测试取消"})
	<-started
	<-started

	if err := conn.Interrupt(); err != nil {
		t.Fatalf("Interrupt: %v", err)
	}
	_, end := collectUntilTurnEnd(t, conn)
	if end.Err != nil {
		t.Fatalf("expected clean interrupt, got %v", end.Err)
	}

	closed := make(chan struct{})
	go func() {
		_ = conn.Close()
		close(closed)
	}()
	select {
	case <-closed:
	case <-time.After(3 * time.Second):
		t.Fatal("Close() hung waiting for script goroutine")
	}
}

// 6. ask_user 选项回传给脚本
func TestScriptAskUserPassesChoiceToScript(t *testing.T) {
	mode := customScriptMode("ask-user-mode", `
def run(room):
    ans = room.ask_user("选择方向", options = ["方案A", "方案B"])
    room.stage("执行")
    room.ask(room.chair, "用户选择了：" + ans.choice, see = "none")
`, []*nodev1.DiscussionRole{
		{Id: "member", Label: "成员", MinCount: 2},
	}, 2)

	fb := newFakeBackend()
	var mu sync.Mutex
	var chairPrompt string
	fb.onSend = func(p *fakeParticipant, text string, _ int64) {
		mu.Lock()
		chairPrompt = text
		mu.Unlock()
		fb.complete(p, "按方案B执行完成", 10, 0.01)
	}

	cfg := &nodev1.DiscussionConfig{
		Preset: "ask-user-mode",
		Participants: []*nodev1.DiscussionParticipant{
			{Id: "p1", Name: "A", Agent: "claude", Role: "member"},
			{Id: "p2", Name: "B", Agent: "codex", Role: "member"},
		},
		ChairParticipantId: "p1",
		MaxRounds:          2,
		ModeSnapshot:       mode,
	}
	conn, err := NewConn(Options{RoomSession: "sessions/askuser", Workspace: "workspaces/1", Config: cfg, Backend: fb})
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	fb.conn = conn

	_ = conn.Send(driver.Input{Text: "问用户测试"})

	var promptItem *nodev1.Item
	deadline := time.After(3 * time.Second)
	for promptItem == nil {
		select {
		case ev := <-conn.Events():
			if u, ok := ev.(driver.Upsert); ok && u.Item.GetPrompt() != nil && u.Item.GetPrompt().State == nodev1.PromptState_PROMPT_STATE_PENDING {
				promptItem = u.Item
			}
		case <-deadline:
			t.Fatal("timed out waiting for ask_user prompt")
		}
	}
	p := promptItem.GetPrompt()
	if p.Kind != nodev1.PromptKind_PROMPT_KIND_QUESTION || len(p.Questions) != 1 || len(p.Questions[0].Choices) != 2 {
		t.Fatalf("unexpected ask_user prompt shape: %+v", p)
	}
	p.Questions[0].Answer = []string{"方案B"}
	if err := conn.Answer(promptItem, "allow", ""); err != nil {
		t.Fatalf("conn.Answer: %v", err)
	}

	_, end := collectUntilTurnEnd(t, conn)
	if end.Err != nil {
		t.Fatalf("unexpected error: %v", end.Err)
	}
	mu.Lock()
	got := chairPrompt
	mu.Unlock()
	if !strings.Contains(got, "用户选择了：方案B") {
		t.Fatalf("chair prompt did not receive ask_user choice:\n%s", got)
	}
}

// Regression 1: single-direct (@one) hitting wall clock ends cleanly once.
func TestScriptSingleDirectWallTimeoutEndsRun(t *testing.T) {
	var mu sync.Mutex
	now := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	clk := func() time.Time { mu.Lock(); defer mu.Unlock(); return now }
	mode := customScriptMode("sw", `
def run(room):
    room.ask(room.participants, "r1")
`, []*nodev1.DiscussionRole{{Id: "member", Label: "成员", MinCount: 2}}, 5)

	fb := newFakeBackend()
	fb.onSend = func(_ *fakeParticipant, _ string, _ int64) {
		mu.Lock()
		now = now.Add(5 * time.Second)
		mu.Unlock()
	}
	cfg := &nodev1.DiscussionConfig{
		Preset: "sw",
		Participants: []*nodev1.DiscussionParticipant{
			{Id: "p1", Name: "A", Agent: "claude", Role: "member"},
			{Id: "p2", Name: "B", Agent: "codex", Role: "member"},
		},
		ChairParticipantId: "p1",
		MaxRounds:          5,
		MaxWallSeconds:     2,
		ModeSnapshot:       mode,
	}
	conn, err := NewConn(Options{RoomSession: "sessions/sw", Workspace: "w", Config: cfg, Backend: fb, Clock: clk})
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	fb.conn = conn

	_ = conn.Send(driver.Input{Text: "@B 你好"})
	evs, end := collectUntilTurnEnd(t, conn)
	if end.Err != nil {
		t.Fatalf("unexpected error: %v", end.Err)
	}
	var notices int
	for _, ev := range evs {
		if u, ok := ev.(driver.Upsert); ok && u.Item.GetNotice() != nil && strings.Contains(u.Item.GetNotice().Text, "耗时上限") {
			notices++
		}
	}
	if notices != 1 {
		t.Fatalf("wall-timeout notices = %d, want 1", notices)
	}
}

// Regression 2: ask_user answer racing with /summarize never deadlocks loop or Close.
func TestScriptAskUserSummarizeRaceNoDeadlock(t *testing.T) {
	roles := []*nodev1.DiscussionRole{{Id: "member", Label: "成员", MinCount: 2}}
	for i := range 20 {
		mode := customScriptMode("au", `
def run(room):
    room.ask(room.participants, "r1")
    room.ask_user("q?", options = ["a", "b"])
    room.ask(room.participants, "r2")

def finale(room):
    room.ask(room.chair, "sum")
`, roles, 5)
		fb := newFakeBackend()
		fb.onSend = func(p *fakeParticipant, _ string, _ int64) { fb.complete(p, "ok", 10, 0.01) }
		cfg := &nodev1.DiscussionConfig{
			Preset: "au",
			Participants: []*nodev1.DiscussionParticipant{
				{Id: "p1", Name: "A", Agent: "claude", Role: "member"},
				{Id: "p2", Name: "B", Agent: "codex", Role: "member"},
			},
			ChairParticipantId: "p1",
			MaxRounds:          5,
			MaxWallSeconds:     600,
			ModeSnapshot:       mode,
		}
		conn, err := NewConn(Options{RoomSession: "sessions/au", Workspace: "w", Config: cfg, Backend: fb})
		if err != nil {
			t.Fatal(err)
		}
		fb.conn = conn
		_ = conn.Send(driver.Input{Text: "topic"})
		deadline := time.After(3 * time.Second)
	waitPrompt:
		for {
			select {
			case ev := <-conn.Events():
				if u, ok := ev.(driver.Upsert); ok && u.Item.GetPrompt() != nil &&
					u.Item.GetPrompt().State == nodev1.PromptState_PROMPT_STATE_PENDING &&
					strings.HasPrefix(u.Item.Id, "askuser-") {
					break waitPrompt
				}
			case <-deadline:
				t.Fatalf("iter %d: timed out waiting for ask_user prompt", i)
			}
		}
		conn.proxyMu.Lock()
		steerDone := make(chan error, 1)
		go func() { steerDone <- conn.Steer(driver.Input{Text: "/summarize"}) }()
		time.Sleep(15 * time.Millisecond)
		up := conn.userPrompt
		conn.userPrompt = nil
		conn.userAnswerCh <- userAnswerEvent{itemID: up.itemID, answer: askUserAnswer{choice: "a", text: "a"}}
		conn.proxyMu.Unlock()
		if err := <-steerDone; err != nil {
			t.Fatalf("iter %d: Steer(/summarize): %v", i, err)
		}

		_, end := collectUntilTurnEnd(t, conn)
		if end.Err != nil {
			t.Fatalf("iter %d: unexpected error: %v", i, end.Err)
		}
		closed := make(chan struct{})
		go func() { _ = conn.Close(); close(closed) }()
		select {
		case <-closed:
		case <-time.After(2 * time.Second):
			t.Fatalf("iter %d: Close() hung", i)
		}
	}
}

// Regression 4: steer accepted during the last ask without finale is handed back on TurnEnded.
func TestScriptUnconsumedSteerReturnedOnTurnEnd(t *testing.T) {
	mode := customScriptMode("sd", `
def run(room):
    room.ask(room.participants, "r1")
`, []*nodev1.DiscussionRole{{Id: "member", Label: "成员", MinCount: 2}}, 5)
	fb := newFakeBackend()
	sent := make(chan struct{}, 2)
	release := make(chan struct{})
	fb.onSend = func(p *fakeParticipant, _ string, _ int64) {
		sent <- struct{}{}
		<-release
		fb.complete(p, "ok", 10, 0.01)
	}
	cfg := &nodev1.DiscussionConfig{
		Preset: "sd",
		Participants: []*nodev1.DiscussionParticipant{
			{Id: "p1", Name: "A", Agent: "claude", Role: "member"},
			{Id: "p2", Name: "B", Agent: "codex", Role: "member"},
		},
		ChairParticipantId: "p1",
		MaxRounds:          5,
		MaxWallSeconds:     600,
		ModeSnapshot:       mode,
	}
	conn, err := NewConn(Options{RoomSession: "sessions/sd", Workspace: "w", Config: cfg, Backend: fb})
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	fb.conn = conn

	_ = conn.Send(driver.Input{Text: "topic"})
	<-sent
	<-sent
	if err := conn.Steer(driver.Input{Text: "MY-STEER"}); err != nil {
		t.Fatalf("Steer: %v", err)
	}
	close(release)
	_, end := collectUntilTurnEnd(t, conn)
	if end.Err != nil {
		t.Fatalf("unexpected error: %v", end.Err)
	}
	if !slices.Equal(end.UnconsumedSteers, []string{"MY-STEER"}) {
		t.Fatalf("UnconsumedSteers = %v, want [MY-STEER]", end.UnconsumedSteers)
	}
}

// Q1 engine test 1: committee discussion graph node kinds/counts and no active nodes at end.
func TestGraphCommitteeNodesAndNoActiveAtEnd(t *testing.T) {
	mode, ok := BuiltinMode("committee")
	if !ok {
		t.Fatal("builtin committee mode missing")
	}
	fb := newFakeBackend()
	fb.onSend = func(p *fakeParticipant, text string, _ int64) {
		switch {
		case strings.Contains(text, `phase="独立盲答"`):
			fb.complete(p, "独立方案\n<!-- discussion-meta -->\nSTANCE: 方案A\nCONFIDENCE: high\nSTATUS: CONTINUE", 10, 0.01)
		case strings.Contains(text, `phase="交叉质询"`):
			fb.complete(p, "无异议\n<!-- discussion-meta -->\nSTANCE: 方案A\nCONFIDENCE: high\nSTATUS: PASS", 10, 0.01)
		default:
			fb.complete(p, "主席最终定稿", 10, 0.01)
		}
	}
	cfg := &nodev1.DiscussionConfig{
		Preset: "committee",
		Participants: []*nodev1.DiscussionParticipant{
			{Id: "p1", Name: "Alice", Agent: "claude", Role: "member"},
			{Id: "p2", Name: "Bob", Agent: "codex", Role: "member"},
		},
		ChairParticipantId: "p1",
		MaxRounds:          3,
		ModeSnapshot:       mode,
	}
	conn, err := NewConn(Options{RoomSession: "sessions/graph-comm", Workspace: "w", Config: cfg, Backend: fb})
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	fb.conn = conn

	_ = conn.Send(driver.Input{Text: "评审缓存架构"})
	evs, end := collectUntilTurnEnd(t, conn)
	if end.Err != nil {
		t.Fatalf("unexpected error: %v", end.Err)
	}

	var lastGraph *nodev1.DiscussionGraph
	var graphID string
	for _, ev := range evs {
		if u, ok := ev.(driver.Upsert); ok && u.Item.GetDiscussionGraph() != nil {
			if graphID == "" {
				graphID = u.Item.Id
			} else if graphID != u.Item.Id {
				t.Fatalf("graph item id changed from %q to %q", graphID, u.Item.Id)
			}
			lastGraph = u.Item.GetDiscussionGraph()
		}
	}
	if lastGraph == nil {
		t.Fatal("expected DiscussionGraph upsert")
	}
	if lastGraph.ActiveStage != -1 {
		t.Fatalf("ActiveStage = %d, want -1", lastGraph.ActiveStage)
	}
	if wantStages := []string{"独立盲答", "交叉质询", "主席总结"}; !slices.Equal(lastGraph.Stages, wantStages) {
		t.Fatalf("Stages = %v, want %v", lastGraph.Stages, wantStages)
	}
	if lastGraph.EntryCount != 5 {
		t.Fatalf("EntryCount = %d, want 5", lastGraph.EntryCount)
	}

	counts := make(map[string]int)
	for _, n := range lastGraph.Nodes {
		counts[n.Kind]++
		if n.State == "active" {
			t.Fatalf("unexpected active node in final graph: %+v", n)
		}
		if n.Kind == "entry" && (n.ItemId == "" || n.Session == "") {
			t.Fatalf("entry node missing item_id or session: %+v", n)
		}
	}
	if counts["topic"] != 1 || counts["stage"] != 3 || counts["group"] != 0 || counts["entry"] != 5 {
		t.Fatalf("unexpected node counts: %v", counts)
	}
}

// Q1 engine test 2: link, mark, and @-inferred reply edges (skipping self-mention).
func TestGraphLinkMarkAndReplyEdges(t *testing.T) {
	mode := customScriptMode("graph-prims", `
def run(room):
    room.stage("首轮")
    r1 = room.ask(room.participants, "陈述", see = "none", group = "Alice vs Bob")
    room.stage("互评")
    r2 = room.ask(room.participants, "点评", see = "new")
    room.link(r1[0], r2[0], label = "晋级", kind = "advance")
    room.mark(r1[0], "winner")
    room.mark(r1[1], "eliminated")
`, []*nodev1.DiscussionRole{{Id: "member", Label: "成员", MinCount: 2}}, 4)

	fb := newFakeBackend()
	fb.onSend = func(p *fakeParticipant, text string, _ int64) {
		if strings.Contains(text, `phase="首轮"`) {
			fb.complete(p, "初轮观点-"+p.spec.ParticipantID, 10, 0.01)
			return
		}
		if p.spec.ParticipantID == "p1" {
			// Self-mention must NOT create a reply edge.
			fb.complete(p, "@Alice 我维持原观点", 10, 0.01)
			return
		}
		fb.complete(p, "@Alice 同意你的核心依据", 10, 0.01)
	}
	cfg := &nodev1.DiscussionConfig{
		Preset: "graph-prims",
		Participants: []*nodev1.DiscussionParticipant{
			{Id: "p1", Name: "Alice", Agent: "claude", Role: "member"},
			{Id: "p2", Name: "Bob", Agent: "codex", Role: "member"},
		},
		ChairParticipantId: "p1",
		MaxRounds:          4,
		ModeSnapshot:       mode,
	}
	conn, err := NewConn(Options{RoomSession: "sessions/graph-prims", Workspace: "w", Config: cfg, Backend: fb})
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	fb.conn = conn

	_ = conn.Send(driver.Input{Text: "图原语测试"})
	evs, end := collectUntilTurnEnd(t, conn)
	if end.Err != nil {
		t.Fatalf("unexpected error: %v", end.Err)
	}

	var graph *nodev1.DiscussionGraph
	for _, ev := range evs {
		if u, ok := ev.(driver.Upsert); ok && u.Item.GetDiscussionGraph() != nil {
			graph = u.Item.GetDiscussionGraph()
		}
	}
	if graph == nil {
		t.Fatal("expected DiscussionGraph upsert")
	}

	var hasGroup, hasWinner, hasEliminated bool
	byID := make(map[string]*nodev1.GraphNode, len(graph.Nodes))
	for _, n := range graph.Nodes {
		byID[n.Id] = n
		if n.Kind == "group" && n.Title == "Alice vs Bob" {
			hasGroup = true
		}
		if n.Kind == "entry" && n.Title == "Alice" && n.State == "winner" {
			hasWinner = true
		}
		if n.Kind == "entry" && n.Title == "Bob" && n.State == "eliminated" {
			hasEliminated = true
		}
	}
	if !hasGroup || !hasWinner || !hasEliminated {
		t.Fatalf("hasGroup=%v hasWinner=%v hasEliminated=%v, nodes=%+v", hasGroup, hasWinner, hasEliminated, graph.Nodes)
	}

	var hasAdvance, hasReply bool
	for _, e := range graph.Edges {
		switch e.Kind {
		case "advance":
			if e.Label == "晋级" && byID[e.From].Title == "Alice" && byID[e.To].Title == "Alice" {
				hasAdvance = true
			}
		case "reply":
			if byID[e.From].Title == byID[e.To].Title {
				t.Fatalf("unexpected self-reply edge: %+v", e)
			}
			if byID[e.From].Title == "Bob" && byID[e.To].Title == "Alice" {
				hasReply = true
			}
		}
	}
	if !hasAdvance || !hasReply {
		t.Fatalf("hasAdvance=%v hasReply=%v, edges=%+v", hasAdvance, hasReply, graph.Edges)
	}
}

// Q3 engine test: invalid WINNER from knockout judge triggers ask_user and advances user choice.
func TestKnockoutInvalidWinnerAsksUser(t *testing.T) {
	mode, ok := BuiltinMode("knockout")
	if !ok {
		t.Fatal("builtin knockout mode missing")
	}

	fb := newFakeBackend()
	fb.onSend = func(p *fakeParticipant, text string, _ int64) {
		switch {
		case p.spec.ParticipantID == "p3" && strings.Contains(text, `phase="冠军点评"`):
			fb.complete(p, "Bob 方案胜出，落地清晰。", 10, 0.01)
		case p.spec.ParticipantID == "p3":
			// Invalid WINNER value outside [p1, p2].
			fb.complete(p, "双方难分伯仲\n<!-- discussion-meta -->\nWINNER: nobody", 10, 0.01)
		default:
			fb.complete(p, "方案来自 "+p.spec.ParticipantName, 10, 0.01)
		}
	}

	cfg := &nodev1.DiscussionConfig{
		Preset: "knockout",
		Participants: []*nodev1.DiscussionParticipant{
			{Id: "p1", Name: "Alice", Agent: "claude", Role: "contender"},
			{Id: "p2", Name: "Bob", Agent: "codex", Role: "contender"},
			{Id: "p3", Name: "Judge", Agent: "opencode", Role: "judge"},
		},
		ChairParticipantId: "p3",
		MaxRounds:          16,
		ModeSnapshot:       mode,
	}
	conn, err := NewConn(Options{RoomSession: "sessions/ko-ask", Workspace: "w", Config: cfg, Backend: fb})
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	fb.conn = conn

	_ = conn.Send(driver.Input{Text: "淘汰赛人工裁决测试"})

	waitPrompt := func() *nodev1.Item {
		deadline := time.After(3 * time.Second)
		for {
			select {
			case ev := <-conn.Events():
				if u, ok := ev.(driver.Upsert); ok && u.Item.GetPrompt() != nil &&
					u.Item.GetPrompt().State == nodev1.PromptState_PROMPT_STATE_PENDING &&
					strings.HasPrefix(u.Item.Id, "askuser-") {
					return u.Item
				}
			case <-deadline:
				t.Fatal("timed out waiting for ask_user prompt")
			}
		}
	}

	// First prompt: verify choices are contender names; submit invalid free-text to ensure re-ask.
	pItem1 := waitPrompt()
	var labels []string
	for _, ch := range pItem1.GetPrompt().Questions[0].Choices {
		labels = append(labels, ch.Label)
	}
	if !slices.Equal(labels, []string{"Alice", "Bob"}) {
		t.Fatalf("ask_user choices = %v, want [Alice Bob]", labels)
	}
	pItem1.GetPrompt().Questions[0].Answer = []string{"平局"}
	if err := conn.Answer(pItem1, "allow", "平局"); err != nil {
		t.Fatalf("Answer(invalid): %v", err)
	}

	// Second prompt: pick Bob.
	pItem2 := waitPrompt()
	pItem2.GetPrompt().Questions[0].Answer = []string{"Bob"}
	if err := conn.Answer(pItem2, "allow", ""); err != nil {
		t.Fatalf("Answer(Bob): %v", err)
	}

	evs, end := collectUntilTurnEnd(t, conn)
	if end.Err != nil {
		t.Fatalf("unexpected error: %v", end.Err)
	}

	var graph *nodev1.DiscussionGraph
	for _, ev := range evs {
		if u, ok := ev.(driver.Upsert); ok && u.Item.GetDiscussionGraph() != nil {
			graph = u.Item.GetDiscussionGraph()
		}
	}
	if graph == nil {
		t.Fatal("expected DiscussionGraph upsert")
	}
	var bobWinner, aliceEliminated bool
	for _, n := range graph.Nodes {
		if n.Kind == "entry" && n.Title == "Bob" && n.State == "winner" {
			bobWinner = true
		}
		if n.Kind == "entry" && n.Title == "Alice" && n.State == "eliminated" {
			aliceEliminated = true
		}
	}
	if !bobWinner || !aliceEliminated {
		t.Fatalf("bobWinner=%v aliceEliminated=%v, nodes=%+v", bobWinner, aliceEliminated, graph.Nodes)
	}
}
