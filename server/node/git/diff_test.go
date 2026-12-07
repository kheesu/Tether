package git

import (
	"bytes"
	"maps"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"connectrpc.com/connect/v2"
	"google.golang.org/protobuf/proto"

	nodev1 "github.com/kheesu/tether/server/gen/tether/node/v1"
)

// diffFiles lists the files a patch changes.
func diffFiles(patch string) []string {
	var files []string
	for line := range strings.Lines(patch) {
		if rest, ok := strings.CutPrefix(line, "diff --git a/"); ok {
			files = append(files, strings.Fields(rest)[0])
		}
	}
	return files
}

func diff(t *testing.T, dir string, req *nodev1.GetGitDiffRequest) *nodev1.GetGitDiffResponse {
	t.Helper()
	res, err := Diff(ctx, dir, req)
	if err != nil {
		t.Fatal(err)
	}
	return res
}

func TestDiff(t *testing.T) {
	dir := repo(t)
	commit(t, dir, "first", map[string]string{"staged.txt": "a\n", "unstaged.txt": "a\n", "space.txt": "a b\n", "sub/x.txt": "x\n"})
	write(t, dir, "staged.txt", "a\nb\n")
	gitT(t, dir, "add", "staged.txt")
	write(t, dir, "unstaged.txt", "a\nc\n")
	write(t, dir, "space.txt", "a  b\n")
	write(t, dir, "new.txt", "new\n")
	sub := dir + "/sub"

	for _, tc := range []struct {
		name string
		req  *nodev1.GetGitDiffRequest
		want []string
	}{
		{"against HEAD", &nodev1.GetGitDiffRequest{}, []string{"space.txt", "staged.txt", "unstaged.txt", "new.txt"}},
		{"staged", &nodev1.GetGitDiffRequest{Scope: nodev1.GitDiffScope_GIT_DIFF_SCOPE_STAGED}, []string{"staged.txt"}},
		{"unstaged", &nodev1.GetGitDiffRequest{Scope: nodev1.GitDiffScope_GIT_DIFF_SCOPE_UNSTAGED}, []string{"space.txt", "unstaged.txt", "new.txt"}},
		{"one file", &nodev1.GetGitDiffRequest{Path: "unstaged.txt"}, []string{"unstaged.txt"}},
		{"one untracked file", &nodev1.GetGitDiffRequest{Path: "new.txt"}, []string{"new.txt"}},
		{"without whitespace", &nodev1.GetGitDiffRequest{IgnoreWhitespace: true}, []string{"staged.txt", "unstaged.txt", "new.txt"}},
		{"a commit", &nodev1.GetGitDiffRequest{Commit: "HEAD", Path: "sub/x.txt"}, []string{"sub/x.txt"}},
	} {
		// Paths are the work tree's, wherever the workspace lies in it.
		res := diff(t, sub, tc.req)
		if got := diffFiles(res.UnifiedDiff); !slices.Equal(got, tc.want) || res.Truncated {
			t.Errorf("%s: files %v, truncated %v; want %v", tc.name, got, res.Truncated, tc.want)
		}
	}
	if res := diff(t, dir, &nodev1.GetGitDiffRequest{Path: "new.txt"}); !strings.Contains(res.UnifiedDiff, "--- /dev/null\n+++ b/new.txt\n@@ -0,0 +1 @@\n+new\n") {
		t.Errorf("untracked file's patch:\n%s", res.UnifiedDiff)
	}
	if _, err := Diff(ctx, dir, &nodev1.GetGitDiffRequest{Commit: "--output=/tmp/x"}); err == nil {
		t.Error("a commit that looks like an option")
	}
}

func TestDiffBeforeFirstCommit(t *testing.T) {
	dir := repo(t)
	write(t, dir, "a.txt", "a\n")
	gitT(t, dir, "add", "a.txt")
	write(t, dir, "b.txt", "b\n")
	if got := diffFiles(diff(t, dir, &nodev1.GetGitDiffRequest{}).UnifiedDiff); !slices.Equal(got, []string{"a.txt", "b.txt"}) {
		t.Errorf("files %v", got)
	}
	if got := diffFiles(diff(t, dir, &nodev1.GetGitDiffRequest{Scope: nodev1.GitDiffScope_GIT_DIFF_SCOPE_STAGED}).UnifiedDiff); !slices.Equal(got, []string{"a.txt"}) {
		t.Errorf("staged files %v", got)
	}
}

