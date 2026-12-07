package node

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"io"
	"maps"
	"slices"
	"sync"

	"connectrpc.com/connect/v2"

	nodev1 "github.com/1molchuan/trizano/server/gen/trizano/node/v1"
	"github.com/1molchuan/trizano/server/gen/trizano/node/v1/nodev1connect"
	"github.com/1molchuan/trizano/server/internal/ids"

	"github.com/1molchuan/trizano/server/internal/l10n"
)

// controlBridge holds the bidirectional streams entries open to the node, one
// per entry (decentralization-spec S9.3), so local sessions can route
// cross-node orchestration requests through any of them.
type controlBridge struct {
	mu sync.Mutex
	// hellos counts the hellos received; a link's hello is its count then.
	hellos uint64
	// links holds each entry's newest link by entry id; an entry that names
	// none has the id "".
	links map[string]*bridgeLink
}

type bridgeLink struct {
	hello uint64
	// done is closed once a newer link of the entry or Shutdown ends this one.
	done    chan struct{}
	sendMu  sync.Mutex
	stream  nodev1connect.SystemServiceOpenControlBridgeServerStream
	pendMu  sync.Mutex
	pending map[string]chan *nodev1.BridgeReply
}

func (l *bridgeLink) send(msg *nodev1.OpenControlBridgeResponse) error {
	l.sendMu.Lock()
	defer l.sendMu.Unlock()
	return l.stream.Send(msg)
}

func newControlBridge() *controlBridge {
	return &controlBridge{links: make(map[string]*bridgeLink)}
}

// Serve runs the lifetime of one entry's control bridge stream, ending the
// entry's previous one. onHello takes in the hello, whose node id and
// renames of node ids apply to the node, and returns what to do once the
// stream ends.
func (b *controlBridge) Serve(ctx context.Context, stream nodev1connect.SystemServiceOpenControlBridgeServerStream, onHello func(*nodev1.BridgeHello) (ended func(), err error)) error {
	first, err := stream.Receive()
	if err != nil {
		if errors.Is(err, io.EOF) {
			return nil
		}
		return err
	}
	hello := first.GetHello()
	ended, err := onHello(hello)
	if err != nil {
		return err
	}
	defer ended()

	entry := hello.GetEntryId()
	link := &bridgeLink{
		done:    make(chan struct{}),
		stream:  stream,
		pending: make(map[string]chan *nodev1.BridgeReply),
	}
	b.mu.Lock()
	b.hellos++
	link.hello = b.hellos
	if old := b.links[entry]; old != nil {
		close(old.done)
	}
	b.links[entry] = link
	b.mu.Unlock()
	defer func() {
		b.mu.Lock()
		if b.links[entry] == link {
			delete(b.links, entry)
		}
		b.mu.Unlock()
		// Only fail calls sent over THIS link; never touch a newer replacement link.
		link.pendMu.Lock()
		for id, ch := range link.pending {
			ch <- &nodev1.BridgeReply{CallId: id, ErrorCode: "unavailable", ErrorMessage: l10n.T("The hub control bridge disconnected")}
			delete(link.pending, id)
		}
		link.pendMu.Unlock()
	}()

	received := make(chan error, 1)
	go func() {
		for {
			msg, err := stream.Receive()
			if err != nil {
				received <- err
				return
			}
			if reply := msg.GetReply(); reply != nil {
				link.pendMu.Lock()
				ch := link.pending[reply.CallId]
				delete(link.pending, reply.CallId)
				link.pendMu.Unlock()
				if ch != nil {
					ch <- reply
				}
			}
		}
	}()
	select {
	case err := <-received:
		if errors.Is(err, io.EOF) || ctx.Err() != nil {
			return nil
		}
		return err
	case <-link.done:
		return nil
	}
}

// Shutdown ends every link.
func (b *controlBridge) Shutdown() {
	b.mu.Lock()
	defer b.mu.Unlock()
	for entry, link := range b.links {
		close(link.done)
		delete(b.links, entry)
	}
}

// Call invokes a hub-side orchestration method over the entries' control
// bridges, the newest hello first, moving on to the next while an entry
// answers Unavailable.
func (b *controlBridge) Call(ctx context.Context, method string, req any, resp any) error {
	payload, err := json.Marshal(req)
	if err != nil {
		return err
	}
	b.mu.Lock()
	links := slices.SortedFunc(maps.Values(b.links), func(x, y *bridgeLink) int { return cmp.Compare(y.hello, x.hello) })
	b.mu.Unlock()
	err = connect.NewError(connect.CodeUnavailable, l10n.T("The node isn't connected to the hub yet, so cross-node operations can't run"))
	for _, link := range links {
		if err = link.call(ctx, method, payload, resp); connect.CodeOf(err) != connect.CodeUnavailable {
			return err
		}
	}
	return err
}

func (l *bridgeLink) call(ctx context.Context, method string, payload []byte, resp any) error {
	callID := ids.New()
	ch := make(chan *nodev1.BridgeReply, 1)
	l.pendMu.Lock()
	l.pending[callID] = ch
	l.pendMu.Unlock()

	if sendErr := l.send(&nodev1.OpenControlBridgeResponse{
		CallId:  callID,
		Method:  method,
		Payload: payload,
	}); sendErr != nil {
		l.pendMu.Lock()
		delete(l.pending, callID)
		l.pendMu.Unlock()
		return connect.NewError(connect.CodeUnavailable, sendErr.Error())
	}

	select {
	case reply := <-ch:
		if reply.ErrorMessage != "" {
			return connect.NewError(codeFromString(reply.ErrorCode), reply.ErrorMessage)
		}
		if resp != nil && len(reply.Payload) > 0 {
			if err := json.Unmarshal(reply.Payload, resp); err != nil {
				return connect.Errorf(connect.CodeInternal, l10n.T("Couldn't parse the hub's reply: %v"), err)
			}
		}
		return nil
	case <-ctx.Done():
		l.pendMu.Lock()
		delete(l.pending, callID)
		l.pendMu.Unlock()
		return ctx.Err()
	}
}

func codeFromString(code string) connect.Code {
	switch code {
	case "canceled":
		return connect.CodeCanceled
	case "invalid_argument":
		return connect.CodeInvalidArgument
	case "deadline_exceeded":
		return connect.CodeDeadlineExceeded
	case "not_found":
		return connect.CodeNotFound
	case "already_exists":
		return connect.CodeAlreadyExists
	case "permission_denied":
		return connect.CodePermissionDenied
	case "resource_exhausted":
		return connect.CodeResourceExhausted
	case "failed_precondition":
		return connect.CodeFailedPrecondition
	case "unavailable":
		return connect.CodeUnavailable
	case "unauthenticated":
		return connect.CodeUnauthenticated
	default:
		return connect.CodeInternal
	}
}
