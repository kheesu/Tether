package node

import (
	"os"
	"path/filepath"
	"runtime"
	"testing"
	"time"

	"github.com/kheesu/tether/server/internal/buildid"
)

func TestPruneBuilds(t *testing.T) {
	root := t.TempDir()
	program := filepath.Join(root, "program")
	if err := os.WriteFile(program, []byte("node program"), 0o700); err != nil {
		t.Fatal(err)
	}
	build, err := buildid.Of(program)
	if err != nil {
		t.Fatal(err)
	}
	now := time.Now()
	for name, age := range map[string]time.Duration{
		"aaaaaaaaaaaa": 3 * time.Hour,
		"bbbbbbbbbbbb": time.Hour,
		"cccccccccccc": 2 * time.Hour,
		"not-a-build":  4 * time.Hour,
		build:          0,
	} {
		dir := filepath.Join(root, name)
		if err := os.Mkdir(dir, 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.Chtimes(dir, now.Add(-age), now.Add(-age)); err != nil {
			t.Fatal(err)
		}
	}
	exe := filepath.Join(root, build, "tether-node")
	if err := os.Rename(program, exe); err != nil {
		t.Fatal(err)
	}

	pruneBuilds(exe)
	var left []string
	entries, _ := os.ReadDir(root)
	for _, e := range entries {
		left = append(left, e.Name())
	}
	want := map[string]bool{build: true, "bbbbbbbbbbbb": true, "not-a-build": true}
	if len(left) != len(want) {
		t.Fatalf("left %v, want %v", left, want)
	}
	for _, name := range left {
		if !want[name] {
			t.Fatalf("left %v, want %v", left, want)
		}
	}

	// A program outside a build directory leaves its directory alone.
	other := filepath.Join(t.TempDir(), "tether-node")
	os.WriteFile(other, []byte("node program"), 0o700)
	os.Mkdir(filepath.Join(filepath.Dir(other), "dddddddddddd"), 0o700)
	pruneBuilds(other)
	if _, err := os.Stat(filepath.Join(filepath.Dir(other), "dddddddddddd")); err != nil {
		t.Fatal(err)
	}
}

func TestSelectNewestBuild(t *testing.T) {
	binName := "tether-node"
	if runtime.GOOS == "windows" {
		binName += ".exe"
	}
	addBuild := func(t *testing.T, binDir, id, ver string, mod time.Time) string {
		t.Helper()
		dir := filepath.Join(binDir, id)
		if err := os.MkdirAll(dir, 0o755); err != nil {
			t.Fatal(err)
		}
		exe := filepath.Join(dir, binName)
		if err := os.WriteFile(exe, []byte(id), 0o755); err != nil {
			t.Fatal(err)
		}
		if ver != "" {
			if err := os.WriteFile(filepath.Join(dir, "version"), []byte(ver+"\n"), 0o644); err != nil {
				t.Fatal(err)
			}
		}
		if err := os.Chtimes(exe, mod, mod); err != nil {
			t.Fatal(err)
		}
		return exe
	}
	now := time.Now()
	selfInstalled := now.Add(-2 * time.Hour)

	t.Run("missing dir returns empty", func(t *testing.T) {
		if got := selectNewestBuild(filepath.Join(t.TempDir(), "bin"), "000000000000", "0.10.0", selfInstalled); got != "" {
			t.Fatalf("got %q, want empty", got)
		}
	})

	t.Run("release picks highest version even with older mtime", func(t *testing.T) {
		binDir := filepath.Join(t.TempDir(), "bin")
		addBuild(t, binDir, "111111111111", "0.10.5", now)
		want := addBuild(t, binDir, "222222222222", "0.11.0", now.Add(-time.Hour))
		if got := selectNewestBuild(binDir, "aaaaaaaaaaaa", "0.10.0", selfInstalled); got != want {
			t.Fatalf("got %q, want %q", got, want)
		}
	})

	t.Run("release does not downgrade or restart on equal version", func(t *testing.T) {
		binDir := filepath.Join(t.TempDir(), "bin")
		addBuild(t, binDir, "111111111111", "0.10.0", now)
		if got := selectNewestBuild(binDir, "aaaaaaaaaaaa", "0.11.0", selfInstalled); got != "" {
			t.Fatalf("downgrade: got %q, want empty", got)
		}
		if got := selectNewestBuild(binDir, "aaaaaaaaaaaa", "0.10.0", selfInstalled); got != "" {
			t.Fatalf("equal version: got %q, want empty", got)
		}
	})

	t.Run("self already newest release does not loop", func(t *testing.T) {
		binDir := filepath.Join(t.TempDir(), "bin")
		addBuild(t, binDir, "111111111111", "0.10.0", now.Add(-time.Hour))
		addBuild(t, binDir, "222222222222", "0.11.0", now)
		if got := selectNewestBuild(binDir, "222222222222", "0.11.0", selfInstalled); got != "" {
			t.Fatalf("got %q, want empty", got)
		}
	})

	t.Run("dev picks most recently installed and does not loop on self", func(t *testing.T) {
		binDir := filepath.Join(t.TempDir(), "bin")
		addBuild(t, binDir, "111111111111", "0.11.0-dev", now.Add(-time.Hour))
		want := addBuild(t, binDir, "222222222222", "", now)
		if got := selectNewestBuild(binDir, "aaaaaaaaaaaa", "0.10.0-dev", selfInstalled); got != want {
			t.Fatalf("got %q, want %q", got, want)
		}
		if got := selectNewestBuild(binDir, "222222222222", "0.11.0-dev", selfInstalled); got != "" {
			t.Fatalf("self newest dev: got %q, want empty", got)
		}
		if got := selectNewestBuild(binDir, "aaaaaaaaaaaa", "0.12.0-dev", now.Add(time.Hour)); got != "" {
			t.Fatalf("hand-installed dev newer than the pushed ones: got %q, want empty", got)
		}
	})

	t.Run("mixed release and dev falls back to most recent install", func(t *testing.T) {
		binDir := filepath.Join(t.TempDir(), "bin")
		want := addBuild(t, binDir, "222222222222", "0.11.0-dev", now)
		if got := selectNewestBuild(binDir, "aaaaaaaaaaaa", "0.10.0", selfInstalled); got != want {
			t.Fatalf("release self -> dev build: got %q, want %q", got, want)
		}
	})
}
