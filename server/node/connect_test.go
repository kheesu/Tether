package node

import (
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"reflect"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"connectrpc.com/connect/v2"
	"connectrpc.com/connect/v2/connecthttp"
	"github.com/coder/websocket"
	"golang.org/x/net/http2"

	hubv1 "github.com/kheesu/tether/server/gen/tether/hub/v1"
	"github.com/kheesu/tether/server/gen/tether/hub/v1/hubv1connect"
	"github.com/kheesu/tether/server/internal/nodeauth"
)

func TestValidateHubURL(t *testing.T) {
	okCases := []struct {
		raw      string
		insecure bool
		want     string
	}{
		{"https://hub.example.com", false, "https://hub.example.com"},
		{"https://hub.example.com/", false, "https://hub.example.com"},
		{"HTTPS://Hub.Example.COM:443/", false, "https://hub.example.com"},
		{"http://localhost:47900", false, "http://localhost:47900"},
		{"http://127.0.0.1:47900", false, "http://127.0.0.1:47900"},
		{"http://[::1]:47900", false, "http://[::1]:47900"},
		{"http://192.168.1.10:47900", true, "http://192.168.1.10:47900"},
		{"http://192.168.1.10:80", true, "http://192.168.1.10"},
	}
	for _, tc := range okCases {
		got, err := ValidateHubURL(tc.raw, tc.insecure)
		if err != nil || got != tc.want {
			t.Errorf("ValidateHubURL(%q, %v) = (%q, %v), want (%q, nil)", tc.raw, tc.insecure, got, err, tc.want)
		}
	}

	badCases := []struct {
		raw      string
		insecure bool
	}{
		{"http://192.168.1.10:47900", false},
		{"http://hub.example.com", false},
		{"ws://hub.example.com", false},
		{"https://hub.example.com/extra", false},
		{"https://hub.example.com?foo=bar", false},
		{"https://hub.example.com#frag", false},
	}
	for _, tc := range badCases {
		if got, err := ValidateHubURL(tc.raw, tc.insecure); err == nil {
			t.Errorf("ValidateHubURL(%q, %v) = %q, want error", tc.raw, tc.insecure, got)
		}
	}
}

type fakeEnrollServer struct {
	hubv1connect.UnimplementedNodeEnrollmentServiceHandler
	onStartEnroll  func(*hubv1.StartNodeEnrollmentRequest) (*hubv1.StartNodeEnrollmentResponse, error)
	onStartConnect func(*hubv1.StartNodeConnectRequest) (*hubv1.StartNodeConnectResponse, error)
}

func (f *fakeEnrollServer) StartNodeEnrollment(_ context.Context, req *hubv1.StartNodeEnrollmentRequest) (*hubv1.StartNodeEnrollmentResponse, error) {
	if f.onStartEnroll != nil {
		return f.onStartEnroll(req)
	}
	return nil, connect.NewError(connect.CodeUnimplemented, "unimplemented")
}

func (f *fakeEnrollServer) StartNodeConnect(_ context.Context, req *hubv1.StartNodeConnectRequest) (*hubv1.StartNodeConnectResponse, error) {
	return f.onStartConnect(req)
}

func newFakeHub(t *testing.T, svc *fakeEnrollServer, wsHandler http.HandlerFunc) *httptest.Server {
	t.Helper()
	server := connect.NewServer()
	hubv1connect.RegisterNodeEnrollmentServiceHandler(server, svc)
	mux := http.NewServeMux()
	connecthttp.Mount(mux, server)
	mux.HandleFunc("GET /nodes-connect", wsHandler)
	srv := httptest.NewServer(mux)
	t.Cleanup(srv.Close)
	return srv
}

func newNodeKey(t *testing.T) (*ecdsa.PrivateKey, []byte) {
	t.Helper()
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	spki, err := x509.MarshalPKIXPublicKey(&key.PublicKey)
	if err != nil {
		t.Fatal(err)
	}
	return key, spki
}

