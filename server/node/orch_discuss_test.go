package node

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"sync"
	"testing"

	"connectrpc.com/connect/v2"

	nodev1 "github.com/1molchuan/trizano/server/gen/trizano/node/v1"
	"github.com/1molchuan/trizano/server/internal/orch"
	"github.com/1molchuan/trizano/server/node/driver"
	"github.com/1molchuan/trizano/server/node/session"
)

func TestDiscussStopRejectsNonDiscussionSession(t *testing.T) {
	root := t.TempDir()
	wsDir := t.TempDir()
	log := newAgentLog()
	n := openNode(t, root, log)
	defer n.Close()

	ws, err := n.workspaces.create(wsDir, "ws", "")
	if err != nil {
		t.Fatal(err)
	}
	normal, err := n.sessions.Create(t.Context(), &nodev1.CreateSessionRequest{
		Workspace: ws.Name,
		Agent:     "one",
		Title:     "regular",
	})
	if err != nil {
		t.Fatal(err)
	}

	body, _ := json.Marshal(orch.DiscussStopRequest{Session: normal.Name})
	h := orchHandler{n: n}
	_, err = h.dispatch(t.Context(), session.CallerClaims{
		Session: normal.Name,
	}, orch.MethodDiscussStop, bytes.NewReader(body))
	if connect.CodeOf(err) != connect.CodeInvalidArgument {
		t.Fatalf("discuss.stop on non-discussion session = %v, want CodeInvalidArgument", err)
	}
}

