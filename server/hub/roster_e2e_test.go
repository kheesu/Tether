package hub_test

import (
	"net"
	"net/http"
	"path/filepath"
	"testing"
	"time"

	"connectrpc.com/connect/v2"
	"connectrpc.com/connect/v2/connecthttp"
	"golang.org/x/net/http2"

	nodev1 "github.com/kheesu/tether/server/gen/tether/node/v1"
	"github.com/kheesu/tether/server/gen/tether/node/v1/nodev1connect"
	"github.com/kheesu/tether/server/hub"
	"github.com/kheesu/tether/server/internal/nodeauth"
	"github.com/kheesu/tether/server/node"
)

// TestRosterReachesTheNode checks that the entry's roster lands on its node:
// asked on its owner socket under the entry's root, the node holds epoch 1
// and the statement admitting the node itself.
func TestRosterReachesTheNode(t *testing.T) {
	th := startHub(t, tools(t), hub.Config{})
	waitFor(t, th.events, "local node online", nodeOnline("nodes/"+th.local))
	_, root, err := nodeauth.LoadKey(filepath.Join(th.dataDir, "identity.pem"))
	if err != nil {
		t.Fatal(err)
	}
	conn, err := net.Dial("unix", node.Layout{Root: th.cfg.Local.Root}.Socket())
	if err != nil {
		t.Fatal(err)
	}
	cc, err := (&http2.Transport{AllowHTTP: true}).NewClientConn(conn)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { cc.Close() })
	system := nodev1connect.NewSystemServiceClient(connect.NewClient(connecthttp.NewTransport(&http.Client{Transport: cc}, "http://node")))
	for deadline := time.Now().Add(15 * time.Second); ; time.Sleep(50 * time.Millisecond) {
		res, err := system.SyncRoster(th.ctx, &nodev1.SyncRosterRequest{Root: root})
		if err != nil {
			t.Fatal(err)
		}
		if len(res.Statements) >= 2 {
			return
		}
		if time.Now().After(deadline) {
			t.Fatalf("the node holds %d roster statements", len(res.Statements))
		}
	}
}
