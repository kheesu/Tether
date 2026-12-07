package node

import (
	"net/http"
	"net/http/httptest"
	"slices"
	"sync/atomic"
	"testing"
	"time"

	"connectrpc.com/connect/v2"
	"connectrpc.com/connect/v2/connecthttp"

	hubv1 "github.com/kheesu/tether/server/gen/tether/hub/v1"
	nodev1 "github.com/kheesu/tether/server/gen/tether/node/v1"
	"github.com/kheesu/tether/server/gen/tether/node/v1/nodev1connect"
	rosterv1 "github.com/kheesu/tether/server/gen/tether/roster/v1"
	"github.com/kheesu/tether/server/internal/roster"
)

// The owner socket sets the root; the node takes in what it lacks, answers
// with what the caller lacks, and tells of a change only when it took
// something in.
func TestSyncRoster(t *testing.T) {
	n := openNode(t, t.TempDir(), newAgentLog())
	t.Cleanup(func() { n.Close() })
	owner := systemClient(t, n, true)
	sub := n.events.Subscribe(0, n.events.Boot())
	defer sub.Close()
	rootKey, root := newNodeKey(t)
	epoch := mustSign(t)(roster.NewEpoch(rootKey, 1, []*rosterv1.Member{member(t, rosterv1.Role_ROLE_ENTRY, "home")}, time.Now()))
	addA := mustSign(t)(roster.NewAdd(rootKey, 1, member(t, rosterv1.Role_ROLE_DEVICE, "a"), time.Now()))
	addB := mustSign(t)(roster.NewAdd(rootKey, 1, member(t, rosterv1.Role_ROLE_DEVICE, "b"), time.Now()))

	if got, want := syncRoster(t, owner, root, epoch, addA), bodies(epoch, addA); !slices.Equal(got, want) {
		t.Fatalf("first sync answered %d statements, want the 2 sent", len(got))
	}
	if got, want := syncRoster(t, owner, root, epoch, addB), bodies(epoch, addA, addB); !slices.Equal(got, want) {
		t.Fatalf("second sync answered %d statements, want all 3", len(got))
	}
	syncRoster(t, owner, root, epoch)

	changed := 0
	for len(sub.C()) > 0 {
		if (<-sub.C()).GetRoster() != nil {
			changed++
		}
	}
	if changed != 2 {
		t.Errorf("RosterChanged %d times, want 2", changed)
	}
}

// A reverse connection sets no root but the one entries.json pins, and
// once the node has a root, no caller names another.
func TestSyncRosterRoot(t *testing.T) {
	layout := Layout{Root: t.TempDir()}
	_, pin := newNodeKey(t)
	if err := saveEntries(layout.Entries(), Entries{Root: pin, Bootstrap: Bootstrap{Origin: "https://hub.example", PublicKey: pin, NodeID: "box"}}); err != nil {
		t.Fatal(err)
	}
	n := openNode(t, layout.Root, newAgentLog())
	t.Cleanup(func() { n.Close() })
	owner, reverse := systemClient(t, n, true), systemClient(t, n, false)
	_, other := newNodeKey(t)

	if _, err := reverse.SyncRoster(t.Context(), &nodev1.SyncRosterRequest{Root: other}); connect.CodeOf(err) != connect.CodePermissionDenied {
		t.Fatalf("reverse sync with an unpinned root: %v, want PermissionDenied", err)
	}
	syncRoster(t, reverse, pin)
	if _, err := owner.SyncRoster(t.Context(), &nodev1.SyncRosterRequest{Root: other}); connect.CodeOf(err) != connect.CodePermissionDenied {
		t.Fatalf("owner sync with another root: %v, want PermissionDenied", err)
	}
}

// Once the roster lists the node, its id there wins over the bridge hello's.
func TestRosterNodeID(t *testing.T) {
	n := openNode(t, t.TempDir(), newAgentLog())
	t.Cleanup(func() { n.Close() })
	owner := systemClient(t, n, true)
	hello := func(id string) {
		t.Helper()
		before := activeLink(n)
		stream, err := owner.OpenControlBridge(t.Context())
		if err != nil {
			t.Fatal(err)
		}
		if err := stream.Send(&nodev1.OpenControlBridgeRequest{Kind: &nodev1.OpenControlBridgeRequest_Hello{Hello: &nodev1.BridgeHello{NodeId: id}}}); err != nil {
			t.Fatal(err)
		}
		eventually(t, "the bridge hello", func() bool {
			l := activeLink(n)
			return l != nil && l != before
		})
	}

	hello("hello-id")
	if id := n.sessions.LocalNodeID(); id != "hello-id" {
		t.Fatalf("id %q before the roster, want the hello's", id)
	}
	rootKey, root := newNodeKey(t)
	self := &rosterv1.Member{Role: rosterv1.Role_ROLE_NODE, Id: "roster-id", PublicKey: n.info.PublicKey}
	syncRoster(t, owner, root, mustSign(t)(roster.NewEpoch(rootKey, 1, []*rosterv1.Member{self}, time.Now())))
	if id := n.sessions.LocalNodeID(); id != "roster-id" {
		t.Fatalf("id %q after the roster, want the roster's", id)
	}
	hello("hello-id")
	if id := n.sessions.LocalNodeID(); id != "roster-id" {
		t.Errorf("id %q after another hello, want the roster's", id)
	}
}

