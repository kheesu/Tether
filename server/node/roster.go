package node

import (
	"bytes"
	"log/slog"
	"sync"

	"connectrpc.com/connect/v2"

	nodev1 "github.com/1molchuan/trizano/server/gen/trizano/node/v1"
	rosterv1 "github.com/1molchuan/trizano/server/gen/trizano/roster/v1"
	"github.com/1molchuan/trizano/server/internal/roster"
	"github.com/1molchuan/trizano/server/node/session"
	"github.com/1molchuan/trizano/server/node/store"

	"github.com/1molchuan/trizano/server/internal/l10n"
)

// rosterRootKey is the meta key the roster's root is stored under.
const rosterRootKey = "roster_root"

// nodeRoster is the node's copy of the roster (decentralization-spec S8.6)
// and what it says about the node: its id (S7.2) and whether the node is
// still a member.
type nodeRoster struct {
	store    *store.Store
	publish  func(*nodev1.Event)
	sessions *session.Manager
	// self is the node key's SPKI DER.
	self []byte
	// pin is the root entries.json names, the only root a reverse
	// connection may set; nil without entries.json.
	pin []byte
	// connectors follow the entries the roster lists and stop once it
	// removes the node.
	connectors *connectors

	mu   sync.Mutex
	root []byte
	set  *roster.Set
	// member is the node in the last evaluation, nil when it was no member.
	member *roster.Member
}

// openRoster loads the roster st holds and takes the node's id from it.
func openRoster(st *store.Store, publish func(*nodev1.Event), sessions *session.Manager, self, pin []byte, connectors *connectors) (*nodeRoster, error) {
	root, err := st.Meta(rosterRootKey)
	if err != nil {
		return nil, err
	}
	stored, err := st.RosterStatements()
	if err != nil {
		return nil, err
	}
	set := roster.NewSet()
	for _, s := range stored {
		v, err := roster.Verify(s)
		if err != nil {
			return nil, err
		}
		set.Add(v)
	}
	r := &nodeRoster{store: st, publish: publish, sessions: sessions, self: self, pin: pin, connectors: connectors, root: root, set: set}
	r.evaluate()
	return r, nil
}

// sync merges the statements of req into the node's and returns all the
// node holds. The first root the owner socket names, or that a reverse
// connection names and entries.json pins, becomes the node's for good.
func (r *nodeRoster) sync(owner bool, req *nodev1.SyncRosterRequest) ([]*rosterv1.Signed, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	adopt := r.root == nil
	switch {
	case adopt && !owner && !bytes.Equal(req.Root, r.pin):
		return nil, connect.NewError(connect.CodePermissionDenied, l10n.T("The roster's root isn't the hub public key this node pinned"))
	case !adopt && !bytes.Equal(req.Root, r.root):
		return nil, connect.NewError(connect.CodePermissionDenied, l10n.T("The roster's root differs from the one this node saved"))
	}
	added, rejected, err := r.set.Merge(req.Statements)
	if err != nil {
		return nil, err
	}
	for _, err := range rejected {
		slog.Warn("roster statement rejected", "err", err)
	}
	if adopt {
		if err := r.store.SetMeta(rosterRootKey, req.Root); err != nil {
			return nil, err
		}
		r.root = req.Root
	}
	for _, v := range added {
		if err := r.store.AddRosterStatement(v.ID[:], v.Signed); err != nil {
			return nil, err
		}
	}
	if len(added) > 0 {
		r.publish(&nodev1.Event{Kind: &nodev1.Event_Roster{Roster: &nodev1.RosterChanged{}}})
		r.evaluate()
	}
	return r.statementsLocked(), nil
}

func (r *nodeRoster) statementsLocked() []*rosterv1.Signed {
	all := r.set.All()
	out := make([]*rosterv1.Signed, len(all))
	for i, v := range all {
		out[i] = v.Signed
	}
	return out
}

// hello takes the node id an entry's bridge hello names unless the roster
// names the node (S7.2).
func (r *nodeRoster) hello(id string) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.member == nil {
		r.sessions.SetLocalNodeID(id)
		return
	}
	if id != r.member.ID {
		slog.Warn("the entry names this node differently from the roster; going by the roster", "roster", r.member.ID, "entry", id)
	}
}

// evaluate re-evaluates the roster: a node it lists takes its id from it,
// the reverse connectors follow its entries, and a node it no longer lists
// stops them all (S8.6).
func (r *nodeRoster) evaluate() {
	ev := roster.Evaluate(r.root, r.set)
	m := ev.FindKey(rosterv1.Role_ROLE_NODE, r.self)
	switch {
	case m != nil:
		if id := r.sessions.LocalNodeID(); id != "" && id != m.ID {
			slog.Warn("the roster names this node differently; going by the roster", "roster", m.ID, "was", id)
		}
		r.sessions.SetLocalNodeID(m.ID)
	case r.member != nil:
		slog.Warn("this node was removed from the roster; stopping its reverse connections", "node", r.member.ID)
		r.connectors.stop()
	}
	r.member = m
	r.connectors.setRoster(ev, r.statementsLocked())
}
