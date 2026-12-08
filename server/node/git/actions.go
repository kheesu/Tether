package git

import (
	"bytes"
	"cmp"
	"context"
	"path/filepath"
	"strings"

	"connectrpc.com/connect/v2"

	nodev1 "github.com/kheesu/tether/server/gen/tether/node/v1"
	"github.com/kheesu/tether/server/node/target"

	"github.com/kheesu/tether/server/internal/l10n"
)

// runWrite executes a mutating git command in dir (allowing index locks).
func runWrite(ctx context.Context, dir string, stdin []byte, args ...string) ([]byte, error) {
	spec := target.ExecSpec{
		Argv: append([]string{"git", "-c", "core.quotepath=false", "-c", "color.ui=false"}, args...),
		Dir:  dir,
		Env:  []string{"GIT_TERMINAL_PROMPT=0", "GIT_LITERAL_PATHSPECS=1", "LC_ALL=C"},
	}
	if len(stdin) > 0 {
		spec.Stdin = bytes.NewReader(stdin)
	}
	var stdout, stderr bytes.Buffer
	spec.Stdout, spec.Stderr = &stdout, &stderr
	if err := runGit(ctx, spec); err != nil {
		msg := strings.ToValidUTF8(cmp.Or(strings.TrimSpace(stderr.String()), strings.TrimSpace(stdout.String()), err.Error()), "\uFFFD")
		return stdout.Bytes(), connect.NewError(connect.CodeFailedPrecondition, msg).WithCause(err)
	}
	return stdout.Bytes(), nil
}

func validateRelPaths(root string, paths []string) ([]string, error) {
	cleanRoot := filepath.Clean(root)
	out := make([]string, 0, len(paths))
	for _, p := range paths {
		p = strings.TrimSpace(p)
		if p == "" {
			continue
		}
		if filepath.IsAbs(p) || strings.HasPrefix(p, "-") {
			return nil, connect.Errorf(connect.CodeInvalidArgument, l10n.T("Invalid path %q"), p)
		}
		cleaned := filepath.Clean(p)
		if cleaned == "." || cleaned == ".." || strings.HasPrefix(cleaned, ".."+string(filepath.Separator)) {
			return nil, connect.Errorf(connect.CodeInvalidArgument, l10n.T("Path outside the allowed area %q"), p)
		}
		joined := filepath.Join(cleanRoot, cleaned)
		rel, err := filepath.Rel(cleanRoot, joined)
		if err != nil || !filepath.IsLocal(rel) {
			return nil, connect.Errorf(connect.CodeInvalidArgument, l10n.T("Path outside the allowed area %q"), p)
		}
		out = append(out, filepath.ToSlash(cleaned))
	}
	return out, nil
}

// Stage stages files, all changes, or a unified diff patch into the git index.
func Stage(ctx context.Context, dir string, paths []string, all bool, patch string) (*nodev1.GitStatus, error) {
	wt, ok, err := find(ctx, dir)
	if err != nil {
		return nil, err
	}
	if !ok {
		return nil, connect.NewError(connect.CodeFailedPrecondition, l10n.T("The directory isn't in a git repository"))
	}
	switch {
	case patch != "":
		if _, err := runWrite(ctx, wt.root, []byte(patch), "apply", "--cached", "--unidiff-zero", "--whitespace=nowarn", "-"); err != nil {
			return nil, err
		}
	case all:
		if _, err := runWrite(ctx, wt.root, nil, "add", "-A"); err != nil {
			return nil, err
		}
	default:
		clean, err := validateRelPaths(wt.root, paths)
		if err != nil {
			return nil, err
		}
		if len(clean) == 0 {
			return nil, connect.NewError(connect.CodeInvalidArgument, l10n.T("No files given to stage"))
		}
		args := append([]string{"add", "-A", "--"}, clean...)
		if _, err := runWrite(ctx, wt.root, nil, args...); err != nil {
			return nil, err
		}
	}
	return Status(ctx, dir)
}

// Unstage unstages files, all staged changes, or reverse-applies a patch from the index.
func Unstage(ctx context.Context, dir string, paths []string, all bool, patch string) (*nodev1.GitStatus, error) {
	wt, ok, err := find(ctx, dir)
	if err != nil {
		return nil, err
	}
	if !ok {
		return nil, connect.NewError(connect.CodeFailedPrecondition, l10n.T("The directory isn't in a git repository"))
	}
	switch {
	case patch != "":
		if _, err := runWrite(ctx, wt.root, []byte(patch), "apply", "--cached", "--reverse", "--unidiff-zero", "--whitespace=nowarn", "-"); err != nil {
			return nil, err
		}
	case all:
		if wt.head == "" {
			if _, err := runWrite(ctx, wt.root, nil, "rm", "-r", "--cached", "--ignore-unmatch", "."); err != nil {
				return nil, err
			}
		} else {
			if _, err := runWrite(ctx, wt.root, nil, "reset", "HEAD", "--"); err != nil {
				return nil, err
			}
		}
	default:
		clean, err := validateRelPaths(wt.root, paths)
		if err != nil {
			return nil, err
		}
		if len(clean) == 0 {
			return nil, connect.NewError(connect.CodeInvalidArgument, l10n.T("No files given to unstage"))
		}
		if wt.head == "" {
			args := append([]string{"rm", "-r", "--cached", "--ignore-unmatch", "--"}, clean...)
			if _, err := runWrite(ctx, wt.root, nil, args...); err != nil {
				return nil, err
			}
		} else {
			args := append([]string{"reset", "HEAD", "--"}, clean...)
			if _, err := runWrite(ctx, wt.root, nil, args...); err != nil {
				return nil, err
			}
		}
	}
	return Status(ctx, dir)
}

