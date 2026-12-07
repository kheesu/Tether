package roster

import (
	"crypto/ecdsa"
	"crypto/x509"
	"encoding/base64"
	"strings"
	"time"

	"connectrpc.com/connect/v2"
	"google.golang.org/protobuf/proto"
	"google.golang.org/protobuf/types/known/timestamppb"

	rosterv1 "github.com/1molchuan/trizano/server/gen/trizano/roster/v1"
	"github.com/1molchuan/trizano/server/internal/nodeauth"

	"github.com/1molchuan/trizano/server/internal/l10n"
)

const (
	// TicketPrefix starts every ticket string; other bearer strings are
	// legacy tokens (S10.7).
	TicketPrefix = "tt1."
	// TicketTTL is how long a ticket is valid after issue.
	TicketTTL = 30 * 24 * time.Hour

	ticketContext = "trizano-ticket-v1\n"
)

// IssueTicket signs a ticket for device with key, the issuing entry's
// identity key, valid for TicketTTL from now (S10.2). It returns the string
// form clients present and the ticket it encodes.
func IssueTicket(key *ecdsa.PrivateKey, device string, now time.Time) (string, *rosterv1.Ticket, error) {
	issuer, err := x509.MarshalPKIXPublicKey(&key.PublicKey)
	if err != nil {
		return "", nil, err
	}
	t := &rosterv1.Ticket{
		Device:     device,
		Issuer:     issuer,
		IssueTime:  timestamppb.New(now),
		ExpireTime: timestamppb.New(now.Add(TicketTTL)),
		Id:         nodeauth.RandomBytes(16),
	}
	body, err := proto.Marshal(t)
	if err != nil {
		return "", nil, err
	}
	sig, err := nodeauth.Sign(key, ticketContext+string(body))
	if err != nil {
		return "", nil, err
	}
	return TicketPrefix + nodeauth.B64(body) + "." + nodeauth.B64(sig), t, nil
}

// ParseTicket decodes a ticket string and checks its signature against the
// issuer key it names. Whether that issuer and the device are members is
// Roster.CheckTicket's call. Every failure is Unauthenticated.
func ParseTicket(s string) (*rosterv1.Ticket, error) {
	rest, ok := strings.CutPrefix(s, TicketPrefix)
	if !ok {
		return nil, connect.NewError(connect.CodeUnauthenticated, l10n.T("Malformed ticket"))
	}
	b64Body, b64Sig, ok := strings.Cut(rest, ".")
	if !ok {
		return nil, connect.NewError(connect.CodeUnauthenticated, l10n.T("Malformed ticket"))
	}
	body, err := base64.RawURLEncoding.DecodeString(b64Body)
	if err != nil {
		return nil, connect.NewError(connect.CodeUnauthenticated, l10n.T("Malformed ticket"))
	}
	sig, err := base64.RawURLEncoding.DecodeString(b64Sig)
	if err != nil {
		return nil, connect.NewError(connect.CodeUnauthenticated, l10n.T("Malformed ticket"))
	}
	t := &rosterv1.Ticket{}
	if err := proto.Unmarshal(body, t); err != nil {
		return nil, connect.NewError(connect.CodeUnauthenticated, l10n.T("Couldn't decode the ticket"))
	}
	issuer, err := nodeauth.ParseP256PublicKey(t.Issuer)
	if err != nil || !nodeauth.Verify(issuer, ticketContext+string(body), sig) {
		return nil, connect.NewError(connect.CodeUnauthenticated, l10n.T("The ticket's signature is wrong"))
	}
	return t, nil
}

// CheckTicket reports whether r accepts t at now (S10.3 steps 2 to 4): its
// issuer is an effective entry, its device an effective device, and it has
// not expired. Logouts are the caller's to check. Every failure is
// Unauthenticated.
func (r *Roster) CheckTicket(t *rosterv1.Ticket, now time.Time) error {
	switch {
	case !r.IsEntry(t.Issuer):
		return connect.NewError(connect.CodeUnauthenticated, l10n.T("The entry that issued the ticket is no longer in the roster; sign in again"))
	case r.FindID(rosterv1.Role_ROLE_DEVICE, t.Device) == nil:
		return connect.NewError(connect.CodeUnauthenticated, l10n.T("This device was removed; pair again"))
	case !now.Before(t.ExpireTime.AsTime()):
		return connect.NewError(connect.CodeUnauthenticated, l10n.T("The ticket expired; sign in again"))
	}
	return nil
}
