//go:build !windows

package node

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"strings"
	"time"
)

const (
	loginShellTimeout = 5 * time.Second
	pathMarker        = "__TETHER_PATH__"
)

// loginPath returns the PATH of the user's interactive login shell, where
// agent CLIs usually live in directories the shell's rc files add
// (~/.local/bin, nvm, Homebrew).
func loginPath() (string, error) {
	shell := os.Getenv("SHELL")
	if shell == "" {
		shell = "/bin/sh"
	}
	ctx, cancel := context.WithTimeout(context.Background(), loginShellTimeout)
	defer cancel()
	cmd := exec.CommandContext(ctx, shell, "-ilc", `printf '\n`+pathMarker+`%s\n' "$PATH"`)
	cmd.Stdin = nil
	out, err := cmd.Output()
	if err != nil {
		return "", fmt.Errorf("%s: %w", shell, err)
	}
	var path string
	for line := range strings.Lines(string(out)) {
		if p, ok := strings.CutPrefix(strings.TrimSpace(line), pathMarker); ok {
			path = p
		}
	}
	return path, nil
}
