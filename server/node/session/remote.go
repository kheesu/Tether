package session

import (
	"os"
	"path/filepath"

	"connectrpc.com/connect/v2"

	nodev1 "github.com/1molchuan/trizano/server/gen/trizano/node/v1"
	"github.com/1molchuan/trizano/server/internal/ids"
	"github.com/1molchuan/trizano/server/node/driver"
)

// Locator is what Workspaces also offers when workspaces may be on other
// machines.
type Locator interface {
	// Location is the workspace's target ("" for this node) and its
	// directory there.
	Location(name string) (target, dir string, err error)
}

// remote is how a session of a workspace on another machine reaches it, nil
// for a workspace on this node.
func (m *Manager) remote(d *nodev1.Session) (*driver.Remote, error) {
	loc, ok := m.workspaces.(Locator)
	if !ok {
		return nil, nil
	}
	target, dir, err := loc.Location(d.Workspace)
	if err != nil || target == "" || target == "local" {
		return nil, err
	}
	if d.WorktreePath != "" {
		return nil, connect.Errorf(connect.CodeFailedPrecondition, "worktrees are not supported on %s yet", target)
	}
	m.mu.Lock()
	cli, root := m.cliPath, m.nodeRoot
	m.mu.Unlock()
	if cli == "" || root == "" {
		return nil, connect.Errorf(connect.CodeFailedPrecondition, "this node cannot start the tools for %s", target)
	}
	return &driver.Remote{
		Target: target,
		Dir:    dir,
		Tools: []string{cli, "mcp-target",
			"--target", target,
			"--root", dir,
			"--control-dir", filepath.Join(root, "run", "ssh"),
		},
	}, nil
}

// scratchDir is the directory on this node that an agent of a remote
// workspace runs in. It stays the same for the session, as agents keep
// their conversations by directory.
func (m *Manager) scratchDir(session string) (string, error) {
	m.mu.Lock()
	root := m.nodeRoot
	m.mu.Unlock()
	if root == "" {
		root = os.TempDir()
	}
	id, _ := ids.ID("sessions", session)
	dir := filepath.Join(root, "runs", id)
	return dir, os.MkdirAll(dir, 0o700)
}

// targetOf is the target of a workspace on another machine, "" for one on
// this node or not found.
func (m *Manager) targetOf(workspace string) string {
	loc, ok := m.workspaces.(Locator)
	if !ok {
		return ""
	}
	target, _, err := loc.Location(workspace)
	if err != nil || target == "local" {
		return ""
	}
	return target
}
