package roster

import (
	"crypto/ecdsa"
	"crypto/sha256"
	"crypto/x509"
	"encoding/binary"
	"encoding/hex"
	"slices"
	"strings"
	"time"

	"connectrpc.com/connect/v2"

	rosterv1 "github.com/1molchuan/trizano/server/gen/trizano/roster/v1"

	"github.com/1molchuan/trizano/server/internal/l10n"
)

// Member is one effective member of a roster.
type Member struct {
	// ID is the member's id within its role: Proto.Id, or Proto.Id with a
	// "-" and a key fingerprint prefix when a member of the same role holds
	// that id under a smaller tag (S7.3).
	ID string
	// Proto holds the fields of the admission with the smallest tag, as
	// signed. It is shared with the statement set; do not modify it.
	Proto *rosterv1.Member
	// Tags lists every effective tag the member was admitted under,
	// ascending. A remove must name all of them.
	Tags []Tag
}

// Roster is the effective membership a statement set evaluates to.
type Roster struct {
	// Epoch is the newest epoch the root started, 0 when it started none.
	Epoch uint64

	root    []byte
	stmts   []*Verified
	members map[rosterv1.Role][]*Member
	byKey   map[identity]*Member
	byID    map[roleID]*Member
}

// identity is what makes two admissions the same member: the role and the
// public key, or for passkey devices the credential ID.
type identity struct {
	role rosterv1.Role
	key  string
}

type roleID struct {
	role rosterv1.Role
	id   string
}

func identityOf(m *rosterv1.Member) identity {
	if m.Passkey != "" {
		return identity{m.Role, "p" + string(credentialID(m.Passkey))}
	}
	return identity{m.Role, "k" + string(m.PublicKey)}
}

// fingerprint is the hex SHA-256 of the member's key or credential ID.
func (i identity) fingerprint() string {
	sum := sha256.Sum256([]byte(i.key[1:]))
	return hex.EncodeToString(sum[:])
}

type admission struct {
	tag    Tag
	signer string
	member *rosterv1.Member
}

func epochTag(id ID, i int) Tag {
	return sha256.Sum256(binary.BigEndian.AppendUint32(id[:len(id):len(id)], uint32(i)))
}

// Evaluate computes the effective members of set under the root key root,
// SPKI DER (S8.4). The result depends only on which statements set holds.
func Evaluate(root []byte, set *Set) *Roster {
	stmts := set.All()
	r := &Roster{root: root, stmts: stmts, members: map[rosterv1.Role][]*Member{}, byKey: map[identity]*Member{}, byID: map[roleID]*Member{}}
	rootKey := string(root)

	// 1. The root's newest epoch; stmts ascend by ID, so the first one of
	// that epoch has the smallest ID.
	var base *Verified
	for _, v := range stmts {
		if v.Statement.GetEpochStart() != nil && string(v.Signed.Signer) == rootKey && (base == nil || v.Statement.Epoch > base.Statement.Epoch) {
			base = v
		}
	}
	if base == nil {
		return r
	}
	r.Epoch = base.Statement.Epoch
	initial := make([]admission, len(base.Statement.GetEpochStart().Members))
	for i, m := range base.Statement.GetEpochStart().Members {
		initial[i] = admission{epochTag(base.ID, i), rootKey, m}
	}

	// 2. This epoch's adds and removes.
	var adds []admission
	var removes []*Verified
	for _, v := range stmts {
		if v.Statement.Epoch != r.Epoch {
			continue
		}
		switch k := v.Statement.Kind.(type) {
		case *rosterv1.Statement_Add:
			adds = append(adds, admission{Tag(v.ID), string(v.Signed.Signer), k.Add.Member})
		case *rosterv1.Statement_Remove:
			removes = append(removes, v)
		}
	}

	// 3. Entries by structure alone, ignoring removes: the root, the base's
	// entries, and every entry an entry so far admitted.
	structural := map[string]bool{rootKey: true}
	for _, a := range initial {
		if a.member.Role == rosterv1.Role_ROLE_ENTRY {
			structural[string(a.member.PublicKey)] = true
		}
	}
	for grew := true; grew; {
		grew = false
		for _, a := range adds {
			if k := string(a.member.PublicKey); a.member.Role == rosterv1.Role_ROLE_ENTRY && structural[a.signer] && !structural[k] {
				structural[k], grew = true, true
			}
		}
	}

	// 4. Removed tags.
	removed := map[Tag]bool{}
	for _, v := range removes {
		if structural[string(v.Signed.Signer)] {
			for _, t := range v.Statement.GetRemove().Tags {
				removed[Tag(t)] = true
			}
		}
	}

	// 5. Admissions that stand: unremoved, and signed by the root or an
	// entry that itself stands.
	signers := map[string]bool{rootKey: true}
	in := map[Tag]bool{}
	var effective []admission
	admit := func(a admission) {
		in[a.tag] = true
		effective = append(effective, a)
		if a.member.Role == rosterv1.Role_ROLE_ENTRY {
			signers[string(a.member.PublicKey)] = true
		}
	}
	for _, a := range initial {
		if !removed[a.tag] {
			admit(a)
		}
	}
	for grew := true; grew; {
		grew = false
		for _, a := range adds {
			if !removed[a.tag] && !in[a.tag] && signers[a.signer] {
				admit(a)
				grew = true
			}
		}
	}

	// 6. One member per identity, fields from its smallest tag; the member
	// with the smallest tag keeps a contested id, the others take a
	// fingerprint suffix (S7.3), lengthened while it is still taken.
	slices.SortFunc(effective, func(a, b admission) int { return strings.Compare(string(a.tag[:]), string(b.tag[:])) })
	var order []*Member
	for _, a := range effective {
		i := identityOf(a.member)
		m := r.byKey[i]
		if m == nil {
			m = &Member{Proto: a.member}
			r.byKey[i] = m
			order = append(order, m)
		}
		m.Tags = append(m.Tags, a.tag)
	}
	var renamed []*Member
	for _, m := range order {
		k := roleID{m.Proto.Role, m.Proto.Id}
		if r.byID[k] != nil {
			renamed = append(renamed, m)
			continue
		}
		m.ID = m.Proto.Id
		r.byID[k] = m
	}
	for _, m := range renamed {
		fp := identityOf(m.Proto).fingerprint()
		n := 4
		for n < len(fp) && r.byID[roleID{m.Proto.Role, m.Proto.Id + "-" + fp[:n]}] != nil {
			n += 4
		}
		m.ID = m.Proto.Id + "-" + fp[:n]
		r.byID[roleID{m.Proto.Role, m.ID}] = m
	}
	for _, m := range order {
		r.members[m.Proto.Role] = append(r.members[m.Proto.Role], m)
	}
	for _, ms := range r.members {
		slices.SortFunc(ms, func(a, b *Member) int { return strings.Compare(a.ID, b.ID) })
	}
	return r
}

