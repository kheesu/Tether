//go:build !windows

package terminal

import (
	"os"
	"path/filepath"
	"testing"

	"connectrpc.com/connect/v2"

	nodev1 "github.com/kheesu/tether/server/gen/tether/node/v1"
)

func TestProbeUnixShells(t *testing.T) {
	dir := t.TempDir()
	binDir := filepath.Join(dir, "bin")
	usrBinDir := filepath.Join(dir, "usr", "bin")
	brewBinDir := filepath.Join(dir, "brew", "bin")
	for _, d := range []string{binDir, usrBinDir, brewBinDir} {
		if err := os.MkdirAll(d, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	makeExec := func(path string) string {
		if err := os.WriteFile(path, []byte("#!/bin/sh\n"), 0o755); err != nil {
			t.Fatal(err)
		}
		return path
	}

	bashUsr := makeExec(filepath.Join(usrBinDir, "bash"))
	// Symlink /bin/bash -> /usr/bin/bash (same realPath and same basename -> deduplicated).
	bashBin := filepath.Join(binDir, "bash")
	if err := os.Symlink(bashUsr, bashBin); err != nil {
		t.Fatal(err)
	}
	// Symlink /bin/sh -> /usr/bin/dash (same realPath, different basename -> both kept).
	dashUsr := makeExec(filepath.Join(usrBinDir, "dash"))
	shBin := filepath.Join(binDir, "sh")
	if err := os.Symlink(dashUsr, shBin); err != nil {
		t.Fatal(err)
	}
	// Two distinct zsh binaries (different realPath, same basename -> both kept, second disambiguated).
	zshSys := makeExec(filepath.Join(binDir, "zsh"))
	zshBrew := makeExec(filepath.Join(brewBinDir, "zsh"))
	// Non-interactive, multiplexer, restricted, and non-executable entries must be skipped.
	nologin := makeExec(filepath.Join(usrBinDir, "nologin"))
	screen := makeExec(filepath.Join(usrBinDir, "screen"))
	tmux := makeExec(filepath.Join(usrBinDir, "tmux"))
	rbash := makeExec(filepath.Join(binDir, "rbash"))
	rksh := makeExec(filepath.Join(binDir, "rksh"))
	rzsh := makeExec(filepath.Join(binDir, "rzsh"))
	noexec := filepath.Join(usrBinDir, "fish")
	if err := os.WriteFile(noexec, []byte("#!/bin/sh\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	etcShells := filepath.Join(dir, "shells")
	content := "# comment\n" +
		bashBin + "\n" +
		bashUsr + "\n" +
		shBin + "\n" +
		dashUsr + "\n" +
		zshSys + "\n" +
		zshBrew + "\n" +
		nologin + "\n" +
		screen + "\n" +
		tmux + "\n" +
		rbash + "\n" +
		rksh + "\n" +
		rzsh + "\n" +
		noexec + "\n" +
		filepath.Join(usrBinDir, "missing") + "\n"
	if err := os.WriteFile(etcShells, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}

	got := probeUnixShells(zshSys, etcShells)
	want := []struct {
		id, title string
		isDefault bool
	}{
		{"zsh", "zsh", true},
		{"bash", "bash", false},
		{"sh", "sh", false},
		{"dash", "dash", false},
		{zshBrew, "zsh (" + zshBrew + ")", false},
	}
	if len(got) != len(want) {
		t.Fatalf("got %d shells %+v, want %d", len(got), got, len(want))
	}
	for i, w := range want {
		if got[i].ID != w.id || got[i].Title != w.title || got[i].IsDefault != w.isDefault {
			t.Errorf("shell[%d] = %+v, want %+v", i, got[i], w)
		}
	}

	if sh, err := resolveShell(got, ""); err != nil || sh.ID != "zsh" {
		t.Errorf("default resolve = %+v, %v", sh, err)
	}
	if sh, err := resolveShell(got, "bash"); err != nil || sh.Argv[0] != bashBin {
		t.Errorf("bash resolve = %+v, %v", sh, err)
	}
	if _, err := resolveShell(got, "nonexistent"); connect.CodeOf(err) != connect.CodeInvalidArgument {
		t.Errorf("unknown shell err = %v, want InvalidArgument", err)
	}
}

func TestUnknownShellRejected(t *testing.T) {
	m, _ := newManager(t)
	if _, err := m.Create(Spec{Workspace: "workspaces/w", Dir: t.TempDir(), Shell: "no-such-shell"}); connect.CodeOf(err) != connect.CodeInvalidArgument {
		t.Fatalf("unknown shell err = %v, want InvalidArgument", err)
	}
	if _, err := m.Create(Spec{Workspace: "workspaces/w", Dir: t.TempDir(), Agent: &nodev1.Agent{Id: "claude", Title: "Claude"}, Argv: []string{"/bin/sh"}, Shell: "sh"}); connect.CodeOf(err) != connect.CodeInvalidArgument {
		t.Fatalf("agent + shell err = %v, want InvalidArgument", err)
	}
	created, err := m.Create(Spec{Workspace: "workspaces/w", Dir: t.TempDir()})
	if err != nil {
		t.Fatal(err)
	}
	if created.Shell != "sh" {
		t.Errorf("created.Shell = %q, want sh", created.Shell)
	}
}
