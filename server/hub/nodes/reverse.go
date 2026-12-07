package nodes

import (
	"context"
	"errors"
	"net"
	"sync"

	"github.com/1molchuan/trizano/server/internal/l10n"
)

// ReverseDialer waits for an enrolled node to connect outbound to the hub over
// /nodes-connect. Unlike active dialers, it never initiates connections: the
// node stays OFFLINE until Accept hands in a connection.
type ReverseDialer struct {
	// ExpectedBuild returns the hub's expected node build hash, version, binary
	// path for os/arch, and whether this entry is the roster's root, or empty
	// strings when unknown.
	ExpectedBuild func(goos, goarch string) (build, version, path string, root bool)

	mu      sync.Mutex
	active  net.Conn
	pending net.Conn
	closed  bool
	notify  chan struct{}
	done    chan struct{}
}

// NewReverseDialer constructs a ReverseDialer ready to accept connections.
func NewReverseDialer(expectedBuild func(goos, goarch string) (build, version, path string, root bool)) *ReverseDialer {
	if expectedBuild == nil {
		expectedBuild = func(string, string) (string, string, string, bool) { return "", "", "", false }
	}
	return &ReverseDialer{
		ExpectedBuild: expectedBuild,
		notify:        make(chan struct{}, 1),
		done:          make(chan struct{}),
	}
}

func (d *ReverseDialer) Transport() string { return "reverse" }

// Reset does nothing: a reverse dialer keeps no hub-initiated master link, and
// must not drop a replacement connection already queued in pending.
func (d *ReverseDialer) Reset() {}

// Accept installs conn as the next connection for this node, closing any
// currently active or queued connection first so two h2c links never race for
// the node's control bridge.
func (d *ReverseDialer) Accept(conn net.Conn) error {
	d.mu.Lock()
	if d.closed {
		d.mu.Unlock()
		conn.Close()
		return errors.New("node removed")
	}
	oldActive := d.active
	oldPending := d.pending
	d.active = nil
	d.pending = conn
	select {
	case d.notify <- struct{}{}:
	default:
	}
	d.mu.Unlock()

	if oldPending != nil {
		oldPending.Close()
	}
	if oldActive != nil {
		oldActive.Close()
	}
	return nil
}

// Dial blocks while the node is OFFLINE until Accept delivers a connection,
// then transitions to the handshake phase.
func (d *ReverseDialer) Dial(ctx context.Context, phase func(string)) (*Link, error) {
	for {
		d.mu.Lock()
		if d.closed {
			d.mu.Unlock()
			return nil, context.Canceled
		}
		if d.pending != nil {
			conn := d.pending
			d.pending = nil
			d.active = conn
			d.mu.Unlock()
			phase(l10n.T("Handshaking"))
			return &Link{Conn: conn}, nil
		}
		d.mu.Unlock()

		select {
		case <-d.notify:
		case <-d.done:
			return nil, context.Canceled
		case <-ctx.Done():
			return nil, ctx.Err()
		}
	}
}

// HasPending reports whether a replacement connection is already queued.
func (d *ReverseDialer) HasPending() bool {
	d.mu.Lock()
	defer d.mu.Unlock()
	return d.pending != nil
}

// Close rejects future connections and closes any active or queued connection.
func (d *ReverseDialer) Close() {
	d.mu.Lock()
	if d.closed {
		d.mu.Unlock()
		return
	}
	d.closed = true
	close(d.done)
	oldActive := d.active
	oldPending := d.pending
	d.active = nil
	d.pending = nil
	d.mu.Unlock()

	if oldPending != nil {
		oldPending.Close()
	}
	if oldActive != nil {
		oldActive.Close()
	}
}
