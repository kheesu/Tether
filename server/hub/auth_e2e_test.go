package hub_test

import (
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/sha256"
	"crypto/x509"
	"encoding/base64"
	"encoding/hex"
	"fmt"
	"io"
	"net"
	"net/http"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"connectrpc.com/connect/v2"
	"connectrpc.com/connect/v2/connecthttp"

	hubv1 "github.com/kheesu/tether/server/gen/tether/hub/v1"
	"github.com/kheesu/tether/server/gen/tether/hub/v1/hubv1connect"
	"github.com/kheesu/tether/server/hub"
)

// TestDeviceAuth walks a device key through what the Android app does:
// verify the hub, pair with the owner's approval from the command line, sign
// in again later, and get cut off when the owner revokes it.
func TestDeviceAuth(t *testing.T) {
	bin := tools(t)
	build(t, filepath.Join(bin, "tether-hub"), "../cmd/tether-hub")
	th := startHub(t, bin, hub.Config{})
	ctx := th.ctx
	anon := hubv1connect.NewAuthServiceClient(client(th.url, ""))

	t.Run("hello proves the hub key", func(t *testing.T) {
		nonce := []byte("0123456789abcdef")
		res, err := anon.Hello(ctx, &hubv1.HelloRequest{Nonce: nonce})
		if err != nil {
			t.Fatal(err)
		}
		pub, err := x509.ParsePKIXPublicKey(res.PublicKey)
		if err != nil {
			t.Fatal(err)
		}
		msg := fmt.Sprintf("tether-hello-v1\n%s\n%d", b64(nonce), res.Timestamp)
		digest := sha256.Sum256([]byte(msg))
		if !ecdsa.VerifyASN1(pub.(*ecdsa.PublicKey), digest[:], res.Signature) {
			t.Error("hello signature does not verify")
		}
		sum := sha256.Sum256(res.PublicKey)
		if res.InstanceId != hex.EncodeToString(sum[:])[:16] {
			t.Errorf("instance id %s", res.InstanceId)
		}
	})

	t.Run("signed out requests are refused", func(t *testing.T) {
		_, err := hubv1connect.NewNodeServiceClient(client(th.url, "")).ListNodes(ctx, &hubv1.ListNodesRequest{})
		if connect.CodeOf(err) != connect.CodeUnauthenticated {
			t.Errorf("ListNodes without a token: %v", err)
		}
		if status := post(t, th.url+"/nodes/"+th.local+"/tether.node.v1.AgentService/ListAgents", ""); status != http.StatusUnauthorized {
			t.Errorf("node API without a token: %d", status)
		}
		if status := post(t, th.url+"/tether.hub.v1.NodeService/ListNodes", "tether_session=forged"); status != http.StatusUnauthorized {
			t.Errorf("forged cookie: %d", status)
		}
	})

	t.Run("a wrong proof is refused and an unproven pairing cannot be approved", func(t *testing.T) {
		key := newKey(t)
		start := startPairing(t, ctx, anon, key, "impostor")
		if _, err := th.admin.DecidePairing(ctx, &hubv1.DecidePairingRequest{Pairing: start.Code, Approve: true}); connect.CodeOf(err) != connect.CodeFailedPrecondition {
			t.Errorf("approving an unproven pairing: %v", err)
		}
		_, err := anon.FinishPairing(ctx, &hubv1.FinishPairingRequest{
			Pairing: start.Pairing,
			Proof:   &hubv1.FinishPairingRequest_Signature{Signature: sign(t, newKey(t), "tether-pair-v1\n"+start.Pairing+"\n"+b64(start.GetChallenge()))},
		})
		if connect.CodeOf(err) != connect.CodePermissionDenied {
			t.Errorf("signature by another key: %v", err)
		}
		if _, err := th.admin.DecidePairing(ctx, &hubv1.DecidePairingRequest{Pairing: start.Code}); err != nil {
			t.Fatal(err)
		}
		res, err := anon.AwaitPairing(ctx, &hubv1.AwaitPairingRequest{Pairing: start.Pairing})
		if err != nil || res.State != hubv1.PairingState_PAIRING_STATE_DENIED || res.SignIn != nil {
			t.Errorf("denied pairing: %v %v", res, err)
		}
	})

	t.Run("an approval the device never collects leaves no device", func(t *testing.T) {
		key := newKey(t)
		start := startPairing(t, ctx, anon, key, "abandoned")
		finishPairing(t, ctx, anon, key, start)
		if _, err := th.admin.DecidePairing(ctx, &hubv1.DecidePairingRequest{Pairing: start.Code, Approve: true}); err != nil {
			t.Fatal(err)
		}
		list, err := th.admin.ListDevices(ctx, &hubv1.ListDevicesRequest{})
		if err != nil {
			t.Fatal(err)
		}
		for _, d := range list.Devices {
			if d.Title == "abandoned" {
				t.Errorf("device %s joined before collecting its sign-in", d.Name)
			}
		}
	})

	key := newKey(t)
	var phone *hubv1.Device
	t.Run("the owner approves from the command line while the device waits", func(t *testing.T) {
		start := startPairing(t, ctx, anon, key, "Pixel")
		finishPairing(t, ctx, anon, key, start)
		awaited := make(chan *hubv1.AwaitPairingResponse)
		go func() {
			res, err := anon.AwaitPairing(ctx, &hubv1.AwaitPairingRequest{Pairing: start.Pairing})
			if err != nil {
				t.Error(err)
			}
			awaited <- res
		}()
		listed := tether(t, bin, "pairings", "--data", th.dataDir)
		if !strings.Contains(listed, start.Code) || !strings.Contains(listed, "Pixel") {
			t.Errorf("tether-hub pairings:\n%s", listed)
		}
		tether(t, bin, "approve", "--data", th.dataDir, start.Code)
		res := <-awaited
		if res.GetState() != hubv1.PairingState_PAIRING_STATE_APPROVED || res.GetSignIn().GetToken() == "" {
			t.Fatalf("approved pairing: %v", res)
		}
		phone = res.SignIn.Device
		if !hasDevice(t, th, phone.Name) {
			t.Errorf("the roster does not list %s", phone.Name)
		}
		again, err := anon.AwaitPairing(ctx, &hubv1.AwaitPairingRequest{Pairing: start.Pairing})
		if err != nil || again.SignIn != nil {
			t.Errorf("a pairing signs in once: %v %v", again, err)
		}
	})
	if phone == nil {
		t.FailNow()
	}

	var token string
	t.Run("the device key signs in again and the browser keeps a cookie", func(t *testing.T) {
		start, err := anon.StartLogin(ctx, &hubv1.StartLoginRequest{Credential: &hubv1.StartLoginRequest_Device{Device: phone.Name}})
		if err != nil {
			t.Fatal(err)
		}
		callCtx, call := connect.NewClientContext(ctx)
		res, err := anon.FinishLogin(callCtx, &hubv1.FinishLoginRequest{
			Login: start.Login,
			Proof: &hubv1.FinishLoginRequest_Signature{Signature: sign(t, key, "tether-login-v1\n"+start.Login+"\n"+b64(start.GetChallenge()))},
		})
		if err != nil {
			t.Fatal(err)
		}
		token = res.SignIn.Token
		cookie := call.ResponseHeader().Get("Set-Cookie")
		if !strings.Contains(cookie, "tether_session="+token) || !strings.Contains(cookie, "HttpOnly") || !strings.Contains(cookie, "SameSite=Strict") {
			t.Errorf("Set-Cookie: %s", cookie)
		}
		if status := post(t, th.url+"/tether.hub.v1.NodeService/ListNodes", "tether_session="+token); status != http.StatusOK {
			t.Errorf("ListNodes with the cookie: %d", status)
		}
		me, err := hubv1connect.NewAuthServiceClient(client(th.url, token)).Me(ctx, &hubv1.MeRequest{})
		if err != nil || me.Device.Name != phone.Name {
			t.Errorf("Me: %v %v", me, err)
		}
		// A challenge is good for one try.
		_, err = anon.FinishLogin(ctx, &hubv1.FinishLoginRequest{
			Login: start.Login,
			Proof: &hubv1.FinishLoginRequest_Signature{Signature: sign(t, key, "tether-login-v1\n"+start.Login+"\n"+b64(start.GetChallenge()))},
		})
		if connect.CodeOf(err) != connect.CodeNotFound {
			t.Errorf("replayed login: %v", err)
		}
	})

	t.Run("revoking the device ends its stream and its tokens", func(t *testing.T) {
		streamCtx, cancel := context.WithCancel(ctx)
		defer cancel()
		stream, err := hubv1connect.NewEventServiceClient(client(th.url, token)).Watch(streamCtx, &hubv1.WatchRequest{})
		if err != nil {
			t.Fatal(err)
		}
		if _, err := stream.Receive(); err != nil {
			t.Fatal(err)
		}
		ended := make(chan error, 1)
		go func() {
			for {
				if _, err := stream.Receive(); err != nil {
					ended <- err
					return
				}
			}
		}()
		devices := tether(t, bin, "devices", "--data", th.dataDir)
		if !strings.Contains(devices, "Pixel") || !strings.Contains(devices, "test runner") {
			t.Errorf("tether-hub devices:\n%s", devices)
		}
		tether(t, bin, "revoke", "--data", th.dataDir, strings.TrimPrefix(phone.Name, "devices/"))
		select {
		case <-ended:
		case <-time.After(5 * time.Second):
			t.Fatal("the revoked device's stream is still open")
		}
		_, err = hubv1connect.NewNodeServiceClient(client(th.url, token)).ListNodes(ctx, &hubv1.ListNodesRequest{})
		if connect.CodeOf(err) != connect.CodeUnauthenticated {
			t.Errorf("revoked token: %v", err)
		}
		_, err = anon.StartLogin(ctx, &hubv1.StartLoginRequest{Credential: &hubv1.StartLoginRequest_Device{Device: phone.Name}})
		if connect.CodeOf(err) != connect.CodeNotFound {
			t.Errorf("login of a revoked device: %v", err)
		}
		if hasDevice(t, th, phone.Name) {
			t.Errorf("the roster still lists %s", phone.Name)
		}
	})

	t.Run("logout ends the token", func(t *testing.T) {
		_, signIn := pairDevice(t, th, "laptop")
		api := hubv1connect.NewAuthServiceClient(client(th.url, signIn.Token))
		if _, err := api.Logout(ctx, &hubv1.LogoutRequest{}); err != nil {
			t.Fatal(err)
		}
		if _, err := api.Me(ctx, &hubv1.MeRequest{}); connect.CodeOf(err) != connect.CodeUnauthenticated {
			t.Errorf("Me after logout: %v", err)
		}
	})
}

