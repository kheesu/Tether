package node

import (
	"testing"
	"time"

	nodev1 "github.com/kheesu/tether/server/gen/tether/node/v1"
	"github.com/kheesu/tether/server/gen/tether/node/v1/nodev1connect"
)

// Each entry has its own bridge: a call goes over the newest one first and
// on to the next when that entry answers Unavailable, and an entry opening
// another bridge ends only its own previous one.
func TestBridgePerEntry(t *testing.T) {
	n := openNode(t, t.TempDir(), newAgentLog())
	t.Cleanup(func() { n.Close() })
	sys := systemClient(t, n, false)
	answer := func(via string) func(*nodev1.OpenControlBridgeResponse) *nodev1.BridgeReply {
		return func(call *nodev1.OpenControlBridgeResponse) *nodev1.BridgeReply {
			return &nodev1.BridgeReply{CallId: call.CallId, Payload: []byte(`{"via":"` + via + `"}`)}
		}
	}
	unavailable := func(call *nodev1.OpenControlBridgeResponse) *nodev1.BridgeReply {
		return &nodev1.BridgeReply{CallId: call.CallId, ErrorCode: "unavailable", ErrorMessage: "节点暂时不可用"}
	}
	via := func() string {
		t.Helper()
		var res struct{ Via string }
		if err := n.bridge.Call(t.Context(), "test", struct{}{}, &res); err != nil {
			t.Fatal(err)
		}
		return res.Via
	}

	aEnded := openBridge(t, n, sys, "a", answer("a"))
	bEnded := openBridge(t, n, sys, "b", unavailable)
	if got := via(); got != "a" {
		t.Fatalf("call answered by %q, want a after b was unavailable", got)
	}

	openBridge(t, n, sys, "b", answer("b"))
	select {
	case <-bEnded:
	case <-time.After(10 * time.Second):
		t.Fatal("b's first bridge is still open after b opened another")
	}
	if got := via(); got != "b" {
		t.Errorf("call answered by %q, want b's newest bridge", got)
	}
	select {
	case err := <-aEnded:
		t.Errorf("a's bridge ended when b opened another: %v", err)
	default:
	}
}

// openBridge opens a control bridge to n as entry id, answering each call
// with answer, and returns a channel told when the node ends it.
func openBridge(t *testing.T, n *Node, sys nodev1connect.SystemServiceClient, id string, answer func(*nodev1.OpenControlBridgeResponse) *nodev1.BridgeReply) <-chan error {
	t.Helper()
	n.bridge.mu.Lock()
	before := n.bridge.links[id]
	n.bridge.mu.Unlock()
	stream, err := sys.OpenControlBridge(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { stream.Close() })
	if err := stream.Send(&nodev1.OpenControlBridgeRequest{Kind: &nodev1.OpenControlBridgeRequest_Hello{Hello: &nodev1.BridgeHello{EntryId: id}}}); err != nil {
		t.Fatal(err)
	}
	ended := make(chan error, 1)
	go func() {
		for {
			call, err := stream.Receive()
			if err != nil {
				ended <- err
				return
			}
			if err := stream.Send(&nodev1.OpenControlBridgeRequest{Kind: &nodev1.OpenControlBridgeRequest_Reply{Reply: answer(call)}}); err != nil {
				ended <- err
				return
			}
		}
	}()
	eventually(t, "the bridge of "+id, func() bool {
		n.bridge.mu.Lock()
		defer n.bridge.mu.Unlock()
		l := n.bridge.links[id]
		return l != nil && l != before
	})
	return ended
}
