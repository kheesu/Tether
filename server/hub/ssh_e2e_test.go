package hub_test

import (
	"fmt"
	"net"
	"os"
	"os/exec"
	"os/user"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"
	"time"

	hubv1 "github.com/kheesu/tether/server/gen/tether/hub/v1"
	"github.com/kheesu/tether/server/gen/tether/hub/v1/hubv1connect"
	nodev1 "github.com/kheesu/tether/server/gen/tether/node/v1"
	"github.com/kheesu/tether/server/gen/tether/node/v1/nodev1connect"
	"github.com/kheesu/tether/server/hub"
	"github.com/kheesu/tether/server/hub/nodes"
	"github.com/kheesu/tether/server/internal/buildid"
	"github.com/kheesu/tether/server/node"
)

// TestSSHNode adds a machine over ssh — a throwaway sshd on 127.0.0.1 — and
// checks that the hub installs the node program, runs a session there, and
// replaces the daemon when the hub ships another build. It starts daemons,
// so it runs only with TETHER_TEST_SSHD=1.
func TestSSHNode(t *testing.T) {
	if os.Getenv("TETHER_TEST_SSHD") != "1" {
		t.Skip("set TETHER_TEST_SSHD=1 to run a temporary sshd")
	}
	dir := t.TempDir()
	dist := filepath.Join(dir, "dist")
	distBin := filepath.Join(dist, fmt.Sprintf("tether-node_%s_%s", runtime.GOOS, runtime.GOARCH))
	build(t, distBin, "../cmd/tether-node")

	bin := tools(t)
	sshConfig := startSSHD(t, dir, bin)
	remoteDir := filepath.Join(dir, "remote")
	t.Cleanup(func() { stopDaemon(t, node.Layout{Root: filepath.Join(remoteDir, "node")}) })
	sshHub := startHub(t, bin, hub.Config{Dist: nodes.Dist{Dir: dist}, RemoteDir: remoteDir, SSHConfig: sshConfig})
	nodesAPI := hubv1connect.NewNodeServiceClient(sshHub.client(""))

	hosts, err := nodesAPI.ListSshHosts(sshHub.ctx, &hubv1.ListSshHostsRequest{})
	if err != nil || len(hosts.Hosts) != 1 || hosts.Hosts[0].Alias != "test-vps" {
		t.Fatalf("ssh hosts %v, %v", hosts, err)
	}
	added, err := nodesAPI.AddNode(sshHub.ctx, &hubv1.AddNodeRequest{SshHost: "test-vps"})
	if err != nil {
		t.Fatal(err)
	}
	if added.Node.Name != "nodes/test-vps" {
		t.Fatalf("node %v", added.Node)
	}
	var installed bool
	online := waitFor(t, sshHub.events, "ssh node online", func(ev *hubv1.Event) bool {
		n := ev.GetNode().GetNode()
		if n.GetName() == "nodes/test-vps" && strings.HasPrefix(n.GetPhase(), "安装节点程序") {
			installed = true
		}
		return nodeOnline("nodes/test-vps")(ev)
	})
	firstBuild, _ := buildid.Of(distBin)
	if !installed || online.GetNode().GetNode().GetInfo().GetBuild() != firstBuild {
		t.Fatalf("installed=%v node %v, want build %s", installed, online.GetNode().GetNode(), firstBuild)
	}

	name := createSession(t, sshHub, "test-vps", "hello over ssh")
	waitFor(t, sshHub.events, "remote echo", itemText("echo: hello over ssh"))
	waitFor(t, sshHub.events, "remote session idle", sessionIdle(name))

	// A turn waiting for its permission answer keeps running across builds.
	busy := createSession(t, sshHub, "test-vps", "please run it")
	waitFor(t, sshHub.events, "pending prompt", func(ev *hubv1.Event) bool {
		return slices.ContainsFunc(ev.GetNodeEvent().GetEvent().GetItems().GetUpsert(), func(it *nodev1.Item) bool {
			return it.GetPrompt().GetState() == nodev1.PromptState_PROMPT_STATE_PENDING
		})
	})

	// Ship another build: re-adding the machine installs it. The daemon,
	// whose sessions survive in its state directory, keeps serving while the
	// turn runs, its pending build shown, and is replaced once the turn ends.
	build(t, distBin, "../cmd/tether-node", "-ldflags", "-X github.com/kheesu/tether/server/internal/version.Version=0.1.0-next")
	nextBuild, _ := buildid.Of(distBin)
	if nextBuild == firstBuild {
		t.Fatal("rebuild kept the build id")
	}
	if _, err := nodesAPI.RemoveNode(sshHub.ctx, &hubv1.RemoveNodeRequest{Name: "nodes/test-vps"}); err != nil {
		t.Fatal(err)
	}
	if _, err := nodesAPI.AddNode(sshHub.ctx, &hubv1.AddNodeRequest{SshHost: "test-vps"}); err != nil {
		t.Fatal(err)
	}
	kept := waitFor(t, sshHub.events, "node online with a pending build", nodeOnline("nodes/test-vps")).GetNode().GetNode()
	if kept.GetInfo().GetBuild() != firstBuild || kept.GetPendingBuild() != nextBuild {
		t.Fatalf("node %v, want build %s pending %s", kept, firstBuild, nextBuild)
	}
	sessions := nodev1connect.NewSessionServiceClient(sshHub.client("/nodes/test-vps"))
	if _, err := sessions.Interrupt(sshHub.ctx, &nodev1.InterruptRequest{Session: busy}); err != nil {
		t.Fatal(err)
	}
	var replaced bool
	online = waitFor(t, sshHub.events, "upgraded node online", func(ev *hubv1.Event) bool {
		n := ev.GetNode().GetNode()
		if n.GetName() == "nodes/test-vps" && strings.HasPrefix(n.GetPhase(), "更新节点程序") {
			replaced = true
		}
		return nodeOnline("nodes/test-vps")(ev)
	})
	info := online.GetNode().GetNode().GetInfo()
	if !replaced || info.GetBuild() != nextBuild || info.GetVersion() != "0.1.0-next" || online.GetNode().GetNode().GetPendingBuild() != "" {
		t.Fatalf("replaced=%v node %v, want build %s", replaced, online.GetNode().GetNode(), nextBuild)
	}
	list, err := sessions.ListSessions(sshHub.ctx, &nodev1.ListSessionsRequest{})
	if err != nil || len(list.Sessions) != 2 {
		t.Fatalf("sessions after upgrade %v, %v", list, err)
	}
}

