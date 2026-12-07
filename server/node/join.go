package node

import (
	"bytes"
	"context"
	"crypto/ecdsa"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"os/user"
	"path/filepath"
	"runtime"
	"strings"
	"time"

	"connectrpc.com/connect/v2"
	"connectrpc.com/connect/v2/connecthttp"

	hubv1 "github.com/1molchuan/trizano/server/gen/trizano/hub/v1"
	"github.com/1molchuan/trizano/server/gen/trizano/hub/v1/hubv1connect"
	"github.com/1molchuan/trizano/server/internal/nodeauth"
	"github.com/1molchuan/trizano/server/internal/version"

	"github.com/1molchuan/trizano/server/internal/l10n"
)

// Entries is what <root>/entries.json (0600) holds (decentralization-spec
// S9.2): the roster's root and the entry the node joined through, which it
// connects to until it holds a roster.
type Entries struct {
	// Root is the roster's root key, SPKI DER.
	Root      []byte    `json:"root"`
	Bootstrap Bootstrap `json:"bootstrap"`
}

// Bootstrap is the entry a node joined through.
type Bootstrap struct {
	Origin string `json:"origin"`
	// PublicKey is the entry's identity key, SPKI DER.
	PublicKey []byte `json:"public_key"`
	// NodeID is the id the entry gave the node, which the node connects
	// under until the roster names it.
	NodeID string `json:"node_id"`
}

// JoinOptions configures interactive enrollment against a hub.
type JoinOptions struct {
	HubURL            string
	Title             string
	AllowInsecureHTTP bool
	HTTPClient        *http.Client
	Out               io.Writer
	// OnCode is invoked once the 6-digit code and hub fingerprint are known.
	OnCode func(code, hubFingerprint string)
}

var (
	// ErrEnrollmentDenied is returned by Join when the hub owner denies the request.
	ErrEnrollmentDenied = errors.New(l10n.T("The node registration request was denied"))
	// ErrEnrollmentExpired is returned by Join when the 6-digit code expires before approval.
	ErrEnrollmentExpired = errors.New(l10n.T("The node registration request expired; run trizano-h3 join again"))
)

// ValidateHubURL normalizes a hub URL to its canonical origin and enforces
// https everywhere except loopback, unless allowInsecureHTTP is set.
func ValidateHubURL(raw string, allowInsecureHTTP bool) (string, error) {
	return nodeauth.NormalizeOrigin(raw, allowInsecureHTTP)
}

// LoadOrCreateNodeKey loads the node's P-256 private key from path, generating
// a new one (0600) if it does not exist yet.
func LoadOrCreateNodeKey(path string) (*ecdsa.PrivateKey, []byte, error) {
	return nodeauth.LoadOrCreateKey(path)
}

// ReadEntries loads existing entries.json (migrating legacy hub.json if present).
func ReadEntries(layout Layout) (Entries, error) {
	return loadEntries(layout)
}

// loadEntries reads entries.json, first moving over a hub.json written before
// there were several entries: its hub key becomes both the root and the
// bootstrap entry's key. A node that joined no entry has zero Entries.
func loadEntries(layout Layout) (Entries, error) {
	e, err := readEntries(layout.Entries())
	if !errors.Is(err, os.ErrNotExist) {
		return e, err
	}
	data, err := os.ReadFile(layout.hubJSON())
	if errors.Is(err, os.ErrNotExist) {
		return Entries{}, nil
	}
	if err != nil {
		return Entries{}, err
	}
	var hub struct {
		Origin       string `json:"origin"`
		HubPublicKey []byte `json:"hub_public_key"`
		NodeID       string `json:"node_id"`
	}
	if err := json.Unmarshal(data, &hub); err != nil {
		return Entries{}, fmt.Errorf("parse %s: %w", layout.hubJSON(), err)
	}
	e = Entries{Root: hub.HubPublicKey, Bootstrap: Bootstrap{Origin: hub.Origin, PublicKey: hub.HubPublicKey, NodeID: hub.NodeID}}
	if err := saveEntries(layout.Entries(), e); err != nil {
		return Entries{}, err
	}
	return e, os.Remove(layout.hubJSON())
}

func readEntries(path string) (Entries, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return Entries{}, err
	}
	var e Entries
	if err := json.Unmarshal(data, &e); err != nil {
		return Entries{}, fmt.Errorf("parse %s: %w", path, err)
	}
	return e, nil
}

// saveEntries writes entries.json atomically (with file + dir fsync) and 0600 permissions.
func saveEntries(path string, e Entries) error {
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return err
	}
	data, err := json.MarshalIndent(e, "", "  ")
	if err != nil {
		return err
	}
	data = append(data, '\n')
	return nodeauth.WriteFileAtomic(path, data, 0o600)
}

// Join enrolls this node with the hub interactively and saves entries.json
// (0600) with the roster root the entry returns and the bootstrap entry.
func Join(ctx context.Context, layout Layout, opts JoinOptions) (Entries, error) {
	origin, err := nodeauth.NormalizeOrigin(opts.HubURL, opts.AllowInsecureHTTP)
	if err != nil {
		return Entries{}, err
	}
	out := opts.Out
	if out == nil {
		out = os.Stdout
	}
	httpClient := opts.HTTPClient
	if httpClient == nil {
		httpClient = &http.Client{Timeout: 40 * time.Second}
	}

	if err := os.MkdirAll(layout.Root, 0o700); err != nil {
		return Entries{}, err
	}

	// Never ignore errors from entries.json (e.g. corrupt file or EACCES).
	prev, err := loadEntries(layout)
	if err != nil {
		return Entries{}, fmt.Errorf(l10n.T("Couldn't read the existing entry configuration %s: %w"), layout.Entries(), err)
	}

	key, spki, err := LoadOrCreateNodeKey(layout.Key())
	if err != nil {
		return Entries{}, err
	}

	hostname, err := os.Hostname()
	if err != nil {
		return Entries{}, fmt.Errorf(l10n.T("Couldn't get the host name: %w"), err)
	}
	instHash, err := nodeauth.InstanceHash(hostname, layout.Root)
	if err != nil {
		return Entries{}, fmt.Errorf(l10n.T("Couldn't compute this node's identity: %w"), err)
	}
	username := ""
	if u, err := user.Current(); err == nil {
		username = u.Username
	}
	title := strings.TrimSpace(opts.Title)
	if title == "" {
		title = hostname
	}

	client := hubv1connect.NewNodeEnrollmentServiceClient(
		connect.NewClient(connecthttp.NewTransport(httpClient, origin)),
	)
	clientNonce := nodeauth.RandomBytes(32)
	startRes, err := client.StartNodeEnrollment(ctx, &hubv1.StartNodeEnrollmentRequest{
		Title:       title,
		PublicKey:   spki,
		ClientNonce: clientNonce,
		Metadata: &hubv1.NodeIdentityMetadata{
			Hostname:     hostname,
			Os:           runtime.GOOS,
			Arch:         runtime.GOARCH,
			User:         username,
			Version:      version.Version,
			InstanceHash: instHash,
		},
	})
	if err != nil {
		return Entries{}, err
	}

	hubPub, err := nodeauth.ParseP256PublicKey(startRes.HubPublicKey)
	if err != nil {
		return Entries{}, fmt.Errorf(l10n.T("Invalid hub public key: %w"), err)
	}
	if !nodeauth.Verify(hubPub, nodeauth.HelloMessage(clientNonce, startRes.HubTimestamp), startRes.HubSignature) {
		return Entries{}, errors.New(l10n.T("The hub's identity signature didn't verify; refusing to register"))
	}

	hubFP := nodeauth.KeyFingerprint(startRes.HubPublicKey)
	// Pin strictly by the entry's key regardless of origin string: joining
	// through a different entry requires explicitly removing entries.json first.
	if prev.Bootstrap.PublicKey != nil && !bytes.Equal(prev.Bootstrap.PublicKey, startRes.HubPublicKey) {
		return Entries{}, fmt.Errorf(
			l10n.T("The local %s is pinned to another hub (fingerprint %s, address %s), while the target hub's fingerprint is %s. To switch hubs, delete %s and run join again"),
			layout.Entries(), nodeauth.KeyFingerprint(prev.Bootstrap.PublicKey), prev.Bootstrap.Origin, hubFP, layout.Entries(),
		)
	}

	enrollMsg := nodeauth.EnrollNodeMessage(startRes.Enrollment, startRes.Challenge, startRes.HubPublicKey)
	sig, err := nodeauth.Sign(key, enrollMsg)
	if err != nil {
		return Entries{}, err
	}
	finRes, err := client.FinishNodeEnrollment(ctx, &hubv1.FinishNodeEnrollmentRequest{
		Enrollment: startRes.Enrollment,
		Signature:  sig,
	})
	if err != nil {
		return Entries{}, err
	}

	var nodeID string
	var root []byte
	if finRes.State == hubv1.NodeEnrollmentState_NODE_ENROLLMENT_STATE_APPROVED && finRes.NodeId != "" {
		nodeID, root = finRes.NodeId, finRes.Root
		fmt.Fprintf(out, l10n.T("Recognized as the registered node %s (hub fingerprint: %s)\n"), nodeID, hubFP)
	} else {
		fmt.Fprintf(out, "%s", l10n.T("Waiting for the hub to approve this node…\n"))
		fmt.Fprintf(out, "  Hub:      %s\n", origin)
		fmt.Fprintf(out, l10n.T("  Hub fingerprint: %s\n"), hubFP)
		fmt.Fprintf(out, l10n.T("  Node name:       %s\n"), title)
		fmt.Fprintf(out, l10n.T("  System:          %s/%s (%s@%s)\n"), runtime.GOOS, runtime.GOARCH, username, hostname)
		fmt.Fprintf(out, l10n.T("  Code:              %s\n"), startRes.Code)
		fmt.Fprintf(out, l10n.T("Enter this 6-digit code in the web or Android app to approve it, or run on the hub's machine:\n  trizano-carbon approve %s\n"), startRes.Code)
		if opts.OnCode != nil {
			opts.OnCode(startRes.Code, hubFP)
		}

		for {
			res, err := client.AwaitNodeEnrollment(ctx, &hubv1.AwaitNodeEnrollmentRequest{
				Enrollment: startRes.Enrollment,
			})
			if err != nil {
				return Entries{}, err
			}
			switch res.State {
			case hubv1.NodeEnrollmentState_NODE_ENROLLMENT_STATE_APPROVED:
				nodeID, root = res.NodeId, res.Root
			case hubv1.NodeEnrollmentState_NODE_ENROLLMENT_STATE_DENIED:
				return Entries{}, ErrEnrollmentDenied
			case hubv1.NodeEnrollmentState_NODE_ENROLLMENT_STATE_EXPIRED:
				return Entries{}, ErrEnrollmentExpired
			default:
				continue
			}
			break
		}
	}

	e := Entries{
		Root:      root,
		Bootstrap: Bootstrap{Origin: origin, PublicKey: startRes.HubPublicKey, NodeID: nodeID},
	}
	if err := saveEntries(layout.Entries(), e); err != nil {
		return Entries{}, err
	}
	fmt.Fprintf(out, l10n.T("Registered! Node ID: %s\nConfiguration written to: %s\n"), nodeID, layout.Entries())
	if def, err := DefaultLayout(); err == nil && def.Root == layout.Root {
		fmt.Fprintf(out, "%s", l10n.T("Run this to start the node and connect to the hub:\n  trizano-h3 serve\n"))
	} else {
		fmt.Fprintf(out, l10n.T("Run this to start the node and connect to the hub:\n  trizano-h3 serve --root %s\n"), layout.Root)
	}
	return e, nil
}
