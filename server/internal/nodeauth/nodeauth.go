// Package nodeauth is the single source of truth for reverse-node enrollment
// and connection cryptography shared by the hub and node binaries: P-256 key
// loading, hub-bound signature message formats, atomic durable file writes,
// origin normalization, and pinned-key TLS 1.3 mutual authentication inside the
// reverse WebSocket channel.
package nodeauth

import (
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/base64"
	"encoding/hex"
	"encoding/pem"
	"errors"
	"fmt"
	"math/big"
	"net"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/1molchuan/trizano/server/internal/l10n"
)

const (
	// HeaderConnectID and HeaderNodeSignature authenticate GET /nodes-connect
	// before upgrading to WebSocket.
	HeaderConnectID     = "X-Trizano-Connect-Id"
	HeaderNodeSignature = "X-Trizano-Node-Signature"
	// HeaderRevoked is set to "1" on HTTP 403 responses from /nodes-connect
	// strictly when the hub confirms the node record is deleted or its key no
	// longer matches, distinguishing permanent revocation from proxy/WAF 403s.
	HeaderRevoked = "X-Trizano-Revoked"

	// ALPN is negotiated by the inner mTLS 1.3 tunnel carried inside WebSocket.
	ALPN = "trizano-node-h2"

	// MaxPublicKeyBytes bounds P-256 SubjectPublicKeyInfo DER (91 bytes).
	MaxPublicKeyBytes = 128
	// MaxSignatureBytes bounds P-256 ASN.1 ECDSA signatures (<= 72 bytes).
	MaxSignatureBytes = 80
)

// B64 encodes raw bytes as unpadded URL-safe base64.
func B64(b []byte) string { return base64.RawURLEncoding.EncodeToString(b) }

// RandomBytes returns n cryptographically random bytes.
func RandomBytes(n int) []byte {
	b := make([]byte, n)
	rand.Read(b)
	return b
}

// KeyFingerprint returns a compact human-readable SHA-256 prefix for SPKI DER.
func KeyFingerprint(spki []byte) string {
	sum := sha256.Sum256(spki)
	return "sha256:" + hex.EncodeToString(sum[:])[:16]
}

// HubKeyHash returns the full SHA-256 hex digest of the hub's SPKI DER key,
// bound into node signatures to prevent cross-hub signature replay.
func HubKeyHash(hubSPKI []byte) string {
	sum := sha256.Sum256(hubSPKI)
	return hex.EncodeToString(sum[:])
}

// HelloMessage formats the hub identity proof signed by the hub key.
func HelloMessage(nonce []byte, ts int64) string {
	return fmt.Sprintf("trizano-hello-v1\n%s\n%d", B64(nonce), ts)
}

// EnrollNodeMessage formats the enrollment proof signed by the node key, bound
// to the target hub's public key hash.
func EnrollNodeMessage(enrollment string, challenge, hubSPKI []byte) string {
	return fmt.Sprintf("trizano-node-enroll-v2\n%s\n%s\n%s", enrollment, B64(challenge), HubKeyHash(hubSPKI))
}

// ConnectHubMessage formats the reverse-connect proof signed by the hub key.
func ConnectHubMessage(connectID string, clientNonce, challenge []byte) string {
	return fmt.Sprintf("trizano-connect-hub-v1\n%s\n%s\n%s", connectID, B64(clientNonce), B64(challenge))
}

// ConnectNodeMessage formats the reverse-connect proof signed by the node key,
// bound to the target hub's public key hash.
func ConnectNodeMessage(nodeID, connectID string, challenge, hubSPKI []byte) string {
	return fmt.Sprintf("trizano-connect-node-v2\n%s\n%s\n%s\n%s", nodeID, connectID, B64(challenge), HubKeyHash(hubSPKI))
}

// ParseP256PublicKey validates and parses a P-256 SPKI DER public key.
func ParseP256PublicKey(spki []byte) (*ecdsa.PublicKey, error) {
	if len(spki) == 0 || len(spki) > MaxPublicKeyBytes {
		return nil, fmt.Errorf("invalid public key length: %d", len(spki))
	}
	parsed, err := x509.ParsePKIXPublicKey(spki)
	if err != nil {
		return nil, err
	}
	pub, ok := parsed.(*ecdsa.PublicKey)
	if !ok || pub.Curve != elliptic.P256() {
		return nil, errors.New("public key must be P-256")
	}
	return pub, nil
}

// Sign signs sha256(msg) with a P-256 private key using ASN.1 ECDSA.
func Sign(priv *ecdsa.PrivateKey, msg string) ([]byte, error) {
	sum := sha256.Sum256([]byte(msg))
	return ecdsa.SignASN1(rand.Reader, priv, sum[:])
}

