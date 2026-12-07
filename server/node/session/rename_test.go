package session

import (
	"testing"

	nodev1 "github.com/kheesu/tether/server/gen/tether/node/v1"
	"github.com/kheesu/tether/server/node/store"
)

// TestRenameNodes starts a node whose session, timeline and watch refer to
// the hub's node as "local": once the hub renames it, they refer to it by
// its new id in memory and in the store. The same rename, told again after
// a restart, is not applied twice.
func TestRenameNodes(t *testing.T) {
	st := openStore(t)
	putWatch := func() {
		t.Helper()
		w := &nodev1.SessionWatch{Id: "w", Session: "sessions/s", NotifyNodeId: "local", NotifySession: "sessions/p", Status: watchStatusUndeliverable}
		if err := st.PutWatch(w.Id, "s", w); err != nil {
			t.Fatal(err)
		}
	}
	if err := st.PutSession("s", &nodev1.Session{
		Name:      "sessions/s",
		Workspace: "workspaces/w",
		Agent:     "fake",
		Parent:    &nodev1.SessionParent{NodeId: "local", Session: "sessions/p"},
	}, ""); err != nil {
		t.Fatal(err)
	}
	if err := st.PutItem("s", &nodev1.Item{Id: "u", Body: &nodev1.Item_User{User: &nodev1.UserMessage{
		WatchCallbacks: []*nodev1.WatchCallback{{NodeId: "local", Session: "sessions/c"}},
	}}}); err != nil {
		t.Fatal(err)
	}
	putWatch()

	rename := func(m *Manager) {
		t.Helper()
		m.SetLocalNodeID("mac-mini")
		if err := m.RenameNodes(t.Context(), map[string]string{"local": "mac-mini"}); err != nil {
			t.Fatal(err)
		}
	}
	m := newManagerOn(t, st)
	rename(m)
	s, err := m.Get("sessions/s")
	if err != nil {
		t.Fatal(err)
	}
	view, err := s.View(t.Context(), 0)
	if err != nil {
		t.Fatal(err)
	}
	if got := view.Session.Parent.NodeId; got != "mac-mini" {
		t.Errorf("parent node %q", got)
	}
	if got := view.Items[0].GetUser().WatchCallbacks[0].NodeId; got != "mac-mini" {
		t.Errorf("watch callback node %q", got)
	}
	if got := m.ListWatches("")[0].NotifyNodeId; got != "mac-mini" {
		t.Errorf("watch notifies node %q", got)
	}

	sessions, err := st.Sessions()
	if err != nil {
		t.Fatal(err)
	}
	items, err := st.Items("s")
	if err != nil {
		t.Fatal(err)
	}
	if got := sessions[0].Session.Parent.NodeId; got != "mac-mini" {
		t.Errorf("stored parent node %q", got)
	}
	if got := items[0].GetUser().WatchCallbacks[0].NodeId; got != "mac-mini" {
		t.Errorf("stored watch callback node %q", got)
	}
	if got := storedWatch(t, st).NotifyNodeId; got != "mac-mini" {
		t.Errorf("stored watch notifies node %q", got)
	}

	m.Close()
	putWatch()
	rename(newManagerOn(t, st))
	if got := storedWatch(t, st).NotifyNodeId; got != "local" {
		t.Errorf("rename applied again: watch notifies node %q", got)
	}
}

func storedWatch(t *testing.T, st *store.Store) *nodev1.SessionWatch {
	t.Helper()
	watches, err := st.Watches()
	if err != nil {
		t.Fatal(err)
	}
	return watches[0]
}
