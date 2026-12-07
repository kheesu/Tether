package proxy_test

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/binary"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/coder/websocket"
	"google.golang.org/protobuf/encoding/protojson"

	"github.com/kheesu/tether/desktop-go/internal/desktop"
	"github.com/kheesu/tether/desktop-go/internal/forward"
	"github.com/kheesu/tether/desktop-go/internal/proxy"
	"github.com/kheesu/tether/desktop-go/internal/store"
	hubv1 "github.com/kheesu/tether/server/gen/tether/hub/v1"
	"github.com/kheesu/tether/server/hub"
)

const testSecret = "test-secret-123"

type fakeNative struct {
	mu          sync.Mutex
	trayWebURL  string
	lastNotify  [3]string
	lastBadge   [2]uint32
	openedURL   string
	focused     bool
	windowTheme string
	permission  desktop.NotificationPermission
}

func newFakeNative() *fakeNative {
	return &fakeNative{permission: desktop.PermissionGranted}
}

func (f *fakeNative) OpenExternal(url string) error {
	f.mu.Lock()
	f.openedURL = url
	f.mu.Unlock()
	return nil
}

func (f *fakeNative) SetBadge(waiting, running uint32) {
	f.mu.Lock()
	f.lastBadge = [2]uint32{waiting, running}
	f.mu.Unlock()
}

func (f *fakeNative) Notify(title, body, tag string) error {
	f.mu.Lock()
	f.lastNotify = [3]string{title, body, tag}
	f.mu.Unlock()
	return nil
}

func (f *fakeNative) NotificationPermission() (desktop.NotificationPermission, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.permission, nil
}

func (f *fakeNative) RequestNotificationPermission() (desktop.NotificationPermission, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.permission, nil
}

func (f *fakeNative) FocusWindow() {
	f.mu.Lock()
	f.focused = true
	f.mu.Unlock()
}

func (f *fakeNative) SetWindowButtonsTheme(theme string) {
	f.mu.Lock()
	f.windowTheme = theme
	f.mu.Unlock()
}

func (f *fakeNative) SyncTrayWebURL(webURL string) {
	f.mu.Lock()
	f.trayWebURL = webURL
	f.mu.Unlock()
}

type fakeStandalone struct {
	runningTurns atomic.Int32
}

func (*fakeStandalone) Status(cfg store.StandaloneConfig) store.StandaloneStatus {
	return store.StandaloneStatus{
		Port:             cfg.Port,
		ListenAll:        cfg.ListenAll,
		URL:              fmt.Sprintf("http://127.0.0.1:%d", cfg.Port),
		WebURL:           fmt.Sprintf("http://localhost:%d", cfg.Port),
		BundledAvailable: true,
		DeviceName:       cfg.DeviceName,
		HasToken:         cfg.Token != "",
	}
}
func (*fakeStandalone) Start(_ context.Context, port uint16, _ bool) (uint16, error) {
	return port, nil
}
func (*fakeStandalone) Stop()                                     {}
func (*fakeStandalone) StopNode(context.Context) error            { return nil }
func (*fakeStandalone) AutoApprove(context.Context, string) error { return nil }
func (f *fakeStandalone) RunningTurns(context.Context) int        { return int(f.runningTurns.Load()) }

type fakeUpdater struct {
	mu             sync.Mutex
	state          desktop.UpdateState
	checkCalls     int
	relaunchAction desktop.RelaunchAction
	relaunchErr    error
}

func newFakeUpdater() *fakeUpdater {
	return &fakeUpdater{
		state: desktop.UpdateState{
			CurrentVersion:  "0.10.0",
			Status:          desktop.UpdateStatusIdle,
			AutomaticChecks: true,
		},
	}
}

func (f *fakeUpdater) State() desktop.UpdateState {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.state
}

func (f *fakeUpdater) Check() {
	f.mu.Lock()
	f.checkCalls++
	f.mu.Unlock()
}

