package roster

import (
	"crypto/sha256"
	"encoding/hex"
	"slices"
	"testing"

	"connectrpc.com/connect/v2"

	rosterv1 "github.com/kheesu/tether/server/gen/tether/roster/v1"
)

const (
	roleDevice = rosterv1.Role_ROLE_DEVICE
	roleNode   = rosterv1.Role_ROLE_NODE
	roleEntry  = rosterv1.Role_ROLE_ENTRY
)

// fixture is a roster under construction: statements go into set and r is
// re-evaluated after each change. The root is the entry "home", as after the
// migration (S8.7).
type fixture struct {
	t    testing.TB
	root testKey
	set  *Set
	r    *Roster
}

func newFixture(t testing.TB, members ...*rosterv1.Member) *fixture {
	f := &fixture{t: t, root: newKey(t), set: NewSet()}
	f.add(verified(t)(NewEpoch(f.root.priv, 1, append([]*rosterv1.Member{entry("home", f.root)}, members...), t0)))
	return f
}

func (f *fixture) add(vs ...*Verified) {
	for _, v := range vs {
		f.set.Add(v)
	}
	f.r = Evaluate(f.root.spki, f.set)
}

// fork returns a fixture holding a copy of f's statements.
func (f *fixture) fork() *fixture {
	g := &fixture{t: f.t, root: f.root, set: NewSet()}
	g.add(f.set.All()...)
	return g
}

func (f *fixture) admit(signer testKey, m *rosterv1.Member) *Verified {
	v := verified(f.t)(NewAdd(signer.priv, f.r.Epoch, m, t0))
	f.add(v)
	return v
}

func (f *fixture) remove(signer testKey, tags ...Tag) *Verified {
	v := verified(f.t)(NewRemove(signer.priv, f.r.Epoch, tags, t0))
	f.add(v)
	return v
}

// removeMembers applies Roster.Remove signed by signer.
func (f *fixture) removeMembers(signer testKey, targets ...*Member) {
	f.t.Helper()
	out, err := f.r.Remove(signer.priv, t0, targets...)
	if err != nil {
		f.t.Fatal(err)
	}
	for _, s := range out {
		f.add(verified(f.t)(s, nil))
	}
}

func (f *fixture) has(role rosterv1.Role, k testKey) bool {
	return f.r.FindKey(role, k.spki) != nil
}

func (f *fixture) find(role rosterv1.Role, k testKey) *Member {
	f.t.Helper()
	m := f.r.FindKey(role, k.spki)
	if m == nil {
		f.t.Fatalf("no %v with key %x", role, k.spki[len(k.spki)-4:])
	}
	return m
}

func TestEvaluateWithoutRootEpoch(t *testing.T) {
	root, other := newKey(t), newKey(t)
	set := NewSet()
	r := Evaluate(root.spki, set)
	if r.Epoch != 0 || len(r.Members(roleEntry)) != 0 {
		t.Fatalf("empty set evaluated to epoch %d", r.Epoch)
	}
	set.Add(verified(t)(NewEpoch(other.priv, 1, []*rosterv1.Member{entry("x", other)}, t0)))
	set.Add(verified(t)(NewAdd(root.priv, 1, device("d1", newKey(t)), t0)))
	r = Evaluate(root.spki, set)
	if r.Epoch != 0 || r.IsEntry(other.spki) || len(r.Members(roleDevice)) != 0 {
		t.Fatalf("an epoch not signed by the root counted: epoch %d, %v", r.Epoch, r.Members(roleDevice))
	}
}

func TestEpochMembers(t *testing.T) {
	d1, d2, n1 := newKey(t), newKey(t), newKey(t)
	f := newFixture(t, device("d2", d2), device("d1", d1), node("mac", n1))
	base := f.set.All()[0]
	if f.r.Epoch != 1 || !f.r.IsEntry(f.root.spki) {
		t.Fatalf("epoch %d, root is entry: %v", f.r.Epoch, f.r.IsEntry(f.root.spki))
	}
	devices := f.r.Members(roleDevice)
	if len(devices) != 2 || devices[0].ID != "d1" || devices[1].ID != "d2" {
		t.Fatalf("devices %v, want d1 and d2 by id", devices)
	}
	// d1 is the epoch's third member (index 2).
	want := sha256.Sum256(append(base.ID[:], 0, 0, 0, 2))
	if m := f.r.FindID(roleDevice, "d1"); m == nil || !slices.Equal(m.Tags, []Tag{want}) || string(m.Proto.PublicKey) != string(d1.spki) {
		t.Fatalf("d1 = %+v, want tag %x", m, want)
	}
	if f.r.FindID(roleNode, "mac") != f.find(roleNode, n1) || f.r.FindID(roleDevice, "mac") != nil || f.r.FindKey(roleDevice, n1.spki) != nil {
		t.Fatal("lookups must be per role")
	}
}

