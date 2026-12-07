package hub_test

import (
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"connectrpc.com/connect/v2"

	hubv1 "github.com/kheesu/tether/server/gen/tether/hub/v1"
	"github.com/kheesu/tether/server/gen/tether/hub/v1/hubv1connect"
	"github.com/kheesu/tether/server/hub"
	"github.com/kheesu/tether/server/hub/nodes"
	"github.com/kheesu/tether/server/internal/buildid"
	"github.com/kheesu/tether/server/node"
)

// fakeWindows builds fake wsl.exe and powershell programs into bin, with the
// WSL distributions given; each distribution's home is bin/wsl-<name>.
func fakeWindows(t *testing.T, bin string, distros ...string) {
	t.Helper()
	build(t, filepath.Join(bin, "wsl.exe"), "./testdata/fakewsl")
	build(t, filepath.Join(bin, "powershell"), "./testdata/fakepowershell")
	writeFile(t, filepath.Join(bin, "fakewsl-distros"), strings.Join(distros, "\n"))
}

// linuxDist builds the node program a WSL distribution runs, which needs the
// tests to run on Linux, and returns its directory and build.
func linuxDist(t *testing.T) (dir, build string) {
	t.Helper()
	if runtime.GOOS != "linux" {
		t.Skip("a WSL distribution runs Linux programs")
	}
	dir = t.TempDir()
	bin := filepath.Join(dir, fmt.Sprintf("tether-node_linux_%s", runtime.GOARCH))
	buildBin(t, bin)
	build, err := buildid.Of(bin)
	if err != nil {
		t.Fatal(err)
	}
	return dir, build
}

func buildBin(t *testing.T, out string) { build(t, out, "../cmd/tether-node") }

func nodeState(name string, state hubv1.NodeState) func(*hubv1.Event) bool {
	return func(ev *hubv1.Event) bool {
		n := ev.GetNode().GetNode()
		return n.GetName() == name && n.GetState() == state
	}
}

// TestSSHWSLNode adds a WSL distribution of a Windows machine reached over
// ssh — a throwaway sshd whose sessions find fake wsl.exe and powershell
// programs — and checks that the hub installs the node program in the
// distribution's home and runs a session there. A missing distribution is
// explained with the ones there are. It runs only with TETHER_TEST_SSHD=1.
func TestSSHWSLNode(t *testing.T) {
	if os.Getenv("TETHER_TEST_SSHD") != "1" {
		t.Skip("set TETHER_TEST_SSHD=1 to run a temporary sshd")
	}
	dist, build := linuxDist(t)
	bin := tools(t)
	fakeWindows(t, bin, "Ubuntu-24.04", "docker-desktop")
	sshConfig := startSSHD(t, t.TempDir(), bin)
	distroHome := filepath.Join(bin, "wsl-Ubuntu-24.04")
	t.Cleanup(func() { stopDaemon(t, node.Layout{Root: filepath.Join(distroHome, ".tether", "node")}) })
	th := startHub(t, bin, hub.Config{Dist: nodes.Dist{Dir: dist}, RemoteDir: ".tether", SSHConfig: sshConfig})
	nodesAPI := hubv1connect.NewNodeServiceClient(th.client(""))

	added, err := nodesAPI.AddNode(th.ctx, &hubv1.AddNodeRequest{SshHost: "test-vps", WslDistro: "Ubuntu-24.04"})
	if err != nil {
		t.Fatal(err)
	}
	if n := added.Node; n.Name != "nodes/test-vps-ubuntu-24-04" || n.Title != "test-vps · WSL Ubuntu-24.04" || n.Transport != "ssh test-vps · WSL Ubuntu-24.04" || n.SshHost != "test-vps" || n.WslDistro != "Ubuntu-24.04" {
		t.Fatalf("node %v", n)
	}
	var installed bool
	online := waitFor(t, th.events, "WSL node online", func(ev *hubv1.Event) bool {
		n := ev.GetNode().GetNode()
		if n.GetName() == "nodes/test-vps-ubuntu-24-04" && strings.HasPrefix(n.GetPhase(), "安装节点程序") {
			installed = true
		}
		return nodeOnline("nodes/test-vps-ubuntu-24-04")(ev)
	})
	if info := online.GetNode().GetNode().GetInfo(); !installed || info.GetBuild() != build || info.GetHomeDir() != distroHome {
		t.Fatalf("installed=%v info %v, want build %s in %s", installed, info, build, distroHome)
	}
	if _, err := os.Stat(filepath.Join(distroHome, ".tether", "bin", build, "tether-node")); err != nil {
		t.Fatalf("node program not in the distribution: %v", err)
	}

	name := createSession(t, th, "test-vps-ubuntu-24-04", "hello from WSL")
	waitFor(t, th.events, "echo in WSL", itemText("echo: hello from WSL"))
	waitFor(t, th.events, "WSL session idle", sessionIdle(name))

	if _, err := nodesAPI.AddNode(th.ctx, &hubv1.AddNodeRequest{SshHost: "test-vps", WslDistro: "Debian"}); err != nil {
		t.Fatal(err)
	}
	ev := waitFor(t, th.events, "missing distribution offline", nodeState("nodes/test-vps-debian", hubv1.NodeState_NODE_STATE_OFFLINE))
	if msg := ev.GetNode().GetNode().GetError(); !strings.Contains(msg, "test-vps 上没有名为 Debian 的 WSL 分发") || !strings.Contains(msg, "可用的 WSL 分发：Ubuntu-24.04。") {
		t.Fatalf("error %q", msg)
	}
}

