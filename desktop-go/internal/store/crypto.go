package store

import (
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/sha256"
	"crypto/x509"
	"encoding/base64"
	"encoding/pem"
	"errors"
	"fmt"
	"os"
)

// DeviceKey is the persistent P-256 ECDSA device identity for authenticating
// against any Tether Hub (matching server/hub/auth/pairing.go; keeps the PEM
// format inherited from the earlier Tauri desktop so existing keys still work).
type DeviceKey struct {
	key     *ecdsa.PrivateKey
	spkiDER []byte
}

// LoadOrCreateDeviceKey loads a PKCS#8 PEM P-256 private key from path, or
// generates and saves one with 0600 permissions if it does not exist yet.
func LoadOrCreateDeviceKey(path string) (*DeviceKey, error) {
	var key *ecdsa.PrivateKey
	data, err := os.ReadFile(path)
	if errors.Is(err, os.ErrNotExist) {
		key, err = ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
		if err != nil {
			return nil, fmt.Errorf("generate device key: %w", err)
		}
		der, err := x509.MarshalPKCS8PrivateKey(key)
		if err != nil {
			return nil, fmt.Errorf("marshal device key: %w", err)
		}
		pemData := pem.EncodeToMemory(&pem.Block{Type: "PRIVATE KEY", Bytes: der})
		if err := writePrivateFile(path, pemData); err != nil {
			return nil, fmt.Errorf("write device key: %w", err)
		}
	} else if err != nil {
		return nil, fmt.Errorf("read device key: %w", err)
	} else {
		block, _ := pem.Decode(data)
		if block == nil {
			return nil, fmt.Errorf("%s holds no PEM block", path)
		}
		parsed, err := x509.ParsePKCS8PrivateKey(block.Bytes)
		if err != nil {
			return nil, fmt.Errorf("parse device key: %w", err)
		}
		var ok bool
		key, ok = parsed.(*ecdsa.PrivateKey)
		if !ok || key.Curve != elliptic.P256() {
			return nil, fmt.Errorf("%s holds no P-256 ECDSA key", path)
		}
	}

	spkiDER, err := x509.MarshalPKIXPublicKey(&key.PublicKey)
	if err != nil {
		return nil, fmt.Errorf("marshal SPKI public key: %w", err)
	}
	return &DeviceKey{key: key, spkiDER: spkiDER}, nil
}

// PublicKeySPKIDER returns the P-256 public key in SPKI DER form.
func (k *DeviceKey) PublicKeySPKIDER() []byte {
	out := make([]byte, len(k.spkiDER))
	copy(out, k.spkiDER)
	return out
}

// PublicKeySPKIB64 returns the standard base64-encoded SPKI DER public key.
func (k *DeviceKey) PublicKeySPKIB64() string {
	return base64.StdEncoding.EncodeToString(k.spkiDER)
}

// SignASN1DER signs sha256(message) in ASN.1 DER format, matching
// ecdsa.VerifyASN1 in server/hub/auth/pairing.go.
func (k *DeviceKey) SignASN1DER(message []byte) ([]byte, error) {
	digest := sha256.Sum256(message)
	return ecdsa.SignASN1(rand.Reader, k.key, digest[:])
}

// VerifyASN1DER checks an ASN.1 DER ECDSA-SHA256 signature over message by
// the P-256 key encoded in spkiDER.
func VerifyASN1DER(spkiDER, message, signature []byte) error {
	parsed, err := x509.ParsePKIXPublicKey(spkiDER)
	if err != nil {
		return fmt.Errorf("invalid SPKI public key: %w", err)
	}
	pub, ok := parsed.(*ecdsa.PublicKey)
	if !ok || pub.Curve != elliptic.P256() {
		return errors.New("public key must be P-256 ECDSA")
	}
	digest := sha256.Sum256(message)
	if !ecdsa.VerifyASN1(pub, digest[:], signature) {
		return errors.New("signature does not verify")
	}
	return nil
}
