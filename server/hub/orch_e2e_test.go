package hub_test

import (
	"net/http"
	"strings"
	"testing"

	hubv1 "github.com/kheesu/tether/server/gen/tether/hub/v1"
	"github.com/kheesu/tether/server/gen/tether/hub/v1/hubv1connect"
	nodev1 "github.com/kheesu/tether/server/gen/tether/node/v1"
	"github.com/kheesu/tether/server/gen/tether/node/v1/nodev1connect"
	"github.com/kheesu/tether/server/hub"
)

func TestOrchestrationThroughHub(t *testing.T) {
	th := startHub(t, tools(t), hub.Config{})
	waitFor(t, th.events, "local node online", nodeOnline("nodes/"+th.local))

	// External hub proxy must block /nodes/{id}/internal/* with 403.
	req, _ := http.NewRequestWithContext(th.ctx, http.MethodPost, th.url+"/nodes/"+th.local+"/internal/orch/nodes.list", strings.NewReader("{}"))
	req.Header.Set("Authorization", "Bearer "+th.token)
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusForbidden {
		t.Fatalf("external access to /internal/orch got status %d, want 403", resp.StatusCode)
	}

	// Start a parent session that delegates a watched child session via the real injected CLI.
	sessions := nodev1connect.NewSessionServiceClient(th.client("/nodes/" + th.local))
	parentName := createSession(t, th, th.local, "tether-cli: delegate start --agent claude --task-name ChildAudit --watch --task sub_work")
	waitFor(t, th.events, "parent initial turn ended", turnEnded(parentName))
	initialView, err := sessions.GetSessionView(th.ctx, &nodev1.GetSessionViewRequest{Name: parentName})
	if err != nil {
		t.Fatal(err)
	}
	for _, it := range initialView.Items {
		if txt := it.GetText(); txt != nil && strings.HasPrefix(txt.Text, "cli-err:") {
			t.Fatalf("fakeclaude CLI call failed: %s", txt.Text)
		}
	}

	// Child finishes sub_work and watch resumes parent with WatchCallbacks.
	waitFor(t, th.events, "parent resumed with watch callback", func(ev *hubv1.Event) bool {
		items := ev.GetNodeEvent().GetEvent().GetItems()
		if items.GetSession() != parentName {
			return false
		}
		for _, it := range items.GetUpsert() {
			if u := it.GetUser(); u != nil && len(u.WatchCallbacks) > 0 {
				return u.WatchCallbacks[0].Title == "ChildAudit"
			}
		}
		return false
	})
	waitFor(t, th.events, "parent idle after watch callback", sessionIdle(parentName))

	// Verify child session has parent linkage.
	list, err := sessions.ListSessions(th.ctx, &nodev1.ListSessionsRequest{})
	if err != nil {
		t.Fatal(err)
	}
	var child *nodev1.Session
	for _, s := range list.Sessions {
		if s.GetParent().GetSession() == parentName {
			child = s
		}
	}
	if child == nil || child.Title != "ChildAudit" || child.Parent.NodeId != th.local {
		t.Fatalf("expected child session linked to %s, got %+v", parentName, list.Sessions)
	}

	// Verify node->hub OpenControlBridge works via `tether-node nodes`.
	if _, err := sessions.SendMessage(th.ctx, &nodev1.SendMessageRequest{
		Session: parentName,
		Text:    "tether-cli: nodes",
	}); err != nil {
		t.Fatal(err)
	}
	waitFor(t, th.events, "nodes command completed", turnEnded(parentName))
	nodesView, err := sessions.GetSessionView(th.ctx, &nodev1.GetSessionViewRequest{Name: parentName})
	if err != nil {
		t.Fatal(err)
	}
	var sawLocalNodeJSON bool
	for _, it := range nodesView.Items {
		if txt := it.GetText(); txt != nil && strings.Contains(txt.Text, `"localNodeId": "`+th.local+`"`) && strings.Contains(txt.Text, `"id": "`+th.local+`"`) {
			sawLocalNodeJSON = true
		}
	}
	if !sawLocalNodeJSON {
		t.Fatalf("expected OpenControlBridge `nodes` output containing local node, got %+v", nodesView.Items)
	}

	// Verify max_hops = 1 fail-closed enforcement: a remote-delegated child
	// (HopCount=1) cannot delegate across nodes again.
	hopChildRes, err := sessions.CreateSession(th.ctx, &nodev1.CreateSessionRequest{
		Workspace: child.Workspace,
		Agent:     "claude",
		Title:     "RemoteChild",
		Parent: &nodev1.SessionParent{
			NodeId:   "other-box",
			Session:  "sessions/p0",
			HopCount: 1,
		},
		Text: "tether-cli: delegate start --node other-box --agent claude --task grand_child",
	})
	if err != nil {
		t.Fatal(err)
	}
	waitFor(t, th.events, "hop child turn ended", turnEnded(hopChildRes.Session.Name))
	hopView, err := sessions.GetSessionView(th.ctx, &nodev1.GetSessionViewRequest{Name: hopChildRes.Session.Name})
	if err != nil {
		t.Fatal(err)
	}
	var sawHopDenied bool
	for _, it := range hopView.Items {
		if txt := it.GetText(); txt != nil && strings.HasPrefix(txt.Text, "cli-err:") && strings.Contains(txt.Text, "跨节点委派最多允许 1 跳") {
			sawHopDenied = true
		}
	}
	if !sawHopDenied {
		t.Fatalf("expected remote child cross-node delegation to be rejected by max_hops=1, items=%+v", hopView.Items)
	}

	// Test deterministic zero-LLM HandoffSession via Hub OrchestrationService.
	orchAPI := hubv1connect.NewOrchestrationServiceClient(th.client(""))
	handed, err := orchAPI.HandoffSession(th.ctx, &hubv1.HandoffSessionRequest{
		SourceNode:    th.local,
		SourceSession: parentName,
		TargetNode:    th.local,
		TargetAgent:   "claude",
	})
	if err != nil {
		t.Fatalf("HandoffSession: %v", err)
	}
	if handed.TargetNode != th.local || handed.Session.GetHandoff().GetSourceSession() != parentName {
		t.Fatalf("handed = %+v", handed)
	}
	if !strings.Contains(handed.Session.Handoff.Preview, "<handoff_context>") {
		t.Fatalf("missing handoff preview: %q", handed.Session.Handoff.Preview)
	}
	// Sending a message to the handed-off session injects <handoff_context> to the agent while keeping UI clean.
	if _, err := sessions.SendMessage(th.ctx, &nodev1.SendMessageRequest{Session: handed.Session.Name, Text: "follow up"}); err != nil {
		t.Fatal(err)
	}
	waitFor(t, th.events, "handed-off turn ended", turnEnded(handed.Session.Name))
	view, err := sessions.GetSessionView(th.ctx, &nodev1.GetSessionViewRequest{Name: handed.Session.Name})
	if err != nil {
		t.Fatal(err)
	}
	var sawEchoWithContext bool
	for _, it := range view.Items {
		if u := it.GetUser(); u != nil && strings.Contains(u.Text, "<handoff_context>") {
			t.Fatalf("UI user message leaked raw handoff context: %q", u.Text)
		}
		if txt := it.GetText(); txt != nil && strings.Contains(txt.Text, "<handoff_context>") && strings.Contains(txt.Text, "follow up") {
			sawEchoWithContext = true
		}
	}
	if !sawEchoWithContext {
		t.Fatalf("agent did not receive <handoff_context> on first message, items=%+v", view.Items)
	}
}

