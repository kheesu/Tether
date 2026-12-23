// Package standalone manages the in-process local Hub and its companion
// tether-node helper for desktop standalone mode.
package standalone

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"sync"
	"time"

	"connectrpc.com/connect/v2"
	"connectrpc.com/connect/v2/connecthttp"

	"github.com/kheesu/tether/desktop-go/internal/l10n"
	hubv1 "github.com/kheesu/tether/server/gen/tether/hub/v1"
	"github.com/kheesu/tether/server/gen/tether/hub/v1/hubv1connect"
	nodev1 "github.com/kheesu/tether/server/gen/tether/node/v1"
	"github.com/kheesu/tether/server/gen/tether/node/v1/nodev1connect"
	"github.com/kheesu/tether/server/hub"
	"github.com/kheesu/tether/server/hub/nodes"
	"github.com/kheesu/tether/server/node"

	"github.com/kheesu/tether/desktop-go/internal/desktop"
	"github.com/kheesu/tether/desktop-go/internal/store"
)

var _ desktop.Standalone = (*Manager)(nil)

// Manager owns the lifecycle of the desktop's in-process Hub and its local
// tether-node companion.
type Manager struct {
	dataDir     string
	resourceDir string

	opMu      sync.Mutex // serializes Start and Stop transitions
	mu        sync.Mutex // guards running and lastError
	running   *runningHub
	lastError string
}

type runningHub struct {
	hub       *hub.Hub
	srv       *http.Server
	admin     hubv1connect.DeviceServiceClient
	cancel    context.CancelFunc
	serveDone chan struct{}
	port      uint16
	listenAll bool
}

type bundledBins struct {
	node string
	dist string
}

// New creates a standalone manager rooted at dataDir with bundled assets in resourceDir.
func New(dataDir, resourceDir string) *Manager {
	return &Manager{
		dataDir:     dataDir,
		resourceDir: resourceDir,
	}
}

func (m *Manager) hubDataDir() string {
	return filepath.Join(m.dataDir, "standalone-hub")
}

func (m *Manager) nodeDataDir() string {
	return filepath.Join(m.dataDir, "standalone-node")
}

// Status reports the live standalone state merged with persisted settings.
func (m *Manager) Status(cfg store.StandaloneConfig) store.StandaloneStatus {
	m.mu.Lock()
	r := m.running
	lastErr := m.lastError
	m.mu.Unlock()

	activePort := cfg.Port
	activeListenAll := cfg.ListenAll
	if r != nil {
		activePort = r.port
		activeListenAll = r.listenAll
	}
	_, bundled := m.findBins()
	return store.StandaloneStatus{
		Running:          r != nil,
		Port:             activePort,
		ListenAll:        activeListenAll,
		URL:              fmt.Sprintf("http://127.0.0.1:%d", activePort),
		WebURL:           fmt.Sprintf("http://localhost:%d", activePort),
		DataDir:          m.hubDataDir(),
		BundledAvailable: bundled,
		DeviceName:       cfg.DeviceName,
		HasToken:         cfg.Token != "",
		LastError:        lastErr,
	}
}

