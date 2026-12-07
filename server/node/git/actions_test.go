package git

import (
	"os"
	"path/filepath"
	"testing"

	nodev1 "github.com/kheesu/tether/server/gen/tether/node/v1"
)

func TestStageUnstageDiscardCommit(t *testing.T) {
	dir := t.TempDir()
	ctx := t.Context()
	if _, err := runWrite(ctx, dir, nil, "init", "-b", "main"); err != nil {
		t.Fatal(err)
	}
	if _, err := runWrite(ctx, dir, nil, "config", "user.email", "test@example.com"); err != nil {
		t.Fatal(err)
	}
	if _, err := runWrite(ctx, dir, nil, "config", "user.name", "Test"); err != nil {
		t.Fatal(err)
	}
	aPath := filepath.Join(dir, "a.txt")
	if err := os.WriteFile(aPath, []byte("hello\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	st, err := Stage(ctx, dir, []string{"a.txt"}, false, "")
	if err != nil {
		t.Fatal(err)
	}
	if len(st.Files) != 1 || st.Files[0].Staged != nodev1.GitChange_GIT_CHANGE_ADDED {
		t.Fatalf("after stage: %+v", st.Files)
	}

	// Unstage before first commit (unborn HEAD).
	st, err = Unstage(ctx, dir, []string{"a.txt"}, false, "")
	if err != nil {
		t.Fatal(err)
	}
	if len(st.Files) != 1 || st.Files[0].Staged != nodev1.GitChange_GIT_CHANGE_UNSPECIFIED {
		t.Fatalf("after unstage unborn: %+v", st.Files)
	}

	// Stage all and commit.
	if _, err := Stage(ctx, dir, nil, true, ""); err != nil {
		t.Fatal(err)
	}
	c, st, err := Commit(ctx, dir, "initial commit", false)
	if err != nil {
		t.Fatal(err)
	}
	if c == nil || c.Subject != "initial commit" || len(st.Files) != 0 {
		t.Fatalf("commit=%+v status=%+v", c, st.Files)
	}

	// Modify tracked file and create untracked file, then discard both.
	if err := os.WriteFile(aPath, []byte("modified\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	uPath := filepath.Join(dir, "untracked.txt")
	if err := os.WriteFile(uPath, []byte("temp\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	st, err = Discard(ctx, dir, []string{"a.txt", "untracked.txt"})
	if err != nil {
		t.Fatal(err)
	}
	if len(st.Files) != 0 {
		t.Fatalf("expected clean tree after discard, got %+v", st.Files)
	}
	got, _ := os.ReadFile(aPath)
	if string(got) != "hello\n" {
		t.Fatalf("a.txt = %q, want hello", got)
	}
	if _, err := os.Stat(uPath); !os.IsNotExist(err) {
		t.Fatalf("untracked.txt still exists")
	}

	// Path traversal rejected.
	if _, err := Stage(ctx, dir, []string{"../escape"}, false, ""); err == nil {
		t.Fatalf("expected error on path traversal")
	}
}
