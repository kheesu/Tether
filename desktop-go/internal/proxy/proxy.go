// Package proxy serves the desktop loopback HTTP server: the /_desktop/*
// control API, Hub HTTP/WebSocket reverse proxy with multi-entry failover and
// Hello identity pinning, and the embedded Web UI.
package proxy

import (
	"context"
	"crypto/subtle"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"net"
	"net/http"
	"strings"
	"sync"
	"time"

	"github.com/kheesu/tether/desktop-go/internal/desktop"
	"github.com/kheesu/tether/desktop-go/internal/l10n"
	"github.com/kheesu/tether/desktop-go/internal/store"
	"github.com/kheesu/tether/server/hub/webui"
)

var _ desktop.ProxyServer = (*Server)(nil)

type verifiedKey struct {
	origin string
	key    string
}

// Server is the running desktop loopback proxy server.
type Server struct {
	rt          desktop.Runtime
	port        uint16
	host        string
	origin      string
	httpClient  *http.Client
	watchClient *http.Client
	webUI       http.Handler
	srv         *http.Server

	ctx    context.Context
	cancel context.CancelFunc
	wg     sync.WaitGroup

	mu       sync.Mutex
	verified map[verifiedKey]struct{}
	reached  map[string]struct{}
}

// Start binds the loopback proxy on desktop.PreferredProxyPort (falling back to
// an ephemeral port if occupied) and starts serving immediately.
func Start(rt desktop.Runtime) (*Server, error) {
	ln, err := net.Listen("tcp", fmt.Sprintf("127.0.0.1:%d", desktop.PreferredProxyPort))
	if err != nil {
		ln, err = net.Listen("tcp", "127.0.0.1:0")
		if err != nil {
			return nil, fmt.Errorf("failed to bind local proxy: %w", err)
		}
	}
	port := uint16(ln.Addr().(*net.TCPAddr).Port)
	host := fmt.Sprintf("127.0.0.1:%d", port)

	noRedirect := func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }
	baseTransport := http.DefaultTransport.(*http.Transport).Clone()
	baseTransport.DialContext = (&net.Dialer{Timeout: 15 * time.Second}).DialContext

	watchTransport := baseTransport.Clone()
	watchTransport.DialContext = (&net.Dialer{Timeout: watchAnswerTimeout}).DialContext
	watchTransport.TLSHandshakeTimeout = watchAnswerTimeout
	watchTransport.ResponseHeaderTimeout = watchAnswerTimeout

	ctx, cancel := context.WithCancel(context.Background())
	s := &Server{
		rt:          rt,
		port:        port,
		host:        host,
		origin:      "http://" + host,
		httpClient:  &http.Client{Transport: baseTransport, CheckRedirect: noRedirect},
		watchClient: &http.Client{Transport: watchTransport, CheckRedirect: noRedirect},
		webUI:       webui.Handler(),
		ctx:         ctx,
		cancel:      cancel,
		verified:    make(map[verifiedKey]struct{}),
		reached:     make(map[string]struct{}),
	}

	mux := http.NewServeMux()
	mux.HandleFunc("GET /_desktop/state", s.requireSecret(s.apiGetState))
	mux.HandleFunc("POST /_desktop/mode", s.requireSecret(s.apiSetMode))
	mux.HandleFunc("POST /_desktop/standalone/start", s.requireSecret(s.apiStandaloneStart))
	mux.HandleFunc("POST /_desktop/standalone/stop", s.requireSecret(s.apiStandaloneStop))
	mux.HandleFunc("POST /_desktop/standalone/auto-approve", s.requireSecret(s.apiStandaloneAutoApprove))
	mux.HandleFunc("POST /_desktop/hubs/save", s.requireSecret(s.apiSaveHub))
	mux.HandleFunc("POST /_desktop/hubs/select", s.requireSecret(s.apiSelectHub))
	mux.HandleFunc("POST /_desktop/hubs/remove", s.requireSecret(s.apiRemoveHub))
	mux.HandleFunc("POST /_desktop/hubs/auth", s.requireSecret(s.apiSetHubAuth))
	mux.HandleFunc("POST /_desktop/hubs/pin", s.requireSecret(s.apiPinHub))
	mux.HandleFunc("POST /_desktop/hubs/clear-token", s.requireSecret(s.apiClearHubToken))
	mux.HandleFunc("GET /_desktop/device-key/public", s.requireSecret(s.apiDeviceKeyPublic))
	mux.HandleFunc("POST /_desktop/device-key/sign", s.requireSecret(s.apiDeviceKeySign))
	mux.HandleFunc("POST /_desktop/open-external", s.requireSecret(s.apiOpenExternal))
	mux.HandleFunc("POST /_desktop/badge", s.requireSecret(s.apiSetBadge))
	mux.HandleFunc("POST /_desktop/notify", s.requireSecret(s.apiNotify))
	mux.HandleFunc("GET /_desktop/notify/permission", s.requireSecret(s.apiNotifyPermission))
	mux.HandleFunc("POST /_desktop/notify/request-permission", s.requireSecret(s.apiNotifyRequestPermission))
	mux.HandleFunc("POST /_desktop/focus", s.requireSecret(s.apiFocus))
	mux.HandleFunc("POST /_desktop/window-theme", s.requireSecret(s.apiSetWindowTheme))
	mux.HandleFunc("POST /_desktop/drag", s.requireSecret(s.apiDrag))
	mux.HandleFunc("GET /_desktop/forwards", s.requireSecret(s.apiListForwards))
	mux.HandleFunc("POST /_desktop/forwards/start", s.requireSecret(s.apiStartForward))
	mux.HandleFunc("POST /_desktop/forwards/stop", s.requireSecret(s.apiStopForward))
	mux.HandleFunc("GET /_desktop/update", s.requireSecret(s.apiGetUpdate))
	mux.HandleFunc("POST /_desktop/update/check", s.requireSecret(s.apiCheckUpdate))
	mux.HandleFunc("POST /_desktop/update/settings", s.requireSecret(s.apiSetUpdateSettings))
	mux.HandleFunc("POST /_desktop/update/relaunch", s.requireSecret(s.apiRelaunchUpdate))
	mux.HandleFunc("/", s.dispatch)

	s.srv = &http.Server{Handler: s.requireWindow(mux)}
	go func() {
		_ = s.srv.Serve(ln)
	}()
	return s, nil
}

