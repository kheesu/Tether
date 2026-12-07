package hub

import (
	"bytes"
	"cmp"
	"crypto/ecdsa"
	"crypto/x509"
	"errors"
	"fmt"
	"log/slog"
	"net"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"connectrpc.com/connect/v2"
	"google.golang.org/protobuf/proto"
	"google.golang.org/protobuf/types/known/timestamppb"

	hubv1 "github.com/1molchuan/trizano/server/gen/trizano/hub/v1"
	nodev1 "github.com/1molchuan/trizano/server/gen/trizano/node/v1"
	"github.com/1molchuan/trizano/server/gen/trizano/node/v1/nodev1connect"
	rosterv1 "github.com/1molchuan/trizano/server/gen/trizano/roster/v1"
	"github.com/1molchuan/trizano/server/hub/store"
	"github.com/1molchuan/trizano/server/internal/nodeauth"
	"github.com/1molchuan/trizano/server/internal/roster"

	"github.com/1molchuan/trizano/server/internal/l10n"
)

// rosterRootKey is the meta key of the roster's root, SPKI DER.
const rosterRootKey = "roster_root"

// entryRoster is the entry's copy of the roster (decentralization-spec S8):
// the statements it holds, their root and the members they evaluate to. It
// owns them: statements come in only through Admit, Remove and merge, which
// store them, evaluate the roster again, cut off whom it no longer lists,
// tell clients and push the statements to the online nodes.
type entryRoster struct {
	h *Hub
	// key signs the entry's statements.
	key  *ecdsa.PrivateKey
	root []byte

	mu  sync.Mutex
	set *roster.Set
	// cur is what set evaluates to. It is replaced under mu and read
	// without it.
	cur atomic.Pointer[roster.Roster]
}

// newEntryRoster loads the roster from the store, migrating the devices and
// nodes tables onto it on the first start after the upgrade.
func newEntryRoster(h *Hub, key *ecdsa.PrivateKey) (*entryRoster, error) {
	r := &entryRoster{h: h, key: key}
	root, err := h.store.Meta(rosterRootKey)
	if err != nil {
		return nil, err
	}
	if root == nil {
		if root, err = r.migrate(); err != nil {
			return nil, err
		}
	}
	r.root = root
	if r.set, err = storedSet(h.store); err != nil {
		return nil, err
	}
	r.cur.Store(roster.Evaluate(root, r.set))
	return r, nil
}

// storedSet reads the statements st holds.
func storedSet(st *store.Store) (*roster.Set, error) {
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
	return set, nil
}

// migrate starts the roster from the devices and nodes tables
// (decentralization-spec S8.7): the entry's key becomes the root and signs
// epoch 1, listing the entry itself, every device and every node with a
// key. The root is stored last, so a start that stopped halfway migrates
// again.
func (r *entryRoster) migrate() ([]byte, error) {
	root, err := x509.MarshalPKIXPublicKey(&r.key.PublicKey)
	if err != nil {
		return nil, err
	}
	hostname, err := os.Hostname()
	if err != nil {
		return nil, err
	}
	now := time.Now()
	members := []*rosterv1.Member{{
		Role:       rosterv1.Role_ROLE_ENTRY,
		Id:         cmp.Or(slug(shortHostname(hostname)), "entry"),
		Title:      hostname,
		PublicKey:  root,
		Origin:     r.h.cfg.Origin,
		CreateTime: timestamppb.New(now),
	}}
	devices, err := r.h.store.Devices()
	if err != nil {
		return nil, err
	}
	for _, d := range devices {
		members = append(members, &rosterv1.Member{
			Role:       rosterv1.Role_ROLE_DEVICE,
			Id:         d.ID,
			Title:      d.Title,
			PublicKey:  d.PublicKey,
			Passkey:    string(d.Credential),
			CreateTime: timestamppb.New(d.Created),
		})
		if err := r.h.store.SetDeviceSeen(d.ID, d.LastSeen); err != nil {
			return nil, err
		}
	}
	saved, err := r.h.store.Nodes()
	if err != nil {
		return nil, err
	}
	for _, n := range saved {
		if n.PublicKey != nil {
			members = append(members, &rosterv1.Member{Role: rosterv1.Role_ROLE_NODE, Id: n.ID, Title: n.Title, PublicKey: n.PublicKey})
		}
	}
	epoch, err := roster.NewEpoch(r.key, 1, members, now)
	if err != nil {
		return nil, err
	}
	v, err := roster.Verify(epoch)
	if err != nil {
		return nil, err
	}
	if err := r.h.store.AddRosterStatement(v.ID[:], epoch); err != nil {
		return nil, err
	}
	return root, r.h.store.SetMeta(rosterRootKey, root)
}

