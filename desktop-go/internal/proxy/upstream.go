package proxy

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/base64"
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"mime"
	"net"
	"net/http"
	"net/url"
	"os"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/coder/websocket"
	"google.golang.org/protobuf/encoding/protojson"
	"google.golang.org/protobuf/proto"

	"github.com/kheesu/tether/desktop-go/internal/l10n"
	"github.com/kheesu/tether/desktop-go/internal/store"
	hubv1 "github.com/kheesu/tether/server/gen/tether/hub/v1"
)

const (
	// ticketHeader carries a renewed ticket from an entry; kept by the proxy
	// and stripped before the response reaches the page.
	ticketHeader = "X-Tether-Token"

	helloMaxSkewMs     int64 = 5 * 60 * 1000
	happyEyeballsDelay       = 250 * time.Millisecond
	watchPath                = "/tether.hub.v1.EventService/Watch"
	watchAnswerTimeout       = 5 * time.Second
)

var protoJSONUnmarshal = protojson.UnmarshalOptions{DiscardUnknown: true}

func (s *Server) proxyHTTP(w http.ResponseWriter, r *http.Request) {
	route, ok := s.rt.Hubs.ActiveRoute()
	if !ok {
		writeText(w, http.StatusServiceUnavailable, l10n.T("Choose how to start or set a hub address first"))
		return
	}

	headers := make(http.Header)
	for name, vals := range r.Header {
		if isHopByHop(name) || strings.EqualFold(name, "Host") || strings.EqualFold(name, "Cookie") ||
			strings.EqualFold(name, "Authorization") || strings.EqualFold(name, "Origin") {
			continue
		}
		for _, v := range vals {
			headers.Add(name, v)
		}
	}

	// Failover replays the request, so buffer the body once.
	body, err := io.ReadAll(r.Body)
	if err != nil {
		writeText(w, http.StatusBadRequest, fmt.Sprintf(l10n.T("Couldn't read the request: %v"), err))
		return
	}

	hasPageOrigin := len(r.Header.Values("Origin")) > 0
	resp, checked, err := s.sendUpstream(r.Context(), route, r.Method, r.URL.RequestURI(), headers, hasPageOrigin, body)
	if err != nil {
		writeText(w, http.StatusBadGateway, err.Error())
		return
	}
	defer resp.Body.Close()

	if checked {
		s.spawnRefreshEntries(route.HubID)
	}

	dst := w.Header()
	for name, vals := range resp.Header {
		if isHopByHop(name) || strings.EqualFold(name, "Set-Cookie") ||
			strings.EqualFold(name, "Content-Length") || strings.EqualFold(name, ticketHeader) {
			continue
		}
		for _, v := range vals {
			dst.Add(name, v)
		}
	}
	w.WriteHeader(resp.StatusCode)

	var tap *rosterTap
	if route.IsRemote() && r.URL.Path == watchPath {
		hubID := route.HubID
		tap = &rosterTap{onRoster: func() { s.spawnRefreshEntries(hubID) }}
	}

	rc := http.NewResponseController(w)
	buf := make([]byte, 32<<10)
	for {
		n, readErr := resp.Body.Read(buf)
		if n > 0 {
			chunk := buf[:n]
			if tap != nil {
				tap.feed(chunk)
			}
			if _, writeErr := w.Write(chunk); writeErr != nil {
				return
			}
			_ = rc.Flush()
		}
		if readErr != nil {
			return
		}
	}
}

type attempt[T any] struct {
	value       T
	err         error
	unreachable string
}

type raceResult struct {
	key string
	err error
}

