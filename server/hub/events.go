package hub

import (
	"context"
	"strings"
	"time"

	"connectrpc.com/connect/v2"

	hubv1 "github.com/kheesu/tether/server/gen/tether/hub/v1"
	"github.com/kheesu/tether/server/gen/tether/hub/v1/hubv1connect"
	nodev1 "github.com/kheesu/tether/server/gen/tether/node/v1"
	"github.com/kheesu/tether/server/gen/tether/node/v1/nodev1connect"
	"github.com/kheesu/tether/server/hub/nodes"
)

// A node's Watch that failed before its hello is opened again after a pause
// that doubles from followMinBackoff up to followMaxBackoff.
const (
	followMinBackoff = time.Second
	followMaxBackoff = 30 * time.Second
)

type eventService struct{ h *Hub }

// Watch streams the entry's own events after req.Entry and, for every online
// node, that node's events after its cursor in req.Nodes, relayed from the
// node's own Watch: each node's events resume from what the node keeps,
// whatever entry the client watched before.
func (s eventService) Watch(ctx context.Context, req *hubv1.WatchRequest, stream hubv1connect.EventServiceWatchServerStream) error {
	sub := s.h.events.Subscribe(req.Entry.GetSeq(), req.Entry.GetBoot())
	defer sub.Close()
	seq := sub.Head
	if sub.Resumed {
		seq = req.Entry.GetSeq()
	}
	send := func(ev *hubv1.Event) error { return stream.Send(&hubv1.WatchResponse{Event: ev}) }
	if err := send(&hubv1.Event{Seq: seq, Kind: &hubv1.Event_Hello{Hello: &hubv1.Hello{Resumed: sub.Resumed, Boot: s.h.events.Boot()}}}); err != nil {
		return err
	}
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	fs := &followers{
		ctx:     ctx,
		nodes:   s.h.nodes,
		cursors: make(map[string]cursor, len(req.Nodes)),
		running: make(map[string]*follower),
		events:  make(chan followed),
		ended:   make(chan *follower),
	}
	for name, c := range req.Nodes {
		fs.cursors[name] = cursor{boot: c.GetBoot(), seq: c.GetSeq()}
	}
	entry := func(ev *hubv1.Event) error {
		fs.entryEvent(ev)
		return send(ev)
	}
	for _, ev := range sub.Backlog {
		if err := entry(ev); err != nil {
			return err
		}
	}
	for _, n := range s.h.nodes.List() {
		if n.State == hubv1.NodeState_NODE_STATE_ONLINE {
			fs.follow(n.Name)
		}
	}
	heartbeat := time.NewTicker(heartbeatInterval)
	defer heartbeat.Stop()
	for {
		select {
		case ev := <-sub.C():
			if err := entry(ev); err != nil {
				return err
			}
		case ev := <-fs.events:
			// A node removed meanwhile is not followed any more.
			if fs.running[ev.from.node] != ev.from {
				continue
			}
			if err := send(&hubv1.Event{Kind: &hubv1.Event_NodeEvent{NodeEvent: &hubv1.NodeEvent{Node: ev.from.node, Event: ev.event}}}); err != nil {
				return err
			}
		case f := <-fs.ended:
			fs.end(f)
		case <-heartbeat.C:
			if err := send(&hubv1.Event{Kind: &hubv1.Event_Heartbeat{Heartbeat: &hubv1.Heartbeat{}}}); err != nil {
				return err
			}
		case <-sub.Done():
			return connect.NewError(connect.CodeUnavailable, sub.Err().Error())
		case <-ctx.Done():
			return ctx.Err()
		}
	}
}

// cursor is where a client stands in a node's events.
type cursor struct {
	boot string
	seq  uint64
}

// followers follows the online nodes for one Watch, whose loop alone uses it.
type followers struct {
	ctx   context.Context
	nodes *nodes.Registry
	// cursors holds, by node name, where the follower of a node stopped, or
	// where the client stood in a node not followed since.
	cursors map[string]cursor
	running map[string]*follower
	events  chan followed
	ended   chan *follower
}

// follower hands over one node's events.
type follower struct {
	node   string
	cancel context.CancelFunc
	// cursor is the event the follower last handed over. Its goroutine owns
	// it until it sends the follower on ended.
	cursor cursor
}

type followed struct {
	from  *follower
	event *nodev1.Event
}

// entryEvent follows a node that came online and forgets one removed.
func (fs *followers) entryEvent(ev *hubv1.Event) {
	switch k := ev.Kind.(type) {
	case *hubv1.Event_Node:
		if k.Node.Node.State == hubv1.NodeState_NODE_STATE_ONLINE {
			fs.follow(k.Node.Node.Name)
		}
	case *hubv1.Event_NodeRemoved:
		if f := fs.running[k.NodeRemoved.Name]; f != nil {
			f.cancel()
			delete(fs.running, k.NodeRemoved.Name)
		}
		delete(fs.cursors, k.NodeRemoved.Name)
	}
}

// follow starts following a node from its cursor unless it is followed.
func (fs *followers) follow(name string) {
	if fs.running[name] != nil {
		return
	}
	f := &follower{node: name, cursor: fs.cursors[name]}
	ctx, cancel := context.WithCancel(fs.ctx)
	f.cancel = cancel
	fs.running[name] = f
	go f.run(ctx, fs.nodes, fs.events, fs.ended)
}

// end keeps the cursor of a follower that found its node offline, and
// follows the node again if it came back since.
func (fs *followers) end(f *follower) {
	if fs.running[f.node] != f {
		return
	}
	delete(fs.running, f.node)
	fs.cursors[f.node] = f.cursor
	if _, err := fs.nodes.Client(nodeID(f.node)); err == nil {
		fs.follow(f.node)
	}
}

func nodeID(name string) string { return strings.TrimPrefix(name, "nodes/") }

// run hands over the node's events until the node is offline or ctx ends.
// Whenever the node's stream ends while the node is online it watches again,
// at once after a stream that said hello and after a pause otherwise.
func (f *follower) run(ctx context.Context, reg *nodes.Registry, events chan<- followed, ended chan<- *follower) {
	var backoff time.Duration
	for {
		client, err := reg.Client(nodeID(f.node))
		if err != nil {
			break
		}
		if f.watch(ctx, client, events) {
			backoff = 0
		} else {
			backoff = min(max(2*backoff, followMinBackoff), followMaxBackoff)
		}
		select {
		case <-time.After(backoff):
		case <-ctx.Done():
			return
		}
	}
	select {
	case ended <- f:
	case <-ctx.Done():
	}
}

// watch hands over the events of one node Watch after f.cursor until the
// stream ends, and tells whether the node said hello.
func (f *follower) watch(ctx context.Context, client *connect.Client, events chan<- followed) bool {
	stream, err := nodev1connect.NewEventServiceClient(client).Watch(ctx, &nodev1.WatchRequest{Since: f.cursor.seq, Boot: f.cursor.boot})
	if err != nil {
		return false
	}
	defer stream.Close()
	hello := false
	for {
		msg, err := stream.Receive()
		if err != nil {
			return hello
		}
		select {
		case events <- followed{f, msg.Event}:
		case <-ctx.Done():
			return hello
		}
		if h := msg.Event.GetHello(); h != nil {
			hello = true
			f.cursor = cursor{boot: h.Boot, seq: msg.Event.Seq}
		} else {
			f.cursor.seq = msg.Event.Seq
		}
	}
}