// shortHostname is the hostname's first label: "Mac-mini" of "Mac-mini.local".
func shortHostname(hostname string) string {
	short, _, _ := strings.Cut(hostname, ".")
	return short
}

// slug turns a name into an id, e.g. "Mac mini" → "mac-mini".
func slug(name string) string {
	return strings.Trim(slugUnsafe.ReplaceAllString(strings.ToLower(name), "-"), "-")
}

// Current returns the members in effect.
func (r *entryRoster) Current() *roster.Roster { return r.cur.Load() }

// entry returns the entry's key and its id on the roster, empty once the
// roster no longer lists the entry.
func (r *entryRoster) entry() ([]byte, string) {
	spki := r.h.auth.PublicKeySPKI()
	if m := r.Current().FindKey(rosterv1.Role_ROLE_ENTRY, spki); m != nil {
		return spki, m.ID
	}
	return spki, ""
}

// Admit signs a statement adding m and takes it in.
func (r *entryRoster) Admit(m *rosterv1.Member) error {
	return r.change(func(cur *roster.Roster) ([]*rosterv1.Signed, error) {
		add, err := roster.NewAdd(r.key, cur.Epoch, m, time.Now())
		return []*rosterv1.Signed{add}, err
	})
}

// Remove signs the statements taking out the member with role and id, and
// re-adding whom only it admitted, and takes them in.
func (r *entryRoster) Remove(role rosterv1.Role, id string) error {
	return r.change(func(cur *roster.Roster) ([]*rosterv1.Signed, error) {
		m := cur.FindID(role, id)
		if m == nil {
			return nil, connect.Errorf(connect.CodeNotFound, l10n.T("%s isn't in the roster"), id)
		}
		return cur.Remove(r.key, time.Now(), m)
	})
}

// merge takes in statements a node holds.
func (r *entryRoster) merge(batch []*rosterv1.Signed) error {
	return r.change(func(*roster.Roster) ([]*rosterv1.Signed, error) { return batch, nil })
}

// learnNode merges batch into a copy of the set and takes it in only when
// the result lists id as an effective node, so statements from strangers
// that cannot produce an entry-signed node are never stored.
func (r *entryRoster) learnNode(id string, batch []*rosterv1.Signed) error {
	if len(batch) == 0 {
		return nil
	}
	r.mu.Lock()
	all := r.set.All()
	r.mu.Unlock()
	tmp := roster.NewSet()
	for _, v := range all {
		tmp.Add(v)
	}
	added, _, err := tmp.Merge(batch)
	if err != nil {
		return err
	}
	if len(added) == 0 || roster.Evaluate(r.root, tmp).FindID(rosterv1.Role_ROLE_NODE, id) == nil {
		return nil
	}
	return r.merge(batch)
}

// nodeOnline syncs with a node that came online. One reached over its
// owner's channel, ssh or the local socket, whose key the roster lacks is
// admitted first under its id on this entry (decentralization-spec S8.7).
func (r *entryRoster) nodeOnline(n *hubv1.Node) {
	// A reverse node is admitted by approving its enrollment; a node of a
	// build before the roster reports no key.
	if n.Kind != hubv1.NodeKind_NODE_KIND_REVERSE && len(n.Info.PublicKey) > 0 {
		if err := r.admitNode(n); err != nil {
			slog.Warn("admit node to the roster", "node", n.Name, "err", err)
		}
	}
	r.sync(nodeID(n.Name))
}