// TestLocalWSLNode adds a WSL distribution of the hub's own machine, which
// the hub reaches through wsl.exe — a fake one — as a hub on Windows does.
func TestLocalWSLNode(t *testing.T) {
	dist, build := linuxDist(t)
	bin := tools(t)
	fakeWindows(t, bin, "Ubuntu")
	distroHome := filepath.Join(bin, "wsl-Ubuntu")
	t.Cleanup(func() { stopDaemon(t, node.Layout{Root: filepath.Join(distroHome, ".tether", "node")}) })
	th := startHub(t, bin, hub.Config{Dist: nodes.Dist{Dir: dist}, RemoteDir: ".tether"})
	nodesAPI := hubv1connect.NewNodeServiceClient(th.client(""))

	if _, err := nodesAPI.AddNode(th.ctx, &hubv1.AddNodeRequest{WslDistro: "Ubuntu"}); connect.CodeOf(err) != connect.CodeFailedPrecondition {
		t.Fatalf("local WSL on a hub not on Windows: %v", err)
	}
	hub.SetHubOS(t, "windows")
	added, err := nodesAPI.AddNode(th.ctx, &hubv1.AddNodeRequest{WslDistro: "Ubuntu"})
	if err != nil {
		t.Fatal(err)
	}
	if n := added.Node; n.Name != "nodes/wsl-ubuntu" || n.Title != "WSL Ubuntu" || n.Transport != "WSL Ubuntu" || n.SshHost != "" {
		t.Fatalf("node %v", n)
	}
	online := waitFor(t, th.events, "local WSL node online", nodeOnline("nodes/wsl-ubuntu"))
	if info := online.GetNode().GetNode().GetInfo(); info.GetBuild() != build || info.GetHomeDir() != distroHome {
		t.Fatalf("info %v, want build %s in %s", info, build, distroHome)
	}
	name := createSession(t, th, "wsl-ubuntu", "hello local WSL")
	waitFor(t, th.events, "echo in local WSL", itemText("echo: hello local WSL"))
	waitFor(t, th.events, "local WSL session idle", sessionIdle(name))

	// wsl.exe's complaint about a missing distribution arrives readable.
	if _, err := nodesAPI.AddNode(th.ctx, &hubv1.AddNodeRequest{WslDistro: "Debian"}); err != nil {
		t.Fatal(err)
	}
	ev := waitFor(t, th.events, "missing local distribution offline", nodeState("nodes/wsl-debian", hubv1.NodeState_NODE_STATE_OFFLINE))
	if msg := ev.GetNode().GetNode().GetError(); !strings.Contains(msg, "WSL Debian: There is no distribution with the supplied name.") {
		t.Fatalf("error %q", msg)
	}
}

