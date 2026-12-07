package hub

import (
	"bytes"
	"context"
	"database/sql"
	"net/http"
	"path/filepath"
	"testing"
	"time"

	"connectrpc.com/connect/v2"
	"connectrpc.com/connect/v2/connecthttp"
	"google.golang.org/protobuf/proto"
	"google.golang.org/protobuf/types/known/timestamppb"

	hubv1 "github.com/1molchuan/trizano/server/gen/trizano/hub/v1"
	nodev1 "github.com/1molchuan/trizano/server/gen/trizano/node/v1"
	"github.com/1molchuan/trizano/server/gen/trizano/node/v1/nodev1connect"
	rosterv1 "github.com/1molchuan/trizano/server/gen/trizano/roster/v1"
	"github.com/1molchuan/trizano/server/hub/store"
	"github.com/1molchuan/trizano/server/internal/eventlog"
	"github.com/1molchuan/trizano/server/internal/nodeauth"
	"github.com/1molchuan/trizano/server/internal/roster"
)

// TestRosterMigration starts the entry on a database from before the roster,
// with two devices, a reverse node and an ssh node: devices and nodes list as
// they did, and the roster lists the entry, the devices and the reverse node.
// The local node joins the roster once it reports its key.
func TestRosterMigration(t *testing.T) {
	local := "local"
	dataDir := t.TempDir()
	path := filepath.Join(dataDir, "hub.db")
	st, err := store.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	_, revKey := newTestKey(t)
	if err := st.AddNode(store.Node{ID: "rev", Title: "Reverse Box", Kind: store.NodeKindReverse, PublicKey: revKey, KeyFingerprint: nodeauth.KeyFingerprint(revKey)}); err != nil {
		t.Fatal(err)
	}
	if err := st.AddNode(store.Node{ID: "vps", Title: "VPS", Kind: store.NodeKindSSH, SSHHost: "vps.invalid"}); err != nil {
		t.Fatal(err)
	}
	st.Close()
	// Before the roster, pairing wrote the devices table.
	db, err := sql.Open("sqlite", path)
	if err != nil {
		t.Fatal(err)
	}
	_, phoneKey := newTestKey(t)
	_, laptopKey := newTestKey(t)
	for _, d := range []struct {
		id, title     string
		key           []byte
		created, seen int64
	}{{"phone", "Phone", phoneKey, 1_700_000_000_000, 1_700_000_500_000}, {"laptop", "Laptop", laptopKey, 1_700_000_100_000, 1_700_000_400_000}} {
		if _, err := db.Exec(`INSERT INTO devices (id, title, kind, public_key, created, last_seen) VALUES (?, ?, ?, ?, ?, ?)`,
			d.id, d.title, hubv1.DeviceKind_DEVICE_KIND_DEVICE_KEY, d.key, d.created, d.seen); err != nil {
			t.Fatal(err)
		}
	}
	db.Close()

	h := rosterHub(t, Config{DataDir: dataDir, NoLocalNode: true, Origin: "https://code.example.com"})
	ctx := h.ctx

	devices, err := h.auth.DeviceService().ListDevices(ctx, &hubv1.ListDevicesRequest{})
	if err != nil {
		t.Fatal(err)
	}
	wantDevices := []*hubv1.Device{
		{Name: "devices/phone", Title: "Phone", Kind: hubv1.DeviceKind_DEVICE_KIND_DEVICE_KEY, CreateTime: timestamppb.New(time.UnixMilli(1_700_000_000_000)), LastSeenTime: timestamppb.New(time.UnixMilli(1_700_000_500_000))},
		{Name: "devices/laptop", Title: "Laptop", Kind: hubv1.DeviceKind_DEVICE_KIND_DEVICE_KEY, CreateTime: timestamppb.New(time.UnixMilli(1_700_000_100_000)), LastSeenTime: timestamppb.New(time.UnixMilli(1_700_000_400_000))},
	}
	if len(devices.Devices) != len(wantDevices) {
		t.Fatalf("devices %v, want %v", devices.Devices, wantDevices)
	}
	for i, d := range devices.Devices {
		if !proto.Equal(d, wantDevices[i]) {
			t.Errorf("device %v, want %v", d, wantDevices[i])
		}
	}

	nodes, err := nodeService{h: h}.ListNodes(ctx, &hubv1.ListNodesRequest{})
	if err != nil {
		t.Fatal(err)
	}
	wantNodes := []*hubv1.Node{
		{Name: "nodes/rev", Title: "Reverse Box", Kind: hubv1.NodeKind_NODE_KIND_REVERSE, KeyFingerprint: nodeauth.KeyFingerprint(revKey)},
		{Name: "nodes/vps", Title: "VPS", Kind: hubv1.NodeKind_NODE_KIND_SSH, SshHost: "vps.invalid"},
	}
	if len(nodes.Nodes) != len(wantNodes) {
		t.Fatalf("nodes %v, want %v", nodes.Nodes, wantNodes)
	}
	for i, n := range nodes.Nodes {
		w := wantNodes[i]
		if n.Name != w.Name || n.Title != w.Title || n.Kind != w.Kind || n.KeyFingerprint != w.KeyFingerprint || n.SshHost != w.SshHost {
			t.Errorf("node %v, want %v", n, w)
		}
	}

	r := h.roster.Current()
	if entries := r.Members(rosterv1.Role_ROLE_ENTRY); len(entries) != 1 || !bytes.Equal(entries[0].Proto.PublicKey, h.auth.PublicKeySPKI()) || entries[0].Proto.Origin != "https://code.example.com" {
		t.Errorf("entries %v", entries)
	}
	if m := r.FindKey(rosterv1.Role_ROLE_NODE, revKey); m == nil || m.ID != "rev" {
		t.Errorf("reverse node member %v", m)
	}
	if m := r.FindID(rosterv1.Role_ROLE_NODE, "vps"); m != nil {
		t.Errorf("the ssh node, which has no key yet, is on the roster: %v", m)
	}

	// A fake stands in for the local node, which reports its key over the
	// owner's channel.
	_, localKey := newTestKey(t)
	sub := h.events.Subscribe(0, "")
	defer sub.Close()
	h.nodes.Add(ctx, local, "Local", pipeDialer{handler: (&rosterNode{key: localKey}).handler()})
	waitRosterChanged(t, sub)
	if m := h.roster.Current().FindKey(rosterv1.Role_ROLE_NODE, localKey); m == nil || m.ID != local {
		t.Errorf("local node member %v", m)
	}
}