// startSSHD runs sshd on a free 127.0.0.1 port, accepting a key made for the
// test, and returns an ssh config whose host "test-vps" reaches it. Sessions
// get pathPrefix in front of PATH, so the remote node finds the fake claude,
// and a home of their own: the login shell would read the real one's rc
// files, which put the directories of the installed agents first.
func startSSHD(t *testing.T, dir, pathPrefix string) string {
	t.Helper()
	sshd, err := exec.LookPath("sshd")
	if err != nil {
		sshd = "/usr/sbin/sshd"
	}
	if _, err := os.Stat(sshd); err != nil {
		t.Skip("sshd is not installed")
	}
	keygen := func(path string) {
		if out, err := exec.Command("ssh-keygen", "-q", "-t", "ed25519", "-N", "", "-f", path).CombinedOutput(); err != nil {
			t.Fatalf("ssh-keygen: %v %s", err, out)
		}
	}
	hostKey, clientKey := filepath.Join(dir, "host_key"), filepath.Join(dir, "client_key")
	keygen(hostKey)
	keygen(clientKey)
	pub, err := os.ReadFile(clientKey + ".pub")
	if err != nil {
		t.Fatal(err)
	}
	authorized := filepath.Join(dir, "authorized_keys")
	if err := os.WriteFile(authorized, pub, 0o600); err != nil {
		t.Fatal(err)
	}
	port := freePort(t)
	sshdConfig := filepath.Join(dir, "sshd_config")
	writeFile(t, sshdConfig, fmt.Sprintf(`Port %d
ListenAddress 127.0.0.1
HostKey %s
PidFile %s
AuthorizedKeysFile %s
PasswordAuthentication no
KbdInteractiveAuthentication no
UsePAM no
StrictModes no
PermitRootLogin yes
SetEnv PATH=%s:/usr/local/bin:/usr/bin:/bin HOME=%s
`, port, hostKey, filepath.Join(dir, "sshd.pid"), authorized, pathPrefix, t.TempDir()))
	logFile, err := os.Create(filepath.Join(dir, "sshd.log"))
	if err != nil {
		t.Fatal(err)
	}
	defer logFile.Close()
	cmd := exec.Command(sshd, "-D", "-e", "-f", sshdConfig)
	cmd.Stderr = logFile
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		cmd.Process.Kill()
		cmd.Wait()
	})
	waitPort(t, port)

	me, err := user.Current()
	if err != nil {
		t.Fatal(err)
	}
	sshConfig := filepath.Join(dir, "ssh_config")
	writeFile(t, sshConfig, fmt.Sprintf(`Host test-vps
  HostName 127.0.0.1
  Port %d
  User %s
  IdentityFile %s
  IdentitiesOnly yes
  StrictHostKeyChecking no
  UserKnownHostsFile /dev/null
  LogLevel ERROR
`, port, me.Username, clientKey))
	return sshConfig
}

