//go:build linux

package service

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"

	"github.com/kheesu/tether/server/internal/l10n"
)

func systemdUnitPath(home, name string) string {
	return filepath.Join(home, ".config", "systemd", "user", name+".service")
}

func installPlatform(u Unit) error {
	if _, err := exec.LookPath("systemctl"); err != nil {
		return fmt.Errorf(l10n.T("systemctl not found, so the background service can't be installed; run it in the foreground instead: %s"), formatCommand(u.Exe, u.Args))
	}
	if out, err := exec.Command("systemctl", "--user", "show-environment").CombinedOutput(); err != nil {
		msg := strings.TrimSpace(string(out))
		if msg == "" {
			msg = err.Error()
		}
		return fmt.Errorf(l10n.T("systemd user services aren't available (%s); run it in the foreground instead: %s"), msg, formatCommand(u.Exe, u.Args))
	}

	home, err := os.UserHomeDir()
	if err != nil {
		return err
	}
	path := systemdUnitPath(home, u.Name)
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return err
	}
	if err := os.WriteFile(path, []byte(renderSystemdUnit(u)), 0o644); err != nil {
		return err
	}
	unit := u.Name + ".service"
	for _, args := range [][]string{
		{"--user", "daemon-reload"},
		{"--user", "enable", unit},
		{"--user", "restart", unit},
	} {
		if out, err := exec.Command("systemctl", args...).CombinedOutput(); err != nil {
			msg := strings.TrimSpace(string(out))
			if msg == "" {
				msg = err.Error()
			}
			return fmt.Errorf(l10n.T("systemctl %s failed: %s"), strings.Join(args, " "), msg)
		}
	}
	return nil
}

func uninstallPlatform(name string) error {
	home, err := os.UserHomeDir()
	if err != nil {
		return err
	}
	path := systemdUnitPath(home, name)
	if _, err := os.Stat(path); errors.Is(err, os.ErrNotExist) {
		return nil
	} else if err != nil {
		return err
	}
	unit := name + ".service"
	_ = exec.Command("systemctl", "--user", "disable", "--now", unit).Run()
	if err := os.Remove(path); err != nil && !errors.Is(err, os.ErrNotExist) {
		return err
	}
	_ = exec.Command("systemctl", "--user", "daemon-reload").Run()
	return nil
}

func restartPlatform(name string) error {
	// --no-block: the caller may run inside the unit (an agent session on
	// the hub), and the restart stops it.
	if out, err := exec.Command("systemctl", "--user", "--no-block", "restart", name+".service").CombinedOutput(); err != nil {
		msg := strings.TrimSpace(string(out))
		if msg == "" {
			msg = err.Error()
		}
		return fmt.Errorf(l10n.T("systemctl %s failed: %s"), "--user restart "+name+".service", msg)
	}
	return nil
}

func queryPlatform(name string) (Status, error) {
	home, err := os.UserHomeDir()
	if err != nil {
		return Status{}, err
	}
	path := systemdUnitPath(home, name)
	st := Status{Path: path}
	if _, err := os.Stat(path); err == nil {
		st.Installed = true
	} else if !errors.Is(err, os.ErrNotExist) {
		return Status{}, err
	}
	if out, err := exec.Command("loginctl", "show-user", strconv.Itoa(os.Getuid()), "-p", "Linger", "--value").Output(); err == nil {
		st.Linger = strings.TrimSpace(string(out)) == "yes"
	}
	if st.Installed {
		out, err := exec.Command("systemctl", "--user", "is-active", name+".service").Output()
		st.Running = err == nil && strings.TrimSpace(string(out)) == "active"
	}
	return st, nil
}

func logsPlatform(name string, lines int, follow bool) error {
	if _, err := exec.LookPath("journalctl"); err != nil {
		return fmt.Errorf("%s", l10n.T("journalctl not found, so the systemd logs can't be shown"))
	}
	args := []string{"--user", "-u", name + ".service", "--no-pager"}
	if lines > 0 {
		args = append(args, "-n", strconv.Itoa(lines))
	}
	if follow {
		args = append(args, "-f")
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	cmd := exec.CommandContext(ctx, "journalctl", args...)
	cmd.Stdin = os.Stdin
	cmd.Stdout = os.Stdout
	cmd.Stderr = os.Stderr
	err := cmd.Run()
	if ctx.Err() != nil {
		return nil
	}
	return err
}