// TestHandoffLongSession hands off a session whose timeline is longer than
// the 4 MiB a client reads in one message: the hub asks the node for no more
// of the session than it needs.
func TestHandoffLongSession(t *testing.T) {
	th := startHub(t, tools(t), hub.Config{})
	waitFor(t, th.events, "local node online", nodeOnline("nodes/"+th.local))
	// Four turns of 700 KiB, which the agent echoes: 5.6 MiB in all.
	long := strings.Repeat("a long answer. ", 700<<10/15)
	name := createSession(t, th, th.local, long)
	waitFor(t, th.events, "first turn", turnEnded(name))
	sessions := nodev1connect.NewSessionServiceClient(th.client("/nodes/" + th.local))
	for range 3 {
		if _, err := sessions.SendMessage(th.ctx, &nodev1.SendMessageRequest{Session: name, Text: long}); err != nil {
			t.Fatal(err)
		}
		waitFor(t, th.events, "another turn", turnEnded(name))
	}

	handed, err := hubv1connect.NewOrchestrationServiceClient(th.client("")).HandoffSession(th.ctx, &hubv1.HandoffSessionRequest{
		SourceNode:    th.local,
		SourceSession: name,
		TargetAgent:   "claude",
	})
	if err != nil {
		t.Fatalf("HandoffSession: %v", err)
	}
	if handed.Session.GetHandoff().GetSourceSession() != name {
		t.Errorf("handed off %v", handed.Session)
	}
}

