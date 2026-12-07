//go:build !windows

package standalone

import (
	"bufio"
	"context"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"
)

func TestHelperHoldHubLock(t *testing.T) {
	hubDir := os.Getenv("TETHER_TEST_HOLD_LOCK_DIR")
	if hubDir == "" {
		return
	}
	if err := os.MkdirAll(hubDir, 0o700); err != nil {
		os.Exit(2)
	}
	f, err := os.OpenFile(filepath.Join(hubDir, "hub.lock"), os.O_CREATE|os.O_RDWR, 0o600)
	if err != nil {
		os.Exit(3)
	}
	defer f.Close()
	if err := syscall.Flock(int(f.Fd()), syscall.LOCK_EX|syscall.LOCK_NB); err != nil {
		os.Exit(4)
	}
	if err := os.WriteFile(filepath.Join(hubDir, "hub.pid"), []byte(strconv.Itoa(os.Getpid())), 0o600); err != nil {
		os.Exit(5)
	}
	sig := make(chan os.Signal, 1)
	signal.Notify(sig, syscall.SIGTERM, syscall.SIGINT)
	_, _ = os.Stdout.WriteString("LOCKED\n")
	<-sig
	os.Exit(0)
}

func TestStartCleansStaleTauriLock(t *testing.T) {
	m, _ := newTestManager(t)
	hubDir := m.hubDataDir()

	// Spawn a child holding hub.lock + hub.pid like a crashed tether-hub process (e.g. from the retired Tauri desktop).
	cmd := exec.Command(os.Args[0], "-test.run=^TestHelperHoldHubLock$")
	cmd.Env = append(os.Environ(), "TETHER_TEST_HOLD_LOCK_DIR="+hubDir)
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		t.Fatal(err)
	}
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	waited := false
	t.Cleanup(func() {
		if !waited {
			_ = cmd.Process.Kill()
			_ = cmd.Wait()
		}
	})

	line, err := bufio.NewReader(stdout).ReadString('\n')
	if err != nil || strings.TrimSpace(line) != "LOCKED" {
		t.Fatalf("helper failed to acquire lock: line=%q err=%v", line, err)
	}

	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	if _, err := m.Start(ctx, freePort(t), false); err != nil {
		t.Fatalf("Start with stale lock held: %v", err)
	}
	t.Cleanup(m.Stop)

	waited = true
	if err := cmd.Wait(); err != nil {
		t.Fatalf("stale holder wait: %v", err)
	}
}
