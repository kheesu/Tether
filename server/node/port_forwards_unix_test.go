//go:build !windows

package node

import (
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	nodev1 "github.com/kheesu/tether/server/gen/tether/node/v1"
	"github.com/kheesu/tether/server/internal/sshdtest"
)

// A server that a process in a remote workspace's directory listens on is
// listed with its host and port there, reached through a loopback port of
// the node, and stopped on the host.
func TestRemotePorts(t *testing.T) {
	cfg := sshdtest.Start(t, "", t.TempDir())
	python, err := exec.LookPath("python3")
	if err != nil {
		t.Skip("no python3")
	}
	n := openNode(t, t.TempDir(), newAgentLog())
	defer n.Close()
	n.targets.SSH.ConfigFile = cfg
	n.targets.SSH.ControlDir = t.TempDir()
	dir := t.TempDir()
	os.WriteFile(filepath.Join(dir, "index.html"), []byte("<title>remote-page</title>"), 0o644)
	ws, err := n.workspaces.create(sshdtest.Alias+":"+dir, "", "")
	if err != nil {
		t.Fatal(err)
	}

	// The host is this machine: its server holds the remote port, so the
	// forward takes another one.
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	remotePort := uint32(l.Addr().(*net.TCPAddr).Port)
	l.Close()
	server := exec.Command(python, "-m", "http.server", "--bind", "127.0.0.1", fmt.Sprint(remotePort))
	server.Dir = dir
	if err := server.Start(); err != nil {
		t.Fatal(err)
	}
	defer server.Process.Kill()
	exited := make(chan struct{})
	go func() { server.Wait(); close(exited) }()

	svc := portService{n}
	var found *nodev1.ListeningPort
	for deadline := time.Now().Add(20 * time.Second); found == nil; {
		list, err := svc.scan(t.Context())
		if err != nil {
			t.Fatal(err)
		}
		for _, p := range list {
			if p.Host == sshdtest.Alias && p.RemotePort == remotePort {
				found = p
			}
			if p.Host == "" && p.Port == remotePort && p.Workspace != "" {
				t.Errorf("the remote server is listed as this node's: %v", p)
			}
		}
		if time.Now().After(deadline) {
			t.Fatalf("no remote port %d in %v", remotePort, list)
		}
		time.Sleep(200 * time.Millisecond)
	}
	if found.Workspace != ws.Name || found.Cwd != dir || found.Port == remotePort || found.Pid != uint32(server.Process.Pid) {
		t.Fatalf("port %v", found)
	}

	var body string
	for deadline := time.Now().Add(20 * time.Second); !strings.Contains(body, "remote-page"); time.Sleep(200 * time.Millisecond) {
		if time.Now().After(deadline) {
			t.Fatalf("no page through port %d: %q", found.Port, body)
		}
		res, err := http.Get(fmt.Sprintf("http://127.0.0.1:%d/", found.Port))
		if err != nil {
			continue
		}
		b, _ := io.ReadAll(res.Body)
		res.Body.Close()
		body = string(b)
	}

	if _, err := svc.KillPort(t.Context(), &nodev1.KillPortRequest{Pid: found.Pid, Workspace: ws.Name}); err != nil {
		t.Fatal(err)
	}
	select {
	case <-exited:
	case <-time.After(10 * time.Second):
		t.Fatal("the server is still running")
	}
}