func TestAddAndRemove(t *testing.T) {
	x, d1, d2 := newKey(t), newKey(t), newKey(t)
	f := newFixture(t, entry("vps", x))
	a1 := f.admit(x, device("d1", d1))
	f.admit(f.root, device("d2", d2))
	if !f.has(roleDevice, d1) || !f.has(roleDevice, d2) {
		t.Fatal("added devices missing")
	}
	if m := f.find(roleDevice, d1); !slices.Equal(m.Tags, []Tag{Tag(a1.ID)}) {
		t.Fatalf("an add's tag is its ID: %x", m.Tags)
	}
	f.remove(f.root, f.find(roleDevice, d1).Tags...)
	if f.has(roleDevice, d1) || !f.has(roleDevice, d2) {
		t.Fatal("remove took out the wrong device")
	}
	// A signer that is no entry cannot remove.
	f.remove(d2, f.find(roleDevice, d2).Tags...)
	if !f.has(roleDevice, d2) {
		t.Fatal("a device's remove counted")
	}
	// Nor add.
	f.admit(d2, device("d3", newKey(t)))
	if len(f.r.Members(roleDevice)) != 1 {
		t.Fatal("a device's add counted")
	}
}

func TestDuplicateAddMerges(t *testing.T) {
	x, d1 := newKey(t), newKey(t)
	f := newFixture(t, entry("vps", x))
	first := device("d1", d1)
	first.Title = "first"
	second := device("d1", d1)
	second.Title = "second"
	a := f.admit(f.root, first)
	b := f.admit(x, second)
	if len(f.r.Members(roleDevice)) != 1 {
		t.Fatalf("one key added twice gave %d members", len(f.r.Members(roleDevice)))
	}
	m := f.find(roleDevice, d1)
	small, title := Tag(a.ID), "first"
	if string(b.ID[:]) < string(a.ID[:]) {
		small, title = Tag(b.ID), "second"
	}
	if len(m.Tags) != 2 || m.Tags[0] != small || m.Proto.Title != title || m.ID != "d1" {
		t.Fatalf("merged member %q tags %x, want fields of the smallest tag %x (%q)", m.Proto.Title, m.Tags, small, title)
	}
	f.remove(f.root, m.Tags[0])
	if m := f.find(roleDevice, d1); len(m.Tags) != 1 {
		t.Fatalf("removing one of two tags left %x", m.Tags)
	}
	f.remove(f.root, m.Tags...)
	if f.has(roleDevice, d1) {
		t.Fatal("removing every tag kept the member")
	}
}

func TestPasskeysMergeByCredentialID(t *testing.T) {
	f := newFixture(t)
	f.admit(f.root, &rosterv1.Member{Role: roleDevice, Id: "p1", Passkey: `{"id":"AQID","publicKey":"BAU="}`})
	f.admit(f.root, &rosterv1.Member{Role: roleDevice, Id: "p1", Passkey: `{"publicKey":"BAU=","id":"AQID","flags":{}}`})
	f.admit(f.root, &rosterv1.Member{Role: roleDevice, Id: "p2", Passkey: `{"id":"AQIE"}`})
	if ms := f.r.Members(roleDevice); len(ms) != 2 || len(ms[0].Tags) != 2 || ms[1].ID != "p2" {
		t.Fatalf("passkey devices %+v", ms)
	}
}

// A remove names the tags its signer saw; an add of the same key it did not
// see survives (add-wins).
func TestConcurrentAddAndRemove(t *testing.T) {
	a, b, d1 := newKey(t), newKey(t), newKey(t)
	f := newFixture(t, entry("a", a), entry("b", b))
	f.admit(f.root, device("d1", d1))
	seenByA := f.find(roleDevice, d1).Tags
	rm := verified(t)(NewRemove(a.priv, 1, seenByA, t0))
	readd := verified(t)(NewAdd(b.priv, 1, device("d1", d1), t0))
	for _, order := range [][]*Verified{{rm, readd}, {readd, rm}} {
		g := f.fork()
		g.add(order...)
		if m := g.find(roleDevice, d1); !slices.Equal(m.Tags, []Tag{Tag(readd.ID)}) {
			t.Fatalf("d1 tags %x, want only the concurrent add", m.Tags)
		}
	}
}

