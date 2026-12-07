package hub_test

import (
	"bytes"
	"context"
	"io"
	"net"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"
	"time"

	"connectrpc.com/connect/v2"
	"connectrpc.com/connect/v2/connecthttp"
	"golang.org/x/net/http2"

	hubv1 "github.com/kheesu/tether/server/gen/tether/hub/v1"
	"github.com/kheesu/tether/server/gen/tether/hub/v1/hubv1connect"
	nodev1 "github.com/kheesu/tether/server/gen/tether/node/v1"
	"github.com/kheesu/tether/server/gen/tether/node/v1/nodev1connect"
	rosterv1 "github.com/kheesu/tether/server/gen/tether/roster/v1"
	"github.com/kheesu/tether/server/hub"
	"github.com/kheesu/tether/server/internal/nodeauth"
	"github.com/kheesu/tether/server/internal/roster"
	"github.com/kheesu/tether/server/node"
)

// TestTwoEntries runs entry A, with its local node and an origin, and entry
// B, which joins A's roster, with a node that joins through B
// (decentralization-spec S14, P1c): the node reaches both entries, A's
// ticket signs in at B, and with A down B carries on the node's events, an
// approval and a delegation. B's removals reach A once it is back, and the
// removed node.
func TestTwoEntries(t *testing.T) {
	bin := tools(t)
	a := startHub(t, bin, hub.Config{Origin: freeOrigin(t)})
	waitFor(t, a.events, "A's local node online", nodeOnline("nodes/"+a.local))
	_, root, err := nodeauth.LoadKey(filepath.Join(a.dataDir, "identity.pem"))
	if err != nil {
		t.Fatal(err)
	}
	aLocal := node.Layout{Root: a.cfg.Local.Root}
	_, aLocalKey, err := nodeauth.LoadKey(aLocal.Key())
	if err != nil {
		t.Fatal(err)
	}
	// B joins with the roster A holds, which must list A's local node for
	// B to take it in: once the node holds its admission, A signed it.
	eventually(t, "A's roster to list its local node", func() bool {
		return heldRoster(t, aLocal, root).FindKey(rosterv1.Role_ROLE_NODE, aLocalKey) != nil
	})
	_, doomed := pairDevice(t, a, "doomed")

	bDir, bOrigin := joinEntry(t, a)
	b := runHub(t, hub.Config{DataDir: bDir, Origin: bOrigin, NoLocalNode: true})
	// The ticket A issued signs in at B (S10).
	b.token = a.token
	if _, err := hubv1connect.NewAuthServiceClient(b.client("")).Me(b.ctx, &hubv1.MeRequest{}); err != nil {
		t.Fatalf("A's ticket at B: %v", err)
	}
	b.events = watch(t, b.ctx, hubv1connect.NewEventServiceClient(b.client("")), &hubv1.WatchRequest{})
	eventually(t, "A's local node online at B", func() bool { return online(t, b, a.local) })

	// A node joins through B, which is not the roster's root, and reaches
	// both entries.
	nLayout := node.Layout{Root: t.TempDir()}
	entries := joinNode(t, b, nLayout)
	bNodes := hubv1connect.NewNodeServiceClient(b.client(""))
	if !bytes.Equal(entries.Root, root) {
		t.Error("entries.json pins another root than A's key")
	}
	n := entries.Bootstrap.NodeID
	_, nKey, err := nodeauth.LoadKey(nLayout.Key())
	if err != nil {
		t.Fatal(err)
	}
	serveNode(t, bin, nLayout)
	nHello := waitFor(t, a.events, "the node's hello at A", nodeHello("nodes/"+n)).GetNodeEvent().GetEvent()
	waitFor(t, b.events, "the node's hello at B", nodeHello("nodes/"+n))

	// A session started through A waits for approval when A stops. The
	// client watches B from its cursor into the node's events, which go on,
	// and approves through B.
	name := createSession(t, a, n, "please run it")
	var prompt string
	pending := waitFor(t, a.events, "pending prompt", func(ev *hubv1.Event) bool {
		for _, it := range ev.GetNodeEvent().GetEvent().GetItems().GetUpsert() {
			if it.GetPrompt().GetState() == nodev1.PromptState_PROMPT_STATE_PENDING {
				prompt = it.Id
				return true
			}
		}
		return false
	}).GetNodeEvent().GetEvent()
	a.stop()
	events := watch(t, b.ctx, hubv1connect.NewEventServiceClient(b.client("")), &hubv1.WatchRequest{
		Nodes: map[string]*hubv1.Cursor{"nodes/" + n: {Boot: nHello.GetHello().Boot, Seq: pending.Seq}},
	})
	if hello := waitFor(t, events, "the node's hello", nodeHello("nodes/"+n)).GetNodeEvent().GetEvent().GetHello(); !hello.Resumed {
		t.Fatalf("the node's hello %v at B, want resumed", hello)
	}
	if _, err := nodev1connect.NewSessionServiceClient(b.client("/nodes/"+n)).AnswerPrompt(b.ctx, &nodev1.AnswerPromptRequest{Session: name, Item: prompt, Option: "allow"}); err != nil {
		t.Fatal(err)
	}
	waitFor(t, events, "the approved turn's end", turnEnded(name))

	// With A down, A's local node delegates to the node: the call goes out
	// over B's bridge, and so does the node's report back.
	parent := createSession(t, b, a.local, "tether-cli: delegate start --node "+n+" --agent claude --task-name Child --watch --task hello")
	waitFor(t, b.events, "the delegating turn's end", turnEnded(parent))
	view, err := nodev1connect.NewSessionServiceClient(b.client("/nodes/"+a.local)).GetSessionView(b.ctx, &nodev1.GetSessionViewRequest{Name: parent})
	if err != nil {
		t.Fatal(err)
	}
	for _, it := range view.Items {
		if text := it.GetText().GetText(); strings.HasPrefix(text, "cli-err:") {
			t.Fatalf("delegation through B: %s", text)
		}
	}
	waitFor(t, b.events, "the child's report", func(ev *hubv1.Event) bool {
		items := ev.GetNodeEvent().GetEvent().GetItems()
		for _, it := range items.GetUpsert() {
			if cbs := it.GetUser().GetWatchCallbacks(); items.GetSession() == parent && len(cbs) > 0 {
				return cbs[0].Title == "Child" && cbs[0].Outcome == nodev1.WatchOutcome_WATCH_OUTCOME_COMPLETED
			}
		}
		return false
	})

	// B removes a device while A is down. Back, A learns of it from a node,
	// cuts the device off and refuses its ticket.
	if _, err := b.admin.RevokeDevice(b.ctx, &hubv1.RevokeDeviceRequest{Name: doomed.Device.Name}); err != nil {
		t.Fatal(err)
	}
	a = a.restart(t)
	doomedAtA := client(a.url, doomed.Token)
	ctx, cancel := context.WithTimeout(a.ctx, 15*time.Second)
	defer cancel()
	if stream, err := hubv1connect.NewEventServiceClient(doomedAtA).Watch(ctx, &hubv1.WatchRequest{}); err == nil {
		for err == nil {
			_, err = stream.Receive()
		}
	}
	if ctx.Err() != nil {
		t.Fatal("the removed device still watches A")
	}
	if _, err := hubv1connect.NewNodeServiceClient(doomedAtA).ListNodes(a.ctx, &hubv1.ListNodesRequest{}); connect.CodeOf(err) != connect.CodeUnauthenticated {
		t.Errorf("the removed device's ticket at A: %v", err)
	}

	// B removes the node. Both entries let it go, and the removal reaches
	// the node, which stops connecting to them.
	if _, err := bNodes.RemoveNode(b.ctx, &hubv1.RemoveNodeRequest{Name: "nodes/" + n}); err != nil {
		t.Fatal(err)
	}
	removed := func(ev *hubv1.Event) bool { return ev.GetNodeRemoved().GetName() == "nodes/"+n }
	waitFor(t, b.events, "the node's removal at B", removed)
	waitFor(t, a.events, "the node's removal at A", removed)
	eventually(t, "the node to hold its removal", func() bool {
		return heldRoster(t, nLayout, root).FindKey(rosterv1.Role_ROLE_NODE, nKey) == nil
	})

	// A's local node is on A's list once, not again as a reverse node that
	// dialed A's origin.
	list, err := hubv1connect.NewNodeServiceClient(a.client("")).ListNodes(a.ctx, &hubv1.ListNodesRequest{})
	if err != nil {
		t.Fatal(err)
	}
	var local []*hubv1.Node
	for _, nd := range list.Nodes {
		if nd.Name == "nodes/"+a.local {
			local = append(local, nd)
		}
	}
	if len(local) != 1 || local[0].Kind != hubv1.NodeKind_NODE_KIND_LOCAL {
		t.Errorf("A lists its local node as %v", local)
	}
}