// Port returns the bound loopback TCP port.
func (s *Server) Port() uint16 { return s.port }

// Origin returns the loopback HTTP origin (e.g. "http://127.0.0.1:47801").
func (s *Server) Origin() string { return s.origin }

// Close stops the proxy server and waits for background entry refreshes to exit.
func (s *Server) Close() error {
	s.cancel()
	err := s.srv.Close()
	s.httpClient.CloseIdleConnections()
	s.watchClient.CloseIdleConnections()
	s.wg.Wait()
	return err
}

// requireWindow lets only the window's own page through, blocking DNS rebinding
// (mismatched Host) and cross-origin requests.
func (s *Server) requireWindow(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !s.fromWindow(r) {
			writeText(w, http.StatusForbidden, "not the desktop window")
			return
		}
		next.ServeHTTP(w, r)
	})
}

func (s *Server) fromWindow(r *http.Request) bool {
	if r.Host != s.host {
		return false
	}
	if origins := r.Header.Values("Origin"); len(origins) > 0 {
		return len(origins) == 1 && origins[0] == s.origin
	}
	return true
}

func (s *Server) requireSecret(next http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		provided := r.Header.Get(desktop.SecretHeader)
		if subtle.ConstantTimeCompare([]byte(provided), []byte(s.rt.Secret)) != 1 {
			writeText(w, http.StatusForbidden, "forbidden desktop control call")
			return
		}
		next(w, r)
	}
}

