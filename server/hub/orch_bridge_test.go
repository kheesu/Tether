package hub

import (
	"context"
	"encoding/json"
	"errors"
	"net"
	"net/http"
	"path/filepath"
	"sync"
	"testing"
	"time"

	"connectrpc.com/connect/v2"
	"connectrpc.com/connect/v2/connecthttp"
	"golang.org/x/net/http2"
	"google.golang.org/protobuf/types/known/timestamppb"

	hubv1 "github.com/kheesu/tether/server/gen/tether/hub/v1"
	nodev1 "github.com/kheesu/tether/server/gen/tether/node/v1"
	"github.com/kheesu/tether/server/gen/tether/node/v1/nodev1connect"
	"github.com/kheesu/tether/server/hub/nodes"
	"github.com/kheesu/tether/server/internal/orch"
	"github.com/kheesu/tether/server/node/driver"
	"github.com/kheesu/tether/server/node/session"
	nodestore "github.com/kheesu/tether/server/node/store"
)

type fakeBridgeNode struct {
	nodev1connect.UnimplementedSessionServiceHandler
	nodev1connect.UnimplementedWorkspaceServiceHandler
	nodev1connect.UnimplementedAgentServiceHandler
	nodev1connect.UnimplementedSystemServiceHandler
	nodev1connect.UnimplementedEventServiceHandler

	mu            sync.Mutex
	calls         []string
	nextTurnSeq   int64
	lastWatchReq  *nodev1.WatchSessionRequest
	lastUnwatch   *nodev1.UnwatchSessionRequest
	lastDelivered *nodev1.DeliverWatchNoticeRequest
	deliverErr    error
	watches       []*nodev1.SessionWatch
	summaries     map[string]*nodev1.Session
	listSessions  []*nodev1.Session
	lastUpdate    *nodev1.UpdateSessionRequest
}

func (f *fakeBridgeNode) GetInfo(context.Context, *nodev1.GetInfoRequest) (*nodev1.GetInfoResponse, error) {
	return &nodev1.GetInfoResponse{Info: &nodev1.NodeInfo{Hostname: "peer-1", Build: "test-build"}}, nil
}

func (f *fakeBridgeNode) GetSettings(context.Context, *nodev1.GetSettingsRequest) (*nodev1.GetSettingsResponse, error) {
	return &nodev1.GetSettingsResponse{Settings: &nodev1.NodeSettings{}}, nil
}

func (f *fakeBridgeNode) OpenControlBridge(ctx context.Context, stream nodev1connect.SystemServiceOpenControlBridgeServerStream) error {
	<-ctx.Done()
	return nil
}

func (f *fakeBridgeNode) Watch(ctx context.Context, _ *nodev1.WatchRequest, stream nodev1connect.EventServiceWatchServerStream) error {
	if err := stream.Send(&nodev1.WatchResponse{Event: &nodev1.Event{Kind: &nodev1.Event_Hello{Hello: &nodev1.Hello{Resumed: true, Boot: "fake"}}}}); err != nil {
		return err
	}
	<-ctx.Done()
	return nil
}

func (f *fakeBridgeNode) ListWorkspaces(context.Context, *nodev1.ListWorkspacesRequest) (*nodev1.ListWorkspacesResponse, error) {
	return &nodev1.ListWorkspacesResponse{
		Workspaces: []*nodev1.Workspace{{Name: "workspaces/w1", Title: "app", Path: "/tmp/app"}},
	}, nil
}

func (f *fakeBridgeNode) ListAgents(context.Context, *nodev1.ListAgentsRequest) (*nodev1.ListAgentsResponse, error) {
	return &nodev1.ListAgentsResponse{
		Agents: []*nodev1.Agent{{Id: "claude", Title: "Claude", DefaultModel: "default", DefaultMode: "default"}},
	}, nil
}

func (f *fakeBridgeNode) CreateSession(_ context.Context, req *nodev1.CreateSessionRequest) (*nodev1.CreateSessionResponse, error) {
	f.mu.Lock()
	f.calls = append(f.calls, "CreateSession:"+req.Text)
	f.mu.Unlock()
	return &nodev1.CreateSessionResponse{
		Session: &nodev1.Session{
			Name:      "sessions/child-remote",
			Workspace: req.Workspace,
			Agent:     req.Agent,
			Title:     req.Title,
		},
	}, nil
}

func (f *fakeBridgeNode) SendMessage(_ context.Context, req *nodev1.SendMessageRequest) (*nodev1.SendMessageResponse, error) {
	f.mu.Lock()
	f.nextTurnSeq++
	seq := f.nextTurnSeq
	f.calls = append(f.calls, "SendMessage:"+req.Session)
	f.mu.Unlock()
	return &nodev1.SendMessageResponse{TurnSeq: seq}, nil
}

