package hub_test

import (
	"testing"

	hubv1 "github.com/kheesu/tether/server/gen/tether/hub/v1"
	"github.com/kheesu/tether/server/gen/tether/hub/v1/hubv1connect"
	nodev1 "github.com/kheesu/tether/server/gen/tether/node/v1"
	"github.com/kheesu/tether/server/gen/tether/node/v1/nodev1connect"
	"github.com/kheesu/tether/server/hub"
	"github.com/kheesu/tether/server/node"
)

func isHello(ev *hubv1.Event) bool { return ev.GetHello() != nil }

// TestNodeEventsResumeThroughRestartedHub reconnects a client with its
// cursors to a restarted hub whose node daemon kept running: the client
// reloads the hub's own state, but the node replays its events from the
// client's cursor on, those of a turn while the client was away included.
func TestNodeEventsResumeThroughRestartedHub(t *testing.T) {
	th := startHub(t, tools(t), hub.Config{})
	entry := waitFor(t, th.events, "hello", isHello)
	local := waitFor(t, th.events, "local node's hello", nodeHello("nodes/"+th.local)).GetNodeEvent().GetEvent()
	name := createSession(t, th, th.local, "hello")
	last := waitFor(t, th.events, "turn end", turnEnded(name)).GetNodeEvent().GetEvent()
	cursors := &hubv1.WatchRequest{
		Entry: &hubv1.Cursor{Boot: entry.GetHello().Boot, Seq: entry.Seq},
		Nodes: map[string]*hubv1.Cursor{"nodes/" + th.local: {Boot: local.GetHello().Boot, Seq: last.Seq}},
	}

	th = th.restart(t)
	other := watch(t, th.ctx, hubv1connect.NewEventServiceClient(th.client("")), &hubv1.WatchRequest{})
	waitFor(t, other, "local node's hello", nodeHello("nodes/"+th.local))
	if _, err := nodev1connect.NewSessionServiceClient(th.client("/nodes/"+th.local)).SendMessage(th.ctx, &nodev1.SendMessageRequest{Session: name, Text: "again"}); err != nil {
		t.Fatal(err)
	}
	waitFor(t, other, "second turn text", itemText("echo: again"))

	events := watch(t, th.ctx, hubv1connect.NewEventServiceClient(th.client("")), cursors)
	if hello := waitFor(t, events, "hello", isHello).GetHello(); hello.Resumed || hello.Boot == entry.GetHello().Boot {
		t.Fatalf("hello %v from the restarted hub", hello)
	}
	if hello := waitFor(t, events, "local node's hello", nodeHello("nodes/"+th.local)).GetNodeEvent().GetEvent().GetHello(); !hello.Resumed {
		t.Fatalf("local node's hello %v", hello)
	}
	waitFor(t, events, "second turn text", itemText("echo: again"))
}

// TestRestartedNodeIsNotResumed reconnects a client with a cursor into the
// events of a node daemon that restarted since: the node does not resume
// another boot's cursor, so the client reloads the node.
func TestRestartedNodeIsNotResumed(t *testing.T) {
	th := startHub(t, tools(t), hub.Config{})
	before := waitFor(t, th.events, "local node's hello", nodeHello("nodes/"+th.local)).GetNodeEvent().GetEvent()
	stopDaemon(t, node.Layout{Root: th.cfg.Local.Root})
	// The hub starts the daemon again.
	waitFor(t, th.events, "local node's hello after its restart", nodeHello("nodes/"+th.local))

	events := watch(t, th.ctx, hubv1connect.NewEventServiceClient(th.client("")), &hubv1.WatchRequest{
		Nodes: map[string]*hubv1.Cursor{"nodes/" + th.local: {Boot: before.GetHello().Boot, Seq: before.Seq}},
	})
	if hello := waitFor(t, events, "local node's hello", nodeHello("nodes/"+th.local)).GetNodeEvent().GetEvent().GetHello(); hello.Resumed || hello.Boot == before.GetHello().Boot {
		t.Fatalf("local node's hello %v, before its restart %v", hello, before.GetHello())
	}
}
