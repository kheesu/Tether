package hub_test

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	hubv1 "github.com/kheesu/tether/server/gen/tether/hub/v1"
	nodev1 "github.com/kheesu/tether/server/gen/tether/node/v1"
	"github.com/kheesu/tether/server/gen/tether/node/v1/nodev1connect"
	"github.com/kheesu/tether/server/hub"
)

// TestCommitteeDiscussionThroughHub runs a full committee discussion through a
// real hub and node daemon using fakeclaude, fakecodex, and fakeacp (opencode),
// covering blind answers, cross-examination, and chair synthesis.
func TestCommitteeDiscussionThroughHub(t *testing.T) {
	bin := t.TempDir()
	build(t, filepath.Join(bin, "tether-node"+exe), "../cmd/tether-node")
	build(t, filepath.Join(bin, "claude"+exe), "./testdata/fakeclaude")
	build(t, filepath.Join(bin, "codex"+exe), "./testdata/fakecodex")
	build(t, filepath.Join(bin, "opencode"+exe), "./testdata/fakeacp")
	t.Setenv("PATH", bin+string(os.PathListSeparator)+os.Getenv("PATH"))

	th := startHub(t, bin, hub.Config{})
	waitFor(t, th.events, "local node online", nodeOnline("nodes/"+th.local))

	workspaces := nodev1connect.NewWorkspaceServiceClient(th.client("/nodes/" + th.local))
	wsRes, err := workspaces.CreateWorkspace(th.ctx, &nodev1.CreateWorkspaceRequest{
		Path:  t.TempDir(),
		Title: "discussion-ws",
	})
	if err != nil {
		t.Fatalf("CreateWorkspace: %v", err)
	}

	sessions := nodev1connect.NewSessionServiceClient(th.client("/nodes/" + th.local))
	created, err := sessions.CreateSession(th.ctx, &nodev1.CreateSessionRequest{
		Workspace: wsRes.Workspace.Name,
		Agent:     "discussion",
		Title:     "三方圆桌会诊",
		Text:      "请评估是否把实时事件流改为单连接多路复用。",
		Discussion: &nodev1.DiscussionConfig{
			Preset:    "committee",
			MaxRounds: 2, // 1 blind + 1 cross-examine + chair synthesis
			Participants: []*nodev1.DiscussionParticipant{
				{Id: "p1", Name: "Claude 架构师", Agent: "claude", Role: "member"},
				{Id: "p2", Name: "Codex 工程师", Agent: "codex", Role: "member"},
				{Id: "p3", Name: "OpenCode 审阅者", Agent: "opencode", Role: "member"},
			},
			ChairParticipantId: "p1",
		},
	})
	if err != nil {
		t.Fatalf("CreateSession(discussion): %v", err)
	}
	roomName := created.Session.Name

	waitFor(t, th.events, "committee discussion turn ended", turnEnded(roomName))
	waitFor(t, th.events, "committee discussion idle", sessionIdle(roomName))

	view, err := sessions.GetSessionView(th.ctx, &nodev1.GetSessionViewRequest{Name: roomName})
	if err != nil {
		t.Fatalf("GetSessionView: %v", err)
	}
	if view.Session.State != nodev1.SessionState_SESSION_STATE_IDLE {
		t.Fatalf("room state = %v (err=%q), want IDLE", view.Session.State, view.Session.Error)
	}

	var blindCount, crossCount, synthCount, progressCount int
	var synthParticipant string
	blindAgents := make(map[string]bool)
	crossAgents := make(map[string]bool)

	for _, it := range view.Items {
		if e := it.GetDiscussion(); e != nil {
			switch e.Kind {
			case nodev1.DiscussionEntryKind_DISCUSSION_ENTRY_KIND_BLIND:
				blindCount++
				blindAgents[e.Agent] = true
			case nodev1.DiscussionEntryKind_DISCUSSION_ENTRY_KIND_CROSS_EXAMINE:
				crossCount++
				crossAgents[e.Agent] = true
			case nodev1.DiscussionEntryKind_DISCUSSION_ENTRY_KIND_SYNTHESIS:
				synthCount++
				synthParticipant = e.ParticipantId
			}
		}
		if it.GetDiscussionProgress() != nil {
			progressCount++
		}
	}

	if blindCount != 3 || !blindAgents["claude"] || !blindAgents["codex"] || !blindAgents["opencode"] {
		t.Fatalf("blind entries = %d (%v), want 3 covering claude/codex/opencode", blindCount, blindAgents)
	}
	if crossCount != 3 || !crossAgents["claude"] || !crossAgents["codex"] || !crossAgents["opencode"] {
		t.Fatalf("cross-examine entries = %d (%v), want 3 covering claude/codex/opencode", crossCount, crossAgents)
	}
	if synthCount != 1 || synthParticipant != "p1" {
		t.Fatalf("synthesis count=%d participant=%q, want 1 from p1", synthCount, synthParticipant)
	}
	if progressCount < 3 {
		t.Fatalf("progress cards = %d, want at least 3 (blind, cross, synthesis)", progressCount)
	}

	// Verify all 3 participant child sessions are bound and linked to the room.
	for _, p := range view.Session.GetDiscussion().GetParticipants() {
		if p.Session == "" {
			t.Errorf("participant %s has empty bound session", p.Id)
		}
	}
	list, err := sessions.ListSessions(th.ctx, &nodev1.ListSessionsRequest{})
	if err != nil {
		t.Fatal(err)
	}
	childCount := 0
	for _, s := range list.Sessions {
		if s.GetParent().GetSession() == roomName {
			childCount++
		}
	}
	if childCount != 3 {
		t.Fatalf("bound child sessions = %d, want 3", childCount)
	}

	// Verify discussion room did NOT double-count into usage_records.
	usage := nodev1connect.NewUsageServiceClient(th.client("/nodes/" + th.local))
	uRes, err := usage.QueryUsage(th.ctx, &nodev1.QueryUsageRequest{})
	if err != nil {
		t.Fatalf("QueryUsage: %v", err)
	}
	for _, rec := range uRes.Records {
		if rec.Agent == "discussion" {
			t.Fatalf("unexpected usage_record for discussion session: %+v", rec)
		}
	}
}