func freePort(t *testing.T) int {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer ln.Close()
	return ln.Addr().(*net.TCPAddr).Port
}

func waitPort(t *testing.T, port int) {
	deadline := time.Now().Add(10 * time.Second)
	for time.Now().Before(deadline) {
		if c, err := net.Dial("tcp", fmt.Sprintf("127.0.0.1:%d", port)); err == nil {
			c.Close()
			return
		}
		time.Sleep(50 * time.Millisecond)
	}
	t.Fatalf("sshd did not listen on %d", port)
}

func writeFile(t *testing.T, path, content string) {
	if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}
}

// TestSSHNodeErrorInLegacyEncoding adds a machine whose shell answers in GBK,
// as cmd.exe on a Chinese Windows does: the node's error reaches clients in
// the event stream and the node list instead of failing both, which proto
// would for a string that is no UTF-8.
func TestSSHNodeErrorInLegacyEncoding(t *testing.T) {
	bin := tools(t)
	// "'uname' 不是内部或外部命令，也不是可运行的程序" in GBK.
	gbk := `'uname' \262\273\312\307\304\332\262\277\273\362\315\342\262\277\303\374\301\356\243\254\322\262\262\273\312\307\277\311\324\313\320\320\265\304\263\314\320\362`
	script := "#!/bin/sh\nprintf \"" + gbk + "\\n\" >&2\nexit 1\n"
	if err := os.WriteFile(filepath.Join(bin, "ssh"), []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	th := startHub(t, bin, hub.Config{Dist: nodes.Dist{Dir: t.TempDir()}, RemoteDir: ".tether"})
	hello := waitFor(t, th.events, "hello", func(ev *hubv1.Event) bool { return ev.GetHello() != nil })
	nodesAPI := hubv1connect.NewNodeServiceClient(th.client(""))
	if _, err := nodesAPI.AddNode(th.ctx, &hubv1.AddNodeRequest{SshHost: "win-pc"}); err != nil {
		t.Fatal(err)
	}
	ev := waitFor(t, th.events, "win-pc offline", func(ev *hubv1.Event) bool {
		n := ev.GetNode().GetNode()
		return n.GetName() == "nodes/win-pc" && n.GetState() == hubv1.NodeState_NODE_STATE_OFFLINE
	})
	if msg := ev.GetNode().GetNode().GetError(); !strings.Contains(msg, "'uname' �") {
		t.Fatalf("error %q", msg)
	}
	list, err := nodesAPI.ListNodes(th.ctx, &hubv1.ListNodesRequest{})
	if err != nil || len(list.Nodes) != 2 {
		t.Fatalf("nodes %v, %v", list, err)
	}
	// A client resuming from before the error has it replayed.
	stream, err := hubv1connect.NewEventServiceClient(th.client("")).Watch(th.ctx, &hubv1.WatchRequest{Entry: &hubv1.Cursor{Boot: hello.GetHello().Boot, Seq: ev.Seq - 1}})
	if err != nil {
		t.Fatal(err)
	}
	defer stream.Close()
	for {
		msg, err := stream.Receive()
		if err != nil {
			t.Fatalf("resumed watch: %v", err)
		}
		if msg.Event.Seq == ev.Seq {
			break
		}
	}
}
