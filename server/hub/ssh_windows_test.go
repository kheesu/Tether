package hub_test

import (
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"

	"golang.org/x/sys/windows/registry"

	hubv1 "github.com/kheesu/tether/server/gen/tether/hub/v1"
	"github.com/kheesu/tether/server/gen/tether/hub/v1/hubv1connect"
	nodev1 "github.com/kheesu/tether/server/gen/tether/node/v1"
	"github.com/kheesu/tether/server/gen/tether/node/v1/nodev1connect"
	"github.com/kheesu/tether/server/hub"
	"github.com/kheesu/tether/server/hub/nodes"
	"github.com/kheesu/tether/server/internal/buildid"
	"github.com/kheesu/tether/server/node"
)

// TestWindowsSSHNode adds this Windows machine over its own OpenSSH Server
// as a node running on Windows: installed over SFTP, attached through
// OpenSSH's default shell, whichever the CI set, its daemon breaking away
// from the session's job and so outliving the session, and running an
// agent session. It does so with --remote-dir relative to the home and
// absolute. $TETHER_TEST_WINDOWS_SSH names an ssh host of this machine
// whose user is the test's.
func TestWindowsSSHNode(t *testing.T) {
	host := os.Getenv("TETHER_TEST_WINDOWS_SSH")
	if host == "" {
		t.Skip("set TETHER_TEST_WINDOWS_SSH to an ssh host that reaches this machine")
	}
	dist := t.TempDir()
	distBin := filepath.Join(dist, fmt.Sprintf("tether-node_windows_%s.exe", runtime.GOARCH))
	build(t, distBin, "../cmd/tether-node")
	wantBuild, err := buildid.Of(distBin)
	if err != nil {
		t.Fatal(err)
	}
	bin := tools(t)
	// The node finds the fake claude on the user's Path in the registry,
	// which it adopts: an ssh session knows nothing of the test's PATH.
	userPath(t, bin)
	home, err := os.UserHomeDir()
	if err != nil {
		t.Fatal(err)
	}
	// The long name: a temporary directory may be given as C:\Users\RUNNER~1.
	temp, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct{ name, remoteDir, root string }{
		{"relative", ".tether-ci", filepath.Join(home, ".tether-ci")},
		{"absolute", filepath.ToSlash(temp) + "/remote", filepath.Join(temp, "remote")},
	} {
		t.Run(tc.name, func(t *testing.T) {
			layout := node.Layout{Root: filepath.Join(tc.root, "node")}
			t.Cleanup(func() { stopDaemon(t, layout) })
			_, statErr := os.Stat(filepath.Join(tc.root, "bin", wantBuild, "tether-node.exe"))
			fresh := os.IsNotExist(statErr)

			th := startHub(t, bin, hub.Config{Dist: nodes.Dist{Dir: dist}, RemoteDir: tc.remoteDir})
			nodesAPI := hubv1connect.NewNodeServiceClient(th.client(""))
			if _, err := nodesAPI.AddNode(th.ctx, &hubv1.AddNodeRequest{SshHost: host}); err != nil {
				t.Fatal(err)
			}
			name := "nodes/" + host
			var installed bool
			online := waitFor(t, th.events, "Windows node online", func(ev *hubv1.Event) bool {
				n := ev.GetNode().GetNode()
				if n.GetName() == name && strings.HasPrefix(n.GetPhase(), "安装节点程序") {
					installed = true
				}
				if n.GetName() == name && n.GetError() != "" {
					t.Logf("%s: %s", name, n.GetError())
				}
				return nodeOnline(name)(ev)
			})
			info := online.GetNode().GetNode().GetInfo()
			if info.GetOs() != "windows" || info.GetBuild() != wantBuild || installed != fresh {
				t.Fatalf("info %v, installed %v; want build %s, installed %v", info, installed, wantBuild, fresh)
			}
			if _, err := os.Stat(filepath.Join(tc.root, "bin", wantBuild, "tether-node.exe")); err != nil {
				t.Fatal(err)
			}

			// The workspace outlives the subtest: the remote daemon, stopped
			// last, keeps the agent running in it until then.
			workspace := filepath.Join(temp, tc.name+"-workspace")
			if err := os.Mkdir(workspace, 0o700); err != nil {
				t.Fatal(err)
			}
			api := th.client("/" + name)
			ws, err := nodev1connect.NewWorkspaceServiceClient(api).CreateWorkspace(th.ctx, &nodev1.CreateWorkspaceRequest{Path: workspace})
			if err != nil {
				t.Fatal(err)
			}
			created, err := nodev1connect.NewSessionServiceClient(api).CreateSession(th.ctx, &nodev1.CreateSessionRequest{
				Workspace: ws.Workspace.Name, Agent: "claude", Text: "hello from Windows over ssh",
			})
			if err != nil {
				t.Fatal(err)
			}
			session := created.Session.Name
			waitFor(t, th.events, "echo on the Windows node", itemText("echo: hello from Windows over ssh"))
			waitFor(t, th.events, "Windows session idle", sessionIdle(session))

			// Removing the node ends its ssh session; the daemon, which broke
			// away from the session's job, is still the one serving after the
			// node is added again.
			if _, err := nodesAPI.RemoveNode(th.ctx, &hubv1.RemoveNodeRequest{Name: name}); err != nil {
				t.Fatal(err)
			}
			if _, err := nodesAPI.AddNode(th.ctx, &hubv1.AddNodeRequest{SshHost: host}); err != nil {
				t.Fatal(err)
			}
			again := waitFor(t, th.events, "Windows node online again", nodeOnline(name)).GetNode().GetNode().GetInfo()
			if !again.GetStartTime().AsTime().Equal(info.GetStartTime().AsTime()) {
				t.Errorf("the daemon started again at %v, first at %v: it ended with the ssh session", again.GetStartTime().AsTime(), info.GetStartTime().AsTime())
			}
			list, err := nodev1connect.NewSessionServiceClient(th.client("/"+name)).ListSessions(th.ctx, &nodev1.ListSessionsRequest{})
			// A relative --remote-dir keeps its state across the CI's runs.
			if err != nil || !slices.ContainsFunc(list.Sessions, func(s *nodev1.Session) bool { return s.Name == session }) {
				t.Fatalf("sessions %v, %v; want %s", list, err, session)
			}
		})
	}
}

// userPath puts dir first on the user's Path in the registry until the test
// ends.
func userPath(t *testing.T, dir string) {
	t.Helper()
	key, err := registry.OpenKey(registry.CURRENT_USER, "Environment", registry.QUERY_VALUE|registry.SET_VALUE)
	if err != nil {
		t.Fatal(err)
	}
	defer key.Close()
	old, kind, err := key.GetStringValue("Path")
	existed := err == nil
	if err != nil && err != registry.ErrNotExist {
		t.Fatal(err)
	}
	if err := key.SetExpandStringValue("Path", dir+";"+old); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		key, err := registry.OpenKey(registry.CURRENT_USER, "Environment", registry.SET_VALUE)
		if err != nil {
			t.Error(err)
			return
		}
		defer key.Close()
		switch {
		case !existed:
			err = key.DeleteValue("Path")
		case kind == registry.EXPAND_SZ:
			err = key.SetExpandStringValue("Path", old)
		default:
			err = key.SetStringValue("Path", old)
		}
		if err != nil {
			t.Error(err)
		}
	})
}