// TestDiscussionApprovalBubblingThroughHub verifies that a read-only
// participant's user-facing question prompt bubbles into the discussion room
// as a proxy Prompt and answering it unblocks the discussion to completion.
func TestDiscussionApprovalBubblingThroughHub(t *testing.T) {
	bin := t.TempDir()
	build(t, filepath.Join(bin, "tether-node"+exe), "../cmd/tether-node")
	build(t, filepath.Join(bin, "claude"+exe), "./testdata/fakeclaude")
	build(t, filepath.Join(bin, "codex"+exe), "./testdata/fakecodex")
	t.Setenv("PATH", bin+string(os.PathListSeparator)+os.Getenv("PATH"))

	th := startHub(t, bin, hub.Config{})
	waitFor(t, th.events, "local node online", nodeOnline("nodes/"+th.local))

	workspaces := nodev1connect.NewWorkspaceServiceClient(th.client("/nodes/" + th.local))
	wsRes, err := workspaces.CreateWorkspace(th.ctx, &nodev1.CreateWorkspaceRequest{
		Path:  t.TempDir(),
		Title: "approval-ws",
	})
	if err != nil {
		t.Fatal(err)
	}

	sessions := nodev1connect.NewSessionServiceClient(th.client("/nodes/" + th.local))
	created, err := sessions.CreateSession(th.ctx, &nodev1.CreateSessionRequest{
		Workspace: wsRes.Workspace.Name,
		Agent:     "discussion",
		Title:     "提问冒泡测试",
		// "ask" triggers fakeclaude's AskUserQuestion prompt (PROMPT_KIND_QUESTION).
		Text: "please ask a quick question",
		Discussion: &nodev1.DiscussionConfig{
			Preset:    "committee",
			MaxRounds: 1,
			Participants: []*nodev1.DiscussionParticipant{
				{Id: "p1", Name: "Claude", Agent: "claude", Role: "member"},
				{Id: "p2", Name: "Codex", Agent: "codex", Role: "member"},
			},
			ChairParticipantId: "p2",
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	roomName := created.Session.Name

	var proxyID string
	waitFor(t, th.events, "proxy prompt bubbled to discussion room", func(ev *hubv1.Event) bool {
		items := ev.GetNodeEvent().GetEvent().GetItems()
		if items.GetSession() != roomName {
			return false
		}
		for _, it := range items.GetUpsert() {
			p := it.GetPrompt()
			if p != nil && p.State == nodev1.PromptState_PROMPT_STATE_PENDING && strings.HasPrefix(p.Title, "[Claude]") {
				proxyID = it.Id
				return true
			}
		}
		return false
	})

	if _, err := sessions.AnswerPrompt(th.ctx, &nodev1.AnswerPromptRequest{
		Session: roomName,
		Item:    proxyID,
		Option:  "allow",
		Answers: []*nodev1.QuestionAnswer{
			{Answer: []string{"Red"}},
			{Answer: []string{"S", "M"}},
		},
	}); err != nil {
		t.Fatalf("AnswerPrompt on discussion room: %v", err)
	}

	waitFor(t, th.events, "discussion idle after approval", sessionIdle(roomName))
	view, err := sessions.GetSessionView(th.ctx, &nodev1.GetSessionViewRequest{Name: roomName})
	if err != nil {
		t.Fatal(err)
	}
	if view.Session.Attention {
		t.Fatal("discussion room still has Attention=true after answering proxy prompt")
	}
	var sawSynth bool
	for _, it := range view.Items {
		if e := it.GetDiscussion(); e != nil && e.Kind == nodev1.DiscussionEntryKind_DISCUSSION_ENTRY_KIND_SYNTHESIS {
			sawSynth = true
		}
	}
	if !sawSynth {
		t.Fatal("expected chair synthesis after approval unblocked Claude")
	}
}

// TestDiscussCLIViaParentWatchThroughHub verifies an agent using the injected
// CLI (`discuss start --watch` and `discuss read`) receives a watch callback
// once the discussion room finishes synthesis.
func TestDiscussCLIViaParentWatchThroughHub(t *testing.T) {
	bin := t.TempDir()
	build(t, filepath.Join(bin, "tether-node"+exe), "../cmd/tether-node")
	build(t, filepath.Join(bin, "claude"+exe), "./testdata/fakeclaude")
	build(t, filepath.Join(bin, "codex"+exe), "./testdata/fakecodex")
	t.Setenv("PATH", bin+string(os.PathListSeparator)+os.Getenv("PATH"))

	th := startHub(t, bin, hub.Config{})
	waitFor(t, th.events, "local node online", nodeOnline("nodes/"+th.local))

	sessions := nodev1connect.NewSessionServiceClient(th.client("/nodes/" + th.local))
	parentName := createSession(t, th, th.local,
		"tether-cli: discuss start --preset committee --title CLIDisc --max-rounds 1 --participant claude --participant codex --watch --topic 对比两种缓存方案")
	waitFor(t, th.events, "parent initial turn ended", turnEnded(parentName))

	var roomSession string
	waitFor(t, th.events, "parent resumed with discussion watch callback", func(ev *hubv1.Event) bool {
		items := ev.GetNodeEvent().GetEvent().GetItems()
		if items.GetSession() != parentName {
			return false
		}
		for _, it := range items.GetUpsert() {
			if u := it.GetUser(); u != nil && len(u.WatchCallbacks) > 0 && u.WatchCallbacks[0].Title == "CLIDisc" {
				roomSession = u.WatchCallbacks[0].Session
				return u.WatchCallbacks[0].Outcome == nodev1.WatchOutcome_WATCH_OUTCOME_COMPLETED
			}
		}
		return false
	})
	waitFor(t, th.events, "parent idle after watch callback", sessionIdle(parentName))

	if _, err := sessions.SendMessage(th.ctx, &nodev1.SendMessageRequest{
		Session: parentName,
		Text:    "tether-cli: discuss read " + roomSession,
	}); err != nil {
		t.Fatal(err)
	}
	waitFor(t, th.events, "parent discuss read turn ended", turnEnded(parentName))
	view, err := sessions.GetSessionView(th.ctx, &nodev1.GetSessionViewRequest{Name: parentName})
	if err != nil {
		t.Fatal(err)
	}
	var sawSynthesisJSON bool
	for _, it := range view.Items {
		if txt := it.GetText(); txt != nil && strings.Contains(txt.Text, `"preset": "committee"`) && strings.Contains(txt.Text, `"synthesis":`) {
			sawSynthesisJSON = true
		}
	}
	if !sawSynthesisJSON {
		t.Fatalf("expected discuss read JSON with synthesis, items=%+v", view.Items)
	}
}

// TestDiscussionClaudeBgAgentsThroughHub verifies both:
//  1. A discussion room waits for Claude's background subagent continuations to
//     finish before collecting its entry and parsing discussion-meta.
//  2. Stopping a discussion room mid-flight stops Claude's running background
//     subagents and settles both the room and participant cleanly to IDLE.
func TestDiscussionClaudeBgAgentsThroughHub(t *testing.T) {
	bin := t.TempDir()
	build(t, filepath.Join(bin, "tether-node"+exe), "../cmd/tether-node")
	build(t, filepath.Join(bin, "claude"+exe), "./testdata/fakeclaude")
	build(t, filepath.Join(bin, "codex"+exe), "./testdata/fakecodex")
	t.Setenv("PATH", bin+string(os.PathListSeparator)+os.Getenv("PATH"))

	th := startHub(t, bin, hub.Config{})
	waitFor(t, th.events, "local node online", nodeOnline("nodes/"+th.local))

	workspaces := nodev1connect.NewWorkspaceServiceClient(th.client("/nodes/" + th.local))
	wsRes, err := workspaces.CreateWorkspace(th.ctx, &nodev1.CreateWorkspaceRequest{
		Path:  t.TempDir(),
		Title: "bg-agent-ws",
	})
	if err != nil {
		t.Fatal(err)
	}
	sessions := nodev1connect.NewSessionServiceClient(th.client("/nodes/" + th.local))

	// Part 1: Wait for both background subagent continuations to finish.
	created, err := sessions.CreateSession(th.ctx, &nodev1.CreateSessionRequest{
		Workspace: wsRes.Workspace.Name,
		Agent:     "discussion",
		Title:     "后台子代理续写测试",
		Text:      "please analyze with bg-agent",
		Discussion: &nodev1.DiscussionConfig{
			Preset:    "committee",
			MaxRounds: 1,
			Participants: []*nodev1.DiscussionParticipant{
				{Id: "p1", Name: "Claude", Agent: "claude", Role: "member"},
				{Id: "p2", Name: "Codex", Agent: "codex", Role: "member"},
			},
			ChairParticipantId: "p2",
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	room1 := created.Session.Name
	waitFor(t, th.events, "bg-agent discussion turn ended", turnEnded(room1))
	waitFor(t, th.events, "bg-agent discussion idle", sessionIdle(room1))

	view1, err := sessions.GetSessionView(th.ctx, &nodev1.GetSessionViewRequest{Name: room1})
	if err != nil {
		t.Fatal(err)
	}
	var claudeEntry *nodev1.DiscussionEntry
	for _, it := range view1.Items {
		if e := it.GetDiscussion(); e != nil && e.ParticipantId == "p1" && e.Kind == nodev1.DiscussionEntryKind_DISCUSSION_ENTRY_KIND_BLIND {
			claudeEntry = e
		}
	}
	if claudeEntry == nil {
		t.Fatalf("missing Claude blind entry, items=%+v", view1.Items)
	}
	if !strings.Contains(claudeEntry.Text, "后台子代理全部分析完毕") {
		t.Fatalf("Claude entry truncated before continuation: %q", claudeEntry.Text)
	}
	if claudeEntry.Stance != "支持完整方案" || claudeEntry.Confidence != "high" || claudeEntry.Status != nodev1.DiscussionVoteStatus_DISCUSSION_VOTE_STATUS_PASS {
		t.Fatalf("Claude discussion-meta not parsed from continuation: stance=%q conf=%q status=%v", claudeEntry.Stance, claudeEntry.Confidence, claudeEntry.Status)
	}

	// Part 2: Interrupt discussion room while Claude's background subagents are still running.
	created2, err := sessions.CreateSession(th.ctx, &nodev1.CreateSessionRequest{
		Workspace: wsRes.Workspace.Name,
		Agent:     "discussion",
		Title:     "后台子代理中断测试",
		Text:      "please analyze with bg-agent-slow",
		Discussion: &nodev1.DiscussionConfig{
			Preset:    "committee",
			MaxRounds: 1,
			Participants: []*nodev1.DiscussionParticipant{
				{Id: "p1", Name: "Claude", Agent: "claude", Role: "member"},
				{Id: "p2", Name: "Codex", Agent: "codex", Role: "member"},
			},
			ChairParticipantId: "p2",
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	room2 := created2.Session.Name

	// Wait until Claude's child session has spawned its 2 running background agents.
	var claudeChild string
	deadline := time.Now().Add(15 * time.Second)
	for {
		v, err := sessions.GetSessionView(th.ctx, &nodev1.GetSessionViewRequest{Name: room2})
		if err == nil {
			for _, p := range v.Session.GetDiscussion().GetParticipants() {
				if p.Id == "p1" && p.Session != "" {
					claudeChild = p.Session
				}
			}
			if claudeChild != "" {
				tasksRes, terr := sessions.ListTasks(th.ctx, &nodev1.ListTasksRequest{Session: claudeChild})
				if terr == nil {
					runningAgents := 0
					for _, task := range tasksRes.Tasks {
						if task.Kind == nodev1.TaskKind_TASK_KIND_AGENT && task.Background && task.State == nodev1.TaskState_TASK_STATE_RUNNING {
							runningAgents++
						}
					}
					if runningAgents == 2 {
						break
					}
				}
			}
		}
		if time.Now().After(deadline) {
			t.Fatalf("timed out waiting for 2 running bg agents on %q", claudeChild)
		}
		time.Sleep(30 * time.Millisecond)
	}

	// Confirm the discussion room is still RUNNING (did not prematurely finish on main result).
	vBefore, err := sessions.GetSessionView(th.ctx, &nodev1.GetSessionViewRequest{Name: room2})
	if err != nil {
		t.Fatal(err)
	}
	if vBefore.Session.State != nodev1.SessionState_SESSION_STATE_RUNNING {
		t.Fatalf("room2 state = %v, want RUNNING while bg agents active", vBefore.Session.State)
	}

	// Stop the discussion room mid-flight.
	if _, err := sessions.Interrupt(th.ctx, &nodev1.InterruptRequest{Session: room2}); err != nil {
		t.Fatalf("Interrupt discussion room: %v", err)
	}
	waitFor(t, th.events, "room2 turn ended after interrupt", turnEnded(room2))
	waitFor(t, th.events, "room2 idle after interrupt", sessionIdle(room2))

	// Verify Claude child settled to IDLE and its background subagents were stopped.
	stopDeadline := time.Now().Add(10 * time.Second)
	for {
		cv, err := sessions.GetSessionView(th.ctx, &nodev1.GetSessionViewRequest{Name: claudeChild})
		tr, terr := sessions.ListTasks(th.ctx, &nodev1.ListTasksRequest{Session: claudeChild})
		if err == nil && terr == nil && cv.Session.State == nodev1.SessionState_SESSION_STATE_IDLE {
			stillRunning := 0
			for _, task := range tr.Tasks {
				if task.Kind == nodev1.TaskKind_TASK_KIND_AGENT && task.State == nodev1.TaskState_TASK_STATE_RUNNING {
					stillRunning++
				}
			}
			if stillRunning == 0 {
				break
			}
		}
		if time.Now().After(stopDeadline) {
			t.Fatalf("claude child %s did not settle with stopped bg agents", claudeChild)
		}
		time.Sleep(30 * time.Millisecond)
	}
}

// TestDiscussionACPReadOnlyPolicyThroughHub verifies end-to-end read-only
// permission handling for an ACP participant (fakeacp as opencode) inside a
// committee discussion room:
//   - shell-ro: auto-allowed with allow_once, 0 popups, 0 room notices.
//   - shell-rw + edit-file: auto-denied with reject_once, 0 popups, 1 room info notice.
//   - ask-user: bubbled to the discussion room as a question prompt for the user.
func TestDiscussionACPReadOnlyPolicyThroughHub(t *testing.T) {
	bin := t.TempDir()
	build(t, filepath.Join(bin, "tether-node"+exe), "../cmd/tether-node")
	build(t, filepath.Join(bin, "opencode"+exe), "./testdata/fakeacp")
	build(t, filepath.Join(bin, "codex"+exe), "./testdata/fakecodex")
	t.Setenv("PATH", bin+string(os.PathListSeparator)+os.Getenv("PATH"))

	th := startHub(t, bin, hub.Config{})
	waitFor(t, th.events, "local node online", nodeOnline("nodes/"+th.local))

	workspaces := nodev1connect.NewWorkspaceServiceClient(th.client("/nodes/" + th.local))
	wsRes, err := workspaces.CreateWorkspace(th.ctx, &nodev1.CreateWorkspaceRequest{
		Path:  t.TempDir(),
		Title: "acp-ro-ws",
	})
	if err != nil {
		t.Fatal(err)
	}
	sessions := nodev1connect.NewSessionServiceClient(th.client("/nodes/" + th.local))

	// 1. shell-ro: 0 popups, 0 block notices, allow_once selected.
	r1, err := sessions.CreateSession(th.ctx, &nodev1.CreateSessionRequest{
		Workspace: wsRes.Workspace.Name,
		Agent:     "discussion",
		Title:     "ACP 只读放行测试",
		Text:      "please inspect shell-ro",
		Discussion: &nodev1.DiscussionConfig{
			Preset:    "committee",
			MaxRounds: 1,
			Participants: []*nodev1.DiscussionParticipant{
				{Id: "p1", Name: "OpenCode", Agent: "opencode", Role: "member"},
				{Id: "p2", Name: "Codex", Agent: "codex", Role: "member"},
			},
			ChairParticipantId: "p2",
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	waitFor(t, th.events, "shell-ro room turn ended", turnEnded(r1.Session.Name))
	waitFor(t, th.events, "shell-ro room idle", sessionIdle(r1.Session.Name))
	v1, err := sessions.GetSessionView(th.ctx, &nodev1.GetSessionViewRequest{Name: r1.Session.Name})
	if err != nil {
		t.Fatal(err)
	}
	var sawROAllow bool
	for _, it := range v1.Items {
		if e := it.GetDiscussion(); e != nil && e.ParticipantId == "p1" && strings.Contains(e.Text, "[shell-ro:allow_once]") {
			sawROAllow = true
		}
		if n := it.GetNotice(); n != nil && strings.Contains(n.Text, "已拦截") {
			t.Fatalf("unexpected block notice on readonly command: %q", n.Text)
		}
		if it.GetPrompt() != nil {
			t.Fatalf("unexpected proxy prompt on readonly command: %+v", it.GetPrompt())
		}
	}
	if !sawROAllow {
		t.Fatalf("expected [shell-ro:allow_once] in OpenCode entry, items=%+v", v1.Items)
	}

	// 2. shell-rw + edit-file: auto-denied with reject_once, 0 popups, 1 info notice.
	r2, err := sessions.CreateSession(th.ctx, &nodev1.CreateSessionRequest{
		Workspace: wsRes.Workspace.Name,
		Agent:     "discussion",
		Title:     "ACP 写操作拦截测试",
		Text:      "please try shell-rw and edit-file",
		Discussion: &nodev1.DiscussionConfig{
			Preset:    "committee",
			MaxRounds: 1,
			Participants: []*nodev1.DiscussionParticipant{
				{Id: "p1", Name: "OpenCode", Agent: "opencode", Role: "member"},
				{Id: "p2", Name: "Codex", Agent: "codex", Role: "member"},
			},
			ChairParticipantId: "p2",
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	waitFor(t, th.events, "shell-rw room turn ended", turnEnded(r2.Session.Name))
	waitFor(t, th.events, "shell-rw room idle", sessionIdle(r2.Session.Name))
	v2, err := sessions.GetSessionView(th.ctx, &nodev1.GetSessionViewRequest{Name: r2.Session.Name})
	if err != nil {
		t.Fatal(err)
	}
	var sawRWDeny, sawEditDeny, sawBlockNotice bool
	for _, it := range v2.Items {
		if e := it.GetDiscussion(); e != nil && e.ParticipantId == "p1" {
			if strings.Contains(e.Text, "[shell-rw:reject_once]") {
				sawRWDeny = true
			}
			if strings.Contains(e.Text, "[edit-file:reject_once]") {
				sawEditDeny = true
			}
		}
		if n := it.GetNotice(); n != nil && n.Level == nodev1.NoticeLevel_NOTICE_LEVEL_INFO &&
			strings.Contains(n.Text, "已拦截 OpenCode 的 2 项写/受限操作，详情见子会话") {
			sawBlockNotice = true
		}
		if it.GetPrompt() != nil {
			t.Fatalf("unexpected proxy prompt on auto-denied writes: %+v", it.GetPrompt())
		}
	}
	if !sawRWDeny || !sawEditDeny || !sawBlockNotice {
		t.Fatalf("sawRWDeny=%v sawEditDeny=%v sawBlockNotice=%v, items=%+v", sawRWDeny, sawEditDeny, sawBlockNotice, v2.Items)
	}

	// 3. ask-user: bubbles as PROMPT_KIND_QUESTION to discussion room.
	r3, err := sessions.CreateSession(th.ctx, &nodev1.CreateSessionRequest{
		Workspace: wsRes.Workspace.Name,
		Agent:     "discussion",
		Title:     "ACP 提问透传测试",
		Text:      "please run ask-user",
		Discussion: &nodev1.DiscussionConfig{
			Preset:    "committee",
			MaxRounds: 1,
			Participants: []*nodev1.DiscussionParticipant{
				{Id: "p1", Name: "OpenCode", Agent: "opencode", Role: "member"},
				{Id: "p2", Name: "Codex", Agent: "codex", Role: "member"},
			},
			ChairParticipantId: "p2",
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	room3 := r3.Session.Name
	var qProxyID string
	waitFor(t, th.events, "ask-user question bubbled", func(ev *hubv1.Event) bool {
		items := ev.GetNodeEvent().GetEvent().GetItems()
		if items.GetSession() != room3 {
			return false
		}
		for _, it := range items.GetUpsert() {
			p := it.GetPrompt()
			if p != nil && p.State == nodev1.PromptState_PROMPT_STATE_PENDING &&
				p.Kind == nodev1.PromptKind_PROMPT_KIND_QUESTION && strings.HasPrefix(p.Title, "[OpenCode]") {
				qProxyID = it.Id
				return true
			}
		}
		return false
	})
	if _, err := sessions.AnswerPrompt(th.ctx, &nodev1.AnswerPromptRequest{
		Session: room3,
		Item:    qProxyID,
		Option:  "allow",
		Answers: []*nodev1.QuestionAnswer{{Answer: []string{"仅后端"}}},
	}); err != nil {
		t.Fatalf("AnswerPrompt ask-user: %v", err)
	}
	waitFor(t, th.events, "ask-user room turn ended", turnEnded(room3))
	waitFor(t, th.events, "ask-user room idle", sessionIdle(room3))
	v3, err := sessions.GetSessionView(th.ctx, &nodev1.GetSessionViewRequest{Name: room3})
	if err != nil {
		t.Fatal(err)
	}
	var sawAskAnswer bool
	for _, it := range v3.Items {
		if e := it.GetDiscussion(); e != nil && e.ParticipantId == "p1" && strings.Contains(e.Text, "[ask-user:opt_backend]") {
			sawAskAnswer = true
		}
	}
	if !sawAskAnswer {
		t.Fatalf("expected [ask-user:opt_backend] in OpenCode entry, items=%+v", v3.Items)
	}
}

// TestCustomDiscussionModeThroughHub runs a workspace-level custom Starlark
// discussion mode through a real hub and node daemon using fakeclaude and
// fakecodex, verifying ListDiscussionModes discovery, custom stages/fields,
// room.say notices, and finale synthesis.
func TestCustomDiscussionModeThroughHub(t *testing.T) {
	bin := t.TempDir()
	build(t, filepath.Join(bin, "tether-node"+exe), "../cmd/tether-node")
	build(t, filepath.Join(bin, "claude"+exe), "./testdata/fakeclaude")
	build(t, filepath.Join(bin, "codex"+exe), "./testdata/fakecodex")
	t.Setenv("PATH", bin+string(os.PathListSeparator)+os.Getenv("PATH"))

	th := startHub(t, bin, hub.Config{})
	waitFor(t, th.events, "local node online", nodeOnline("nodes/"+th.local))

	wsDir := t.TempDir()
	cfgDir := filepath.Join(wsDir, ".tether")
	if err := os.MkdirAll(cfgDir, 0o755); err != nil {
		t.Fatal(err)
	}
	manifest := `{
  "modes": [
    {
      "id": "red_blue",
      "title": "红蓝推演",
      "description": "工作区自定义红蓝对抗模式",
      "script": "red_blue.star",
      "roles": [
        { "id": "red", "label": "红方", "prompt": "你是红方攻击者。", "minCount": 1 },
        { "id": "blue", "label": "蓝方", "prompt": "你是蓝方防守者。", "minCount": 1 }
      ],
      "defaults": { "maxRounds": 4 }
    }
  ]
}`
	script := `def run(room):
    room.stage("红方出招")
    red = [p for p in room.participants if p.role == "red"]
    room.ask(
        who=red,
        see="none",
        prompt="给出攻击面分析。\n<!-- discussion-meta -->\nRISK: high",
        outputs={"RISK": ["low", "high"]},
    )
    room.stage("蓝方应对")
    blue = [p for p in room.participants if p.role == "blue"]
    room.ask(
        who=blue,
        see="new",
        prompt="给出防御方案。",
    )
    room.say("推演阶段结束")

def finale(room):
    room.stage("复盘裁决")
    room.ask(
        who=[room.chair],
        see="all",
        prompt="输出最终复盘结论。",
    )
`
	if err := os.WriteFile(filepath.Join(cfgDir, "discussion-modes.json"), []byte(manifest), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(cfgDir, "red_blue.star"), []byte(script), 0o644); err != nil {
		t.Fatal(err)
	}

	workspaces := nodev1connect.NewWorkspaceServiceClient(th.client("/nodes/" + th.local))
	wsRes, err := workspaces.CreateWorkspace(th.ctx, &nodev1.CreateWorkspaceRequest{
		Path:  wsDir,
		Title: "custom-mode-ws",
	})
	if err != nil {
		t.Fatalf("CreateWorkspace: %v", err)
	}

	sessions := nodev1connect.NewSessionServiceClient(th.client("/nodes/" + th.local))
	modesRes, err := sessions.ListDiscussionModes(th.ctx, &nodev1.ListDiscussionModesRequest{
		Workspace: wsRes.Workspace.Name,
	})
	if err != nil {
		t.Fatalf("ListDiscussionModes: %v", err)
	}
	var found *nodev1.DiscussionModeInfo
	for _, m := range modesRes.Modes {
		if m.GetMode().GetId() == "red_blue" {
			found = m
			break
		}
	}
	if found == nil {
		t.Fatalf("custom mode red_blue not listed: %+v", modesRes.Modes)
	}
	if found.Source != "workspace" || found.Error != "" {
		t.Fatalf("red_blue source=%q err=%q, want workspace & empty", found.Source, found.Error)
	}

	created, err := sessions.CreateSession(th.ctx, &nodev1.CreateSessionRequest{
		Workspace: wsRes.Workspace.Name,
		Agent:     "discussion",
		Title:     "自定义红蓝推演",
		Text:      "评估接口鉴权设计",
		Discussion: &nodev1.DiscussionConfig{
			Preset: "red_blue",
			Participants: []*nodev1.DiscussionParticipant{
				{Id: "p1", Name: "Claude 红方", Agent: "claude", Role: "red"},
				{Id: "p2", Name: "Codex 蓝方", Agent: "codex", Role: "blue"},
			},
			ChairParticipantId: "p2",
		},
	})
	if err != nil {
		t.Fatalf("CreateSession(custom discussion): %v", err)
	}
	roomName := created.Session.Name

	waitFor(t, th.events, "custom discussion turn ended", turnEnded(roomName))
	waitFor(t, th.events, "custom discussion idle", sessionIdle(roomName))

	view, err := sessions.GetSessionView(th.ctx, &nodev1.GetSessionViewRequest{Name: roomName})
	if err != nil {
		t.Fatalf("GetSessionView: %v", err)
	}
	if view.Session.State != nodev1.SessionState_SESSION_STATE_IDLE {
		t.Fatalf("room state = %v (err=%q), want IDLE", view.Session.State, view.Session.Error)
	}
	snap := view.Session.GetDiscussion().GetModeSnapshot()
	if snap.GetId() != "red_blue" || snap.GetTitle() != "红蓝推演" || snap.GetScriptSource() == "" {
		t.Fatalf("unexpected mode snapshot: %+v", snap)
	}

	var stages []string
	var redRisk string
	var synthStage, synthParticipant string
	var sawSayNotice bool
	for _, it := range view.Items {
		if e := it.GetDiscussion(); e != nil {
			if e.EntryId == "" {
				t.Errorf("discussion entry missing entry_id: %+v", e)
			}
			stages = append(stages, e.StageName)
			if e.StageName == "红方出招" && e.ParticipantId == "p1" {
				redRisk = e.Fields["RISK"]
			}
			if e.Kind == nodev1.DiscussionEntryKind_DISCUSSION_ENTRY_KIND_SYNTHESIS {
				synthStage = e.StageName
				synthParticipant = e.ParticipantId
			}
		}
		if n := it.GetNotice(); n != nil && strings.Contains(n.Text, "推演阶段结束") {
			sawSayNotice = true
		}
	}

	if len(stages) != 3 || stages[0] != "红方出招" || stages[1] != "蓝方应对" || stages[2] != "复盘裁决" {
		t.Fatalf("stages = %v, want [红方出招 蓝方应对 复盘裁决]", stages)
	}
	if redRisk != "high" {
		t.Fatalf("red RISK field = %q, want high", redRisk)
	}
	if synthStage != "复盘裁决" || synthParticipant != "p2" {
		t.Fatalf("synthesis stage=%q participant=%q, want 复盘裁决 / p2", synthStage, synthParticipant)
	}
	if !sawSayNotice {
		t.Fatalf("expected room.say notice in items")
	}
}