func TestBootstrapPairing(t *testing.T) {
	th := runHub(t, hub.Config{DataDir: t.TempDir(), NoLocalNode: true})
	ctx := th.ctx
	anon := hubv1connect.NewAuthServiceClient(client(th.url, ""))

	startWithBootstrap := func(key *ecdsa.PrivateKey, title, token string) *hubv1.StartPairingResponse {
		t.Helper()
		spki, err := x509.MarshalPKIXPublicKey(&key.PublicKey)
		if err != nil {
			t.Fatal(err)
		}
		res, err := anon.StartPairing(ctx, &hubv1.StartPairingRequest{
			Title:      title,
			Credential: &hubv1.StartPairingRequest_DeviceKey{DeviceKey: spki},
			Bootstrap:  token,
		})
		if err != nil {
			t.Fatal(err)
		}
		return res
	}

	// CreateBootstrap over admin socket succeeds with 0 devices; calling again replaces the first token.
	first, err := th.admin.CreateBootstrap(ctx, &hubv1.CreateBootstrapRequest{})
	if err != nil {
		t.Fatal(err)
	}
	if first.Token == "" || first.Url != "" {
		t.Fatalf("unexpected bootstrap without origin: %+v", first)
	}
	boot, err := th.admin.CreateBootstrap(ctx, &hubv1.CreateBootstrapRequest{})
	if err != nil {
		t.Fatal(err)
	}
	if boot.Token == "" || boot.Token == first.Token {
		t.Fatalf("expected replaced token, got %q", boot.Token)
	}

	// Wrong or replaced token falls back to normal pairing (stays pending after proof).
	for _, tc := range []struct {
		name  string
		token string
	}{
		{"wrong", "not-a-valid-token"},
		{"replaced", first.Token},
	} {
		t.Run(tc.name+" token falls back to normal pairing", func(t *testing.T) {
			key := newKey(t)
			start := startWithBootstrap(key, tc.name, tc.token)
			finishPairing(t, ctx, anon, key, start)
			list, err := th.admin.ListPairings(ctx, &hubv1.ListPairingsRequest{})
			if err != nil {
				t.Fatal(err)
			}
			if !slices.ContainsFunc(list.Pairings, func(p *hubv1.Pairing) bool { return p.Pairing == start.Pairing && p.Proven }) {
				t.Fatalf("expected %s pairing to remain pending for approval", tc.name)
			}
			// Deny to keep pending queue clean.
			if _, err := th.admin.DecidePairing(ctx, &hubv1.DecidePairingRequest{Pairing: start.Pairing}); err != nil {
				t.Fatal(err)
			}
		})
	}

	// Valid token auto-approves once proof checks and spends the token.
	key := newKey(t)
	start := startWithBootstrap(key, "First Phone", boot.Token)
	finishPairing(t, ctx, anon, key, start)
	res, err := anon.AwaitPairing(ctx, &hubv1.AwaitPairingRequest{Pairing: start.Pairing})
	if err != nil || res.State != hubv1.PairingState_PAIRING_STATE_APPROVED || res.SignIn == nil {
		t.Fatalf("bootstrap pairing: state=%v signIn=%v err=%v", res.GetState(), res.GetSignIn(), err)
	}
	if !hasDevice(t, th, res.SignIn.Device.Name) {
		t.Fatalf("roster missing bootstrapped device %s", res.SignIn.Device.Name)
	}

	// Reusing the spent token falls back to normal pairing (no error).
	key2 := newKey(t)
	start2 := startWithBootstrap(key2, "Second Phone", boot.Token)
	finishPairing(t, ctx, anon, key2, start2)
	list, err := th.admin.ListPairings(ctx, &hubv1.ListPairingsRequest{})
	if err != nil {
		t.Fatal(err)
	}
	if !slices.ContainsFunc(list.Pairings, func(p *hubv1.Pairing) bool { return p.Pairing == start2.Pairing }) {
		t.Fatalf("spent bootstrap token should fall back to pending pairing")
	}

	// With a paired device present, CreateBootstrap returns FAILED_PRECONDITION.
	if _, err := th.admin.CreateBootstrap(ctx, &hubv1.CreateBootstrapRequest{}); connect.CodeOf(err) != connect.CodeFailedPrecondition {
		t.Errorf("CreateBootstrap with paired device: got %v, want FAILED_PRECONDITION", err)
	}

	// Public HTTP DeviceService refuses CreateBootstrap even for a signed-in device.
	pubDevices := hubv1connect.NewDeviceServiceClient(client(th.url, res.SignIn.Token))
	if _, err := pubDevices.CreateBootstrap(ctx, &hubv1.CreateBootstrapRequest{}); connect.CodeOf(err) != connect.CodePermissionDenied {
		t.Errorf("public CreateBootstrap: got %v, want PERMISSION_DENIED", err)
	}
}