func (s *Server) dispatch(w http.ResponseWriter, r *http.Request) {
	if isHubAPIPath(r.URL.Path) {
		if strings.EqualFold(r.Header.Get("Upgrade"), "websocket") {
			s.proxyWebSocket(w, r)
			return
		}
		s.proxyHTTP(w, r)
		return
	}
	s.webUI.ServeHTTP(w, r)
}

func isHubAPIPath(path string) bool {
	return strings.HasPrefix(path, "/tether.") || strings.HasPrefix(path, "/nodes/")
}

func writeText(w http.ResponseWriter, status int, msg string) {
	w.Header().Set("Content-Type", "text/plain; charset=utf-8")
	w.WriteHeader(status)
	_, _ = w.Write([]byte(msg))
}

func writeJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(v)
}

func writeJSONError(w http.ResponseWriter, status int, msg string) {
	writeJSON(w, status, map[string]string{"error": msg})
}

func decodeJSON(w http.ResponseWriter, r *http.Request, dst any) bool {
	if err := json.NewDecoder(r.Body).Decode(dst); err != nil {
		writeJSONError(w, http.StatusBadRequest, err.Error())
		return false
	}
	return true
}

func (s *Server) apiGetState(w http.ResponseWriter, _ *http.Request) {
	writeJSON(w, http.StatusOK, s.rt.Snapshot())
}

func (s *Server) apiSetMode(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Mode store.DesktopMode `json:"mode"`
	}
	if !decodeJSON(w, r, &body) {
		return
	}
	if err := s.rt.Hubs.SetMode(body.Mode); err != nil {
		writeJSONError(w, http.StatusBadRequest, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, s.rt.Snapshot())
}

func (s *Server) apiStandaloneStart(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Port      *uint16 `json:"port"`
		ListenAll *bool   `json:"listenAll"`
	}
	if !decodeJSON(w, r, &body) {
		return
	}
	current := s.rt.Hubs.StandaloneConfig()
	reqPort := current.Port
	if body.Port != nil {
		reqPort = *body.Port
	}
	reqListenAll := current.ListenAll
	if body.ListenAll != nil {
		reqListenAll = *body.ListenAll
	}
	actualPort, err := s.rt.Standalone.Start(r.Context(), reqPort, reqListenAll)
	if err != nil {
		writeJSONError(w, http.StatusInternalServerError, err.Error())
		return
	}
	if err := s.rt.Hubs.UpdateStandaloneSettings(actualPort, reqListenAll); err != nil {
		writeJSONError(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, s.rt.Snapshot())
}