// TestRosterSync has a node answer SyncRoster with statements the entry
// lacks: a device and a node that another entry admitted. The entry takes
// them in and tells clients its roster changed.
func TestRosterSync(t *testing.T) {
	h := rosterHub(t, Config{DataDir: t.TempDir(), NoLocalNode: true})
	otherKey, otherSPKI := newTestKey(t)
	if err := h.roster.Admit(&rosterv1.Member{Role: rosterv1.Role_ROLE_ENTRY, Id: "vps", PublicKey: otherSPKI}); err != nil {
		t.Fatal(err)
	}
	_, tabletKey := newTestKey(t)
	_, boxKey := newTestKey(t)
	var extra []*rosterv1.Signed
	for _, m := range []*rosterv1.Member{
		{Role: rosterv1.Role_ROLE_DEVICE, Id: "tablet", Title: "Tablet", PublicKey: tabletKey},
		{Role: rosterv1.Role_ROLE_NODE, Id: "box", Title: "Box", PublicKey: boxKey},
	} {
		add, err := roster.NewAdd(otherKey, h.roster.Current().Epoch, m, time.Now())
		if err != nil {
			t.Fatal(err)
		}
		extra = append(extra, add)
	}

	sub := h.events.Subscribe(0, "")
	defer sub.Close()
	h.nodes.Add(h.ctx, "peer", "Peer", pipeDialer{handler: (&rosterNode{extra: extra}).handler()})
	waitRosterChanged(t, sub)
	r := h.roster.Current()
	if m := r.FindKey(rosterv1.Role_ROLE_DEVICE, tabletKey); m == nil || m.ID != "tablet" {
		t.Errorf("device member %v", m)
	}
	if m := r.FindKey(rosterv1.Role_ROLE_NODE, boxKey); m == nil || m.ID != "box" {
		t.Errorf("node member %v", m)
	}
}

// rosterNode is a node that reports key and answers SyncRoster with what it
// is sent and extra.
type rosterNode struct {
	nodev1connect.UnimplementedSystemServiceHandler
	key   []byte
	extra []*rosterv1.Signed
}

func (f *rosterNode) GetInfo(context.Context, *nodev1.GetInfoRequest) (*nodev1.GetInfoResponse, error) {
	return &nodev1.GetInfoResponse{Info: &nodev1.NodeInfo{Build: "test-build", PublicKey: f.key}}, nil
}

func (f *rosterNode) SyncRoster(_ context.Context, req *nodev1.SyncRosterRequest) (*nodev1.SyncRosterResponse, error) {
	return &nodev1.SyncRosterResponse{Statements: append(req.Statements, f.extra...)}, nil
}