// hasDevice reports whether the hub's devices, which its roster lists, include
// the device name.
func hasDevice(t *testing.T, th *testHub, name string) bool {
	t.Helper()
	list, err := th.admin.ListDevices(th.ctx, &hubv1.ListDevicesRequest{})
	if err != nil {
		t.Fatal(err)
	}
	return slices.ContainsFunc(list.Devices, func(d *hubv1.Device) bool { return d.Name == name })
}

// pairDevice pairs a new device key with the owner's approval.
func pairDevice(t *testing.T, th *testHub, title string) (*ecdsa.PrivateKey, *hubv1.SignIn) {
	t.Helper()
	anon := hubv1connect.NewAuthServiceClient(client(th.url, ""))
	key := newKey(t)
	start := startPairing(t, th.ctx, anon, key, title)
	finishPairing(t, th.ctx, anon, key, start)
	if _, err := th.admin.DecidePairing(th.ctx, &hubv1.DecidePairingRequest{Pairing: start.Code, Approve: true}); err != nil {
		t.Fatalf("approve: %v", err)
	}
	res, err := anon.AwaitPairing(th.ctx, &hubv1.AwaitPairingRequest{Pairing: start.Pairing})
	if err != nil {
		t.Fatalf("await: %v", err)
	}
	if res.State != hubv1.PairingState_PAIRING_STATE_APPROVED {
		t.Fatalf("pairing %v", res)
	}
	return key, res.SignIn
}