// Verify checks an ASN.1 ECDSA signature over sha256(msg).
func Verify(pub *ecdsa.PublicKey, msg string, sig []byte) bool {
	if len(sig) == 0 || len(sig) > MaxSignatureBytes {
		return false
	}
	sum := sha256.Sum256([]byte(msg))
	return ecdsa.VerifyASN1(pub, sum[:], sig)
}

// LoadKey reads an existing P-256 PKCS#8 PEM private key without creating one.
func LoadKey(path string) (*ecdsa.PrivateKey, []byte, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, nil, err
	}
	block, _ := pem.Decode(data)
	if block == nil {
		return nil, nil, fmt.Errorf("%s holds no PEM block", path)
	}
	parsed, err := x509.ParsePKCS8PrivateKey(block.Bytes)
	if err != nil {
		return nil, nil, err
	}
	key, ok := parsed.(*ecdsa.PrivateKey)
	if !ok || key.Curve != elliptic.P256() {
		return nil, nil, fmt.Errorf("%s holds no P-256 ECDSA key", path)
	}
	spki, err := x509.MarshalPKIXPublicKey(&key.PublicKey)
	return key, spki, err
}

// LoadOrCreateKey loads the P-256 key at path or generates a new one (0600).
func LoadOrCreateKey(path string) (*ecdsa.PrivateKey, []byte, error) {
	key, spki, err := LoadKey(path)
	if err == nil {
		return key, spki, nil
	}
	if !errors.Is(err, os.ErrNotExist) {
		return nil, nil, err
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return nil, nil, err
	}
	key, err = ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		return nil, nil, err
	}
	der, err := x509.MarshalPKCS8PrivateKey(key)
	if err != nil {
		return nil, nil, err
	}
	pemData := pem.EncodeToMemory(&pem.Block{Type: "PRIVATE KEY", Bytes: der})
	if err := WriteFileAtomic(path, pemData, 0o600); err != nil {
		return nil, nil, err
	}
	spki, err = x509.MarshalPKIXPublicKey(&key.PublicKey)
	return key, spki, err
}

// WriteFileAtomic writes data to path via temp file, fsync, atomic rename, and
// parent directory fsync so credentials survive power loss or crash.
func WriteFileAtomic(path string, data []byte, perm os.FileMode) error {
	dir := filepath.Dir(path)
	tmp, err := os.CreateTemp(dir, ".trizano-tmp-*")
	if err != nil {
		return err
	}
	tmpName := tmp.Name()
	cleanup := func() {
		_ = tmp.Close()
		_ = os.Remove(tmpName)
	}
	if err := tmp.Chmod(perm); err != nil {
		cleanup()
		return err
	}
	if _, err := tmp.Write(data); err != nil {
		cleanup()
		return err
	}
	if err := tmp.Sync(); err != nil {
		cleanup()
		return err
	}
	if err := tmp.Close(); err != nil {
		_ = os.Remove(tmpName)
		return err
	}
	if err := os.Rename(tmpName, path); err != nil {
		_ = os.Remove(tmpName)
		return err
	}
	return syncDir(dir)
}

// InstanceHash returns a SHA-256 hex digest of "{hostname}\n{canonical_root}"
// so the hub can reject enrolling its own local node without learning raw paths.
func InstanceHash(hostname, root string) (string, error) {
	if root == "" {
		return "", errors.New("empty node root")
	}
	abs, err := filepath.Abs(root)
	if err != nil {
		return "", err
	}
	if resolved, err := filepath.EvalSymlinks(abs); err == nil {
		abs = resolved
	} else if !errors.Is(err, os.ErrNotExist) {
		return "", err
	}
	sum := sha256.Sum256([]byte(hostname + "\n" + filepath.ToSlash(filepath.Clean(abs))))
	return hex.EncodeToString(sum[:]), nil
}

