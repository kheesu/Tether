// Package nodes connects the hub to its nodes and keeps those connections up.
package nodes

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"log/slog"
	"net/http"
	"net/http/httputil"
	"os"
	"slices"
	"sync"
	"time"

	"connectrpc.com/connect/v2"
	"connectrpc.com/connect/v2/connecthttp"
	"golang.org/x/net/http2"
	"google.golang.org/protobuf/proto"
	"google.golang.org/protobuf/types/known/timestamppb"

	hubv1 "github.com/kheesu/tether/server/gen/tether/hub/v1"
	nodev1 "github.com/kheesu/tether/server/gen/tether/node/v1"
	"github.com/kheesu/tether/server/gen/tether/node/v1/nodev1connect"
	"github.com/kheesu/tether/server/internal/version"

	"github.com/kheesu/tether/server/internal/l10n"
)

const (
	minBackoff = time.Second
	maxBackoff = 30 * time.Second
	// A connection that stayed up this long resets the backoff.
	stableAfter = time.Minute
	// installChunkSize is the most program bytes a reverse node is sent in
	// one InstallBuild message. Smaller chunks compress just as well as 1 MiB
	// while keeping proxy/tunnel buffers smaller so control frames aren't starved.
	installChunkSize = 256 << 10
)

// A link can go silent without closing, as when the network under ssh goes
// away, and ssh notices only after its keepalives fail for most of a minute.
// A link idle for linkIdle is pinged; one that does not answer the ping, or
// accept a write, within linkTimeout is closed, which fails its requests and
// has the hub dial again.
var (
	linkIdle    = 10 * time.Second
	linkTimeout = 5 * time.Second
	// Reverse nodes cross WAN proxies/tunnels where RTT and bulk-upload
	// backpressure can briefly exceed 5s; a wider timeout avoids tearing down
	// healthy slow links during InstallBuild.
	reverseLinkIdle    = 30 * time.Second
	reverseLinkTimeout = 15 * time.Second
)

var (
	// ErrOffline is returned for requests to a node the hub is not connected to.
	ErrOffline = errors.New("node is offline")
	// errReplaced ends a connection to a daemon that was told to exit so the
	// current build can take its place.
	errReplaced = errors.New("daemon replaced by the current build")
)

// Node is the hub's side of one node: a supervised connection, the API
// requests are proxied over and the node's event stream.
type Node struct {
	id             string
	title          string
	keyFingerprint string
	dialer         Dialer
	publish        func(*hubv1.Event)
	onBridge       func() BridgeHandler
	onRoster       func() RosterHooks
	renamed        func() map[string]string
	entry          func() (key []byte, id string)
	onSeen         func(time.Time)
	proxy          *httputil.ReverseProxy
	cancel         context.CancelFunc
	done           chan struct{}

	mu       sync.Mutex
	state    hubv1.NodeState
	phase    string
	err      string
	info     *nodev1.NodeInfo
	cc       *http2.ClientConn
	lastSeen time.Time
	// The build an online node should run but does not, yet.
	pendingBuild string
}

func dialerKind(d Dialer) hubv1.NodeKind {
	switch d.(type) {
	case LocalDialer, *LocalDialer:
		return hubv1.NodeKind_NODE_KIND_LOCAL
	case *RemoteDialer:
		return hubv1.NodeKind_NODE_KIND_SSH
	case *ReverseDialer:
		return hubv1.NodeKind_NODE_KIND_REVERSE
	default:
		return hubv1.NodeKind_NODE_KIND_UNSPECIFIED
	}
}

func (n *Node) Name() string { return "nodes/" + n.id }

func (n *Node) proto() *hubv1.Node {
	n.mu.Lock()
	defer n.mu.Unlock()
	node := &hubv1.Node{
		Name:           n.Name(),
		Title:          n.title,
		Transport:      n.dialer.Transport(),
		State:          n.state,
		Phase:          n.phase,
		Error:          n.err,
		Info:           proto.Clone(n.info).(*nodev1.NodeInfo),
		Kind:           dialerKind(n.dialer),
		KeyFingerprint: n.keyFingerprint,
		PendingBuild:   n.pendingBuild,
		// The hub runs the node on its own machine.
		EntryHost: dialerKind(n.dialer) == hubv1.NodeKind_NODE_KIND_LOCAL,
	}
	if !n.lastSeen.IsZero() {
		node.LastSeenTime = timestamppb.New(n.lastSeen)
	}
	if d, ok := n.dialer.(*RemoteDialer); ok {
		node.SshHost, node.WslDistro = d.Host, d.Distro
	}
	return node
}

func (n *Node) update(f func()) {
	n.mu.Lock()
	f()
	n.mu.Unlock()
	n.publish(&hubv1.Event{Kind: &hubv1.Event_Node{Node: &hubv1.NodeChanged{Node: n.proto()}}})
}