func TestOrchForbidsMutationsForReadOnlyAndDiscussionParticipants(t *testing.T) {
	root := t.TempDir()
	wsDir := t.TempDir()
	log := newAgentLog()
	n := openNode(t, root, log)
	defer n.Close()

	ws, err := n.workspaces.create(wsDir, "ws", "")
	if err != nil {
		t.Fatal(err)
	}
	target, err := n.sessions.Create(t.Context(), &nodev1.CreateSessionRequest{
		Workspace: ws.Name,
		Agent:     "one",
		Title:     "target",
	})
	if err != nil {
		t.Fatal(err)
	}
	readOnlySess, err := n.sessions.Create(t.Context(), &nodev1.CreateSessionRequest{
		Workspace: ws.Name,
		Agent:     "one",
		Title:     "readonly-caller",
		ReadOnly:  true,
	})
	if err != nil {
		t.Fatal(err)
	}
	// Create a discussion room (idle) and a child session whose parent is that room
	// (even with ReadOnly=false, e.g., an editable review participant).
	room, err := n.sessions.Create(t.Context(), &nodev1.CreateSessionRequest{
		Workspace: ws.Name,
		Agent:     session.DiscussionAgentID,
		Title:     "room",
		Discussion: &nodev1.DiscussionConfig{
			Preset: "committee",
			Participants: []*nodev1.DiscussionParticipant{
				{Id: "p1", Name: "A", Agent: "one", Role: "member"},
				{Id: "p2", Name: "B", Agent: "one", Role: "member"},
			},
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	participantSess, err := n.sessions.Create(t.Context(), &nodev1.CreateSessionRequest{
		Workspace: ws.Name,
		Agent:     "one",
		Title:     "discussion-child",
		ReadOnly:  false,
		Parent: &nodev1.SessionParent{
			NodeId:  n.sessions.LocalNodeID(),
			Session: room.Name,
		},
	})
	if err != nil {
		t.Fatal(err)
	}

	h := orchHandler{n: n}
	mutations := []struct {
		method string
		body   any
	}{
		{orch.MethodDelegateStart, orch.DelegateStartRequest{Agent: "one", Task: "do something"}},
		{orch.MethodDiscussStart, orch.DiscussStartRequest{Topic: "topic"}},
		{orch.MethodDiscussPost, orch.DiscussPostRequest{Session: room.Name, Text: "hi"}},
		{orch.MethodDiscussStop, orch.DiscussStopRequest{Session: room.Name}},
		{orch.MethodThreadSend, orch.ThreadSendRequest{Session: target.Name, Text: "hi"}},
		{orch.MethodThreadAnswer, orch.ThreadAnswerRequest{Session: target.Name, ItemID: "p1", Option: "allow"}},
		{orch.MethodThreadCancel, orch.ThreadCancelRequest{Session: target.Name}},
		{orch.MethodThreadArchive, orch.ThreadArchiveRequest{Session: target.Name}},
		{orch.MethodThreadWatch, orch.ThreadWatchRequest{Session: target.Name}},
	}
	readOnlyMethods := []struct {
		method string
		body   any
	}{
		{orch.MethodNodesList, struct{}{}},
		{orch.MethodThreadList, orch.ThreadListRequest{}},
		{orch.MethodThreadRead, orch.ThreadReadRequest{Session: target.Name}},
		{orch.MethodThreadWatches, struct{}{}},
		{orch.MethodThreadUnwatch, orch.ThreadUnwatchRequest{Session: target.Name}},
		{orch.MethodDiscussRead, orch.DiscussReadRequest{Session: room.Name}},
	}

	for _, caller := range []struct {
		name string
		sess string
	}{
		{"read_only_session", readOnlySess.Name},
		{"discussion_participant", participantSess.Name},
	} {
		t.Run(caller.name, func(t *testing.T) {
			for _, tc := range mutations {
				raw, _ := json.Marshal(tc.body)
				_, err := h.dispatch(t.Context(), session.CallerClaims{Session: caller.sess}, tc.method, bytes.NewReader(raw))
				if connect.CodeOf(err) != connect.CodePermissionDenied {
					t.Errorf("%s -> %v, want CodePermissionDenied", tc.method, err)
				}
			}
			for _, tc := range readOnlyMethods {
				raw, _ := json.Marshal(tc.body)
				if _, err := h.dispatch(t.Context(), session.CallerClaims{Session: caller.sess}, tc.method, bytes.NewReader(raw)); err != nil {
					t.Errorf("readonly method %s failed: %v", tc.method, err)
				}
			}
		})
	}

	// Verify HTTP entrypoint (shared by CLI and MCP) returns 403 permission_denied.
	tok := n.sessions.IssueToken(readOnlySess.Name, 0)
	mux := http.NewServeMux()
	mux.Handle("POST /internal/orch/{method}", h)
	raw, _ := json.Marshal(orch.DelegateStartRequest{Agent: "one", Task: "hi"})
	req := httptest.NewRequest(http.MethodPost, "/internal/orch/"+orch.MethodDelegateStart, bytes.NewReader(raw))
	req.Header.Set("Authorization", "Bearer "+tok)
	rec := httptest.NewRecorder()
	mux.ServeHTTP(rec, req)
	if rec.Code != http.StatusForbidden {
		t.Fatalf("HTTP status = %d, want 403; body=%s", rec.Code, rec.Body.String())
	}
}

type holdDriver struct{}

func (holdDriver) Agent(context.Context) *nodev1.Agent {
	return &nodev1.Agent{Id: "hold", Title: "Hold", Version: "1.0"}
}

func (holdDriver) Probe(context.Context) (*nodev1.Agent, error) {
	return &nodev1.Agent{Models: []*nodev1.AgentModel{{Id: "m"}}, DefaultModel: "m"}, nil
}

func (holdDriver) Start(context.Context, driver.Spec) (driver.Conn, error) {
	return &holdConn{events: make(chan driver.Event)}, nil
}

func (holdDriver) Interactive() []string { return nil }

type holdConn struct {
	events chan driver.Event
	once   sync.Once
}

func (c *holdConn) Events() <-chan driver.Event                      { return c.events }
func (c *holdConn) Err() error                                       { return nil }
func (c *holdConn) Send(driver.Input) error                          { return nil }
func (c *holdConn) Interrupt() error                                 { return nil }
func (c *holdConn) Apply(driver.Settings) <-chan error               { ch := make(chan error, 1); ch <- nil; return ch }
func (c *holdConn) Answer(*nodev1.Item, string, string) error        { return nil }
func (c *holdConn) Close() error                                     { c.once.Do(func() { close(c.events) }); return nil }

func TestOrchThreadArchive(t *testing.T) {
	n, err := open(t.Context(), Layout{Root: t.TempDir()}, func() {}, map[string]factory{
		"hold": func(string) driver.Driver { return holdDriver{} },
	}, []string{"hold"})
	if err != nil {
		t.Fatal(err)
	}
	defer n.Close()
	waitProbed(t, n, "hold")

	ws, err := n.workspaces.create(t.TempDir(), "ws", "")
	if err != nil {
		t.Fatal(err)
	}
	parent, err := n.sessions.Create(t.Context(), &nodev1.CreateSessionRequest{
		Workspace: ws.Name,
		Agent:     "hold",
		Title:     "parent",
	})
	if err != nil {
		t.Fatal(err)
	}
	ownChild, err := n.sessions.Create(t.Context(), &nodev1.CreateSessionRequest{
		Workspace: ws.Name,
		Agent:     "hold",
		Title:     "own-child",
		Parent:    &nodev1.SessionParent{NodeId: n.sessions.LocalNodeID(), Session: parent.Name},
	})
	if err != nil {
		t.Fatal(err)
	}
	otherSess, err := n.sessions.Create(t.Context(), &nodev1.CreateSessionRequest{
		Workspace: ws.Name,
		Agent:     "hold",
		Title:     "other",
	})
	if err != nil {
		t.Fatal(err)
	}
	runningChild, err := n.sessions.Create(t.Context(), &nodev1.CreateSessionRequest{
		Workspace: ws.Name,
		Agent:     "hold",
		Title:     "running-child",
		Text:      "work",
		Parent:    &nodev1.SessionParent{NodeId: n.sessions.LocalNodeID(), Session: parent.Name},
	})
	if err != nil {
		t.Fatal(err)
	}
	room, err := n.sessions.Create(t.Context(), &nodev1.CreateSessionRequest{
		Workspace: ws.Name,
		Agent:     session.DiscussionAgentID,
		Title:     "room",
		Parent:    &nodev1.SessionParent{NodeId: n.sessions.LocalNodeID(), Session: parent.Name},
		Discussion: &nodev1.DiscussionConfig{
			Preset: "committee",
			Participants: []*nodev1.DiscussionParticipant{
				{Id: "p1", Name: "A", Agent: "hold", Role: "member"},
				{Id: "p2", Name: "B", Agent: "hold", Role: "member"},
			},
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	roomChild, err := n.sessions.Create(t.Context(), &nodev1.CreateSessionRequest{
		Workspace: ws.Name,
		Agent:     "hold",
		Title:     "room-participant",
		Parent:    &nodev1.SessionParent{NodeId: n.sessions.LocalNodeID(), Session: room.Name},
	})
	if err != nil {
		t.Fatal(err)
	}

	// Register a watch on ownChild so archive must clear it.
	if _, err := n.sessions.Watch(t.Context(), &nodev1.WatchSessionRequest{
		Session:       ownChild.Name,
		NotifyNodeId:  n.sessions.LocalNodeID(),
		NotifySession: parent.Name,
		ArmedTurn:     1,
	}); err != nil {
		t.Fatal(err)
	}

	h := orchHandler{n: n}
	claims := session.CallerClaims{Session: parent.Name}
	cases := []struct {
		name     string
		target   string
		wantCode connect.Code
	}{
		{"own_child", ownChild.Name, 0},
		{"own_child_idempotent", ownChild.Name, 0},
		{"non_child_denied", otherSess.Name, connect.CodePermissionDenied},
		{"running_child_denied", runningChild.Name, connect.CodeFailedPrecondition},
		{"discussion_room_with_participants", room.Name, 0},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			raw, _ := json.Marshal(orch.ThreadArchiveRequest{Session: tc.target})
			_, err := h.dispatch(t.Context(), claims, orch.MethodThreadArchive, bytes.NewReader(raw))
			if tc.wantCode == 0 {
				if err != nil {
					t.Fatalf("unexpected error: %v", err)
				}
			} else if connect.CodeOf(err) != tc.wantCode {
				t.Fatalf("err = %v, want code %v", err, tc.wantCode)
			}
		})
	}

	if watches := n.sessions.ListWatches(parent.Name); len(watches) != 0 {
		t.Fatalf("expected watch cleared on archive, got %+v", watches)
	}
	rcSess, _ := n.sessions.Get(roomChild.Name)
	if snap, _ := rcSess.Snapshot(t.Context()); snap.ArchiveTime == nil {
		t.Fatal("archiving discussion room did not archive participant child")
	}

	// thread.list excludes archived sessions by default.
	raw, _ := json.Marshal(orch.ThreadListRequest{ParentSession: parent.Name})
	res, err := h.dispatch(t.Context(), claims, orch.MethodThreadList, bytes.NewReader(raw))
	if err != nil {
		t.Fatal(err)
	}
	list := res.(orch.ThreadListResponse)
	if len(list.Threads) != 1 || list.Threads[0].Session != runningChild.Name {
		t.Fatalf("thread.list = %+v, want only runningChild", list.Threads)
	}
}
