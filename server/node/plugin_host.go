package node

import (
	"bufio"
	"context"
	"crypto/rand"
	"encoding/hex"
	"io"
	"log/slog"
	"maps"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"time"

	nodev1 "github.com/kheesu/tether/server/gen/tether/node/v1"
	"github.com/kheesu/tether/server/plugin"
)

const (
	pluginRestartMin = time.Second
	pluginRestartMax = time.Minute
	// A service that ran this long before it exited starts again at once.
	pluginStableAfter = time.Minute
	// How long a stopping service has to exit after SIGTERM (os.Interrupt on
	// Windows: Kill) before it is killed.
	pluginStopGrace = 5 * time.Second
)

// Procedures no plugin may call, whatever it declares: the same the hub
// refuses from outside, as they belong to the hub and the owner.
var pluginForbidden = map[string]bool{
	"SystemService/Shutdown":          true,
	"SystemService/OpenControlBridge": true,
	"SystemService/SyncRoster":        true,
	"SystemService/InstallBuild":      true,
}

// pluginServiceSpec is what a service runs with. A service whose spec
// changed starts again.
type pluginServiceSpec struct {
	id          string
	command     string
	args        []string
	env         map[string]string
	permissions []string
}

func (a pluginServiceSpec) equal(b pluginServiceSpec) bool {
	return a.id == b.id && a.command == b.command && slices.Equal(a.args, b.args) &&
		maps.Equal(a.env, b.env) && slices.Equal(a.permissions, b.permissions)
}

// pluginService is one running (or waiting to run) service.
type pluginService struct {
	spec  pluginServiceSpec
	token string
	stop  context.CancelFunc
	// Guarded by pluginHost.mu.
	state nodev1.PluginServiceState
	err   string
}

// pluginHost runs the services of enabled plugins and serves them the node
// API, limited to the procedures each declared.
type pluginHost struct {
	ctx     context.Context
	cancel  context.CancelFunc
	socket  string
	dataDir string

	// running counts supervise goroutines, stopped ones included until
	// their process exited.
	running sync.WaitGroup

	mu       sync.Mutex
	started  bool
	handler  http.Handler
	desired  []pluginServiceSpec
	services map[string]*pluginService
	byToken  map[string]*pluginService
}

func newPluginHost(ctx context.Context, socket, dataDir string) *pluginHost {
	ctx, cancel := context.WithCancel(ctx)
	return &pluginHost{ctx: ctx, cancel: cancel, socket: socket, dataDir: dataDir, services: map[string]*pluginService{}, byToken: map[string]*pluginService{}}
}

// start begins running services with the node API served by handler.
// Before it, set only records which services should run.
func (h *pluginHost) start(handler http.Handler) {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.started, h.handler = true, handler
	h.reconcileLocked()
}

// set makes specs the services that run: it stops the others and starts or
// restarts those that are new or changed.
func (h *pluginHost) set(specs []pluginServiceSpec) {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.desired = specs
	if h.started {
		h.reconcileLocked()
	}
}

func (h *pluginHost) reconcileLocked() {
	want := map[string]pluginServiceSpec{}
	for _, s := range h.desired {
		want[s.id] = s
	}
	for id, svc := range h.services {
		if s, ok := want[id]; ok && s.equal(svc.spec) {
			continue
		}
		h.stopLocked(svc)
	}
	for _, s := range h.desired {
		if _, ok := h.services[s.id]; ok {
			continue
		}
		ctx, stop := context.WithCancel(h.ctx)
		svc := &pluginService{spec: s, token: randomToken(), stop: stop, state: nodev1.PluginServiceState_PLUGIN_SERVICE_STATE_RUNNING}
		h.services[s.id] = svc
		h.byToken[svc.token] = svc
		h.running.Go(func() { h.supervise(ctx, svc) })
	}
}

// stopLocked revokes the service's token at once and stops its process in
// the background.
func (h *pluginHost) stopLocked(svc *pluginService) {
	delete(h.services, svc.spec.id)
	delete(h.byToken, svc.token)
	svc.stop()
}

// close stops every service and returns once they exited.
func (h *pluginHost) close() {
	h.cancel()
	h.running.Wait()
}

