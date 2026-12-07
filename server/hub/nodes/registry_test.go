package nodes

import (
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestNodeSshHost(t *testing.T) {
	if got := (&Node{id: "vps", dialer: &RemoteDialer{Host: "vps-hk"}}).proto(); got.SshHost != "vps-hk" || got.WslDistro != "" || got.Transport != "ssh vps-hk" {
		t.Errorf("ssh node: %v", got)
	}
	if got := (&Node{id: "win", dialer: &RemoteDialer{Host: "win-pc", Distro: "Ubuntu"}}).proto(); got.SshHost != "win-pc" || got.WslDistro != "Ubuntu" || got.Transport != "ssh win-pc · WSL Ubuntu" {
		t.Errorf("ssh WSL node: %v", got)
	}
	if got := (&Node{id: "wsl", dialer: &RemoteDialer{Distro: "Ubuntu"}}).proto(); got.SshHost != "" || got.WslDistro != "Ubuntu" || got.Transport != "WSL Ubuntu" {
		t.Errorf("local WSL node: %v", got)
	}
	if got := (&Node{id: "local", dialer: LocalDialer{}}).proto(); got.SshHost != "" {
		t.Errorf("local node: ssh_host %q, want empty", got.SshHost)
	}
}

type roundTripFunc func(*http.Request) (*http.Response, error)

func (f roundTripFunc) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

func TestProxyStripsAuthAndHardensResponses(t *testing.T) {
	var seenAuth, seenCookie string
	n := &Node{id: "rev", title: "Rev"}
	proxy := newProxy(n)
	proxy.Transport = roundTripFunc(func(req *http.Request) (*http.Response, error) {
		seenAuth = req.Header.Get("Authorization")
		seenCookie = req.Header.Get("Cookie")
		h := make(http.Header)
		h.Set("Content-Type", "text/html")
		h.Add("Set-Cookie", "tether_session=evil; Path=/")
		return &http.Response{
			StatusCode: http.StatusOK,
			Header:     h,
			Body:       io.NopCloser(strings.NewReader("<html><script>alert(1)</script></html>")),
			Request:    req,
		}, nil
	})

	req := httptest.NewRequest(http.MethodGet, "http://hub/nodes/rev/raw?workspace=w&path=evil.html", nil)
	req.Header.Set("Authorization", "Bearer super-secret-device-token")
	req.Header.Set("Cookie", "tether_session=super-secret-cookie")
	rec := httptest.NewRecorder()
	proxy.ServeHTTP(rec, req)

	if seenAuth != "" {
		t.Errorf("node received Authorization header: %q", seenAuth)
	}
	if seenCookie != "" {
		t.Errorf("node received Cookie header: %q", seenCookie)
	}
	if got := rec.Header().Values("Set-Cookie"); len(got) != 0 {
		t.Errorf("proxied response leaked Set-Cookie: %v", got)
	}
	if got := rec.Header().Get("X-Content-Type-Options"); got != "nosniff" {
		t.Errorf("X-Content-Type-Options = %q, want nosniff", got)
	}
	if got := rec.Header().Get("Content-Security-Policy"); !strings.Contains(got, "sandbox") {
		t.Errorf("Content-Security-Policy = %q, want sandbox directive", got)
	}
	if got := rec.Header().Get("Cross-Origin-Resource-Policy"); got != "same-origin" {
		t.Errorf("Cross-Origin-Resource-Policy = %q, want same-origin", got)
	}
}

func TestShouldReplace(t *testing.T) {
	tests := []struct {
		name    string
		offer   buildRef
		running buildRef
		want    bool
	}{
		{
			name:    "same build hash never replaces",
			offer:   buildRef{version: "0.6.0", build: "aaa"},
			running: buildRef{version: "0.5.0", build: "aaa"},
			want:    false,
		},
		{
			name:    "higher release replaces lower release",
			offer:   buildRef{version: "0.6.0", build: "bbb"},
			running: buildRef{version: "0.5.14", build: "aaa"},
			want:    true,
		},
		{
			name:    "equal release with different hash does not replace",
			offer:   buildRef{version: "0.5.14", build: "bbb"},
			running: buildRef{version: "0.5.14", build: "aaa"},
			want:    false,
		},
		{
			name:    "lower release does not downgrade higher release",
			offer:   buildRef{version: "0.5.14", build: "bbb"},
			running: buildRef{version: "0.6.0", build: "aaa"},
			want:    false,
		},
		{
			name:    "both dev builds replace by hash",
			offer:   buildRef{version: "0.5.14-dev", build: "bbb"},
			running: buildRef{version: "0.5.14-dev", build: "aaa"},
			want:    true,
		},
		{
			name:    "dev offer replaces release running by hash",
			offer:   buildRef{version: "0.0.0-dev", build: "bbb"},
			running: buildRef{version: "0.6.0", build: "aaa"},
			want:    true,
		},
		{
			name:    "release offer replaces dev running by hash",
			offer:   buildRef{version: "0.5.14", build: "bbb"},
			running: buildRef{version: "0.6.0-dev", build: "aaa"},
			want:    true,
		},
		{
			name:    "empty offer build never replaces",
			offer:   buildRef{version: "0.6.0", build: ""},
			running: buildRef{version: "0.5.0", build: "aaa"},
			want:    false,
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			if got := shouldReplace(tc.offer, tc.running); got != tc.want {
				t.Errorf("shouldReplace(%+v, %+v) = %v, want %v", tc.offer, tc.running, got, tc.want)
			}
		})
	}
}
