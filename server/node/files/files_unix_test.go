//go:build !windows

package files

import (
	"os"
	"path/filepath"
	"syscall"
	"testing"

	"connectrpc.com/connect/v2"
)

// A FIFO is refused rather than waited on.
func TestFIFO(t *testing.T) {
	dir := workspace(t, map[string]string{})
	if err := syscall.Mkfifo(filepath.Join(dir, "pipe"), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := Read(t.Context(), dir, "pipe"); connect.CodeOf(err) != connect.CodeFailedPrecondition {
		t.Errorf("Read(pipe): %v", err)
	}
	if _, err := List(t.Context(), dir, "pipe"); connect.CodeOf(err) != connect.CodeFailedPrecondition {
		t.Errorf("List(pipe): %v", err)
	}
}

func TestWritePreservesMode(t *testing.T) {
	dir := workspace(t, map[string]string{"run.sh": "#!/bin/sh\necho hi\n"})
	p := filepath.Join(dir, "run.sh")
	if err := os.Chmod(p, 0o755); err != nil {
		t.Fatal(err)
	}
	r, err := Read(t.Context(), dir, "run.sh")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := Write(t.Context(), dir, "run.sh", "#!/bin/sh\necho bye\n", r.Sha256, false); err != nil {
		t.Fatal(err)
	}
	info, err := os.Stat(p)
	if err != nil {
		t.Fatal(err)
	}
	if info.Mode().Perm() != 0o755 {
		t.Errorf("mode = %o, want 755", info.Mode().Perm())
	}
}