// freeOrigin returns the origin of a loopback port that is free now, for an
// entry the roster lists before it serves.
func freeOrigin(t *testing.T) string {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer ln.Close()
	return "http://" + ln.Addr().String()
}

// joinEntry joins a new entry to a's roster, approved on a, and returns its
// data directory and origin for the test to run it with.
func joinEntry(t *testing.T, a *testHub) (dir, origin string) {
	t.Helper()
	dir, origin = t.TempDir(), freeOrigin(t)
	codes := make(approveCode, 1)
	joined := make(chan error, 1)
	go func() { joined <- hub.JoinEntry(a.ctx, dir, a.url, origin, codes) }()
	var code string
	select {
	case code = <-codes:
	case err := <-joined:
		t.Fatalf("entry join ended before its code: %v", err)
	}
	if _, err := hubv1connect.NewNodeServiceClient(a.client("")).DecideNodeEnrollment(a.ctx, &hubv1.DecideNodeEnrollmentRequest{Enrollment: code, Code: code, Approve: true}); err != nil {
		t.Fatal(err)
	}
	if err := <-joined; err != nil {
		t.Fatal(err)
	}
	return dir, origin
}

// joinNode joins the node of layout through th, approved there, and returns
// the entries it keeps.
func joinNode(t *testing.T, th *testHub, layout node.Layout) node.Entries {
	t.Helper()
	codes := make(chan string, 1)
	joined := make(chan error, 1)
	var entries node.Entries
	go func() {
		var err error
		entries, err = node.Join(th.ctx, layout, node.JoinOptions{
			HubURL: th.url, Title: "box", Out: io.Discard,
			OnCode: func(code, _ string) { codes <- code },
		})
		joined <- err
	}()
	var code string
	select {
	case code = <-codes:
	case err := <-joined:
		t.Fatalf("node join ended before its code: %v", err)
	}
	if _, err := hubv1connect.NewNodeServiceClient(th.client("")).DecideNodeEnrollment(th.ctx, &hubv1.DecideNodeEnrollmentRequest{Enrollment: code, Code: code, Approve: true}); err != nil {
		t.Fatal(err)
	}
	if err := <-joined; err != nil {
		t.Fatal(err)
	}
	return entries
}

