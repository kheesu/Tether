package node

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"connectrpc.com/connect/v2"

	nodev1 "github.com/1molchuan/trizano/server/gen/trizano/node/v1"
	"github.com/1molchuan/trizano/server/node/driver"
	"github.com/1molchuan/trizano/server/node/files"
)

// holdingDriver keeps every turn RUNNING until the test releases or closes it.
type holdingDriver struct {
	id string
}

func (d holdingDriver) Agent(context.Context) *nodev1.Agent {
	return &nodev1.Agent{Id: d.id, Title: d.id, Version: "1.0"}
}

func (d holdingDriver) Probe(context.Context) (*nodev1.Agent, error) {
	return &nodev1.Agent{Models: []*nodev1.AgentModel{{Id: "m"}}, DefaultModel: "m"}, nil
}

func (d holdingDriver) Start(context.Context, driver.Spec) (driver.Conn, error) {
	return &holdingConn{events: make(chan driver.Event, 4)}, nil
}

func (d holdingDriver) Interactive() []string { return []string{d.id} }

type holdingConn struct {
	events chan driver.Event
	once   sync.Once
}

func (c *holdingConn) Events() <-chan driver.Event               { return c.events }
func (c *holdingConn) Err() error                                { return nil }
func (c *holdingConn) Send(driver.Input) error                   { return nil }
func (c *holdingConn) Answer(*nodev1.Item, string, string) error { return nil }
func (c *holdingConn) Apply(driver.Settings) <-chan error {
	ch := make(chan error, 1)
	ch <- nil
	return ch
}
func (c *holdingConn) Interrupt() error { return c.Close() }
func (c *holdingConn) Close() error     { c.once.Do(func() { close(c.events) }); return nil }

func openGitTestNode(t *testing.T) *Node {
	t.Helper()
	t.Setenv("GIT_CONFIG_GLOBAL", os.DevNull)
	t.Setenv("GIT_CONFIG_NOSYSTEM", "1")
	fs := map[string]factory{
		"hold": func(string) driver.Driver { return holdingDriver{id: "hold"} },
	}
	n, err := open(t.Context(), Layout{Root: t.TempDir()}, func() {}, fs, []string{"hold"})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = n.Close() })
	waitProbed(t, n, "hold")
	return n
}

