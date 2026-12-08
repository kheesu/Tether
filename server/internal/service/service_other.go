//go:build !linux && !darwin && !windows

package service

import (
	"fmt"
	"runtime"

	"github.com/kheesu/tether/server/internal/l10n"
)

func installPlatform(u Unit) error {
	return fmt.Errorf(l10n.T("Automatic background service install isn't supported on %s; run it in the foreground instead: %s"), runtime.GOOS, formatCommand(u.Exe, u.Args))
}

func uninstallPlatform(name string) error {
	return fmt.Errorf(l10n.T("Background service management isn't supported on %s"), runtime.GOOS)
}

func restartPlatform(name string) error {
	return fmt.Errorf(l10n.T("Background service management isn't supported on %s"), runtime.GOOS)
}

func queryPlatform(name string) (Status, error) {
	return Status{Linger: true}, nil
}

func logsPlatform(name string, lines int, follow bool) error {
	return fmt.Errorf(l10n.T("Background service logs aren't supported on %s"), runtime.GOOS)
}
