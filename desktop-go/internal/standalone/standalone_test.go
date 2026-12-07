package standalone

import (
	"context"
	"encoding/base64"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"runtime"
	"testing"
	"time"

	"connectrpc.com/connect/v2"
	"connectrpc.com/connect/v2/connecthttp"

	hubv1 "github.com/kheesu/tether/server/gen/tether/hub/v1"
	"github.com/kheesu/tether/server/gen/tether/hub/v1/hubv1connect"
	"github.com/kheesu/tether/server/hub"
	"github.com/kheesu/tether/server/node"

	"github.com/kheesu/tether/desktop-go/internal/store"
)

func newTestManager(t *testing.T) (*Manager, string) {
	t.Helper()
	dataDir := t.TempDir()
	resourceDir := t.TempDir()
	nodeName := "tether-node"
	if runtime.GOOS == "windows" {
		nodeName += ".exe"
	}
	// A placeholder file satisfies bundled binary discovery; the hub's local
	// node dialer runs asynchronously in the background and does not block Hub RPCs.
	if err := os.WriteFile(filepath.Join(resourceDir, nodeName), []byte("stub"), 0o600); err != nil {
		t.Fatal(err)
	}
	return New(dataDir, resourceDir), dataDir
}

func freePort(t *testing.T) uint16 {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	port := uint16(ln.Addr().(*net.TCPAddr).Port)
	_ = ln.Close()
	return port
}

func newHubClient(baseURL, token string) *connect.Client {
	transport := http.DefaultTransport
	if token != "" {
		transport = bearerTransport{base: transport, token: token}
	}
	return connect.NewClient(connecthttp.NewTransport(&http.Client{Transport: transport}, baseURL))
}

type bearerTransport struct {
	base  http.RoundTripper
	token string
}

func (t bearerTransport) RoundTrip(req *http.Request) (*http.Response, error) {
	clone := req.Clone(req.Context())
	clone.Header.Set("Authorization", "Bearer "+t.token)
	return t.base.RoundTrip(clone)
}

func TestStartResponds(t *testing.T) {
	m, _ := newTestManager(t)
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()

	preferred := freePort(t)
	port, err := m.Start(ctx, preferred, false)
	if err != nil {
		t.Fatalf("Start: %v", err)
	}
	t.Cleanup(m.Stop)

	st := m.Status(store.StandaloneConfig{Port: store.DefaultStandalonePort})
	if !st.Running || st.Port != port || !st.BundledAvailable {
		t.Fatalf("unexpected status: %+v", st)
	}
	if st.URL != fmt.Sprintf("http://127.0.0.1:%d", port) || st.WebURL != fmt.Sprintf("http://localhost:%d", port) {
		t.Fatalf("unexpected urls: %+v", st)
	}

	// Re-starting with matching (port, listenAll) is a no-op.
	samePort, err := m.Start(ctx, port, false)
	if err != nil || samePort != port {
		t.Fatalf("idempotent Start = (%d, %v), want (%d, nil)", samePort, err, port)
	}

	// HTTP root responds.
	resp, err := http.Get(st.URL + "/")
	if err != nil {
		t.Fatalf("GET /: %v", err)
	}
	_, _ = io.Copy(io.Discard, resp.Body)
	resp.Body.Close()
	if resp.StatusCode >= 500 {
		t.Fatalf("GET / status = %d", resp.StatusCode)
	}

	// Hub AuthService.Hello responds with a valid signed identity.
	nonce := []byte("0123456789abcdef")
	authClient := hubv1connect.NewAuthServiceClient(newHubClient(st.URL, ""))
	hello, err := authClient.Hello(ctx, &hubv1.HelloRequest{Nonce: nonce})
	if err != nil {
		t.Fatalf("Hello: %v", err)
	}
	msg := fmt.Sprintf("tether-hello-v1\n%s\n%d", base64.RawURLEncoding.EncodeToString(nonce), hello.Timestamp)
	if err := store.VerifyASN1DER(hello.PublicKey, []byte(msg), hello.Signature); err != nil {
		t.Fatalf("Hello signature verification failed: %v", err)
	}
}

func TestDeviceKeyPairing(t *testing.T) {
	m, dataDir := newTestManager(t)
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()

	port, err := m.Start(ctx, freePort(t), false)
	if err != nil {
		t.Fatalf("Start: %v", err)
	}
	t.Cleanup(m.Stop)

	baseURL := fmt.Sprintf("http://127.0.0.1:%d", port)
	key, err := store.LoadOrCreateDeviceKey(filepath.Join(dataDir, "device_key.pem"))
	if err != nil {
		t.Fatalf("LoadOrCreateDeviceKey: %v", err)
	}

	anon := hubv1connect.NewAuthServiceClient(newHubClient(baseURL, ""))
	start, err := anon.StartPairing(ctx, &hubv1.StartPairingRequest{
		Title: "Desktop Go Standalone Test",
		Credential: &hubv1.StartPairingRequest_DeviceKey{
			DeviceKey: key.PublicKeySPKIDER(),
		},
	})
	if err != nil {
		t.Fatalf("StartPairing: %v", err)
	}

	msg := fmt.Sprintf("tether-pair-v1\n%s\n%s", start.Pairing, base64.RawURLEncoding.EncodeToString(start.GetChallenge()))
	sig, err := key.SignASN1DER([]byte(msg))
	if err != nil {
		t.Fatalf("SignASN1DER: %v", err)
	}
	if _, err := anon.FinishPairing(ctx, &hubv1.FinishPairingRequest{
		Pairing: start.Pairing,
		Proof:   &hubv1.FinishPairingRequest_Signature{Signature: sig},
	}); err != nil {
		t.Fatalf("FinishPairing: %v", err)
	}

	if err := m.AutoApprove(ctx, start.Code); err != nil {
		t.Fatalf("AutoApprove: %v", err)
	}

	res, err := anon.AwaitPairing(ctx, &hubv1.AwaitPairingRequest{Pairing: start.Pairing})
	if err != nil {
		t.Fatalf("AwaitPairing: %v", err)
	}
	if res.GetState() != hubv1.PairingState_PAIRING_STATE_APPROVED || res.GetSignIn().GetToken() == "" {
		t.Fatalf("unexpected AwaitPairing response: %+v", res)
	}

	authed := hubv1connect.NewAuthServiceClient(newHubClient(baseURL, res.SignIn.Token))
	me, err := authed.Me(ctx, &hubv1.MeRequest{})
	if err != nil {
		t.Fatalf("Me with paired token: %v", err)
	}
	if me.GetDevice().GetName() != res.SignIn.Device.Name {
		t.Fatalf("Me device = %q, want %q", me.GetDevice().GetName(), res.SignIn.Device.Name)
	}
}