// A node the roster removes stops its reverse connector.
func TestRemovedNodeStopsConnecting(t *testing.T) {
	n := openNode(t, t.TempDir(), newAgentLog())
	t.Cleanup(func() { n.Close() })
	owner := systemClient(t, n, true)
	rootKey, root := newNodeKey(t)
	epoch := mustSign(t)(roster.NewEpoch(rootKey, 1, []*rosterv1.Member{
		member(t, rosterv1.Role_ROLE_ENTRY, "home"),
		{Role: rosterv1.Role_ROLE_NODE, Id: "box", PublicKey: n.info.PublicKey},
	}, time.Now()))
	syncRoster(t, owner, root, epoch)

	var attempts atomic.Int32
	srv := newFakeHub(t, &fakeEnrollServer{
		onStartConnect: func(*hubv1.StartNodeConnectRequest) (*hubv1.StartNodeConnectResponse, error) {
			attempts.Add(1)
			return nil, connect.NewError(connect.CodeUnavailable, "testing")
		},
	}, http.NotFound)
	_, hubSPKI := newNodeKey(t)
	c := &ReverseConnector{
		Origin:     srv.URL,
		EntryKey:   hubSPKI,
		NodeID:     "box",
		Key:        n.connectors.key,
		HTTPClient: srv.Client(),
		MinBackoff: 10 * time.Millisecond,
		MaxBackoff: 20 * time.Millisecond,
	}
	stopped := make(chan struct{})
	go func() {
		defer close(stopped)
		c.Run(n.connectors.ctx, http.NotFoundHandler())
	}()
	eventually(t, "the connector to retry", func() bool { return attempts.Load() >= 2 })

	set := roster.NewSet()
	v, err := roster.Verify(epoch)
	if err != nil {
		t.Fatal(err)
	}
	set.Add(v)
	r := roster.Evaluate(root, set)
	removal, err := r.Remove(rootKey, time.Now(), r.FindKey(rosterv1.Role_ROLE_NODE, n.info.PublicKey))
	if err != nil {
		t.Fatal(err)
	}
	syncRoster(t, owner, root, removal...)
	select {
	case <-stopped:
	case <-time.After(10 * time.Second):
		t.Fatal("the reverse connector still runs after the roster removed the node")
	}
}

// systemClient serves n over HTTP/2 as its owner socket does, or a reverse
// connection when owner is false.
func systemClient(t *testing.T, n *Node, owner bool) nodev1connect.SystemServiceClient {
	t.Helper()
	h := n.Handler()
	if owner {
		inner := h
		h = http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			inner.ServeHTTP(w, r.WithContext(withOwner(r.Context())))
		})
	}
	srv := httptest.NewUnstartedServer(h)
	srv.EnableHTTP2 = true
	srv.StartTLS()
	t.Cleanup(srv.Close)
	return nodev1connect.NewSystemServiceClient(connect.NewClient(connecthttp.NewTransport(srv.Client(), srv.URL)))
}

// syncRoster syncs statements under root and returns the bodies of what the
// node answered, sorted.
func syncRoster(t *testing.T, sys nodev1connect.SystemServiceClient, root []byte, statements ...*rosterv1.Signed) []string {
	t.Helper()
	res, err := sys.SyncRoster(t.Context(), &nodev1.SyncRosterRequest{Root: root, Statements: statements})
	if err != nil {
		t.Fatal(err)
	}
	return bodies(res.Statements...)
}

func bodies(ss ...*rosterv1.Signed) []string {
	out := make([]string, len(ss))
	for i, s := range ss {
		out[i] = string(s.Body)
	}
	slices.Sort(out)
	return out
}

// member is a member with role and id under a fresh key.
func member(t *testing.T, role rosterv1.Role, id string) *rosterv1.Member {
	_, spki := newNodeKey(t)
	return &rosterv1.Member{Role: role, Id: id, PublicKey: spki}
}

func mustSign(t *testing.T) func(*rosterv1.Signed, error) *rosterv1.Signed {
	return func(s *rosterv1.Signed, err error) *rosterv1.Signed {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
		return s
	}
}

// activeLink is the bridge link of the entry that names no entry id.
func activeLink(n *Node) *bridgeLink {
	n.bridge.mu.Lock()
	defer n.bridge.mu.Unlock()
	return n.bridge.links[""]
}