func TestWatchNeedsInputAnswerCompletedThroughHub(t *testing.T) {
	th := startHub(t, tools(t), hub.Config{})
	waitFor(t, th.events, "local node online", nodeOnline("nodes/"+th.local))
	sessions := nodev1connect.NewSessionServiceClient(th.client("/nodes/" + th.local))

	// Parent delegates a child running `run` (triggers Bash approval prompt in fakeclaude)
	// with --watch and a custom --note.
	parentName := createSession(t, th, th.local, "tether-cli: delegate start --agent claude --task-name ApprovalChild --watch --note keep-note --task run")
	waitFor(t, th.events, "parent initial turn ended", turnEnded(parentName))

	// Parent wakes up with NEEDS_INPUT carrying prompt details and preserving --note.
	var needsInputItem *nodev1.Item
	waitFor(t, th.events, "parent received needs_input callback", func(ev *hubv1.Event) bool {
		items := ev.GetNodeEvent().GetEvent().GetItems()
		if items.GetSession() != parentName {
			return false
		}
		for _, it := range items.GetUpsert() {
			if u := it.GetUser(); u != nil && len(u.WatchCallbacks) > 0 && u.WatchCallbacks[0].Outcome == nodev1.WatchOutcome_WATCH_OUTCOME_NEEDS_INPUT {
				needsInputItem = it
				return true
			}
		}
		return false
	})
	cb1 := needsInputItem.GetUser().WatchCallbacks[0]
	if cb1.Note != "keep-note" {
		t.Fatalf("needs_input note = %q, want keep-note", cb1.Note)
	}
	if !strings.Contains(cb1.Detail, "不需要重新 watch") || !strings.Contains(cb1.Detail, "allow") {
		t.Fatalf("needs_input detail missing prompt info: %q", cb1.Detail)
	}
	waitFor(t, th.events, "parent idle after needs_input", sessionIdle(parentName))

	// Find child session and its pending prompt item id.
	childName := cb1.Session
	sum, err := sessions.ReadSessionSummary(th.ctx, &nodev1.ReadSessionSummaryRequest{Session: childName})
	if err != nil {
		t.Fatal(err)
	}
	if len(sum.PendingQuestions) != 1 {
		t.Fatalf("expected 1 pending question on child, got %+v", sum.PendingQuestions)
	}
	promptItemID := sum.PendingQuestions[0].ItemId
	if !strings.Contains(cb1.Detail, promptItemID) {
		t.Fatalf("needs_input detail %q missing prompt item id %q", cb1.Detail, promptItemID)
	}

	// Parent answers the prompt WITHOUT re-watching; watch must stay active and deliver COMPLETED.
	if _, err := sessions.SendMessage(th.ctx, &nodev1.SendMessageRequest{
		Session: parentName,
		Text:    "tether-cli: thread answer " + childName + " --item " + promptItemID + " --option allow",
	}); err != nil {
		t.Fatal(err)
	}
	waitFor(t, th.events, "parent answer turn ended", turnEnded(parentName))

	var completedCB *nodev1.WatchCallback
	waitFor(t, th.events, "parent received completed callback without re-watching", func(ev *hubv1.Event) bool {
		items := ev.GetNodeEvent().GetEvent().GetItems()
		if items.GetSession() != parentName {
			return false
		}
		for _, it := range items.GetUpsert() {
			if u := it.GetUser(); u != nil && len(u.WatchCallbacks) > 0 && u.WatchCallbacks[0].Outcome == nodev1.WatchOutcome_WATCH_OUTCOME_COMPLETED {
				completedCB = u.WatchCallbacks[0]
				return true
			}
		}
		return false
	})
	if completedCB.Note != "keep-note" {
		t.Fatalf("completed note = %q, want keep-note", completedCB.Note)
	}
	waitFor(t, th.events, "parent idle after completed", sessionIdle(parentName))

	// Verify thread unwatch removes an active watch cleanly via CLI.
	if _, err := sessions.SendMessage(th.ctx, &nodev1.SendMessageRequest{
		Session: parentName,
		Text:    "tether-cli: delegate start --agent claude --task-name UnwatchChild --watch --task run",
	}); err != nil {
		t.Fatal(err)
	}
	waitFor(t, th.events, "parent delegated second child", turnEnded(parentName))
	var unwatchChild string
	list, err := sessions.ListSessions(th.ctx, &nodev1.ListSessionsRequest{})
	if err != nil {
		t.Fatal(err)
	}
	for _, s := range list.Sessions {
		if s.Title == "UnwatchChild" {
			unwatchChild = s.Name
		}
	}
	if unwatchChild == "" {
		t.Fatal("UnwatchChild session not found")
	}
	// Wait for UnwatchChild's initial needs_input notice to wake parent and settle
	// so the unwatch command runs immediately rather than sitting behind it.
	waitFor(t, th.events, "parent received unwatchChild needs_input", func(ev *hubv1.Event) bool {
		items := ev.GetNodeEvent().GetEvent().GetItems()
		if items.GetSession() != parentName {
			return false
		}
		for _, it := range items.GetUpsert() {
			if u := it.GetUser(); u != nil && len(u.WatchCallbacks) > 0 && u.WatchCallbacks[0].Session == unwatchChild {
				return true
			}
		}
		return false
	})
	waitFor(t, th.events, "parent idle before unwatch", sessionIdle(parentName))
	if _, err := sessions.SendMessage(th.ctx, &nodev1.SendMessageRequest{
		Session: parentName,
		Text:    "tether-cli: thread unwatch " + unwatchChild,
	}); err != nil {
		t.Fatal(err)
	}
	waitFor(t, th.events, "parent unwatch turn ended", turnEnded(parentName))
	watches, err := sessions.ListWatches(th.ctx, &nodev1.ListWatchesRequest{NotifySession: parentName})
	if err != nil {
		t.Fatal(err)
	}
	for _, w := range watches.Watches {
		if w.Session == unwatchChild {
			t.Fatalf("watch for %s still present after thread unwatch: %+v", unwatchChild, w)
		}
	}
}

