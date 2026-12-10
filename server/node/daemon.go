package node

import (
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"log/slog"
	"net"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"time"

	"connectrpc.com/connect/v2"
	"connectrpc.com/connect/v2/connecthttp"
	"golang.org/x/net/http2"

	nodev1 "github.com/kheesu/tether/server/gen/tether/node/v1"
	"github.com/kheesu/tether/server/gen/tether/node/v1/nodev1connect"
	"github.com/kheesu/tether/server/internal/sockpath"
	"github.com/kheesu/tether/server/internal/sysproc"

	"github.com/kheesu/tether/server/internal/l10n"
)

// Layout is where a node keeps its files.
type Layout struct{ Root string }

// DefaultLayout is ~/.tether/node.
func DefaultLayout() (Layout, error) {
	home, err := os.UserHomeDir()
	if err != nil {
		return Layout{}, err
	}
	return Layout{Root: filepath.Join(home, ".tether", "node")}, nil
}

// Socket is the owner's socket, beside tmux.sock in <root>/run unless the
// path is too long for a socket (sockpath.Dir).
func (l Layout) Socket() string {
	return filepath.Join(sockpath.Dir(filepath.Join(l.Root, "run"), len("node.sock")), "node.sock")
}
func (l Layout) OrchDir() string { return filepath.Join(l.Root, "orch") }

// OrchSocket is the agents' socket in <root>/orch, or apart from the owner's
// socket where its path is too long, so a sandbox mounting its directory
// still cannot reach the owner's.
func (l Layout) OrchSocket() string {
	return filepath.Join(sockpath.Dir(l.OrchDir(), len("s.sock")), "s.sock")
}
func (l Layout) OrchCLI() string {
	name := "tether-node"
	if runtime.GOOS == "windows" {
		name += ".exe"
	}
	return filepath.Join(l.Root, "orch", name)
}

// BuildBin is where InstallBuild places an executable for build.
func (l Layout) BuildBin(build string) string {
	name := "tether-node"
	if runtime.GOOS == "windows" {
		name += ".exe"
	}
	return filepath.Join(l.Root, "bin", build, name)
}
func (l Layout) lock() string    { return filepath.Join(l.Root, "run", "node.lock") }
func (l Layout) DB() string      { return filepath.Join(l.Root, "state.db") }
func (l Layout) Log() string     { return filepath.Join(l.Root, "node.log") }
func (l Layout) Key() string     { return filepath.Join(l.Root, "node_key.pem") }
func (l Layout) Entries() string { return filepath.Join(l.Root, "entries.json") }

// hubJSON is where nodes kept their hub before entries.json.
func (l Layout) hubJSON() string { return filepath.Join(l.Root, "hub.json") }

// Probe is the directory agents are probed in.
func (l Layout) Probe() string { return filepath.Join(l.Root, "probe") }

// Attachments is where files attached to chat messages are stored.
func (l Layout) Attachments() string { return filepath.Join(l.Root, "attachments") }

// BrowserProfile is the persistent Chromium profile directory.
func (l Layout) BrowserProfile() string { return filepath.Join(l.Root, "browser", "profile") }

// ReviewBlobs is where content-addressed review baseline blobs are stored.
func (l Layout) ReviewBlobs() string { return filepath.Join(l.Root, "review", "blobs") }

// Scripts is the node-wide scripts manifest shared by every workspace.
func (l Layout) Scripts() string { return filepath.Join(l.Root, "scripts.json") }

// Plugins is the directory scanned for modular node plugins (<dir>/*/plugin.json).
func (l Layout) Plugins() string { return filepath.Join(l.Root, "plugins") }

// PluginData holds a directory per plugin service for its state.
func (l Layout) PluginData() string { return filepath.Join(l.Root, "plugin-data") }

// PluginSocket serves the node API to plugin services, beside node.sock.
func (l Layout) PluginSocket() string {
	return filepath.Join(sockpath.Dir(filepath.Join(l.Root, "run"), len("plugins.sock")), "plugins.sock")
}

// SSHControl holds the sockets of ssh master connections to targets.
func (l Layout) SSHControl() string { return filepath.Join(l.Root, "run", "ssh") }

// ErrRunning is returned by Serve when another node daemon holds the layout.
var ErrRunning = errors.New("a node daemon is already running")

// Restart is returned by Serve after InstallBuild places a new executable and
// stops the daemon so main can hand off to it (decentralization-spec S17).
type Restart struct{ Exe string }

func (r Restart) Error() string { return "restart with " + r.Exe }