// raceHello starts Hello on current immediately and starts the next entry after
// 250ms (or immediately if current fails sooner). The first valid answer wins.
func raceHello(
	ctx context.Context,
	entries []store.Entry,
	current int,
	check func(context.Context, store.Entry) (string, error),
) (int, string, error) {
	next := (current + 1) % len(entries)
	raceCtx, cancelRace := context.WithCancel(ctx)
	defer cancelRace()

	firstCh := make(chan raceResult, 1)
	go func() {
		key, err := check(raceCtx, entries[current])
		firstCh <- raceResult{key: key, err: err}
	}()

	timer := time.NewTimer(happyEyeballsDelay)
	defer timer.Stop()

	select {
	case <-ctx.Done():
		return 0, "", ctx.Err()
	case r1 := <-firstCh:
		if r1.err == nil {
			return current, r1.key, nil
		}
		key2, err2 := check(raceCtx, entries[next])
		if err2 == nil {
			return next, key2, nil
		}
		return 0, "", fmt.Errorf("%v; %v", r1.err, err2)
	case <-timer.C:
	}

	secondCh := make(chan raceResult, 1)
	go func() {
		key, err := check(raceCtx, entries[next])
		secondCh <- raceResult{key: key, err: err}
	}()

	select {
	case <-ctx.Done():
		return 0, "", ctx.Err()
	case r1 := <-firstCh:
		if r1.err == nil {
			return current, r1.key, nil
		}
		select {
		case <-ctx.Done():
			return 0, "", ctx.Err()
		case r2 := <-secondCh:
			if r2.err == nil {
				return next, r2.key, nil
			}
			return 0, "", fmt.Errorf("%v; %v", r1.err, r2.err)
		}
	case r2 := <-secondCh:
		if r2.err == nil {
			return next, r2.key, nil
		}
		select {
		case <-ctx.Done():
			return 0, "", ctx.Err()
		case r1 := <-firstCh:
			if r1.err == nil {
				return current, r1.key, nil
			}
			return 0, "", fmt.Errorf("%v; %v", r1.err, r2.err)
		}
	}
}

// isGatewayError reports whether a response is a reverse-proxy/tunnel error
// page (502/530 without JSON) rather than a Connect error from the entry.
func isGatewayError(status int, h http.Header) bool {
	if status != http.StatusBadGateway && status != 530 {
		return false
	}
	ct, _, err := mime.ParseMediaType(h.Get("Content-Type"))
	return err != nil || !strings.EqualFold(ct, "application/json")
}

func isUnreachableErr(err error) bool {
	var opErr *net.OpError
	var dnsErr *net.DNSError
	return errors.As(err, &opErr) || errors.As(err, &dnsErr) || errors.Is(err, io.EOF) || errors.Is(err, io.ErrUnexpectedEOF)
}

func isTimeoutErr(err error) bool {
	var ne net.Error
	return errors.As(err, &ne) && ne.Timeout()
}

// viaGroup sends through the route's group: current entry first, failing over to
// the next reachable entry (and racing Hello when a multi-entry group has not
// been reached yet). Remote entries prove their pinned identity key via Hello
// before ever receiving the ticket.
func viaGroup[T any](
	ctx context.Context,
	s *Server,
	route store.Route,
	send func(context.Context, string) attempt[T],
) (T, bool, error) {
	var zero T
	var failures []string
	current := route.Current
	racedIdx := -1
	racedFresh := false
	skip := 0

	if len(route.Entries) > 1 && !s.isReached(route.HubID) {
		winner, key, err := raceHello(ctx, route.Entries, current, func(rctx context.Context, entry store.Entry) (string, error) {
			k, hErr := s.hello(rctx, entry.Origin, entry.Key)
			if hErr != nil {
				return "", fmt.Errorf("%s: %w", entry.Origin, hErr)
			}
			return k, nil
		})
		if err == nil {
			entry := route.Entries[winner]
			if winner != current {
				if err := s.rt.Hubs.SetCurrent(route.HubID, entry.Origin); err != nil {
					return zero, false, err
				}
				current = winner
			}
			fresh, err := s.recordVerified(route.HubID, entry, key)
			if err != nil {
				return zero, false, err
			}
			racedIdx = winner
			racedFresh = fresh
		} else {
			failures = append(failures, err.Error())
			skip = 2
		}
	}

	for k := skip; k < len(route.Entries); k++ {
		i := (current + k) % len(route.Entries)
		entry := route.Entries[i]

		var checked bool
		switch {
		case racedIdx == i:
			checked = racedFresh && route.Token != ""
		case route.IsRemote() && route.Token != "" && !s.isVerified(entry):
			key, err := s.hello(ctx, entry.Origin, entry.Key)
			if err != nil {
				s.markUnreachable(route.HubID)
				failures = append(failures, fmt.Sprintf("%s: %v", entry.Origin, err))
				continue
			}
			if _, err := s.recordVerified(route.HubID, entry, key); err != nil {
				return zero, false, err
			}
			checked = true
		}

		att := send(ctx, entry.Origin)
		if att.unreachable != "" {
			s.markUnreachable(route.HubID)
			failures = append(failures, fmt.Sprintf("%s: %s", entry.Origin, att.unreachable))
			continue
		}
		if i != current {
			if err := s.rt.Hubs.SetCurrent(route.HubID, entry.Origin); err != nil {
				return zero, false, err
			}
		}
		s.markReached(route.HubID)
		return att.value, checked, att.err
	}
	return zero, false, fmt.Errorf(l10n.T("Couldn't connect to the hub: %s"), strings.Join(failures, "; "))
}

