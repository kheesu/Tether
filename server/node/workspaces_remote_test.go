package node

import (
	"os"
	"os/user"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"connectrpc.com/connect/v2"

	nodev1 "github.com/kheesu/tether/server/gen/tether/node/v1"
	"github.com/kheesu/tether/server/hub/sshx"
	"github.com/kheesu/tether/server/internal/sshdtest"
	"github.com/kheesu/tether/server/node/store"
	wstarget "github.com/kheesu/tether/server/node/target"
)

// A workspace on an ssh host keeps its target, is found again by host and
// path, and has no local path for the node's file services.
func TestRemoteWorkspace(t *testing.T) {
	cfg := sshdtest.Start(t, "", t.TempDir())
	targets := wstarget.NewRegistry(&sshx.Client{ConfigFile: cfg, ControlDir: t.TempDir()})
	defer targets.Close()
	st, err := store.Open(filepath.Join(t.TempDir(), "state.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	w, err := loadWorkspaces(st, func(*nodev1.Event) {}, filepath.Join(t.TempDir(), "scripts.json"), targets)
	if err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	ws, err := w.create(sshdtest.Alias+":"+dir+"/", "", "")
	if err != nil {
		t.Fatal(err)
	}
	if ws.Target != "ssh:"+sshdtest.Alias || ws.Path != dir || ws.Title != filepath.Base(dir) {
		t.Fatalf("workspace %v", ws)
	}
	again, err := w.create(dir, "", "ssh:"+sshdtest.Alias)
	if err != nil || again.Name != ws.Name {
		t.Fatalf("again %v %v", again, err)
	}
	// The same directory on this node is another workspace.
	if local, err := w.create(dir, "", ""); err != nil || local.Name == ws.Name || local.Target != "" {
		t.Fatalf("local %v %v", local, err)
	}
	if _, err := w.Path(ws.Name); connect.CodeOf(err) != connect.CodeFailedPrecondition {
		t.Fatalf("path of a remote workspace: %v", err)
	}
	if target, d, err := w.Location(ws.Name); err != nil || target != ws.Target || d != dir {
		t.Fatalf("location %s %s %v", target, d, err)
	}
	if _, err := w.create(sshdtest.Alias+":"+dir+"/missing", "", ""); connect.CodeOf(err) != connect.CodeInvalidArgument {
		t.Fatalf("missing dir: %v", err)
	}
	reloaded, err := loadWorkspaces(st, func(*nodev1.Event) {}, "", targets)
	if err != nil {
		t.Fatal(err)
	}
	if got, err := reloaded.get(ws.Name); err != nil || got.Target != ws.Target {
		t.Fatalf("reloaded %v %v", got, err)
	}
}

// A session of a workspace on an ssh host starts its agent in a scratch
// directory of the node, with the tools for the host's directory.
func TestRemoteSessionSpec(t *testing.T) {
	cfg := sshdtest.Start(t, "", t.TempDir())
	log := newAgentLog()
	root := t.TempDir()
	n := openNode(t, root, log)
	defer n.Close()
	n.targets.SSH.ConfigFile = cfg
	dir := t.TempDir()
	ws, err := n.workspaces.create(sshdtest.Alias+":"+dir, "", "")
	if err != nil {
		t.Fatal(err)
	}
	_, err = n.sessions.Create(t.Context(), &nodev1.CreateSessionRequest{Workspace: ws.Name, Agent: "one", Text: "hi"})
	t.Logf("create: %v", err)
	log.mu.Lock()
	defer log.mu.Unlock()
	if len(log.specs) != 1 {
		t.Fatalf("started %d times", len(log.specs))
	}
	spec := log.specs[0]
	r := spec.Remote
	if r == nil || r.Target != "ssh:"+sshdtest.Alias || r.Dir != dir {
		t.Fatalf("remote %+v", r)
	}
	if !strings.HasPrefix(spec.Cwd, filepath.Join(root, "runs")+string(filepath.Separator)) {
		t.Fatalf("cwd %s", spec.Cwd)
	}
	want := []string{"mcp-target", "--target", "ssh:" + sshdtest.Alias, "--root", dir}
	if len(r.Tools) < 6 || !slices.Equal(r.Tools[1:6], want) {
		t.Fatalf("tools %q", r.Tools)
	}
}

// The directory browser and new folders reach an ssh host given as host:path.
// The sshd runs as the current user, so ~ there is the real home directory:
// the test only lists it and writes elsewhere.
func TestBrowseRemote(t *testing.T) {
	cfg := sshdtest.Start(t, "", t.TempDir())
	n := openNode(t, t.TempDir(), newAgentLog())
	defer n.Close()
	n.targets.SSH.ConfigFile = cfg
	svc := workspaceService{n}
	host := sshdtest.Alias
	me, err := user.Current()
	if err != nil {
		t.Fatal(err)
	}
	if res, err := svc.BrowseDirectory(t.Context(), &nodev1.BrowseDirectoryRequest{Path: host + ":~"}); err != nil || res.Path != host+":"+me.HomeDir {
		t.Fatalf("home listing %v %v", res, err)
	}
	base := t.TempDir()
	if _, err := svc.CreateDirectory(t.Context(), &nodev1.CreateDirectoryRequest{Parent: host + ":" + base, Name: "proj"}); err != nil {
		t.Fatal(err)
	}
	if _, err := svc.CreateDirectory(t.Context(), &nodev1.CreateDirectoryRequest{Parent: host + ":" + base, Name: "proj"}); connect.CodeOf(err) != connect.CodeAlreadyExists {
		t.Fatalf("again: %v", err)
	}
	if err := os.Mkdir(filepath.Join(base, "proj", ".git"), 0o755); err != nil {
		t.Fatal(err)
	}
	os.WriteFile(filepath.Join(base, "notes.txt"), nil, 0o644)
	res, err := svc.BrowseDirectory(t.Context(), &nodev1.BrowseDirectoryRequest{Path: host + ":" + base})
	if err != nil {
		t.Fatal(err)
	}
	if res.Path != host+":"+base || res.Parent != host+":"+filepath.Dir(base) || len(res.Entries) != 2 {
		t.Fatalf("listing %v", res)
	}
	proj := res.Entries[0]
	if proj.Name != "proj" || !proj.Directory || !proj.GitRepository || proj.Path != host+":"+base+"/proj" {
		t.Fatalf("entry %v", proj)
	}
	ws, err := n.workspaces.create(proj.Path, "", "")
	if err != nil || ws.Target != "ssh:"+host || ws.Path != base+"/proj" {
		t.Fatalf("workspace %v %v", ws, err)
	}
}

// A terminal of a workspace on an ssh host is a login shell there, in the
// workspace's directory.
func TestRemoteTerminal(t *testing.T) {
	cfg := sshdtest.Start(t, "", t.TempDir())
	n := openNode(t, t.TempDir(), newAgentLog())
	defer n.Close()
	n.targets.SSH.ConfigFile = cfg
	n.targets.SSH.ControlDir = t.TempDir()
	dir := t.TempDir()
	ws, err := n.workspaces.create(sshdtest.Alias+":"+dir, "", "")
	if err != nil {
		t.Fatal(err)
	}
	svc := terminalService{n}
	if _, err := svc.CreateTerminal(t.Context(), &nodev1.CreateTerminalRequest{Workspace: ws.Name, Shell: "sh"}); connect.CodeOf(err) != connect.CodeInvalidArgument {
		t.Fatalf("a shell chosen: %v", err)
	}
	res, err := svc.CreateTerminal(t.Context(), &nodev1.CreateTerminalRequest{Workspace: ws.Name, Command: "echo tether-$((6*7)) \"$PWD\""})
	if err != nil {
		t.Fatal(err)
	}
	if res.Terminal.Title != sshdtest.Alias {
		t.Errorf("title %q", res.Terminal.Title)
	}
	term, err := n.terminals.Get(res.Terminal.Name)
	if err != nil {
		t.Fatal(err)
	}
	snapshot, out, detach := term.Attach()
	defer detach()
	seen := string(snapshot)
	deadline := time.After(20 * time.Second)
	for !strings.Contains(seen, "tether-42 "+dir) {
		select {
		case chunk, ok := <-out:
			if !ok {
				t.Fatalf("terminal ended: %q", seen)
			}
			seen += string(chunk)
		case <-deadline:
			t.Fatalf("no output in %q", seen)
		}
	}
}
