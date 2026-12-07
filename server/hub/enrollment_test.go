package hub

import (
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"encoding/base64"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"connectrpc.com/connect/v2"
	"connectrpc.com/connect/v2/connecthttp"
	"github.com/coder/websocket"

	hubv1 "github.com/kheesu/tether/server/gen/tether/hub/v1"
	"github.com/kheesu/tether/server/gen/tether/hub/v1/hubv1connect"
	"github.com/kheesu/tether/server/internal/nodeauth"
)

func newTestKey(t *testing.T) (*ecdsa.PrivateKey, []byte) {
	t.Helper()
	priv, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	spki, err := x509.MarshalPKIXPublicKey(&priv.PublicKey)
	if err != nil {
		t.Fatal(err)
	}
	return priv, spki
}

func signMsg(t *testing.T, priv *ecdsa.PrivateKey, msg string) []byte {
	t.Helper()
	sig, err := nodeauth.Sign(priv, msg)
	if err != nil {
		t.Fatal(err)
	}
	return sig
}

func newBareHub(t *testing.T) (*Hub, *httptest.Server, *httptest.Server) {
	t.Helper()
	ctx, cancel := context.WithCancel(t.Context())
	t.Cleanup(cancel)
	h, err := New(ctx, Config{
		DataDir: t.TempDir(),
		Origins: []string{"http://localhost:47900"},
	})
	if err != nil {
		t.Fatalf("hub.New: %v", err)
	}
	t.Cleanup(func() { _ = h.Close() })
	pub := httptest.NewServer(h.Handler())
	t.Cleanup(pub.Close)
	adm := httptest.NewServer(h.AdminHandler())
	t.Cleanup(adm.Close)
	return h, pub, adm
}

