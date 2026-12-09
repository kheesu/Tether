package nodes

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"io"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"connectrpc.com/connect/v2"
	"connectrpc.com/connect/v2/connecthttp"
	"golang.org/x/net/http2"

	hubv1 "github.com/kheesu/tether/server/gen/tether/hub/v1"
	nodev1 "github.com/kheesu/tether/server/gen/tether/node/v1"
	"github.com/kheesu/tether/server/gen/tether/node/v1/nodev1connect"
)

type stubNodeSystem struct {
	nodev1connect.UnimplementedSystemServiceHandler
	build         string
	version       string
	os            string
	arch          string
	busy          bool
	shutdownCalls atomic.Int32
	activeBridges atomic.Int32
	maxBridges    atomic.Int32
	bridgeStarted chan struct{}
}

func (s *stubNodeSystem) GetInfo(context.Context, *nodev1.GetInfoRequest) (*nodev1.GetInfoResponse, error) {
	ver := s.version
	if ver == "" {
		ver = "0.5.3"
	}
	return &nodev1.GetInfoResponse{
		Info: &nodev1.NodeInfo{
			Build:    s.build,
			Os:       s.os,
			Arch:     s.arch,
			Hostname: "rev-box",
			User:     "alice",
			Version:  ver,
		},
	}, nil
}

func (s *stubNodeSystem) Shutdown(context.Context, *nodev1.ShutdownRequest) (*nodev1.ShutdownResponse, error) {
	s.shutdownCalls.Add(1)
	return &nodev1.ShutdownResponse{}, nil
}

func (s *stubNodeSystem) OpenControlBridge(ctx context.Context, stream nodev1connect.SystemServiceOpenControlBridgeServerStream) error {
	cur := s.activeBridges.Add(1)
	for {
		prev := s.maxBridges.Load()
		if cur <= prev || s.maxBridges.CompareAndSwap(prev, cur) {
			break
		}
	}
	defer s.activeBridges.Add(-1)
	if _, err := stream.Receive(); err != nil {
		return err
	}
	if s.bridgeStarted != nil {
		select {
		case s.bridgeStarted <- struct{}{}:
		default:
		}
	}
	<-ctx.Done()
	return ctx.Err()
}

type closeTrackConn struct {
	net.Conn
	once   sync.Once
	closed chan struct{}
}

func newCloseTrackConn(c net.Conn) *closeTrackConn {
	return &closeTrackConn{Conn: c, closed: make(chan struct{})}
}

func (c *closeTrackConn) Close() error {
	var err error
	c.once.Do(func() {
		err = c.Conn.Close()
		close(c.closed)
	})
	return err
}

type stubNodeSessions struct {
	nodev1connect.UnimplementedSessionServiceHandler
	busy bool
}

func (s stubNodeSessions) ListSessions(context.Context, *nodev1.ListSessionsRequest) (*nodev1.ListSessionsResponse, error) {
	if !s.busy {
		return &nodev1.ListSessionsResponse{}, nil
	}
	return &nodev1.ListSessionsResponse{
		Sessions: []*nodev1.Session{{State: nodev1.SessionState_SESSION_STATE_RUNNING}},
	}, nil
}

func startStubH2Server(t *testing.T, sys *stubNodeSystem) (hubSide *closeTrackConn) {
	t.Helper()
	server := connect.NewServer()
	nodev1connect.RegisterSystemServiceHandler(server, sys)
	nodev1connect.RegisterSessionServiceHandler(server, stubNodeSessions{busy: sys.busy})
	nodev1connect.RegisterEventServiceHandler(server, fakeEvents{})
	mux := http.NewServeMux()
	connecthttp.Mount(mux, server)

	hubEnd, nodeEnd := net.Pipe()
	tc := newCloseTrackConn(hubEnd)
	ctx, cancel := context.WithCancel(t.Context())
	t.Cleanup(func() {
		cancel()
		tc.Close()
		nodeEnd.Close()
	})
	go (&http2.Server{}).ServeConn(nodeEnd, &http2.ServeConnOpts{
		Context:    ctx,
		Handler:    mux,
		BaseConfig: &http.Server{},
	})
	return tc
}