// Discard restores tracked files to index/HEAD and removes untracked files.
func Discard(ctx context.Context, dir string, paths []string) (*nodev1.GitStatus, error) {
	wt, ok, err := find(ctx, dir)
	if err != nil {
		return nil, err
	}
	if !ok {
		return nil, connect.NewError(connect.CodeFailedPrecondition, l10n.T("The directory isn't in a git repository"))
	}
	clean, err := validateRelPaths(wt.root, paths)
	if err != nil {
		return nil, err
	}
	if len(clean) == 0 {
		return nil, connect.NewError(connect.CodeInvalidArgument, l10n.T("No files given to discard changes to"))
	}
	st, err := Status(ctx, dir)
	if err != nil {
		return nil, err
	}
	untracked := make(map[string]bool)
	for _, f := range st.Files {
		if f.Unstaged == nodev1.GitChange_GIT_CHANGE_UNTRACKED && f.Staged == nodev1.GitChange_GIT_CHANGE_UNSPECIFIED {
			untracked[f.Path] = true
		}
	}
	var tracked []string
	for _, p := range clean {
		if untracked[p] {
			if err := target.FromContext(ctx).FS().RemoveAll(ctx, filepath.Join(wt.root, filepath.FromSlash(p))); err != nil {
				return nil, connect.Errorf(connect.CodeInternal, l10n.T("Couldn't delete the untracked file %s: %v"), p, err)
			}
		} else {
			tracked = append(tracked, p)
		}
	}
	if len(tracked) > 0 {
		args := append([]string{"checkout", "--"}, tracked...)
		if _, err := runWrite(ctx, wt.root, nil, args...); err != nil {
			// If a file was newly added to the index and deleted/modified, unstage then remove.
			if wt.head != "" {
				if _, rerr := runWrite(ctx, wt.root, nil, append([]string{"checkout", "HEAD", "--"}, tracked...)...); rerr != nil {
					return nil, err
				}
			} else {
				return nil, err
			}
		}
	}
	return Status(ctx, dir)
}

// Commit creates a commit from currently staged changes.
func Commit(ctx context.Context, dir, message string, amend bool) (*nodev1.Commit, *nodev1.GitStatus, error) {
	wt, ok, err := find(ctx, dir)
	if err != nil {
		return nil, nil, err
	}
	if !ok {
		return nil, nil, connect.NewError(connect.CodeFailedPrecondition, l10n.T("The directory isn't in a git repository"))
	}
	msg := strings.TrimSpace(message)
	if msg == "" && !amend {
		return nil, nil, connect.NewError(connect.CodeInvalidArgument, l10n.T("The commit message can't be empty"))
	}
	args := []string{"commit"}
	if amend {
		args = append(args, "--amend")
		if msg == "" {
			args = append(args, "--no-edit")
		} else {
			args = append(args, "-m", msg)
		}
	} else {
		args = append(args, "-m", msg)
	}
	if _, err := runWrite(ctx, wt.root, nil, args...); err != nil {
		return nil, nil, err
	}
	commits, _, err := Commits(ctx, dir, "HEAD", false, 1, 0)
	if err != nil {
		return nil, nil, err
	}
	var head *nodev1.Commit
	if len(commits) > 0 {
		head = commits[0]
	}
	st, err := Status(ctx, dir)
	if err != nil {
		return nil, nil, err
	}
	return head, st, nil
}

// Push pushes the current branch to its upstream (or sets upstream on origin).
func Push(ctx context.Context, dir string, setUpstream bool) (string, *nodev1.GitStatus, error) {
	wt, ok, err := find(ctx, dir)
	if err != nil {
		return "", nil, err
	}
	if !ok {
		return "", nil, connect.NewError(connect.CodeFailedPrecondition, l10n.T("The directory isn't in a git repository"))
	}
	args := []string{"push"}
	if setUpstream {
		st, serr := Status(ctx, dir)
		if serr == nil && st.Branch != "" {
			args = append(args, "-u", "origin", st.Branch)
		}
	}
	out, err := runWrite(ctx, wt.root, nil, args...)
	if err != nil {
		return "", nil, err
	}
	st, err := Status(ctx, dir)
	if err != nil {
		return "", nil, err
	}
	return strings.TrimSpace(string(out)), st, nil
}