func (f *fakeUpdater) SetSettings(s desktop.UpdateSettings) {
	f.mu.Lock()
	if s.AutomaticChecks != nil {
		f.state.AutomaticChecks = *s.AutomaticChecks
	}
	if s.AutomaticDownloads != nil {
		f.state.AutomaticDownloads = *s.AutomaticDownloads
	}
	f.mu.Unlock()
}

func (f *fakeUpdater) Relaunch(action desktop.RelaunchAction) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.relaunchAction = action
	if f.relaunchErr != nil {
		return f.relaunchErr
	}
	if action == desktop.RelaunchWait {
		f.state.PendingRestart = true
	} else if action == desktop.RelaunchCancel {
		f.state.PendingRestart = false
	}
	return nil
}

type testEnv struct {
	dir        string
	hubs       *store.HubStore
	key        *store.DeviceKey
	native     *fakeNative
	standalone *fakeStandalone
	updater    *fakeUpdater
	srv        *proxy.Server
	client     *http.Client
}

func newTestEnv(t *testing.T) *testEnv {
	t.Helper()
	dir := t.TempDir()
	hubs, err := store.LoadHubStore(filepath.Join(dir, "hubs.json"))
	if err != nil {
		t.Fatal(err)
	}
	devKey, err := store.LoadOrCreateDeviceKey(filepath.Join(dir, "device_key.pem"))
	if err != nil {
		t.Fatal(err)
	}
	native := newFakeNative()
	st := &fakeStandalone{}
	upd := newFakeUpdater()
	fwds := forward.New()
	t.Cleanup(fwds.StopAll)

	srv, err := proxy.Start(desktop.Runtime{
		Hubs:        hubs,
		DeviceKey:   devKey,
		Standalone:  st,
		Forwards:    fwds,
		Hostname:    "TestHost",
		DeviceTitle: "TestHost · 桌面端",
		Secret:      testSecret,
		Native:      native,
		Updater:     upd,
	})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = srv.Close() })
	return &testEnv{
		dir:        dir,
		hubs:       hubs,
		key:        devKey,
		native:     native,
		standalone: st,
		updater:    upd,
		srv:        srv,
		client:     &http.Client{Timeout: 5 * time.Second},
	}
}

func (e *testEnv) desktopGet(t *testing.T, path string) *http.Response {
	t.Helper()
	req, err := http.NewRequest(http.MethodGet, e.srv.Origin()+path, nil)
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set(desktop.SecretHeader, testSecret)
	resp, err := e.client.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	return resp
}

func (e *testEnv) desktopPost(t *testing.T, path string, body any) *http.Response {
	t.Helper()
	raw, err := json.Marshal(body)
	if err != nil {
		t.Fatal(err)
	}
	req, err := http.NewRequest(http.MethodPost, e.srv.Origin()+path, bytes.NewReader(raw))
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set(desktop.SecretHeader, testSecret)
	req.Header.Set("Content-Type", "application/json")
	resp, err := e.client.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	return resp
}

func newEntryKey(t *testing.T, name string) *store.DeviceKey {
	t.Helper()
	k, err := store.LoadOrCreateDeviceKey(filepath.Join(t.TempDir(), name+".pem"))
	if err != nil {
		t.Fatal(err)
	}
	return k
}

func handleSignedHello(key *store.DeviceKey, skew, delay time.Duration) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		raw, err := io.ReadAll(r.Body)
		if err != nil {
			http.Error(w, err.Error(), http.StatusBadRequest)
			return
		}
		if delay > 0 {
			select {
			case <-time.After(delay):
			case <-r.Context().Done():
				return
			}
		}
		req := new(hubv1.HelloRequest)
		if err := protojson.Unmarshal(raw, req); err != nil {
			http.Error(w, err.Error(), http.StatusBadRequest)
			return
		}
		ts := time.Now().Add(skew).UnixMilli()
		msg := fmt.Sprintf("tether-hello-v1\n%s\n%s",
			base64.RawURLEncoding.EncodeToString(req.Nonce),
			strconv.FormatInt(ts, 10),
		)
		sig, err := key.SignASN1DER([]byte(msg))
		if err != nil {
			http.Error(w, err.Error(), http.StatusInternalServerError)
			return
		}
		out, err := protojson.Marshal(&hubv1.HelloResponse{
			PublicKey: key.PublicKeySPKIDER(),
			Timestamp: ts,
			Signature: sig,
		})
		if err != nil {
			http.Error(w, err.Error(), http.StatusInternalServerError)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write(out)
	}
}