// Members returns the effective members with role, ascending by ID.
func (r *Roster) Members(role rosterv1.Role) []*Member { return r.members[role] }

// FindKey returns the member with role and public key spki, or nil.
func (r *Roster) FindKey(role rosterv1.Role, spki []byte) *Member {
	return r.byKey[identity{role, "k" + string(spki)}]
}

// FindID returns the member with role and effective id, or nil.
func (r *Roster) FindID(role rosterv1.Role, id string) *Member {
	return r.byID[roleID{role, id}]
}

// IsEntry reports whether spki is an effective entry's key. The root key
// signs statements regardless, but is an entry only while its member stands.
func (r *Roster) IsEntry(spki []byte) bool {
	return r.FindKey(rosterv1.Role_ROLE_ENTRY, spki) != nil
}

// Remove signs, with key, the statements that take targets out of r: a
// remove naming all their tags, then a re-add of every other member that
// would fall out with them because only a removed entry had admitted it.
// So what an entry admitted before its removal stays, while whatever it
// signs afterwards does not count. Re-adds count only while key stays an
// entry, so Remove fails with FailedPrecondition when key would fall out
// too; remove from another entry or the root instead. Targets should come
// from r: a stale Member may lack tags r knows.
func (r *Roster) Remove(key *ecdsa.PrivateKey, now time.Time, targets ...*Member) ([]*rosterv1.Signed, error) {
	var tags []Tag
	gone := map[identity]bool{}
	for _, m := range targets {
		tags = append(tags, m.Tags...)
		gone[identityOf(m.Proto)] = true
	}
	rm, err := sign(key, removeStatement(r.Epoch, tags, now))
	if err != nil {
		return nil, err
	}
	set := NewSet()
	for _, v := range r.stmts {
		set.Add(v)
	}
	set.Add(rm)
	after := Evaluate(r.root, set)
	out := []*rosterv1.Signed{rm.Signed}
	for _, role := range []rosterv1.Role{rosterv1.Role_ROLE_DEVICE, rosterv1.Role_ROLE_NODE, rosterv1.Role_ROLE_ENTRY} {
		for _, m := range r.Members(role) {
			if i := identityOf(m.Proto); gone[i] || after.byKey[i] != nil {
				continue
			}
			add, err := NewAdd(key, r.Epoch, m.Proto, now)
			if err != nil {
				return nil, err
			}
			out = append(out, add)
		}
	}
	spki, err := x509.MarshalPKIXPublicKey(&key.PublicKey)
	if err != nil {
		return nil, err
	}
	if len(out) > 1 && string(spki) != string(r.root) && !after.IsEntry(spki) {
		return nil, connect.NewError(connect.CodeFailedPrecondition, l10n.T("Once removed, this entry stops being valid too, and the members it approved lose validity with it; remove it from another entry or the root entry"))
	}
	return out, nil
}
