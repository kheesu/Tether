package hub

import (
	"bytes"
	"context"
	"io"
	"maps"
	"net/http/httptest"
	"testing"
	"time"

	hubv1 "github.com/kheesu/tether/server/gen/tether/hub/v1"
	rosterv1 "github.com/kheesu/tether/server/gen/tether/roster/v1"
	"github.com/kheesu/tether/server/hub/nodes"
	"github.com/kheesu/tether/server/internal/roster"
	"github.com/kheesu/tether/server/node"
)

// TestEntryJoin has entry B join entry A's roster: once A approves, B starts
// on A's root and roster, and A lists both entries with their origins.
func TestEntryJoin(t *testing.T) {
	a := rosterHub(t, Config{DataDir: t.TempDir(), NoLocalNode: true, Origin: "https://a.example"})
	srv := httptest.NewServer(a.Handler())
	t.Cleanup(srv.Close)
	bDir := t.TempDir()
	joined := make(chan error, 1)
	go func() { joined <- JoinEntry(a.ctx, bDir, srv.URL, "https://b.example", io.Discard) }()

	var code string
	for deadline := time.Now().Add(10 * time.Second); code == ""; time.Sleep(20 * time.Millisecond) {
		for _, e := range a.enrollment.List(true) {
			if e.Role == hubv1.EnrollmentRole_ENROLLMENT_ROLE_ENTRY {
				code = e.Code
			}
		}
		if time.Now().After(deadline) {
			t.Fatal("no entry waits for approval")
		}
	}
	if _, err := a.enrollment.Decide(code, code, true); err != nil {
		t.Fatal(err)
	}
	if err := <-joined; err != nil {
		t.Fatal(err)
	}

	b := rosterHub(t, Config{DataDir: bDir, NoLocalNode: true})
	if !bytes.Equal(b.roster.root, a.auth.PublicKeySPKI()) {
		t.Error("B started a roster of its own")
	}
	if !b.roster.Current().IsEntry(b.auth.PublicKeySPKI()) {
		t.Error("B is no entry of its roster")
	}

	res, err := a.auth.DeviceService().ListEntries(a.ctx, &hubv1.ListEntriesRequest{})
	if err != nil {
		t.Fatal(err)
	}
	want := map[string]string{string(a.auth.PublicKeySPKI()): "https://a.example", string(b.auth.PublicKeySPKI()): "https://b.example"}
	if len(res.Entries) != len(want) {
		t.Fatalf("entries %v", res.Entries)
	}
	for _, e := range res.Entries {
		if want[string(e.PublicKey)] != e.Origin {
			t.Errorf("entry %v", e)
		}
	}
}

// TestOnlyRootEntryRenamesLocal verifies that only the roster's root entry
// sends the one-time "local" rename in control bridge hellos; an entry that
// joined later with a local node of its own does not (decentralization-spec S7.4).
func TestOnlyRootEntryRenamesLocal(t *testing.T) {
	a := rosterHub(t, Config{DataDir: t.TempDir(), Local: nodes.LocalDialer{Root: t.TempDir()}})
	if got, want := a.nodes.Renamed(), map[string]string{"local": a.localNode}; !maps.Equal(got, want) {
		t.Fatalf("root entry renamed = %v, want %v", got, want)
	}
	srv := httptest.NewServer(a.Handler())
	t.Cleanup(srv.Close)
	bDir := t.TempDir()
	joined := make(chan error, 1)
	go func() { joined <- JoinEntry(a.ctx, bDir, srv.URL, "", io.Discard) }()

	var code string
	for deadline := time.Now().Add(10 * time.Second); code == ""; time.Sleep(20 * time.Millisecond) {
		for _, e := range a.enrollment.List(true) {
			if e.Role == hubv1.EnrollmentRole_ENROLLMENT_ROLE_ENTRY {
				code = e.Code
			}
		}
		if time.Now().After(deadline) {
			t.Fatal("no entry waits for approval")
		}
	}
	if _, err := a.enrollment.Decide(code, code, true); err != nil {
		t.Fatal(err)
	}
	if err := <-joined; err != nil {
		t.Fatal(err)
	}

	b := rosterHub(t, Config{DataDir: bDir, Local: nodes.LocalDialer{Root: t.TempDir()}})
	if got := b.nodes.Renamed(); len(got) != 0 {
		t.Errorf("joined entry renamed = %v, want empty", got)
	}
}

// TestListedNodeConnects has a node that another entry admitted connect over
// /nodes-connect: the nodes table lacks it, the roster lists its key, and it
// comes online in the node list.
func TestListedNodeConnects(t *testing.T) {
	h := rosterHub(t, Config{DataDir: t.TempDir(), NoLocalNode: true})
	srv := httptest.NewServer(h.Handler())
	t.Cleanup(srv.Close)
	otherKey, otherSPKI := newTestKey(t)
	if err := h.roster.Admit(&rosterv1.Member{Role: rosterv1.Role_ROLE_ENTRY, Id: "vps", PublicKey: otherSPKI}); err != nil {
		t.Fatal(err)
	}
	nodeKey, nodeSPKI := newTestKey(t)
	add, err := roster.NewAdd(otherKey, h.roster.Current().Epoch, &rosterv1.Member{Role: rosterv1.Role_ROLE_NODE, Id: "box", Title: "Box", PublicKey: nodeSPKI}, time.Now())
	if err != nil {
		t.Fatal(err)
	}
	if err := h.roster.merge([]*rosterv1.Signed{add}); err != nil {
		t.Fatal(err)
	}

	ctx, cancel := context.WithCancel(h.ctx)
	t.Cleanup(cancel)
	connector := &node.ReverseConnector{
		Origin:     srv.URL,
		EntryKey:   h.auth.PublicKeySPKI(),
		NodeID:     "box",
		Key:        nodeKey,
		MinBackoff: 50 * time.Millisecond,
		MaxBackoff: 200 * time.Millisecond,
	}
	go connector.Run(ctx, (&rosterNode{key: nodeSPKI}).handler())
	for deadline := time.Now().Add(10 * time.Second); ; time.Sleep(20 * time.Millisecond) {
		res, err := nodeService{h: h}.ListNodes(ctx, &hubv1.ListNodesRequest{})
		if err != nil {
			t.Fatal(err)
		}
		if len(res.Nodes) == 1 && res.Nodes[0].Name == "nodes/box" && res.Nodes[0].Kind == hubv1.NodeKind_NODE_KIND_REVERSE && res.Nodes[0].State == hubv1.NodeState_NODE_STATE_ONLINE {
			return
		}
		if time.Now().After(deadline) {
			t.Fatalf("nodes %v", res.Nodes)
		}
	}
}