func TestProxySecurityAndControlAPI(t *testing.T) {
	env := newTestEnv(t)
	entryKey := newEntryKey(t, "entry")
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/tether.hub.v1.AuthService/Hello":
			handleSignedHello(entryKey, 0, 0)(w, r)
		case "/tether.hub.v1.AuthService/Me":
			_, _ = w.Write([]byte(r.Header.Get("Authorization")))
		case "/tether.hub.v1.DeviceService/ListEntries":
			_, _ = w.Write([]byte(`{"entries":[]}`))
		default:
			http.NotFound(w, r)
		}
	}))
	t.Cleanup(upstream.Close)

	// 1. Missing/wrong secret blocks /_desktop/state.
	resp, err := env.client.Get(env.srv.Origin() + "/_desktop/state")
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusForbidden {
		t.Fatalf("missing secret status = %d, want 403", resp.StatusCode)
	}

	// 2. Save remote hub and auth token via /_desktop/* with valid secret.
	resp = env.desktopPost(t, "/_desktop/hubs/save", map[string]any{
		"title": "Mock Hub",
		"url":   upstream.URL,
	})
	var snap store.DesktopStateSnapshot
	if err := json.NewDecoder(resp.Body).Decode(&snap); err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusOK || snap.Mode != store.ModeRemote {
		t.Fatalf("save hub status=%d mode=%s", resp.StatusCode, snap.Mode)
	}

	resp = env.desktopPost(t, "/_desktop/hubs/auth", map[string]any{
		"hubId":      snap.ActiveID,
		"token":      "secret-token",
		"deviceName": "devices/d1",
	})
	resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("hubs/auth status = %d, want 200", resp.StatusCode)
	}

	// 3. DNS rebinding (wrong Host) and cross-origin requests are rejected with 403.
	meURL := env.srv.Origin() + "/tether.hub.v1.AuthService/Me"
	req, _ := http.NewRequest(http.MethodPost, meURL, nil)
	req.Host = fmt.Sprintf("evil.example:%d", env.srv.Port())
	resp, err = env.client.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusForbidden {
		t.Fatalf("rebound host status = %d, want 403", resp.StatusCode)
	}

	req, _ = http.NewRequest(http.MethodPost, meURL, nil)
	req.Header.Set("Origin", "https://evil.example")
	resp, err = env.client.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusForbidden {
		t.Fatalf("cross-origin status = %d, want 403", resp.StatusCode)
	}

	// Same-origin window request succeeds and receives injected Bearer token.
	req, _ = http.NewRequest(http.MethodPost, meURL, nil)
	req.Header.Set("Origin", env.srv.Origin())
	resp, err = env.client.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	body, _ := io.ReadAll(resp.Body)
	resp.Body.Close()
	if resp.StatusCode != http.StatusOK || string(body) != "Bearer secret-token" {
		t.Fatalf("own-origin Me = (%d, %q), want (200, Bearer secret-token)", resp.StatusCode, string(body))
	}

	// 4. Device key signing and notify tag forwarding.
	resp = env.desktopPost(t, "/_desktop/device-key/sign", map[string]string{
		"messageB64": base64.StdEncoding.EncodeToString([]byte("hello")),
	})
	var signRes struct {
		SignatureB64 string `json:"signatureB64"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&signRes); err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	sig, err := base64.StdEncoding.DecodeString(signRes.SignatureB64)
	if err != nil {
		t.Fatal(err)
	}
	if err := store.VerifyASN1DER(env.key.PublicKeySPKIDER(), []byte("hello"), sig); err != nil {
		t.Fatalf("signed bytes did not verify: %v", err)
	}

	resp = env.desktopPost(t, "/_desktop/notify", map[string]any{
		"title": "通知",
		"body":  "内容",
		"tag":   "session-1",
	})
	resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("notify status = %d", resp.StatusCode)
	}
	env.native.mu.Lock()
	gotNotify := env.native.lastNotify
	env.native.mu.Unlock()
	if gotNotify != [3]string{"通知", "内容", "session-1"} {
		t.Fatalf("notify args = %v", gotNotify)
	}
}

func TestProxyHelloVerifyAndPin(t *testing.T) {
	// 1. Pin against a real server/hub instance via /_desktop/hubs/pin.
	ctx, cancel := context.WithCancel(context.Background())
	t.Cleanup(cancel)
	realHub, err := hub.New(ctx, hub.Config{DataDir: t.TempDir(), NoLocalNode: true})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = realHub.Close() })
	realSrv := httptest.NewServer(realHub.Handler())
	t.Cleanup(realSrv.Close)

	env := newTestEnv(t)
	resp := env.desktopPost(t, "/_desktop/hubs/save", map[string]any{
		"title": "Real Hub",
		"url":   realSrv.URL,
	})
	var snap store.DesktopStateSnapshot
	_ = json.NewDecoder(resp.Body).Decode(&snap)
	resp.Body.Close()

	resp = env.desktopPost(t, "/_desktop/hubs/pin", map[string]any{"hubId": snap.ActiveID})
	resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("pin real hub status = %d, want 200", resp.StatusCode)
	}
	route, ok := env.hubs.HubRoute(snap.ActiveID)
	if !ok || route.Entries[0].Key == "" {
		t.Fatalf("expected pinned key on real hub route, got %+v", route)
	}

	// 2. An impostor with a different key at the pinned origin must be rejected
	//    and must NEVER receive the Bearer token.
	realKey := newEntryKey(t, "real")
	impostorKey := newEntryKey(t, "impostor")
	var currentKey atomic.Pointer[store.DeviceKey]
	currentKey.Store(realKey)
	var tokenLeaked atomic.Bool

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/tether.hub.v1.AuthService/Hello":
			handleSignedHello(currentKey.Load(), 0, 0)(w, r)
		case "/tether.hub.v1.AuthService/Me":
			if r.Header.Get("Authorization") != "" {
				tokenLeaked.Store(true)
			}
			w.WriteHeader(http.StatusOK)
		case "/tether.hub.v1.DeviceService/ListEntries":
			_, _ = w.Write([]byte(`{"entries":[]}`))
		default:
			http.NotFound(w, r)
		}
	}))
	t.Cleanup(srv.Close)

	resp = env.desktopPost(t, "/_desktop/hubs/save", map[string]any{
		"title": "Swappable",
		"url":   srv.URL,
	})
	_ = json.NewDecoder(resp.Body).Decode(&snap)
	resp.Body.Close()

	resp = env.desktopPost(t, "/_desktop/hubs/pin", map[string]any{"hubId": snap.ActiveID})
	resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("pin status = %d", resp.StatusCode)
	}

	// Swap entry identity key to impostor before setting token and proxying.
	currentKey.Store(impostorKey)
	if err := env.hubs.SetHubAuth(snap.ActiveID, "tt1.secret", "devices/d1"); err != nil {
		t.Fatal(err)
	}

	resp, err = env.client.Post(env.srv.Origin()+"/tether.hub.v1.AuthService/Me", "application/json", strings.NewReader("{}"))
	if err != nil {
		t.Fatal(err)
	}
	errBody, _ := io.ReadAll(resp.Body)
	resp.Body.Close()
	if resp.StatusCode != http.StatusBadGateway || !strings.Contains(string(errBody), "不是配对时的那一台") {
		t.Fatalf("impostor response = (%d, %q), want 502 with key mismatch", resp.StatusCode, string(errBody))
	}
	if tokenLeaked.Load() {
		t.Fatal("Bearer token was sent to an impostor entry")
	}
}

func TestProxyMultiEntryFailover(t *testing.T) {
	keyA := newEntryKey(t, "entry-a")
	keyB := newEntryKey(t, "entry-b")

	var entryBURL string
	var listEntriesResp atomic.Value
	listEntriesResp.Store(`{"entries":[]}`)

	mkEntry := func(tag string, key *store.DeviceKey, helloDelay time.Duration) *httptest.Server {
		return httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			switch r.URL.Path {
			case "/tether.hub.v1.AuthService/Hello":
				handleSignedHello(key, 0, helloDelay)(w, r)
			case "/tether.hub.v1.AuthService/Me":
				_, _ = fmt.Fprintf(w, "%s|%s", tag, r.Header.Get("Authorization"))
			case "/tether.hub.v1.DeviceService/ListEntries":
				w.Header().Set("Content-Type", "application/json")
				_, _ = w.Write([]byte(listEntriesResp.Load().(string)))
			case "/tether.hub.v1.EventService/Watch":
				// Emit a single Connect JSON envelope carrying RosterChanged.
				payload := []byte(`{"event":{"roster":{}}}`)
				hdr := make([]byte, 5)
				hdr[0] = 0
				binary.BigEndian.PutUint32(hdr[1:5], uint32(len(payload)))
				w.Header().Set("Content-Type", "application/connect+json")
				_, _ = w.Write(hdr)
				_, _ = w.Write(payload)
			case "/nodes/n1/ws":
				ws, err := websocket.Accept(w, r, nil)
				if err != nil {
					return
				}
				defer ws.CloseNow()
				typ, msg, err := ws.Read(r.Context())
				if err != nil {
					return
				}
				_ = ws.Write(r.Context(), typ, append([]byte(tag+":"), msg...))
			default:
				http.NotFound(w, r)
			}
		}))
	}

	entryB := mkEntry("B", keyB, 0)
	t.Cleanup(entryB.Close)
	entryBURL = entryB.URL

	entryA := mkEntry("A", keyA, 0)
	t.Cleanup(entryA.Close)

	env := newTestEnv(t)
	if err := env.hubs.SaveHub("", "Group", entryA.URL); err != nil {
		t.Fatal(err)
	}
	route, _ := env.hubs.ActiveRoute()
	hubID := route.HubID
	if err := env.hubs.PinKey(hubID, entryA.URL, keyA.PublicKeySPKIB64()); err != nil {
		t.Fatal(err)
	}
	if err := env.hubs.SetEntries(hubID, []store.EntryRef{{
		ID:     "e-b",
		Title:  "Entry B",
		Origin: entryBURL,
		Key:    keyB.PublicKeySPKIB64(),
	}}); err != nil {
		t.Fatal(err)
	}
	if err := env.hubs.SetHubAuth(hubID, "tt1.tok", "devices/d1"); err != nil {
		t.Fatal(err)
	}

	// Keep both entries in ListEntries so background refresh preserves entry B.
	listPayload, err := protojson.Marshal(&hubv1.ListEntriesResponse{
		Entries: []*hubv1.Entry{
			{Name: "entries/e-a", Title: "Entry A", Origin: entryA.URL, PublicKey: keyA.PublicKeySPKIDER()},
			{Name: "entries/e-b", Title: "Entry B", Origin: entryBURL, PublicKey: keyB.PublicKeySPKIDER()},
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	listEntriesResp.Store(string(listPayload))

	// 1. First request goes to current entry A.
	resp, err := env.client.Post(env.srv.Origin()+"/tether.hub.v1.AuthService/Me", "application/json", strings.NewReader("{}"))
	if err != nil {
		t.Fatal(err)
	}
	got, _ := io.ReadAll(resp.Body)
	resp.Body.Close()
	if resp.StatusCode != http.StatusOK || string(got) != "A|Bearer tt1.tok" {
		t.Fatalf("first Me = (%d, %q), want (200, A|Bearer tt1.tok)", resp.StatusCode, string(got))
	}

	// 2. Entry A shuts down -> next request fails over to entry B and updates Current.
	entryA.Close()
	resp, err = env.client.Post(env.srv.Origin()+"/tether.hub.v1.AuthService/Me", "application/json", strings.NewReader("{}"))
	if err != nil {
		t.Fatal(err)
	}
	got, _ = io.ReadAll(resp.Body)
	resp.Body.Close()
	if resp.StatusCode != http.StatusOK || string(got) != "B|Bearer tt1.tok" {
		t.Fatalf("failover Me = (%d, %q), want (200, B|Bearer tt1.tok)", resp.StatusCode, string(got))
	}
	route, _ = env.hubs.ActiveRoute()
	if route.Entries[route.Current].Origin != entryBURL {
		t.Fatalf("current entry = %s, want %s", route.Entries[route.Current].Origin, entryBURL)
	}

	// 3. WebSocket proxy reaches active entry B after failover.
	wsCtx, wsCancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer wsCancel()
	wsURL := "ws" + strings.TrimPrefix(env.srv.Origin(), "http") + "/nodes/n1/ws"
	ws, _, err := websocket.Dial(wsCtx, wsURL, &websocket.DialOptions{
		HTTPHeader: http.Header{"Origin": {env.srv.Origin()}},
	})
	if err != nil {
		t.Fatalf("dial proxied ws: %v", err)
	}
	if err := ws.Write(wsCtx, websocket.MessageText, []byte("ping")); err != nil {
		t.Fatal(err)
	}
	_, msg, err := ws.Read(wsCtx)
	_ = ws.Close(websocket.StatusNormalClosure, "")
	if err != nil || string(msg) != "B:ping" {
		t.Fatalf("proxied ws reply = (%q, %v), want B:ping", string(msg), err)
	}

	// 4. RosterChanged in EventService/Watch triggers ListEntries refresh.
	keyC := newEntryKey(t, "entry-c")
	updatedList, _ := protojson.Marshal(&hubv1.ListEntriesResponse{
		Entries: []*hubv1.Entry{
			{Name: "entries/e-b", Title: "Entry B", Origin: entryBURL, PublicKey: keyB.PublicKeySPKIDER()},
			{Name: "entries/e-c", Title: "Entry C", Origin: "https://c.example", PublicKey: keyC.PublicKeySPKIDER()},
		},
	})
	listEntriesResp.Store(string(updatedList))

	resp, err = env.client.Post(env.srv.Origin()+"/tether.hub.v1.EventService/Watch", "application/connect+json", strings.NewReader(""))
	if err != nil {
		t.Fatal(err)
	}
	_, _ = io.ReadAll(resp.Body)
	resp.Body.Close()

	deadline := time.Now().Add(3 * time.Second)
	for {
		r, _ := env.hubs.HubRoute(hubID)
		found := false
		for _, e := range r.Entries {
			if e.Origin == "https://c.example" {
				found = true
				break
			}
		}
		if found {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("expected Watch RosterChanged to refresh entries, got %+v", r.Entries)
		}
		time.Sleep(20 * time.Millisecond)
	}

	// 5. On a fresh proxy where current entry stalls on Hello, the 250ms
	//    Happy-Eyeballs race switches to the fast secondary entry.
	slowA := mkEntry("SlowA", keyA, 3*time.Second)
	t.Cleanup(slowA.Close)
	raceEnv := newTestEnv(t)
	if err := raceEnv.hubs.SaveHub("", "Race", slowA.URL); err != nil {
		t.Fatal(err)
	}
	rRoute, _ := raceEnv.hubs.ActiveRoute()
	if err := raceEnv.hubs.PinKey(rRoute.HubID, slowA.URL, keyA.PublicKeySPKIB64()); err != nil {
		t.Fatal(err)
	}
	if err := raceEnv.hubs.SetEntries(rRoute.HubID, []store.EntryRef{{
		ID:     "e-b",
		Title:  "Entry B",
		Origin: entryBURL,
		Key:    keyB.PublicKeySPKIB64(),
	}}); err != nil {
		t.Fatal(err)
	}
	if err := raceEnv.hubs.SetHubAuth(rRoute.HubID, "tt1.race", "devices/d1"); err != nil {
		t.Fatal(err)
	}

	start := time.Now()
	resp, err = raceEnv.client.Post(raceEnv.srv.Origin()+"/tether.hub.v1.AuthService/Me", "application/json", strings.NewReader("{}"))
	if err != nil {
		t.Fatal(err)
	}
	got, _ = io.ReadAll(resp.Body)
	resp.Body.Close()
	if resp.StatusCode != http.StatusOK || string(got) != "B|Bearer tt1.race" {
		t.Fatalf("race Me = (%d, %q), want (200, B|Bearer tt1.race)", resp.StatusCode, string(got))
	}
	if elapsed := time.Since(start); elapsed >= 1500*time.Millisecond {
		t.Fatalf("Happy-Eyeballs race took %v, expected < 1.5s", elapsed)
	}
}

func TestProxyTicketRenewalPersisted(t *testing.T) {
	env := newTestEnv(t)
	entryKey := newEntryKey(t, "renew")
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/tether.hub.v1.AuthService/Hello":
			handleSignedHello(entryKey, 0, 0)(w, r)
		case "/tether.hub.v1.DeviceService/ListDevices":
			w.Header().Set("X-Tether-Token", "tt1.renewed")
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`{}`))
		case "/tether.hub.v1.AuthService/Me":
			_, _ = w.Write([]byte(r.Header.Get("Authorization")))
		case "/tether.hub.v1.DeviceService/ListEntries":
			_, _ = w.Write([]byte(`{"entries":[]}`))
		default:
			http.NotFound(w, r)
		}
	}))
	t.Cleanup(upstream.Close)

	if err := env.hubs.SaveHub("", "Renew Hub", upstream.URL); err != nil {
		t.Fatal(err)
	}
	route, _ := env.hubs.ActiveRoute()
	if err := env.hubs.SetHubAuth(route.HubID, "tt1.initial", "devices/d1"); err != nil {
		t.Fatal(err)
	}

	// Upstream returns X-Tether-Token -> stripped from page response, saved to disk.
	resp, err := env.client.Post(env.srv.Origin()+"/tether.hub.v1.DeviceService/ListDevices", "application/json", strings.NewReader("{}"))
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("ListDevices status = %d, want 200", resp.StatusCode)
	}
	if got := resp.Header.Get("X-Tether-Token"); got != "" {
		t.Fatalf("X-Tether-Token leaked to page: %q", got)
	}

	// Reload hubs.json from disk to verify persistence.
	reloaded, err := store.LoadHubStore(filepath.Join(env.dir, "hubs.json"))
	if err != nil {
		t.Fatal(err)
	}
	persisted, _ := reloaded.ActiveRoute()
	if persisted.Token != "tt1.renewed" {
		t.Fatalf("persisted token = %q, want tt1.renewed", persisted.Token)
	}

	// Subsequent request uses the renewed token.
	resp, err = env.client.Post(env.srv.Origin()+"/tether.hub.v1.AuthService/Me", "application/json", strings.NewReader("{}"))
	if err != nil {
		t.Fatal(err)
	}
	body, _ := io.ReadAll(resp.Body)
	resp.Body.Close()
	if string(body) != "Bearer tt1.renewed" {
		t.Fatalf("Me auth after renewal = %q, want Bearer tt1.renewed", string(body))
	}
}

func TestUpdateControlAPI(t *testing.T) {
	env := newTestEnv(t)

	// Missing secret is rejected.
	resp, err := env.client.Get(env.srv.Origin() + "/_desktop/update")
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusForbidden {
		t.Fatalf("GET /_desktop/update without secret = %d, want 403", resp.StatusCode)
	}

	// Verify every update state serializes through GET /_desktop/update.
	cases := []desktop.UpdateState{
		{CurrentVersion: "0.10.0", Status: desktop.UpdateStatusIdle, AutomaticChecks: true, LastCheck: "2026-12-05T10:00:00Z"},
		{CurrentVersion: "0.10.0", AvailableVersion: "0.11.0", Status: desktop.UpdateStatusAvailable, AutomaticChecks: true},
		{CurrentVersion: "0.10.0", AvailableVersion: "0.11.0", Status: desktop.UpdateStatusReady, AutomaticChecks: true, AutomaticDownloads: true},
		{CurrentVersion: "0.10.0", Status: desktop.UpdateStatusUnsupported},
	}
	for _, want := range cases {
		env.updater.mu.Lock()
		env.updater.state = want
		env.updater.mu.Unlock()

		r := env.desktopGet(t, "/_desktop/update")
		var got desktop.UpdateState
		if err := json.NewDecoder(r.Body).Decode(&got); err != nil {
			t.Fatal(err)
		}
		r.Body.Close()
		if r.StatusCode != http.StatusOK || got != want {
			t.Fatalf("status=%d got=%+v want=%+v", r.StatusCode, got, want)
		}
	}

	// RunningTasks is populated only in standalone mode, not remote mode.
	env.standalone.runningTurns.Store(2)
	if err := env.hubs.SetMode(store.ModeStandalone); err != nil {
		t.Fatal(err)
	}
	r := env.desktopGet(t, "/_desktop/update")
	var got desktop.UpdateState
	if err := json.NewDecoder(r.Body).Decode(&got); err != nil {
		t.Fatal(err)
	}
	r.Body.Close()
	if got.RunningTasks != 2 {
		t.Fatalf("standalone RunningTasks = %d, want 2", got.RunningTasks)
	}

	if err := env.hubs.SetMode(store.ModeRemote); err != nil {
		t.Fatal(err)
	}
	r = env.desktopGet(t, "/_desktop/update")
	got = desktop.UpdateState{}
	if err := json.NewDecoder(r.Body).Decode(&got); err != nil {
		t.Fatal(err)
	}
	r.Body.Close()
	if got.RunningTasks != 0 {
		t.Fatalf("remote RunningTasks = %d, want 0", got.RunningTasks)
	}

	// POST /_desktop/update/check triggers Check().
	r = env.desktopPost(t, "/_desktop/update/check", map[string]any{})
	r.Body.Close()
	if r.StatusCode != http.StatusOK {
		t.Fatalf("check status = %d, want 200", r.StatusCode)
	}
	env.updater.mu.Lock()
	checks := env.updater.checkCalls
	env.updater.mu.Unlock()
	if checks != 1 {
		t.Fatalf("checkCalls = %d, want 1", checks)
	}

	// POST /_desktop/update/settings updates both toggles.
	r = env.desktopPost(t, "/_desktop/update/settings", map[string]any{
		"automaticChecks":    false,
		"automaticDownloads": true,
	})
	got = desktop.UpdateState{}
	if err := json.NewDecoder(r.Body).Decode(&got); err != nil {
		t.Fatal(err)
	}
	r.Body.Close()
	if r.StatusCode != http.StatusOK || got.AutomaticChecks || !got.AutomaticDownloads {
		t.Fatalf("settings response: status=%d got=%+v", r.StatusCode, got)
	}

	// POST /_desktop/update/relaunch validates action and updates pendingRestart.
	r = env.desktopPost(t, "/_desktop/update/relaunch", map[string]any{"action": "bogus"})
	r.Body.Close()
	if r.StatusCode != http.StatusBadRequest {
		t.Fatalf("invalid relaunch action = %d, want 400", r.StatusCode)
	}
	r = env.desktopPost(t, "/_desktop/update/relaunch", map[string]any{"action": "wait"})
	got = desktop.UpdateState{}
	if err := json.NewDecoder(r.Body).Decode(&got); err != nil {
		t.Fatal(err)
	}
	r.Body.Close()
	if r.StatusCode != http.StatusOK || !got.PendingRestart {
		t.Fatalf("relaunch wait: status=%d got=%+v", r.StatusCode, got)
	}
	r = env.desktopPost(t, "/_desktop/update/relaunch", map[string]any{"action": "cancel"})
	got = desktop.UpdateState{}
	if err := json.NewDecoder(r.Body).Decode(&got); err != nil {
		t.Fatal(err)
	}
	r.Body.Close()
	if r.StatusCode != http.StatusOK || got.PendingRestart {
		t.Fatalf("relaunch cancel: status=%d got=%+v", r.StatusCode, got)
	}
}
