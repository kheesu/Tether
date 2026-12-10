package node

import "os"

// interruptProcess stops a plugin service: Windows has no signal to ask a
// console-less process to exit.
func interruptProcess(p *os.Process) error { return p.Kill() }