func TestReverseConnectorRejectsBadHubSignature(t *testing.T) {
	_, pinnedSPKI := newNodeKey(t)
	wrongKey, _ := newNodeKey(t)
	nodeKey, _ := newNodeKey(t)

	var wsHits atomic.Int32
	var startHits atomic.Int32
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()

	srv := newFakeHub(t, &fakeEnrollServer{
		onStartConnect: func(req *hubv1.StartNodeConnectRequest) (*hubv1.StartNodeConnectResponse, error) {
			if startHits.Add(1) >= 2 {
				cancel()
			}
			ch := nodeauth.RandomBytes(32)
			cid := "conn-1"
			sig, err := nodeauth.Sign(wrongKey, nodeauth.ConnectHubMessage(cid, req.ClientNonce, ch))
			if err != nil {
				return nil, err
			}
			return &hubv1.StartNodeConnectResponse{
				ConnectId:    cid,
				Challenge:    ch,
				HubSignature: sig,
			}, nil
		},
	}, func(w http.ResponseWriter, r *http.Request) {
		wsHits.Add(1)
		http.Error(w, "should not be reached", http.StatusInternalServerError)
	})

	var mu sync.Mutex
	var lastErr error
	c := &ReverseConnector{
		Origin:     srv.URL,
		EntryKey:   pinnedSPKI,
		NodeID:     "n1",
		Key:        nodeKey,
		HTTPClient: srv.Client(),
		MinBackoff: 10 * time.Millisecond,
		MaxBackoff: 20 * time.Millisecond,
		OnState: func(st ConnectState, err error) {
			if err != nil {
				mu.Lock()
				lastErr = err
				mu.Unlock()
			}
		},
	}
	c.Run(ctx, http.NotFoundHandler())
	if wsHits.Load() != 0 {
		t.Fatalf("WS endpoint was dialed %d times despite invalid hub signature", wsHits.Load())
	}
	mu.Lock()
	defer mu.Unlock()
	if lastErr == nil {
		t.Fatal("expected hub signature verification error")
	}
}