// Removing entry X keeps what X admitted before (Roster.Remove re-adds it)
// and ignores what X signs afterwards.
func TestRemovedEntryCascade(t *testing.T) {
	x, y, d1, d2, d3, n1 := newKey(t), newKey(t), newKey(t), newKey(t), newKey(t), newKey(t)
	f := newFixture(t)
	f.admit(f.root, entry("x", x))
	f.admit(x, device("d1", d1))
	f.admit(x, entry("y", y))
	f.admit(y, node("n1", n1))

	// A bare remove of X takes everything X vouched for with it.
	bare := f.fork()
	bare.remove(f.root, f.find(roleEntry, x).Tags...)
	if bare.has(roleEntry, x) || bare.has(roleDevice, d1) || bare.has(roleEntry, y) || bare.has(roleNode, n1) {
		t.Fatal("a bare remove of X kept what only X admitted")
	}

	f.removeMembers(f.root, f.find(roleEntry, x))
	if f.has(roleEntry, x) {
		t.Fatal("X still an entry")
	}
	if !f.has(roleDevice, d1) || !f.has(roleEntry, y) || !f.has(roleNode, n1) {
		t.Fatal("what X admitted before its removal fell out")
	}
	f.admit(x, device("d2", d2))
	if f.has(roleDevice, d2) {
		t.Fatal("X's add after its removal counted")
	}
	// Y, which X admitted, still signs.
	f.admit(y, device("d3", d3))
	if !f.has(roleDevice, d3) {
		t.Fatal("Y's add after X's removal did not count")
	}
}

func TestRemoveFailsWhenSignerFallsOut(t *testing.T) {
	x, y, d1 := newKey(t), newKey(t), newKey(t)
	f := newFixture(t)
	f.admit(f.root, entry("x", x))
	f.admit(x, entry("y", y))
	f.admit(y, device("d1", d1))
	if _, err := f.r.Remove(y.priv, t0, f.find(roleEntry, x)); connect.CodeOf(err) != connect.CodeFailedPrecondition {
		t.Fatalf("Y removing X, which admitted Y: %v", err)
	}
	if _, err := f.r.Remove(y.priv, t0, f.find(roleEntry, y)); connect.CodeOf(err) != connect.CodeFailedPrecondition {
		t.Fatalf("Y removing itself while d1 depends on it: %v", err)
	}
	// Nothing depends on X's own key once d1 is gone, so X may leave.
	f.removeMembers(f.root, f.find(roleDevice, d1))
	f.removeMembers(x, f.find(roleEntry, y))
	f.removeMembers(x, f.find(roleEntry, x))
	if f.has(roleEntry, x) || f.has(roleEntry, y) {
		t.Fatal("entries still present")
	}
}

func TestRemovedEntryRemoveStillCounts(t *testing.T) {
	x, d1 := newKey(t), newKey(t)
	f := newFixture(t, device("d1", d1))
	f.admit(f.root, entry("x", x))
	f.removeMembers(f.root, f.find(roleEntry, x))
	f.remove(x, f.find(roleDevice, d1).Tags...)
	if f.has(roleDevice, d1) {
		t.Fatal("a removed entry's remove did not count")
	}
}

func TestNewEpochSupersedes(t *testing.T) {
	x, d1, d2, d3 := newKey(t), newKey(t), newKey(t), newKey(t)
	f := newFixture(t, entry("x", x), device("d1", d1))
	f.admit(x, device("d3", d3))
	e2 := verified(t)(NewEpoch(f.root.priv, 2, []*rosterv1.Member{entry("home", f.root), device("d2", d2)}, t0))
	f.add(e2)
	if f.r.Epoch != 2 || f.has(roleDevice, d1) || f.has(roleDevice, d3) || f.has(roleEntry, x) || !f.has(roleDevice, d2) {
		t.Fatalf("epoch %d devices %v", f.r.Epoch, f.r.Members(roleDevice))
	}
	// Late statements of epoch 1 do not count, removes included.
	f.add(verified(t)(NewAdd(f.root.priv, 1, device("d1", d1), t0)))
	f.add(verified(t)(NewRemove(f.root.priv, 1, f.find(roleDevice, d2).Tags, t0)))
	if f.has(roleDevice, d1) || !f.has(roleDevice, d2) {
		t.Fatal("an epoch-1 statement counted in epoch 2")
	}
	// Only the root starts epochs.
	f.add(verified(t)(NewEpoch(x.priv, 3, []*rosterv1.Member{entry("x", x)}, t0)))
	if f.r.Epoch != 2 {
		t.Fatalf("an entry's epoch 3 counted")
	}
	// Two epoch-2 statements: the smaller ID is the base.
	other := verified(t)(NewEpoch(f.root.priv, 2, []*rosterv1.Member{entry("home", f.root), device("d1", d1)}, t0))
	f.add(other)
	want := d2
	if string(other.ID[:]) < string(e2.ID[:]) {
		want = d1
	}
	if !f.has(roleDevice, want) || len(f.r.Members(roleDevice)) != 1 {
		t.Fatalf("tied epochs: devices %v", f.r.Members(roleDevice))
	}
}

