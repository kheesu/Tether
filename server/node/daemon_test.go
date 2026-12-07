package node

import (
	"bytes"
	"context"
	"crypto/tls"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"connectrpc.com/connect/v2"
	"connectrpc.com/connect/v2/connecthttp"
	"golang.org/x/net/http2"

	nodev1 "github.com/kheesu/tether/server/gen/tether/node/v1"
	"github.com/kheesu/tether/server/gen/tether/node/v1/nodev1connect"
	"github.com/kheesu/tether/server/internal/nodeauth"
	"github.com/kheesu/tether/server/internal/sockpath"
)

// Stop has a running daemon exit and returns at once when none runs.
func TestStop(t *testing.T) {
	// No login shell, agents or home of the user's.
	t.Setenv("SHELL", "/bin/false")
	t.Setenv("PATH", t.TempDir())
	t.Setenv("HOME", t.TempDir())
	layout := Layout{Root: t.TempDir()}
	if err := Stop(t.Context(), layout); err != nil {
		t.Fatalf("stop without a daemon: %v", err)
	}

	served := make(chan error, 1)
	go func() { served <- Serve(context.Background(), layout) }()
	for deadline := time.Now().Add(10 * time.Second); ; time.Sleep(20 * time.Millisecond) {
		if conn, err := dial(layout); err == nil {
			conn.Close()
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("the daemon did not start")
		}
	}

	ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
	defer cancel()
	if err := Stop(ctx, layout); err != nil {
		t.Fatal(err)
	}
	if running, err := daemonRunning(layout); err != nil || running {
		t.Errorf("running %v, %v", running, err)
	}
	select {
	case err := <-served:
		if err != nil {
			t.Errorf("serve: %v", err)
		}
	case <-time.After(5 * time.Second):
		t.Error("the daemon still serves")
	}
}

// A root too deep for a unix socket path, like the desktop's data directory
// on macOS, keeps its sockets under ~/.tether/run, the agents' apart from
// the owner's.
func TestServeDeepRoot(t *testing.T) {
	t.Setenv("SHELL", "/bin/false")
	t.Setenv("PATH", t.TempDir())
	home := t.TempDir()
	t.Setenv("HOME", home)
	layout := Layout{Root: filepath.Join(t.TempDir(), strings.Repeat("d", sockpath.Max))}
	go Serve(t.Context(), layout)
	eventually(t, "the daemon to listen", func() bool {
		conn, err := dial(layout)
		if err == nil {
			conn.Close()
		}
		return err == nil
	})
	conn, err := net.Dial("unix", layout.OrchSocket())
	if err != nil {
		t.Fatal(err)
	}
	conn.Close()
	run := filepath.Join(home, ".tether", "run")
	owner, agents := filepath.Dir(layout.Socket()), filepath.Dir(layout.OrchSocket())
	if filepath.Dir(owner) != run || filepath.Dir(agents) != run || owner == agents {
		t.Errorf("sockets %s and %s, want apart in %s", layout.Socket(), layout.OrchSocket(), run)
	}
	if err := Stop(t.Context(), layout); err != nil {
		t.Fatal(err)
	}
}

func TestShutdownRequiresOwnerChannel(t *testing.T) {
	t.Setenv("SHELL", "/bin/false")
	t.Setenv("PATH", t.TempDir())
	t.Setenv("HOME", t.TempDir())
	ctx, stop := context.WithCancel(t.Context())
	defer stop()
	n, err := Open(ctx, Layout{Root: t.TempDir()}, stop)
	if err != nil {
		t.Fatal(err)
	}
	defer n.Close()
	// What a reverse connection serves: the handler, without the owner mark.
	srv := httptest.NewServer(n.Handler())
	defer srv.Close()
	sys := nodev1connect.NewSystemServiceClient(connect.NewClient(connecthttp.NewTransport(srv.Client(), srv.URL)))
	if _, err := sys.Shutdown(t.Context(), &nodev1.ShutdownRequest{}); connect.CodeOf(err) != connect.CodePermissionDenied {
		t.Fatalf("Shutdown off the owner socket: %v, want PermissionDenied", err)
	}
	if err := Stop(t.Context(), serveDaemon(t)); err != nil {
		t.Fatalf("Shutdown over node.sock: %v", err)
	}
}

// The daemon creates the node key when it first starts and reports it.
func TestServeCreatesNodeKey(t *testing.T) {
	t.Setenv("SHELL", "/bin/false")
	t.Setenv("PATH", t.TempDir())
	t.Setenv("HOME", t.TempDir())
	layout := serveDaemon(t)
	client, closeConn, err := dialOwnerClient(layout)
	if err != nil {
		t.Fatal(err)
	}
	defer closeConn()
	res, err := nodev1connect.NewSystemServiceClient(client).GetInfo(t.Context(), &nodev1.GetInfoRequest{})
	if err != nil {
		t.Fatal(err)
	}
	_, spki, err := nodeauth.LoadKey(layout.Key())
	if err != nil {
		t.Fatalf("node key: %v", err)
	}
	if !bytes.Equal(res.Info.PublicKey, spki) {
		t.Error("GetInfo reports another public key than node_key.pem's")
	}
}

