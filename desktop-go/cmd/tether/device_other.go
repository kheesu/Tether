//go:build !darwin

package main

import "runtime"

func desktopPlatform() string {
	if runtime.GOOS == "windows" {
		return "windows"
	}
	return "linux"
}

func detectDeviceNames() (string, string) {
	host := rawHostname()
	if runtime.GOOS == "windows" {
		return host, host + " · Windows 桌面端"
	}
	return host, host + " · Linux 桌面端"
}