// Serve runs the node daemon on the layout's unix sockets until ctx ends,
// and also keeps an outbound reverse connection to each entry entries.json
// and the roster name until the roster removes the node. Every
// connection carries HTTP/2 without TLS (prior knowledge).
func Serve(ctx context.Context, layout Layout) error {
	// The sockets may live apart from <root> (sockpath.Dir).
	dirs := []string{filepath.Dir(layout.lock()), layout.OrchDir(), filepath.Dir(layout.Socket()), filepath.Dir(layout.OrchSocket()), filepath.Dir(layout.PluginSocket())}
	for _, dir := range dirs {
		if err := os.MkdirAll(dir, 0o700); err != nil {
			return err
		}
	}
	lock, err := os.OpenFile(layout.lock(), os.O_CREATE|os.O_RDWR, 0o600)
	if err != nil {
		return err
	}
	defer lock.Close()
	locked, err := lockWithin(lock, lockWait)
	if err != nil {
		return err
	}
	if !locked {
		return ErrRunning
	}
	if err := writePID(lock); err != nil {
		return err
	}
	if exe, err := os.Executable(); err == nil {
		pruneBuilds(exe)
	}
	if err := copyOrchCLI(layout.OrchCLI()); err != nil {
		return fmt.Errorf(l10n.T("Couldn't copy the orchestration CLI to %s: %w"), layout.OrchCLI(), err)
	}
	// The lock makes any socket file left behind stale.
	if err := os.Remove(layout.Socket()); err != nil && !errors.Is(err, os.ErrNotExist) {
		return err
	}
	if err := os.Remove(layout.OrchSocket()); err != nil && !errors.Is(err, os.ErrNotExist) {
		return err
	}
	if err := os.Remove(layout.PluginSocket()); err != nil && !errors.Is(err, os.ErrNotExist) {
		return err
	}
	ln, err := net.Listen("unix", layout.Socket())
	if err != nil {
		return err
	}
	if err := os.Chmod(layout.Socket(), 0o600); err != nil {
		ln.Close()
		return err
	}
	orchLn, err := net.Listen("unix", layout.OrchSocket())
	if err != nil {
		ln.Close()
		return err
	}
	if err := os.Chmod(layout.OrchSocket(), 0o600); err != nil {
		orchLn.Close()
		ln.Close()
		return err
	}
	pluginLn, err := net.Listen("unix", layout.PluginSocket())
	if err != nil {
		orchLn.Close()
		ln.Close()
		return err
	}
	if err := os.Chmod(layout.PluginSocket(), 0o600); err != nil {
		pluginLn.Close()
		orchLn.Close()
		ln.Close()
		return err
	}
	adoptLoginPath()
	if home, err := os.UserHomeDir(); err == nil {
		ensureDelegationSkills(home)
	}
	ctx, stop := context.WithCancel(ctx)
	defer stop()
	n, err := Open(ctx, layout, stop)
	if err != nil {
		pluginLn.Close()
		orchLn.Close()
		ln.Close()
		return err
	}
	defer n.Close()

	h2 := &http2.Server{}
	handler := n.Handler()
	h2Opts := &http2.ServeConnOpts{Context: withOwner(ctx), Handler: handler, BaseConfig: &http.Server{}}
	orchH2Opts := &http2.ServeConnOpts{Context: ctx, Handler: n.OrchHandler(), BaseConfig: &http.Server{}}
	pluginH2Opts := &http2.ServeConnOpts{Context: ctx, Handler: n.plugins, BaseConfig: &http.Server{}}
	n.connectors.start(handler)
	n.plugins.start(handler)
	pluginDone := make(chan struct{})
	go func() {
		defer close(pluginDone)
		for {
			conn, err := pluginLn.Accept()
			if err != nil {
				return
			}
			go h2.ServeConn(conn, pluginH2Opts)
		}
	}()
	orchDone := make(chan struct{})
	go func() {
		defer close(orchDone)
		for {
			conn, err := orchLn.Accept()
			if err != nil {
				return
			}
			go h2.ServeConn(conn, orchH2Opts)
		}
	}()
	go func() {
		<-ctx.Done()
		pluginLn.Close()
		orchLn.Close()
		ln.Close()
	}()
	slog.Info("node serving", "socket", layout.Socket(), "orch_socket", layout.OrchSocket())
	for {
		conn, err := ln.Accept()
		if err != nil {
			pluginLn.Close()
			orchLn.Close()
			<-pluginDone
			<-orchDone
			n.connectors.wait()
			if ctx.Err() != nil {
				if exe := n.restart.Load(); exe != nil {
					return Restart{Exe: *exe}
				}
				return nil
			}
			return err
		}
		go h2.ServeConn(conn, h2Opts)
	}
}

// copyOrchCLI copies the current executable into <root>/orch/ so sandboxed
// agents only need that directory mounted.
func copyOrchCLI(dst string) error {
	exe, err := os.Executable()
	if err != nil {
		return err
	}
	data, err := os.ReadFile(exe)
	if err != nil {
		return err
	}
	return writeFileAtomic(dst, data, 0o700)
}