func startPairing(t *testing.T, ctx context.Context, api hubv1connect.AuthServiceClient, key *ecdsa.PrivateKey, title string) *hubv1.StartPairingResponse {
	t.Helper()
	spki, err := x509.MarshalPKIXPublicKey(&key.PublicKey)
	if err != nil {
		t.Fatal(err)
	}
	start, err := api.StartPairing(ctx, &hubv1.StartPairingRequest{Title: title, Credential: &hubv1.StartPairingRequest_DeviceKey{DeviceKey: spki}})
	if err != nil {
		t.Fatal(err)
	}
	return start
}

func finishPairing(t *testing.T, ctx context.Context, api hubv1connect.AuthServiceClient, key *ecdsa.PrivateKey, start *hubv1.StartPairingResponse) {
	t.Helper()
	_, err := api.FinishPairing(ctx, &hubv1.FinishPairingRequest{
		Pairing: start.Pairing,
		Proof:   &hubv1.FinishPairingRequest_Signature{Signature: sign(t, key, "tether-pair-v1\n"+start.Pairing+"\n"+b64(start.GetChallenge()))},
	})
	if err != nil {
		t.Fatal(err)
	}
}

// adminClient reaches DeviceService on the hub's admin socket.
func adminClient(socket string) hubv1connect.DeviceServiceClient {
	httpClient := &http.Client{Transport: &http.Transport{
		DialContext: func(ctx context.Context, _, _ string) (net.Conn, error) {
			return new(net.Dialer).DialContext(ctx, "unix", socket)
		},
	}}
	return hubv1connect.NewDeviceServiceClient(connect.NewClient(connecthttp.NewTransport(httpClient, "http://hub")))
}

