package hub_test

import (
	"net/http"
	"strings"
	"testing"

	"github.com/coder/websocket"

	nodev1 "github.com/kheesu/tether/server/gen/tether/node/v1"
	"github.com/kheesu/tether/server/gen/tether/node/v1/nodev1connect"
	"github.com/kheesu/tether/server/hub"
)

// TestWindowsSessionThroughHub runs the hub and its local node on Windows:
// the daemon starts detached from the test's job, an agent session runs in
// a job of its own, paths come with forward slashes and a terminal runs
// PowerShell on ConPTY through the hub's WebSocket.
func TestWindowsSessionThroughHub(t *testing.T) {
	th := startHub(t, tools(t), hub.Config{})
	online := waitFor(t, th.events, "local node online", nodeOnline("nodes/"+th.local))
	if info := online.GetNode().GetNode().GetInfo(); info.GetOs() != "windows" || strings.Contains(info.GetHomeDir(), `\`) {
		t.Fatalf("info %v", info)
	}

	name := createSession(t, th, th.local, "hello on Windows")
	waitFor(t, th.events, "echo", itemText("echo: hello on Windows"))
	waitFor(t, th.events, "session idle", sessionIdle(name))

	api := th.client("/nodes/" + th.local)
	ws, err := nodev1connect.NewWorkspaceServiceClient(api).CreateWorkspace(th.ctx, &nodev1.CreateWorkspaceRequest{Path: t.TempDir()})
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(ws.Workspace.Path, `\`) {
		t.Errorf("workspace path %q", ws.Workspace.Path)
	}
	created, err := nodev1connect.NewTerminalServiceClient(api).CreateTerminal(th.ctx, &nodev1.CreateTerminalRequest{
		Workspace: ws.Workspace.Name, Command: "[string]::Concat('tether-', 6*7)",
	})
	if err != nil {
		t.Fatal(err)
	}
	wsURL := "ws" + strings.TrimPrefix(th.url, "http") + "/nodes/" + th.local + "/tether.node.v1.TerminalService/AttachTerminal"
	conn, _, err := websocket.Dial(th.ctx, wsURL, &websocket.DialOptions{HTTPHeader: http.Header{"Authorization": {"Bearer " + th.token}}})
	if err != nil {
		t.Fatal(err)
	}
	defer conn.CloseNow()
	tc := &terminalConn{t: t, ctx: th.ctx, conn: conn}
	tc.send(&nodev1.AttachTerminalRequest{Kind: &nodev1.AttachTerminalRequest_Start{Start: &nodev1.AttachTerminalStart{Name: created.Terminal.Name}}})
	tc.output = append(tc.output, tc.receive().GetSnapshot()...)
	tc.outputUntil("tether-42")
	tc.input("exit\r")
	tc.outputUntilExit()

}
