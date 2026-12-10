//go:build !windows

package session

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/kheesu/tether/server/node/driver"
)

// The remote helper runs commands in the project and copies files both
// ways. A fake ssh runs the remote command here, so the quoting is what a
// remote shell would see.
func TestSSHHelper(t *testing.T) {
	bin := t.TempDir()
	fake := "#!/bin/sh\nfor last; do :; done\nexec sh -c \"$last\"\n"
	if err := os.WriteFile(filepath.Join(bin, "ssh"), []byte(fake), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", bin+string(os.PathListSeparator)+os.Getenv("PATH"))

	scratch := t.TempDir()
	project := filepath.Join(t.TempDir(), "it's a project")
	if err := os.MkdirAll(filepath.Join(project, "src"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(project, "src", "a b.txt"), []byte("one\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := writeSSHInstructions(scratch, &driver.Remote{Target: "ssh:deck", Dir: project}); err != nil {
		t.Fatal(err)
	}
	agents, err := os.ReadFile(filepath.Join(scratch, "AGENTS.md"))
	if err != nil || !strings.Contains(string(agents), `"deck"`) || !strings.Contains(string(agents), project) {
		t.Fatalf("AGENTS.md: %s %v", agents, err)
	}

	helper := func(args ...string) string {
		t.Helper()
		cmd := exec.Command(filepath.Join(scratch, sshHelper), args...)
		cmd.Dir = t.TempDir() // the helper doesn't depend on where it is run
		out, err := cmd.CombinedOutput()
		if err != nil {
			t.Fatalf("remote %q: %v\n%s", args, err, out)
		}
		return string(out)
	}
	if out := helper("pwd"); strings.TrimSpace(out) != project {
		t.Fatalf("pwd: %q", out)
	}
	if out := helper("--pull", "src/a b.txt"); strings.TrimSpace(out) != "files/src/a b.txt" {
		t.Fatalf("pull: %q", out)
	}
	local := filepath.Join(scratch, "files", "src", "a b.txt")
	if b, _ := os.ReadFile(local); string(b) != "one\n" {
		t.Fatalf("pulled %q", b)
	}
	if err := os.WriteFile(local, []byte("two\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	helper("--push", "src/a b.txt")
	if b, _ := os.ReadFile(filepath.Join(project, "src", "a b.txt")); string(b) != "two\n" {
		t.Fatalf("pushed %q", b)
	}
	// A new file in a new directory.
	newFile := filepath.Join(scratch, "files", "new", "it's.txt")
	os.MkdirAll(filepath.Dir(newFile), 0o755)
	if err := os.WriteFile(newFile, []byte("three\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	helper("--push", "new/it's.txt")
	if b, _ := os.ReadFile(filepath.Join(project, "new", "it's.txt")); string(b) != "three\n" {
		t.Fatalf("new file %q", b)
	}
}