func (f *fakeBridgeNode) WatchSession(_ context.Context, req *nodev1.WatchSessionRequest) (*nodev1.WatchSessionResponse, error) {
	f.mu.Lock()
	f.calls = append(f.calls, "WatchSession:"+req.Session)
	f.lastWatchReq = req
	f.mu.Unlock()
	return &nodev1.WatchSessionResponse{
		WatchId: "w-remote-1",
		State:   nodev1.WatchRegistrationState_WATCH_REGISTRATION_STATE_WATCHING,
	}, nil
}

func (f *fakeBridgeNode) UnwatchSession(_ context.Context, req *nodev1.UnwatchSessionRequest) (*nodev1.UnwatchSessionResponse, error) {
	f.mu.Lock()
	f.calls = append(f.calls, "UnwatchSession:"+req.Session)
	f.lastUnwatch = req
	f.mu.Unlock()
	return &nodev1.UnwatchSessionResponse{Removed: true}, nil
}

func (f *fakeBridgeNode) ListWatches(_ context.Context, _ *nodev1.ListWatchesRequest) (*nodev1.ListWatchesResponse, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	return &nodev1.ListWatchesResponse{Watches: f.watches}, nil
}

func (f *fakeBridgeNode) DeliverWatchNotice(_ context.Context, req *nodev1.DeliverWatchNoticeRequest) (*nodev1.DeliverWatchNoticeResponse, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.deliverErr != nil {
		return nil, f.deliverErr
	}
	f.lastDelivered = req
	return &nodev1.DeliverWatchNoticeResponse{Busy: false}, nil
}

func (f *fakeBridgeNode) ReadSessionSummary(_ context.Context, req *nodev1.ReadSessionSummaryRequest) (*nodev1.ReadSessionSummaryResponse, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	s, ok := f.summaries[req.Session]
	if !ok {
		return nil, connect.NewError(connect.CodeNotFound, "session not found")
	}
	return &nodev1.ReadSessionSummaryResponse{Session: s}, nil
}

func (f *fakeBridgeNode) UpdateSession(_ context.Context, req *nodev1.UpdateSessionRequest) (*nodev1.UpdateSessionResponse, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.lastUpdate = req
	f.calls = append(f.calls, "UpdateSession:"+req.Name)
	return &nodev1.UpdateSessionResponse{Session: &nodev1.Session{Name: req.Name}}, nil
}

func (f *fakeBridgeNode) ListSessions(context.Context, *nodev1.ListSessionsRequest) (*nodev1.ListSessionsResponse, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	return &nodev1.ListSessionsResponse{Sessions: f.listSessions}, nil
}

type pipeDialer struct{ handler http.Handler }

func (d pipeDialer) Transport() string { return "pipe" }
func (d pipeDialer) Reset()            {}

func (d pipeDialer) Dial(_ context.Context, _ func(string)) (*nodes.Link, error) {
	clientConn, serverConn := net.Pipe()
	h2s := &http2.Server{}
	go h2s.ServeConn(serverConn, &http2.ServeConnOpts{Handler: d.handler})
	return &nodes.Link{Conn: clientConn, Build: "test-build"}, nil
}

// bridgeHub returns a hub with no nodes, and addPeer, which adds fake as
// node "peer" and waits until it is online.
func bridgeHub(t *testing.T) (h *Hub, fake *fakeBridgeNode, addPeer func()) {
	fake = &fakeBridgeNode{}
	srv := connect.NewServer()
	nodev1connect.RegisterSessionServiceHandler(srv, fake)
	nodev1connect.RegisterWorkspaceServiceHandler(srv, fake)
	nodev1connect.RegisterAgentServiceHandler(srv, fake)
	nodev1connect.RegisterSystemServiceHandler(srv, fake)
	nodev1connect.RegisterEventServiceHandler(srv, fake)
	mux := http.NewServeMux()
	connecthttp.Mount(mux, srv)

	onlineCh := make(chan struct{}, 1)
	reg := nodes.NewRegistry(func(ev *hubv1.Event) {
		if ev.GetNode().GetNode().GetState() == hubv1.NodeState_NODE_STATE_ONLINE {
			select {
			case onlineCh <- struct{}{}:
			default:
			}
		}
	}, nil)
	t.Cleanup(reg.Close)
	addPeer = func() {
		reg.Add(t.Context(), "peer", "Peer", pipeDialer{handler: mux})
		select {
		case <-onlineCh:
		case <-time.After(5 * time.Second):
			t.Fatal("fake peer node did not come online")
		}
	}
	return &Hub{nodes: reg}, fake, addPeer
}

