package git

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"connectrpc.com/connect/v2"

	nodev1 "github.com/kheesu/tether/server/gen/tether/node/v1"
)

func initTestRepo(t *testing.T) string {
	t.Helper()
	dir := filepath.Join(t.TempDir(), "app")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	runCmd := func(args ...string) {
		cmd := exec.Command("git", args...)
		cmd.Dir = dir
		cmd.Env = append(os.Environ(),
			"GIT_AUTHOR_NAME=test", "GIT_AUTHOR_EMAIL=test@example.com",
			"GIT_COMMITTER_NAME=test", "GIT_COMMITTER_EMAIL=test@example.com",
		)
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("git %v: %v\n%s", args, err, out)
		}
	}
	runCmd("init", "-b", "main")
	if err := os.WriteFile(filepath.Join(dir, "README.md"), []byte("hello\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	runCmd("add", "README.md")
	runCmd("commit", "-m", "initial")
	return dir
}

func TestCreateWorktree(t *testing.T) {
	ctx := context.Background()
	repo := initTestRepo(t)
	// Dirty working tree file must NOT be copied into the worktree.
	if err := os.WriteFile(filepath.Join(repo, "dirty.txt"), []byte("uncommitted"), 0o644); err != nil {
		t.Fatal(err)
	}

	wt, err := CreateWorktree(ctx, repo, "review/auth-check", "")
	if err != nil {
		t.Fatalf("CreateWorktree: %v", err)
	}
	wantPath := filepath.Join(filepath.Dir(repo), "app.worktrees", "review-auth-check")
	if wt.Path != wantPath {
		t.Fatalf("path = %q, want %q", wt.Path, wantPath)
	}
	if wt.Branch != "review/auth-check" {
		t.Fatalf("branch = %q", wt.Branch)
	}
	if len(wt.BaseCommit) != 40 {
		t.Fatalf("base commit = %q", wt.BaseCommit)
	}
	if _, err := os.Stat(filepath.Join(wt.Path, "README.md")); err != nil {
		t.Fatalf("expected README.md in worktree: %v", err)
	}
	if _, err := os.Stat(filepath.Join(wt.Path, "dirty.txt")); !os.IsNotExist(err) {
		t.Fatalf("uncommitted file leaked into worktree")
	}

	// Creating from inside the linked worktree must still anchor under main repo's .worktrees.
	wt2, err := CreateWorktree(ctx, wt.Path, "fix/second", "HEAD")
	if err != nil {
		t.Fatalf("CreateWorktree from linked worktree: %v", err)
	}
	wantPath2 := filepath.Join(filepath.Dir(repo), "app.worktrees", "fix-second")
	if wt2.Path != wantPath2 {
		t.Fatalf("wt2.Path = %q, want %q", wt2.Path, wantPath2)
	}

	// Duplicate branch is rejected with AlreadyExists.
	_, err = CreateWorktree(ctx, repo, "review/auth-check", "")
	if connect.CodeOf(err) != connect.CodeAlreadyExists {
		t.Fatalf("duplicate branch err = %v, want AlreadyExists", err)
	}

	// Invalid branch name is rejected.
	_, err = CreateWorktree(ctx, repo, "-bad", "")
	if connect.CodeOf(err) != connect.CodeInvalidArgument {
		t.Fatalf("invalid branch err = %v, want InvalidArgument", err)
	}
}

func TestCreateWorktreeRejectsMergeInProgress(t *testing.T) {
	ctx := context.Background()
	repo := initTestRepo(t)
	if err := os.WriteFile(filepath.Join(repo, ".git", "MERGE_HEAD"), []byte("deadbeef\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	_, err := CreateWorktree(ctx, repo, "feature/x", "")
	if connect.CodeOf(err) != connect.CodeFailedPrecondition || !strings.Contains(err.Error(), "MERGE_HEAD") {
		t.Fatalf("merge in progress err = %v", err)
	}
}

func TestRemoveWorktree(t *testing.T) {
	ctx := context.Background()
	repo := initTestRepo(t)
	wt, err := CreateWorktree(ctx, repo, "cleanup/test", "")
	if err != nil {
		t.Fatal(err)
	}
	// Dirty worktree must NOT be deleted.
	dirty := filepath.Join(wt.Path, "untracked.txt")
	if err := os.WriteFile(dirty, []byte("keep me"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := RemoveWorktree(ctx, repo, wt.Path, false, false); connect.CodeOf(err) != connect.CodeFailedPrecondition {
		t.Fatalf("dirty remove err = %v, want FailedPrecondition", err)
	}
	if _, err := os.Stat(dirty); err != nil {
		t.Fatalf("dirty file was removed: %v", err)
	}
	// Once clean, RemoveWorktree succeeds cleanly.
	if err := os.Remove(dirty); err != nil {
		t.Fatal(err)
	}
	if err := RemoveWorktree(ctx, repo, wt.Path, false, false); err != nil {
		t.Fatalf("clean RemoveWorktree: %v", err)
	}
	if _, err := os.Stat(wt.Path); !os.IsNotExist(err) {
		t.Fatalf("worktree directory still exists after removal")
	}
}

func TestListWorktrees(t *testing.T) {
	dir := repo(t)
	commit(t, dir, "initial", map[string]string{"a.txt": "a\n"})
	headSHA := gitT(t, dir, "rev-parse", "HEAD")

	// Linked worktree (dirty), locked linked worktree, prunable linked worktree,
	// and a nested worktree under .claude/worktrees/.
	linked := filepath.Join(filepath.Dir(dir), "wt-linked")
	locked := filepath.Join(filepath.Dir(dir), "wt-locked")
	prunable := filepath.Join(filepath.Dir(dir), "wt-prunable")
	nested := filepath.Join(dir, ".claude", "worktrees", "agent-1")

	gitT(t, dir, "worktree", "add", "-q", "-b", "feat/linked", linked)
	write(t, linked, "dirty.txt", "x\n")
	gitT(t, dir, "worktree", "add", "-q", "-b", "feat/locked", locked)
	gitT(t, dir, "worktree", "lock", "--reason", "busy", locked)
	gitT(t, dir, "worktree", "add", "-q", "-b", "feat/prunable", prunable)
	if err := os.RemoveAll(prunable); err != nil {
		t.Fatal(err)
	}
	gitT(t, dir, "worktree", "add", "-q", "-b", "feat/nested", nested)

	wts, defaultBase, err := ListWorktrees(ctx, dir)
	if err != nil {
		t.Fatalf("ListWorktrees: %v", err)
	}
	if defaultBase != "main" {
		t.Fatalf("defaultBase = %q, want main", defaultBase)
	}
	if len(wts) != 5 {
		t.Fatalf("len(wts) = %d, want 5: %+v", len(wts), wts)
	}
	// Main worktree must be first, followed by linked ones sorted by path.
	if !wts[0].Main || wts[0].Path != filepath.ToSlash(dir) || wts[0].Head != headSHA || wts[0].HeadSubject != "initial" || wts[0].HeadTime == nil {
		t.Fatalf("main worktree = %+v", wts[0])
	}
	linkedPaths := []string{wts[1].Path, wts[2].Path, wts[3].Path, wts[4].Path}
	if !slices.IsSorted(linkedPaths) {
		t.Fatalf("linked worktrees not sorted by path: %v", linkedPaths)
	}

	byPath := make(map[string]*nodev1.Worktree, len(wts))
	for _, wt := range wts {
		byPath[wt.Path] = wt
	}
	if wt := byPath[filepath.ToSlash(linked)]; wt == nil || wt.Main || wt.Branch != "feat/linked" || wt.ChangedFiles != 1 {
		t.Fatalf("linked = %+v", wt)
	}
	if wt := byPath[filepath.ToSlash(locked)]; wt == nil || !wt.Locked || wt.LockReason != "busy" {
		t.Fatalf("locked = %+v", wt)
	}
	if wt := byPath[filepath.ToSlash(prunable)]; wt == nil || !wt.Prunable {
		t.Fatalf("prunable = %+v", wt)
	}
	if wt := byPath[filepath.ToSlash(nested)]; wt == nil || wt.Branch != "feat/nested" {
		t.Fatalf("nested = %+v", wt)
	}
}

func TestRemoveWorktreeOptions(t *testing.T) {
	dir := repo(t)
	commit(t, dir, "initial", map[string]string{"a.txt": "a\n"})

	// Force removes a dirty worktree, and deleteBranch safely deletes a merged branch.
	wt1, err := CreateWorktree(ctx, dir, "merged/branch", "")
	if err != nil {
		t.Fatal(err)
	}
	write(t, wt1.Path, "untracked.txt", "dirty\n")
	if err := RemoveWorktree(ctx, dir, wt1.Path, false, false); connect.CodeOf(err) != connect.CodeFailedPrecondition {
		t.Fatalf("dirty without force: %v", err)
	}
	if err := RemoveWorktree(ctx, dir, wt1.Path, true, true); err != nil {
		t.Fatalf("force + deleteBranch on merged branch: %v", err)
	}
	if exists(ctx, dir, "refs/heads/merged/branch") {
		t.Fatalf("merged branch still exists")
	}

	// Locked worktree is rejected even with force.
	wt2, err := CreateWorktree(ctx, dir, "locked/branch", "")
	if err != nil {
		t.Fatal(err)
	}
	gitT(t, dir, "worktree", "lock", wt2.Path)
	if err := RemoveWorktree(ctx, dir, wt2.Path, true, false); connect.CodeOf(err) != connect.CodeFailedPrecondition {
		t.Fatalf("locked remove: %v", err)
	}
	gitT(t, dir, "worktree", "unlock", wt2.Path)
	if err := RemoveWorktree(ctx, dir, wt2.Path, false, true); err != nil {
		t.Fatalf("unlocked remove: %v", err)
	}

	// Unmerged branch is kept when deleteBranch uses `git branch -d`.
	wt3, err := CreateWorktree(ctx, dir, "unmerged/branch", "")
	if err != nil {
		t.Fatal(err)
	}
	commit(t, wt3.Path, "work", map[string]string{"b.txt": "b\n"})
	if err := RemoveWorktree(ctx, dir, wt3.Path, false, true); connect.CodeOf(err) != connect.CodeFailedPrecondition {
		t.Fatalf("deleteBranch on unmerged branch: %v", err)
	}
	if !exists(ctx, dir, "refs/heads/unmerged/branch") {
		t.Fatalf("unmerged branch should not be deleted by -d")
	}

	// Prunable worktree is pruned and its merged branch is deleted when requested.
	wt4, err := CreateWorktree(ctx, dir, "prunable/branch", "")
	if err != nil {
		t.Fatal(err)
	}
	if err := os.RemoveAll(wt4.Path); err != nil {
		t.Fatal(err)
	}
	if err := RemoveWorktree(ctx, dir, wt4.Path, false, true); err != nil {
		t.Fatalf("prunable remove + deleteBranch: %v", err)
	}
	if exists(ctx, dir, "refs/heads/prunable/branch") {
		t.Fatalf("prunable branch still exists")
	}
}