func TestReverseDialerStartsOfflineAndNeverSpinsConnecting(t *testing.T) {
	var mu sync.Mutex
	var states []hubv1.NodeState
	r := NewRegistry(func(ev *hubv1.Event) {
		if nc := ev.GetNode(); nc != nil {
			mu.Lock()
			states = append(states, nc.Node.State)
			mu.Unlock()
		}
	}, nil)
	t.Cleanup(r.Close)

	rev := NewReverseDialer(nil)
	node := r.AddWithMeta(t.Context(), "home-pc", "Home PC", rev, NodeMeta{KeyFingerprint: "sha256:abcdef0123456789"})
	if node.State != hubv1.NodeState_NODE_STATE_OFFLINE {
		t.Fatalf("initial state = %v, want OFFLINE", node.State)
	}
	if node.Kind != hubv1.NodeKind_NODE_KIND_REVERSE {
		t.Fatalf("kind = %v, want REVERSE", node.Kind)
	}
	if node.KeyFingerprint != "sha256:abcdef0123456789" {
		t.Fatalf("key_fingerprint = %q", node.KeyFingerprint)
	}
	if node.Transport != "reverse" {
		t.Fatalf("transport = %q, want reverse", node.Transport)
	}

	// Give Node.run time to enter Dial; it must remain OFFLINE and never emit CONNECTING.
	time.Sleep(80 * time.Millisecond)
	mu.Lock()
	defer mu.Unlock()
	for _, st := range states {
		if st == hubv1.NodeState_NODE_STATE_CONNECTING {
			t.Fatalf("reverse node unexpectedly transitioned to CONNECTING before any inbound connection: %v", states)
		}
	}
}

func TestReverseDialerReplacementAndRemove(t *testing.T) {
	var seenCount atomic.Int32
	r := NewRegistry(func(*hubv1.Event) {}, nil)
	t.Cleanup(r.Close)

	rev := NewReverseDialer(func(goos, goarch string) (string, string, string, bool) {
		if goos == "linux" && goarch == "amd64" {
			return "hubbuild1234", "0.5.4", "", false
		}
		return "", "", "", false
	})
	r.AddWithMeta(t.Context(), "rev1", "Rev 1", rev, NodeMeta{
		KeyFingerprint: "sha256:1122334455667788",
		OnSeen:         func(time.Time) { seenCount.Add(1) },
	})

	sys1 := &stubNodeSystem{build: "oldbuild9999", os: "linux", arch: "amd64", busy: true, bridgeStarted: make(chan struct{}, 4)}
	conn1 := startStubH2Server(t, sys1)
	if err := r.AcceptReverse("rev1", conn1); err != nil {
		t.Fatalf("AcceptReverse #1: %v", err)
	}

	n := r.nodes["rev1"]
	waitUntil(t, "online #1", n.online)

	// Build mismatch must NOT call Shutdown on a reverse node, and must name the build it should run.
	got := n.proto()
	if sys1.shutdownCalls.Load() != 0 {
		t.Fatalf("reverse node Shutdown called %d times, want 0", sys1.shutdownCalls.Load())
	}
	if got.PendingBuild != "hubbuild1234" {
		t.Fatalf("pending build = %q, want hubbuild1234", got.PendingBuild)
	}
	if got.LastSeenTime == nil {
		t.Fatal("last_seen_time is nil after coming online")
	}
	if seenCount.Load() == 0 {
		t.Fatal("OnSeen callback not called")
	}

	// Hand in a replacement connection: old connection must close cleanly and the new one takes over.
	sys2 := &stubNodeSystem{build: "hubbuild1234", os: "linux", arch: "amd64", bridgeStarted: make(chan struct{}, 4)}
	conn2 := startStubH2Server(t, sys2)
	if err := r.AcceptReverse("rev1", conn2); err != nil {
		t.Fatalf("AcceptReverse #2: %v", err)
	}

	select {
	case <-conn1.closed:
	case <-time.After(3 * time.Second):
		t.Fatal("old connection was not closed when replacement arrived")
	}
	waitUntil(t, "online #2 with matching build", func() bool {
		p := n.proto()
		return p.State == hubv1.NodeState_NODE_STATE_ONLINE && p.Info != nil && p.Info.Build == "hubbuild1234"
	})
	if p := n.proto(); p.Phase != "" {
		t.Fatalf("phase = %q after matching build, want empty", p.Phase)
	}

	// A reverse node running a newer release version must NOT report PendingBuild.
	sysNewer := &stubNodeSystem{build: "newerbuild00", version: "0.6.0", os: "linux", arch: "amd64", bridgeStarted: make(chan struct{}, 4)}
	connNewer := startStubH2Server(t, sysNewer)
	if err := r.AcceptReverse("rev1", connNewer); err != nil {
		t.Fatalf("AcceptReverse #3: %v", err)
	}
	waitUntil(t, "online #3 with newer release", func() bool {
		p := n.proto()
		return p.State == hubv1.NodeState_NODE_STATE_ONLINE && p.Info != nil && p.Info.Build == "newerbuild00"
	})
	if p := n.proto(); p.PendingBuild != "" {
		t.Fatalf("pending build = %q for newer release node, want empty", p.PendingBuild)
	}

	// Remove closes the active connection and rejects subsequent accepts.
	if err := r.Remove("rev1"); err != nil {
		t.Fatalf("Remove: %v", err)
	}
	select {
	case <-connNewer.closed:
	case <-time.After(3 * time.Second):
		t.Fatal("active connection was not closed on Remove")
	}
	conn3 := startStubH2Server(t, sys2)
	if err := r.AcceptReverse("rev1", conn3); err == nil {
		t.Fatal("AcceptReverse succeeded after Remove")
	}
}