func TestEnrollmentHandshakeReplayRevokeAndIsolation(t *testing.T) {
	h, pubSrv, admSrv := newBareHub(t)

	pubClient := connect.NewClient(connecthttp.NewTransport(pubSrv.Client(), pubSrv.URL))
	enrollClient := hubv1connect.NewNodeEnrollmentServiceClient(pubClient)
	admClient := connect.NewClient(connecthttp.NewTransport(admSrv.Client(), admSrv.URL))
	admNodes := hubv1connect.NewNodeServiceClient(admClient)
	admDevices := hubv1connect.NewDeviceServiceClient(admClient)

	nodeKey, nodeSPKI := newTestKey(t)
	nonce := nodeauth.RandomBytes(24)

	// 1. Self-join of the hub's own local node is rejected.
	if _, err := enrollClient.StartNodeEnrollment(t.Context(), &hubv1.StartNodeEnrollmentRequest{
		Title:       "self",
		PublicKey:   nodeSPKI,
		ClientNonce: nonce,
		Metadata:    &hubv1.NodeIdentityMetadata{Hostname: "self", InstanceHash: h.localInstanceHash},
	}); connect.CodeOf(err) != connect.CodeFailedPrecondition {
		t.Fatalf("self-join code = %v, want FailedPrecondition (err=%v)", connect.CodeOf(err), err)
	}

	// 2. Start interactive enrollment.
	startRes, err := enrollClient.StartNodeEnrollment(t.Context(), &hubv1.StartNodeEnrollmentRequest{
		Title:       "Home Box",
		PublicKey:   nodeSPKI,
		ClientNonce: nonce,
		Metadata: &hubv1.NodeIdentityMetadata{
			Hostname:     "home-box",
			Os:           "linux",
			Arch:         "amd64",
			User:         "alice",
			Version:      "0.5.3",
			InstanceHash: "other-machine-hash",
		},
	})
	if err != nil {
		t.Fatalf("StartNodeEnrollment: %v", err)
	}
	// Verify hub identity proof in StartNodeEnrollmentResponse.
	hubPub, err := nodeauth.ParseP256PublicKey(startRes.HubPublicKey)
	if err != nil {
		t.Fatalf("ParseP256PublicKey(hub): %v", err)
	}
	if !nodeauth.Verify(hubPub, nodeauth.HelloMessage(nonce, startRes.HubTimestamp), startRes.HubSignature) {
		t.Fatal("hub identity signature in StartNodeEnrollmentResponse failed verification")
	}

	// Approving before proof fails with FailedPrecondition.
	if _, err := admNodes.DecideNodeEnrollment(t.Context(), &hubv1.DecideNodeEnrollmentRequest{
		Enrollment: startRes.Code,
		Approve:    true,
		Code:       startRes.Code,
	}); connect.CodeOf(err) != connect.CodeFailedPrecondition {
		t.Fatalf("approve unproven code = %v, want FailedPrecondition", connect.CodeOf(err))
	}

	// 3. Finish enrollment with valid hub-bound node key signature.
	enrollMsg := nodeauth.EnrollNodeMessage(startRes.Enrollment, startRes.Challenge, startRes.HubPublicKey)
	finRes, err := enrollClient.FinishNodeEnrollment(t.Context(), &hubv1.FinishNodeEnrollmentRequest{
		Enrollment: startRes.Enrollment,
		Signature:  signMsg(t, nodeKey, enrollMsg),
	})
	if err != nil {
		t.Fatalf("FinishNodeEnrollment: %v", err)
	}
	if finRes.State != hubv1.NodeEnrollmentState_NODE_ENROLLMENT_STATE_PENDING {
		t.Fatalf("FinishNodeEnrollment state = %v, want PENDING", finRes.State)
	}

	// Admin socket sees the proven pending enrollment WITH its 6-digit code.
	listRes, err := admNodes.ListNodeEnrollments(t.Context(), &hubv1.ListNodeEnrollmentsRequest{})
	if err != nil || len(listRes.Enrollments) != 1 || !listRes.Enrollments[0].Proven || listRes.Enrollments[0].Code != startRes.Code {
		t.Fatalf("ListNodeEnrollments = %+v, err=%v", listRes, err)
	}

	// 4. Approve via admin socket using 6-digit code, while AwaitNodeEnrollment waits.
	awaitCh := make(chan *hubv1.AwaitNodeEnrollmentResponse, 1)
	go func() {
		res, err := enrollClient.AwaitNodeEnrollment(t.Context(), &hubv1.AwaitNodeEnrollmentRequest{
			Enrollment: startRes.Enrollment,
		})
		if err == nil {
			awaitCh <- res
		}
	}()
	time.Sleep(30 * time.Millisecond)

	decRes, err := admNodes.DecideNodeEnrollment(t.Context(), &hubv1.DecideNodeEnrollmentRequest{
		Enrollment: startRes.Code,
		Approve:    true,
		Code:       startRes.Code,
	})
	if err != nil {
		t.Fatalf("DecideNodeEnrollment: %v", err)
	}
	if decRes.Node == nil || decRes.Node.Kind != hubv1.NodeKind_NODE_KIND_REVERSE {
		t.Fatalf("approved node = %+v", decRes.Node)
	}

	var nodeID string
	select {
	case awaitRes := <-awaitCh:
		if awaitRes.State != hubv1.NodeEnrollmentState_NODE_ENROLLMENT_STATE_APPROVED || awaitRes.NodeId == "" {
			t.Fatalf("AwaitNodeEnrollment = %+v", awaitRes)
		}
		nodeID = awaitRes.NodeId
	case <-time.After(3 * time.Second):
		t.Fatal("timed out waiting for AwaitNodeEnrollment")
	}

	// Identity isolation: no Device was created in store.Devices, and public NodeService still rejects unauthenticated callers.
	devs, err := admDevices.ListDevices(t.Context(), &hubv1.ListDevicesRequest{})
	if err != nil || len(devs.Devices) != 0 {
		t.Fatalf("expected 0 devices after node enrollment, got %+v (err=%v)", devs, err)
	}
	unauthNodes := hubv1connect.NewNodeServiceClient(pubClient)
	if _, err := unauthNodes.ListNodes(t.Context(), &hubv1.ListNodesRequest{}); connect.CodeOf(err) != connect.CodeUnauthenticated {
		t.Fatalf("unauthenticated ListNodes code = %v, want Unauthenticated", connect.CodeOf(err))
	}

	// Idempotent re-enrollment with the same key returns the existing node_id immediately.
	reStart, err := enrollClient.StartNodeEnrollment(t.Context(), &hubv1.StartNodeEnrollmentRequest{
		Title:       "Home Box",
		PublicKey:   nodeSPKI,
		ClientNonce: nodeauth.RandomBytes(24),
		Metadata:    &hubv1.NodeIdentityMetadata{Hostname: "home-box"},
	})
	if err != nil {
		t.Fatalf("re-enroll Start: %v", err)
	}
	reFin, err := enrollClient.FinishNodeEnrollment(t.Context(), &hubv1.FinishNodeEnrollmentRequest{
		Enrollment: reStart.Enrollment,
		Signature:  signMsg(t, nodeKey, nodeauth.EnrollNodeMessage(reStart.Enrollment, reStart.Challenge, reStart.HubPublicKey)),
	})
	if err != nil || reFin.State != hubv1.NodeEnrollmentState_NODE_ENROLLMENT_STATE_APPROVED || reFin.NodeId != nodeID {
		t.Fatalf("idempotent re-enroll = %+v, err=%v (want APPROVED, %q)", reFin, err, nodeID)
	}

	// 5. Connect handshake, anti-replay, inner mTLS 1.3, and invalid signature rejection BEFORE WS upgrade.
	wsURL := "ws" + strings.TrimPrefix(pubSrv.URL, "http") + "/nodes-connect"

	// Missing headers -> 400 before upgrade.
	if _, resp, err := websocket.Dial(t.Context(), wsURL, nil); err == nil || resp == nil || resp.StatusCode != http.StatusBadRequest {
		t.Fatalf("missing headers: resp=%v err=%v, want 400", resp, err)
	}

	// Bad signature -> 403 WITHOUT X-Tether-Revoked (retryable, not revocation), AND consumes challenge so replay gets 409.
	badConnStart, err := enrollClient.StartNodeConnect(t.Context(), &hubv1.StartNodeConnectRequest{
		NodeId:      nodeID,
		ClientNonce: nodeauth.RandomBytes(24),
	})
	if err != nil {
		t.Fatalf("StartNodeConnect(bad): %v", err)
	}
	badHdr := http.Header{
		HeaderConnectID:     {badConnStart.ConnectId},
		HeaderNodeSignature: {base64.RawURLEncoding.EncodeToString([]byte("invalid-sig"))},
	}
	if _, resp, err := websocket.Dial(t.Context(), wsURL, &websocket.DialOptions{HTTPHeader: badHdr}); err == nil || resp == nil || resp.StatusCode != http.StatusForbidden || resp.Header.Get(nodeauth.HeaderRevoked) != "" {
		t.Fatalf("bad sig: resp=%v revoked=%q err=%v, want 403 without X-Tether-Revoked", resp, resp.Header.Get(nodeauth.HeaderRevoked), err)
	}
	// Replay of the same connect_id with a valid signature MUST fail with 409 because challenge was atomically consumed!
	validSigOfConsumed := signMsg(t, nodeKey, nodeauth.ConnectNodeMessage(nodeID, badConnStart.ConnectId, badConnStart.Challenge, startRes.HubPublicKey))
	replayHdr := http.Header{
		HeaderConnectID:     {badConnStart.ConnectId},
		HeaderNodeSignature: {base64.RawURLEncoding.EncodeToString(validSigOfConsumed)},
	}
	if _, resp, err := websocket.Dial(t.Context(), wsURL, &websocket.DialOptions{HTTPHeader: replayHdr}); err == nil || resp == nil || resp.StatusCode != http.StatusConflict {
		t.Fatalf("replayed challenge: resp=%v err=%v, want 409", resp, err)
	}

	// Valid handshake succeeds, completes inner mTLS 1.3, and replaying that connect_id is rejected with 409.
	cNonce := nodeauth.RandomBytes(24)
	connStart, err := enrollClient.StartNodeConnect(t.Context(), &hubv1.StartNodeConnectRequest{
		NodeId:      nodeID,
		ClientNonce: cNonce,
	})
	if err != nil {
		t.Fatalf("StartNodeConnect(ok): %v", err)
	}
	if !nodeauth.Verify(hubPub, nodeauth.ConnectHubMessage(connStart.ConnectId, cNonce, connStart.Challenge), connStart.HubSignature) {
		t.Fatal("hub connect signature failed verification")
	}
	nodeSig := signMsg(t, nodeKey, nodeauth.ConnectNodeMessage(nodeID, connStart.ConnectId, connStart.Challenge, startRes.HubPublicKey))
	okHdr := http.Header{
		HeaderConnectID:     {connStart.ConnectId},
		HeaderNodeSignature: {base64.RawURLEncoding.EncodeToString(nodeSig)},
	}
	ws, resp, err := websocket.Dial(t.Context(), wsURL, &websocket.DialOptions{HTTPHeader: okHdr})
	if err != nil || resp.StatusCode != http.StatusSwitchingProtocols {
		t.Fatalf("valid WS dial failed: resp=%v err=%v", resp, err)
	}
	// Complete inner mTLS 1.3 with the node's own P-256 key.
	nodeCert, err := nodeauth.SelfSignedCert(nodeKey, "tether-node")
	if err != nil {
		t.Fatal(err)
	}
	tlsConn := tls.Client(websocket.NetConn(t.Context(), ws, websocket.MessageBinary), nodeauth.ClientTLSConfig(nodeCert, startRes.HubPublicKey))
	hsCtx, hsCancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer hsCancel()
	if err := tlsConn.HandshakeContext(hsCtx); err != nil {
		t.Fatalf("inner mTLS 1.3 handshake failed: %v", err)
	}
	// Replay of the used connect_id is rejected with 409.
	if _, resp, err := websocket.Dial(t.Context(), wsURL, &websocket.DialOptions{HTTPHeader: okHdr}); err == nil || resp == nil || resp.StatusCode != http.StatusConflict {
		t.Fatalf("replay after successful upgrade: resp=%v err=%v, want 409", resp, err)
	}
	_ = tlsConn.Close()
	ws.CloseNow()

	// 6. RemoveNode clears unused challenges and rejects future StartNodeConnect with NotFound.
	pendingStart, err := enrollClient.StartNodeConnect(t.Context(), &hubv1.StartNodeConnectRequest{
		NodeId:      nodeID,
		ClientNonce: nodeauth.RandomBytes(24),
	})
	if err != nil {
		t.Fatalf("StartNodeConnect(before remove): %v", err)
	}
	if _, err := admNodes.RemoveNode(t.Context(), &hubv1.RemoveNodeRequest{Name: "nodes/" + nodeID}); err != nil {
		t.Fatalf("RemoveNode: %v", err)
	}
	pendingSig := signMsg(t, nodeKey, nodeauth.ConnectNodeMessage(nodeID, pendingStart.ConnectId, pendingStart.Challenge, startRes.HubPublicKey))
	if _, resp, err := websocket.Dial(t.Context(), wsURL, &websocket.DialOptions{HTTPHeader: http.Header{
		HeaderConnectID:     {pendingStart.ConnectId},
		HeaderNodeSignature: {base64.RawURLEncoding.EncodeToString(pendingSig)},
	}}); err == nil || resp == nil || resp.StatusCode != http.StatusConflict {
		t.Fatalf("challenge minted before RemoveNode was not cleared: resp=%v err=%v, want 409", resp, err)
	}
	if _, err := enrollClient.StartNodeConnect(t.Context(), &hubv1.StartNodeConnectRequest{
		NodeId:      nodeID,
		ClientNonce: nodeauth.RandomBytes(24),
	}); connect.CodeOf(err) != connect.CodeNotFound {
		t.Fatalf("StartNodeConnect after RemoveNode code = %v, want NotFound", connect.CodeOf(err))
	}
}