// lockWait is how long a starting daemon waits for the one before it, which
// stops serving at once but holds the lock until its terminals are closed.
const lockWait = 10 * time.Second

// lockWithin takes the lock once its holder lets go, at most d later.
func lockWithin(lock *os.File, d time.Duration) (bool, error) {
	for deadline := time.Now().Add(d); ; time.Sleep(50 * time.Millisecond) {
		locked, err := sysproc.LockExclusive(lock)
		if locked || err != nil || time.Now().After(deadline) {
			return locked, err
		}
	}
}

// writePID records the daemon's pid in its lock file.
func writePID(lock *os.File) error {
	if err := lock.Truncate(0); err != nil {
		return err
	}
	_, err := lock.WriteAt([]byte(strconv.Itoa(os.Getpid())+"\n"), 0)
	return err
}

// PID reads the pid of the daemon holding the layout's lock.
func (l Layout) PID() (int, error) {
	b, err := os.ReadFile(l.lock())
	if err != nil {
		return 0, err
	}
	return strconv.Atoi(strings.TrimSpace(string(b)))
}

// Stop has the daemon of the layout, if one runs, stop every agent process
// and exit, and waits until it has.
func Stop(ctx context.Context, layout Layout) error {
	if running, err := daemonRunning(layout); err != nil || !running {
		return err
	}
	conn, err := dial(layout)
	if err != nil {
		return err
	}
	defer conn.Close()
	cc, err := (&http2.Transport{AllowHTTP: true}).NewClientConn(conn)
	if err != nil {
		return err
	}
	defer cc.Close()
	client := connect.NewClient(connecthttp.NewTransport(&http.Client{Transport: cc}, "http://node"))
	if _, err := nodev1connect.NewSystemServiceClient(client).Shutdown(ctx, &nodev1.ShutdownRequest{}); err != nil {
		return err
	}
	for {
		if running, err := daemonRunning(layout); err != nil || !running {
			return err
		}
		select {
		case <-time.After(50 * time.Millisecond):
		case <-ctx.Done():
			return ctx.Err()
		}
	}
}

// daemonRunning tells whether a daemon holds the layout's lock.
func daemonRunning(layout Layout) (bool, error) {
	lock, err := os.OpenFile(layout.lock(), os.O_RDWR, 0)
	if errors.Is(err, fs.ErrNotExist) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	defer lock.Close()
	locked, err := sysproc.LockExclusive(lock)
	return !locked, err
}

const daemonStartTimeout = 15 * time.Second

// Attach connects stdin and stdout to the node daemon, starting the daemon
// first when none is running. The hub reaches a node by running attach,
// locally or over ssh.
func Attach(ctx context.Context, layout Layout, stdin io.Reader, stdout io.Writer) error {
	conn, err := dialDaemon(ctx, layout)
	if err != nil {
		return err
	}
	defer conn.Close()
	go func() {
		io.Copy(conn, stdin)
		conn.CloseWrite()
	}()
	_, err = io.Copy(stdout, conn)
	return err
}

func dialDaemon(ctx context.Context, layout Layout) (*net.UnixConn, error) {
	if conn, err := dial(layout); err == nil {
		return conn, nil
	}
	exe, err := os.Executable()
	if err != nil {
		return nil, err
	}
	if err := StartDaemon(exe, layout); err != nil {
		return nil, err
	}
	deadline := time.Now().Add(daemonStartTimeout)
	for {
		conn, err := dial(layout)
		if err == nil {
			return conn, nil
		}
		if time.Now().After(deadline) {
			return nil, fmt.Errorf("node daemon did not start within %s, see %s: %w", daemonStartTimeout, layout.Log(), err)
		}
		select {
		case <-time.After(50 * time.Millisecond):
		case <-ctx.Done():
			return nil, ctx.Err()
		}
	}
}

func dial(layout Layout) (*net.UnixConn, error) {
	return net.DialUnix("unix", nil, &net.UnixAddr{Name: layout.Socket(), Net: "unix"})
}

// StartDaemon runs `exe serve` detached from the caller's session, logging to
// the layout's log file.
func StartDaemon(exe string, layout Layout) error {
	if err := os.MkdirAll(layout.Root, 0o700); err != nil {
		return err
	}
	logFile, err := os.OpenFile(layout.Log(), os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o600)
	if err != nil {
		return err
	}
	defer logFile.Close()
	cmd := exec.Command(exe, "serve", "--root", layout.Root)
	cmd.Stdout, cmd.Stderr = logFile, logFile
	if err := sysproc.SetDetached(cmd); err != nil {
		return err
	}
	if err := cmd.Start(); err != nil {
		return err
	}
	return cmd.Process.Release()
}