func (s *Server) isVerified(entry store.Entry) bool {
	if entry.Key == "" {
		return false
	}
	s.mu.Lock()
	_, ok := s.verified[verifiedKey{origin: entry.Origin, key: entry.Key}]
	s.mu.Unlock()
	return ok
}

func (s *Server) recordVerified(hubID string, entry store.Entry, key string) (bool, error) {
	if entry.Key == "" {
		if err := s.rt.Hubs.PinKey(hubID, entry.Origin, key); err != nil {
			return false, err
		}
	}
	k := verifiedKey{origin: entry.Origin, key: key}
	s.mu.Lock()
	_, existed := s.verified[k]
	s.verified[k] = struct{}{}
	s.mu.Unlock()
	return !existed, nil
}

func (s *Server) isReached(hubID string) bool {
	s.mu.Lock()
	_, ok := s.reached[hubID]
	s.mu.Unlock()
	return ok
}

func (s *Server) markReached(hubID string) {
	s.mu.Lock()
	s.reached[hubID] = struct{}{}
	s.mu.Unlock()
}

func (s *Server) markUnreachable(hubID string) {
	s.mu.Lock()
	delete(s.reached, hubID)
	s.mu.Unlock()
}

func (s *Server) sendUpstream(
	ctx context.Context,
	route store.Route,
	method string,
	pathAndQuery string,
	headers http.Header,
	pageOrigin bool,
	body []byte,
) (*http.Response, bool, error) {
	watch := strings.HasPrefix(pathAndQuery, watchPath)
	client := s.httpClient
	if watch {
		client = s.watchClient
	}

	resp, checked, err := viaGroup(ctx, s, route, func(reqCtx context.Context, base string) attempt[*http.Response] {
		req, err := http.NewRequestWithContext(reqCtx, method, base+pathAndQuery, bytes.NewReader(body))
		if err != nil {
			return attempt[*http.Response]{err: fmt.Errorf(l10n.T("Couldn't connect to the hub (%s): %w"), base, err)}
		}
		for name, vals := range headers {
			req.Header[name] = append([]string(nil), vals...)
		}
		if pageOrigin {
			if orig := originOf(base); orig != "" {
				req.Header.Set("Origin", orig)
			}
		}
		if route.Token != "" {
			req.Header.Set("Authorization", "Bearer "+route.Token)
		}

		resp, err := client.Do(req)
		if err != nil {
			if reqCtx.Err() != nil {
				return attempt[*http.Response]{err: fmt.Errorf(l10n.T("Couldn't connect to the hub (%s): %w"), base, err)}
			}
			if watch && isTimeoutErr(err) {
				return attempt[*http.Response]{unreachable: l10n.T("the entry didn't answer the event stream")}
			}
			if isUnreachableErr(err) {
				return attempt[*http.Response]{unreachable: err.Error()}
			}
			return attempt[*http.Response]{err: fmt.Errorf(l10n.T("Couldn't connect to the hub (%s): %w"), base, err)}
		}
		if isGatewayError(resp.StatusCode, resp.Header) {
			_ = resp.Body.Close()
			return attempt[*http.Response]{unreachable: resp.Status}
		}
		return attempt[*http.Response]{value: resp}
	})
	if err != nil {
		return nil, false, err
	}
	if err := s.keepTicket(route, resp.Header); err != nil {
		_ = resp.Body.Close()
		return nil, false, err
	}
	return resp, checked, nil
}

func (s *Server) keepTicket(route store.Route, h http.Header) error {
	ticket := h.Get(ticketHeader)
	if ticket == "" {
		return nil
	}
	return s.rt.Hubs.SetHubAuth(route.HubID, ticket, "")
}

