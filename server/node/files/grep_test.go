package files

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"connectrpc.com/connect/v2"

	nodev1 "github.com/1molchuan/trizano/server/gen/trizano/node/v1"
)

func matchPaths(res *nodev1.SearchContentResponse) []string {
	out := make([]string, len(res.Files))
	for i, f := range res.Files {
		out[i] = f.Path
	}
	return out
}

func countRanges(res *nodev1.SearchContentResponse) int {
	n := 0
	for _, f := range res.Files {
		for _, m := range f.Matches {
			n += len(m.Ranges)
		}
	}
	return n
}

func TestSearchContentModes(t *testing.T) {
	dir := workspace(t, map[string]string{
		"a.go":   "package main\nfunc Foo() { fooBar(); foo() }\n// FOO and 中文 foo\n",
		"b.txt":  "alpha foo beta\r\nfoo_bar\r\nFOO\r\n",
		"zh.txt": "前缀 工作区 后缀\n工作区\n",
	})
	var x Index
	ctx := context.Background()

	// Literal, case-insensitive (default).
	res, err := x.SearchContent(ctx, dir, GrepOptions{Query: "foo"})
	if err != nil {
		t.Fatal(err)
	}
	if got := matchPaths(res); !slices.Equal(got, []string{"a.go", "b.txt"}) || res.Truncated {
		t.Fatalf("literal files = %v truncated=%v", got, res.Truncated)
	}
	// Check exact UTF-8 byte ranges on line 3 of a.go ("// FOO and 中文 foo").
	line3 := res.Files[0].Matches[1]
	if line3.Line != 3 || len(line3.Ranges) != 2 {
		t.Fatalf("a.go line 3 = %v", line3)
	}
	for _, r := range line3.Ranges {
		if got := strings.ToLower(line3.Text[r.Start:r.End]); got != "foo" {
			t.Errorf("range %v -> %q, want foo", r, got)
		}
	}

	// Case-sensitive.
	res, err = x.SearchContent(ctx, dir, GrepOptions{Query: "FOO", CaseSensitive: true})
	if err != nil {
		t.Fatal(err)
	}
	if countRanges(res) != 2 {
		t.Errorf("case-sensitive FOO hits = %d, want 2 (%v)", countRanges(res), res.Files)
	}

	// Whole-word literal.
	res, err = x.SearchContent(ctx, dir, GrepOptions{Query: "foo", WholeWord: true})
	if err != nil {
		t.Fatal(err)
	}
	// a.go: Foo, foo, FOO, foo (4; fooBar skipped). b.txt: foo, FOO (2; foo_bar skipped).
	if countRanges(res) != 6 {
		t.Errorf("whole-word literal hits = %d, want 6 (%v)", countRanges(res), res.Files)
	}

	// Regex with anchors (including CRLF in b.txt) and whole-word regex.
	res, err = x.SearchContent(ctx, dir, GrepOptions{Query: `^FOO$`, Regex: true, CaseSensitive: true})
	if err != nil {
		t.Fatal(err)
	}
	if got := matchPaths(res); !slices.Equal(got, []string{"b.txt"}) || len(res.Files[0].Matches) != 1 || res.Files[0].Matches[0].Line != 3 {
		t.Errorf("regex ^FOO$ = %v", res.Files)
	}
	res, err = x.SearchContent(ctx, dir, GrepOptions{Query: `foo|alpha`, Regex: true, WholeWord: true})
	if err != nil {
		t.Fatal(err)
	}
	// 6 whole-word foo/FOO + 1 alpha = 7.
	if countRanges(res) != 7 {
		t.Errorf("whole-word regex hits = %d, want 7 (%v)", countRanges(res), res.Files)
	}

	// Non-ASCII literal.
	res, err = x.SearchContent(ctx, dir, GrepOptions{Query: "工作区"})
	if err != nil {
		t.Fatal(err)
	}
	if got := matchPaths(res); !slices.Equal(got, []string{"zh.txt"}) || countRanges(res) != 2 {
		t.Errorf("non-ASCII search = %v", res.Files)
	}
	m0 := res.Files[0].Matches[0]
	if got := m0.Text[m0.Ranges[0].Start:m0.Ranges[0].End]; got != "工作区" {
		t.Errorf("non-ASCII slice = %q, want 工作区", got)
	}
}

