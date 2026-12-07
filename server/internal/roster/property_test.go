package roster

import (
	"encoding/hex"
	"fmt"
	"math/rand"
	"strings"
	"testing"

	"google.golang.org/protobuf/proto"

	rosterv1 "github.com/kheesu/tether/server/gen/tether/roster/v1"
)

// dump renders everything a Roster exposes, for comparing two evaluations.
func dump(t *testing.T, r *Roster) string {
	t.Helper()
	var b strings.Builder
	fmt.Fprintf(&b, "epoch %d\n", r.Epoch)
	for _, role := range []rosterv1.Role{roleDevice, roleNode, roleEntry} {
		for _, m := range r.Members(role) {
			raw, err := proto.MarshalOptions{Deterministic: true}.Marshal(m.Proto)
			if err != nil {
				t.Fatal(err)
			}
			fmt.Fprintf(&b, "%v %s %s", role, m.ID, hex.EncodeToString(raw))
			for _, tag := range m.Tags {
				fmt.Fprintf(&b, " %x", tag[:4])
			}
			b.WriteByte('\n')
		}
	}
	return b.String()
}

func setOf(vs []*Verified) *Set {
	s := NewSet()
	for _, v := range vs {
		s.Add(v)
	}
	return s
}

// TestEvaluateIgnoresOrderAndDuplicates checks S8.4's property: random sets
// of up to 30 statements (epochs, adds and removes, signed by the root, the
// entries or a stranger) evaluate to the same roster under any permutation
// and any duplication, and two replicas that exchange their statements
// through Merge converge on it.
func TestEvaluateIgnoresOrderAndDuplicates(t *testing.T) {
	const cases = 1000
	rng := rand.New(rand.NewSource(20261202))

	root := newKey(t)
	var entryKeys []testKey
	for range 4 {
		entryKeys = append(entryKeys, newKey(t))
	}
	signers := append([]testKey{root, newKey(t)}, entryKeys...) // [1] is a stranger
	pool := []*rosterv1.Member{entry("home", root)}
	for i, k := range entryKeys {
		pool = append(pool, entry(fmt.Sprintf("e%d", i), k))
	}
	for i := range 4 {
		k := newKey(t)
		pool = append(pool, device(fmt.Sprintf("d%d", i), k), device(fmt.Sprintf("d%d", i), k)) // the same key twice
		pool[len(pool)-1].Title = "again"
	}
	for i := range 4 {
		pool = append(pool, node([]string{"mac", "vps"}[i%2], newKey(t))) // contested ids
	}
	pool = append(pool,
		&rosterv1.Member{Role: roleDevice, Id: "p1", Passkey: `{"id":"AQID"}`},
		&rosterv1.Member{Role: roleDevice, Id: "p1", Passkey: `{"id":"AQID","publicKey":"BAU="}`},
		&rosterv1.Member{Role: roleDevice, Id: "p1", Passkey: `{"id":"AQIE"}`},
	)
	sign := func(k testKey, st *rosterv1.Statement) *Verified {
		v, err := sign(k.priv, st)
		if err != nil {
			t.Fatal(err)
		}
		return v
	}

	var nonEmpty, renamed, removedCases int
	for c := range cases {
		n := 1 + rng.Intn(30)
		var vs []*Verified
		var tags []Tag
		for i := range n {
			signer := signers[rng.Intn(len(signers))]
			epoch := uint64(1 + rng.Intn(2))
			st := statement(epoch, t0)
			switch p := rng.Intn(100); {
			case i == 0 && c%2 == 0, p < 12:
				if i == 0 || rng.Intn(4) > 0 {
					signer = root
				}
				if i == 0 {
					st.Epoch = 1
				}
				var ms []*rosterv1.Member
				for range 1 + rng.Intn(6) {
					ms = append(ms, pool[rng.Intn(len(pool))])
				}
				st.Kind = &rosterv1.Statement_EpochStart{EpochStart: &rosterv1.Epoch{Members: ms}}
				v := sign(signer, st)
				for j := range ms {
					tags = append(tags, epochTag(v.ID, j))
				}
				vs = append(vs, v)
			case p < 65:
				st.Kind = &rosterv1.Statement_Add{Add: &rosterv1.Add{Member: pool[rng.Intn(len(pool))]}}
				v := sign(signer, st)
				tags = append(tags, Tag(v.ID))
				vs = append(vs, v)
			default:
				var rm []Tag
				for range 1 + rng.Intn(3) {
					if len(tags) == 0 {
						break
					}
					rm = append(rm, tags[rng.Intn(len(tags))])
				}
				vs = append(vs, sign(signer, removeStatement(epoch, rm, t0)))
			}
		}

		ref := Evaluate(root.spki, setOf(vs))
		want := dump(t, ref)
		if len(ref.Members(roleDevice))+len(ref.Members(roleNode)) > 0 {
			nonEmpty++
		}
		for _, role := range []rosterv1.Role{roleDevice, roleNode} {
			for _, m := range ref.Members(role) {
				if m.ID != m.Proto.Id {
					renamed++
				}
			}
		}
		for _, v := range vs {
			if v.Statement.GetRemove() != nil && v.Statement.Epoch == ref.Epoch {
				removedCases++
				break
			}
		}

		for variant := range 4 {
			shuffled := append([]*Verified(nil), vs...)
			for range rng.Intn(n + 1) {
				shuffled = append(shuffled, vs[rng.Intn(n)])
			}
			rng.Shuffle(len(shuffled), func(i, j int) { shuffled[i], shuffled[j] = shuffled[j], shuffled[i] })
			if got := dump(t, Evaluate(root.spki, setOf(shuffled))); got != want {
				t.Fatalf("case %d variant %d: order changed the roster\nwant:\n%s\ngot:\n%s", c, variant, want, got)
			}
		}

		// Two replicas hold overlapping halves, then exchange everything.
		cut := rng.Intn(n + 1)
		a, b := setOf(vs[:cut]), setOf(vs[cut/2:])
		exchange := func(from, to *Set) {
			var batch []*rosterv1.Signed
			for _, v := range from.All() {
				batch = append(batch, v.Signed)
			}
			if _, rejected, err := to.Merge(batch); err != nil || len(rejected) != 0 {
				t.Fatalf("case %d: merge rejected %v, err %v", c, rejected, err)
			}
		}
		exchange(a, b)
		exchange(b, a)
		for _, s := range []*Set{a, b} {
			if got := dump(t, Evaluate(root.spki, s)); got != want {
				t.Fatalf("case %d: replicas did not converge\nwant:\n%s\ngot:\n%s", c, want, got)
			}
		}
	}
	t.Logf("%d cases: %d with members, %d renamed members, %d with removes in the current epoch", cases, nonEmpty, renamed, removedCases)
	if nonEmpty < cases/2 || renamed < 50 || removedCases < cases/4 {
		t.Fatalf("generator too weak: %d with members, %d renamed, %d with removes", nonEmpty, renamed, removedCases)
	}
}
