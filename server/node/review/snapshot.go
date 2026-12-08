package review

import (
	"errors"
	"io/fs"
	"path"
	"strings"

	"github.com/kheesu/tether/server/node/target"
)

// Package-level snapshot limits so tests can override them.
var (
	maxSnapshotFiles    = 5000
	maxSnapshotFileSize = int64(1 << 20)
)

var errTooLarge = errors.New("directory exceeds snapshot limits")

var builtinIgnored = map[string]bool{
	".git":         true,
	"node_modules": true,
	"target":       true,
	".venv":        true,
	"dist":         true,
	"build":        true,
}

type ignoreRule struct {
	pattern  string
	dirOnly  bool
	anchored bool
	negated  bool
}

func parseGitignore(data []byte) []ignoreRule {
	var rules []ignoreRule
	for line := range strings.SplitSeq(string(data), "\n") {
		line = strings.TrimSuffix(line, "\r")
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		r := ignoreRule{}
		if strings.HasPrefix(line, "!") {
			r.negated = true
			line = line[1:]
		}
		if strings.HasSuffix(line, "/") {
			r.dirOnly = true
			line = strings.TrimSuffix(line, "/")
		}
		if strings.HasPrefix(line, "/") {
			r.anchored = true
			line = line[1:]
		}
		if line == "" {
			continue
		}
		if strings.Contains(line, "/") {
			r.anchored = true
		}
		r.pattern = line
		rules = append(rules, r)
	}
	return rules
}

func (r ignoreRule) match(rel string, isDir bool) bool {
	if r.dirOnly && !isDir {
		return false
	}
	if r.anchored {
		return matchGlob(r.pattern, rel)
	}
	return matchGlob(r.pattern, path.Base(rel)) || matchGlob(r.pattern, rel)
}

// matchGlob matches pattern against name, supporting "**" path segments in
// addition to path.Match wildcards.
func matchGlob(pattern, name string) bool {
	if !strings.Contains(pattern, "**") {
		ok, _ := path.Match(pattern, name)
		return ok
	}
	return matchSegments(strings.Split(pattern, "/"), strings.Split(name, "/"))
}

func matchSegments(pat, seg []string) bool {
	for len(pat) > 0 {
		if pat[0] == "**" {
			pat = pat[1:]
			if len(pat) == 0 {
				return true
			}
			for i := 0; i <= len(seg); i++ {
				if matchSegments(pat, seg[i:]) {
					return true
				}
			}
			return false
		}
		if len(seg) == 0 {
			return false
		}
		ok, _ := path.Match(pat[0], seg[0])
		if !ok {
			return false
		}
		pat, seg = pat[1:], seg[1:]
	}
	return len(seg) == 0
}

// isIgnored checks rules from ancestor directories in order (root down to the
// entry's parent); the last matching rule decides.
func isIgnored(rulesByDir map[string][]ignoreRule, rel string, isDir bool) bool {
	var dirs []string
	for d := path.Dir(rel); ; d = path.Dir(d) {
		dirs = append(dirs, d)
		if d == "." {
			break
		}
	}
	ignored := false
	for i := len(dirs) - 1; i >= 0; i-- {
		base := dirs[i]
		sub := rel
		if base != "." {
			sub = strings.TrimPrefix(rel, base+"/")
		}
		for _, r := range rulesByDir[base] {
			if r.match(sub, isDir) {
				ignored = !r.negated
			}
		}
	}
	return ignored
}

// walkSnapshot reads the files of dir that neither builtinIgnored nor a
// .gitignore leaves out. It fails with errTooLarge past maxSnapshotFiles
// files or a file past maxSnapshotFileSize.
func walkSnapshot(t target.Target, dir string) (map[string][]byte, error) {
	root, err := t.OpenRoot(dir)
	if err != nil {
		return nil, err
	}
	defer root.Close()

	rules := make(map[string][]ignoreRule)
	snap := make(map[string][]byte)
	err = fs.WalkDir(root.FS(), ".", func(p string, d fs.DirEntry, err error) error {
		switch {
		case err != nil:
			return nil
		case p != "." && ignored(rules, p, d.IsDir()):
			if d.IsDir() {
				return fs.SkipDir
			}
			return nil
		case d.IsDir():
			readIgnore(root, rules, p)
			return nil
		case !d.Type().IsRegular():
			return nil
		case len(snap) >= maxSnapshotFiles:
			return errTooLarge
		}
		info, err := d.Info()
		if err != nil {
			return nil
		}
		if info.Size() > maxSnapshotFileSize {
			return errTooLarge
		}
		data, err := root.ReadFile(p)
		if err != nil {
			return nil
		}
		snap[p] = data
		return nil
	})
	if err != nil {
		return nil, err
	}
	return snap, nil
}

// ignored reports whether walkSnapshot leaves out p, a directory when dir,
// given the rules of p's ancestors.
func ignored(rules map[string][]ignoreRule, p string, dir bool) bool {
	return builtinIgnored[path.Base(p)] || isIgnored(rules, p, dir)
}

// readIgnore reads the rules of dir's .gitignore, if it has one.
func readIgnore(root target.Root, rules map[string][]ignoreRule, dir string) {
	if gi, err := root.ReadFile(path.Join(dir, ".gitignore")); err == nil {
		rules[dir] = parseGitignore(gi)
	}
}

// snapshotIgnored reports whether walkSnapshot leaves out rel, a file: it or
// one of its directories is ignored.
func snapshotIgnored(root target.Root, rel string) bool {
	rules := make(map[string][]ignoreRule)
	readIgnore(root, rules, ".")
	segs := strings.Split(rel, "/")
	for i := range segs {
		p := strings.Join(segs[:i+1], "/")
		dir := i < len(segs)-1
		if ignored(rules, p, dir) {
			return true
		}
		if dir {
			readIgnore(root, rules, p)
		}
	}
	return false
}