// hello asks the entry at base to sign a fresh 32-byte nonce and verifies its
// identity key (matching pinned when non-empty), clock skew (<= 5 min), and
// ECDSA-SHA256 signature. Returns the canonical base64 SPKI public key.
func (s *Server) hello(ctx context.Context, base, pinned string) (string, error) {
	var nonce [32]byte
	if _, err := rand.Read(nonce[:]); err != nil {
		return "", err
	}
	payload, err := protojson.Marshal(&hubv1.HelloRequest{Nonce: nonce[:]})
	if err != nil {
		return "", err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, base+"/tether.hub.v1.AuthService/Hello", bytes.NewReader(payload))
	if err != nil {
		return "", err
	}
	req.Header.Set("Content-Type", "application/json")

	resp, err := s.httpClient.Do(req)
	if err != nil {
		return "", err
	}
	defer resp.Body.Close()

	res := new(hubv1.HelloResponse)
	if err := readProtoJSON(resp, res); err != nil {
		return "", err
	}
	pubKeyB64 := base64.StdEncoding.EncodeToString(res.PublicKey)
	if pinned != "" && pinned != pubKeyB64 {
		return "", errors.New(l10n.T("The entry at this address isn't the one this device paired with"))
	}
	diff := time.Now().UnixMilli() - res.Timestamp
	if diff < -helloMaxSkewMs || diff > helloMaxSkewMs {
		return "", errors.New(l10n.T("The entry's clock is more than 5 minutes off from this machine's"))
	}
	msg := fmt.Sprintf("tether-hello-v1\n%s\n%s",
		base64.RawURLEncoding.EncodeToString(nonce[:]),
		strconv.FormatInt(res.Timestamp, 10),
	)
	if err := store.VerifyASN1DER(res.PublicKey, []byte(msg), res.Signature); err != nil {
		return "", fmt.Errorf(l10n.T("The Hello signature is wrong: %w"), err)
	}
	return pubKeyB64, nil
}

func readProtoJSON(resp *http.Response, dst proto.Message) error {
	raw, err := io.ReadAll(resp.Body)
	if err != nil {
		return err
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return fmt.Errorf("%s: %s", resp.Status, string(raw))
	}
	return protoJSONUnmarshal.Unmarshal(raw, dst)
}

func (s *Server) spawnRefreshEntries(hubID string) {
	s.wg.Go(func() {
		if err := s.listEntries(s.ctx, hubID); err != nil && s.ctx.Err() == nil {
			fmt.Fprintf(os.Stderr, l10n.T("Couldn't refresh the entries of hub %s: %v\n"), hubID, err)
		}
	})
}

func (s *Server) listEntries(ctx context.Context, hubID string) error {
	route, ok := s.rt.Hubs.HubRoute(hubID)
	if !ok {
		return errors.New(l10n.T("No such hub"))
	}
	hdr := http.Header{"Content-Type": {"application/json"}}
	resp, _, err := s.sendUpstream(ctx, route, http.MethodPost, "/tether.hub.v1.DeviceService/ListEntries", hdr, false, []byte("{}"))
	if err != nil {
		return err
	}
	defer resp.Body.Close()

	listed := new(hubv1.ListEntriesResponse)
	if err := readProtoJSON(resp, listed); err != nil {
		return err
	}
	entries := make([]store.EntryRef, len(listed.Entries))
	for i, e := range listed.Entries {
		entries[i] = store.EntryRef{
			ID:     strings.TrimPrefix(e.Name, "entries/"),
			Title:  e.Title,
			Origin: e.Origin,
			Key:    base64.StdEncoding.EncodeToString(e.PublicKey),
		}
	}
	return s.rt.Hubs.SetEntries(hubID, entries)
}

// rosterTap scans Connect JSON streaming envelopes (1-byte flags + 4-byte
// big-endian length + JSON message) and invokes onRoster for RosterChanged.
type rosterTap struct {
	pending  []byte
	onRoster func()
}

func (t *rosterTap) feed(chunk []byte) {
	t.pending = append(t.pending, chunk...)
	for len(t.pending) >= 5 {
		n := int(binary.BigEndian.Uint32(t.pending[1:5]))
		if len(t.pending) < 5+n {
			break
		}
		if t.pending[0]&0x02 == 0 && isRosterChanged(t.pending[5:5+n]) {
			t.onRoster()
		}
		rest := copy(t.pending, t.pending[5+n:])
		t.pending = t.pending[:rest]
	}
	if len(t.pending) == 0 && cap(t.pending) > 64<<10 {
		t.pending = nil
	}
}

func isRosterChanged(msg []byte) bool {
	var res struct {
		Event struct {
			Roster json.RawMessage `json:"roster"`
		} `json:"event"`
	}
	return json.Unmarshal(msg, &res) == nil && len(res.Event.Roster) > 0 && string(res.Event.Roster) != "null"
}

func (s *Server) proxyWebSocket(w http.ResponseWriter, r *http.Request) {
	route, ok := s.rt.Hubs.ActiveRoute()
	if !ok {
		writeText(w, http.StatusServiceUnavailable, l10n.T("Choose how to start or set a hub address first"))
		return
	}
	clientWS, err := websocket.Accept(w, r, &websocket.AcceptOptions{InsecureSkipVerify: true})
	if err != nil {
		return
	}
	clientWS.SetReadLimit(-1)
	s.bridgeWS(r.Context(), route, clientWS, r.URL.RequestURI())
}

