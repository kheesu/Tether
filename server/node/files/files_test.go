package files

import (
	"fmt"
	"maps"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"unicode/utf8"

	"connectrpc.com/connect/v2"

	nodev1 "github.com/kheesu/tether/server/gen/tether/node/v1"
)

// workspace makes a directory holding files, by slash-separated path.
func workspace(t *testing.T, files map[string]string) string {
	t.Helper()
	dir := t.TempDir()
	for name, content := range files {
		write(t, dir, name, content)
	}
	return dir
}

func write(t *testing.T, dir, name, content string) {
	t.Helper()
	p := filepath.Join(dir, filepath.FromSlash(name))
	if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(p, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
}

// gitInit makes dir a git work tree, apart from the user's git settings.
func gitInit(t *testing.T, dir string) {
	t.Helper()
	t.Setenv("GIT_CONFIG_GLOBAL", os.DevNull)
	t.Setenv("GIT_CONFIG_NOSYSTEM", "1")
	if out, err := exec.Command("git", "-C", dir, "init", "-q").CombinedOutput(); err != nil {
		t.Fatalf("git init: %v\n%s", err, out)
	}
}

func paths(infos []*nodev1.FileInfo) []string {
	var out []string
	for _, fi := range infos {
		out = append(out, fi.Path)
	}
	return out
}

func TestResolve(t *testing.T) {
	root := t.TempDir()
	for _, tc := range []struct {
		path, want string
	}{
		{"", "."},
		{".", "."},
		{"a/b", filepath.Join("a", "b")},
		{"a/./b/", filepath.Join("a", "b")},
		{"a/../b", "b"},
		{root, "."},
		{filepath.Join(root, "a", "b"), filepath.Join("a", "b")},
		{"../x", ""},
		{"a/../../x", ""},
		{"/etc/passwd", ""},
		{root + "x/y", ""},
	} {
		got, err := resolve(root, tc.path)
		if tc.want == "" {
			if connect.CodeOf(err) != connect.CodeInvalidArgument {
				t.Errorf("resolve(%q) = %q, %v; want InvalidArgument", tc.path, got, err)
			}
			continue
		}
		if err != nil || got != tc.want {
			t.Errorf("resolve(%q) = %q, %v; want %q", tc.path, got, err, tc.want)
		}
	}
}

func TestSymlinks(t *testing.T) {
	dir := workspace(t, map[string]string{"sub/file.txt": "inside"})
	for name, target := range map[string]string{"etc": "/etc", "passwd": "/etc/passwd", "inner": "sub/file.txt", "innerdir": "sub"} {
		if err := os.Symlink(target, filepath.Join(dir, name)); err != nil {
			t.Fatal(err)
		}
	}
	for _, p := range []string{"etc/passwd", "passwd", "etc"} {
		if _, err := Read(t.Context(), dir, p); connect.CodeOf(err) != connect.CodeInvalidArgument {
			t.Errorf("Read(%q): %v, want InvalidArgument", p, err)
		}
	}
	res, err := Read(t.Context(), dir, "inner")
	if err != nil || res.Text != "inside" || !res.File.Symlink {
		t.Errorf("Read(inner) = %v, %v", res, err)
	}
	if res, err := Read(t.Context(), dir, "innerdir/file.txt"); err != nil || res.Text != "inside" {
		t.Errorf("Read(innerdir/file.txt) = %v, %v", res, err)
	}

	list, err := List(t.Context(), dir, "")
	if err != nil {
		t.Fatal(err)
	}
	if want := []string{"innerdir", "sub", "etc", "inner", "passwd"}; !slices.Equal(paths(list.Entries), want) {
		t.Fatalf("entries %v, want %v", paths(list.Entries), want)
	}
	for _, e := range list.Entries {
		switch e.Path {
		case "etc", "passwd":
			if !e.Symlink || e.Directory || e.Size != 0 {
				t.Errorf("escaping link %v", e)
			}
		case "inner":
			if !e.Symlink || e.Size != int64(len("inside")) {
				t.Errorf("inner link %v", e)
			}
		case "innerdir":
			if !e.Symlink || !e.Directory {
				t.Errorf("inner directory link %v", e)
			}
		}
	}
	if _, err := List(t.Context(), dir, "etc"); connect.CodeOf(err) != connect.CodeInvalidArgument {
		t.Errorf("List(etc): %v, want InvalidArgument", err)
	}
}

func TestErrors(t *testing.T) {
	dir := workspace(t, map[string]string{"sub/a.txt": "a"})
	if _, err := Read(t.Context(), dir, "missing.txt"); connect.CodeOf(err) != connect.CodeNotFound {
		t.Errorf("Read(missing.txt): %v", err)
	}
	if _, err := Read(t.Context(), dir, "sub"); connect.CodeOf(err) != connect.CodeFailedPrecondition {
		t.Errorf("Read(sub): %v", err)
	}
	if _, err := List(t.Context(), dir, "sub/a.txt"); connect.CodeOf(err) != connect.CodeFailedPrecondition {
		t.Errorf("List(sub/a.txt): %v", err)
	}
	if _, err := List(t.Context(), dir, "missing"); connect.CodeOf(err) != connect.CodeNotFound {
		t.Errorf("List(missing): %v", err)
	}
}

func TestList(t *testing.T) {
	dir := workspace(t, map[string]string{"c.txt": "", "B.txt": "bb", "a.txt": "", "Zdir/x": "", "adir/y": ""})
	res, err := List(t.Context(), dir, filepath.Join(dir, "."))
	if err != nil {
		t.Fatal(err)
	}
	if want := []string{"adir", "Zdir", "a.txt", "B.txt", "c.txt"}; !slices.Equal(paths(res.Entries), want) || res.Truncated {
		t.Errorf("entries %v, truncated %v; want %v", paths(res.Entries), res.Truncated, want)
	}
	if res.Directory.Path != "" || !res.Directory.Directory {
		t.Errorf("directory %v", res.Directory)
	}
	if b := res.Entries[3]; b.Size != 2 || b.ModifyTime == nil || b.Ignored {
		t.Errorf("B.txt %v", b)
	}
	sub, err := List(t.Context(), dir, "adir")
	if err != nil || !slices.Equal(paths(sub.Entries), []string{"adir/y"}) || sub.Directory.Path != "adir" {
		t.Errorf("List(adir) = %v, %v", sub, err)
	}
}

func TestListTruncates(t *testing.T) {
	dir := t.TempDir()
	for i := range maxEntries + 1 {
		write(t, dir, fmt.Sprintf("f%04d", i), "")
	}
	write(t, dir, "zdir/x", "")
	res, err := List(t.Context(), dir, "")
	if err != nil {
		t.Fatal(err)
	}
	if len(res.Entries) != maxEntries || !res.Truncated {
		t.Fatalf("%d entries, truncated %v", len(res.Entries), res.Truncated)
	}
	if res.Entries[0].Path != "zdir" || res.Entries[maxEntries-1].Path != fmt.Sprintf("f%04d", maxEntries-2) {
		t.Errorf("first %s, last %s", res.Entries[0].Path, res.Entries[maxEntries-1].Path)
	}
}

func TestListIgnored(t *testing.T) {
	dir := workspace(t, map[string]string{".gitignore": "node_modules/\n*.log\n", "node_modules/x.js": "", "src/a.log": "", "src/a.go": "", "main.go": ""})
	gitInit(t, dir)
	res, err := List(t.Context(), dir, "")
	if err != nil {
		t.Fatal(err)
	}
	ignored := map[string]bool{}
	for _, e := range res.Entries {
		ignored[e.Path] = e.Ignored
	}
	if want := map[string]bool{".git": true, "node_modules": true, "src": false, ".gitignore": false, "main.go": false}; !maps.Equal(ignored, want) {
		t.Errorf("ignored %v, want %v", ignored, want)
	}
	sub, err := List(t.Context(), dir, "src")
	if err != nil {
		t.Fatal(err)
	}
	if e := sub.Entries; len(e) != 2 || e[0].Path != "src/a.go" || e[0].Ignored || !e[1].Ignored {
		t.Errorf("src entries %v", e)
	}
	// Outside a work tree nothing is ignored but .git.
	plain := workspace(t, map[string]string{".gitignore": "x\n", "x": ""})
	if res, err := List(t.Context(), plain, ""); err != nil || res.Entries[1].Ignored {
		t.Errorf("List outside a work tree = %v, %v", res, err)
	}
}

func TestRead(t *testing.T) {
	big := strings.Repeat("中", maxText/3+100)
	dir := workspace(t, map[string]string{
		"main.go":  "package main\n",
		"notes":    "plain words\n",
		"img.png":  "\x89PNG\r\n\x1a\n\x00\x00\x00\rIHDR",
		"nul.txt":  "abc\x00def",
		"bad.txt":  "\xff\xfe abc",
		"big.txt":  big,
		"exact.md": strings.Repeat("a", maxText),
	})
	for _, tc := range []struct {
		path            string
		binary, cut     bool
		mime, textStart string
	}{
		{path: "main.go", textStart: "package main"},
		{path: "notes", mime: "text/plain; charset=utf-8", textStart: "plain"},
		{path: "img.png", binary: true, mime: "image/png"},
		{path: "nul.txt", binary: true},
		{path: "bad.txt", binary: true},
		{path: "big.txt", cut: true, textStart: "中中"},
		{path: "exact.md", textStart: "aaa"},
	} {
		res, err := Read(t.Context(), dir, tc.path)
		if err != nil {
			t.Errorf("Read(%s): %v", tc.path, err)
			continue
		}
		if res.Binary != tc.binary || res.Truncated != tc.cut || !strings.HasPrefix(res.Text, tc.textStart) || tc.binary && res.Text != "" {
			t.Errorf("Read(%s): binary %v truncated %v text %.20q", tc.path, res.Binary, res.Truncated, res.Text)
		}
		if tc.mime != "" && res.MimeType != tc.mime {
			t.Errorf("Read(%s): mime %q, want %q", tc.path, res.MimeType, tc.mime)
		}
	}
	res, _ := Read(t.Context(), dir, "big.txt")
	if !utf8.ValidString(res.Text) || len(res.Text) != maxText-maxText%3 || res.File.Size != int64(len(big)) {
		t.Errorf("big.txt: %d bytes of text, size %d", len(res.Text), res.File.Size)
	}
}

func TestDetect(t *testing.T) {
	cut := []byte(strings.Repeat("中", 10))[:29]
	for _, tc := range []struct {
		name   string
		head   []byte
		cut    bool
		binary bool
	}{
		{"png", []byte("\x89PNG\r\n\x1a\n\x00\x00"), false, true},
		{"nul", []byte("text\x00text"), false, true},
		{"invalid", []byte("a\xffb"), false, true},
		{"text", []byte("héllo"), false, false},
		{"cut mid-character", cut, true, false},
		{"incomplete at the end of the file", cut, false, true},
	} {
		if got := isBinary(tc.head, tc.cut); got != tc.binary {
			t.Errorf("%s: binary %v", tc.name, got)
		}
	}
	if got := mimeType("x", []byte("\x89PNG\r\n\x1a\n")); got != "image/png" {
		t.Errorf("mime of a PNG without extension: %q", got)
	}
}

func TestWrite(t *testing.T) {
	dir := workspace(t, map[string]string{})

	// Create a new file in a nested directory.
	created, err := Write(t.Context(), dir, "sub/new.txt", "v1\n", "", false)
	if err != nil {
		t.Fatal(err)
	}
	if created.File.Path != "sub/new.txt" || created.Sha256 != SHA256([]byte("v1\n")) {
		t.Fatalf("created = %v", created)
	}
	// ReadFile returns the same sha256.
	got, err := Read(t.Context(), dir, "sub/new.txt")
	if err != nil || got.Sha256 != created.Sha256 || got.Text != "v1\n" {
		t.Fatalf("Read = %v, %v", got, err)
	}

	// Overwrite with matching expected_sha256 succeeds.
	updated, err := Write(t.Context(), dir, "sub/new.txt", "v2\n", created.Sha256, false)
	if err != nil {
		t.Fatal(err)
	}
	if updated.Sha256 != SHA256([]byte("v2\n")) {
		t.Fatalf("updated = %v", updated)
	}

	// Wrong expected_sha256 (or empty on existing file) fails with FAILED_PRECONDITION.
	if _, err := Write(t.Context(), dir, "sub/new.txt", "v3\n", created.Sha256, false); connect.CodeOf(err) != connect.CodeFailedPrecondition {
		t.Errorf("stale hash: %v, want FailedPrecondition", err)
	}
	if _, err := Write(t.Context(), dir, "sub/new.txt", "v3\n", "", false); connect.CodeOf(err) != connect.CodeFailedPrecondition {
		t.Errorf("empty hash on existing: %v, want FailedPrecondition", err)
	}

	// force bypasses expected_sha256 check.
	forced, err := Write(t.Context(), dir, "sub/new.txt", "v3\n", "wrong", true)
	if err != nil || forced.Sha256 != SHA256([]byte("v3\n")) {
		t.Fatalf("force write = %v, %v", forced, err)
	}
}