func (n *Node) connecting(phase string) {
	n.update(func() {
		n.state, n.phase, n.err, n.info, n.cc, n.pendingBuild = hubv1.NodeState_NODE_STATE_CONNECTING, phase, "", nil, nil, ""
	})
}

// run keeps the node connected until ctx ends.
func (n *Node) run(ctx context.Context) {
	defer close(n.done)
	rev, isReverse := n.dialer.(*ReverseDialer)
	backoff := minBackoff
	for ctx.Err() == nil {
		start := time.Now()
		err := n.connect(ctx)
		if ctx.Err() != nil {
			return
		}
		if errors.Is(err, errReplaced) {
			slog.Info("node daemon replaced", "node", n.id)
			continue
		}
		if isReverse {
			wasOnline := n.online()
			var seen time.Time
			if wasOnline {
				seen = time.Now()
			}
			if rev.HasPending() {
				slog.Info("reverse node connection replaced", "node", n.id)
				n.mu.Lock()
				n.cc = nil
				if !seen.IsZero() {
					n.lastSeen = seen
				}
				n.mu.Unlock()
				if !seen.IsZero() {
					n.onSeen(seen)
				}
				continue
			}
			slog.Warn("reverse node disconnected", "node", n.id, "err", err)
			errMsg := ""
			if !wasOnline && err != nil {
				errMsg = err.Error()
			}
			n.update(func() {
				n.state, n.phase, n.err, n.info, n.cc, n.pendingBuild = hubv1.NodeState_NODE_STATE_OFFLINE, "", errMsg, nil, nil, ""
				if !seen.IsZero() {
					n.lastSeen = seen
				}
			})
			if !seen.IsZero() {
				n.onSeen(seen)
			}
			continue
		}
		slog.Warn("node disconnected", "node", n.id, "err", err)
		n.dialer.Reset()
		wasOnline := n.online()
		var seen time.Time
		if wasOnline {
			seen = time.Now()
		}
		n.update(func() {
			n.state, n.phase, n.err, n.info, n.cc, n.pendingBuild = hubv1.NodeState_NODE_STATE_OFFLINE, "", err.Error(), nil, nil, ""
			if !seen.IsZero() {
				n.lastSeen = seen
			}
		})
		if !seen.IsZero() {
			n.onSeen(seen)
		}
		if time.Since(start) > stableAfter {
			backoff = minBackoff
		}
		select {
		case <-time.After(backoff):
		case <-ctx.Done():
			return
		}
		backoff = min(backoff*2, maxBackoff)
	}
}

// connect dials the node and watches its events until the connection fails.
// Clients get the events through watches of their own; this one tells when
// the last turn on a daemon to replace has ended and when the node's roster
// changed.
func (n *Node) connect(ctx context.Context) error {
	rev, isReverse := n.dialer.(*ReverseDialer)
	if !isReverse {
		n.connecting(l10n.T("Connecting"))
	}
	link, err := n.dialer.Dial(ctx, n.connecting)
	if err != nil {
		return err
	}
	defer link.Close()
	idle, timeout := linkIdle, linkTimeout
	if isReverse {
		idle, timeout = reverseLinkIdle, reverseLinkTimeout
	}
	cc, err := (&http2.Transport{
		AllowHTTP:        true,
		ReadIdleTimeout:  idle,
		PingTimeout:      timeout,
		WriteByteTimeout: timeout,
	}).NewClientConn(link)
	if err != nil {
		return err
	}
	defer cc.Close()
	client := connect.NewClient(connecthttp.NewTransport(&http.Client{Transport: cc}, "http://node"))
	system := nodev1connect.NewSystemServiceClient(client)

	res, err := system.GetInfo(ctx, &nodev1.GetInfoRequest{})
	if err != nil {
		return err
	}
	// A daemon of another build is replaced right away when no turn runs on
	// it; otherwise when its last running turn ends, not cutting one off.
	pending := ""
	var pushPath, pushVersion string
	runningRef := buildRef{version: res.Info.Version, build: res.Info.Build}
	if isReverse {
		wantBuild, wantVer, wantPath, isRoot := rev.ExpectedBuild(res.Info.Os, res.Info.Arch)
		offer := buildRef{version: wantVer, build: wantBuild}
		if res.Info.Build != "" && shouldReplace(offer, runningRef) && (isRoot || (version.IsRelease(wantVer) && version.IsRelease(res.Info.Version))) {
			busy, err := running(ctx, client)
			if err != nil {
				return err
			}
			if !busy {
				return n.installBuild(ctx, cc, wantVer, wantPath)
			}
			slog.Info("reverse node runs another build; pushing after its turns end", "node", n.id, "running", res.Info.Build, "running_version", res.Info.Version, "hub", wantBuild, "hub_version", wantVer)
			pending, pushPath, pushVersion = wantBuild, wantPath, wantVer
		}
	} else if shouldReplace(buildRef{version: link.Version, build: link.Build}, runningRef) {
		busy, err := running(ctx, client)
		if err != nil {
			return err
		}
		if !busy {
			return n.replace(ctx, client, link.Build)
		}
		slog.Info("node runs another build; replacing it after its turns end", "node", n.id, "running", res.Info.Build, "running_version", res.Info.Version, "current", link.Build, "current_version", link.Version)
		pending = link.Build
	}

	stream, err := nodev1connect.NewEventServiceClient(client).Watch(ctx, &nodev1.WatchRequest{})
	if err != nil {
		return err
	}
	defer stream.Close()
	bridgeCtx, cancelBridge := context.WithCancel(ctx)
	defer cancelBridge()
	bridgeReady := make(chan struct{})
	go n.runBridge(bridgeCtx, system, bridgeReady)
	select {
	case <-bridgeReady:
	case <-time.After(2 * time.Second):
	case <-ctx.Done():
		return ctx.Err()
	}
	now := time.Now()
	n.update(func() {
		n.state, n.phase, n.err, n.info, n.cc, n.lastSeen, n.pendingBuild = hubv1.NodeState_NODE_STATE_ONLINE, "", "", res.Info, cc, now, pending
	})
	n.onSeen(now)
	go n.onRoster().Online(n.proto())
	for {
		msg, err := stream.Receive()
		if err != nil {
			return err
		}
		if msg.Event.GetRoster() != nil {
			go n.onRoster().Changed(n.id)
		}
		if pending == "" || !endsTurn(msg.Event) {
			continue
		}
		busy, err := running(ctx, client)
		if err != nil {
			return err
		}
		if !busy {
			if isReverse {
				return n.installBuild(ctx, cc, pushVersion, pushPath)
			}
			return n.replace(ctx, client, pending)
		}
	}
}

