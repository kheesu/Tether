package roster

import (
	"encoding/base64"
	"strings"
	"testing"
	"time"

	"connectrpc.com/connect/v2"
	"google.golang.org/protobuf/proto"
	"google.golang.org/protobuf/types/known/timestamppb"

	rosterv1 "github.com/kheesu/tether/server/gen/tether/roster/v1"
	"github.com/kheesu/tether/server/internal/nodeauth"
)

func issue(t *testing.T, k testKey, device string) (string, *rosterv1.Ticket) {
	t.Helper()
	s, tk, err := IssueTicket(k.priv, device, t0)
	if err != nil {
		t.Fatal(err)
	}
	return s, tk
}

func parse(t *testing.T, s string) *rosterv1.Ticket {
	t.Helper()
	tk, err := ParseTicket(s)
	if err != nil {
		t.Fatal(err)
	}
	return tk
}

// A ticket any entry issued is good at every entry, the root included.
func TestTicketGoodAtEveryEntry(t *testing.T) {
	x := newKey(t)
	f := newFixture(t, entry("vps", x), device("d1", newKey(t)))
	for _, k := range []testKey{x, f.root} {
		if err := f.r.CheckTicket(parse(t, must(issue(t, k, "d1"))), t0.Add(time.Hour)); err != nil {
			t.Fatal(err)
		}
	}
}

func must(s string, _ *rosterv1.Ticket) string { return s }

// ticketString encodes body and sig the way IssueTicket does.
func ticketString(body, sig []byte) string {
	return "tt1." + base64.RawURLEncoding.EncodeToString(body) + "." + base64.RawURLEncoding.EncodeToString(sig)
}

func TestTicketRejectsBadSignature(t *testing.T) {
	x, other := newKey(t), newKey(t)
	s, tk := issue(t, x, "d1")
	parts := strings.Split(s, ".")
	body, err := proto.Marshal(tk)
	if err != nil {
		t.Fatal(err)
	}
	tampered := proto.Clone(tk).(*rosterv1.Ticket)
	tampered.ExpireTime = timestamppb.New(t0.Add(365 * 24 * time.Hour))
	tamperedBody, err := proto.Marshal(tampered)
	if err != nil {
		t.Fatal(err)
	}
	sign := func(k testKey, input string) []byte {
		sig, err := nodeauth.Sign(k.priv, input)
		if err != nil {
			t.Fatal(err)
		}
		return sig
	}
	for name, s := range map[string]string{
		"tampered body":  "tt1." + base64.RawURLEncoding.EncodeToString(tamperedBody) + "." + parts[2],
		"other key":      ticketString(body, sign(other, "tether-ticket-v1\n"+string(body))),
		"roster context": ticketString(body, sign(x, "tether-roster-v1\n"+string(body))),
		"legacy token":   parts[1],
	} {
		t.Run(name, func(t *testing.T) {
			_, err := ParseTicket(s)
			wantCode(t, err, connect.CodeUnauthenticated)
		})
	}
}

func TestTicketIssuerNotInRoster(t *testing.T) {
	x, stranger, d1 := newKey(t), newKey(t), newKey(t)
	f := newFixture(t, device("d1", d1))
	f.admit(f.root, entry("vps", x))
	wantCode(t, f.r.CheckTicket(parse(t, must(issue(t, stranger, "d1"))), t0), connect.CodeUnauthenticated)
	// A device is no entry, whatever it signs.
	wantCode(t, f.r.CheckTicket(parse(t, must(issue(t, d1, "d1"))), t0), connect.CodeUnauthenticated)

	fromX := parse(t, must(issue(t, x, "d1")))
	if err := f.r.CheckTicket(fromX, t0); err != nil {
		t.Fatal(err)
	}
	f.removeMembers(f.root, f.find(roleEntry, x))
	wantCode(t, f.r.CheckTicket(fromX, t0), connect.CodeUnauthenticated)
}

func TestTicketDeviceRemoved(t *testing.T) {
	d1 := newKey(t)
	f := newFixture(t, device("d1", d1))
	tk := parse(t, must(issue(t, f.root, "d1")))
	if err := f.r.CheckTicket(tk, t0); err != nil {
		t.Fatal(err)
	}
	f.removeMembers(f.root, f.find(roleDevice, d1))
	wantCode(t, f.r.CheckTicket(tk, t0), connect.CodeUnauthenticated)
	wantCode(t, f.r.CheckTicket(parse(t, must(issue(t, f.root, "nobody"))), t0), connect.CodeUnauthenticated)
}

func TestTicketExpired(t *testing.T) {
	f := newFixture(t, device("d1", newKey(t)))
	tk := parse(t, must(issue(t, f.root, "d1")))
	expiry := t0.Add(TicketTTL)
	if err := f.r.CheckTicket(tk, expiry.Add(-time.Nanosecond)); err != nil {
		t.Fatal(err)
	}
	wantCode(t, f.r.CheckTicket(tk, expiry), connect.CodeUnauthenticated)
	wantCode(t, f.r.CheckTicket(tk, expiry.Add(time.Hour)), connect.CodeUnauthenticated)
}
