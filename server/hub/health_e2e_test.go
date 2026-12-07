package hub_test

import (
	"context"
	"testing"
	"time"

	nodev1 "github.com/kheesu/tether/server/gen/tether/node/v1"
	"github.com/kheesu/tether/server/gen/tether/node/v1/nodev1connect"
	"github.com/kheesu/tether/server/hub"
)

// TestWatchHealthThroughHub verifies that SystemService.WatchHealth streams
// through the hub reverse proxy with initial history, detail metrics, and
// subsequent ticks, and that static NodeInfo fields are populated on connect.
func TestWatchHealthThroughHub(t *testing.T) {
	th := startHub(t, tools(t), hub.Config{})
	waitFor(t, th.events, "local node online", nodeOnline("nodes/"+th.local))

	system := nodev1connect.NewSystemServiceClient(th.client("/nodes/" + th.local))

	infoRes, err := system.GetInfo(th.ctx, &nodev1.GetInfoRequest{})
	if err != nil {
		t.Fatalf("GetInfo: %v", err)
	}
	if infoRes.Info.GetCpuCores() == 0 {
		t.Fatalf("expected non-zero cpu_cores in NodeInfo: %+v", infoRes.Info)
	}
	if infoRes.Info.GetKernel() == "" {
		t.Fatalf("expected non-empty kernel in NodeInfo: %+v", infoRes.Info)
	}

	streamCtx, cancel := context.WithTimeout(th.ctx, 15*time.Second)
	defer cancel()
	stream, err := system.WatchHealth(streamCtx, &nodev1.WatchHealthRequest{Detail: true})
	if err != nil {
		t.Fatalf("WatchHealth: %v", err)
	}
	defer stream.Close()

	first, err := stream.Receive()
	if err != nil {
		t.Fatalf("first WatchHealth receive: %v", err)
	}
	if first.GetHealth() == nil || first.GetHealth().GetMemTotalBytes() == 0 || first.GetHealth().GetProcessCount() == 0 {
		t.Fatalf("expected populated health on first frame: %+v", first)
	}
	if len(first.GetHistory()) == 0 {
		t.Fatalf("expected non-empty history on first frame: %+v", first)
	}

	second, err := stream.Receive()
	if err != nil {
		t.Fatalf("second WatchHealth receive: %v", err)
	}
	if second.GetHealth() == nil {
		t.Fatalf("expected health on second frame: %+v", second)
	}
	if len(second.GetHistory()) != 0 {
		t.Fatalf("expected empty history on incremental frame, got %d", len(second.GetHistory()))
	}
	if second.GetDetail() == nil || len(second.GetDetail().GetDisks()) == 0 {
		t.Fatalf("expected detail with disks on detail=true tick: %+v", second)
	}

	// Unary GetHealth works alongside an active WatchHealth stream.
	snap, err := system.GetHealth(th.ctx, &nodev1.GetHealthRequest{})
	if err != nil {
		t.Fatalf("GetHealth: %v", err)
	}
	if snap.GetHealth().GetMemTotalBytes() == 0 || snap.GetHealth().GetProcessCount() == 0 {
		t.Fatalf("unexpected unary GetHealth: %+v", snap)
	}
}
