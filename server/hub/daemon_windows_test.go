package hub_test

import (
	"context"
	"testing"
	"time"

	"github.com/kheesu/tether/server/node"
)

// stopDaemon has the node daemon of layout exit: on Windows its pid cannot be
// read from the lock file it holds, so it is asked over its socket.
func stopDaemon(t *testing.T, layout node.Layout) {
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	if err := node.Stop(ctx, layout); err != nil {
		t.Errorf("stop node daemon: %v", err)
	}
}