// TestSSHHostRunningWindows reaches a Windows machine through a fake ssh: its
// cmd.exe fails every command in GBK, and its PowerShell answers the hub's
// probe. Without a distribution the hub goes on to a node on Windows itself,
// here missing its program; otherwise the error says what to do.
func TestSSHHostRunningWindows(t *testing.T) {
	bin := tools(t)
	gbk := `'uname' \262\273\312\307\304\332\262\277\273\362\315\342\262\277\303\374\301\356`
	script := `#!/bin/sh
for last; do :; done
case "$last" in
powershell*)
	printf '__TETHER_WINDOWS__ AMD64\r\n__TETHER_SHELL__ %s\r\n__TETHER_WSL__ Ubuntu-24.04\r\n__TETHER_WSL__ docker-desktop\r\n' "$(cat "$(dirname "$0")/fakewsl-shell")" ;;
*)
	printf "` + gbk + `\n" >&2
	exit 1 ;;
esac
`
	writeFile(t, filepath.Join(bin, "ssh"), script)
	os.Chmod(filepath.Join(bin, "ssh"), 0o755)
	writeFile(t, filepath.Join(bin, "fakewsl-shell"), `C:\Windows\System32\WindowsPowerShell\v1.0\powershell.exe`)
	th := startHub(t, bin, hub.Config{Dist: nodes.Dist{Dir: t.TempDir()}, RemoteDir: ".tether"})
	nodesAPI := hubv1connect.NewNodeServiceClient(th.client(""))

	for _, req := range []*hubv1.AddNodeRequest{{}, {SshHost: "-oProxyCommand=x"}, {SshHost: "win-pc", WslDistro: "Ubuntu 24.04"}, {SshHost: "win-pc", WslDistro: "a&b"}} {
		if _, err := nodesAPI.AddNode(th.ctx, req); connect.CodeOf(err) != connect.CodeInvalidArgument {
			t.Errorf("AddNode(%v): %v, want InvalidArgument", req, err)
		}
	}
	for _, tc := range []struct {
		req   *hubv1.AddNodeRequest
		name  string
		shell string
		want  []string
	}{
		{&hubv1.AddNodeRequest{SshHost: "win-pc"}, "nodes/win-pc", "", []string{"no node program for windows/amd64"}},
		{&hubv1.AddNodeRequest{SshHost: "win-pc", WslDistro: "Debian"}, "nodes/win-pc-debian", "", []string{"win-pc 上没有名为 Debian 的 WSL 分发", "可用的 WSL 分发：Ubuntu-24.04。"}},
		// PowerShell as the default shell passes a node's connection.
		{&hubv1.AddNodeRequest{SshHost: "win-pc", WslDistro: "Ubuntu-24.04"}, "nodes/win-pc-ubuntu-24-04", "", []string{"'uname' �"}},
		{&hubv1.AddNodeRequest{SshHost: "win-pc"}, "nodes/win-pc-2", `C:\Program Files\Git\bin\bash.exe`, []string{`默认 shell 是 C:\Program Files\Git\bin\bash.exe`}},
	} {
		if tc.shell != "" {
			writeFile(t, filepath.Join(bin, "fakewsl-shell"), tc.shell)
		}
		if _, err := nodesAPI.AddNode(th.ctx, tc.req); err != nil {
			t.Fatal(err)
		}
		ev := waitFor(t, th.events, tc.name+" offline", nodeState(tc.name, hubv1.NodeState_NODE_STATE_OFFLINE))
		msg := ev.GetNode().GetNode().GetError()
		for _, want := range tc.want {
			if !strings.Contains(msg, want) {
				t.Errorf("%s: error %q, want %q in it", tc.name, msg, want)
			}
		}
		if strings.Contains(msg, "docker-desktop") {
			t.Errorf("%s: error %q offers Docker Desktop's distribution", tc.name, msg)
		}
	}
}