func (s *Server) apiStandaloneStop(w http.ResponseWriter, r *http.Request) {
	s.rt.Standalone.Stop()
	if err := s.rt.Standalone.StopNode(r.Context()); err != nil {
		writeJSONError(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, s.rt.Snapshot())
}

func (s *Server) apiStandaloneAutoApprove(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Code string `json:"code"`
	}
	if !decodeJSON(w, r, &body) {
		return
	}
	if err := s.rt.Standalone.AutoApprove(r.Context(), body.Code); err != nil {
		writeJSONError(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
}

func (s *Server) apiSaveHub(w http.ResponseWriter, r *http.Request) {
	var body struct {
		ID    string `json:"id"`
		Title string `json:"title"`
		URL   string `json:"url"`
	}
	if !decodeJSON(w, r, &body) {
		return
	}
	if err := s.rt.Hubs.SaveHub(body.ID, body.Title, body.URL); err != nil {
		writeJSONError(w, http.StatusBadRequest, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, s.rt.Snapshot())
}

func (s *Server) apiSelectHub(w http.ResponseWriter, r *http.Request) {
	var body struct {
		ID string `json:"id"`
	}
	if !decodeJSON(w, r, &body) {
		return
	}
	if err := s.rt.Hubs.SelectHub(body.ID); err != nil {
		writeJSONError(w, http.StatusBadRequest, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, s.rt.Snapshot())
}

func (s *Server) apiRemoveHub(w http.ResponseWriter, r *http.Request) {
	var body struct {
		ID string `json:"id"`
	}
	if !decodeJSON(w, r, &body) {
		return
	}
	if err := s.rt.Hubs.RemoveHub(body.ID); err != nil {
		writeJSONError(w, http.StatusBadRequest, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, s.rt.Snapshot())
}

func (s *Server) apiSetHubAuth(w http.ResponseWriter, r *http.Request) {
	var body struct {
		HubID      string `json:"hubId"`
		Token      string `json:"token"`
		DeviceName string `json:"deviceName"`
	}
	if !decodeJSON(w, r, &body) {
		return
	}
	if err := s.rt.Hubs.SetHubAuth(body.HubID, body.Token, body.DeviceName); err != nil {
		writeJSONError(w, http.StatusBadRequest, err.Error())
		return
	}
	if body.HubID != store.StandaloneHubID {
		s.spawnRefreshEntries(body.HubID)
	}
	writeJSON(w, http.StatusOK, s.rt.Snapshot())
}

// apiPinHub pins the identity key of the hub's current entry via Hello.
func (s *Server) apiPinHub(w http.ResponseWriter, r *http.Request) {
	var body struct {
		HubID string `json:"hubId"`
	}
	if !decodeJSON(w, r, &body) {
		return
	}
	route, ok := s.rt.Hubs.HubRoute(body.HubID)
	if !ok {
		writeJSONError(w, http.StatusBadRequest, l10n.T("No such hub"))
		return
	}
	origin := route.Entries[route.Current].Origin
	key, err := s.hello(r.Context(), origin, "")
	if err != nil {
		writeJSONError(w, http.StatusBadGateway, err.Error())
		return
	}
	if err := s.rt.Hubs.PinKey(body.HubID, origin, key); err != nil {
		writeJSONError(w, http.StatusBadRequest, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, s.rt.Snapshot())
}

func (s *Server) apiClearHubToken(w http.ResponseWriter, r *http.Request) {
	var body struct {
		HubID string `json:"hubId"`
	}
	if !decodeJSON(w, r, &body) {
		return
	}
	if err := s.rt.Hubs.ClearHubToken(body.HubID); err != nil {
		writeJSONError(w, http.StatusBadRequest, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, s.rt.Snapshot())
}

func (s *Server) apiDeviceKeyPublic(w http.ResponseWriter, _ *http.Request) {
	writeJSON(w, http.StatusOK, map[string]string{
		"publicKeyB64": s.rt.DeviceKey.PublicKeySPKIB64(),
	})
}

func (s *Server) apiDeviceKeySign(w http.ResponseWriter, r *http.Request) {
	var body struct {
		MessageB64 string `json:"messageB64"`
	}
	if !decodeJSON(w, r, &body) {
		return
	}
	raw, err := base64.StdEncoding.DecodeString(body.MessageB64)
	if err != nil {
		writeJSONError(w, http.StatusBadRequest, fmt.Sprintf("invalid base64: %v", err))
		return
	}
	sig, err := s.rt.DeviceKey.SignASN1DER(raw)
	if err != nil {
		writeJSONError(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]string{
		"signatureB64": base64.StdEncoding.EncodeToString(sig),
	})
}

func (s *Server) apiOpenExternal(w http.ResponseWriter, r *http.Request) {
	var body struct {
		URL string `json:"url"`
	}
	if !decodeJSON(w, r, &body) {
		return
	}
	if err := s.rt.Native.OpenExternal(body.URL); err != nil {
		writeJSONError(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
}

func (s *Server) apiSetBadge(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Waiting uint32 `json:"waiting"`
		Running uint32 `json:"running"`
	}
	if !decodeJSON(w, r, &body) {
		return
	}
	s.rt.Native.SetBadge(body.Waiting, body.Running)
	writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
}

func (s *Server) apiNotify(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Title string `json:"title"`
		Body  string `json:"body"`
		Tag   string `json:"tag"`
	}
	if !decodeJSON(w, r, &body) {
		return
	}
	if err := s.rt.Native.Notify(body.Title, body.Body, body.Tag); err != nil {
		writeJSONError(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
}

func (s *Server) apiNotifyPermission(w http.ResponseWriter, _ *http.Request) {
	perm, err := s.rt.Native.NotificationPermission()
	if err != nil {
		writeJSONError(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]desktop.NotificationPermission{"permission": perm})
}

func (s *Server) apiNotifyRequestPermission(w http.ResponseWriter, _ *http.Request) {
	perm, err := s.rt.Native.RequestNotificationPermission()
	if err != nil {
		writeJSONError(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]desktop.NotificationPermission{"permission": perm})
}

func (s *Server) apiFocus(w http.ResponseWriter, _ *http.Request) {
	s.rt.Native.FocusWindow()
	writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
}

func (s *Server) apiSetWindowTheme(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Theme string `json:"theme"`
	}
	if !decodeJSON(w, r, &body) {
		return
	}
	switch body.Theme {
	case "light", "dark", "system":
	default:
		writeJSONError(w, http.StatusBadRequest, "invalid theme")
		return
	}
	s.rt.Native.SetWindowButtonsTheme(body.Theme)
	writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
}

func (s *Server) apiDrag(w http.ResponseWriter, _ *http.Request) {
	writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
}

func (s *Server) apiListForwards(w http.ResponseWriter, _ *http.Request) {
	writeJSON(w, http.StatusOK, map[string][]desktop.ForwardEntry{
		"forwards": s.rt.Forwards.List(),
	})
}

func (s *Server) apiStartForward(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Node string `json:"node"`
		Port uint16 `json:"port"`
	}
	if !decodeJSON(w, r, &body) {
		return
	}
	entry, err := s.rt.Forwards.Start(body.Node, body.Port, s.dialPreviewTunnel)
	if err != nil {
		writeJSONError(w, http.StatusConflict, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, entry)
}

func (s *Server) apiStopForward(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Port uint16 `json:"port"`
	}
	if !decodeJSON(w, r, &body) {
		return
	}
	s.rt.Forwards.Stop(body.Port)
	writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
}

func (s *Server) updateSnapshot(ctx context.Context) desktop.UpdateState {
	st := s.rt.Updater.State()
	if s.rt.Hubs.Mode() == store.ModeStandalone {
		st.RunningTasks = s.rt.Standalone.RunningTurns(ctx)
	}
	return st
}

func (s *Server) apiGetUpdate(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, http.StatusOK, s.updateSnapshot(r.Context()))
}

func (s *Server) apiCheckUpdate(w http.ResponseWriter, r *http.Request) {
	s.rt.Updater.Check()
	writeJSON(w, http.StatusOK, s.updateSnapshot(r.Context()))
}

func (s *Server) apiSetUpdateSettings(w http.ResponseWriter, r *http.Request) {
	var body desktop.UpdateSettings
	if !decodeJSON(w, r, &body) {
		return
	}
	s.rt.Updater.SetSettings(body)
	writeJSON(w, http.StatusOK, s.updateSnapshot(r.Context()))
}

func (s *Server) apiRelaunchUpdate(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Action desktop.RelaunchAction `json:"action"`
	}
	if !decodeJSON(w, r, &body) {
		return
	}
	if body.Action == "" {
		body.Action = desktop.RelaunchNow
	}
	switch body.Action {
	case desktop.RelaunchNow, desktop.RelaunchWait, desktop.RelaunchCancel:
	default:
		writeJSONError(w, http.StatusBadRequest, l10n.T("Invalid restart action"))
		return
	}
	if err := s.rt.Updater.Relaunch(body.Action); err != nil {
		writeJSONError(w, http.StatusConflict, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, s.updateSnapshot(r.Context()))
}