// status is the service state ListPlugins shows for plugin id.
func (h *pluginHost) status(id string) (nodev1.PluginServiceState, string) {
	h.mu.Lock()
	defer h.mu.Unlock()
	svc, ok := h.services[id]
	if !ok {
		return nodev1.PluginServiceState_PLUGIN_SERVICE_STATE_STOPPED, ""
	}
	return svc.state, svc.err
}

func (h *pluginHost) setState(svc *pluginService, state nodev1.PluginServiceState, err string) {
	h.mu.Lock()
	svc.state, svc.err = state, err
	h.mu.Unlock()
}

// supervise runs the service until ctx ends, starting it again after it
// exits with a backoff that resets once it ran for a while.
func (h *pluginHost) supervise(ctx context.Context, svc *pluginService) {
	delay := pluginRestartMin
	for {
		began := time.Now()
		h.setState(svc, nodev1.PluginServiceState_PLUGIN_SERVICE_STATE_RUNNING, "")
		err := h.run(ctx, svc)
		if ctx.Err() != nil {
			return
		}
		msg := "exited"
		if err != nil {
			msg = err.Error()
		}
		slog.Warn("plugin service stopped", "plugin", svc.spec.id, "err", msg)
		h.setState(svc, nodev1.PluginServiceState_PLUGIN_SERVICE_STATE_FAILED, msg)
		if time.Since(began) >= pluginStableAfter {
			delay = pluginRestartMin
		}
		select {
		case <-ctx.Done():
			return
		case <-time.After(delay):
		}
		delay = min(delay*2, pluginRestartMax)
	}
}

func (h *pluginHost) run(ctx context.Context, svc *pluginService) error {
	data := filepath.Join(h.dataDir, svc.spec.id)
	if err := os.MkdirAll(data, 0o700); err != nil {
		return err
	}
	cmd := exec.CommandContext(ctx, svc.spec.command, svc.spec.args...)
	cmd.Dir = data
	cmd.Env = os.Environ()
	for k, v := range svc.spec.env {
		cmd.Env = append(cmd.Env, k+"="+v)
	}
	cmd.Env = append(cmd.Env,
		plugin.SocketEnv+"="+h.socket,
		plugin.TokenEnv+"="+svc.token,
		plugin.IDEnv+"="+svc.spec.id,
		plugin.DataEnv+"="+data,
	)
	cmd.Cancel = func() error { return interruptProcess(cmd.Process) }
	cmd.WaitDelay = pluginStopGrace
	out, err := cmd.StdoutPipe()
	if err != nil {
		return err
	}
	cmd.Stderr = cmd.Stdout
	if err := cmd.Start(); err != nil {
		return err
	}
	logLines(out, svc.spec.id)
	return cmd.Wait()
}

// logLines copies what the service prints into the node's log.
func logLines(r io.Reader, id string) {
	sc := bufio.NewScanner(r)
	for sc.Scan() {
		slog.Info("plugin", "plugin", id, "out", sc.Text())
	}
}

// ServeHTTP serves the node API to plugin services: each request must carry
// a running service's token and name a procedure the service declared.
func (h *pluginHost) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	h.mu.Lock()
	svc, ok := h.byToken[r.Header.Get(plugin.TokenHeader)]
	handler := h.handler
	h.mu.Unlock()
	if !ok {
		http.Error(w, "unknown plugin token", http.StatusUnauthorized)
		return
	}
	if !pluginMayCall(svc.spec.permissions, r.URL.Path) {
		http.Error(w, "plugin "+svc.spec.id+" may not call "+r.URL.Path, http.StatusForbidden)
		return
	}
	handler.ServeHTTP(w, r)
}

// pluginMayCall tells whether a plugin with permissions may call the Connect
// procedure at path, "/tether.node.v1.<Service>/<Method>".
func pluginMayCall(permissions []string, path string) bool {
	proc, ok := strings.CutPrefix(path, "/tether.node.v1.")
	if !ok {
		return false
	}
	service, method, ok := strings.Cut(proc, "/")
	if !ok || method == "" || strings.Contains(method, "/") || pluginForbidden[proc] {
		return false
	}
	return slices.Contains(permissions, service) || slices.Contains(permissions, proc)
}

func randomToken() string {
	b := make([]byte, 32)
	_, _ = rand.Read(b) // crypto/rand.Read never fails.
	return hex.EncodeToString(b)
}