// tether runs an owner's command and returns its output.
func tether(t *testing.T, bin string, args ...string) string {
	t.Helper()
	out, err := exec.Command(filepath.Join(bin, "tether-hub"), args...).CombinedOutput()
	if err != nil {
		t.Fatalf("tether-hub %s: %v\n%s", strings.Join(args, " "), err, out)
	}
	return string(out)
}

// post makes a bare Connect JSON call with an optional cookie and returns
// the status.
func post(t *testing.T, url, cookie string) int {
	t.Helper()
	req, err := http.NewRequest(http.MethodPost, url, strings.NewReader("{}"))
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set("Content-Type", "application/json")
	if cookie != "" {
		req.Header.Set("Cookie", cookie)
	}
	res, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	io.Copy(io.Discard, res.Body)
	res.Body.Close()
	return res.StatusCode
}

func newKey(t *testing.T) *ecdsa.PrivateKey {
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	return key
}

func sign(t *testing.T, key *ecdsa.PrivateKey, msg string) []byte {
	digest := sha256.Sum256([]byte(msg))
	sig, err := ecdsa.SignASN1(rand.Reader, key, digest[:])
	if err != nil {
		t.Fatal(err)
	}
	return sig
}

func b64(b []byte) string { return base64.RawURLEncoding.EncodeToString(b) }
