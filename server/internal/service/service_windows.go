//go:build windows

package service

import (
	"encoding/csv"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"

	"github.com/kheesu/tether/server/internal/l10n"
)

func windowsTaskName(name string) string {
	return `\Tether\` + name
}

func windowsTaskCommand(u Unit) string {
	parts := make([]string, 0, 1+len(u.Args))
	parts = append(parts, quoteWindowsArg(u.Exe))
	for _, a := range u.Args {
		parts = append(parts, quoteWindowsArg(a))
	}
	return strings.Join(parts, " ")
}

func quoteWindowsArg(s string) string {
	if s == "" || strings.ContainsAny(s, " \t\"") {
		return `"` + strings.ReplaceAll(s, `"`, `\"`) + `"`
	}
	return s
}

func windowsLogPath(home, name string) string {
	if name == "tether-hub" {
		return filepath.Join(home, ".tether", "hub", "hub.log")
	}
	return filepath.Join(home, ".tether", "node", "node.log")
}

func installPlatform(u Unit) error {
	task := windowsTaskName(u.Name)
	tr := windowsTaskCommand(u)
	if out, err := exec.Command("schtasks", "/Create", "/SC", "ONLOGON", "/TN", task, "/TR", tr, "/RL", "LIMITED", "/F").CombinedOutput(); err != nil {
		msg := strings.TrimSpace(string(out))
		if msg == "" {
			msg = err.Error()
		}
		return fmt.Errorf(l10n.T("Couldn't create the scheduled task: %s"), msg)
	}
	if out, err := exec.Command("schtasks", "/Run", "/TN", task).CombinedOutput(); err != nil {
		msg := strings.TrimSpace(string(out))
		if msg == "" {
			msg = err.Error()
		}
		return fmt.Errorf(l10n.T("Couldn't start the scheduled task: %s"), msg)
	}
	return nil
}

func uninstallPlatform(name string) error {
	task := windowsTaskName(name)
	if err := exec.Command("schtasks", "/Query", "/TN", task).Run(); err != nil {
		return nil
	}
	_ = exec.Command("schtasks", "/End", "/TN", task).Run()
	if out, err := exec.Command("schtasks", "/Delete", "/TN", task, "/F").CombinedOutput(); err != nil {
		msg := strings.TrimSpace(string(out))
		if msg == "" {
			msg = err.Error()
		}
		return fmt.Errorf(l10n.T("Couldn't delete the scheduled task: %s"), msg)
	}
	return nil
}

func restartPlatform(name string) error {
	task := windowsTaskName(name)
	_ = exec.Command("schtasks", "/End", "/TN", task).Run()
	if out, err := exec.Command("schtasks", "/Run", "/TN", task).CombinedOutput(); err != nil {
		msg := strings.TrimSpace(string(out))
		if msg == "" {
			msg = err.Error()
		}
		return fmt.Errorf(l10n.T("Couldn't start the scheduled task: %s"), msg)
	}
	return nil
}

func queryPlatform(name string) (Status, error) {
	task := windowsTaskName(name)
	st := Status{Path: task, Linger: true}
	out, err := exec.Command("schtasks", "/Query", "/TN", task, "/FO", "CSV", "/NH").Output()
	if err != nil {
		return st, nil
	}
	st.Installed = true
	records, err := csv.NewReader(strings.NewReader(string(out))).ReadAll()
	if err == nil && len(records) > 0 && len(records[0]) >= 3 {
		status := strings.TrimSpace(records[0][2])
		st.Running = strings.EqualFold(status, "Running") || strings.Contains(status, l10n.T("Running"))
	}
	return st, nil
}

func logsPlatform(name string, lines int, follow bool) error {
	home, err := os.UserHomeDir()
	if err != nil {
		return err
	}
	return tailFile(os.Stdout, windowsLogPath(home, name), lines, follow)
}
