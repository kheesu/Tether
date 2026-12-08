package review

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"connectrpc.com/connect/v2"

	nodev1 "github.com/kheesu/tether/server/gen/tether/node/v1"
	"github.com/kheesu/tether/server/node/files"
	"github.com/kheesu/tether/server/node/store"
	"github.com/kheesu/tether/server/node/target"
)

func openManager(t *testing.T) (*Manager, *store.Store) {
	t.Helper()
	root := t.TempDir()
	st, err := store.Open(filepath.Join(root, "state.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { st.Close() })
	mgr := NewManager(st, filepath.Join(root, "review", "blobs"), func(*nodev1.Event) {}, func(string) (target.Target, error) { return target.Local{}, nil })
	t.Cleanup(mgr.Close)
	return mgr, st
}

func gitRepo(t *testing.T, initial map[string]string) string {
	t.Helper()
	t.Setenv("GIT_CONFIG_GLOBAL", os.DevNull)
	t.Setenv("GIT_CONFIG_NOSYSTEM", "1")
	dir, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	gitT(t, dir, "init", "-q", "-b", "main")
	for p, content := range initial {
		writeDisk(t, dir, p, content)
	}
	gitT(t, dir, "add", "-A")
	gitT(t, dir, "commit", "-q", "-m", "initial")
	return dir
}

func gitT(t *testing.T, dir string, args ...string) string {
	t.Helper()
	cmd := exec.Command("git", append([]string{"-c", "user.name=t", "-c", "user.email=t@t"}, args...)...)
	cmd.Dir = dir
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("git %s: %v\n%s", strings.Join(args, " "), err, out)
	}
	return strings.TrimSpace(string(out))
}

func writeDisk(t *testing.T, dir, rel, content string) {
	t.Helper()
	p := filepath.Join(dir, filepath.FromSlash(rel))
	if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(p, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
}

func readDiskText(t *testing.T, dir, rel string) (string, bool) {
	t.Helper()
	b, err := os.ReadFile(filepath.Join(dir, filepath.FromSlash(rel)))
	if os.IsNotExist(err) {
		return "", false
	}
	if err != nil {
		t.Fatal(err)
	}
	return string(b), true
}

func fileMap(rev *nodev1.Review) map[string]*nodev1.ReviewFile {
	m := make(map[string]*nodev1.ReviewFile, len(rev.Files))
	for _, f := range rev.Files {
		m[f.Path] = f
	}
	return m
}

// Git repo: baseline taken with one dirty tracked file and one untracked file;
// then modify a clean tracked file, add a file, delete a file. Only the latter
// three appear, with exact kinds, line counts, and GetReviewFile sides/hashes.
func TestGitReviewBaselineAndDiff(t *testing.T) {
	ctx := context.Background()
	dir := gitRepo(t, map[string]string{
		"dirty.txt":  "committed\n",
		"clean.txt":  "line1\nline2\nline3\n",
		"delete.txt": "bye1\nbye2\n",
	})
	// Pre-existing dirty and untracked files before baseline is established.
	writeDisk(t, dir, "dirty.txt", "dirty before baseline\n")
	writeDisk(t, dir, "pre_untracked.txt", "untracked before baseline\n")

	mgr, _ := openManager(t)
	rev0, err := mgr.GetReview(ctx, "workspaces/w1", dir)
	if err != nil {
		t.Fatal(err)
	}
	if rev0.Availability != nodev1.ReviewAvailability_REVIEW_AVAILABILITY_AVAILABLE || len(rev0.Files) != 0 {
		t.Fatalf("initial review = %v, want empty AVAILABLE", rev0)
	}

	// Now edit clean.txt, add added.txt, delete delete.txt.
	writeDisk(t, dir, "clean.txt", "line1\nchanged\nline3\nextra\n")
	writeDisk(t, dir, "added.txt", "a\nb\nc\n")
	if err := os.Remove(filepath.Join(dir, "delete.txt")); err != nil {
		t.Fatal(err)
	}

	rev, err := mgr.GetReview(ctx, "workspaces/w1", dir)
	if err != nil {
		t.Fatal(err)
	}
	if len(rev.Files) != 3 {
		t.Fatalf("files = %v, want 3", rev.Files)
	}
	byPath := fileMap(rev)
	if f := byPath["clean.txt"]; f == nil || f.Kind != nodev1.FileChangeKind_FILE_CHANGE_KIND_UPDATE || f.Added != 2 || f.Removed != 1 {
		t.Errorf("clean.txt = %v", f)
	}
	if f := byPath["added.txt"]; f == nil || f.Kind != nodev1.FileChangeKind_FILE_CHANGE_KIND_ADD || f.Added != 3 || f.Removed != 0 {
		t.Errorf("added.txt = %v", f)
	}
	if f := byPath["delete.txt"]; f == nil || f.Kind != nodev1.FileChangeKind_FILE_CHANGE_KIND_DELETE || f.Added != 0 || f.Removed != 2 {
		t.Errorf("delete.txt = %v", f)
	}

	// GetReviewFile returns both sides and hashes for each case.
	rf, err := mgr.GetReviewFile(ctx, "workspaces/w1", dir, "clean.txt")
	if err != nil {
		t.Fatal(err)
	}
	if !rf.BaseExists || !rf.Exists || rf.BaseText != "line1\nline2\nline3\n" || rf.Text != "line1\nchanged\nline3\nextra\n" ||
		rf.BaseSha256 != files.SHA256([]byte(rf.BaseText)) || rf.Sha256 != files.SHA256([]byte(rf.Text)) {
		t.Errorf("GetReviewFile(clean.txt) = %+v", rf)
	}
	rfAdd, err := mgr.GetReviewFile(ctx, "workspaces/w1", dir, "added.txt")
	if err != nil || rfAdd.BaseExists || rfAdd.BaseSha256 != "" || !rfAdd.Exists || rfAdd.Text != "a\nb\nc\n" || rfAdd.Sha256 != files.SHA256([]byte("a\nb\nc\n")) {
		t.Errorf("GetReviewFile(added.txt) = %+v, %v", rfAdd, err)
	}
	rfDel, err := mgr.GetReviewFile(ctx, "workspaces/w1", dir, "delete.txt")
	if err != nil || !rfDel.BaseExists || rfDel.BaseText != "bye1\nbye2\n" || rfDel.BaseSha256 != files.SHA256([]byte("bye1\nbye2\n")) || rfDel.Exists || rfDel.Sha256 != "" {
		t.Errorf("GetReviewFile(delete.txt) = %+v, %v", rfDel, err)
	}
}

// Accepting one file removes it from the list; accepting all clears overrides
// (when disk matches HEAD) and sets base_commit to HEAD.
func TestAcceptFiles(t *testing.T) {
	ctx := context.Background()
	dir := gitRepo(t, map[string]string{"a.txt": "a1\n", "b.txt": "b1\n"})
	mgr, st := openManager(t)
	if _, err := mgr.GetReview(ctx, "workspaces/w1", dir); err != nil {
		t.Fatal(err)
	}

	writeDisk(t, dir, "a.txt", "a2\n")
	writeDisk(t, dir, "b.txt", "b2\n")

	// Accept only a.txt: only b.txt remains pending.
	rev, err := mgr.AcceptFiles(ctx, "workspaces/w1", dir, []string{"a.txt"})
	if err != nil {
		t.Fatal(err)
	}
	if len(rev.Files) != 1 || rev.Files[0].Path != "b.txt" {
		t.Fatalf("after accepting a.txt: %v", rev.Files)
	}

	// Commit the changes so HEAD matches disk, then accept the rest.
	gitT(t, dir, "add", "-A")
	gitT(t, dir, "commit", "-q", "-m", "second")
	head := gitT(t, dir, "rev-parse", "HEAD")

	rev, err = mgr.AcceptFiles(ctx, "workspaces/w1", dir, nil)
	if err != nil {
		t.Fatal(err)
	}
	if len(rev.Files) != 0 || rev.HeadDrifted {
		t.Fatalf("after accept all: files=%v drifted=%v", rev.Files, rev.HeadDrifted)
	}
	key := filepath.ToSlash(filepath.Clean(dir))
	base, ok, err := st.ReviewBaseline(key)
	if err != nil || !ok || base.BaseCommit != head {
		t.Fatalf("baseline = %+v (ok=%v, err=%v), want head %s", base, ok, err, head)
	}
	ovs, err := st.ReviewOverrides(key)
	if err != nil || len(ovs) != 0 {
		t.Fatalf("overrides = %v (err=%v), want empty", ovs, err)
	}
}

// Reject restores modified files, removes newly added files, and brings back
// deleted files.
func TestRejectFiles(t *testing.T) {
	ctx := context.Background()
	dir := gitRepo(t, map[string]string{"mod.txt": "orig\n", "del.txt": "keep me\n"})
	mgr, _ := openManager(t)
	if _, err := mgr.GetReview(ctx, "workspaces/w1", dir); err != nil {
		t.Fatal(err)
	}

	writeDisk(t, dir, "mod.txt", "edited\n")
	writeDisk(t, dir, "new.txt", "created\n")
	if err := os.Remove(filepath.Join(dir, "del.txt")); err != nil {
		t.Fatal(err)
	}

	rev, err := mgr.RejectFiles(ctx, "workspaces/w1", dir, nil)
	if err != nil {
		t.Fatal(err)
	}
	if len(rev.Files) != 0 {
		t.Fatalf("after reject all: %v", rev.Files)
	}
	if got, ok := readDiskText(t, dir, "mod.txt"); !ok || got != "orig\n" {
		t.Errorf("mod.txt = %q (%v)", got, ok)
	}
	if _, ok := readDiskText(t, dir, "new.txt"); ok {
		t.Errorf("new.txt still exists")
	}
	if got, ok := readDiskText(t, dir, "del.txt"); !ok || got != "keep me\n" {
		t.Errorf("del.txt = %q (%v)", got, ok)
	}
}

// SetReviewBase applies when expected_base_sha256 matches and returns
// FAILED_PRECONDITION otherwise.
func TestSetReviewBase(t *testing.T) {
	ctx := context.Background()
	dir := gitRepo(t, map[string]string{"f.txt": "a\nb\nc\n"})
	mgr, _ := openManager(t)
	if _, err := mgr.GetReview(ctx, "workspaces/w1", dir); err != nil {
		t.Fatal(err)
	}

	writeDisk(t, dir, "f.txt", "A\nb\nC\n")
	rf, err := mgr.GetReviewFile(ctx, "workspaces/w1", dir, "f.txt")
	if err != nil {
		t.Fatal(err)
	}

	// Wrong hash -> FAILED_PRECONDITION.
	if _, err := mgr.SetReviewBase(ctx, "workspaces/w1", dir, "f.txt", "A\nb\nc\n", "deadbeef"); connect.CodeOf(err) != connect.CodeFailedPrecondition {
		t.Fatalf("wrong hash err = %v, want FailedPrecondition", err)
	}

	// Matching hash -> accepts first hunk, leaves second hunk pending.
	res, err := mgr.SetReviewBase(ctx, "workspaces/w1", dir, "f.txt", "A\nb\nc\n", rf.BaseSha256)
	if err != nil {
		t.Fatal(err)
	}
	if res.BaseSha256 != files.SHA256([]byte("A\nb\nc\n")) {
		t.Errorf("base_sha256 = %s", res.BaseSha256)
	}
	if len(res.Review.Files) != 1 || res.Review.Files[0].Added != 1 || res.Review.Files[0].Removed != 1 {
		t.Errorf("review after partial accept = %v", res.Review.Files)
	}

	// Accepting the remaining hunk clears the pending file.
	res2, err := mgr.SetReviewBase(ctx, "workspaces/w1", dir, "f.txt", "A\nb\nC\n", res.BaseSha256)
	if err != nil {
		t.Fatal(err)
	}
	if len(res2.Review.Files) != 0 {
		t.Errorf("review after full hunk accept = %v", res2.Review.Files)
	}
}

// OnTurnStart keeps the baseline when files await review and advances it when
// nothing awaits review.
func TestOnTurnStart(t *testing.T) {
	ctx := context.Background()
	dir := gitRepo(t, map[string]string{"a.txt": "v1\n"})
	mgr, st := openManager(t)
	if _, err := mgr.GetReview(ctx, "workspaces/w1", dir); err != nil {
		t.Fatal(err)
	}
	head1 := gitT(t, dir, "rev-parse", "HEAD")

	// With pending changes: OnTurnStart must not move the baseline.
	writeDisk(t, dir, "a.txt", "v2\n")
	mgr.OnTurnStart(ctx, "workspaces/w1", dir)
	rev, err := mgr.GetReview(ctx, "workspaces/w1", dir)
	if err != nil || len(rev.Files) != 1 || rev.Files[0].Path != "a.txt" {
		t.Fatalf("pending lost after OnTurnStart: %v, %v", rev, err)
	}

	// Accept all, make a new commit, then OnTurnStart advances base_commit to HEAD2.
	if _, err := mgr.AcceptFiles(ctx, "workspaces/w1", dir, nil); err != nil {
		t.Fatal(err)
	}
	gitT(t, dir, "add", "-A")
	gitT(t, dir, "commit", "-q", "-m", "v2")
	head2 := gitT(t, dir, "rev-parse", "HEAD")
	if head2 == head1 {
		t.Fatal("head did not advance")
	}
	// Disk matches baseline (v2) even though HEAD moved from head1 to head2;
	// OnTurnStart sees no pending files and advances base_commit to head2.
	mgr.OnTurnStart(ctx, "workspaces/w1", dir)
	base, ok, err := st.ReviewBaseline(filepath.ToSlash(filepath.Clean(dir)))
	if err != nil || !ok || base.BaseCommit != head2 {
		t.Fatalf("baseline = %+v (%v, %v), want %s", base, ok, err, head2)
	}
}

// Switching to another commit while files await review sets head_drifted=true;
// ResetReview clears head_drifted and the file list.
func TestHeadDriftedAndReset(t *testing.T) {
	ctx := context.Background()
	dir := gitRepo(t, map[string]string{"a.txt": "v1\n", "b.txt": "b1\n"})
	gitT(t, dir, "checkout", "-q", "-b", "other")
	writeDisk(t, dir, "b.txt", "b2\n")
	gitT(t, dir, "add", "-A")
	gitT(t, dir, "commit", "-q", "-m", "other")
	gitT(t, dir, "checkout", "-q", "main")

	mgr, _ := openManager(t)
	if _, err := mgr.GetReview(ctx, "workspaces/w1", dir); err != nil {
		t.Fatal(err)
	}
	writeDisk(t, dir, "a.txt", "v1 edited\n")
	gitT(t, dir, "checkout", "-q", "other")

	rev, err := mgr.GetReview(ctx, "workspaces/w1", dir)
	if err != nil {
		t.Fatal(err)
	}
	if !rev.HeadDrifted {
		t.Fatalf("head_drifted = false, want true")
	}

	reset, err := mgr.ResetReview(ctx, "workspaces/w1", dir)
	if err != nil {
		t.Fatal(err)
	}
	if reset.HeadDrifted || len(reset.Files) != 0 {
		t.Fatalf("after ResetReview: head_drifted=%v files=%v", reset.HeadDrifted, reset.Files)
	}
}

// Non-git directory: modify/add/delete are listed, node_modules changes are
// ignored, and exceeding snapshot limits reports TOO_LARGE.
func TestNonGitSnapshotAndTooLarge(t *testing.T) {
	ctx := context.Background()
	dir := t.TempDir()
	writeDisk(t, dir, "mod.txt", "one\n")
	writeDisk(t, dir, "del.txt", "gone\n")
	writeDisk(t, dir, "node_modules/pkg/index.js", "v1\n")

	mgr, _ := openManager(t)
	rev0, err := mgr.GetReview(ctx, "workspaces/w1", dir)
	if err != nil {
		t.Fatal(err)
	}
	if rev0.Availability != nodev1.ReviewAvailability_REVIEW_AVAILABILITY_AVAILABLE || len(rev0.Files) != 0 {
		t.Fatalf("initial snapshot review = %v", rev0)
	}

	writeDisk(t, dir, "mod.txt", "one\ntwo\n")
	writeDisk(t, dir, "add.txt", "hello\n")
	if err := os.Remove(filepath.Join(dir, "del.txt")); err != nil {
		t.Fatal(err)
	}
	writeDisk(t, dir, "node_modules/pkg/index.js", "v2\n")
	writeDisk(t, dir, "node_modules/new.js", "ignored\n")

	rev, err := mgr.GetReview(ctx, "workspaces/w1", dir)
	if err != nil {
		t.Fatal(err)
	}
	if len(rev.Files) != 3 {
		t.Fatalf("files = %v, want 3", rev.Files)
	}
	byPath := fileMap(rev)
	if f := byPath["mod.txt"]; f == nil || f.Kind != nodev1.FileChangeKind_FILE_CHANGE_KIND_UPDATE || f.Added != 1 || f.Removed != 0 {
		t.Errorf("mod.txt = %v", f)
	}
	if f := byPath["add.txt"]; f == nil || f.Kind != nodev1.FileChangeKind_FILE_CHANGE_KIND_ADD || f.Added != 1 {
		t.Errorf("add.txt = %v", f)
	}
	if f := byPath["del.txt"]; f == nil || f.Kind != nodev1.FileChangeKind_FILE_CHANGE_KIND_DELETE || f.Removed != 1 {
		t.Errorf("del.txt = %v", f)
	}

	// Exceeding snapshot limits reports TOO_LARGE.
	prevMax := maxSnapshotFiles
	maxSnapshotFiles = 2
	t.Cleanup(func() { maxSnapshotFiles = prevMax })

	bigDir := t.TempDir()
	writeDisk(t, bigDir, "f1.txt", "1")
	writeDisk(t, bigDir, "f2.txt", "2")
	writeDisk(t, bigDir, "f3.txt", "3")
	bigRev, err := mgr.GetReview(ctx, "workspaces/w2", bigDir)
	if err != nil {
		t.Fatal(err)
	}
	if bigRev.Availability != nodev1.ReviewAvailability_REVIEW_AVAILABILITY_TOO_LARGE || len(bigRev.Files) != 0 {
		t.Fatalf("bigDir review = %v, want TOO_LARGE with no files", bigRev)
	}
}

// WriteFile requirement 7: saving a file that matched its baseline moves its
// baseline too (so user edits stay out of pending review); saving a file that
// was already awaiting review leaves its baseline untouched.
func TestWriteFileBaselineRule(t *testing.T) {
	ctx := context.Background()
	dir := gitRepo(t, map[string]string{
		"clean.txt":   "base\n",
		"pending.txt": "base\n",
	})
	mgr, _ := openManager(t)
	if _, err := mgr.GetReview(ctx, "workspaces/w1", dir); err != nil {
		t.Fatal(err)
	}

	// 1. Clean file saved via WriteFile -> baseline moves with it, not listed.
	cleanRead, err := files.Read(t.Context(), dir, "clean.txt")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := mgr.WriteFile(ctx, "workspaces/w1", dir, "clean.txt", "user edit\n", cleanRead.Sha256, false); err != nil {
		t.Fatal(err)
	}
	rev, err := mgr.GetReview(ctx, "workspaces/w1", dir)
	if err != nil {
		t.Fatal(err)
	}
	if len(rev.Files) != 0 {
		t.Fatalf("clean file became pending after WriteFile: %v", rev.Files)
	}

	// 2. Pending file (modified externally first) saved via WriteFile -> baseline stays at "base\n".
	writeDisk(t, dir, "pending.txt", "agent edit\n")
	pendingRead, err := files.Read(t.Context(), dir, "pending.txt")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := mgr.WriteFile(ctx, "workspaces/w1", dir, "pending.txt", "agent + user edit\n", pendingRead.Sha256, false); err != nil {
		t.Fatal(err)
	}
	rev, err = mgr.GetReview(ctx, "workspaces/w1", dir)
	if err != nil {
		t.Fatal(err)
	}
	if len(rev.Files) != 1 || rev.Files[0].Path != "pending.txt" {
		t.Fatalf("pending file review = %v", rev.Files)
	}
	rf, err := mgr.GetReviewFile(ctx, "workspaces/w1", dir, "pending.txt")
	if err != nil || rf.BaseText != "base\n" || rf.Text != "agent + user edit\n" {
		t.Fatalf("pending GetReviewFile = %+v, %v", rf, err)
	}
}

// A workspace below its repository's root: paths, diffs, baseline texts and
// untracked files are all relative to the workspace.
func TestGitSubdirectory(t *testing.T) {
	ctx := context.Background()
	repo := gitRepo(t, map[string]string{"top.txt": "t\n", "pkg/a.txt": "a\n"})
	dir := filepath.Join(repo, "pkg")
	mgr, _ := openManager(t)
	if _, err := mgr.GetReview(ctx, "workspaces/w1", dir); err != nil {
		t.Fatal(err)
	}
	writeDisk(t, dir, "a.txt", "A\n")
	writeDisk(t, dir, "new.txt", "n\n")
	writeDisk(t, dir, "pkg/deep.txt", "d\n")
	writeDisk(t, repo, "top.txt", "T\n")

	rev, err := mgr.GetReview(ctx, "workspaces/w1", dir)
	if err != nil {
		t.Fatal(err)
	}
	byPath := fileMap(rev)
	if len(rev.Files) != 3 || byPath["a.txt"].GetKind() != nodev1.FileChangeKind_FILE_CHANGE_KIND_UPDATE ||
		byPath["new.txt"].GetKind() != nodev1.FileChangeKind_FILE_CHANGE_KIND_ADD || byPath["pkg/deep.txt"].GetKind() != nodev1.FileChangeKind_FILE_CHANGE_KIND_ADD {
		t.Fatalf("files = %v", rev.Files)
	}
	if rf, err := mgr.GetReviewFile(ctx, "workspaces/w1", dir, "a.txt"); err != nil || rf.BaseText != "a\n" || rf.Text != "A\n" {
		t.Fatalf("GetReviewFile(a.txt) = %+v, %v", rf, err)
	}
	if _, err := mgr.RejectFiles(ctx, "workspaces/w1", dir, nil); err != nil {
		t.Fatal(err)
	}
	if got, _ := readDiskText(t, dir, "a.txt"); got != "a\n" {
		t.Errorf("a.txt = %q", got)
	}
	if _, ok := readDiskText(t, dir, "pkg/deep.txt"); ok {
		t.Errorf("pkg/deep.txt still exists")
	}
}

// A caller that stops waiting shares nothing with the request the directory's
// owner still serves (run with -race).
func TestCanceledRequest(t *testing.T) {
	dir := gitRepo(t, map[string]string{"a.txt": "a\n"})
	mgr, _ := openManager(t)
	for i := range 40 {
		ctx, cancel := context.WithTimeout(context.Background(), time.Duration(i%8)*time.Millisecond)
		mgr.GetReview(ctx, "workspaces/w1", dir)
		cancel()
	}
}

// The baseline's commit pruned away: the baseline is taken anew from the disk
// before anything reads from that commit, so a RejectFiles sent with the
// list from before does not delete the file.
func TestBaselineCommitGone(t *testing.T) {
	ctx := context.Background()
	dir := gitRepo(t, map[string]string{"x.txt": "v0\n"})
	writeDisk(t, dir, "x.txt", "v1\n")
	gitT(t, dir, "commit", "-qam", "c1")
	mgr, _ := openManager(t)
	if _, err := mgr.GetReview(ctx, "workspaces/w1", dir); err != nil {
		t.Fatal(err)
	}
	gitT(t, dir, "reset", "-q", "--hard", "HEAD~1")
	gitT(t, dir, "reflog", "expire", "--expire=now", "--all")
	gitT(t, dir, "gc", "-q", "--prune=now")

	rev, err := mgr.RejectFiles(ctx, "workspaces/w1", dir, []string{"x.txt"})
	if err != nil {
		t.Fatal(err)
	}
	if got, ok := readDiskText(t, dir, "x.txt"); !ok || got != "v0\n" {
		t.Fatalf("x.txt = %q (%v)", got, ok)
	}
	if len(rev.Files) != 0 || rev.HeadDrifted {
		t.Fatalf("review = %v", rev)
	}
}
