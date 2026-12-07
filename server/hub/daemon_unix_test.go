//go:build !windows

package hub_test

import (
	"syscall"
	"testing"
	"time"

	"github.com/kheesu/tether/server/node"
)

func stopDaemon(t *testing.T, layout node.Layout) {
	pid, err := layout.PID()
	if err != nil {
		t.Logf("node daemon pid: %v", err)
		return
	}
	syscall.Kill(pid, syscall.SIGTERM)
	// The daemon writes to the layout until it exited, which the test's
	// temporary directory must wait for.
	for deadline := time.Now().Add(10 * time.Second); syscall.Kill(pid, 0) == nil; time.Sleep(20 * time.Millisecond) {
		if time.Now().After(deadline) {
			t.Errorf("node daemon %d still running", pid)
			return
		}
	}
}