// Untracked files read as git diffs them against /dev/null, whatever kind of
// file they are; nested repositories are left out, and the work tree's own
// index stays as it was.
func TestDiffUntracked(t *testing.T) {
	dir := repo(t)
	commit(t, dir, "first", map[string]string{"keep": "x\n"})
	files := map[string]string{
		"plain.txt":      "a\nb\n",
		"no newline.txt": "a",
		"empty":          "",
		"bin.dat":        "\x00\x01",
		`q"uote.txt`:     "q\n",
		"run.sh":         "#!/bin/sh\n",
		"sub/deep.txt":   "deep\n",
	}
	for name, content := range files {
		write(t, dir, name, content)
	}
	if err := os.Chmod(filepath.Join(dir, "run.sh"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink("keep", filepath.Join(dir, "link")); err != nil {
		t.Fatal(err)
	}
	names := append(slices.Collect(maps.Keys(files)), "link")
	slices.Sort(names)
	write(t, dir, "fresh/f.txt", "f\n")
	gitT(t, filepath.Join(dir, "fresh"), "init", "-q")
	commit(t, mkdir(t, dir, "committed"), "nested", map[string]string{"c.txt": "c\n"})
	index, err := os.ReadFile(filepath.Join(dir, ".git", "index"))
	if err != nil {
		t.Fatal(err)
	}

	var want strings.Builder
	for _, name := range names {
		cmd := exec.Command("git", "-c", "core.quotepath=false", "diff", "--no-index", "--src-prefix=a/", "--dst-prefix=b/", "--", "/dev/null", name)
		cmd.Dir = dir
		out, err := cmd.Output()
		if exitCode(err) != 1 {
			t.Fatalf("git diff --no-index %s: %v", name, err)
		}
		want.Write(out)
	}
	if got := diff(t, dir, &nodev1.GetGitDiffRequest{Scope: nodev1.GitDiffScope_GIT_DIFF_SCOPE_UNSTAGED}).UnifiedDiff; got != want.String() {
		t.Errorf("patch:\n%s\nwant:\n%s", got, want.String())
	}
	if after, err := os.ReadFile(filepath.Join(dir, ".git", "index")); err != nil || !bytes.Equal(after, index) {
		t.Errorf("the index changed: %v", err)
	}
}

// A file added with intent to add is a new file once, not once as tracked
// and once as untracked.
func TestDiffIntentToAdd(t *testing.T) {
	dir := repo(t)
	commit(t, dir, "first", map[string]string{"keep": "x\n"})
	write(t, dir, "ita.txt", "i\n")
	write(t, dir, "new.txt", "n\n")
	gitT(t, dir, "add", "--intent-to-add", "ita.txt")
	for _, scope := range []nodev1.GitDiffScope{nodev1.GitDiffScope_GIT_DIFF_SCOPE_UNSPECIFIED, nodev1.GitDiffScope_GIT_DIFF_SCOPE_UNSTAGED} {
		if got := diffFiles(diff(t, dir, &nodev1.GetGitDiffRequest{Scope: scope}).UnifiedDiff); !slices.Equal(got, []string{"ita.txt", "new.txt"}) {
			t.Errorf("%v: files %v", scope, got)
		}
	}
}

// A work tree that never had a file added has no index file.
func TestDiffWithoutIndex(t *testing.T) {
	dir := repo(t)
	write(t, dir, "a.txt", "a\n")
	if got := diffFiles(diff(t, dir, &nodev1.GetGitDiffRequest{}).UnifiedDiff); !slices.Equal(got, []string{"a.txt"}) {
		t.Errorf("files %v", got)
	}
}

func mkdir(t *testing.T, dir, name string) string {
	t.Helper()
	p := filepath.Join(dir, name)
	gitT(t, dir, "init", "-q", name)
	return p
}

func TestDiffTruncates(t *testing.T) {
	dir := repo(t)
	commit(t, dir, "first", map[string]string{"keep": "x\n"})
	big := strings.Repeat("a line of text to fill the patch\n", maxDiff/3/33)
	write(t, dir, "a.txt", big)
	write(t, dir, "b.txt", big)
	write(t, dir, "c.txt", big)
	write(t, dir, "keep", "y\n")
	res := diff(t, dir, &nodev1.GetGitDiffRequest{})
	if got := diffFiles(res.UnifiedDiff); !slices.Equal(got, []string{"keep", "a.txt", "b.txt"}) || !res.Truncated || len(res.UnifiedDiff) > maxDiff {
		t.Errorf("files %v, truncated %v, %d bytes", got, res.Truncated, len(res.UnifiedDiff))
	}
	if !strings.HasSuffix(res.UnifiedDiff, "+a line of text to fill the patch\n") {
		t.Error("the patch ends inside a file")
	}
}

func TestDiffNotRepository(t *testing.T) {
	t.Setenv("GIT_CONFIG_GLOBAL", "/dev/null")
	if _, err := Diff(ctx, t.TempDir(), &nodev1.GetGitDiffRequest{}); err == nil {
		t.Error("a diff outside a work tree")
	}
}

// The user's git settings change nothing in the patch: its prefixes are a/
// and b/ and it shows the files' bytes.
func TestDiffIgnoresUserSettings(t *testing.T) {
	dir := repo(t)
	commit(t, dir, "first", map[string]string{"f.txt": "a\n", ".gitattributes": "*.txt diff=upper\n"})
	write(t, dir, "f.txt", "b\n")
	write(t, dir, "n.txt", "n\n")
	for _, setting := range []string{"diff.mnemonicPrefix", "diff.noprefix"} {
		t.Setenv("GIT_CONFIG_COUNT", "2")
		t.Setenv("GIT_CONFIG_KEY_0", setting)
		t.Setenv("GIT_CONFIG_VALUE_0", "true")
		t.Setenv("GIT_CONFIG_KEY_1", "diff.upper.textconv")
		t.Setenv("GIT_CONFIG_VALUE_1", "tr a-z A-Z <")
		res := diff(t, dir, &nodev1.GetGitDiffRequest{})
		if got := diffFiles(res.UnifiedDiff); !slices.Equal(got, []string{"f.txt", "n.txt"}) ||
			!strings.Contains(res.UnifiedDiff, "--- a/f.txt\n+++ b/f.txt\n") || !strings.Contains(res.UnifiedDiff, "+b\n") {
			t.Errorf("with %s:\n%s", setting, res.UnifiedDiff)
		}
	}
}

// Git is stopped once a file's patch outgrows the limit.
func TestDiffStopsLongPatch(t *testing.T) {
	dir := repo(t)
	commit(t, dir, "first", map[string]string{"keep": "x\n"})
	write(t, dir, "keep", "y\n")
	write(t, dir, "huge.log", strings.Repeat("a line of a long log\n", 2*maxDiff/21))
	res := diff(t, dir, &nodev1.GetGitDiffRequest{})
	if got := diffFiles(res.UnifiedDiff); !slices.Equal(got, []string{"keep"}) || !res.Truncated {
		t.Errorf("files %v, truncated %v", got, res.Truncated)
	}
}

// A source file in GBK, common in Chinese Windows projects, is no UTF-8: its
// patch is shown with replacement characters rather than failing the call.
func TestDiffLegacyEncoding(t *testing.T) {
	dir := repo(t)
	commit(t, dir, "first", map[string]string{"gbk.c": "// \xd6\xd0\xce\xc4\n"})
	write(t, dir, "gbk.c", "// \xd6\xd0\xce\xc4\xa3\xa1\n")
	res := diff(t, dir, &nodev1.GetGitDiffRequest{})
	if _, err := proto.Marshal(res); err != nil || !strings.Contains(res.UnifiedDiff, "+// �") {
		t.Fatalf("patch %q: %v", res.UnifiedDiff, err)
	}
}

func TestDiffBranchScopeAndSummary(t *testing.T) {
	dir := repo(t)
	commit(t, dir, "base", map[string]string{"base.txt": "line1\n", "rename.txt": "same\n"})
	gitT(t, dir, "checkout", "-q", "-b", "feat")
	commit(t, dir, "feat commit", map[string]string{"committed.txt": "c1\nc2\n"})

	// Advance main after fork: branch diff against main must exclude main's new commits.
	gitT(t, dir, "checkout", "-q", "main")
	commit(t, dir, "main only", map[string]string{"main-only.txt": "m\n"})

	gitT(t, dir, "checkout", "-q", "feat")
	write(t, dir, "base.txt", "line1\nline2\n")
	gitT(t, dir, "mv", "rename.txt", "renamed.txt")
	write(t, dir, "untracked.txt", "u1\nu2\nu3\n")

	patchRes := diff(t, dir, &nodev1.GetGitDiffRequest{
		Scope:   nodev1.GitDiffScope_GIT_DIFF_SCOPE_BRANCH,
		BaseRef: "main",
	})
	wantOrder := []string{"base.txt", "committed.txt", "rename.txt", "untracked.txt"}
	if got := diffFiles(patchRes.UnifiedDiff); !slices.Equal(got, wantOrder) {
		t.Fatalf("branch diff files = %v, want %v", got, wantOrder)
	}
	if strings.Contains(patchRes.UnifiedDiff, "main-only.txt") {
		t.Fatalf("branch diff leaked main-only.txt")
	}

	sum, err := DiffSummary(ctx, dir, &nodev1.GetGitDiffSummaryRequest{
		Scope:   nodev1.GitDiffScope_GIT_DIFF_SCOPE_BRANCH,
		BaseRef: "main",
	})
	if err != nil {
		t.Fatalf("DiffSummary: %v", err)
	}
	var sumPaths []string
	for _, f := range sum.Files {
		sumPaths = append(sumPaths, f.Path)
	}
	if wantSum := []string{"base.txt", "committed.txt", "renamed.txt", "untracked.txt"}; !slices.Equal(sumPaths, wantSum) {
		t.Fatalf("summary paths = %v, want %v", sumPaths, wantSum)
	}
	if sum.Files[0].Change != nodev1.GitChange_GIT_CHANGE_MODIFIED || sum.Files[0].Insertions != 1 || sum.Files[0].Deletions != 0 {
		t.Errorf("base.txt summary = %+v", sum.Files[0])
	}
	if sum.Files[1].Change != nodev1.GitChange_GIT_CHANGE_ADDED || sum.Files[1].Insertions != 2 {
		t.Errorf("committed.txt summary = %+v", sum.Files[1])
	}
	if sum.Files[2].Change != nodev1.GitChange_GIT_CHANGE_RENAMED || sum.Files[2].FromPath != "rename.txt" {
		t.Errorf("renamed.txt summary = %+v", sum.Files[2])
	}
	if sum.Files[3].Change != nodev1.GitChange_GIT_CHANGE_UNTRACKED || sum.Files[3].Insertions != 3 {
		t.Errorf("untracked.txt summary = %+v", sum.Files[3])
	}
	if sum.Insertions != 6 || sum.Deletions != 0 {
		t.Errorf("totals = +%d -%d, want +6 -0", sum.Insertions, sum.Deletions)
	}

	// Commit summary matches single commit.
	commitSum, err := DiffSummary(ctx, dir, &nodev1.GetGitDiffSummaryRequest{Commit: "HEAD"})
	if err != nil {
		t.Fatalf("DiffSummary commit: %v", err)
	}
	if len(commitSum.Files) != 1 || commitSum.Files[0].Path != "committed.txt" || commitSum.Insertions != 2 {
		t.Errorf("commit summary = %+v", commitSum)
	}

	// Orphan branch with no common ancestor returns FailedPrecondition.
	gitT(t, dir, "checkout", "-q", "--orphan", "orphan-branch")
	gitT(t, dir, "rm", "-rf", "-q", ".")
	commit(t, dir, "orphan", map[string]string{"o.txt": "o\n"})
	if _, err := Diff(ctx, dir, &nodev1.GetGitDiffRequest{
		Scope:   nodev1.GitDiffScope_GIT_DIFF_SCOPE_BRANCH,
		BaseRef: "main",
	}); connect.CodeOf(err) != connect.CodeFailedPrecondition {
		t.Fatalf("orphan branch diff err = %v, want FailedPrecondition", err)
	}
}
