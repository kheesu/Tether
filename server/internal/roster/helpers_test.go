package roster

import (
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/x509"
	"testing"
	"time"

	"connectrpc.com/connect/v2"

	rosterv1 "github.com/kheesu/tether/server/gen/tether/roster/v1"
)

var t0 = time.Date(2026, 12, 1, 0, 0, 0, 0, time.UTC)

type testKey struct {
	priv *ecdsa.PrivateKey
	spki []byte
}

func newKey(t testing.TB) testKey {
	t.Helper()
	priv, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	spki, err := x509.MarshalPKIXPublicKey(&priv.PublicKey)
	if err != nil {
		t.Fatal(err)
	}
	return testKey{priv, spki}
}

func member(role rosterv1.Role, id string, k testKey) *rosterv1.Member {
	return &rosterv1.Member{Role: role, Id: id, Title: id, PublicKey: k.spki}
}

func device(id string, k testKey) *rosterv1.Member { return member(rosterv1.Role_ROLE_DEVICE, id, k) }
func node(id string, k testKey) *rosterv1.Member   { return member(rosterv1.Role_ROLE_NODE, id, k) }
func entry(id string, k testKey) *rosterv1.Member  { return member(rosterv1.Role_ROLE_ENTRY, id, k) }

// verified turns a builder's output into a verified statement.
func verified(t testing.TB) func(*rosterv1.Signed, error) *Verified {
	return func(s *rosterv1.Signed, err error) *Verified {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
		v, err := Verify(s)
		if err != nil {
			t.Fatal(err)
		}
		return v
	}
}

func wantCode(t testing.TB, err error, code connect.Code) {
	t.Helper()
	if got := connect.CodeOf(err); err == nil || got != code {
		t.Fatalf("err = %v (code %v), want code %v", err, got, code)
	}
}
