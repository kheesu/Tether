package git

import (
	"bytes"
	"context"
	"fmt"
	"io"
	"path/filepath"
	"strconv"
	"strings"

	nodev1 "github.com/kheesu/tether/server/gen/tether/node/v1"
	"github.com/kheesu/tether/server/node/target"
)

// maxCounted is how many untracked files have their lines counted; the
// others count 0.
const maxCounted = 200

// Status reads the state of the work tree dir lies in.
func Status(ctx context.Context, dir string) (*nodev1.GitStatus, error) {
	t, ok, err := find(ctx, dir)
	if err != nil || !ok {
		return &nodev1.GitStatus{}, err
	}
	st := &nodev1.GitStatus{Repository: true, Root: t.root, Prefix: t.prefix, Head: t.head}
	out, err := run(ctx, t.root, "status", "--porcelain=v2", "--branch", "-z", "--untracked-files=all")
	if err != nil {
		return nil, err
	}
	parseStatus(out, st)
	out, err = run(ctx, t.root, "diff", "--numstat", "-z", "--no-textconv", "-M", t.base(), "--")
	if err != nil {
		return nil, err
	}
	stats := parseNumstat(out)
	counted := 0
	for _, f := range st.Files {
		if f.Unstaged == nodev1.GitChange_GIT_CHANGE_UNTRACKED {
			if counted < maxCounted {
				f.Insertions, f.Binary = countLines(ctx, filepath.Join(t.root, f.Path))
				counted++
			}
		} else if s, ok := stats[f.Path]; ok {
			f.Insertions, f.Deletions, f.Binary = s.Insertions, s.Deletions, s.Binary
		}
		st.Insertions += f.Insertions
		st.Deletions += f.Deletions
	}
	return st, nil
}

// changes maps the letters of porcelain's XY field; "." is unchanged.
var changes = map[byte]nodev1.GitChange{
	'M': nodev1.GitChange_GIT_CHANGE_MODIFIED,
	'T': nodev1.GitChange_GIT_CHANGE_TYPE_CHANGED,
	'A': nodev1.GitChange_GIT_CHANGE_ADDED,
	'D': nodev1.GitChange_GIT_CHANGE_DELETED,
	'R': nodev1.GitChange_GIT_CHANGE_RENAMED,
	'C': nodev1.GitChange_GIT_CHANGE_COPIED,
}

// parseStatus reads the output of
// `git status --porcelain=v2 --branch -z` into st.
func parseStatus(out []byte, st *nodev1.GitStatus) {
	records := strings.Split(string(out), "\x00")
	for i := 0; i < len(records); i++ {
		rec := records[i]
		if rec == "" {
			continue
		}
		switch rec[0] {
		case '#':
			key, value, _ := strings.Cut(rec[2:], " ")
			switch key {
			case "branch.head":
				if value != "(detached)" {
					st.Branch = value
				}
			case "branch.upstream":
				st.Upstream = value
			case "branch.ab":
				fmt.Sscanf(value, "+%d -%d", &st.Ahead, &st.Behind)
			}
		case '1':
			f := strings.SplitN(rec, " ", 9)
			st.Files = append(st.Files, changed(f[8], f[1]))
		case '2':
			// The path before the rename is the next record.
			f := strings.SplitN(rec, " ", 10)
			file := changed(f[9], f[1])
			i++
			file.FromPath = records[i]
			st.Files = append(st.Files, file)
		case 'u':
			f := strings.SplitN(rec, " ", 11)
			st.Files = append(st.Files, &nodev1.GitFile{Path: f[10], Staged: nodev1.GitChange_GIT_CHANGE_CONFLICTED, Unstaged: nodev1.GitChange_GIT_CHANGE_CONFLICTED})
		case '?':
			st.Files = append(st.Files, &nodev1.GitFile{Path: rec[2:], Unstaged: nodev1.GitChange_GIT_CHANGE_UNTRACKED})
		}
	}
}

func changed(path, xy string) *nodev1.GitFile {
	return &nodev1.GitFile{Path: path, Staged: changes[xy[0]], Unstaged: changes[xy[1]]}
}

// parseNumstat reads the output of `git diff --numstat -z` by path, after
// renames.
func parseNumstat(out []byte) map[string]*nodev1.GitFile {
	stats := make(map[string]*nodev1.GitFile)
	records := strings.Split(string(out), "\x00")
	for i := 0; i < len(records)-1; i++ {
		ins, rest, _ := strings.Cut(records[i], "\t")
		del, path, _ := strings.Cut(rest, "\t")
		if path == "" {
			// A rename: the paths before and after are the next records.
			path = records[i+2]
			i += 2
		}
		s := &nodev1.GitFile{Binary: ins == "-"}
		if !s.Binary {
			s.Insertions, s.Deletions = atoi32(ins), atoi32(del)
		}
		stats[path] = s
	}
	return stats
}

func atoi32(s string) int32 {
	n, _ := strconv.ParseInt(s, 10, 32)
	return int32(n)
}

// countLines counts the lines of an untracked file, as git would add them; a
// file holding a NUL is binary. A file that is gone, unreadable or not
// regular since git listed it counts 0.
func countLines(ctx context.Context, path string) (lines int32, binary bool) {
	fsys := target.FromContext(ctx).FS()
	info, err := fsys.Lstat(ctx, path)
	if err != nil || !info.Mode().IsRegular() {
		return 0, false
	}
	f, err := fsys.Open(ctx, path)
	if err != nil {
		return 0, false
	}
	defer f.Close()
	buf := make([]byte, 32<<10)
	var last byte
	for {
		n, err := f.Read(buf)
		if bytes.IndexByte(buf[:n], 0) >= 0 {
			return 0, true
		}
		lines += int32(bytes.Count(buf[:n], []byte{'\n'}))
		if n > 0 {
			last = buf[n-1]
		}
		if err == io.EOF {
			break
		}
		if err != nil {
			return 0, false
		}
	}
	// last is 0 only in an empty file: a NUL made it binary.
	if last != 0 && last != '\n' {
		lines++
	}
	return lines, false
}
