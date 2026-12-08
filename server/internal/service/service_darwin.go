//go:build darwin

package service

import (
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"

	"github.com/kheesu/tether/server/internal/l10n"
)

func launchdDomain() string {
	return fmt.Sprintf("gui/%d", os.Getuid())
}

func installPlatform(u Unit) error {
	home, err := os.UserHomeDir()
	if err != nil {
		return err
	}
	plistPath := launchdPlistPath(home, u.Name)
	logPath := launchdLogPath(home, u.Name)
	if err := os.MkdirAll(filepath.Dir(plistPath), 0o755); err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(logPath), 0o755); err != nil {
		return err
	}
	if err := os.WriteFile(plistPath, []byte(renderLaunchdPlist(u, logPath)), 0o644); err != nil {
		return err
	}
	domain := launchdDomain()
	target := domain + "/" + launchdLabel(u.Name)
	_ = exec.Command("launchctl", "bootout", target).Run()
	if out, err := exec.Command("launchctl", "bootstrap", domain, plistPath).CombinedOutput(); err != nil {
		msg := strings.TrimSpace(string(out))
		if msg == "" {
			msg = err.Error()
		}
		return fmt.Errorf(l10n.T("launchctl bootstrap failed: %s"), msg)
	}
	return nil
}

func uninstallPlatform(name string) error {
	home, err := os.UserHomeDir()
	if err != nil {
		return err
	}
	plistPath := launchdPlistPath(home, name)
	if _, err := os.Stat(plistPath); errors.Is(err, os.ErrNotExist) {
		return nil
	} else if err != nil {
		return err
	}
	target := launchdDomain() + "/" + launchdLabel(name)
	_ = exec.Command("launchctl", "bootout", target).Run()
	if err := os.Remove(plistPath); err != nil && !errors.Is(err, os.ErrNotExist) {
		return err
	}
	return nil
}

func restartPlatform(name string) error {
	target := launchdDomain() + "/" + launchdLabel(name)
	if out, err := exec.Command("launchctl", "kickstart", "-k", target).CombinedOutput(); err != nil {
		msg := strings.TrimSpace(string(out))
		if msg == "" {
			msg = err.Error()
		}
		return fmt.Errorf(l10n.T("launchctl kickstart failed: %s"), msg)
	}
	return nil
}

func queryPlatform(name string) (Status, error) {
	home, err := os.UserHomeDir()
	if err != nil {
		return Status{}, err
	}
	plistPath := launchdPlistPath(home, name)
	st := Status{Path: plistPath, Linger: true}
	if _, err := os.Stat(plistPath); err == nil {
		st.Installed = true
	} else if !errors.Is(err, os.ErrNotExist) {
		return Status{}, err
	}
	if st.Installed {
		target := launchdDomain() + "/" + launchdLabel(name)
		if out, err := exec.Command("launchctl", "print", target).Output(); err == nil {
			st.Running = strings.Contains(string(out), "state = running")
		}
	}
	return st, nil
}

func logsPlatform(name string, lines int, follow bool) error {
	home, err := os.UserHomeDir()
	if err != nil {
		return err
	}
	return tailFile(os.Stdout, launchdLogPath(home, name), lines, follow)
}
