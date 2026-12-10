//go:build !windows

package node

import (
	"os"
	"syscall"
)

// interruptProcess asks a plugin service to exit.
func interruptProcess(p *os.Process) error { return p.Signal(syscall.SIGTERM) }
