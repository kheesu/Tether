package session

import (
	"context"
	"maps"
	"slices"

	"google.golang.org/protobuf/proto"

	nodev1 "github.com/kheesu/tether/server/gen/tether/node/v1"
)

// RenameNodes applies the hub's one-time renames of node ids, old to new
// (decentralization-spec S7.4): where a session, its timeline or a watch
// refers to a node by an old id, it refers to it by the new one, in memory
// and in the store. Each session renames what it holds on its own goroutine.
// The store notes a rename once it is applied whole, and the hellos after
// skip it; one cut short is applied again, to what still has the old id.
func (m *Manager) RenameNodes(ctx context.Context, renamed map[string]string) error {
	for old, id := range renamed {
		key := "renamed:" + old
		applied, err := m.store.Meta(key)
		if err != nil {
			return err
		}
		if applied != nil {
			continue
		}
		m.mu.Lock()
		sessions := slices.Collect(maps.Values(m.sessions))
		m.mu.Unlock()
		for _, s := range sessions {
			if err := s.look(ctx, func() error { return s.renameNode(old, id) }); err != nil {
				return err
			}
		}
		if err := m.watches.renameNode(old, id); err != nil {
			return err
		}
		if err := m.store.SetMeta(key, []byte(id)); err != nil {
			return err
		}
	}
	return nil
}

// renameNode replaces node id old with id in the session and its timeline.
// A sleeping session goes back to sleep.
func (s *Session) renameNode(old, id string) error {
	if renameSession(s.data, old, id) {
		s.publish()
	}
	asleep := s.index == nil
	if err := s.wake(); err != nil {
		return err
	}
	for _, it := range s.items {
		if cp := renamedItem(it, old, id); cp != nil {
			s.upsert(cp)
		}
	}
	if asleep {
		s.sleep()
	}
	return nil
}

// renameNode replaces node id old with id where the watches notify.
func (wm *watchManager) renameNode(old, id string) error {
	wm.mu.Lock()
	defer wm.mu.Unlock()
	for _, w := range wm.watches {
		if swapID(&w.NotifyNodeId, old, id) {
			if err := wm.mgr.store.PutWatch(w.Id, idOf(w.Session), w); err != nil {
				return err
			}
		}
	}
	return nil
}

// renameSession replaces node id old with id in the session's links to
// sessions elsewhere and tells whether it had any.
func renameSession(data *nodev1.Session, old, id string) bool {
	changed := false
	if p := data.Parent; p != nil {
		changed = swapID(&p.NodeId, old, id)
	}
	if h := data.Handoff; h != nil {
		changed = swapID(&h.SourceNodeId, old, id) || changed
	}
	for _, p := range data.GetDiscussion().GetParticipants() {
		changed = swapID(&p.NodeId, old, id) || changed
	}
	return changed
}

// renamedItem returns a copy of the item with node id old replaced by id, or
// nil when the item has none.
func renamedItem(it *nodev1.Item, old, id string) *nodev1.Item {
	cp := proto.Clone(it).(*nodev1.Item)
	changed := false
	for _, cb := range cp.GetUser().GetWatchCallbacks() {
		changed = swapID(&cb.NodeId, old, id) || changed
	}
	if d := cp.GetDiscussion(); d != nil {
		changed = swapID(&d.NodeId, old, id) || changed
	}
	for _, p := range cp.GetDiscussionProgress().GetParticipants() {
		changed = swapID(&p.NodeId, old, id) || changed
	}
	if !changed {
		return nil
	}
	return cp
}

// swapID sets the node id in field to id if it is old, and tells whether it was.
func swapID(field *string, old, id string) bool {
	if *field != old {
		return false
	}
	*field = id
	return true
}