// approveCode takes the output of an entry join and hands over the code it
// prints for the owner to approve.
type approveCode chan string

var approveLine = regexp.MustCompile(`tether-hub approve (\d{6})`)

func (c approveCode) Write(p []byte) (int, error) {
	if m := approveLine.FindSubmatch(p); m != nil {
		c <- string(m[1])
	}
	return len(p), nil
}

// serveNode runs the node daemon of layout until the test ends and returns its PID.
func serveNode(t *testing.T, bin string, layout node.Layout) int {
	t.Helper()
	log, err := os.Create(layout.Log())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { log.Close() })
	cmd := exec.Command(filepath.Join(bin, "tether-node"+exe), "serve", "--root", layout.Root)
	cmd.Stdout, cmd.Stderr = log, log
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	// Reaped at once, the daemon leaves no zombie for stopDaemon to wait on.
	go cmd.Wait()
	t.Cleanup(func() { stopDaemon(t, layout) })
	return cmd.Process.Pid
}

// heldRoster evaluates the roster the node daemon of layout holds under
// root, asked on its owner socket.
func heldRoster(t *testing.T, layout node.Layout, root []byte) *roster.Roster {
	t.Helper()
	conn, err := net.Dial("unix", layout.Socket())
	if err != nil {
		t.Fatal(err)
	}
	cc, err := (&http2.Transport{AllowHTTP: true}).NewClientConn(conn)
	if err != nil {
		t.Fatal(err)
	}
	defer cc.Close()
	system := nodev1connect.NewSystemServiceClient(connect.NewClient(connecthttp.NewTransport(&http.Client{Transport: cc}, "http://node")))
	res, err := system.SyncRoster(t.Context(), &nodev1.SyncRosterRequest{Root: root})
	if err != nil {
		t.Fatal(err)
	}
	set := roster.NewSet()
	if _, _, err := set.Merge(res.Statements); err != nil {
		t.Fatal(err)
	}
	return roster.Evaluate(root, set)
}

// online tells whether the entry lists node id online.
func online(t *testing.T, th *testHub, id string) bool {
	t.Helper()
	list, err := hubv1connect.NewNodeServiceClient(th.client("")).ListNodes(th.ctx, &hubv1.ListNodesRequest{})
	if err != nil {
		t.Fatal(err)
	}
	return slices.ContainsFunc(list.Nodes, func(n *hubv1.Node) bool {
		return n.Name == "nodes/"+id && n.State == hubv1.NodeState_NODE_STATE_ONLINE
	})
}

// eventually waits up to 10 seconds for cond.
func eventually(t *testing.T, what string, cond func() bool) {
	t.Helper()
	for deadline := time.Now().Add(10 * time.Second); !cond(); time.Sleep(25 * time.Millisecond) {
		if time.Now().After(deadline) {
			t.Fatalf("timed out waiting for %s", what)
		}
	}
}