// Start launches the in-process Hub on port (falling back to nearby ports if
// busy) and returns the bound port. ctx bounds startup only; the Hub keeps
// running until Stop is called.
func (m *Manager) Start(ctx context.Context, port uint16, listenAll bool) (uint16, error) {
	m.opMu.Lock()
	defer m.opMu.Unlock()

	m.mu.Lock()
	if m.running != nil && m.running.port == port && m.running.listenAll == listenAll {
		p := m.running.port
		m.mu.Unlock()
		return p, nil
	}
	m.lastError = ""
	m.mu.Unlock()

	m.stopLocked()

	fail := func(err error) (uint16, error) {
		m.mu.Lock()
		m.lastError = err.Error()
		m.mu.Unlock()
		return 0, err
	}

	if err := ctx.Err(); err != nil {
		return fail(err)
	}
	bins, ok := m.findBins()
	if !ok {
		return fail(errors.New(l10n.T("The bundled node program (tether-node) is missing. Reinstall Tether from the full installer")))
	}

	hubDir := m.hubDataDir()
	nodeDir := m.nodeDataDir()
	if err := stopStaleHub(ctx, hubDir); err != nil {
		return fail(err)
	}
	ln, actualPort, err := pickListener(port, listenAll)
	if err != nil {
		return fail(err)
	}
	if err := os.MkdirAll(hubDir, 0o700); err != nil {
		ln.Close()
		return fail(fmt.Errorf(l10n.T("Couldn't create the local hub's directory: %w"), err))
	}
	if err := os.MkdirAll(nodeDir, 0o700); err != nil {
		ln.Close()
		return fail(fmt.Errorf(l10n.T("Couldn't create the local node's directory: %w"), err))
	}
	nodeBin, err := stageNodeBin(bins.node, nodeDir)
	if err != nil {
		ln.Close()
		return fail(err)
	}

	hubCtx, cancel := context.WithCancel(context.Background())
	h, err := hub.New(hubCtx, hub.Config{
		DataDir:   hubDir,
		Origins:   []string{fmt.Sprintf("http://localhost:%d", actualPort)},
		Local:     nodes.LocalDialer{Bin: nodeBin, Root: nodeDir},
		Dist:      nodes.Dist{Dir: bins.dist},
		RemoteDir: ".tether",
	})
	if err != nil {
		cancel()
		ln.Close()
		return fail(fmt.Errorf(l10n.T("Couldn't start the local hub: %w"), err))
	}

	protocols := new(http.Protocols)
	protocols.SetHTTP1(true)
	protocols.SetUnencryptedHTTP2(true)
	srv := &http.Server{
		Handler:           h.Handler(),
		Protocols:         protocols,
		ReadHeaderTimeout: 10 * time.Second,
		BaseContext:       func(net.Listener) context.Context { return hubCtx },
	}
	adminClient := hubv1connect.NewDeviceServiceClient(
		connect.NewClient(connecthttp.NewTransport(
			&http.Client{Transport: handlerTransport{h: h.AdminHandler()}},
			"http://hub",
		)),
	)

	r := &runningHub{
		hub:       h,
		srv:       srv,
		admin:     adminClient,
		cancel:    cancel,
		serveDone: make(chan struct{}),
		port:      actualPort,
		listenAll: listenAll,
	}
	m.mu.Lock()
	m.running = r
	m.mu.Unlock()

	go func() {
		defer close(r.serveDone)
		err := srv.Serve(ln)
		if err != nil && !errors.Is(err, http.ErrServerClosed) {
			m.mu.Lock()
			owned := m.running == r
			if owned {
				m.lastError = fmt.Sprintf(l10n.T("The local hub stopped: %v"), err)
				m.running = nil
			}
			m.mu.Unlock()
			if owned {
				cancel()
				_ = h.Close()
				removeLockFiles(hubDir)
			}
		}
	}()

	return actualPort, nil
}

// Stop shuts down the in-process Hub and blocks until its listener and
// data-dir lock are released.
func (m *Manager) Stop() {
	m.opMu.Lock()
	defer m.opMu.Unlock()
	m.stopLocked()
}

func (m *Manager) stopLocked() {
	m.mu.Lock()
	r := m.running
	m.running = nil
	m.mu.Unlock()
	if r == nil {
		return
	}

	r.cancel()
	shutdownCtx, shutdownCancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer shutdownCancel()
	if err := r.srv.Shutdown(shutdownCtx); err != nil {
		_ = r.srv.Close()
	}
	<-r.serveDone
	_ = r.hub.Close()
	removeLockFiles(m.hubDataDir())
}

// StopNode stops the standalone local node daemon, if it is running.
func (m *Manager) StopNode(ctx context.Context) error {
	if err := node.Stop(ctx, node.Layout{Root: m.nodeDataDir()}); err != nil {
		return fmt.Errorf(l10n.T("Couldn't stop the local node: %w"), err)
	}
	return nil
}

// AutoApprove approves a pending 6-digit pairing code directly against the
// running in-process Hub's admin handler.
func (m *Manager) AutoApprove(ctx context.Context, code string) error {
	trimmed := strings.TrimSpace(code)
	if trimmed == "" {
		return errors.New(l10n.T("Enter a pairing code"))
	}
	m.mu.Lock()
	r := m.running
	m.mu.Unlock()
	if r == nil {
		return errors.New(l10n.T("The local hub isn't running"))
	}
	if _, err := r.admin.DecidePairing(ctx, &hubv1.DecidePairingRequest{
		Pairing: trimmed,
		Approve: true,
	}); err != nil {
		return fmt.Errorf(l10n.T("Couldn't approve the local pairing: %w"), err)
	}
	return nil
}

