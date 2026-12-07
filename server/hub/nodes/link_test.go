package nodes

import (
	"context"
	"net"
	"net/http"
	"sync"
	"testing"
	"time"

	"connectrpc.com/connect/v2"
	"connectrpc.com/connect/v2/connecthttp"
	"golang.org/x/net/http2"

	hubv1 "github.com/kheesu/tether/server/gen/tether/hub/v1"
	nodev1 "github.com/kheesu/tether/server/gen/tether/node/v1"
	"github.com/kheesu/tether/server/gen/tether/node/v1/nodev1connect"
)

type fakeSystem struct {
	nodev1connect.UnimplementedSystemServiceHandler
}

func (fakeSystem) GetInfo(context.Context, *nodev1.GetInfoRequest) (*nodev1.GetInfoResponse, error) {
	return &nodev1.GetInfoResponse{Info: &nodev1.NodeInfo{Build: "b"}}, nil
}

type fakeEvents struct{}

func (fakeEvents) Watch(ctx context.Context, _ *nodev1.WatchRequest, stream nodev1connect.EventServiceWatchServerStream) error {
	if err := stream.Send(&nodev1.WatchResponse{Event: &nodev1.Event{Seq: 1, Kind: &nodev1.Event_Hello{Hello: &nodev1.Hello{Boot: "b"}}}}); err != nil {
		return err
	}
	<-ctx.Done()
	return ctx.Err()
}

// holeDialer connects to an in-process node over links that can go silent:
// once frozen, a link delivers nothing either way and stays open, as when the
// network under ssh goes away.
type holeDialer struct {
	handler http.Handler

	mu     sync.Mutex
	dials  int
	resets int
	freeze func()
}

func (d *holeDialer) Transport() string { return "hole" }

func (d *holeDialer) Reset() {
	d.mu.Lock()
	d.resets++
	d.mu.Unlock()
}

func (d *holeDialer) Dial(context.Context, func(string)) (*Link, error) {
	hubEnd, a := net.Pipe()
	b, nodeEnd := net.Pipe()
	frozen := make(chan struct{})
	go relay(a, b, frozen)
	go relay(b, a, frozen)
	go (&http2.Server{}).ServeConn(nodeEnd, &http2.ServeConnOpts{Handler: d.handler})
	d.mu.Lock()
	d.dials++
	d.freeze = sync.OnceFunc(func() { close(frozen) })
	d.mu.Unlock()
	return &Link{Conn: hubEnd, Build: "b"}, nil
}

func (d *holeDialer) counts() (dials, resets int) {
	d.mu.Lock()
	defer d.mu.Unlock()
	return d.dials, d.resets
}

// relay copies src to dst until frozen, then stops reading and writing.
func relay(dst, src net.Conn, frozen <-chan struct{}) {
	buf := make([]byte, 32<<10)
	for {
		n, err := src.Read(buf)
		if err != nil {
			return
		}
		select {
		case <-frozen:
			return
		default:
		}
		if _, err := dst.Write(buf[:n]); err != nil {
			return
		}
	}
}

// A link that goes silent is given up within the ping timeouts: requests on
// it fail rather than hang, and the hub resets the dialer and dials again.
func TestSilentLinkIsDropped(t *testing.T) {
	linkIdle, linkTimeout = 100*time.Millisecond, 100*time.Millisecond
	t.Cleanup(func() { linkIdle, linkTimeout = 10*time.Second, 5*time.Second })

	server := connect.NewServer()
	nodev1connect.RegisterSystemServiceHandler(server, fakeSystem{})
	nodev1connect.RegisterEventServiceHandler(server, fakeEvents{})
	mux := http.NewServeMux()
	connecthttp.Mount(mux, server)
	d := &holeDialer{handler: mux}

	r := NewRegistry(func(*hubv1.Event) {}, nil)
	r.Add(t.Context(), "n", "n", d)
	t.Cleanup(r.Close)
	n := r.nodes["n"]
	waitUntil(t, "online", n.online)

	d.mu.Lock()
	d.freeze()
	d.mu.Unlock()
	start := time.Now()
	client, err := r.Client("n")
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
	defer cancel()
	if _, err := nodev1connect.NewSystemServiceClient(client).GetInfo(ctx, &nodev1.GetInfoRequest{}); err == nil {
		t.Fatal("a request over a silent link succeeded")
	}
	if waited := time.Since(start); waited > 3*time.Second {
		t.Errorf("the request failed after %v", waited)
	}
	waitUntil(t, "a second dial", func() bool {
		dials, resets := d.counts()
		return dials >= 2 && resets >= 1
	})
	waitUntil(t, "online again", n.online)
}

func waitUntil(t *testing.T, what string, ok func() bool) {
	t.Helper()
	for deadline := time.Now().Add(10 * time.Second); !ok(); time.Sleep(20 * time.Millisecond) {
		if time.Now().After(deadline) {
			t.Fatalf("timed out waiting for %s", what)
		}
	}
}
