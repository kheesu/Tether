package hub_test

import (
	"encoding/json"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	hubv1 "github.com/kheesu/tether/server/gen/tether/hub/v1"
	nodev1 "github.com/kheesu/tether/server/gen/tether/node/v1"
	"github.com/kheesu/tether/server/gen/tether/node/v1/nodev1connect"
	"github.com/kheesu/tether/server/hub"
)

// TestCodexThroughHub starts a Codex session with an effort and Fast through
// the hub, against fakecodex answering from the real probe fixture.
func TestCodexThroughHub(t *testing.T) {
	bin := tools(t)
	build(t, filepath.Join(bin, "codex"), "./testdata/fakecodex")
	logPath := filepath.Join(t.TempDir(), "fakecodex.jsonl")
	t.Setenv("FAKECODEX_LOG", logPath)
	th := startHub(t, bin, hub.Config{})
	waitFor(t, th.events, "local node online", nodeOnline("nodes/"+th.local))
	a := probedAgent(t, th, "codex", 14)
	if a.Warning == "" || !a.SupportsPlan || a.DefaultModel != "gpt-6.2-sol" {
		t.Errorf("codex agent %v", a)
	}

	view := runSession(t, th, &nodev1.CreateSessionRequest{
		Agent:   "codex",
		Model:   "gpt-6.2-astra",
		Options: map[string]string{"reasoningEffort": "high", "serviceTier": "priority"},
		Text:    "hello",
	})
	if view.Session.ResolvedModel != "gpt-6.2-astra" {
		t.Errorf("resolved model %q", view.Session.ResolvedModel)
	}
	assertTurnEnd(t, view)

	var turn struct {
		Effort            string `json:"effort"`
		ServiceTier       string `json:"serviceTier"`
		CollaborationMode struct {
			Mode string `json:"mode"`
		} `json:"collaborationMode"`
	}
	if !requestParams(t, logPath, "turn/start", &turn) {
		t.Fatal("no turn/start")
	}
	if turn.Effort != "high" || turn.ServiceTier != "priority" || turn.CollaborationMode.Mode != "default" {
		t.Errorf("turn/start %+v", turn)
	}
}

// TestACPThroughHub starts an OpenCode session with a mode and an effort
// through the hub, against fakeacp answering from the real session/new fixture.
func TestACPThroughHub(t *testing.T) {
	bin := tools(t)
	build(t, filepath.Join(bin, "opencode"), "./testdata/fakeacp")
	logPath := filepath.Join(t.TempDir(), "fakeacp.jsonl")
	t.Setenv("FAKEACP_LOG", logPath)
	th := startHub(t, bin, hub.Config{})
	waitFor(t, th.events, "local node online", nodeOnline("nodes/"+th.local))
	a := probedAgent(t, th, "opencode", 11)
	if len(a.Modes) != 2 || a.DefaultMode != "build" {
		t.Errorf("opencode modes %v, default %q", a.Modes, a.DefaultMode)
	}

	view := runSession(t, th, &nodev1.CreateSessionRequest{
		Agent:   "opencode",
		Mode:    "plan",
		Options: map[string]string{"effort": "high"},
		Text:    "hi",
	})
	if view.Session.Mode != "plan" || view.Session.Options["effort"] != "high" || view.Session.Context.GetUsedTokens() != 1500 {
		t.Errorf("session %v", view.Session)
	}
	assertTurnEnd(t, view)

	var sets []string
	for _, line := range logLines(t, logPath) {
		var m struct {
			Method string `json:"method"`
			Params struct {
				ConfigID string `json:"configId"`
				Value    any    `json:"value"`
			} `json:"params"`
		}
		json.Unmarshal([]byte(line), &m)
		if m.Method == "session/set_config_option" {
			sets = append(sets, m.Params.ConfigID+"="+m.Params.Value.(string))
		}
	}
	// The probe sets each model; the session sets effort, then mode.
	if n := len(sets); n < 2 || sets[n-2] != "effort=high" || sets[n-1] != "mode=plan" {
		t.Errorf("set_config_option %v", sets)
	}
}

