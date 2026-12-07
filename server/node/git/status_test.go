package git

import (
	"os"
	"path/filepath"
	"testing"

	"google.golang.org/protobuf/proto"

	nodev1 "github.com/kheesu/tether/server/gen/tether/node/v1"
)

const (
	unchanged  = nodev1.GitChange_GIT_CHANGE_UNSPECIFIED
	modified   = nodev1.GitChange_GIT_CHANGE_MODIFIED
	added      = nodev1.GitChange_GIT_CHANGE_ADDED
	deleted    = nodev1.GitChange_GIT_CHANGE_DELETED
	renamed    = nodev1.GitChange_GIT_CHANGE_RENAMED
	untracked  = nodev1.GitChange_GIT_CHANGE_UNTRACKED
	conflicted = nodev1.GitChange_GIT_CHANGE_CONFLICTED
)

func byPath(files []*nodev1.GitFile) map[string]*nodev1.GitFile {
	m := make(map[string]*nodev1.GitFile, len(files))
	for _, f := range files {
		m[f.Path] = f
	}
	return m
}

func TestStatus(t *testing.T) {
	dir := repo(t)
	commit(t, dir, "first", map[string]string{
		"a.txt": "1\n2\n3\n", "b.txt": "1\n", "c.txt": "1\n2\n", "d.txt": "moved\n", "sub/e.txt": "e\n",
	})
	write(t, dir, "a.txt", "1\n2\n3\n4\n")
	write(t, dir, "b.txt", "1\n2\n")
	gitT(t, dir, "add", "b.txt")
	write(t, dir, "b.txt", "1\n2\n3\n")
	os.Remove(filepath.Join(dir, "c.txt"))
	gitT(t, dir, "mv", "d.txt", "d2.txt")
	write(t, dir, "added.txt", "x\ny\n")
	gitT(t, dir, "add", "added.txt")
	write(t, dir, "new dir/中文 file.txt", "one\ntwo")
	write(t, dir, "bin.dat", "a\x00b")

	st, err := Status(ctx, filepath.Join(dir, "sub"))
	if err != nil {
		t.Fatal(err)
	}
	if !st.Repository || st.Root != dir || st.Prefix != "sub/" || st.Branch != "main" || st.Head != gitT(t, dir, "rev-parse", "--short", "HEAD") || st.Upstream != "" {
		t.Errorf("status %v", st)
	}
	want := map[string]*nodev1.GitFile{
		"a.txt":               {Path: "a.txt", Unstaged: modified, Insertions: 1},
		"b.txt":               {Path: "b.txt", Staged: modified, Unstaged: modified, Insertions: 2},
		"c.txt":               {Path: "c.txt", Unstaged: deleted, Deletions: 2},
		"d2.txt":              {Path: "d2.txt", FromPath: "d.txt", Staged: renamed},
		"added.txt":           {Path: "added.txt", Staged: added, Insertions: 2},
		"new dir/中文 file.txt": {Path: "new dir/中文 file.txt", Unstaged: untracked, Insertions: 2},
		"bin.dat":             {Path: "bin.dat", Unstaged: untracked, Binary: true},
	}
	got := byPath(st.Files)
	if len(got) != len(want) {
		t.Errorf("files %v", st.Files)
	}
	for p, w := range want {
		if !proto.Equal(got[p], w) {
			t.Errorf("%s: %v, want %v", p, got[p], w)
		}
	}
	if st.Insertions != 7 || st.Deletions != 2 {
		t.Errorf("sums +%d -%d", st.Insertions, st.Deletions)
	}
}

// A file named HEAD is a file, not the commit.
func TestStatusFileNamedHead(t *testing.T) {
	dir := repo(t)
	commit(t, dir, "first", map[string]string{"a.txt": "1\n"})
	write(t, dir, "a.txt", "2\n")
	write(t, dir, "HEAD", "x\n")
	st, err := Status(ctx, dir)
	if err != nil {
		t.Fatal(err)
	}
	if got := byPath(st.Files); len(got) != 2 || got["a.txt"].Insertions != 1 || got["HEAD"].Unstaged != untracked {
		t.Errorf("files %v", st.Files)
	}
}

func TestStatusBinaryNumstat(t *testing.T) {
	dir := repo(t)
	commit(t, dir, "first", map[string]string{"img.bin": "a\x00b"})
	write(t, dir, "img.bin", "c\x00d")
	st, err := Status(ctx, dir)
	if err != nil {
		t.Fatal(err)
	}
	if f := st.Files[0]; !f.Binary || f.Insertions != 0 || f.Unstaged != modified {
		t.Errorf("binary file %v", f)
	}
}

func TestStatusConflict(t *testing.T) {
	dir := repo(t)
	commit(t, dir, "first", map[string]string{"x.txt": "base\n"})
	gitT(t, dir, "switch", "-q", "-c", "other")
	commit(t, dir, "other", map[string]string{"x.txt": "other\n"})
	gitT(t, dir, "switch", "-q", "main")
	commit(t, dir, "mine", map[string]string{"x.txt": "mine\n"})
	cmdFails(t, dir, "merge", "other")
	st, err := Status(ctx, dir)
	if err != nil {
		t.Fatal(err)
	}
	if f := st.Files[0]; len(st.Files) != 1 || f.Path != "x.txt" || f.Staged != conflicted || f.Unstaged != conflicted {
		t.Errorf("files %v", st.Files)
	}
}