// RunningTurns returns the count of sessions currently in SESSION_STATE_RUNNING
// on the standalone local node daemon.
func (m *Manager) RunningTurns(ctx context.Context) int {
	m.mu.Lock()
	running := m.running != nil
	m.mu.Unlock()
	if !running {
		return 0
	}
	sock := node.Layout{Root: m.nodeDataDir()}.Socket()
	var protocols http.Protocols
	protocols.SetUnencryptedHTTP2(true)
	tr := &http.Transport{
		Protocols: &protocols,
		DialContext: func(ctx context.Context, _, _ string) (net.Conn, error) {
			return (&net.Dialer{}).DialContext(ctx, "unix", sock)
		},
	}
	defer tr.CloseIdleConnections()
	client := connect.NewClient(connecthttp.NewTransport(&http.Client{Transport: tr}, "http://node"))
	res, err := nodev1connect.NewSessionServiceClient(client).ListSessions(ctx, &nodev1.ListSessionsRequest{})
	if err != nil {
		return 0
	}
	n := 0
	for _, s := range res.Sessions {
		if s.State == nodev1.SessionState_SESSION_STATE_RUNNING {
			n++
		}
	}
	return n
}

func (m *Manager) findBins() (bundledBins, bool) {
	nodeName := "tether-node"
	if runtime.GOOS == "windows" {
		nodeName += ".exe"
	}
	var dirs []string
	if m.resourceDir != "" {
		dirs = append(dirs, m.resourceDir)
	}
	if exe, err := os.Executable(); err == nil {
		exeDir := filepath.Dir(exe)
		dirs = append(dirs, exeDir, filepath.Join(filepath.Dir(exeDir), "Resources"))
	}
	if home, err := os.UserHomeDir(); err == nil {
		dirs = append(dirs, filepath.Join(home, ".tether", "app"))
	}
	for _, dir := range dirs {
		nodePath := filepath.Join(dir, nodeName)
		if isFile(nodePath) {
			return bundledBins{
				node: nodePath,
				dist: findDist(m.resourceDir, dir),
			}, true
		}
	}
	return bundledBins{}, false
}

// fileBuildID returns the first 12 hex digits of the SHA-256 of path,
// matching server/internal/buildid.Of and server/node/builds.go.
func fileBuildID(path string) (string, error) {
	f, err := os.Open(path)
	if err != nil {
		return "", err
	}
	defer f.Close()
	h := sha256.New()
	if _, err := io.Copy(h, f); err != nil {
		return "", err
	}
	return hex.EncodeToString(h.Sum(nil))[:12], nil
}

// stageNodeBin copies the bundled tether-node executable into
// <nodeDir>/bin/<build>/tether-node[.exe] so a running local daemon never holds
// open files inside the desktop install directory during self-updates. Older
// build directories are reclaimed by the node daemon's pruneBuilds.
func stageNodeBin(src, nodeDir string) (string, error) {
	build, err := fileBuildID(src)
	if err != nil {
		return "", fmt.Errorf(l10n.T("Couldn't compute the local node's build: %w"), err)
	}
	dst := node.Layout{Root: nodeDir}.BuildBin(build)
	if isFile(dst) {
		return dst, nil
	}
	dir := filepath.Dir(dst)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return "", fmt.Errorf(l10n.T("Couldn't create the local node's build directory: %w"), err)
	}
	in, err := os.Open(src)
	if err != nil {
		return "", fmt.Errorf(l10n.T("Couldn't read the bundled node: %w"), err)
	}
	defer in.Close()

	tmp, err := os.CreateTemp(dir, ".tether-node-*")
	if err != nil {
		return "", fmt.Errorf(l10n.T("Couldn't create a temporary file for the local node: %w"), err)
	}
	tmpPath := tmp.Name()
	cleanup := true
	defer func() {
		if cleanup {
			_ = os.Remove(tmpPath)
		}
	}()
	if _, err := io.Copy(tmp, in); err != nil {
		_ = tmp.Close()
		return "", fmt.Errorf(l10n.T("Couldn't copy the local node program: %w"), err)
	}
	if err := tmp.Chmod(0o700); err != nil {
		_ = tmp.Close()
		return "", fmt.Errorf(l10n.T("Couldn't make the local node program executable: %w"), err)
	}
	if err := tmp.Close(); err != nil {
		return "", fmt.Errorf(l10n.T("Couldn't write the local node program: %w"), err)
	}
	if err := os.Rename(tmpPath, dst); err != nil {
		return "", fmt.Errorf(l10n.T("Couldn't install the local node program: %w"), err)
	}
	cleanup = false
	return dst, nil
}

// findDist prefers resourceDir/dist, falling back to binsDir/dist.
func findDist(resourceDir, binsDir string) string {
	if resourceDir != "" {
		if d := filepath.Join(resourceDir, "dist"); isDir(d) {
			return d
		}
	}
	if d := filepath.Join(binsDir, "dist"); isDir(d) {
		return d
	}
	return ""
}