func TestSearchContentGlobs(t *testing.T) {
	dir := workspace(t, map[string]string{
		"main.go":         "needle\n",
		"src/a.go":        "needle\n",
		"src/a_test.go":   "needle\n",
		"src/sub/b.ts":    "needle\n",
		"gen/model.pb.go": "needle\n",
		"docs/readme.md":  "needle\n",
	})
	var x Index
	ctx := context.Background()

	for _, tc := range []struct {
		name, inc, exc string
		want           []string
	}{
		{"ext", "*.go", "", []string{"gen/model.pb.go", "main.go", "src/a.go", "src/a_test.go"}},
		{"multi-ext", "*.ts, *.md", "", []string{"docs/readme.md", "src/sub/b.ts"}},
		{"dir-and-exclude", "src/**", "*_test.go", []string{"src/a.go", "src/sub/b.ts"}},
		{"exclude-dir-and-pb", "", "gen/, *_test.go, *.md", []string{"main.go", "src/a.go", "src/sub/b.ts"}},
		{"shallow-slash", "src/*.go", "", []string{"src/a.go", "src/a_test.go"}},
	} {
		res, err := x.SearchContent(ctx, dir, GrepOptions{Query: "needle", IncludeGlob: tc.inc, ExcludeGlob: tc.exc})
		if err != nil {
			t.Fatalf("%s: %v", tc.name, err)
		}
		if got := matchPaths(res); !slices.Equal(got, tc.want) {
			t.Errorf("%s: got %v, want %v", tc.name, got, tc.want)
		}
	}
}

func TestSearchContentSkipsIgnoredBinaryAndLarge(t *testing.T) {
	dir := workspace(t, map[string]string{
		".gitignore":        "ignored_dir/\nnode_modules/\n*.log\n",
		"ok.txt":            "needle\n",
		"ignored.log":       "needle\n",
		"ignored_dir/x.txt": "needle\n",
		"node_modules/m.js": "needle\n",
		"bin.dat":           "needle\x00binary",
		"badutf8.txt":       "needle \xff\xfe",
		"huge.txt":          "needle\n" + strings.Repeat("a", MaxText),
	})
	gitInit(t, dir)
	if out, err := git(context.Background(), dir, nil, "add", ".gitignore", "ok.txt"); err != nil {
		t.Fatalf("%v\n%s", err, out)
	}
	// Escaping symlink must not be read.
	outside := filepath.Join(t.TempDir(), "secret.txt")
	if err := os.WriteFile(outside, []byte("needle\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(outside, filepath.Join(dir, "escape.txt")); err != nil {
		t.Fatal(err)
	}

	var x Index
	res, err := x.SearchContent(context.Background(), dir, GrepOptions{Query: "needle"})
	if err != nil {
		t.Fatal(err)
	}
	if got := matchPaths(res); !slices.Equal(got, []string{"ok.txt"}) {
		t.Errorf("git repo: got %v, want [ok.txt]", got)
	}

	// Non-git directory skips .git and node_modules.
	plain := workspace(t, map[string]string{
		"ok.txt":            "needle\n",
		".git/config":       "needle\n",
		"node_modules/m.js": "needle\n",
	})
	res, err = x.SearchContent(context.Background(), plain, GrepOptions{Query: "needle"})
	if err != nil {
		t.Fatal(err)
	}
	if got := matchPaths(res); !slices.Equal(got, []string{"ok.txt"}) {
		t.Errorf("non-git walk: got %v, want [ok.txt]", got)
	}
}

func TestSearchContentTruncationAndInvalidRegex(t *testing.T) {
	files := make(map[string]string, 10)
	for i := range 10 {
		files[fmt.Sprintf("f%02d.txt", i)] = "hit one\nhit two\n"
	}
	dir := workspace(t, files)
	var x Index
	ctx := context.Background()

	// Exact limit (20 hits total) is not truncated.
	res, err := x.SearchContent(ctx, dir, GrepOptions{Query: "hit", MaxMatches: 20})
	if err != nil {
		t.Fatal(err)
	}
	if countRanges(res) != 20 || res.Truncated {
		t.Errorf("exact limit: count=%d truncated=%v", countRanges(res), res.Truncated)
	}

	// Lower limit truncates cleanly at max_matches.
	res, err = x.SearchContent(ctx, dir, GrepOptions{Query: "hit", MaxMatches: 5})
	if err != nil {
		t.Fatal(err)
	}
	if countRanges(res) != 5 || !res.Truncated {
		t.Errorf("capped limit: count=%d truncated=%v", countRanges(res), res.Truncated)
	}

	// Invalid regex returns INVALID_ARGUMENT.
	if _, err := x.SearchContent(ctx, dir, GrepOptions{Query: "(unclosed", Regex: true}); connect.CodeOf(err) != connect.CodeInvalidArgument {
		t.Errorf("invalid regex err = %v, want InvalidArgument", err)
	}
}