func cmdFails(t *testing.T, dir string, args ...string) {
	t.Helper()
	if _, err := run(ctx, dir, append([]string{"-c", "user.name=t", "-c", "user.email=t@t"}, args...)...); err == nil {
		t.Fatalf("git %v succeeded", args)
	}
}

func TestStatusBeforeFirstCommit(t *testing.T) {
	dir := repo(t)
	write(t, dir, "staged.txt", "1\n2\n")
	gitT(t, dir, "add", "staged.txt")
	write(t, dir, "loose.txt", "1\n")
	st, err := Status(ctx, dir)
	if err != nil {
		t.Fatal(err)
	}
	if !st.Repository || st.Head != "" || st.Branch != "main" || st.Prefix != "" || st.Insertions != 3 {
		t.Errorf("status %v", st)
	}
	got := byPath(st.Files)
	if got["staged.txt"].GetStaged() != added || got["staged.txt"].GetInsertions() != 2 || got["loose.txt"].GetUnstaged() != untracked {
		t.Errorf("files %v", st.Files)
	}
}

func TestStatusDetached(t *testing.T) {
	dir := repo(t)
	commit(t, dir, "first", map[string]string{"a": "a"})
	gitT(t, dir, "switch", "-q", "--detach")
	st, err := Status(ctx, dir)
	if err != nil {
		t.Fatal(err)
	}
	if st.Branch != "" || st.Head == "" || len(st.Files) != 0 {
		t.Errorf("status %v", st)
	}
}

func TestStatusNotRepository(t *testing.T) {
	t.Setenv("GIT_CONFIG_GLOBAL", os.DevNull)
	st, err := Status(ctx, t.TempDir())
	if err != nil || !proto.Equal(st, &nodev1.GitStatus{}) {
		t.Errorf("Status = %v, %v", st, err)
	}
}

// upstream makes a clone of a bare repository, the clone one commit ahead
// of its upstream and one behind. It returns the clone and the repository
// that pushed to the upstream.
func upstream(t *testing.T) (clone, pusher string) {
	t.Helper()
	first := repo(t)
	commit(t, first, "first", map[string]string{"a": "a"})
	bare := t.TempDir()
	gitT(t, bare, "init", "-q", "--bare", "-b", "main")
	gitT(t, first, "remote", "add", "origin", bare)
	gitT(t, first, "push", "-q", "origin", "main")
	clone = t.TempDir()
	gitT(t, clone, "clone", "-q", bare, ".")
	commit(t, first, "theirs", map[string]string{"b": "b"})
	gitT(t, first, "push", "-q", "origin", "main")
	commit(t, clone, "mine", map[string]string{"c": "c"})
	gitT(t, clone, "fetch", "-q")
	return clone, first
}

func TestStatusAheadBehind(t *testing.T) {
	clone, _ := upstream(t)
	st, err := Status(ctx, clone)
	if err != nil {
		t.Fatal(err)
	}
	if st.Upstream != "origin/main" || st.Ahead != 1 || st.Behind != 1 {
		t.Errorf("status %v", st)
	}
}

func TestParseStatus(t *testing.T) {
	out := "# branch.oid 0123456789abcdef0123456789abcdef01234567\x00" +
		"# branch.head feature/x\x00" +
		"# branch.upstream origin/feature/x\x00" +
		"# branch.ab +2 -3\x00" +
		"1 .M N... 100644 100644 100644 1111111 2222222 with space.txt\x00" +
		"1 MD N... 100644 100644 000000 1111111 2222222 gone.txt\x00" +
		"2 R. N... 100644 100644 100644 1111111 2222222 R100 new\nline.txt\x00old 中文.txt\x00" +
		"u UU N... 100644 100644 100644 100644 1111111 2222222 3333333 both changed.txt\x00" +
		"? 新 文件.txt\x00"
	st := &nodev1.GitStatus{}
	parseStatus([]byte(out), st)
	want := &nodev1.GitStatus{
		Branch: "feature/x", Upstream: "origin/feature/x", Ahead: 2, Behind: 3,
		Files: []*nodev1.GitFile{
			{Path: "with space.txt", Unstaged: modified},
			{Path: "gone.txt", Staged: modified, Unstaged: deleted},
			{Path: "new\nline.txt", FromPath: "old 中文.txt", Staged: renamed, Unstaged: unchanged},
			{Path: "both changed.txt", Staged: conflicted, Unstaged: conflicted},
			{Path: "新 文件.txt", Unstaged: untracked},
		},
	}
	if !proto.Equal(st, want) {
		t.Errorf("parsed %v\nwant %v", st, want)
	}
	stats := parseNumstat([]byte("3\t1\twith space.txt\x00-\t-\tpic.png\x00" + "2\t0\t\x00old 中文.txt\x00new\nline.txt\x00"))
	if s := stats["with space.txt"]; s.Insertions != 3 || s.Deletions != 1 {
		t.Errorf("with space.txt %v", s)
	}
	if !stats["pic.png"].GetBinary() || stats["new\nline.txt"].GetInsertions() != 2 || len(stats) != 3 {
		t.Errorf("stats %v", stats)
	}
}