// TestImportACPThroughHub takes over a conversation OpenCode keeps for the
// workspace, through the hub, and goes on with it in OpenCode's own session.
func TestImportACPThroughHub(t *testing.T) {
	bin := tools(t)
	build(t, filepath.Join(bin, "opencode"), "./testdata/fakeacp")
	// The node finds no Claude Code or Codex transcripts there, and real
	// agents on PATH are signed out.
	t.Setenv("HOME", t.TempDir())
	logPath := filepath.Join(t.TempDir(), "fakeacp.jsonl")
	t.Setenv("FAKEACP_LOG", logPath)
	dir := t.TempDir()
	kept, err := json.Marshal([]map[string]any{{
		"sessionId": "ses_kept", "cwd": dir, "title": "修复登录", "updatedAt": "2026-11-30T10:00:00Z",
		"updates": []map[string]any{
			{"sessionUpdate": "user_message_chunk", "messageId": "u1", "content": map[string]any{"type": "text", "text": "修复登录"}},
			{"sessionUpdate": "agent_message_chunk", "messageId": "a1", "content": map[string]any{"type": "text", "text": "好了"}},
		},
	}})
	if err != nil {
		t.Fatal(err)
	}
	keptPath := filepath.Join(t.TempDir(), "sessions.json")
	if err := os.WriteFile(keptPath, kept, 0o644); err != nil {
		t.Fatal(err)
	}
	t.Setenv("FAKEACP_SESSIONS", keptPath)
	th := startHub(t, bin, hub.Config{})
	waitFor(t, th.events, "local node online", nodeOnline("nodes/"+th.local))
	probedAgent(t, th, "opencode", 11)

	api := th.client("/nodes/" + th.local)
	ws, err := nodev1connect.NewWorkspaceServiceClient(api).CreateWorkspace(th.ctx, &nodev1.CreateWorkspaceRequest{Path: dir})
	if err != nil {
		t.Fatal(err)
	}
	sessions := nodev1connect.NewSessionServiceClient(api)
	found, err := sessions.DiscoverNativeSessions(th.ctx, &nodev1.DiscoverNativeSessionsRequest{Workspace: ws.Workspace.Name})
	if err != nil {
		t.Fatal(err)
	}
	if len(found.Sessions) != 1 || found.Sessions[0].Agent != "opencode" || found.Sessions[0].NativeId != "ses_kept" {
		t.Fatalf("discovered %v", found.Sessions)
	}
	imported, err := sessions.ImportNativeSession(th.ctx, &nodev1.ImportNativeSessionRequest{Workspace: ws.Workspace.Name, Agent: "opencode", NativeId: "ses_kept"})
	if err != nil {
		t.Fatal(err)
	}
	name := imported.Session.Name
	if imported.Session.Title != "修复登录" || imported.ImportedItems != 3 {
		t.Errorf("imported %d items into %v", imported.ImportedItems, imported.Session)
	}

	if _, err := sessions.SendMessage(th.ctx, &nodev1.SendMessageRequest{Session: name, Text: "再测一遍"}); err != nil {
		t.Fatal(err)
	}
	waitFor(t, th.events, "turn end", turnEnded(name))
	waitFor(t, th.events, "idle session", sessionIdle(name))
	view, err := sessions.GetSessionView(th.ctx, &nodev1.GetSessionViewRequest{Name: name})
	if err != nil {
		t.Fatal(err)
	}
	var said []string
	for _, it := range view.Items {
		switch {
		case it.GetUser() != nil:
			said = append(said, "user: "+it.GetUser().Text)
		case it.GetText() != nil:
			said = append(said, "text: "+it.GetText().Text)
		}
	}
	if want := []string{"user: 修复登录", "text: 好了", "user: 再测一遍", "text: 收到：再测一遍"}; !slices.Equal(said, want) {
		t.Errorf("timeline %q", said)
	}
	var resumed struct {
		SessionID string `json:"sessionId"`
	}
	if !requestParams(t, logPath, "session/resume", &resumed) || resumed.SessionID != "ses_kept" {
		t.Errorf("session/resume %+v", resumed)
	}
}

// probedAgent returns the local node's agent id once its probe reported
// models.
func probedAgent(t *testing.T, th *testHub, id string, models int) *nodev1.Agent {
	t.Helper()
	find := func(list []*nodev1.Agent) *nodev1.Agent {
		for _, a := range list {
			if a.Id == id && len(a.Models) == models {
				return a
			}
		}
		return nil
	}
	res, err := nodev1connect.NewAgentServiceClient(th.client("/nodes/"+th.local)).ListAgents(th.ctx, &nodev1.ListAgentsRequest{})
	if err != nil {
		t.Fatal(err)
	}
	if a := find(res.Agents); a != nil {
		return a
	}
	ev := waitFor(t, th.events, id+"'s catalog", func(ev *hubv1.Event) bool {
		return find(ev.GetNodeEvent().GetEvent().GetAgents().GetAgents()) != nil
	})
	return find(ev.GetNodeEvent().GetEvent().GetAgents().GetAgents())
}

// runSession creates the session in a new workspace, waits for its first
// turn to end and returns its view.
func runSession(t *testing.T, th *testHub, req *nodev1.CreateSessionRequest) *nodev1.GetSessionViewResponse {
	t.Helper()
	api := th.client("/nodes/" + th.local)
	ws, err := nodev1connect.NewWorkspaceServiceClient(api).CreateWorkspace(th.ctx, &nodev1.CreateWorkspaceRequest{Path: t.TempDir()})
	if err != nil {
		t.Fatal(err)
	}
	req.Workspace = ws.Workspace.Name
	sessions := nodev1connect.NewSessionServiceClient(api)
	created, err := sessions.CreateSession(th.ctx, req)
	if err != nil {
		t.Fatal(err)
	}
	waitFor(t, th.events, "turn end", turnEnded(created.Session.Name))
	waitFor(t, th.events, "idle session", sessionIdle(created.Session.Name))
	view, err := sessions.GetSessionView(th.ctx, &nodev1.GetSessionViewRequest{Name: created.Session.Name})
	if err != nil {
		t.Fatal(err)
	}
	return view
}

func assertTurnEnd(t *testing.T, view *nodev1.GetSessionViewResponse) {
	t.Helper()
	last := view.Items[len(view.Items)-1].GetTurnEnd()
	if last.GetOutcome() != nodev1.TurnOutcome_TURN_OUTCOME_COMPLETED {
		t.Errorf("last item %v, want a completed turn end", view.Items[len(view.Items)-1])
	}
}

// requestParams decodes the params of the last request named method that a
// fake agent logged.
func requestParams(t *testing.T, path, method string, params any) bool {
	t.Helper()
	lines := logLines(t, path)
	for i := len(lines) - 1; i >= 0; i-- {
		var m struct {
			Method string          `json:"method"`
			Params json.RawMessage `json:"params"`
		}
		json.Unmarshal([]byte(lines[i]), &m)
		if m.Method == method {
			if err := json.Unmarshal(m.Params, params); err != nil {
				t.Fatal(err)
			}
			return true
		}
	}
	return false
}

func logLines(t *testing.T, path string) []string {
	t.Helper()
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	return strings.Split(strings.TrimSpace(string(data)), "\n")
}
