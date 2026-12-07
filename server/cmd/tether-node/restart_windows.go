//go:build windows

package main

import "github.com/kheesu/tether/server/node"

func restartServe(exe string, layout node.Layout) error {
	return node.StartDaemon(exe, layout)
}