func TestDelegateStartRecordsParentTaskItem(t *testing.T) {
	th := startHub(t, tools(t), hub.Config{})
	waitFor(t, th.events, "local node online", nodeOnline("nodes/"+th.local))
	sessions := nodev1connect.NewSessionServiceClient(th.client("/nodes/" + th.local))

	parentName := createSession(t, th, th.local, "tether-cli: delegate start --agent claude --task-name ChildAudit --task sub_work")
	waitFor(t, th.events, "parent turn ended", turnEnded(parentName))

	list, err := sessions.ListSessions(th.ctx, &nodev1.ListSessionsRequest{})
	if err != nil {
		t.Fatal(err)
	}
	var child *nodev1.Session
	for _, s := range list.Sessions {
		if s.GetParent().GetSession() == parentName {
			child = s
		}
	}
	if child == nil {
		t.Fatalf("expected delegated child session for %s, got %+v", parentName, list.Sessions)
	}

	view, err := sessions.GetSessionView(th.ctx, &nodev1.GetSessionViewRequest{Name: parentName})
	if err != nil {
		t.Fatal(err)
	}
	var userTurn string
	var delItem *nodev1.Item
	for _, it := range view.Items {
		if it.GetUser() != nil && userTurn == "" {
			userTurn = it.Turn
		}
		if call := it.GetTool(); call != nil && call.Kind == nodev1.ToolKind_TOOL_KIND_TASK && call.GetSubagent().GetSession() != "" {
			delItem = it
		}
	}
	if delItem == nil {
		t.Fatalf("expected delegation TASK item in parent timeline, got %+v", view.Items)
	}
	call := delItem.GetTool()
	sub := call.GetSubagent()
	if delItem.Turn != userTurn {
		t.Errorf("delegation item turn = %q, want %q", delItem.Turn, userTurn)
	}
	if call.Title != "ChildAudit" || call.Status != nodev1.ToolStatus_TOOL_STATUS_COMPLETED {
		t.Errorf("delegation tool = %v", call)
	}
	if sub.NodeId != th.local || sub.Session != child.Name || sub.SubagentType != "claude" || sub.Prompt != "sub_work" || !sub.Background {
		t.Errorf("delegation subagent = %v", sub)
	}
}