func TestReverseConnectorRevokedVsTransientErrors(t *testing.T) {
	hubKey, hubSPKI := newNodeKey(t)
	nodeKey, _ := newNodeKey(t)

	signConnect := func(req *hubv1.StartNodeConnectRequest) (*hubv1.StartNodeConnectResponse, error) {
		ch := nodeauth.RandomBytes(32)
		cid := "conn-1"
		sig, _ := nodeauth.Sign(hubKey, nodeauth.ConnectHubMessage(cid, req.ClientNonce, ch))
		return &hubv1.StartNodeConnectResponse{
			ConnectId:    cid,
			Challenge:    ch,
			HubSignature: sig,
		}, nil
	}

	// Explicit revocations enter REVOKED and back off for minutes instead of
	// stopping the connector for good.
	backsOff := func(t *testing.T, srv *httptest.Server, calls *atomic.Int32) {
		t.Helper()
		revoked := make(chan struct{}, 1)
		c := &ReverseConnector{
			Origin:     srv.URL,
			EntryKey:   hubSPKI,
			NodeID:     "n1",
			Key:        nodeKey,
			HTTPClient: srv.Client(),
			MinBackoff: 10 * time.Millisecond,
			MaxBackoff: 20 * time.Millisecond,
			OnState: func(st ConnectState, _ error) {
				if st == ConnectStateRevoked {
					select {
					case revoked <- struct{}{}:
					default:
					}
				}
			},
		}
		ctx, cancel := context.WithCancel(t.Context())
		done := make(chan struct{})
		go func() {
			defer close(done)
			c.Run(ctx, http.NotFoundHandler())
		}()
		select {
		case <-revoked:
		case <-time.After(10 * time.Second):
			t.Fatal("the connector never entered REVOKED")
		}
		time.Sleep(200 * time.Millisecond)
		if calls.Load() != 1 {
			t.Errorf("%d attempts within 200ms of REVOKED, want 1 while backing off", calls.Load())
		}
		select {
		case <-done:
			t.Error("Run returned on REVOKED, want it to back off")
		default:
		}
		cancel()
		<-done
	}

	t.Run("NOT_FOUND from StartNodeConnect backs off", func(t *testing.T) {
		var calls atomic.Int32
		srv := newFakeHub(t, &fakeEnrollServer{
			onStartConnect: func(*hubv1.StartNodeConnectRequest) (*hubv1.StartNodeConnectResponse, error) {
				calls.Add(1)
				return nil, connect.NewError(connect.CodeNotFound, "revoked")
			},
		}, http.NotFound)
		backsOff(t, srv, &calls)
	})

	t.Run("HTTP 403 with X-Tether-Revoked: 1 backs off", func(t *testing.T) {
		var calls atomic.Int32
		srv := newFakeHub(t, &fakeEnrollServer{
			onStartConnect: func(req *hubv1.StartNodeConnectRequest) (*hubv1.StartNodeConnectResponse, error) {
				calls.Add(1)
				return signConnect(req)
			},
		}, func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set(nodeauth.HeaderRevoked, "1")
			http.Error(w, "revoked", http.StatusForbidden)
		})
		backsOff(t, srv, &calls)
	})

	// Issue #2: Transient / proxy errors MUST retry instead of entering REVOKED!
	transientStatuses := []struct {
		name   string
		status int
	}{
		{"WAF 403 without revoked header", http.StatusForbidden},
		{"Proxy 401 without revoked header", http.StatusUnauthorized},
		{"Expired challenge 409 Conflict", http.StatusConflict},
		{"Transient 500", http.StatusInternalServerError},
	}
	for _, tc := range transientStatuses {
		t.Run(tc.name+" retries instead of revoking", func(t *testing.T) {
			ctx, cancel := context.WithCancel(t.Context())
			defer cancel()
			var calls atomic.Int32
			srv := newFakeHub(t, &fakeEnrollServer{
				onStartConnect: func(req *hubv1.StartNodeConnectRequest) (*hubv1.StartNodeConnectResponse, error) {
					if calls.Add(1) >= 2 {
						cancel()
					}
					return signConnect(req)
				},
			}, func(w http.ResponseWriter, r *http.Request) {
				http.Error(w, "transient", tc.status)
			})

			var revoked atomic.Bool
			c := &ReverseConnector{
				Origin:     srv.URL,
				EntryKey:   hubSPKI,
				NodeID:     "n1",
				Key:        nodeKey,
				HTTPClient: srv.Client(),
				MinBackoff: 10 * time.Millisecond,
				MaxBackoff: 15 * time.Millisecond,
				OnState: func(st ConnectState, _ error) {
					if st == ConnectStateRevoked {
						revoked.Store(true)
					}
				},
			}
			c.Run(ctx, http.NotFoundHandler())
			if revoked.Load() {
				t.Fatalf("%s entered REVOKED instead of retrying!", tc.name)
			}
			if calls.Load() < 2 {
				t.Fatalf("expected at least 2 retry attempts, got %d", calls.Load())
			}
		})
	}
}