func TestEnrollmentRateLimits(t *testing.T) {
	_, pubSrv, admSrv := newBareHub(t)

	// Custom RoundTripper to control X-Forwarded-For per IP (accepted because
	// httptest connects from 127.0.0.1, which ClientAddr treats as a local proxy).
	var currentIP string
	httpClient := &http.Client{
		Transport: roundTripFunc(func(r *http.Request) (*http.Response, error) {
			r2 := r.Clone(r.Context())
			if currentIP != "" {
				r2.Header.Set("X-Forwarded-For", currentIP)
			}
			return pubSrv.Client().Transport.RoundTrip(r2)
		}),
	}
	enrollClient := hubv1connect.NewNodeEnrollmentServiceClient(connect.NewClient(connecthttp.NewTransport(httpClient, pubSrv.URL)))
	admNodes := hubv1connect.NewNodeServiceClient(connect.NewClient(connecthttp.NewTransport(admSrv.Client(), admSrv.URL)))

	startUnproven := func(ip string) (*hubv1.StartNodeEnrollmentResponse, *ecdsa.PrivateKey, error) {
		currentIP = ip
		key, spki := newTestKey(t)
		res, err := enrollClient.StartNodeEnrollment(t.Context(), &hubv1.StartNodeEnrollmentRequest{
			Title:       "box",
			PublicKey:   spki,
			ClientNonce: nodeauth.RandomBytes(24),
			Metadata:    &hubv1.NodeIdentityMetadata{Hostname: "box"},
		})
		return res, key, err
	}

	startAndProve := func(ip string) (*hubv1.StartNodeEnrollmentResponse, error) {
		res, key, err := startUnproven(ip)
		if err != nil {
			return nil, err
		}
		sig := signMsg(t, key, nodeauth.EnrollNodeMessage(res.Enrollment, res.Challenge, res.HubPublicKey))
		if _, err := enrollClient.FinishNodeEnrollment(t.Context(), &hubv1.FinishNodeEnrollmentRequest{
			Enrollment: res.Enrollment,
			Signature:  sig,
		}); err != nil {
			return nil, err
		}
		return res, nil
	}

	// 0. Issue #6: Unproven StartNodeEnrollment spam from one IP MUST NOT exhaust
	// the 5-slot proven pending queue or global proven rate for legitimate nodes!
	for i := range maxPendingEnrollments + 2 {
		if _, _, err := startUnproven("198.51.100.99"); err != nil {
			t.Fatalf("unproven spam #%d failed unexpectedly: %v", i, err)
		}
	}

	// 1. Max proven pending cap = 5.
	var ids []string
	for i := range maxPendingEnrollments {
		res, err := startAndProve("10.0.0.1")
		if err != nil {
			t.Fatalf("proven pending #%d failed: %v", i, err)
		}
		ids = append(ids, res.Enrollment)
	}
	if _, err := startAndProve("10.0.0.2"); connect.CodeOf(err) != connect.CodeResourceExhausted {
		t.Fatalf("6th proven pending enrollment code = %v, want ResourceExhausted", connect.CodeOf(err))
	}

	// Deny all 5 proven pending so pending count drops to 0.
	for _, id := range ids {
		if _, err := admNodes.DecideNodeEnrollment(t.Context(), &hubv1.DecideNodeEnrollmentRequest{Enrollment: id, Approve: false}); err != nil {
			t.Fatalf("deny %s: %v", id, err)
		}
	}

	// 2. Per-IP sliding window cap = 10 (10.0.0.1 already used 5 starts, so 5 more succeed, 11th fails).
	for i := range maxPerIPEnrollStarts - maxPendingEnrollments {
		res, err := startAndProve("10.0.0.1")
		if err != nil {
			t.Fatalf("ip1 start #%d failed: %v", i, err)
		}
		if _, err := admNodes.DecideNodeEnrollment(t.Context(), &hubv1.DecideNodeEnrollmentRequest{Enrollment: res.Enrollment, Approve: false}); err != nil {
			t.Fatal(err)
		}
	}
	if _, _, err := startUnproven("10.0.0.1"); connect.CodeOf(err) != connect.CodeResourceExhausted {
		t.Fatalf("11th start from same IP code = %v, want ResourceExhausted", connect.CodeOf(err))
	}

	// 3. Different IPs still work until global proven sliding window cap = 20 is reached.
	// 10.0.0.1 already contributed 10 proven enrollments; 10.0.0.2 used 1 Start (unproven).
	// Use 10.0.0.3 (10 proven) to hit the 20 global proven cap.
	for i := range maxGlobalProvenEnrolls - maxPerIPEnrollStarts {
		res, err := startAndProve("10.0.0.3")
		if err != nil {
			t.Fatalf("ip3 start #%d failed: %v", i, err)
		}
		if _, err := admNodes.DecideNodeEnrollment(t.Context(), &hubv1.DecideNodeEnrollmentRequest{Enrollment: res.Enrollment, Approve: false}); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := startAndProve("10.0.0.4"); connect.CodeOf(err) != connect.CodeResourceExhausted {
		t.Fatalf("21st global proven enrollment code = %v, want ResourceExhausted", connect.CodeOf(err))
	}
}

type roundTripFunc func(*http.Request) (*http.Response, error)

func (f roundTripFunc) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }
