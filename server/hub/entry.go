package hub

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"runtime"
	"time"

	"connectrpc.com/connect/v2"
	"connectrpc.com/connect/v2/connecthttp"

	hubv1 "github.com/1molchuan/trizano/server/gen/trizano/hub/v1"
	"github.com/1molchuan/trizano/server/gen/trizano/hub/v1/hubv1connect"
	rosterv1 "github.com/1molchuan/trizano/server/gen/trizano/roster/v1"
	"github.com/1molchuan/trizano/server/hub/store"
	"github.com/1molchuan/trizano/server/internal/nodeauth"
	"github.com/1molchuan/trizano/server/internal/roster"
	"github.com/1molchuan/trizano/server/internal/version"

	"github.com/1molchuan/trizano/server/internal/l10n"
)

// JoinEntry has the entry on dataDir join the roster of the entry at
// entryURL (decentralization-spec S9.1): it enrolls its identity key as an
// entry reached at origin, which may be empty, waits for the owner to
// approve the code it prints to out, and stores the roster's root and
// statements, so the hub starting on dataDir loads that roster instead of
// starting its own. dataDir must hold no roster yet.
func JoinEntry(ctx context.Context, dataDir, entryURL, origin string, out io.Writer) error {
	target, err := nodeauth.NormalizeOrigin(entryURL, false)
	if err != nil {
		return err
	}
	if err := os.MkdirAll(dataDir, 0o700); err != nil {
		return err
	}
	st, err := store.Open(filepath.Join(dataDir, "hub.db"))
	if err != nil {
		return err
	}
	defer st.Close()
	if root, err := st.Meta(rosterRootKey); err != nil {
		return err
	} else if root != nil {
		return fmt.Errorf(l10n.T("%s already has a roster; an entry can only join from a new data directory"), dataDir)
	}
	// The identity key, in the format auth.New loads.
	key, spki, err := nodeauth.LoadOrCreateKey(filepath.Join(dataDir, "identity.pem"))
	if err != nil {
		return err
	}
	hostname, err := os.Hostname()
	if err != nil {
		return err
	}

	client := hubv1connect.NewNodeEnrollmentServiceClient(connect.NewClient(connecthttp.NewTransport(&http.Client{Timeout: 40 * time.Second}, target)))
	nonce := nodeauth.RandomBytes(32)
	start, err := client.StartNodeEnrollment(ctx, &hubv1.StartNodeEnrollmentRequest{
		Title:       hostname,
		PublicKey:   spki,
		ClientNonce: nonce,
		Metadata:    &hubv1.NodeIdentityMetadata{Hostname: hostname, Os: runtime.GOOS, Arch: runtime.GOARCH, Version: version.Version},
		Role:        hubv1.EnrollmentRole_ENROLLMENT_ROLE_ENTRY,
		Origin:      origin,
	})
	if err != nil {
		return err
	}
	entryKey, err := nodeauth.ParseP256PublicKey(start.HubPublicKey)
	if err != nil {
		return fmt.Errorf(l10n.T("Invalid entry public key: %w"), err)
	}
	if !nodeauth.Verify(entryKey, nodeauth.HelloMessage(nonce, start.HubTimestamp), start.HubSignature) {
		return errors.New(l10n.T("The entry's identity signature didn't verify; refusing to join"))
	}
	sig, err := nodeauth.Sign(key, nodeauth.EnrollNodeMessage(start.Enrollment, start.Challenge, start.HubPublicKey))
	if err != nil {
		return err
	}
	if _, err := client.FinishNodeEnrollment(ctx, &hubv1.FinishNodeEnrollmentRequest{Enrollment: start.Enrollment, Signature: sig}); err != nil {
		return err
	}
	fmt.Fprintf(out, "%s", l10n.T("Waiting for the entry to approve this machine joining…\n"))
	fmt.Fprintf(out, l10n.T("  Entry:             %s\n"), target)
	fmt.Fprintf(out, l10n.T("  Entry fingerprint: %s\n"), nodeauth.KeyFingerprint(start.HubPublicKey))
	fmt.Fprintf(out, l10n.T("  This entry:        %s\n"), hostname)
	fmt.Fprintf(out, l10n.T("  Code:              %s\n"), start.Code)
	fmt.Fprintf(out, l10n.T("Enter this 6-digit code in a signed-in web or Android app to approve it, or run on that entry's machine:\n  trizano-carbon approve %s\n"), start.Code)

	var res *hubv1.AwaitNodeEnrollmentResponse
	for res == nil || res.State == hubv1.NodeEnrollmentState_NODE_ENROLLMENT_STATE_PENDING {
		if res, err = client.AwaitNodeEnrollment(ctx, &hubv1.AwaitNodeEnrollmentRequest{Enrollment: start.Enrollment}); err != nil {
			return err
		}
	}
	switch res.State {
	case hubv1.NodeEnrollmentState_NODE_ENROLLMENT_STATE_DENIED:
		return errors.New(l10n.T("The join request was denied"))
	case hubv1.NodeEnrollmentState_NODE_ENROLLMENT_STATE_EXPIRED:
		return errors.New(l10n.T("The join request expired; run trizano-carbon entry join again"))
	}

	set := roster.NewSet()
	for _, s := range res.Statements {
		v, err := roster.Verify(s)
		if err != nil {
			return err
		}
		set.Add(v)
	}
	me := roster.Evaluate(res.Root, set).FindKey(rosterv1.Role_ROLE_ENTRY, spki)
	if me == nil {
		return fmt.Errorf(l10n.T("The roster from %s doesn't include this entry"), target)
	}
	for _, v := range set.All() {
		if err := st.AddRosterStatement(v.ID[:], v.Signed); err != nil {
			return err
		}
	}
	// The root goes last, so a join stopped halfway can run again.
	if err := st.SetMeta(rosterRootKey, res.Root); err != nil {
		return err
	}
	fmt.Fprintf(out, l10n.T("Joined; this entry's roster ID is %s. Run trizano-carbon to start it.\n"), me.ID)
	return nil
}
