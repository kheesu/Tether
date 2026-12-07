package browser

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"

	"github.com/kheesu/tether/server/internal/sysproc"
)

const launchTimeout = 15 * time.Second

type chromeProcess struct {
	group   *sysproc.Group
	pid     int
	wsURL   string
	exited  chan struct{}
	exitErr error
}

func launchChrome(ctx context.Context, bin, profileDir string) (*chromeProcess, error) {
	if err := os.MkdirAll(profileDir, 0o700); err != nil {
		return nil, err
	}
	// Clean stale port/lock files left by a crashed browser.
	for _, name := range []string{"DevToolsActivePort", "SingletonLock", "SingletonCookie", "SingletonSocket"} {
		os.Remove(filepath.Join(profileDir, name))
	}

	args := []string{
		"--headless=new",
		"--user-data-dir=" + profileDir,
		"--remote-debugging-port=0",
		"--disable-dev-shm-usage",
		"--no-first-run",
		"--no-default-browser-check",
		"about:blank",
	}
	if isRoot() {
		args = append([]string{"--no-sandbox"}, args...)
	}

	cmd := exec.Command(bin, args...)
	group, err := sysproc.Start(cmd)
	if err != nil {
		return nil, err
	}
	proc := &chromeProcess{
		group:  group,
		pid:    cmd.Process.Pid,
		exited: make(chan struct{}),
	}
	go func() {
		proc.exitErr = group.Wait()
		close(proc.exited)
	}()

	portFile := filepath.Join(profileDir, "DevToolsActivePort")
	deadline := time.Now().Add(launchTimeout)
	for {
		if data, err := os.ReadFile(portFile); err == nil {
			lines := strings.Split(strings.TrimSpace(string(data)), "\n")
			if len(lines) >= 2 && strings.TrimSpace(lines[0]) != "" && strings.TrimSpace(lines[1]) != "" {
				proc.wsURL = fmt.Sprintf("ws://127.0.0.1:%s%s", strings.TrimSpace(lines[0]), strings.TrimSpace(lines[1]))
				return proc, nil
			}
		}
		select {
		case <-proc.exited:
			return nil, fmt.Errorf("chromium exited before opening DevTools port: %v", proc.exitErr)
		case <-ctx.Done():
			proc.Close()
			return nil, ctx.Err()
		case <-time.After(50 * time.Millisecond):
			if time.Now().After(deadline) {
				proc.Close()
				return nil, fmt.Errorf("timed out waiting for Chromium DevToolsActivePort")
			}
		}
	}
}

func (p *chromeProcess) Close() {
	p.group.Terminate()
	select {
	case <-p.exited:
	case <-time.After(2 * time.Second):
		p.group.Kill()
		<-p.exited
	}
}