func TestIDConflictRenames(t *testing.T) {
	a, b, n1, n2, n3 := newKey(t), newKey(t), newKey(t), newKey(t), newKey(t)
	base := newFixture(t, entry("a", a), entry("b", b))
	add1 := verified(t)(NewAdd(a.priv, 1, node("mac", n1), t0))
	add2 := verified(t)(NewAdd(b.priv, 1, node("mac", n2), t0))
	fp := func(k testKey) string {
		sum := sha256.Sum256(k.spki)
		return hex.EncodeToString(sum[:])
	}
	keep, other := n1, n2
	if string(add2.ID[:]) < string(add1.ID[:]) {
		keep, other = n2, n1
	}
	for _, order := range [][]*Verified{{add1, add2}, {add2, add1}} {
		f := base.fork()
		f.add(order...)
		if got := f.find(roleNode, keep).ID; got != "mac" {
			t.Fatalf("smallest tag got %q, want mac", got)
		}
		if got, want := f.find(roleNode, other).ID, "mac-"+fp(other)[:4]; got != want {
			t.Fatalf("other got %q, want %q", got, want)
		}
		if f.find(roleNode, other).Proto.Id != "mac" {
			t.Fatal("renaming changed the signed member")
		}
	}

	// A node that already holds the suffixed id keeps it; the renamed one
	// takes a longer suffix.
	f := base.fork()
	f.add(add1, add2)
	f.admit(a, node("mac-"+fp(other)[:4], n3))
	if got := f.find(roleNode, n3).ID; got != "mac-"+fp(other)[:4] {
		t.Fatalf("holder of the suffixed id got %q", got)
	}
	if got, want := f.find(roleNode, other).ID, "mac-"+fp(other)[:8]; got != want {
		t.Fatalf("renamed node got %q, want %q", got, want)
	}
	if ids := []string{f.r.Members(roleNode)[0].ID, f.r.Members(roleNode)[1].ID, f.r.Members(roleNode)[2].ID}; !slices.IsSorted(ids) {
		t.Fatalf("members not sorted by id: %v", ids)
	}
}

// An entry add counts toward the structural entries only when an entry
// signed it, so a stranger cannot make itself an entry and remove members.
func TestStrangerCannotGrantItselfRemoves(t *testing.T) {
	stranger, d1 := newKey(t), newKey(t)
	f := newFixture(t, device("d1", d1))
	f.admit(stranger, entry("evil", stranger))
	f.remove(stranger, f.find(roleDevice, d1).Tags...)
	if !f.has(roleDevice, d1) || f.has(roleEntry, stranger) {
		t.Fatal("a self-signed entry add granted remove rights")
	}
}

// Targets match by identity, so a Member from an earlier evaluation still
// removes rather than being re-added as collateral.
func TestRemoveMatchesTargetsByIdentity(t *testing.T) {
	x, d1, d2 := newKey(t), newKey(t), newKey(t)
	f := newFixture(t)
	f.admit(f.root, entry("x", x))
	f.admit(x, device("d1", d1))
	stale := f.find(roleDevice, d1)
	f.admit(f.root, device("d2", d2))
	out, err := f.r.Remove(f.root.priv, t0, stale)
	if err != nil {
		t.Fatal(err)
	}
	if len(out) != 1 {
		t.Fatalf("removing d1 signed %d statements, want only the remove", len(out))
	}
	f.add(verified(t)(out[0], nil))
	if f.has(roleDevice, d1) || !f.has(roleDevice, d2) {
		t.Fatal("wrong devices after removal")
	}
}