type buildRef struct {
	version string
	build   string
}

// shouldReplace reports whether a node running `running` should be replaced
// with `offer`. Release builds only upgrade (higher version wins; equal or
// lower versions never downgrade). When either side is a development build,
// any differing build hash triggers replacement.
func shouldReplace(offer, running buildRef) bool {
	if offer.build == "" || offer.build == running.build {
		return false
	}
	if version.IsRelease(offer.version) && version.IsRelease(running.version) {
		return version.Compare(offer.version, running.version) > 0
	}
	return true
}

// endsTurn reports whether ev may leave the node without a running turn: a
// session that is not running, or one gone.
func endsTurn(ev *nodev1.Event) bool {
	switch k := ev.Kind.(type) {
	case *nodev1.Event_Session:
		return k.Session.Session.State != nodev1.SessionState_SESSION_STATE_RUNNING
	case *nodev1.Event_SessionRemoved:
		return true
	}
	return false
}

// running reports whether a turn runs on the node.
func running(ctx context.Context, client *connect.Client) (bool, error) {
	list, err := nodev1connect.NewSessionServiceClient(client).ListSessions(ctx, &nodev1.ListSessionsRequest{})
	if err != nil {
		return false, err
	}
	for _, s := range list.Sessions {
		if s.State == nodev1.SessionState_SESSION_STATE_RUNNING {
			return true, nil
		}
	}
	return false, nil
}

// replace asks a daemon of another build to exit and returns errReplaced
// once it has, so the next dial starts the current one.
func (n *Node) replace(ctx context.Context, client *connect.Client, current string) error {
	n.connecting(l10n.T("Updating node program ") + current)
	// The watch ends when the daemon exits, which is when the next dial can
	// start the current build.
	gone, err := nodev1connect.NewEventServiceClient(client).Watch(ctx, &nodev1.WatchRequest{})
	if err != nil {
		return err
	}
	defer gone.Close()
	if _, err := nodev1connect.NewSystemServiceClient(client).Shutdown(ctx, &nodev1.ShutdownRequest{}); err != nil {
		return err
	}
	for {
		if _, err := gone.Receive(); err != nil {
			return errReplaced
		}
	}
}