// TestReverseConnectorRejectsMITMInnerTLS verifies Issue #4 from the node side:
// even if a MITM forwards a legitimately signed StartNodeConnect response and
// upgrades the WebSocket, the node refuses any peer that cannot complete inner
// TLS 1.3 with the pinned hub private key, and never serves handler traffic.
func TestReverseConnectorRejectsMITMInnerTLS(t *testing.T) {
	realHubKey, realHubSPKI := newNodeKey(t)
	mitmKey, _ := newNodeKey(t)
	mitmCert, err := nodeauth.SelfSignedCert(mitmKey, "mitm-hub")
	if err != nil {
		t.Fatal(err)
	}
	nodeKey, nodeSPKI := newNodeKey(t)

	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	var attempts atomic.Int32
	var handlerHits atomic.Int32

	srv := newFakeHub(t, &fakeEnrollServer{
		onStartConnect: func(req *hubv1.StartNodeConnectRequest) (*hubv1.StartNodeConnectResponse, error) {
			if attempts.Add(1) >= 2 {
				cancel()
			}
			// MITM replays a valid StartNodeConnect response from the real hub.
			ch := nodeauth.RandomBytes(32)
			cid := "mitm-conn"
			sig, _ := nodeauth.Sign(realHubKey, nodeauth.ConnectHubMessage(cid, req.ClientNonce, ch))
			return &hubv1.StartNodeConnectResponse{
				ConnectId:    cid,
				Challenge:    ch,
				HubSignature: sig,
			}, nil
		},
	}, func(w http.ResponseWriter, r *http.Request) {
		ws, err := websocket.Accept(w, r, nil)
		if err != nil {
			return
		}
		defer ws.CloseNow()
		// MITM tries to terminate inner TLS with its own key (does not possess realHubKey).
		raw := websocket.NetConn(r.Context(), ws, websocket.MessageBinary)
		tlsMITM := tls.Server(raw, nodeauth.ServerTLSConfig(mitmCert, nodeSPKI))
		_ = tlsMITM.HandshakeContext(r.Context())
		_ = tlsMITM.Close()
	})

	c := &ReverseConnector{
		Origin:     srv.URL,
		EntryKey:   realHubSPKI,
		NodeID:     "n1",
		Key:        nodeKey,
		HTTPClient: srv.Client(),
		MinBackoff: 10 * time.Millisecond,
		MaxBackoff: 20 * time.Millisecond,
	}
	c.Run(ctx, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		handlerHits.Add(1)
	}))
	if handlerHits.Load() != 0 {
		t.Fatalf("node handler served %d requests over MITM inner TLS!", handlerHits.Load())
	}
}

// TestJoinPinningAndCorruptConfig covers Issues #8 and #9.
func TestJoinPinningAndCorruptConfig(t *testing.T) {
	// Issue #9: Join fails loudly on corrupt entries.json instead of silently overwriting it.
	t.Run("Join fails on corrupt entries.json", func(t *testing.T) {
		layout := Layout{Root: t.TempDir()}
		if err := os.WriteFile(layout.Entries(), []byte("{corrupt json"), 0o600); err != nil {
			t.Fatal(err)
		}
		_, err := Join(t.Context(), layout, JoinOptions{HubURL: "http://127.0.0.1:47900"})
		if err == nil {
			t.Fatal("Join silently ignored corrupt entries.json")
		}
	})

	// Issue #8: Join refuses switching to a different hub key even at a new origin URL.
	t.Run("Join refuses hub key change even on different origin", func(t *testing.T) {
		layout := Layout{Root: t.TempDir()}
		_, hubASPKI := newNodeKey(t)
		hubBKey, hubBSPKI := newNodeKey(t)
		if err := saveEntries(layout.Entries(), Entries{
			Root:      hubASPKI,
			Bootstrap: Bootstrap{Origin: "https://hub-a.example", PublicKey: hubASPKI, NodeID: "box-a"},
		}); err != nil {
			t.Fatal(err)
		}

		srvB := newFakeHub(t, &fakeEnrollServer{
			onStartEnroll: func(req *hubv1.StartNodeEnrollmentRequest) (*hubv1.StartNodeEnrollmentResponse, error) {
				ts := time.Now().Unix()
				sig, _ := nodeauth.Sign(hubBKey, nodeauth.HelloMessage(req.ClientNonce, ts))
				return &hubv1.StartNodeEnrollmentResponse{
					Enrollment:   "enr-b",
					Code:         "123456",
					Challenge:    nodeauth.RandomBytes(32),
					HubPublicKey: hubBSPKI,
					HubTimestamp: ts,
					HubSignature: sig,
				}, nil
			},
		}, http.NotFound)

		_, err := Join(t.Context(), layout, JoinOptions{
			HubURL:     srvB.URL,
			HTTPClient: srvB.Client(),
		})
		if err == nil {
			t.Fatal("Join allowed switching to a different Hub key without clearing entries.json")
		}
	})
}

