//go:build !windows

package hub_test

import (
	"fmt"
	"net"
	"net/http"
	"path/filepath"
	"runtime"
	"testing"
	"time"

	"connectrpc.com/connect/v2"
	"connectrpc.com/connect/v2/connecthttp"
	"golang.org/x/net/http2"

	hubv1 "github.com/kheesu/tether/server/gen/tether/hub/v1"
	nodev1 "github.com/kheesu/tether/server/gen/tether/node/v1"
	"github.com/kheesu/tether/server/gen/tether/node/v1/nodev1connect"
	"github.com/kheesu/tether/server/hub"
	"github.com/kheesu/tether/server/hub/nodes"
	"github.com/kheesu/tether/server/internal/buildid"
	"github.com/kheesu/tether/server/node"
)

// TestReverseNodeAutoUpdate: an idle reverse node of another build gets the
// entry's dist build pushed, switches to it in place and comes back on it
// (decentralization-spec S17).
func TestReverseNodeAutoUpdate(t *testing.T) {
	bin := tools(t)
	distDir := t.TempDir()
	distBin := filepath.Join(distDir, fmt.Sprintf("tether-node_%s_%s%s", runtime.GOOS, runtime.GOARCH, exe))
	build(t, distBin, "../cmd/tether-node", "-ldflags", "-X github.com/kheesu/tether/server/internal/version.Version=0.1.0-new")
	newBuild, err := buildid.Of(distBin)
	if err != nil {
		t.Fatal(err)
	}
	th := startHub(t, bin, hub.Config{NoLocalNode: true, Dist: nodes.Dist{Dir: distDir}})
	layout := node.Layout{Root: t.TempDir()}
	id := joinNode(t, th, layout).Bootstrap.NodeID
	pid := serveNode(t, bin, layout)

	got := waitFor(t, th.events, "the node back on the pushed build", func(ev *hubv1.Event) bool {
		n := ev.GetNode().GetNode()
		return n.GetName() == "nodes/"+id && n.GetState() == hubv1.NodeState_NODE_STATE_ONLINE && n.GetInfo().GetBuild() == newBuild
	}).GetNode().GetNode()
	if got.GetPendingBuild() != "" {
		t.Errorf("pending_build = %q after the update", got.GetPendingBuild())
	}
	if after, err := layout.PID(); err != nil || after != pid {
		t.Errorf("daemon pid %d (%v) after the update, want %d", after, err, pid)
	}
}

// TestInstallBuildRejectsBadChecksum: a program whose sha256 is not the one
// declared is refused and the node keeps running (S17).
func TestInstallBuildRejectsBadChecksum(t *testing.T) {
	bin := tools(t)
	layout := node.Layout{Root: t.TempDir()}
	serveNode(t, bin, layout)
	var conn net.Conn
	eventually(t, "the node socket", func() bool {
		var err error
		conn, err = net.Dial("unix", layout.Socket())
		return err == nil
	})
	cc, err := (&http2.Transport{AllowHTTP: true}).NewClientConn(conn)
	if err != nil {
		t.Fatal(err)
	}
	defer cc.Close()
	system := nodev1connect.NewSystemServiceClient(connect.NewClient(connecthttp.NewTransport(&http.Client{Transport: cc}, "http://node")))

	program := []byte("not the program declared")
	stream, err := system.InstallBuild(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	for _, req := range []*nodev1.InstallBuildRequest{
		{Kind: &nodev1.InstallBuildRequest_Start{Start: &nodev1.InstallBuildStart{Build: "0123456789ab", Sha256: make([]byte, 32), Size: uint64(len(program))}}},
		{Kind: &nodev1.InstallBuildRequest_Chunk{Chunk: program}},
	} {
		if err := stream.Send(req); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := stream.CloseAndReceive(); connect.CodeOf(err) != connect.CodeInvalidArgument {
		t.Fatalf("InstallBuild of a bad program: %v, want InvalidArgument", err)
	}
	// Past shutdownDelay, the daemon still answers on the same connection.
	time.Sleep(300 * time.Millisecond)
	if _, err := system.GetInfo(t.Context(), &nodev1.GetInfoRequest{}); err != nil {
		t.Fatalf("GetInfo after the refused install: %v", err)
	}
}