func TestHandleBridgeCallCrossNodeWatchFlow(t *testing.T) {
	h, fake, addPeer := bridgeHub(t)
	addPeer()
	ctx := t.Context()

	// 1. Cross-node delegate.start --watch MUST SendMessage before WatchSession with armed_turn = turn_seq.
	delPayload, _ := json.Marshal(orch.DelegateStartRequest{
		TargetNode:    "peer",
		Agent:         "claude",
		Task:          "audit code",
		Watch:         true,
		Note:          "remote-note",
		CallerNodeID:  "local",
		CallerSession: "sessions/parent-1",
	})
	raw, err := h.handleBridgeCall(ctx, "local", orch.MethodDelegateStart, delPayload)
	if err != nil {
		t.Fatalf("delegate.start: %v", err)
	}
	var delRes orch.DelegateStartResponse
	if err := json.Unmarshal(raw, &delRes); err != nil {
		t.Fatal(err)
	}
	if delRes.WatchID != "w-remote-1" || delRes.WatchState != "watching" {
		t.Fatalf("delegate response = %+v", delRes)
	}
	fake.mu.Lock()
	wantOrder := []string{"CreateSession:", "SendMessage:sessions/child-remote", "WatchSession:sessions/child-remote"}
	if len(fake.calls) != len(wantOrder) || fake.calls[0] != wantOrder[0] || fake.calls[1] != wantOrder[1] || fake.calls[2] != wantOrder[2] {
		t.Fatalf("delegate call order = %v, want %v", fake.calls, wantOrder)
	}
	if fake.lastWatchReq.ArmedTurn != 1 || fake.lastWatchReq.NotifyNodeId != "local" || fake.lastWatchReq.Note != "remote-note" {
		t.Fatalf("delegate watch req = %+v", fake.lastWatchReq)
	}
	fake.calls = nil
	fake.mu.Unlock()

	// 2. Cross-node thread.send --watch passes SendMessageResponse.TurnSeq into WatchSession.ArmedTurn.
	sendPayload, _ := json.Marshal(orch.ThreadSendRequest{
		TargetNode:    "peer",
		Session:       "sessions/child-remote",
		Text:          "follow up",
		Watch:         true,
		Note:          "step-2",
		CallerSession: "sessions/parent-1",
	})
	if _, err := h.handleBridgeCall(ctx, "local", orch.MethodThreadSend, sendPayload); err != nil {
		t.Fatalf("thread.send: %v", err)
	}
	fake.mu.Lock()
	if len(fake.calls) != 2 || fake.calls[0] != "SendMessage:sessions/child-remote" || fake.calls[1] != "WatchSession:sessions/child-remote" {
		t.Fatalf("send call order = %v", fake.calls)
	}
	if fake.lastWatchReq.ArmedTurn != 2 || fake.lastWatchReq.Note != "step-2" {
		t.Fatalf("send watch req = %+v, want armed_turn=2", fake.lastWatchReq)
	}
	fake.mu.Unlock()

	// 3. Cross-node thread.watches maps armedTurn, delivered, undeliveredSince.
	ts := time.Date(2026, 12, 2, 13, 0, 0, 0, time.UTC)
	fake.mu.Lock()
	fake.watches = []*nodev1.SessionWatch{{
		Id:               "w-remote-1",
		Session:          "sessions/child-remote",
		NotifyNodeId:     "local",
		NotifySession:    "sessions/parent-1",
		Status:           "watching",
		ArmedTurn:        2,
		Delivered:        "needs_input:p1",
		UndeliveredSince: timestamppb.New(ts),
	}}
	fake.mu.Unlock()
	watchesPayload, _ := json.Marshal(orch.ThreadWatchesRequest{CallerNodeID: "local", CallerSession: "sessions/parent-1"})
	raw, err = h.handleBridgeCall(ctx, "local", orch.MethodThreadWatches, watchesPayload)
	if err != nil {
		t.Fatalf("thread.watches: %v", err)
	}
	var watchesRes orch.ThreadWatchesResponse
	if err := json.Unmarshal(raw, &watchesRes); err != nil {
		t.Fatal(err)
	}
	if len(watchesRes.Watches) != 1 || watchesRes.Watches[0].ArmedTurn != 2 || watchesRes.Watches[0].Delivered != "needs_input:p1" || watchesRes.Watches[0].UndeliveredSince != "2026-12-02T13:00:00Z" {
		t.Fatalf("watchesRes = %+v", watchesRes.Watches)
	}

	// 4. Cross-node watch.deliver forwards Detail and WATCH_OUTCOME_STALLED.
	deliverPayload, _ := json.Marshal(orch.WatchDeliverRequest{
		TargetNode:    "peer",
		TargetSession: "sessions/parent-1",
		Callbacks: []orch.WatchCallback{{
			NodeID:  "local",
			Session: "sessions/child-1",
			Title:   "Long task",
			Agent:   "claude",
			Outcome: int32(nodev1.WatchOutcome_WATCH_OUTCOME_STALLED),
			Note:    "user-note",
			Detail:  "15 分钟没有新进展",
		}},
	})
	if _, err := h.handleBridgeCall(ctx, "local", orch.MethodWatchDeliver, deliverPayload); err != nil {
		t.Fatalf("watch.deliver: %v", err)
	}
	fake.mu.Lock()
	if fake.lastDelivered == nil || len(fake.lastDelivered.Callbacks) != 1 {
		t.Fatalf("lastDelivered = %+v", fake.lastDelivered)
	}
	gotCB := fake.lastDelivered.Callbacks[0]
	if gotCB.Outcome != nodev1.WatchOutcome_WATCH_OUTCOME_STALLED || gotCB.Note != "user-note" || gotCB.Detail != "15 分钟没有新进展" {
		t.Fatalf("forwarded callback = %+v", gotCB)
	}
	fake.mu.Unlock()

	// 5. Cross-node thread.unwatch forwards to UnwatchSession.
	unwatchPayload, _ := json.Marshal(orch.ThreadUnwatchRequest{
		TargetNode:    "peer",
		Session:       "sessions/child-remote",
		CallerSession: "sessions/parent-1",
	})
	raw, err = h.handleBridgeCall(ctx, "local", orch.MethodThreadUnwatch, unwatchPayload)
	if err != nil {
		t.Fatalf("thread.unwatch: %v", err)
	}
	var unwatchRes orch.ThreadUnwatchResponse
	if err := json.Unmarshal(raw, &unwatchRes); err != nil || !unwatchRes.Removed {
		t.Fatalf("unwatchRes = %+v err=%v", unwatchRes, err)
	}
	fake.mu.Lock()
	if fake.lastUnwatch == nil || fake.lastUnwatch.Session != "sessions/child-remote" || fake.lastUnwatch.NotifyNodeId != "local" || fake.lastUnwatch.NotifySession != "sessions/parent-1" {
		t.Fatalf("lastUnwatch = %+v", fake.lastUnwatch)
	}
	fake.mu.Unlock()
}

