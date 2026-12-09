package node

import (
	"context"
	"fmt"
	"log/slog"
	"net"
	"os/exec"
	"sync"
	"time"

	"github.com/kheesu/tether/server/hub/sshx"
)

// portForwards keeps the servers of remote workspaces reachable on this
// node's loopback, where previews, the browser and port forwards of the
// clients dial: one ssh -L per host and remote port, started when a scan
// finds the server, started again when its connection drops, and stopped
// once scans have not found the server for a while.
type portForwards struct {
	ssh *sshx.Client

	mu    sync.Mutex
	byKey map[forwardKey]*forward
}

type forwardKey struct {
	host   string
	remote uint32
}

type forward struct {
	local uint32
	cmd   *exec.Cmd
	done  chan struct{}
	seen  time.Time
}

// forwardIdle is how long a forward outlives the last scan that found its
// server.
const forwardIdle = time.Minute

func newPortForwards(ssh *sshx.Client) *portForwards {
	return &portForwards{ssh: ssh, byKey: map[forwardKey]*forward{}}
}

// ensure returns the loopback port that reaches remote on host, starting
// the forward if it is not running.
func (f *portForwards) ensure(host string, remote uint32) (uint32, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	k := forwardKey{host, remote}
	fw := f.byKey[k]
	if fw != nil {
		select {
		case <-fw.done:
		default:
			fw.seen = time.Now()
			return fw.local, nil
		}
	}
	// Keep the local port across reconnects, else the remote one, so that
	// URLs stay the same.
	local := remote
	if fw != nil {
		local = fw.local
	}
	local, err := freeLoopbackPort(local)
	if err != nil {
		return 0, err
	}
	cmd, err := f.ssh.ForwardCommand(context.Background(), host, local, remote)
	if err != nil {
		return 0, err
	}
	if err := cmd.Start(); err != nil {
		return 0, fmt.Errorf("forward port %d of %s: %w", remote, host, err)
	}
	fw = &forward{local: local, cmd: cmd, done: make(chan struct{}), seen: time.Now()}
	go func() {
		err := cmd.Wait()
		close(fw.done)
		slog.Debug("port forward ended", "host", host, "remote", remote, "local", local, "err", err)
	}()
	f.byKey[k] = fw
	return local, nil
}

// prune stops forwards whose server scans have not found for forwardIdle.
func (f *portForwards) prune() {
	f.mu.Lock()
	defer f.mu.Unlock()
	for k, fw := range f.byKey {
		if time.Since(fw.seen) > forwardIdle {
			fw.cmd.Process.Kill()
			delete(f.byKey, k)
		}
	}
}

// pids are the ssh processes, which listen on this node's loopback.
func (f *portForwards) pids() []int {
	f.mu.Lock()
	defer f.mu.Unlock()
	out := make([]int, 0, len(f.byKey))
	for _, fw := range f.byKey {
		out = append(out, fw.cmd.Process.Pid)
	}
	return out
}

func (f *portForwards) Close() {
	f.mu.Lock()
	defer f.mu.Unlock()
	for k, fw := range f.byKey {
		fw.cmd.Process.Kill()
		delete(f.byKey, k)
	}
}

// freeLoopbackPort is want when nothing listens on it, else a port the
// system picks.
func freeLoopbackPort(want uint32) (uint32, error) {
	for _, addr := range []string{fmt.Sprintf("127.0.0.1:%d", want), "127.0.0.1:0"} {
		l, err := net.Listen("tcp", addr)
		if err != nil {
			continue
		}
		port := uint32(l.Addr().(*net.TCPAddr).Port)
		l.Close()
		return port, nil
	}
	return 0, fmt.Errorf("no free loopback port")
}