func TestJitterRange(t *testing.T) {
	base := time.Second
	for range 100 {
		j := jitter(base)
		if j < 750*time.Millisecond || j > 1250*time.Millisecond {
			t.Fatalf("jitter(%v) = %v out of ±25%% bounds", base, j)
		}
	}
}

// A node that has only the hub.json of before several entries moves it over
// to entries.json when it starts: the hub is the root and the bootstrap entry.
func TestEntriesFromHubJSON(t *testing.T) {
	layout := Layout{Root: t.TempDir()}
	_, hubSPKI := newNodeKey(t)
	hub, err := json.Marshal(map[string]any{"origin": "https://hub.example", "hub_public_key": hubSPKI, "node_id": "box"})
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(layout.hubJSON(), hub, 0o600); err != nil {
		t.Fatal(err)
	}
	openNode(t, layout.Root, newAgentLog()).Close()

	got, err := readEntries(layout.Entries())
	if err != nil {
		t.Fatal(err)
	}
	want := Entries{Root: hubSPKI, Bootstrap: Bootstrap{Origin: "https://hub.example", PublicKey: hubSPKI, NodeID: "box"}}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("entries.json = %+v, want %+v", got, want)
	}
	if _, err := os.Stat(layout.hubJSON()); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("hub.json after the move: %v, want it gone", err)
	}
}

func TestServeAutoStartsReverseConnector(t *testing.T) {
	t.Setenv("SHELL", "/bin/false")
	t.Setenv("PATH", t.TempDir())
	t.Setenv("HOME", t.TempDir())

	_, hubSPKI := newNodeKey(t)
	connected := make(chan string, 1)
	srv := newFakeHub(t, &fakeEnrollServer{
		onStartConnect: func(req *hubv1.StartNodeConnectRequest) (*hubv1.StartNodeConnectResponse, error) {
			select {
			case connected <- req.NodeId:
			default:
			}
			return nil, connect.NewError(connect.CodeUnavailable, "testing")
		},
	}, http.NotFound)

	layout := Layout{Root: t.TempDir()}
	if _, _, err := nodeauth.LoadOrCreateKey(layout.Key()); err != nil {
		t.Fatal(err)
	}
	if err := saveEntries(layout.Entries(), Entries{
		Root:      hubSPKI,
		Bootstrap: Bootstrap{Origin: srv.URL, PublicKey: hubSPKI, NodeID: "auto-box"},
	}); err != nil {
		t.Fatal(err)
	}

	ctx, cancel := context.WithCancel(t.Context())
	served := make(chan error, 1)
	go func() { served <- Serve(ctx, layout) }()

	select {
	case got := <-connected:
		if got != "auto-box" {
			t.Errorf("StartNodeConnect node_id = %q, want auto-box", got)
		}
	case <-time.After(10 * time.Second):
		t.Fatal("Serve did not automatically start reverse connector when entries.json exists")
	}

	cancel()
	select {
	case err := <-served:
		if err != nil {
			t.Errorf("Serve returned %v", err)
		}
	case <-time.After(5 * time.Second):
		t.Error("Serve did not exit after cancel")
	}
}

