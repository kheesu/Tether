// Package desktop defines the shared interfaces, runtime types, and package
// entry signatures connecting W2 (internal/proxy, internal/forward),
// W3 (internal/standalone), and W4 (cmd/tether).
//
// Expected package entry signatures:
//   - internal/proxy:      func Start(rt desktop.Runtime) (*Server, error)      (*Server implements ProxyServer)
//   - internal/forward:    func New() *Manager                                  (*Manager implements Forwards)
//   - internal/standalone: func New(dataDir, resourceDir string) *Manager       (*Manager implements Standalone)
package desktop

import (
	"context"

	"github.com/coder/websocket"

	"github.com/kheesu/tether/desktop-go/internal/store"
)

const (
	// SecretHeader authenticates every /_desktop/* control call from the WebView.
	SecretHeader = "X-Tether-Desktop-Secret"

	// PreferredProxyPort keeps the WebView origin (and localStorage) stable across launches.
	PreferredProxyPort uint16 = 47801
)

// NotificationPermission matches the Web Notifications API permission values
// returned by /_desktop/notify/permission and /_desktop/notify/request-permission.
type NotificationPermission string

const (
	PermissionGranted NotificationPermission = "granted"
	PermissionDenied  NotificationPermission = "denied"
	PermissionDefault NotificationPermission = "default"
)

// DesktopInfo is serialized into window.__TETHER_DESKTOP_INFO__ by the
// WebView preload script (matching web/src/lib/desktop.ts).
type DesktopInfo struct {
	Platform       string `json:"platform"`
	Version        string `json:"version"`
	Hostname       string `json:"hostname,omitempty"`
	DeviceTitle    string `json:"deviceTitle,omitempty"`
	Secret         string `json:"secret,omitempty"`
	CustomTitleBar bool   `json:"customTitleBar,omitempty"`
}

// NativeHooks bridges /_desktop/* control calls to the MyGo native shell (W4).
// Title-bar dragging is handled via CSS (--app-region: drag) in the preload
// script rather than a hook; /_desktop/drag returns 200 {"ok":true} directly.
type NativeHooks interface {
	OpenExternal(url string) error
	SetBadge(waiting, running uint32)
	// Notify shows a system notification. When tag is non-empty, W4 maps it to
	// the notification ID so repeated notifications with the same tag replace
	// each other; clicking the notification focuses the main window.
	Notify(title, body, tag string) error
	NotificationPermission() (NotificationPermission, error)
	RequestNotificationPermission() (NotificationPermission, error)
	FocusWindow()
	SetWindowButtonsTheme(theme string)
	// SyncTrayWebURL updates the tray's local web UI menu item; an empty webURL
	// marks standalone as stopped.
	SyncTrayWebURL(webURL string)
}

// Standalone manages the in-process local Hub and its companion tether-node
// helper (W3: internal/standalone.New(dataDir, resourceDir)).
type Standalone interface {
	Status(cfg store.StandaloneConfig) store.StandaloneStatus
	// Start launches the in-process Hub on port (falling back to nearby ports
	// if busy) and returns the bound port. ctx bounds startup only; the Hub
	// keeps running until Stop is called. Calling Start with the already
	// running (port, listenAll) is a no-op returning that port.
	Start(ctx context.Context, port uint16, listenAll bool) (uint16, error)
	// Stop shuts down the in-process Hub and blocks until its listener and
	// data-dir lock are released.
	Stop()
	// StopNode stops the standalone local node daemon.
	StopNode(ctx context.Context) error
	// AutoApprove approves a pending 6-digit pairing code against the running
	// in-process Hub.
	AutoApprove(ctx context.Context, code string) error
	// RunningTurns returns the count of sessions currently running on the
	// standalone local node (0 when standalone is stopped or unreachable).
	RunningTurns(ctx context.Context) int
}

// UpdateStatus reports the desktop auto-updater state for /_desktop/update.
type UpdateStatus string

const (
	UpdateStatusIdle        UpdateStatus = "idle"
	UpdateStatusAvailable   UpdateStatus = "available"
	UpdateStatusReady       UpdateStatus = "ready"
	UpdateStatusUnsupported UpdateStatus = "unsupported"
)

// UpdateState is the JSON payload returned by /_desktop/update endpoints.
type UpdateState struct {
	CurrentVersion     string       `json:"currentVersion"`
	AvailableVersion   string       `json:"availableVersion,omitempty"`
	Status             UpdateStatus `json:"status"`
	AutomaticChecks    bool         `json:"automaticChecks"`
	AutomaticDownloads bool         `json:"automaticDownloads"`
	LastCheck          string       `json:"lastCheck,omitempty"`
	PendingRestart     bool         `json:"pendingRestart,omitempty"`
	RunningTasks       int          `json:"runningTasks,omitempty"`
}

// UpdateSettings is the JSON payload accepted by POST /_desktop/update/settings.
type UpdateSettings struct {
	AutomaticChecks    *bool `json:"automaticChecks,omitempty"`
	AutomaticDownloads *bool `json:"automaticDownloads,omitempty"`
}

// RelaunchAction selects how POST /_desktop/update/relaunch proceeds.
type RelaunchAction string

const (
	RelaunchNow    RelaunchAction = "now"
	RelaunchWait   RelaunchAction = "wait"
	RelaunchCancel RelaunchAction = "cancel"
)

// Updater bridges /_desktop/update* control calls to MyGo's updater plugin.
type Updater interface {
	State() UpdateState
	Check()
	SetSettings(UpdateSettings)
	Relaunch(RelaunchAction) error
}

// ForwardEntry is the JSON shape for an active preview port forward
// (DesktopForward in web/src/lib/desktop.ts).
type ForwardEntry struct {
	Node string `json:"node"`
	Port uint16 `json:"port"`
}

// TunnelDialFunc opens a PreviewService.Dial WebSocket tunnel to the active
// hub for node.
type TunnelDialFunc func(ctx context.Context, node string) (*websocket.Conn, error)

// Forwards manages loopback TCP listeners forwarding 127.0.0.1:<port> through
// PreviewService.Dial WebSocket tunnels (W2: internal/forward.New()).
type Forwards interface {
	// List returns active forwards (non-nil empty slice when none are active).
	List() []ForwardEntry
	Start(node string, port uint16, dial TunnelDialFunc) (ForwardEntry, error)
	Stop(port uint16)
	StopAll()
}

// ProxyServer is the running local loopback control API, reverse proxy, and
// static Web UI server returned by internal/proxy.Start.
type ProxyServer interface {
	Port() uint16
	Origin() string
	Close() error
}

// Runtime bundles the shared dependencies passed into internal/proxy.Start.
// Headless tests pass a fake NativeHooks.
type Runtime struct {
	Hubs        *store.HubStore
	DeviceKey   *store.DeviceKey
	Standalone  Standalone
	Forwards    Forwards
	Hostname    string
	DeviceTitle string
	Secret      string
	Native      NativeHooks
	Updater     Updater
}

// Snapshot builds the /_desktop/state payload and syncs the tray's local web URL.
func (rt *Runtime) Snapshot() store.DesktopStateSnapshot {
	cfg := rt.Hubs.StandaloneConfig()
	st := rt.Standalone.Status(cfg)
	if st.Running {
		rt.Native.SyncTrayWebURL(st.WebURL)
	} else {
		rt.Native.SyncTrayWebURL("")
	}
	return rt.Hubs.Snapshot(st, rt.DeviceKey.PublicKeySPKIB64(), rt.Hostname, rt.DeviceTitle)
}