// NormalizeOrigin parses and canonicalizes a hub URL to "scheme://host[:port]"
// (lowercasing scheme/host and eliding default ports :443/:80), enforcing https
// everywhere except loopback unless allowInsecureHTTP is true.
func NormalizeOrigin(raw string, allowInsecureHTTP bool) (string, error) {
	u, err := url.Parse(strings.TrimSpace(raw))
	if err != nil {
		return "", fmt.Errorf(l10n.T("Invalid hub address %q: %w"), raw, err)
	}
	scheme := strings.ToLower(u.Scheme)
	if scheme != "https" && scheme != "http" {
		return "", fmt.Errorf(l10n.T("The hub address must start with https:// or http:// (got %q)"), raw)
	}
	host := strings.ToLower(u.Hostname())
	if host == "" {
		return "", fmt.Errorf(l10n.T("The hub address has no host name: %q"), raw)
	}
	if u.User != nil {
		return "", fmt.Errorf(l10n.T("The hub address can't contain user info: %q"), raw)
	}
	if u.Fragment != "" || u.RawQuery != "" {
		return "", fmt.Errorf(l10n.T("The hub address can't contain a query or fragment: %q"), raw)
	}
	if u.Path != "" && u.Path != "/" {
		return "", fmt.Errorf(l10n.T("The hub address should only have a scheme and host (like https://hub.example); got the path %q"), u.Path)
	}
	if scheme == "http" && !IsLoopbackHost(host) && !allowInsecureHTTP {
		return "", errors.New(l10n.T("Only https connections are allowed by default (loopback excepted); for plain http on a LAN add --allow-insecure-http"))
	}
	port := u.Port()
	if (scheme == "https" && port == "443") || (scheme == "http" && port == "80") {
		port = ""
	}
	hostPort := host
	if strings.Contains(host, ":") {
		hostPort = "[" + host + "]"
	}
	if port != "" {
		hostPort = net.JoinHostPort(host, port)
	}
	return scheme + "://" + hostPort, nil
}

// IsLoopbackHost reports whether host is a canonical loopback host name or IP.
func IsLoopbackHost(host string) bool {
	switch strings.ToLower(strings.TrimSpace(host)) {
	case "localhost", "127.0.0.1", "::1":
		return true
	default:
		return false
	}
}

// SelfSignedCert creates a self-signed X.509 certificate wrapping priv for
// pinned-key TLS 1.3 authentication inside the reverse WebSocket channel.
func SelfSignedCert(priv *ecdsa.PrivateKey, cn string) (tls.Certificate, error) {
	serial, err := rand.Int(rand.Reader, new(big.Int).Lsh(big.NewInt(1), 128))
	if err != nil {
		return tls.Certificate{}, err
	}
	now := time.Now()
	tmpl := &x509.Certificate{
		SerialNumber:          serial,
		Subject:               pkix.Name{CommonName: cn},
		NotBefore:             now.Add(-time.Hour),
		NotAfter:              now.Add(10 * 365 * 24 * time.Hour),
		KeyUsage:              x509.KeyUsageDigitalSignature,
		ExtKeyUsage:           []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth, x509.ExtKeyUsageClientAuth},
		BasicConstraintsValid: true,
	}
	der, err := x509.CreateCertificate(rand.Reader, tmpl, tmpl, &priv.PublicKey, priv)
	if err != nil {
		return tls.Certificate{}, err
	}
	return tls.Certificate{Certificate: [][]byte{der}, PrivateKey: priv}, nil
}

// ServerTLSConfig returns a TLS 1.3 server config that presents hubCert and
// requires the peer certificate's public key to match expectedNodeSPKI exactly.
func ServerTLSConfig(hubCert tls.Certificate, expectedNodeSPKI []byte) *tls.Config {
	return &tls.Config{
		MinVersion:            tls.VersionTLS13,
		Certificates:          []tls.Certificate{hubCert},
		ClientAuth:            tls.RequireAnyClientCert,
		NextProtos:            []string{ALPN},
		VerifyPeerCertificate: verifyPinnedPeer(expectedNodeSPKI),
	}
}

// ClientTLSConfig returns a TLS 1.3 client config that presents nodeCert and
// requires the server certificate's public key to match expectedHubSPKI exactly.
func ClientTLSConfig(nodeCert tls.Certificate, expectedHubSPKI []byte) *tls.Config {
	return &tls.Config{
		MinVersion:            tls.VersionTLS13,
		Certificates:          []tls.Certificate{nodeCert},
		InsecureSkipVerify:    true, // Verified strictly by pinned SPKI below.
		NextProtos:            []string{ALPN},
		VerifyPeerCertificate: verifyPinnedPeer(expectedHubSPKI),
	}
}

func verifyPinnedPeer(expectedSPKI []byte) func(rawCerts [][]byte, _ [][]*x509.Certificate) error {
	return func(rawCerts [][]byte, _ [][]*x509.Certificate) error {
		if len(rawCerts) != 1 {
			return fmt.Errorf("expected 1 peer certificate, got %d", len(rawCerts))
		}
		cert, err := x509.ParseCertificate(rawCerts[0])
		if err != nil {
			return err
		}
		gotSPKI, err := x509.MarshalPKIXPublicKey(cert.PublicKey)
		if err != nil {
			return err
		}
		if subtle.ConstantTimeCompare(gotSPKI, expectedSPKI) != 1 {
			return errors.New("peer public key does not match pinned key")
		}
		return nil
	}
}