// TestReverseConnectorKeepaliveDuringActiveReads verifies that the reverse
// WebSocket keepalive does not tear down a connection that is actively
// receiving bytes from the hub (even if WebSocket Pongs are starved behind a
// saturated downstream pipe), while still dropping a link that goes silent.
func TestReverseConnectorKeepaliveDuringActiveReads(t *testing.T) {
	hubKey, hubSPKI := newNodeKey(t)
	hubCert, err := nodeauth.SelfSignedCert(hubKey, "test-hub")
	if err != nil {
		t.Fatal(err)
	}
	nodeKey, nodeSPKI := newNodeKey(t)

	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()

	var attempts atomic.Int32
	connected := make(chan struct{}, 4)
	disconnected := make(chan struct{}, 4)
	stopStreaming := make(chan struct{})
	streamDone := make(chan struct{})

	srv := newFakeHub(t, &fakeEnrollServer{
		onStartConnect: func(req *hubv1.StartNodeConnectRequest) (*hubv1.StartNodeConnectResponse, error) {
			if attempts.Add(1) > 1 {
				cancel()
				return nil, connect.NewError(connect.CodeUnavailable, "done")
			}
			ch := nodeauth.RandomBytes(32)
			cid := "keepalive-conn"
			sig, _ := nodeauth.Sign(hubKey, nodeauth.ConnectHubMessage(cid, req.ClientNonce, ch))
			return &hubv1.StartNodeConnectResponse{
				ConnectId:    cid,
				Challenge:    ch,
				HubSignature: sig,
			}, nil
		},
	}, func(w http.ResponseWriter, r *http.Request) {
		ws, err := websocket.Accept(w, r, nil)
		if err != nil {
			return
		}
		defer ws.CloseNow()
		// Wrap ws without reading from it after the TLS handshake: coder/websocket
		// only replies to WebSocket Pings while a Reader is active, so any WS Ping
		// sent by the node will time out unless skipped due to active reads.
		raw := websocket.NetConn(r.Context(), ws, websocket.MessageBinary)
		tlsSrv := tls.Server(raw, nodeauth.ServerTLSConfig(hubCert, nodeSPKI))
		if err := tlsSrv.HandshakeContext(r.Context()); err != nil {
			return
		}
		defer tlsSrv.Close()

		// Send valid HTTP/2 preface + SETTINGS, then drip valid HTTP/2 PING frames
		// every 20ms so rawConn.Read keeps advancing on the node side.
		if _, err := io.WriteString(tlsSrv, http2.ClientPreface); err != nil {
			return
		}
		fr := http2.NewFramer(tlsSrv, http.NoBody)
		if err := fr.WriteSettings(); err != nil {
			return
		}
		ticker := time.NewTicker(20 * time.Millisecond)
		defer ticker.Stop()
	loop:
		for {
			select {
			case <-r.Context().Done():
				return
			case <-stopStreaming:
				break loop
			case <-ticker.C:
				if err := fr.WritePing(false, [8]byte{1, 2, 3, 4, 5, 6, 7, 8}); err != nil {
					return
				}
			}
		}
		close(streamDone)
		// Go completely silent without closing so the node must detect the dead link.
		<-r.Context().Done()
	})

	c := &ReverseConnector{
		Origin:       srv.URL,
		EntryKey:     hubSPKI,
		NodeID:       "n1",
		Key:          nodeKey,
		HTTPClient:   srv.Client(),
		PingInterval: 60 * time.Millisecond,
		PingTimeout:  40 * time.Millisecond,
		MinBackoff:   10 * time.Millisecond,
		MaxBackoff:   20 * time.Millisecond,
		OnState: func(st ConnectState, _ error) {
			switch st {
			case ConnectStateConnected:
				select {
				case connected <- struct{}{}:
				default:
				}
			case ConnectStateDisconnected:
				select {
				case disconnected <- struct{}{}:
				default:
				}
			}
		},
	}

	done := make(chan struct{})
	go func() {
		defer close(done)
		c.Run(ctx, http.NotFoundHandler())
	}()

	select {
	case <-connected:
	case <-time.After(5 * time.Second):
		t.Fatal("timed out waiting for reverse connection")
	}

	// Phase 1: Stay connected for >5x PingInterval while actively receiving bytes
	// even though the server never answers WebSocket Pings.
	select {
	case <-disconnected:
		t.Fatal("reverse connector dropped an actively receiving connection")
	case <-time.After(350 * time.Millisecond):
	}

	// Phase 2: Once the server goes silent, keepalive must detect and drop it.
	close(stopStreaming)
	<-streamDone
	select {
	case <-disconnected:
	case <-time.After(3 * time.Second):
		t.Fatal("reverse connector did not drop a silent connection")
	}

	cancel()
	<-done
}
