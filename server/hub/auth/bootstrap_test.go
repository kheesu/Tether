package auth

import (
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/sha256"
	"crypto/x509"
	"path/filepath"
	"strings"
	"testing"
	"time"

	hubv1 "github.com/kheesu/tether/server/gen/tether/hub/v1"
	rosterv1 "github.com/kheesu/tether/server/gen/tether/roster/v1"
	"github.com/kheesu/tether/server/hub/store"
	"github.com/kheesu/tether/server/internal/roster"
)

type emptyRoster struct{}

func (emptyRoster) Current() *roster.Roster            { return &roster.Roster{} }
func (emptyRoster) Admit(*rosterv1.Member) error       { return nil }
func (emptyRoster) Remove(rosterv1.Role, string) error { return nil }

func TestBootstrapExpiredFallsBackToNormalPairing(t *testing.T) {
	dir := t.TempDir()
	st, err := store.Open(filepath.Join(dir, "hub.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	a, err := New(filepath.Join(dir, "identity.pem"), st, nil, func(*hubv1.Event) {})
	if err != nil {
		t.Fatal(err)
	}
	a.SetRoster(emptyRoster{})

	prev := bootstrapTTL
	bootstrapTTL = -time.Second
	t.Cleanup(func() { bootstrapTTL = prev })

	boot, err := a.CreateBootstrap("https://hub.example.com")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.HasPrefix(boot.Url, "https://hub.example.com/#bootstrap=") {
		t.Fatalf("unexpected bootstrap url %q", boot.Url)
	}

	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	spki, err := x509.MarshalPKIXPublicKey(&key.PublicKey)
	if err != nil {
		t.Fatal(err)
	}
	start, err := a.StartPairing(&hubv1.StartPairingRequest{
		Title:      "Expired Phone",
		Credential: &hubv1.StartPairingRequest_DeviceKey{DeviceKey: spki},
		Bootstrap:  boot.Token,
	}, requestInfo{remoteAddr: "127.0.0.1"})
	if err != nil {
		t.Fatal(err)
	}
	msg := "tether-pair-v1\n" + start.Pairing + "\n" + b64(start.GetChallenge())
	sum := sha256.Sum256([]byte(msg))
	sig, err := ecdsa.SignASN1(rand.Reader, key, sum[:])
	if err != nil {
		t.Fatal(err)
	}
	if err := a.FinishPairing(&hubv1.FinishPairingRequest{
		Pairing: start.Pairing,
		Proof:   &hubv1.FinishPairingRequest_Signature{Signature: sig},
	}, requestInfo{remoteAddr: "127.0.0.1"}); err != nil {
		t.Fatal(err)
	}
	// Expired token must not auto-approve; pairing stays pending for 6-digit approval.
	if pending := a.Pairings(); len(pending) != 1 || pending[0].Pairing != start.Pairing {
		t.Fatalf("expected expired bootstrap to remain pending, got %+v", pending)
	}
}
