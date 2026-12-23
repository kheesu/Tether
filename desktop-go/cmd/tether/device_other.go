//go:build !darwin

package main

import (
	"runtime"

	"github.com/kheesu/tether/desktop-go/internal/l10n"
)

func desktopPlatform() string {
	if runtime.GOOS == "windows" {
		return "windows"
	}
	return "linux"
}

func detectDeviceNames() (string, string) {
	host := rawHostname()
	if runtime.GOOS == "windows" {
		return host, host + l10n.T(" · Windows desktop")
	}
	return host, host + l10n.T(" · Linux desktop")
}