func pickListener(preferred uint16, listenAll bool) (net.Listener, uint16, error) {
	host := "127.0.0.1"
	if listenAll {
		host = "0.0.0.0"
	}
	for offset := 0; offset < 25; offset++ {
		candidate := int(preferred) + offset
		if candidate > 65535 {
			break
		}
		if candidate < 1024 {
			continue
		}
		ln, err := net.Listen("tcp", fmt.Sprintf("%s:%d", host, candidate))
		if err == nil {
			return ln, uint16(candidate), nil
		}
	}
	return nil, 0, fmt.Errorf(l10n.T("Port %d and the ports after it are in use. Choose another port"), preferred)
}

// stopStaleHub stops a hub left holding hubDir by an earlier run (including a
// leftover sidecar from the retired Tauri desktop) and removes stale hub.lock /
// hub.pid files.
func stopStaleHub(ctx context.Context, hubDir string) error {
	if err := waitStaleLock(ctx, filepath.Join(hubDir, "hub.lock"), filepath.Join(hubDir, "hub.pid")); err != nil {
		return err
	}
	removeLockFiles(hubDir)
	return nil
}

func waitStaleLock(ctx context.Context, lockPath, pidPath string) error {
	f, err := os.OpenFile(lockPath, os.O_RDWR, 0)
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil {
		return fmt.Errorf(l10n.T("Couldn't check the local hub's data directory: %w"), err)
	}
	defer f.Close()

	locked, err := tryLockFile(f)
	if err != nil {
		return fmt.Errorf(l10n.T("Couldn't check the local hub's data directory: %w"), err)
	}
	if locked {
		return nil
	}

	rawPID, err := os.ReadFile(pidPath)
	if err != nil {
		return fmt.Errorf(l10n.T("A local hub from an earlier run still holds the data directory and its process ID can't be read (%w). End tether-hub in the task manager and try again"), err)
	}
	pidStr := strings.TrimSpace(string(rawPID))
	pid, err := strconv.Atoi(pidStr)
	if err != nil || pid <= 0 {
		return fmt.Errorf(l10n.T("A local hub from an earlier run still holds the data directory and its process ID is invalid (%q). End tether-hub in the task manager and try again"), pidStr)
	}
	if pid == os.Getpid() {
		return errors.New(l10n.T("This process already holds the local hub's data directory"))
	}

	terminatePID(pid)
	deadline := time.Now().Add(5 * time.Second)
	for {
		locked, err = tryLockFile(f)
		if err != nil {
			return fmt.Errorf(l10n.T("Couldn't check the local hub's data directory: %w"), err)
		}
		if locked {
			return nil
		}
		if time.Now().After(deadline) {
			return fmt.Errorf(l10n.T("The local hub from an earlier run (process %d) hasn't stopped. End it in the task manager and try again"), pid)
		}
		select {
		case <-time.After(100 * time.Millisecond):
		case <-ctx.Done():
			return ctx.Err()
		}
	}
}

func removeLockFiles(hubDir string) {
	_ = os.Remove(filepath.Join(hubDir, "hub.pid"))
	_ = os.Remove(filepath.Join(hubDir, "hub.lock"))
}

func isFile(path string) bool {
	info, err := os.Stat(path)
	return err == nil && !info.IsDir()
}

func isDir(path string) bool {
	info, err := os.Stat(path)
	return err == nil && info.IsDir()
}

// handlerTransport dispatches unary HTTP requests directly to an in-process
// http.Handler without opening a socket.
type handlerTransport struct {
	h http.Handler
}

func (t handlerTransport) RoundTrip(req *http.Request) (*http.Response, error) {
	if req.Body != nil {
		defer req.Body.Close()
	}
	w := &responseBuffer{header: make(http.Header)}
	t.h.ServeHTTP(w, req)
	if w.code == 0 {
		w.code = http.StatusOK
	}
	return &http.Response{
		StatusCode:    w.code,
		Status:        http.StatusText(w.code),
		Proto:         "HTTP/1.1",
		ProtoMajor:    1,
		ProtoMinor:    1,
		Header:        w.header,
		Body:          io.NopCloser(&w.body),
		ContentLength: int64(w.body.Len()),
		Request:       req,
	}, nil
}

type responseBuffer struct {
	header http.Header
	body   bytes.Buffer
	code   int
}

func (w *responseBuffer) Header() http.Header { return w.header }

func (w *responseBuffer) WriteHeader(code int) {
	if w.code == 0 {
		w.code = code
	}
}

func (w *responseBuffer) Write(p []byte) (int, error) {
	if w.code == 0 {
		w.code = http.StatusOK
	}
	return w.body.Write(p)
}