func (f *rosterNode) OpenControlBridge(ctx context.Context, _ nodev1connect.SystemServiceOpenControlBridgeServerStream) error {
	<-ctx.Done()
	return nil
}

func (f *rosterNode) Watch(ctx context.Context, _ *nodev1.WatchRequest, stream nodev1connect.EventServiceWatchServerStream) error {
	if err := stream.Send(&nodev1.WatchResponse{Event: &nodev1.Event{Kind: &nodev1.Event_Hello{Hello: &nodev1.Hello{Boot: "fake"}}}}); err != nil {
		return err
	}
	<-ctx.Done()
	return nil
}

func (f *rosterNode) handler() http.Handler {
	srv := connect.NewServer()
	nodev1connect.RegisterSystemServiceHandler(srv, f)
	nodev1connect.RegisterEventServiceHandler(srv, f)
	mux := http.NewServeMux()
	connecthttp.Mount(mux, srv)
	return mux
}

// waitRosterChanged waits for a RosterChanged event of the entry.
func waitRosterChanged(t *testing.T, sub *eventlog.Sub[*hubv1.Event]) {
	t.Helper()
	timeout := time.After(10 * time.Second)
	for {
		select {
		case ev := <-sub.C():
			if ev.GetRoster() != nil {
				return
			}
		case <-timeout:
			t.Fatal("no RosterChanged event")
		}
	}
}

// rosterHub runs a hub on cfg until the test ends.
func rosterHub(t *testing.T, cfg Config) *Hub {
	t.Helper()
	ctx, cancel := context.WithCancel(t.Context())
	t.Cleanup(cancel)
	h, err := New(ctx, cfg)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { h.Close() })
	return h
}

// TestRosterReset starts epoch 2 on the stopped root entry without a device:
// the roster no longer lists it and keeps the rest. It refuses while the hub
// runs, and on an entry that is not the root.
func TestRosterReset(t *testing.T) {
	dataDir := t.TempDir()
	ctx, cancel := context.WithCancel(t.Context())
	h, err := New(ctx, Config{DataDir: dataDir, NoLocalNode: true})
	if err != nil {
		t.Fatal(err)
	}
	for _, id := range []string{"phone", "laptop"} {
		_, key := newTestKey(t)
		if err := h.roster.Admit(&rosterv1.Member{Role: rosterv1.Role_ROLE_DEVICE, Id: id, PublicKey: key}); err != nil {
			t.Fatal(err)
		}
	}
	ln, err := h.ListenAdmin()
	if err != nil {
		t.Fatal(err)
	}
	admin := &http.Server{Handler: h.AdminHandler()}
	go admin.Serve(ln)
	if _, err := ResetRoster(dataDir, []string{"devices/phone"}, ""); err == nil {
		t.Error("reset while the hub runs")
	}
	admin.Close()
	cancel()
	h.Close()

	if _, err := ResetRoster(dataDir, []string{"devices/phone"}, "https://moved.example"); err != nil {
		t.Fatal(err)
	}
	h = rosterHub(t, Config{DataDir: dataDir, NoLocalNode: true})
	r := h.roster.Current()
	if r.Epoch != 2 {
		t.Errorf("epoch %d", r.Epoch)
	}
	if r.FindID(rosterv1.Role_ROLE_DEVICE, "phone") != nil {
		t.Error("the dropped device is on the roster")
	}
	if r.FindID(rosterv1.Role_ROLE_DEVICE, "laptop") == nil || !r.IsEntry(h.auth.PublicKeySPKI()) {
		t.Error("the roster lost members it kept")
	}
	for _, m := range r.Members(rosterv1.Role_ROLE_ENTRY) {
		if bytes.Equal(m.Proto.PublicKey, h.auth.PublicKeySPKI()) && m.Proto.Origin != "https://moved.example" {
			t.Errorf("the entry's origin is %q after moving", m.Proto.Origin)
		}
	}

	other := t.TempDir()
	if _, _, err := nodeauth.LoadOrCreateKey(filepath.Join(other, "identity.pem")); err != nil {
		t.Fatal(err)
	}
	st, err := store.Open(filepath.Join(other, "hub.db"))
	if err != nil {
		t.Fatal(err)
	}
	if err := st.SetMeta(rosterRootKey, h.auth.PublicKeySPKI()); err != nil {
		t.Fatal(err)
	}
	st.Close()
	if _, err := ResetRoster(other, nil, ""); err == nil {
		t.Error("an entry that is not the root started an epoch")
	}
}
