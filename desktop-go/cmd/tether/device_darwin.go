//go:build darwin

package main

import (
	"os/exec"
	"strings"

	"github.com/kheesu/tether/desktop-go/internal/l10n"
)

func desktopPlatform() string { return "macos" }

func detectDeviceNames() (string, string) {
	host := rawHostname()
	friendly := host
	if out, err := exec.Command("scutil", "--get", "ComputerName").Output(); err == nil {
		if name := strings.TrimSpace(string(out)); name != "" {
			friendly = name
		}
	}
	return host, friendly + l10n.T(" · macOS desktop")
}