// installBuild streams the node program at path to a reverse node, which
// switches to it and reconnects (decentralization-spec S17).
func (n *Node) installBuild(ctx context.Context, cc *http2.ClientConn, ver, path string) error {
	data, err := os.ReadFile(path)
	if err != nil {
		return err
	}
	sum := sha256.Sum256(data)
	build := hex.EncodeToString(sum[:])[:12]
	n.connecting(l10n.T("Updating node program ") + build)
	ctx, cancel := context.WithTimeout(ctx, installTimeout)
	defer cancel()
	// Gzip cuts a ~30 MB node binary roughly in half on the wire while remaining
	// backwards-compatible with every node server (connecthttp registers gzip by default).
	system := nodev1connect.NewSystemServiceClient(
		connect.NewClient(connecthttp.NewTransport(&http.Client{Transport: cc}, "http://node", connecthttp.WithSendGzip())),
	)
	stream, err := system.InstallBuild(ctx)
	if err != nil {
		return err
	}
	if err := stream.Send(&nodev1.InstallBuildRequest{Kind: &nodev1.InstallBuildRequest_Start{Start: &nodev1.InstallBuildStart{
		Version: ver, Build: build, Sha256: sum[:], Size: uint64(len(data)),
	}}}); err == nil {
		for chunk := range slices.Chunk(data, installChunkSize) {
			// A node that refuses the build ends the stream; CloseAndReceive says why.
			if stream.Send(&nodev1.InstallBuildRequest{Kind: &nodev1.InstallBuildRequest_Chunk{Chunk: chunk}}) != nil {
				break
			}
		}
	}
	if _, err := stream.CloseAndReceive(); err != nil {
		return err
	}
	return errReplaced
}

func (n *Node) online() bool {
	n.mu.Lock()
	defer n.mu.Unlock()
	return n.cc != nil
}

// runBridge maintains the bidirectional control stream so sessions running on
// this node can invoke cross-node orchestration through the hub, retrying with
// bounded backoff if the stream drops while the node connection stays alive.
func (n *Node) runBridge(ctx context.Context, system nodev1connect.SystemServiceClient, ready chan struct{}) {
	var once sync.Once
	signalReady := func() { once.Do(func() { close(ready) }) }
	defer signalReady()

	backoff := time.Second
	for ctx.Err() == nil {
		started := time.Now()
		n.serveBridgeOnce(ctx, system, signalReady)
		if ctx.Err() != nil {
			return
		}
		if time.Since(started) > stableAfter {
			backoff = time.Second
		}
		select {
		case <-time.After(backoff):
		case <-ctx.Done():
			return
		}
		backoff = min(backoff*2, 10*time.Second)
	}
}

func (n *Node) serveBridgeOnce(ctx context.Context, system nodev1connect.SystemServiceClient, onHello func()) {
	stream, err := system.OpenControlBridge(ctx)
	if err != nil {
		onHello()
		return
	}
	defer stream.Close()
	entryKey, entryID := n.entry()
	if err := stream.Send(&nodev1.OpenControlBridgeRequest{
		Kind: &nodev1.OpenControlBridgeRequest_Hello{Hello: &nodev1.BridgeHello{NodeId: n.id, EntryKey: entryKey, EntryId: entryID, Renamed: n.renamed()}},
	}); err != nil {
		onHello()
		return
	}
	onHello()
	var sendMu sync.Mutex
	reply := func(r *nodev1.BridgeReply) {
		sendMu.Lock()
		_ = stream.Send(&nodev1.OpenControlBridgeRequest{
			Kind: &nodev1.OpenControlBridgeRequest_Reply{Reply: r},
		})
		sendMu.Unlock()
	}
	for {
		call, err := stream.Receive()
		if err != nil {
			return
		}
		go func(call *nodev1.OpenControlBridgeResponse) {
			handler := n.onBridge()
			if handler == nil {
				reply(&nodev1.BridgeReply{CallId: call.CallId, ErrorCode: "unavailable", ErrorMessage: l10n.T("The hub's orchestration bridge isn't enabled")})
				return
			}
			callCtx, cancel := context.WithTimeout(ctx, 45*time.Second)
			defer cancel()
			out, err := handler(callCtx, n.id, call.Method, call.Payload)
			if err != nil {
				reply(&nodev1.BridgeReply{CallId: call.CallId, ErrorCode: connect.CodeOf(err).String(), ErrorMessage: err.Error()})
				return
			}
			reply(&nodev1.BridgeReply{CallId: call.CallId, Payload: out})
		}(call)
	}
}

// RoundTrip sends a proxied API request over the node's connection.
func (n *Node) RoundTrip(req *http.Request) (*http.Response, error) {
	n.mu.Lock()
	cc := n.cc
	n.mu.Unlock()
	if cc == nil {
		return nil, ErrOffline
	}
	return cc.RoundTrip(req)
}

// stop ends the supervision and the connection. Cancel ctx before closing the
// reverse dialer so run observes cancellation immediately and does not emit a
// spurious OFFLINE transition while shutting down.
func (n *Node) stop() {
	n.cancel()
	if rev, ok := n.dialer.(*ReverseDialer); ok {
		rev.Close()
	}
	<-n.done
}