func (s *Server) dialPreviewTunnel(ctx context.Context, node string) (*websocket.Conn, error) {
	route, ok := s.rt.Hubs.ActiveRoute()
	if !ok {
		return nil, errors.New(l10n.T("Choose how to start or set a hub address first"))
	}
	path := fmt.Sprintf("/nodes/%s/tether.node.v1.PreviewService/Dial", node)
	return s.dialUpstreamWS(ctx, route, path)
}

type wsDialResult struct {
	conn   *websocket.Conn
	header http.Header
}

func (s *Server) dialUpstreamWS(ctx context.Context, route store.Route, pathAndQuery string) (*websocket.Conn, error) {
	dialed, checked, err := viaGroup(ctx, s, route, func(dialCtx context.Context, base string) attempt[wsDialResult] {
		wsBase := base
		if rest, ok := strings.CutPrefix(base, "https://"); ok {
			wsBase = "wss://" + rest
		} else if rest, ok := strings.CutPrefix(base, "http://"); ok {
			wsBase = "ws://" + rest
		}
		hdr := make(http.Header)
		if route.Token != "" {
			hdr.Set("Authorization", "Bearer "+route.Token)
		}
		if orig := originOf(base); orig != "" {
			hdr.Set("Origin", orig)
		}

		conn, resp, err := websocket.Dial(dialCtx, wsBase+pathAndQuery, &websocket.DialOptions{
			HTTPHeader: hdr,
			HTTPClient: s.httpClient,
		})
		if err != nil {
			if resp != nil && resp.Body != nil {
				_ = resp.Body.Close()
			}
			if resp != nil && isGatewayError(resp.StatusCode, resp.Header) {
				return attempt[wsDialResult]{unreachable: resp.Status}
			}
			if dialCtx.Err() == nil && isUnreachableErr(err) {
				return attempt[wsDialResult]{unreachable: err.Error()}
			}
			return attempt[wsDialResult]{err: fmt.Errorf("upstream ws dial failed: %w", err)}
		}
		return attempt[wsDialResult]{value: wsDialResult{conn: conn, header: resp.Header}}
	})
	if err != nil {
		return nil, err
	}
	if err := s.keepTicket(route, dialed.header); err != nil {
		_ = dialed.conn.CloseNow()
		return nil, err
	}
	if checked {
		s.spawnRefreshEntries(route.HubID)
	}
	dialed.conn.SetReadLimit(-1)
	return dialed.conn, nil
}

func (s *Server) bridgeWS(parentCtx context.Context, route store.Route, clientWS *websocket.Conn, pathAndQuery string) {
	defer clientWS.CloseNow()
	upstreamWS, err := s.dialUpstreamWS(parentCtx, route, pathAndQuery)
	if err != nil {
		_ = clientWS.Close(websocket.StatusBadGateway, "")
		return
	}
	defer upstreamWS.CloseNow()

	ctx, cancel := context.WithCancel(parentCtx)
	defer cancel()

	pump := func(src, dst *websocket.Conn) {
		defer cancel()
		for {
			typ, data, err := src.Read(ctx)
			if err != nil {
				if ctx.Err() == nil {
					code := websocket.CloseStatus(err)
					if code == -1 || code == websocket.StatusNoStatusRcvd || code == websocket.StatusAbnormalClosure {
						code = websocket.StatusNormalClosure
					}
					_ = dst.Close(code, "")
				}
				return
			}
			if err := dst.Write(ctx, typ, data); err != nil {
				return
			}
		}
	}

	var wg sync.WaitGroup
	wg.Go(func() { pump(clientWS, upstreamWS) })
	wg.Go(func() { pump(upstreamWS, clientWS) })
	wg.Wait()
}

func originOf(rawURL string) string {
	u, err := url.Parse(rawURL)
	if err != nil || u.Scheme == "" || u.Host == "" {
		return ""
	}
	return u.Scheme + "://" + u.Host
}

func isHopByHop(name string) bool {
	switch http.CanonicalHeaderKey(name) {
	case "Connection", "Transfer-Encoding", "Upgrade", "Keep-Alive",
		"Proxy-Authenticate", "Proxy-Authorization", "Te", "Proxy-Connection":
		return true
	default:
		return false
	}
}