type staticWorkspace string

func (w staticWorkspace) Path(string) (string, error) { return string(w), nil }

// idleDriver is an agent whose sessions never start a turn.
type idleDriver struct{}

func (idleDriver) Agent(context.Context) *nodev1.Agent { return &nodev1.Agent{Id: "idle"} }
func (idleDriver) Probe(context.Context) (*nodev1.Agent, error) {
	return &nodev1.Agent{Models: []*nodev1.AgentModel{{Id: "m"}}, DefaultModel: "m"}, nil
}
func (idleDriver) Start(context.Context, driver.Spec) (driver.Conn, error) {
	return nil, errors.ErrUnsupported
}
func (idleDriver) Interactive() []string { return nil }

// TestWatchDeliveryRetriesAbsentTargetNode has a node's watch notify a
// session on "peer": while "peer" is missing from the hub the watch keeps
// retrying, and once it is back the notice arrives. A notice for a session
// "peer" does not have makes its watch undeliverable at once.
func TestWatchDeliveryRetriesAbsentTargetNode(t *testing.T) {
	h, fake, addPeer := bridgeHub(t)
	st, err := nodestore.Open(filepath.Join(t.TempDir(), "state.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { st.Close() })
	mgr, err := session.NewManager(t.Context(), st, func(*nodev1.Event) {}, staticWorkspace(t.TempDir()), nil, map[string]driver.Driver{"idle": idleDriver{}}, []string{"idle"})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(mgr.Close)
	mgr.SetRemoteWatchDeliverer(func(ctx context.Context, node, target string, _ []*nodev1.WatchCallback) (bool, error) {
		payload, _ := json.Marshal(orch.WatchDeliverRequest{TargetNode: node, TargetSession: target})
		_, err := h.handleBridgeCall(ctx, "worker", orch.MethodWatchDeliver, payload)
		return false, err
	})
	// notify arms a watch on a new session for the notify session on "peer"
	// and deletes the watched session, which fires the watch.
	notify := func(notifySession string) *nodev1.SessionWatch {
		s, err := mgr.Create(t.Context(), &nodev1.CreateSessionRequest{Workspace: "workspaces/w1", Agent: "idle"})
		if err != nil {
			t.Fatal(err)
		}
		if _, err := mgr.Watch(t.Context(), &nodev1.WatchSessionRequest{Session: s.Name, NotifyNodeId: "peer", NotifySession: notifySession, ArmedTurn: 1}); err != nil {
			t.Fatal(err)
		}
		if err := mgr.Delete(t.Context(), s.Name, false); err != nil {
			t.Fatal(err)
		}
		var w *nodev1.SessionWatch
		eventually(t, "a delivery attempt", func() bool {
			ws := mgr.ListWatches(notifySession)
			w = ws[0]
			return w.UndeliveredSince != nil
		})
		return w
	}

	if w := notify("sessions/parent-1"); w.Status != "watching" {
		t.Fatalf("watch %v while peer is absent, want watching", w)
	}
	addPeer()
	eventually(t, "the notice", func() bool {
		fake.mu.Lock()
		defer fake.mu.Unlock()
		return fake.lastDelivered.GetSession() == "sessions/parent-1"
	})

	fake.mu.Lock()
	fake.deliverErr = connect.NewError(connect.CodeNotFound, "session deleted")
	fake.mu.Unlock()
	if w := notify("sessions/deleted-parent"); w.Status != "undeliverable" {
		t.Fatalf("watch %v for a missing session, want undeliverable", w)
	}
}

func TestCrossNodeThreadArchiveAndList(t *testing.T) {
	h, fake, addPeer := bridgeHub(t)
	addPeer()

	fake.mu.Lock()
	fake.summaries = map[string]*nodev1.Session{
		"sessions/own": {
			Name:   "sessions/own",
			State:  nodev1.SessionState_SESSION_STATE_IDLE,
			Parent: &nodev1.SessionParent{NodeId: "local", Session: "sessions/parent-1"},
		},
		"sessions/other-node": {
			Name:   "sessions/other-node",
			State:  nodev1.SessionState_SESSION_STATE_IDLE,
			Parent: &nodev1.SessionParent{NodeId: "other", Session: "sessions/parent-1"},
		},
		"sessions/running": {
			Name:   "sessions/running",
			State:  nodev1.SessionState_SESSION_STATE_RUNNING,
			Parent: &nodev1.SessionParent{NodeId: "local", Session: "sessions/parent-1"},
		},
	}
	fake.listSessions = []*nodev1.Session{
		{Name: "sessions/active", Title: "active"},
		{Name: "sessions/archived", Title: "archived", ArchiveTime: timestamppb.Now()},
	}
	fake.mu.Unlock()

	call := func(sess string) error {
		payload, _ := json.Marshal(orch.ThreadArchiveRequest{
			TargetNode:    "peer",
			Session:       sess,
			CallerNodeID:  "local",
			CallerSession: "sessions/parent-1",
		})
		_, err := h.handleBridgeCall(t.Context(), "local", orch.MethodThreadArchive, payload)
		return err
	}

	if err := call("sessions/own"); err != nil {
		t.Fatalf("own child archive failed: %v", err)
	}
	fake.mu.Lock()
	if fake.lastUnwatch == nil || fake.lastUnwatch.Session != "sessions/own" || fake.lastUnwatch.NotifyNodeId != "local" {
		t.Fatalf("lastUnwatch = %+v", fake.lastUnwatch)
	}
	if fake.lastUpdate == nil || fake.lastUpdate.Name != "sessions/own" || !fake.lastUpdate.GetArchived() {
		t.Fatalf("lastUpdate = %+v", fake.lastUpdate)
	}
	fake.mu.Unlock()

	if err := call("sessions/other-node"); connect.CodeOf(err) != connect.CodePermissionDenied {
		t.Fatalf("other-node err = %v, want PermissionDenied", err)
	}
	if err := call("sessions/running"); connect.CodeOf(err) != connect.CodeFailedPrecondition {
		t.Fatalf("running err = %v, want FailedPrecondition", err)
	}

	listPayload, _ := json.Marshal(orch.ThreadListRequest{TargetNode: "peer"})
	raw, err := h.handleBridgeCall(t.Context(), "local", orch.MethodThreadList, listPayload)
	if err != nil {
		t.Fatalf("thread.list: %v", err)
	}
	var listed orch.ThreadListResponse
	if err := json.Unmarshal(raw, &listed); err != nil {
		t.Fatal(err)
	}
	if len(listed.Threads) != 1 || listed.Threads[0].Session != "sessions/active" {
		t.Fatalf("thread.list = %+v, want only sessions/active", listed.Threads)
	}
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