// TestOrchSocket has the fake claude run the CLI the daemon copied to orch/,
// which is this test binary, as TestOrchSocketAgent.
func TestOrchSocket(t *testing.T) {
	fakeClaude(t)
	t.Setenv("TETHER_TEST_ORCH_AGENT", "1")
	layout := serveDaemon(t)
	name := startSession(t, layout, "tether-cli: -test.run=^TestOrchSocketAgent$")
	var out string
	eventually(t, "the CLI to exit", func() bool {
		out = admin(t, layout, "show", name)
		return strings.Contains(out, "[助手] cli-")
	})
	if !strings.Contains(out, "[助手] cli-ok: PASS") {
		t.Fatalf("the CLI failed:\n%s", out)
	}
}

// TestOrchSocketAgent calls the daemon with the environment an agent gets:
// orch/s.sock serves the orchestration endpoints and none of node.v1.
func TestOrchSocketAgent(t *testing.T) {
	if os.Getenv("TETHER_TEST_ORCH_AGENT") == "" {
		t.Skip("run by TestOrchSocket")
	}
	client := &http.Client{Transport: &http2.Transport{
		AllowHTTP: true,
		DialTLSContext: func(context.Context, string, string, *tls.Config) (net.Conn, error) {
			return net.Dial("unix", os.Getenv("TETHER_SOCKET"))
		},
	}}
	for path, want := range map[string]int{
		"/internal/orch/nodes.list":                 http.StatusOK,
		nodev1connect.SystemServiceGetInfoProcedure: http.StatusNotFound,
	} {
		req, _ := http.NewRequest(http.MethodPost, "http://node"+path, strings.NewReader("{}"))
		req.Header.Set("Authorization", "Bearer "+os.Getenv("TETHER_SESSION_TOKEN"))
		req.Header.Set("Content-Type", "application/json")
		resp, err := client.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		resp.Body.Close()
		if resp.StatusCode != want {
			t.Errorf("POST %s: %d, want %d", path, resp.StatusCode, want)
		}
	}
}

// fakeClaude puts the hub's fake claude CLI first on PATH and keeps the
// daemon off the user's login shell and home.
func fakeClaude(t *testing.T) {
	t.Helper()
	bin := t.TempDir()
	name := "claude"
	if runtime.GOOS == "windows" {
		name += ".exe"
	}
	cmd := exec.Command("go", "build", "-o", filepath.Join(bin, name), "../hub/testdata/fakeclaude")
	cmd.Stderr = os.Stderr
	if err := cmd.Run(); err != nil {
		t.Fatalf("build fakeclaude: %v", err)
	}
	t.Setenv("PATH", bin+string(os.PathListSeparator)+os.Getenv("PATH"))
	t.Setenv("SHELL", "/bin/false")
	t.Setenv("HOME", t.TempDir())
}

// serveDaemon runs a node daemon on a fresh layout until the test ends.
func serveDaemon(t *testing.T) Layout {
	t.Helper()
	layout := Layout{Root: t.TempDir()}
	ctx, cancel := context.WithCancel(context.Background())
	served := make(chan error, 1)
	go func() { served <- Serve(ctx, layout) }()
	t.Cleanup(func() {
		cancel()
		if err := <-served; err != nil {
			t.Errorf("serve: %v", err)
		}
	})
	eventually(t, "the daemon to start", func() bool {
		conn, err := dial(layout)
		if err == nil {
			conn.Close()
		}
		return err == nil
	})
	return layout
}

// startSession opens a workspace on the daemon and starts a claude session
// in it with text.
func startSession(t *testing.T, layout Layout, text string) string {
	t.Helper()
	client, closeConn, err := dialOwnerClient(layout)
	if err != nil {
		t.Fatal(err)
	}
	defer closeConn()
	ws, err := nodev1connect.NewWorkspaceServiceClient(client).CreateWorkspace(t.Context(), &nodev1.CreateWorkspaceRequest{Path: t.TempDir()})
	if err != nil {
		t.Fatal(err)
	}
	created, err := nodev1connect.NewSessionServiceClient(client).CreateSession(t.Context(), &nodev1.CreateSessionRequest{
		Workspace: ws.Workspace.Name, Agent: "claude", Text: text,
	})
	if err != nil {
		t.Fatal(err)
	}
	return created.Session.Name
}

// admin runs the owner CLI on layout and returns what it printed.
func admin(t *testing.T, layout Layout, args ...string) string {
	t.Helper()
	var out bytes.Buffer
	if err := RunAdminCLI(t.Context(), append([]string{"--root", layout.Root}, args...), &out); err != nil {
		t.Fatalf("admin %v: %v", args, err)
	}
	return out.String()
}

// eventually waits up to 15 seconds for cond.
func eventually(t *testing.T, what string, cond func() bool) {
	t.Helper()
	for deadline := time.Now().Add(15 * time.Second); !cond(); time.Sleep(50 * time.Millisecond) {
		if time.Now().After(deadline) {
			t.Fatalf("timed out waiting for %s", what)
		}
	}
}