func TestStopReleasesPortAndLock(t *testing.T) {
	m, _ := newTestManager(t)
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()

	port, err := m.Start(ctx, freePort(t), false)
	if err != nil {
		t.Fatalf("Start: %v", err)
	}
	t.Cleanup(m.Stop)

	// While running, both the port and the hub data directory lock are held.
	if ln, err := net.Listen("tcp", fmt.Sprintf("127.0.0.1:%d", port)); err == nil {
		_ = ln.Close()
		t.Fatalf("port %d should be bound while standalone is running", port)
	}
	if h2, err := hub.New(ctx, hub.Config{DataDir: m.hubDataDir(), NoLocalNode: true}); err == nil {
		_ = h2.Close()
		t.Fatal("hub data-dir lock should be held while standalone is running")
	}

	m.Stop()

	if st := m.Status(store.StandaloneConfig{Port: port}); st.Running {
		t.Fatal("status still running after Stop")
	}

	// Port must be released immediately after Stop returns.
	ln, err := net.Listen("tcp", fmt.Sprintf("127.0.0.1:%d", port))
	if err != nil {
		t.Fatalf("port %d still busy after Stop: %v", port, err)
	}
	_ = ln.Close()

	// Data-dir lock must be released so a new Hub can open the same directory.
	h2, err := hub.New(ctx, hub.Config{DataDir: m.hubDataDir(), NoLocalNode: true})
	if err != nil {
		t.Fatalf("hub data-dir lock still held after Stop: %v", err)
	}
	_ = h2.Close()

	// StopNode is a clean no-op when no local node daemon is running.
	if err := m.StopNode(ctx); err != nil {
		t.Fatalf("StopNode when idle: %v", err)
	}
}

func TestStageNodeBin(t *testing.T) {
	srcDir := t.TempDir()
	nodeDir := t.TempDir()
	binName := "tether-node"
	if runtime.GOOS == "windows" {
		binName += ".exe"
	}
	src := filepath.Join(srcDir, binName)
	v1 := []byte("node-binary-v1")
	if err := os.WriteFile(src, v1, 0o600); err != nil {
		t.Fatal(err)
	}
	wantBuild1, err := fileBuildID(src)
	if err != nil {
		t.Fatal(err)
	}

	dst1, err := stageNodeBin(src, nodeDir)
	if err != nil {
		t.Fatalf("first stageNodeBin: %v", err)
	}
	wantPath1 := node.Layout{Root: nodeDir}.BuildBin(wantBuild1)
	if dst1 != wantPath1 {
		t.Fatalf("dst = %q, want %q", dst1, wantPath1)
	}
	gotBytes, err := os.ReadFile(dst1)
	if err != nil || string(gotBytes) != string(v1) {
		t.Fatalf("staged content = %q (%v), want %q", gotBytes, err, v1)
	}
	if runtime.GOOS != "windows" {
		info, err := os.Stat(dst1)
		if err != nil {
			t.Fatal(err)
		}
		if info.Mode().Perm()&0o100 == 0 {
			t.Fatalf("staged binary mode = %o, want owner executable", info.Mode().Perm())
		}
	}

	// Second call for the same build reuses the existing file without rewriting it.
	past := time.Now().Add(-10 * time.Minute).Truncate(time.Second)
	if err := os.Chtimes(dst1, past, past); err != nil {
		t.Fatal(err)
	}
	dst1Again, err := stageNodeBin(src, nodeDir)
	if err != nil {
		t.Fatalf("second stageNodeBin: %v", err)
	}
	if dst1Again != dst1 {
		t.Fatalf("reused dst = %q, want %q", dst1Again, dst1)
	}
	info, err := os.Stat(dst1)
	if err != nil {
		t.Fatal(err)
	}
	if !info.ModTime().Equal(past) {
		t.Fatalf("reused binary was rewritten: mtime = %v, want %v", info.ModTime(), past)
	}

	// A different binary content stages under a new build directory without removing the first.
	v2 := []byte("node-binary-v2")
	if err := os.WriteFile(src, v2, 0o600); err != nil {
		t.Fatal(err)
	}
	dst2, err := stageNodeBin(src, nodeDir)
	if err != nil {
		t.Fatalf("v2 stageNodeBin: %v", err)
	}
	if dst2 == dst1 {
		t.Fatalf("v2 reused v1 path %q", dst2)
	}
	if !isFile(dst1) || !isFile(dst2) {
		t.Fatalf("expected both %q and %q to exist", dst1, dst2)
	}
}
