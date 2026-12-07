package node

import (
	"crypto/tls"
	"io"
	"net/http"
	"testing"
	"time"

	"github.com/coder/websocket"
	"golang.org/x/net/http2"

	hubv1 "github.com/kheesu/tether/server/gen/tether/hub/v1"
	nodev1 "github.com/kheesu/tether/server/gen/tether/node/v1"
	rosterv1 "github.com/kheesu/tether/server/gen/tether/roster/v1"
	"github.com/kheesu/tether/server/internal/nodeauth"
	"github.com/kheesu/tether/server/internal/roster"
)

// The node connects to every entry the roster lists with an origin; once
// the roster removes one, its connection ends and the others stay.
func TestConnectsToEveryEntry(t *testing.T) {
	n := openNode(t, t.TempDir(), newAgentLog())
	t.Cleanup(func() { n.Close() })
	a, b := newFakeEntry(t, n.info.PublicKey), newFakeEntry(t, n.info.PublicKey)
	rootKey, root := newNodeKey(t)
	epoch := mustSign(t)(roster.NewEpoch(rootKey, 1, []*rosterv1.Member{
		{Role: rosterv1.Role_ROLE_ENTRY, Id: "a", PublicKey: a.spki, Origin: a.url},
		{Role: rosterv1.Role_ROLE_ENTRY, Id: "b", PublicKey: b.spki, Origin: b.url},
		{Role: rosterv1.Role_ROLE_NODE, Id: "box", PublicKey: n.info.PublicKey},
	}, time.Now()))
	owner := systemClient(t, n, true)
	syncRoster(t, owner, root, epoch)
	startConnectors(t, n)
	a.await(t, true)
	b.await(t, true)

	set := roster.NewSet()
	v, err := roster.Verify(epoch)
	if err != nil {
		t.Fatal(err)
	}
	set.Add(v)
	r := roster.Evaluate(root, set)
	removal, err := r.Remove(rootKey, time.Now(), r.FindKey(rosterv1.Role_ROLE_ENTRY, b.spki))
	if err != nil {
		t.Fatal(err)
	}
	syncRoster(t, owner, root, removal...)
	b.await(t, false)
	select {
	case open := <-a.conns:
		t.Errorf("a's connection changed (open %v) when the roster removed b", open)
	case open := <-b.conns:
		t.Errorf("b's connection changed (open %v) after the roster removed b", open)
	case <-time.After(300 * time.Millisecond):
	}
}

// While an entry's control bridge reaches the node over the owner socket,
// the node does not connect to that entry in reverse; once the bridge ends,
// it does again.
func TestSkipsEntryBridgedOverOwnerSocket(t *testing.T) {
	n := openNode(t, t.TempDir(), newAgentLog())
	t.Cleanup(func() { n.Close() })
	a := newFakeEntry(t, n.info.PublicKey)
	rootKey, root := newNodeKey(t)
	owner := systemClient(t, n, true)
	syncRoster(t, owner, root, mustSign(t)(roster.NewEpoch(rootKey, 1, []*rosterv1.Member{
		{Role: rosterv1.Role_ROLE_ENTRY, Id: "a", PublicKey: a.spki, Origin: a.url},
		{Role: rosterv1.Role_ROLE_NODE, Id: "box", PublicKey: n.info.PublicKey},
	}, time.Now())))
	startConnectors(t, n)
	a.await(t, true)

	stream, err := owner.OpenControlBridge(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { stream.Close() })
	if err := stream.Send(&nodev1.OpenControlBridgeRequest{Kind: &nodev1.OpenControlBridgeRequest_Hello{Hello: &nodev1.BridgeHello{EntryKey: a.spki, EntryId: "a"}}}); err != nil {
		t.Fatal(err)
	}
	a.await(t, false)
	if err := stream.CloseSend(); err != nil {
		t.Fatal(err)
	}
	a.await(t, true)
}

// startConnectors starts n's reverse connectors as Serve does.
func startConnectors(t *testing.T, n *Node) {
	n.connectors.start(n.Handler())
	t.Cleanup(n.connectors.wait)
}

// fakeEntry is an entry that admits one node: it signs the handshake with
// its key and holds each connection, telling on conns when one opens (true)
// and ends (false).
type fakeEntry struct {
	url   string
	spki  []byte
	conns chan bool
}

func newFakeEntry(t *testing.T, nodeSPKI []byte) *fakeEntry {
	t.Helper()
	key, spki := newNodeKey(t)
	cert, err := nodeauth.SelfSignedCert(key, "fake-entry")
	if err != nil {
		t.Fatal(err)
	}
	e := &fakeEntry{spki: spki, conns: make(chan bool, 16)}
	srv := newFakeHub(t, &fakeEnrollServer{
		onStartConnect: func(req *hubv1.StartNodeConnectRequest) (*hubv1.StartNodeConnectResponse, error) {
			challenge := nodeauth.RandomBytes(32)
			sig, err := nodeauth.Sign(key, nodeauth.ConnectHubMessage("conn", req.ClientNonce, challenge))
			return &hubv1.StartNodeConnectResponse{ConnectId: "conn", Challenge: challenge, HubSignature: sig}, err
		},
	}, func(w http.ResponseWriter, r *http.Request) {
		ws, err := websocket.Accept(w, r, nil)
		if err != nil {
			return
		}
		defer ws.CloseNow()
		conn := tls.Server(websocket.NetConn(r.Context(), ws, websocket.MessageBinary), nodeauth.ServerTLSConfig(cert, nodeSPKI))
		if conn.HandshakeContext(r.Context()) != nil {
			return
		}
		// The node serves HTTP/2 and waits for a client's preface.
		if _, err := io.WriteString(conn, http2.ClientPreface); err != nil {
			return
		}
		if err := http2.NewFramer(conn, conn).WriteSettings(); err != nil {
			return
		}
		e.conns <- true
		io.Copy(io.Discard, conn)
		e.conns <- false
	})
	e.url = srv.URL
	return e
}

// await waits for the node's connection to e to open or end.
func (e *fakeEntry) await(t *testing.T, open bool) {
	t.Helper()
	select {
	case got := <-e.conns:
		if got != open {
			t.Fatalf("connection open %v, want %v", got, open)
		}
	case <-time.After(10 * time.Second):
		t.Fatalf("timed out waiting for the connection to be open %v", open)
	}
}
