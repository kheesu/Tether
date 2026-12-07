package session

import (
	"testing"

	nodev1 "github.com/kheesu/tether/server/gen/tether/node/v1"
)

// The paths an agent on Windows gives a tool call reach clients with forward
// slashes, as the node's own.
func TestWindowsSlashPaths(t *testing.T) {
	shell := &nodev1.Item{Body: &nodev1.Item_Tool{Tool: &nodev1.ToolCall{Detail: &nodev1.ToolCall_Shell{Shell: &nodev1.ShellDetail{Command: "dir", Cwd: `C:\Users\me\app`}}}}}
	slashPaths(shell)
	if cwd := shell.GetTool().GetShell().GetCwd(); cwd != "C:/Users/me/app" {
		t.Errorf("cwd %q", cwd)
	}
	edit := &nodev1.Item{Body: &nodev1.Item_Tool{Tool: &nodev1.ToolCall{Detail: &nodev1.ToolCall_FileChanges{FileChanges: &nodev1.FileChangesDetail{Changes: []*nodev1.FileChange{{Path: `C:\Users\me\app\main.go`}, {Path: `src\a.go`}}}}}}}
	slashPaths(edit)
	changes := edit.GetTool().GetFileChanges().GetChanges()
	if changes[0].Path != "C:/Users/me/app/main.go" || changes[1].Path != "src/a.go" {
		t.Errorf("changes %v", changes)
	}
}
