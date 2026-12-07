package hub_test

import (
	"net/http"
	"path/filepath"
	"strings"
	"testing"

	"connectrpc.com/connect/v2"
	"github.com/coder/websocket"

	hubv1 "github.com/kheesu/tether/server/gen/tether/hub/v1"
	nodev1 "github.com/kheesu/tether/server/gen/tether/node/v1"
	"github.com/kheesu/tether/server/gen/tether/node/v1/nodev1connect"
	"github.com/kheesu/tether/server/hub"
)

// TestSettingsThroughHub turns an agent off in the node's settings and sees
// it no longer offered.
func TestSettingsThroughHub(t *testing.T) {
	bin := tools(t)
	build(t, filepath.Join(bin, "codex"), "./testdata/fakecodex")
	th := startHub(t, bin, hub.Config{})
	waitFor(t, th.events, "local node online", nodeOnline("nodes/"+th.local))
	api := th.client("/nodes/" + th.local)
	system := nodev1connect.NewSystemServiceClient(api)

	got, err := system.GetSettings(th.ctx, &nodev1.GetSettingsRequest{})
	if err != nil || len(got.Settings.GetAgents()) != 0 {
		t.Fatalf("settings at first %v, %v", got, err)
	}
	off := &nodev1.NodeSettings{Agents: map[string]*nodev1.AgentSettings{"codex": {Disabled: true}}}
	if _, err := system.UpdateSettings(th.ctx, &nodev1.UpdateSettingsRequest{Settings: off}); err != nil {
		t.Fatal(err)
	}
	waitFor(t, th.events, "settings changed", func(ev *hubv1.Event) bool {
		return ev.GetNodeEvent().GetEvent().GetSettings().GetSettings().GetAgents()["codex"].GetDisabled()
	})
	missing := &nodev1.NodeSettings{Agents: map[string]*nodev1.AgentSettings{"claude": {Command: "/nonexistent/claude"}}}
	if _, err := system.UpdateSettings(th.ctx, &nodev1.UpdateSettingsRequest{Settings: missing}); connect.CodeOf(err) != connect.CodeInvalidArgument {
		t.Errorf("a missing command: %v", err)
	}

	list, err := nodev1connect.NewAgentServiceClient(api).ListAgents(th.ctx, &nodev1.ListAgentsRequest{})
	if err != nil {
		t.Fatal(err)
	}
	for _, a := range list.Agents {
		switch {
		case a.Id == "codex" && a.UnavailableReason != "已在设置中停用":
			t.Errorf("disabled codex %v", a)
		case a.Id == "claude" && a.UnavailableReason != "":
			t.Errorf("claude %v", a)
		}
	}
	ws, err := nodev1connect.NewWorkspaceServiceClient(api).CreateWorkspace(th.ctx, &nodev1.CreateWorkspaceRequest{Path: t.TempDir()})
	if err != nil {
		t.Fatal(err)
	}
	_, err = nodev1connect.NewSessionServiceClient(api).CreateSession(th.ctx, &nodev1.CreateSessionRequest{Workspace: ws.Workspace.Name, Agent: "codex"})
	if connect.CodeOf(err) != connect.CodeFailedPrecondition {
		t.Errorf("a session of the disabled agent: %v", err)
	}
}

// TestScriptTerminalThroughHub adds a project script to a workspace and runs
// it in a terminal, then renames the terminal.
func TestScriptTerminalThroughHub(t *testing.T) {
	t.Setenv("SHELL", "/bin/sh")
	th := startHub(t, tools(t), hub.Config{})
	waitFor(t, th.events, "local node online", nodeOnline("nodes/"+th.local))
	api := th.client("/nodes/" + th.local)
	workspaces := nodev1connect.NewWorkspaceServiceClient(api)
	created, err := workspaces.CreateWorkspace(th.ctx, &nodev1.CreateWorkspaceRequest{Path: t.TempDir()})
	if err != nil {
		t.Fatal(err)
	}
	updated, err := workspaces.UpdateWorkspace(th.ctx, &nodev1.UpdateWorkspaceRequest{
		Name:    created.Workspace.Name,
		Scripts: &nodev1.ProjectScripts{Scripts: []*nodev1.ProjectScript{{Name: "回答", Command: "echo tether-$((6*7))"}}},
	})
	if err != nil {
		t.Fatal(err)
	}
	script := updated.Workspace.Scripts[0]
	waitFor(t, th.events, "workspace with its script", func(ev *hubv1.Event) bool {
		return len(ev.GetNodeEvent().GetEvent().GetWorkspace().GetWorkspace().GetScripts()) == 1
	})

	terminals := nodev1connect.NewTerminalServiceClient(api)
	if _, err := terminals.CreateTerminal(th.ctx, &nodev1.CreateTerminalRequest{Workspace: created.Workspace.Name, Script: "gone"}); connect.CodeOf(err) != connect.CodeNotFound {
		t.Errorf("a missing script: %v", err)
	}
	term, err := terminals.CreateTerminal(th.ctx, &nodev1.CreateTerminalRequest{Workspace: created.Workspace.Name, Script: script.Id})
	if err != nil {
		t.Fatal(err)
	}
	if term.Terminal.Script != script.Id || term.Terminal.Title != "回答" {
		t.Errorf("terminal %v", term.Terminal)
	}

	wsURL := "ws" + strings.TrimPrefix(th.url, "http") + "/nodes/" + th.local + "/tether.node.v1.TerminalService/AttachTerminal"
	conn, _, err := websocket.Dial(th.ctx, wsURL, &websocket.DialOptions{HTTPHeader: http.Header{"Authorization": {"Bearer " + th.token}}})
	if err != nil {
		t.Fatal(err)
	}
	defer conn.CloseNow()
	tc := &terminalConn{t: t, ctx: th.ctx, conn: conn}
	tc.send(&nodev1.AttachTerminalRequest{Kind: &nodev1.AttachTerminalRequest_Start{Start: &nodev1.AttachTerminalStart{Name: term.Terminal.Name}}})
	tc.output = tc.receive().GetSnapshot()
	tc.outputUntil("tether-42")

	if _, err := terminals.UpdateTerminal(th.ctx, &nodev1.UpdateTerminalRequest{Name: term.Terminal.Name, Title: "开发服务器"}); err != nil {
		t.Fatal(err)
	}
	waitFor(t, th.events, "renamed terminal", func(ev *hubv1.Event) bool {
		got := ev.GetNodeEvent().GetEvent().GetTerminal().GetTerminal()
		return got.GetName() == term.Terminal.Name && got.GetTitle() == "开发服务器"
	})
}
