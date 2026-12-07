package roster

import (
	"slices"
	"testing"

	"connectrpc.com/connect/v2"
	"google.golang.org/protobuf/encoding/protowire"
	"google.golang.org/protobuf/proto"

	rosterv1 "github.com/kheesu/tether/server/gen/tether/roster/v1"
	"github.com/kheesu/tether/server/internal/nodeauth"
)

// signRaw signs an arbitrary body over an arbitrary signing input.
func signRaw(t *testing.T, k testKey, input string, body []byte) *rosterv1.Signed {
	t.Helper()
	sig, err := nodeauth.Sign(k.priv, input)
	if err != nil {
		t.Fatal(err)
	}
	return &rosterv1.Signed{Body: body, Signer: k.spki, Signature: sig}
}

func marshal(t *testing.T, st *rosterv1.Statement) []byte {
	t.Helper()
	b, err := proto.Marshal(st)
	if err != nil {
		t.Fatal(err)
	}
	return b
}

func addStatement(m *rosterv1.Member) *rosterv1.Statement {
	st := statement(1, t0)
	st.Kind = &rosterv1.Statement_Add{Add: &rosterv1.Add{Member: m}}
	return st
}

func TestVerifyRejectsBadSignatures(t *testing.T) {
	k, other := newKey(t), newKey(t)
	body := marshal(t, addStatement(device("d1", newKey(t))))
	tampered := slices.Clone(body)
	tampered[len(tampered)-1] ^= 1
	byOther := signRaw(t, other, "tether-roster-v1\n"+string(body), body)
	byOther.Signer = k.spki
	for name, s := range map[string]*rosterv1.Signed{
		"wrong key":     byOther,
		"wrong prefix":  signRaw(t, k, "tether-ticket-v1\n"+string(body), body),
		"tampered body": {Body: tampered, Signer: k.spki, Signature: signRaw(t, k, "tether-roster-v1\n"+string(body), body).Signature},
	} {
		t.Run(name, func(t *testing.T) {
			_, err := Verify(s)
			wantCode(t, err, connect.CodeInvalidArgument)
		})
	}
}

func TestVerifyRejectsMalformed(t *testing.T) {
	k := newKey(t)
	epoch0 := addStatement(device("d1", newKey(t)))
	epoch0.Epoch = 0
	shortTag := statement(1, t0)
	shortTag.Kind = &rosterv1.Statement_Remove{Remove: &rosterv1.Remove{Tags: [][]byte{make([]byte, 31)}}}
	for name, st := range map[string]*rosterv1.Statement{
		"add without member": addStatement(nil),
		"epoch 0":            epoch0,
		"short tag":          shortTag,
	} {
		t.Run(name, func(t *testing.T) {
			s, err := Sign(k.priv, st)
			if err != nil {
				t.Fatal(err)
			}
			_, err = Verify(s)
			wantCode(t, err, connect.CodeInvalidArgument)
		})
	}
}

func TestVerifyRejectsNewerFormat(t *testing.T) {
	k := newKey(t)
	m := device("d1", newKey(t))
	v2 := addStatement(m)
	v2.Version = 2
	// A kind added by a newer program: field 13 of the oneof, unknown here.
	futureKind := protowire.AppendTag(marshal(t, statement(1, t0)), 13, protowire.BytesType)
	futureKind = protowire.AppendBytes(futureKind, []byte{0x0a, 0x00})
	for name, body := range map[string][]byte{
		"version 2":   marshal(t, v2),
		"future kind": futureKind,
	} {
		t.Run(name, func(t *testing.T) {
			_, err := Verify(signRaw(t, k, "tether-roster-v1\n"+string(body), body))
			wantCode(t, err, connect.CodeFailedPrecondition)
		})
	}
}

func TestMergeFailsWholeBatchOnNewerFormat(t *testing.T) {
	k := newKey(t)
	good, err := NewAdd(k.priv, 1, device("d1", newKey(t)), t0)
	if err != nil {
		t.Fatal(err)
	}
	newer := addStatement(device("d2", newKey(t)))
	newer.Version = 2
	body := marshal(t, newer)
	set := NewSet()
	added, rejected, err := set.Merge([]*rosterv1.Signed{good, signRaw(t, k, "tether-roster-v1\n"+string(body), body)})
	wantCode(t, err, connect.CodeFailedPrecondition)
	if len(set.All()) != 0 || added != nil || rejected != nil {
		t.Fatalf("a failed merge stored %d statements, returned %v %v", len(set.All()), added, rejected)
	}
}

func TestMergeSkipsBadSignatures(t *testing.T) {
	k := newKey(t)
	good, err := NewAdd(k.priv, 1, device("d1", newKey(t)), t0)
	if err != nil {
		t.Fatal(err)
	}
	bad := proto.Clone(good).(*rosterv1.Signed)
	bad.Body = append(slices.Clone(bad.Body), 0)
	set := NewSet()
	added, rejected, err := set.Merge([]*rosterv1.Signed{bad, good, good})
	if err != nil {
		t.Fatal(err)
	}
	if len(added) != 1 || len(set.All()) != 1 || len(rejected) != 1 {
		t.Fatalf("added %d, holds %d, rejected %v", len(added), len(set.All()), rejected)
	}
	wantCode(t, rejected[0], connect.CodeInvalidArgument)
	added, rejected, err = set.Merge([]*rosterv1.Signed{good})
	if err != nil || len(added) != 0 || len(rejected) != 0 {
		t.Fatalf("re-merge: added %d, rejected %v, err %v", len(added), rejected, err)
	}
}

// The same body signed by two keys is two statements: keeping only the first
// to arrive would make the result depend on arrival order.
func TestSameBodyTwoSigners(t *testing.T) {
	a, b := newKey(t), newKey(t)
	body := marshal(t, addStatement(device("d1", newKey(t))))
	input := "tether-roster-v1\n" + string(body)
	set := NewSet()
	added, rejected, err := set.Merge([]*rosterv1.Signed{signRaw(t, a, input, body), signRaw(t, b, input, body)})
	if err != nil || len(rejected) != 0 {
		t.Fatalf("rejected %v, err %v", rejected, err)
	}
	if len(added) != 2 || added[0].ID == added[1].ID {
		t.Fatalf("one body by two signers stored as %d statements", len(set.All()))
	}
}