func initGitRepo(t *testing.T, dir string) string {
	t.Helper()
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	real, err := filepath.EvalSymlinks(dir)
	if err != nil {
		t.Fatal(err)
	}
	runGit(t, real, "init", "-q", "-b", "main")
	if err := os.WriteFile(filepath.Join(real, "a.txt"), []byte("hello\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	runGit(t, real, "add", "-A")
	runGit(t, real, "commit", "-q", "-m", "initial")
	return real
}

func runGit(t *testing.T, dir string, args ...string) string {
	t.Helper()
	cmd := exec.Command("git", append([]string{"-c", "user.name=t", "-c", "user.email=t@t"}, args...)...)
	cmd.Dir = dir
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("git %s: %v\n%s", strings.Join(args, " "), err, out)
	}
	return strings.TrimSpace(string(out))
}

func waitSessionState(t *testing.T, n *Node, name string, want nodev1.SessionState) {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for {
		for _, s := range n.sessions.List() {
			if s.Name == name && s.State == want {
				return
			}
		}
		if time.Now().After(deadline) {
			t.Fatalf("session %s did not reach state %v", name, want)
		}
		time.Sleep(10 * time.Millisecond)
	}
}

func TestGitServiceWorktreeBoundary(t *testing.T) {
	ctx := t.Context()
	n := openGitTestNode(t)
	svc := gitService{n: n}

	base := t.TempDir()
	repoDir := initGitRepo(t, filepath.Join(base, "repo"))
	otherRepo := initGitRepo(t, filepath.Join(base, "other"))
	linked := filepath.Join(filepath.Dir(repoDir), "wt-linked")
	prunable := filepath.Join(filepath.Dir(repoDir), "wt-prunable")
	runGit(t, repoDir, "worktree", "add", "-q", "-b", "feat", linked)
	runGit(t, repoDir, "worktree", "add", "-q", "-b", "gone", prunable)
	if err := os.RemoveAll(prunable); err != nil {
		t.Fatal(err)
	}
	subDir := filepath.Join(linked, "sub")
	if err := os.MkdirAll(subDir, 0o755); err != nil {
		t.Fatal(err)
	}

	ws, err := n.workspaces.create(repoDir, "", "")
	if err != nil {
		t.Fatal(err)
	}

	// Valid linked worktree works across GitService RPCs.
	linkedSlash := filepath.ToSlash(linked)
	st, err := svc.GetGitStatus(ctx, &nodev1.GetGitStatusRequest{Workspace: ws.Name, Worktree: linkedSlash})
	if err != nil || st.Status.Branch != "feat" {
		t.Fatalf("GetGitStatus on linked worktree: %v, %v", st, err)
	}
	if _, err := svc.GetGitDiffSummary(ctx, &nodev1.GetGitDiffSummaryRequest{
		Workspace: ws.Name,
		Worktree:  linkedSlash,
		Scope:     nodev1.GitDiffScope_GIT_DIFF_SCOPE_BRANCH,
		BaseRef:   "main",
	}); err != nil {
		t.Fatalf("GetGitDiffSummary on linked worktree: %v", err)
	}

	// Out-of-repo, subdirectory, and prunable paths are rejected with InvalidArgument.
	for _, bad := range []string{otherRepo, base, subDir, prunable} {
		if _, err := svc.GetGitStatus(ctx, &nodev1.GetGitStatusRequest{
			Workspace: ws.Name,
			Worktree:  filepath.ToSlash(bad),
		}); connect.CodeOf(err) != connect.CodeInvalidArgument {
			t.Errorf("worktree %q: err = %v, want InvalidArgument", bad, err)
		}
	}

	// Negative skip is rejected with InvalidArgument.
	if _, err := svc.ListCommits(ctx, &nodev1.ListCommitsRequest{
		Workspace: ws.Name,
		Skip:      -1,
	}); connect.CodeOf(err) != connect.CodeInvalidArgument {
		t.Errorf("negative skip: err = %v, want InvalidArgument", err)
	}
}

func TestGitServiceListWorktreesWorkspaces(t *testing.T) {
	ctx := t.Context()
	n := openGitTestNode(t)
	svc := gitService{n: n}

	base := t.TempDir()
	repoDir := initGitRepo(t, filepath.Join(base, "repo"))
	subDir := filepath.Join(repoDir, "packages", "web")
	if err := os.MkdirAll(subDir, 0o755); err != nil {
		t.Fatal(err)
	}
	nested := filepath.Join(repoDir, ".claude", "worktrees", "agent-1")
	runGit(t, repoDir, "worktree", "add", "-q", "-b", "nested", nested)
	siblingDir := filepath.Join(filepath.Dir(repoDir), "repo-other")
	if err := os.MkdirAll(siblingDir, 0o755); err != nil {
		t.Fatal(err)
	}

	wsMain, err := n.workspaces.create(repoDir, "", "")
	if err != nil {
		t.Fatal(err)
	}
	wsSub, err := n.workspaces.create(subDir, "", "")
	if err != nil {
		t.Fatal(err)
	}
	wsNested, err := n.workspaces.create(nested, "", "")
	if err != nil {
		t.Fatal(err)
	}
	wsSibling, err := n.workspaces.create(siblingDir, "", "")
	if err != nil {
		t.Fatal(err)
	}

	res, err := svc.ListWorktrees(ctx, &nodev1.ListWorktreesRequest{Workspace: wsMain.Name})
	if err != nil {
		t.Fatalf("ListWorktrees: %v", err)
	}
	if len(res.Worktrees) != 2 {
		t.Fatalf("worktrees = %+v", res.Worktrees)
	}
	mainWT, nestedWT := res.Worktrees[0], res.Worktrees[1]
	if !mainWT.Main || !slices.Equal(mainWT.Workspaces, []string{wsMain.Name, wsSub.Name}) {
		t.Errorf("main worktree workspaces = %v, want [%s %s]", mainWT.Workspaces, wsMain.Name, wsSub.Name)
	}
	if nestedWT.Main || !slices.Equal(nestedWT.Workspaces, []string{wsNested.Name}) {
		t.Errorf("nested worktree workspaces = %v, want [%s]", nestedWT.Workspaces, wsNested.Name)
	}
	if slices.Contains(mainWT.Workspaces, wsSibling.Name) || slices.Contains(nestedWT.Workspaces, wsSibling.Name) {
		t.Errorf("sibling workspace %s matched a worktree", wsSibling.Name)
	}
}

func TestGitServiceWorktreeGuards(t *testing.T) {
	ctx := t.Context()
	n := openGitTestNode(t)
	gsvc := gitService{n: n}
	ssvc := sessionService{n: n}

	base := t.TempDir()
	repoDir := initGitRepo(t, filepath.Join(base, "repo"))
	runGit(t, repoDir, "branch", "other-main")
	nested := filepath.Join(repoDir, ".claude", "worktrees", "wt-a")
	runGit(t, repoDir, "worktree", "add", "-q", "-b", "feat-a", nested)
	runGit(t, repoDir, "branch", "feat-a2")
	nestedSlash := filepath.ToSlash(nested)

	ws, err := n.workspaces.create(repoDir, "", "")
	if err != nil {
		t.Fatal(err)
	}

	// Start a RUNNING session in nested worktree via worktree_path.
	created, err := ssvc.CreateSession(ctx, &nodev1.CreateSessionRequest{
		Workspace:    ws.Name,
		Agent:        "hold",
		WorktreePath: nestedSlash,
		Text:         "run",
	})
	if err != nil {
		t.Fatalf("CreateSession: %v", err)
	}
	if created.Session.WorktreePath != nestedSlash || created.Session.WorktreeBranch != "feat-a" {
		t.Fatalf("session worktree = (%q, %q)", created.Session.WorktreePath, created.Session.WorktreeBranch)
	}
	waitSessionState(t, n, created.Session.Name, nodev1.SessionState_SESSION_STATE_RUNNING)

	// SwitchBranch on the nested worktree is blocked while its session runs,
	// while SwitchBranch on main succeeds (guard is scoped to target worktree).
	if _, err := gsvc.SwitchBranch(ctx, &nodev1.SwitchBranchRequest{
		Workspace: ws.Name,
		Worktree:  nestedSlash,
		Branch:    "feat-a2",
	}); connect.CodeOf(err) != connect.CodeFailedPrecondition {
		t.Errorf("SwitchBranch on busy worktree: %v, want FailedPrecondition", err)
	}
	if res, err := gsvc.SwitchBranch(ctx, &nodev1.SwitchBranchRequest{
		Workspace: ws.Name,
		Branch:    "other-main",
	}); err != nil || res.Status.Branch != "other-main" {
		t.Fatalf("SwitchBranch on main while nested busy: %v, %v", res, err)
	}

	// RemoveWorktree rejects main worktree and worktree with RUNNING session.
	if _, err := gsvc.RemoveWorktree(ctx, &nodev1.RemoveWorktreeRequest{
		Workspace: ws.Name,
		Worktree:  filepath.ToSlash(repoDir),
	}); connect.CodeOf(err) != connect.CodeFailedPrecondition {
		t.Errorf("RemoveWorktree main: %v, want FailedPrecondition", err)
	}
	if _, err := gsvc.RemoveWorktree(ctx, &nodev1.RemoveWorktreeRequest{
		Workspace: ws.Name,
		Worktree:  nestedSlash,
	}); connect.CodeOf(err) != connect.CodeFailedPrecondition {
		t.Errorf("RemoveWorktree with running session: %v, want FailedPrecondition", err)
	}

	// Stop the session -> now IDLE/FAILED but still unarchived -> RemoveWorktree still refuses.
	if _, err := ssvc.Interrupt(ctx, &nodev1.InterruptRequest{Session: created.Session.Name}); err != nil {
		t.Fatal(err)
	}
	waitSessionState(t, n, created.Session.Name, nodev1.SessionState_SESSION_STATE_IDLE)
	if _, err := gsvc.RemoveWorktree(ctx, &nodev1.RemoveWorktreeRequest{
		Workspace: ws.Name,
		Worktree:  nestedSlash,
	}); connect.CodeOf(err) != connect.CodeFailedPrecondition {
		t.Errorf("RemoveWorktree with unarchived idle session: %v, want FailedPrecondition", err)
	}

	// Archive the session -> RemoveWorktree succeeds.
	archived := true
	if _, err := ssvc.UpdateSession(ctx, &nodev1.UpdateSessionRequest{
		Name:     created.Session.Name,
		Archived: &archived,
	}); err != nil {
		t.Fatal(err)
	}
	if _, err := gsvc.RemoveWorktree(ctx, &nodev1.RemoveWorktreeRequest{
		Workspace:    ws.Name,
		Worktree:     nestedSlash,
		DeleteBranch: true,
	}); err != nil {
		t.Fatalf("RemoveWorktree after archiving session: %v", err)
	}
	if _, err := os.Stat(nested); !os.IsNotExist(err) {
		t.Errorf("nested worktree still exists after removal")
	}
}

func TestCreateSessionWorktreePathAndReadExternalFile(t *testing.T) {
	ctx := t.Context()
	n := openGitTestNode(t)
	ssvc := sessionService{n: n}

	base := t.TempDir()
	repoDir := initGitRepo(t, filepath.Join(base, "repo"))
	otherRepo := initGitRepo(t, filepath.Join(base, "other"))
	linked := filepath.Join(filepath.Dir(repoDir), "wt-read")
	runGit(t, repoDir, "worktree", "add", "-q", "-b", "read-branch", linked)
	noteFile := filepath.Join(linked, "note.txt")
	envFile := filepath.Join(linked, ".env")
	otherFile := filepath.Join(otherRepo, "a.txt")
	if err := os.WriteFile(noteFile, []byte("from linked\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(envFile, []byte("SECRET=1\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	ws, err := n.workspaces.create(repoDir, "", "")
	if err != nil {
		t.Fatal(err)
	}

	// worktree_path and worktree_branch are mutually exclusive.
	if _, err := ssvc.CreateSession(ctx, &nodev1.CreateSessionRequest{
		Workspace:      ws.Name,
		Agent:          "hold",
		WorktreeBranch: "new-br",
		WorktreePath:   filepath.ToSlash(linked),
	}); connect.CodeOf(err) != connect.CodeInvalidArgument {
		t.Errorf("both worktree_branch and worktree_path: %v, want InvalidArgument", err)
	}
	// Out-of-repo worktree_path is rejected.
	if _, err := ssvc.CreateSession(ctx, &nodev1.CreateSessionRequest{
		Workspace:    ws.Name,
		Agent:        "hold",
		WorktreePath: filepath.ToSlash(otherRepo),
	}); connect.CodeOf(err) != connect.CodeInvalidArgument {
		t.Errorf("out-of-repo worktree_path: %v, want InvalidArgument", err)
	}

	// ReadExternalFile fallback: linkedWorktreeRoot matches linked worktree of a
	// workspace repo, rejects unrelated repo, and ReadExternal still blocks secrets.
	wss := n.workspaces.list()
	wtRoot := linkedWorktreeRoot(ctx, base, noteFile, wss)
	if filepath.ToSlash(wtRoot) != filepath.ToSlash(linked) {
		t.Fatalf("linkedWorktreeRoot(linked) = %q, want %q", wtRoot, linked)
	}
	if got := linkedWorktreeRoot(ctx, base, otherFile, wss); got != "" {
		t.Fatalf("linkedWorktreeRoot(other) = %q, want empty", got)
	}
	res, err := files.ReadExternal(base, noteFile, []string{wtRoot})
	if err != nil || res.Text != "from linked\n" {
		t.Fatalf("ReadExternal via linked worktree root: %v, %v", res, err)
	}
	if _, err := files.ReadExternal(base, envFile, []string{wtRoot}); connect.CodeOf(err) != connect.CodePermissionDenied {
		t.Errorf("ReadExternal .env in linked worktree: %v, want PermissionDenied", err)
	}
}
