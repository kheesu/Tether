package store

import (
	"bytes"
	"context"
	"encoding/base64"
	"fmt"
	"path/filepath"
	"testing"

	hubv1 "github.com/kheesu/tether/server/gen/tether/hub/v1"
	"github.com/kheesu/tether/server/hub/auth"
	hubstore "github.com/kheesu/tether/server/hub/store"
)

func TestDeviceKeyVerifiedByHubAuth(t *testing.T) {
	dir := t.TempDir()
	keyPath := filepath.Join(dir, "device_key.pem")

	k1, err := LoadOrCreateDeviceKey(keyPath)
	if err != nil {
		t.Fatalf("LoadOrCreateDeviceKey create: %v", err)
	}
	k2, err := LoadOrCreateDeviceKey(keyPath)
	if err != nil {
		t.Fatalf("LoadOrCreateDeviceKey reload: %v", err)
	}
	if !bytes.Equal(k1.PublicKeySPKIDER(), k2.PublicKeySPKIDER()) || k1.PublicKeySPKIB64() != k2.PublicKeySPKIB64() {
		t.Fatal("reloaded device key does not match created key")
	}

	st, err := hubstore.Open(filepath.Join(dir, "hub.db"))
	if err != nil {
		t.Fatalf("open hub store: %v", err)
	}
	t.Cleanup(func() { _ = st.Close() })

	hubAuth, err := auth.New(filepath.Join(dir, "identity.pem"), st, nil, func(*hubv1.Event) {})
	if err != nil {
		t.Fatalf("auth.New: %v", err)
	}
	svc := hubAuth.AuthService()
	ctx := context.Background()

	// StartPairing + FinishPairing exercises server/hub/auth's parseDeviceKey and verify().
	start, err := svc.StartPairing(ctx, &hubv1.StartPairingRequest{
		Title: "Desktop Go Test",
		Credential: &hubv1.StartPairingRequest_DeviceKey{
			DeviceKey: k2.PublicKeySPKIDER(),
		},
	})
	if err != nil {
		t.Fatalf("StartPairing: %v", err)
	}
	msg := fmt.Sprintf("tether-pair-v1\n%s\n%s", start.Pairing, base64.RawURLEncoding.EncodeToString(start.GetChallenge()))
	sig, err := k2.SignASN1DER([]byte(msg))
	if err != nil {
		t.Fatalf("SignASN1DER: %v", err)
	}
	if _, err := svc.FinishPairing(ctx, &hubv1.FinishPairingRequest{
		Pairing: start.Pairing,
		Proof:   &hubv1.FinishPairingRequest_Signature{Signature: sig},
	}); err != nil {
		t.Fatalf("FinishPairing rejected device key signature: %v", err)
	}

	// VerifyASN1DER also verifies a Hello response signed by server/hub/auth.
	nonce := []byte("0123456789abcdef0123456789abcdef")
	hello, err := hubAuth.Hello(nonce)
	if err != nil {
		t.Fatalf("hubAuth.Hello: %v", err)
	}
	helloMsg := fmt.Sprintf("tether-hello-v1\n%s\n%d", base64.RawURLEncoding.EncodeToString(nonce), hello.Timestamp)
	if err := VerifyASN1DER(hello.PublicKey, []byte(helloMsg), hello.Signature); err != nil {
		t.Fatalf("VerifyASN1DER failed on hub Hello: %v", err)
	}
}
