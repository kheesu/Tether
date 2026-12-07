package hub

import (
	"crypto/ecdsa"
	"crypto/sha256"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/kheesu/tether/server/gen/tether/hub/v1/hubv1connect"
	rosterv1 "github.com/kheesu/tether/server/gen/tether/roster/v1"
	"github.com/kheesu/tether/server/hub/auth"
	"github.com/kheesu/tether/server/internal/roster"
)

// TestTicketCheck has requests bring tickets to the entry
// (decentralization-spec S10.3): one another entry on the roster issued
// passes, and one with a wrong signature, from an entry off the roster, of a
// removed device, expired or logged out here is Unauthenticated.
func TestTicketCheck(t *testing.T) {
	h, url := ticketHub(t, "phone", "tablet")
	vpsKey, vpsSPKI := newTestKey(t)
	if err := h.roster.Admit(&rosterv1.Member{Role: rosterv1.Role_ROLE_ENTRY, Id: "vps", PublicKey: vpsSPKI}); err != nil {
		t.Fatal(err)
	}
	strangerKey, _ := newTestKey(t)
	now := time.Now()

	if res := call(t, url, hubv1connect.DeviceServiceListDevicesProcedure, issueTicket(t, vpsKey, "phone", now), false); res.StatusCode != http.StatusOK {
		t.Errorf("ticket of another entry: %d", res.StatusCode)
	}

	body, _, _ := strings.Cut(strings.TrimPrefix(issueTicket(t, h.auth.Key(), "phone", now), roster.TicketPrefix), ".")
	_, otherSig, _ := strings.Cut(strings.TrimPrefix(issueTicket(t, h.auth.Key(), "tablet", now), roster.TicketPrefix), ".")
	tablet := issueTicket(t, h.auth.Key(), "tablet", now)
	if err := h.roster.Remove(rosterv1.Role_ROLE_DEVICE, "tablet"); err != nil {
		t.Fatal(err)
	}
	loggedOut := issueTicket(t, h.auth.Key(), "phone", now)
	if res := call(t, url, hubv1connect.AuthServiceLogoutProcedure, loggedOut, false); res.StatusCode != http.StatusOK {
		t.Fatalf("logout: %d", res.StatusCode)
	}
	for name, ticket := range map[string]string{
		"wrong signature":       roster.TicketPrefix + body + "." + otherSig,
		"issuer off the roster": issueTicket(t, strangerKey, "phone", now),
		"removed device":        tablet,
		"expired":               issueTicket(t, h.auth.Key(), "phone", now.Add(-roster.TicketTTL)),
		"logged out":            loggedOut,
	} {
		if res := call(t, url, hubv1connect.DeviceServiceListDevicesProcedure, ticket, false); res.StatusCode != http.StatusUnauthorized {
			t.Errorf("%s: %d", name, res.StatusCode)
		}
	}
}

// TestTicketRenewal brings a ticket issued over a day ago: the response
// carries a fresh ticket that signs in, and keeps it in the cookie when the
// request brought its ticket in one (decentralization-spec S10.4).
func TestTicketRenewal(t *testing.T) {
	h, url := ticketHub(t, "phone")
	old := issueTicket(t, h.auth.Key(), "phone", time.Now().Add(-25*time.Hour))

	res := call(t, url, hubv1connect.DeviceServiceListDevicesProcedure, old, false)
	fresh := res.Header.Get(auth.TicketHeader)
	if res.StatusCode != http.StatusOK || fresh == "" {
		t.Fatalf("bearer: %d, %s %q", res.StatusCode, auth.TicketHeader, fresh)
	}
	if res := call(t, url, hubv1connect.DeviceServiceListDevicesProcedure, fresh, false); res.StatusCode != http.StatusOK {
		t.Errorf("renewed ticket: %d", res.StatusCode)
	}

	res = call(t, url, hubv1connect.DeviceServiceListDevicesProcedure, old, true)
	fresh = res.Header.Get(auth.TicketHeader)
	cookie := res.Header.Get("Set-Cookie")
	if res.StatusCode != http.StatusOK || fresh == "" || !strings.Contains(cookie, auth.CookieName+"="+fresh) || !strings.Contains(cookie, "Max-Age=2592000") {
		t.Errorf("cookie: %d, %s %q, Set-Cookie %q", res.StatusCode, auth.TicketHeader, fresh, cookie)
	}
}

// TestLegacyToken brings a token issued before tickets: it signs in, and the
// response carries a ticket to use instead (decentralization-spec S10.7).
func TestLegacyToken(t *testing.T) {
	h, url := ticketHub(t, "phone")
	token := "legacy-token"
	hash := sha256.Sum256([]byte(token))
	if err := h.store.AddToken(hash[:], "phone", time.Now().Add(roster.TicketTTL)); err != nil {
		t.Fatal(err)
	}
	res := call(t, url, hubv1connect.DeviceServiceListDevicesProcedure, token, false)
	ticket := res.Header.Get(auth.TicketHeader)
	if res.StatusCode != http.StatusOK || !strings.HasPrefix(ticket, roster.TicketPrefix) {
		t.Fatalf("legacy token: %d, %s %q", res.StatusCode, auth.TicketHeader, ticket)
	}
	if res := call(t, url, hubv1connect.DeviceServiceListDevicesProcedure, ticket, false); res.StatusCode != http.StatusOK {
		t.Errorf("ticket for the legacy token: %d", res.StatusCode)
	}
}

// ticketHub serves an entry without a local node whose roster lists the
// devices, and returns it with its URL.
func ticketHub(t *testing.T, devices ...string) (*Hub, string) {
	t.Helper()
	h := rosterHub(t, Config{DataDir: t.TempDir(), NoLocalNode: true})
	for _, id := range devices {
		_, spki := newTestKey(t)
		if err := h.roster.Admit(&rosterv1.Member{Role: rosterv1.Role_ROLE_DEVICE, Id: id, PublicKey: spki}); err != nil {
			t.Fatal(err)
		}
	}
	srv := httptest.NewServer(h.Handler())
	t.Cleanup(srv.Close)
	return h, srv.URL
}

func issueTicket(t *testing.T, key *ecdsa.PrivateKey, device string, now time.Time) string {
	t.Helper()
	ticket, _, err := roster.IssueTicket(key, device, now)
	if err != nil {
		t.Fatal(err)
	}
	return ticket
}

// call makes a bare Connect JSON call of procedure with token, as a bearer
// token or in the session cookie, and returns the response.
func call(t *testing.T, url, procedure, token string, cookie bool) *http.Response {
	t.Helper()
	req, err := http.NewRequest(http.MethodPost, url+procedure, strings.NewReader("{}"))
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set("Content-Type", "application/json")
	if cookie {
		req.AddCookie(&http.Cookie{Name: auth.CookieName, Value: token})
	} else {
		req.Header.Set("Authorization", "Bearer "+token)
	}
	res, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	io.Copy(io.Discard, res.Body)
	res.Body.Close()
	return res
}