type stubInstallSystem struct {
	stubNodeSystem
	mu      sync.Mutex
	gotData []byte
	gotMeta *nodev1.InstallBuildStart
	chunks  int
	done    chan struct{}
}

func (s *stubInstallSystem) InstallBuild(_ context.Context, stream nodev1connect.SystemServiceInstallBuildServerStream) (*nodev1.InstallBuildResponse, error) {
	first, err := stream.Receive()
	if err != nil {
		return nil, err
	}
	var buf bytes.Buffer
	chunks := 0
	for {
		msg, err := stream.Receive()
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			return nil, err
		}
		chunks++
		buf.Write(msg.GetChunk())
	}
	s.mu.Lock()
	s.gotMeta = first.GetStart()
	s.gotData = buf.Bytes()
	s.chunks = chunks
	s.mu.Unlock()
	close(s.done)
	return &nodev1.InstallBuildResponse{}, nil
}

func TestReverseInstallBuildUsesGzipAndChunks(t *testing.T) {
	payload := bytes.Repeat([]byte("tether-node-binary-payload-"), 25000) // ~675 KiB (> 2 chunks)
	binPath := filepath.Join(t.TempDir(), "tether-node")
	if err := os.WriteFile(binPath, payload, 0o755); err != nil {
		t.Fatal(err)
	}
	sum := sha256.Sum256(payload)
	wantBuild := hex.EncodeToString(sum[:])[:12]

	sys := &stubInstallSystem{
		stubNodeSystem: stubNodeSystem{build: "oldbuild0000", version: "0.5.3", os: "linux", arch: "amd64"},
		done:           make(chan struct{}),
	}

	var gotEncoding atomic.Value
	server := connect.NewServer()
	nodev1connect.RegisterSystemServiceHandler(server, sys)
	nodev1connect.RegisterSessionServiceHandler(server, stubNodeSessions{})
	nodev1connect.RegisterEventServiceHandler(server, fakeEvents{})
	mux := http.NewServeMux()
	connecthttp.Mount(mux, server, connecthttp.WithCompressMinBytes(1<<10))
	wrapped := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == nodev1connect.SystemServiceInstallBuildProcedure {
			gotEncoding.Store(r.Header.Get("Connect-Content-Encoding"))
		}
		mux.ServeHTTP(w, r)
	})

	hubEnd, nodeEnd := net.Pipe()
	tc := newCloseTrackConn(hubEnd)
	ctx, cancel := context.WithCancel(t.Context())
	t.Cleanup(func() {
		cancel()
		tc.Close()
		nodeEnd.Close()
	})
	go (&http2.Server{}).ServeConn(nodeEnd, &http2.ServeConnOpts{
		Context:    ctx,
		Handler:    wrapped,
		BaseConfig: &http.Server{},
	})

	r := NewRegistry(func(*hubv1.Event) {}, nil)
	t.Cleanup(r.Close)
	rev := NewReverseDialer(func(goos, goarch string) (string, string, string, bool) {
		return wantBuild, "0.5.4", binPath, true
	})
	r.AddWithMeta(t.Context(), "rev-gz", "Rev Gzip", rev, NodeMeta{})
	if err := r.AcceptReverse("rev-gz", tc); err != nil {
		t.Fatalf("AcceptReverse: %v", err)
	}

	select {
	case <-sys.done:
	case <-time.After(10 * time.Second):
		t.Fatal("timed out waiting for InstallBuild")
	}

	if enc, _ := gotEncoding.Load().(string); enc != "gzip" {
		t.Fatalf("Connect-Content-Encoding = %q, want gzip", enc)
	}
	sys.mu.Lock()
	defer sys.mu.Unlock()
	if !bytes.Equal(sys.gotData, payload) {
		t.Fatalf("received %d bytes, want %d matching payload", len(sys.gotData), len(payload))
	}
	if sys.gotMeta.GetBuild() != wantBuild || sys.gotMeta.GetSize() != uint64(len(payload)) {
		t.Fatalf("start meta = %+v, want build=%s size=%d", sys.gotMeta, wantBuild, len(payload))
	}
	if sys.chunks < 3 {
		t.Fatalf("chunks = %d, want >= 3 with 256 KiB chunking", sys.chunks)
	}
}
