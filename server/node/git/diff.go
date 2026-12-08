package git

import (
	"bytes"
	"context"
	"errors"
	"io/fs"
	"math"
	"path/filepath"
	"slices"
	"strings"

	"connectrpc.com/connect/v2"

	nodev1 "github.com/kheesu/tether/server/gen/tether/node/v1"
	"github.com/kheesu/tether/server/node/target"

	"github.com/kheesu/tether/server/internal/l10n"
)

// maxDiff is how long a patch gets; it is cut after the last whole file
// that fits. Git is stopped once it printed more.
const maxDiff = 4 << 20

// Diff makes a patch of the work tree dir lies in: the changes in scope, or
// the change a commit made.
func Diff(ctx context.Context, dir string, req *nodev1.GetGitDiffRequest) (*nodev1.GetGitDiffResponse, error) {
	t, err := requireWorkTree(ctx, dir)
	if err != nil {
		return nil, err
	}
	target, err := resolveDiffTarget(ctx, t, req.Commit, req.Scope, req.BaseRef)
	if err != nil {
		return nil, err
	}
	// The patch reads the same whatever the user configured: a/ and b/
	// prefixes, the files' own bytes.
	flags := []string{"--no-ext-diff", "--no-textconv", "--no-color", "--src-prefix=a/", "--dst-prefix=b/"}
	if req.IgnoreWhitespace {
		flags = append(flags, "-w")
	}
	paths := []string{"--"}
	if req.Path != "" {
		paths = append(paths, req.Path)
	}
	p := patch{seen: make(map[string]bool)}
	if target.isCommit {
		out, err := runCapped(ctx, t.root, maxDiff+1, slices.Concat([]string{"show", "--format=", "--patch", "-M"}, flags, []string{"--end-of-options", req.Commit}, paths)...)
		if err != nil {
			return nil, err
		}
		p.add(out)
		return p.response(), nil
	}
	out, err := runCapped(ctx, t.root, maxDiff+1, slices.Concat([]string{"diff", "-M"}, flags, target.scopeArgs, paths)...)
	if err != nil {
		return nil, err
	}
	p.add(out)
	if !target.includeUntracked || p.truncated {
		return p.response(), nil
	}
	out, err = untrackedDiff(ctx, t, maxDiff+1, flags, paths)
	if err != nil {
		return nil, err
	}
	p.add(out)
	return p.response(), nil
}

// DiffSummary lists the files and line counts a diff touches, in the same
// section order as Diff and without Diff's 4 MiB cap.
func DiffSummary(ctx context.Context, dir string, req *nodev1.GetGitDiffSummaryRequest) (*nodev1.GetGitDiffSummaryResponse, error) {
	t, err := requireWorkTree(ctx, dir)
	if err != nil {
		return nil, err
	}
	target, err := resolveDiffTarget(ctx, t, req.Commit, req.Scope, req.BaseRef)
	if err != nil {
		return nil, err
	}
	flags := []string{"--no-ext-diff", "--no-textconv", "--no-color"}
	if req.IgnoreWhitespace {
		flags = append(flags, "-w")
	}
	trackedArgs := func(mode string) []string {
		if target.isCommit {
			return slices.Concat([]string{"show", "--format=", "-M", mode, "-z"}, flags, []string{"--end-of-options", req.Commit, "--"})
		}
		return slices.Concat([]string{"diff", "-M", mode, "-z"}, flags, target.scopeArgs, []string{"--"})
	}
	numstatOut, err := run(ctx, t.root, trackedArgs("--numstat")...)
	if err != nil {
		return nil, err
	}
	statusOut, err := run(ctx, t.root, trackedArgs("--name-status")...)
	if err != nil {
		return nil, err
	}
	statusByPath := parseNameStatus(statusOut)
	res := &nodev1.GetGitDiffSummaryResponse{}
	seen := make(map[string]bool)
	for _, f := range parseNumstatOrdered(numstatOut) {
		ch, ok := statusByPath[f.Path]
		if !ok {
			continue
		}
		f.Change = ch
		seen[f.Path] = true
		res.Files = append(res.Files, f)
		res.Insertions += f.Insertions
		res.Deletions += f.Deletions
	}
	if !target.includeUntracked {
		return res, nil
	}
	untrackedOut, err := untrackedDiff(ctx, t, math.MaxInt, append([]string{"--numstat", "-z"}, flags...), []string{"--"})
	if err != nil {
		return nil, err
	}
	for _, f := range parseNumstatOrdered(untrackedOut) {
		if seen[f.Path] {
			continue
		}
		f.Change = nodev1.GitChange_GIT_CHANGE_UNTRACKED
		seen[f.Path] = true
		res.Files = append(res.Files, f)
		res.Insertions += f.Insertions
		res.Deletions += f.Deletions
	}
	return res, nil
}

func requireWorkTree(ctx context.Context, dir string) (workTree, error) {
	t, ok, err := find(ctx, dir)
	if err == nil && !ok {
		err = connect.Errorf(connect.CodeFailedPrecondition, l10n.T("%s isn't in a git work tree"), dir)
	}
	return t, err
}

type diffTarget struct {
	isCommit         bool
	scopeArgs        []string
	includeUntracked bool
}