// admitNode signs a statement adding n unless a node with its key is listed.
func (r *entryRoster) admitNode(n *hubv1.Node) error {
	return r.change(func(cur *roster.Roster) ([]*rosterv1.Signed, error) {
		if cur.FindKey(rosterv1.Role_ROLE_NODE, n.Info.PublicKey) != nil {
			return nil, nil
		}
		now := time.Now()
		add, err := roster.NewAdd(r.key, cur.Epoch, &rosterv1.Member{
			Role:       rosterv1.Role_ROLE_NODE,
			Id:         nodeID(n.Name),
			Title:      n.Title,
			PublicKey:  n.Info.PublicKey,
			CreateTime: timestamppb.New(now),
		}, now)
		return []*rosterv1.Signed{add}, err
	})
}

// sync merges the roster with node id's (decentralization-spec S8.6): the
// node takes in the statements it lacks and the entry those the node holds.
// A node that went offline meanwhile syncs once it is back; one that cannot
// sync, a reverse node of a build before the roster, is only logged.
func (r *entryRoster) sync(id string) {
	err := r.syncNode(id)
	switch {
	case connect.CodeOf(err) == connect.CodeUnimplemented:
		slog.Warn("node cannot sync the roster until it is updated", "node", id)
	case err != nil:
		slog.Warn("sync the roster with a node", "node", id, "err", err)
	}
}

func (r *entryRoster) syncNode(id string) error {
	client, err := r.h.nodes.Client(id)
	if err != nil {
		return err
	}
	res, err := nodev1connect.NewSystemServiceClient(client).SyncRoster(r.h.ctx, &nodev1.SyncRosterRequest{Root: r.root, Statements: r.statements()})
	if err != nil {
		return err
	}
	return r.merge(res.Statements)
}

// statements returns every statement the entry holds, as signed.
func (r *entryRoster) statements() []*rosterv1.Signed {
	r.mu.Lock()
	defer r.mu.Unlock()
	all := r.set.All()
	out := make([]*rosterv1.Signed, len(all))
	for i, v := range all {
		out[i] = v.Signed
	}
	return out
}

// push syncs with every online node.
func (r *entryRoster) push() {
	for _, n := range r.h.nodes.List() {
		if n.State == hubv1.NodeState_NODE_STATE_ONLINE {
			go r.sync(nodeID(n.Name))
		}
	}
}

// change takes in the statements f returns, given the roster in effect.
// When the set grew, the roster is evaluated again, whom it no longer lists
// is cut off, clients are told and the online nodes get the statements.
func (r *entryRoster) change(f func(*roster.Roster) ([]*rosterv1.Signed, error)) error {
	prev, next, err := r.takeIn(f)
	if err != nil || next == nil {
		return err
	}
	err = r.cutOff(prev, next)
	r.h.publish(&hubv1.Event{Kind: &hubv1.Event_Roster{Roster: &hubv1.RosterChanged{}}})
	r.push()
	r.pushEntries()
	return err
}

// takeIn stores the new statements of f's batch and returns the roster
// before and after them, or a nil next when there were none.
func (r *entryRoster) takeIn(f func(*roster.Roster) ([]*rosterv1.Signed, error)) (prev, next *roster.Roster, err error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	prev = r.cur.Load()
	batch, err := f(prev)
	if err != nil {
		return nil, nil, err
	}
	added, rejected, err := r.set.Merge(batch)
	for _, err := range rejected {
		slog.Warn("roster statement rejected", "err", err)
	}
	if err != nil || len(added) == 0 {
		return nil, nil, err
	}
	for _, v := range added {
		if err := r.h.store.AddRosterStatement(v.ID[:], v.Signed); err != nil {
			return nil, nil, err
		}
	}
	next = roster.Evaluate(r.root, r.set)
	r.cur.Store(next)
	return prev, next, nil
}

