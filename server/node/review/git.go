package review

import (
	"bytes"
	"cmp"
	"context"
	"errors"
	"io"
	"os/exec"
	"strconv"
	"strings"

	"connectrpc.com/connect/v2"

	nodev1 "github.com/kheesu/tether/server/gen/tether/node/v1"
	"github.com/kheesu/tether/server/node/target"
)

// emptyTree is git's tree without files, used before the first commit.
const emptyTree = "4b825dc642cb6eb9a060e54bf8d69288fbee4904"

// git runs git in dir, writing its output to stdout. It takes no optional
// locks and ignores permission bits but keeps the user's line-ending
// configuration (core.autocrlf, .gitattributes), so that diffs and
// cat-file --filters match the files' form on disk. Paths are relative to dir.
func git(ctx context.Context, dir string, stdout io.Writer, args ...string) error {
	var stderr bytes.Buffer
	p, err := target.FromContext(ctx).Start(ctx, target.ExecSpec{
		Argv:   append([]string{"git", "-c", "core.fileMode=false"}, args...),
		Dir:    dir,
		Env:    []string{"GIT_OPTIONAL_LOCKS=0", "LC_ALL=C"},
		Stdout: stdout,
		Stderr: &stderr,
	})
	if err == nil {
		err = p.Wait()
	}
	if err != nil {
		msg := strings.ToValidUTF8(strings.TrimSpace(stderr.String()), "\uFFFD")
		return connect.NewError(connect.CodeFailedPrecondition, cmp.Or(msg, err.Error())).WithCause(err)
	}
	return nil
}

func runGit(ctx context.Context, dir string, args ...string) (string, error) {
	var out strings.Builder
	err := git(ctx, dir, &out, args...)
	return out.String(), err
}

func exitCode(err error) int { return target.ExitCode(err) }

// findGit gives HEAD of the git work tree holding dir, "" before the first
// commit. isGit is false when dir lies in no work tree or its machine has no
// git (127 from the shell of another machine).
func findGit(ctx context.Context, dir string) (head string, isGit bool, err error) {
	out, err := runGit(ctx, dir, "rev-parse", "--show-toplevel", "--verify", "-q", "HEAD")
	switch {
	case errors.Is(err, exec.ErrNotFound) || exitCode(err) == 127 || exitCode(err) == 128:
		return "", false, nil
	case exitCode(err) == 1: // no commit yet
		return "", true, nil
	case err != nil:
		return "", false, err
	}
	_, head, _ = strings.Cut(out, "\n")
	return strings.TrimSpace(head), true, nil
}

// commitExists reports whether dir's repository still holds commit; a git
// that fails is an error, not a missing commit.
func commitExists(ctx context.Context, dir, commit string) (bool, error) {
	if commit == "" {
		return true, nil
	}
	_, err := runGit(ctx, dir, "rev-parse", "--verify", "-q", commit+"^{commit}")
	if exitCode(err) == 1 {
		return false, nil
	}
	return err == nil, err
}

// diffEntry is how git finds a file changed since a commit.
type diffEntry struct {
	kind           nodev1.FileChangeKind
	srcOID         string
	added, removed int32
	binary         bool
}

// gitDiff tells how the files git tracks in dir differ on disk from commit.
// Submodules are left out.
func gitDiff(ctx context.Context, dir, commit string) (map[string]*diffEntry, error) {
	out, err := runGit(ctx, dir, "diff", "--raw", "--numstat", "-z", "--no-renames", "--no-textconv", "--relative", cmp.Or(commit, emptyTree))
	if err != nil {
		return nil, err
	}
	diff := make(map[string]*diffEntry)
	recs := strings.Split(out, "\x00")
	for i := 0; i < len(recs)-1; i++ {
		if meta, ok := strings.CutPrefix(recs[i], ":"); ok {
			// The source and destination modes and objects and the status,
			// then the path.
			f := strings.Fields(meta)
			i++
			if f[0] == "160000" || f[1] == "160000" {
				continue
			}
			e := &diffEntry{kind: nodev1.FileChangeKind_FILE_CHANGE_KIND_UPDATE, srcOID: f[2]}
			switch {
			case f[0] == "000000":
				e.kind = nodev1.FileChangeKind_FILE_CHANGE_KIND_ADD
			case f[1] == "000000":
				e.kind = nodev1.FileChangeKind_FILE_CHANGE_KIND_DELETE
			}
			diff[recs[i]] = e
			continue
		}
		// Lines added and removed ("-" for a binary file), then the path.
		added, rest, _ := strings.Cut(recs[i], "\t")
		removed, p, _ := strings.Cut(rest, "\t")
		if e := diff[p]; e != nil {
			a, _ := strconv.Atoi(added)
			r, _ := strconv.Atoi(removed)
			e.added, e.removed, e.binary = int32(a), int32(r), added == "-"
		}
	}
	return diff, nil
}

// gitUntracked lists the files in dir git neither tracks nor ignores.
func gitUntracked(ctx context.Context, dir string) ([]string, error) {
	out, err := runGit(ctx, dir, "ls-files", "--others", "--exclude-standard", "-z")
	if err != nil {
		return nil, err
	}
	paths := strings.Split(out, "\x00")
	return paths[:len(paths)-1], nil
}

// catFile reads at most limit bytes of rel as commit holds it, in the form a
// checkout writes it to disk (git cat-file --filters).
func catFile(ctx context.Context, dir, commit, rel string, limit int64) ([]byte, bool, error) {
	if commit == "" {
		return nil, false, nil
	}
	out := &cappedBuf{limit: limit}
	err := git(ctx, dir, out, "cat-file", "--filters", commit+":./"+rel)
	switch {
	case out.full:
		return out.Bytes(), true, nil
	case exitCode(err) == 128: // the commit lacks rel
		return nil, false, nil
	}
	return out.Bytes(), err == nil, err
}

// cappedBuf keeps the first limit bytes written to it and fails the write
// that goes past them.
type cappedBuf struct {
	bytes.Buffer
	limit int64
	full  bool
}

var errCapped = errors.New("capped")

func (c *cappedBuf) Write(b []byte) (int, error) {
	if room := c.limit - int64(c.Len()); int64(len(b)) > room {
		c.full = true
		c.Buffer.Write(b[:room])
		return int(room), errCapped
	}
	return c.Buffer.Write(b)
}