func resolveDiffTarget(ctx context.Context, t workTree, commit string, scope nodev1.GitDiffScope, baseRef string) (diffTarget, error) {
	if commit != "" {
		return diffTarget{isCommit: true}, nil
	}
	switch scope {
	case nodev1.GitDiffScope_GIT_DIFF_SCOPE_UNSPECIFIED:
		return diffTarget{scopeArgs: []string{t.base()}, includeUntracked: true}, nil
	case nodev1.GitDiffScope_GIT_DIFF_SCOPE_STAGED:
		return diffTarget{scopeArgs: []string{"--cached"}}, nil
	case nodev1.GitDiffScope_GIT_DIFF_SCOPE_UNSTAGED:
		return diffTarget{includeUntracked: true}, nil
	case nodev1.GitDiffScope_GIT_DIFF_SCOPE_BRANCH:
		if baseRef == "" {
			return diffTarget{}, connect.NewError(connect.CodeInvalidArgument, l10n.T("Comparing branches needs base_ref"))
		}
		out, err := run(ctx, t.root, "merge-base", "--end-of-options", baseRef, "HEAD")
		if exitCode(err) == 1 {
			return diffTarget{}, connect.Errorf(connect.CodeFailedPrecondition, l10n.T("This branch has no common ancestor with %s"), baseRef)
		}
		if err != nil {
			return diffTarget{}, err
		}
		return diffTarget{scopeArgs: []string{strings.TrimSpace(string(out))}, includeUntracked: true}, nil
	default:
		return diffTarget{}, connect.Errorf(connect.CodeInvalidArgument, l10n.T("Unsupported diff range: %v"), scope)
	}
}

func parseNameStatus(out []byte) map[string]nodev1.GitChange {
	res := make(map[string]nodev1.GitChange)
	records := strings.Split(string(out), "\x00")
	for i := 0; i < len(records)-1; i++ {
		st := records[i]
		if st == "" {
			continue
		}
		ch := changes[st[0]]
		if st[0] == 'U' {
			ch = nodev1.GitChange_GIT_CHANGE_CONFLICTED
		}
		if st[0] == 'R' || st[0] == 'C' {
			if i+2 < len(records) {
				res[records[i+2]] = ch
				i += 2
			}
		} else if i+1 < len(records) {
			res[records[i+1]] = ch
			i++
		}
	}
	return res
}

func parseNumstatOrdered(out []byte) []*nodev1.GitDiffFile {
	var files []*nodev1.GitDiffFile
	records := strings.Split(string(out), "\x00")
	for i := 0; i < len(records)-1; i++ {
		ins, rest, _ := strings.Cut(records[i], "\t")
		del, path, _ := strings.Cut(rest, "\t")
		var fromPath string
		if path == "" {
			fromPath = records[i+1]
			path = records[i+2]
			i += 2
		}
		f := &nodev1.GitDiffFile{Path: path, FromPath: fromPath, Binary: ins == "-"}
		if !f.Binary {
			f.Insertions, f.Deletions = atoi32(ins), atoi32(del)
		}
		files = append(files, f)
	}
	return files
}

// untrackedDiff diffs the files git does not track as new files, in one git run
// however many there are: a copy of the index takes them in with intent to
// add (git add -N), and git diffs the work tree against the copy. The work
// tree's own index stays as it was. Nested repositories are left out.
func untrackedDiff(ctx context.Context, t workTree, capBytes int, flags, paths []string) ([]byte, error) {
	fsys := target.FromContext(ctx).FS()
	tmp, err := fsys.MkdirTemp(ctx, "tether-index-")
	if err != nil {
		return nil, err
	}
	defer fsys.RemoveAll(context.WithoutCancel(ctx), tmp)
	index := filepath.Join(tmp, "index")
	// A work tree that never had a file added has no index yet, which git
	// reads as an empty one.
	switch b, err := fsys.ReadFile(ctx, t.index, 0); {
	case err == nil:
		if err := fsys.WriteFile(ctx, index, b, 0o600); err != nil {
			return nil, err
		}
	case !errors.Is(err, fs.ErrNotExist):
		return nil, err
	}
	env := []string{"GIT_INDEX_FILE=" + index}
	// Exit status 1 means some files could not be taken in, like a nested
	// repository without commits; the others are.
	_, err = runEnv(ctx, t.root, env, math.MaxInt, "-c", "core.splitIndex=false", "add", "--intent-to-add", "--ignore-errors", "--", ".")
	if err != nil && exitCode(err) != 1 {
		return nil, err
	}
	return runEnv(ctx, t.root, env, capBytes, slices.Concat([]string{"diff", "--no-renames", "--diff-filter=A", "--ignore-submodules=all"}, flags, paths)...)
}

// patch gathers the "diff --git" sections of patches, up to maxDiff bytes,
// each once: a file the user added with intent to add is the same new file
// in the diff of tracked files and in the one of untracked files.
type patch struct {
	b         bytes.Buffer
	truncated bool
	seen      map[string]bool
}

func (p *patch) add(out []byte) {
	for len(out) > 0 && !p.truncated {
		end := len(out)
		if i := bytes.Index(out[1:], []byte("\ndiff --git ")); i >= 0 {
			end = i + 2
		}
		section := out[:end]
		out = out[end:]
		if p.seen[string(section)] {
			continue
		}
		if p.b.Len()+len(section) > maxDiff {
			p.truncated = true
			return
		}
		p.b.Write(section)
		p.seen[string(section)] = true
	}
}

// response shows the patch as text: lines of files in another encoding than
// UTF-8, like GBK sources, show replacement characters.
func (p *patch) response() *nodev1.GetGitDiffResponse {
	return &nodev1.GetGitDiffResponse{UnifiedDiff: strings.ToValidUTF8(p.b.String(), "\uFFFD"), Truncated: p.truncated}
}