// cutOff applies what next no longer lists (decentralization-spec S8.6): a
// device's running requests end and its tokens go; a node leaves the
// registry and its transport settings go.
func (r *entryRoster) cutOff(prev, next *roster.Roster) error {
	for _, m := range prev.Members(rosterv1.Role_ROLE_DEVICE) {
		if next.FindID(rosterv1.Role_ROLE_DEVICE, m.ID) == nil {
			if err := r.h.auth.Cut(m.ID); err != nil {
				return err
			}
		}
	}
	for _, m := range prev.Members(rosterv1.Role_ROLE_NODE) {
		// The local node of an entry started with --no-local-node is
		// listed but not registered.
		if next.FindID(rosterv1.Role_ROLE_NODE, m.ID) == nil && r.h.nodes.Has(m.ID) {
			// Only the signed removal stops the node connecting to every
			// entry, so it gets the removal before its link goes.
			r.sync(m.ID)
			if err := r.h.dropNode(m.ID); err != nil {
				return err
			}
		}
	}
	return nil
}

// memberRoles are the roles of the member names ResetRoster takes:
// devices/ID, nodes/ID and entries/ID, as the API names them.
var memberRoles = map[string]rosterv1.Role{
	"devices": rosterv1.Role_ROLE_DEVICE,
	"nodes":   rosterv1.Role_ROLE_NODE,
	"entries": rosterv1.Role_ROLE_ENTRY,
}

// ResetRoster starts the roster's next epoch on dataDir with every member in
// effect but those drop names (decentralization-spec S8.5), and returns what
// it evaluates to. Only the root starts epochs, so the entry's key must be
// the roster's root. The hub must not run on dataDir; it pushes the epoch to
// the nodes when it starts next. Like a remove, dropping a node deletes this
// entry's transport settings for it. A non-empty origin becomes this entry's
// address in the new epoch, for a hub that moved to another URL.
func ResetRoster(dataDir string, drop []string, origin string) (*roster.Roster, error) {
	if conn, err := net.Dial("unix", AdminSocket(dataDir)); err == nil {
		conn.Close()
		return nil, fmt.Errorf(l10n.T("The hub is running (%s answers); stop the hub before starting a new epoch"), AdminSocket(dataDir))
	}
	key, spki, err := nodeauth.LoadKey(filepath.Join(dataDir, "identity.pem"))
	if err != nil {
		return nil, err
	}
	st, err := store.Open(filepath.Join(dataDir, "hub.db"))
	if err != nil {
		return nil, err
	}
	defer st.Close()
	root, err := st.Meta(rosterRootKey)
	if err != nil {
		return nil, err
	}
	if !bytes.Equal(root, spki) {
		return nil, errors.New(l10n.T("This entry isn't the roster's root: only the first entry, or a machine restored with its identity.pem from a backup, can start a new epoch"))
	}
	set, err := storedSet(st)
	if err != nil {
		return nil, err
	}
	cur := roster.Evaluate(root, set)
	dropped := map[*roster.Member]bool{}
	for _, name := range drop {
		role, id, _ := strings.Cut(name, "/")
		m := cur.FindID(memberRoles[role], id)
		if m == nil {
			return nil, fmt.Errorf(l10n.T("%s isn't in the roster; write members as devices/ID, nodes/ID or entries/ID"), name)
		}
		dropped[m] = true
	}
	var members []*rosterv1.Member
	for _, role := range []rosterv1.Role{rosterv1.Role_ROLE_DEVICE, rosterv1.Role_ROLE_NODE, rosterv1.Role_ROLE_ENTRY} {
		for _, m := range cur.Members(role) {
			if dropped[m] {
				continue
			}
			// Under the id it goes by, which a conflict may have changed
			// (S7.3), so the epoch renames no one.
			p := proto.CloneOf(m.Proto)
			p.Id = m.ID
			if origin != "" && role == rosterv1.Role_ROLE_ENTRY && bytes.Equal(p.PublicKey, spki) {
				p.Origin = origin
			}
			members = append(members, p)
		}
	}
	epoch, err := roster.NewEpoch(key, cur.Epoch+1, members, time.Now())
	if err != nil {
		return nil, err
	}
	v, err := roster.Verify(epoch)
	if err != nil {
		return nil, err
	}
	if err := st.AddRosterStatement(v.ID[:], epoch); err != nil {
		return nil, err
	}
	for m := range dropped {
		if m.Proto.Role == rosterv1.Role_ROLE_NODE {
			if err := st.DeleteNode(m.ID); err != nil {
				return nil, err
			}
		}
	}
	set.Add(v)
	return roster.Evaluate(root, set), nil
}
