package git

import (
	"context"
	"strconv"
	"strings"
	"time"

	"google.golang.org/protobuf/types/known/timestamppb"

	nodev1 "github.com/kheesu/tether/server/gen/tether/node/v1"
)

// Commits lists at most limit commits (skipping skip), either across all
// branches, remotes, tags and HEAD (--date-order) when allRefs is true, or
// reachable from ref otherwise. hasMore reports whether more commits follow.
func Commits(ctx context.Context, dir, ref string, allRefs bool, limit, skip int) (commits []*nodev1.Commit, hasMore bool, err error) {
	args := []string{
		"log", "--no-show-signature",
		"-n", strconv.Itoa(limit + 1),
		"--format=%H%x1f%h%x1f%s%x1f%an%x1f%at%x1f%D%x1f%P%x1e",
	}
	if skip > 0 {
		args = append(args, "--skip="+strconv.Itoa(skip))
	}
	if allRefs {
		args = append(args, "--date-order", "--branches", "--remotes", "--tags", "HEAD", "--")
	} else {
		args = append(args, "--end-of-options", ref, "--")
	}
	out, err := run(ctx, dir, args...)
	if err != nil {
		return nil, false, err
	}
	for rec := range strings.SplitSeq(string(out), "\x1e") {
		// git ends each record with a newline after the separator.
		if rec = strings.TrimPrefix(rec, "\n"); rec == "" {
			continue
		}
		f := strings.Split(rec, "\x1f")
		c := &nodev1.Commit{Sha: f[0], ShortSha: f[1], Subject: f[2], Author: f[3], Time: unix(f[4])}
		if f[5] != "" {
			c.Refs = strings.Split(f[5], ", ")
		}
		if f[6] != "" {
			c.Parents = strings.Fields(f[6])
		}
		commits = append(commits, c)
	}
	if len(commits) > limit {
		hasMore = true
		commits = commits[:limit]
	}
	return commits, hasMore, nil
}

// Branches lists the local branches, then the remote ones, each most
// recently committed first.
func Branches(ctx context.Context, dir string) ([]*nodev1.Branch, error) {
	out, err := run(ctx, dir, "for-each-ref", "--sort=-committerdate",
		"--format=%(refname)%1f%(refname:short)%1f%(upstream:short)%1f%(committerdate:unix)%1f%(HEAD)", "refs/heads", "refs/remotes")
	if err != nil {
		return nil, err
	}
	var locals, remotes []*nodev1.Branch
	for line := range strings.Lines(string(out)) {
		f := strings.Split(strings.TrimSuffix(line, "\n"), "\x1f")
		if strings.HasSuffix(f[0], "/HEAD") {
			continue
		}
		b := &nodev1.Branch{Name: f[1], Upstream: f[2], CommitTime: unix(f[3]), Current: f[4] == "*"}
		if b.Remote = strings.HasPrefix(f[0], "refs/remotes/"); b.Remote {
			remotes = append(remotes, b)
		} else {
			locals = append(locals, b)
		}
	}
	return append(locals, remotes...), nil
}

// Switch switches the work tree to a branch: a local one, a remote one,
// which becomes a local branch tracking it unless a local branch of its name
// is there to switch to, or a new one from HEAD.
func Switch(ctx context.Context, dir, branch string, create bool) error {
	var args []string
	switch {
	case create:
		// Attached to the flag, a name cannot be taken for an option.
		args = []string{"switch", "--create=" + branch}
	case exists(ctx, dir, "refs/remotes/"+branch):
		args = []string{"switch", "--track", "--end-of-options", branch}
		if _, local, _ := strings.Cut(branch, "/"); exists(ctx, dir, "refs/heads/"+local) {
			args = []string{"switch", "--end-of-options", local}
		}
	default:
		args = []string{"switch", "--end-of-options", branch}
	}
	_, err := run(ctx, dir, args...)
	return err
}

// exists reports whether the ref is there, such as refs/remotes/origin/main.
func exists(ctx context.Context, dir, ref string) bool {
	_, err := run(ctx, dir, "show-ref", "--verify", "--quiet", ref)
	return err == nil
}

func unix(s string) *timestamppb.Timestamp {
	sec, _ := strconv.ParseInt(s, 10, 64)
	return timestamppb.New(time.Unix(sec, 0))
}
