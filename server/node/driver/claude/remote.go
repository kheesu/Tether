package claude

import (
	"encoding/json"
	"fmt"
	"slices"
	"strings"

	"github.com/1molchuan/trizano/server/node/driver"
	"github.com/1molchuan/trizano/server/node/target/tools"
)

// Claude Code's own tools that work on files or run commands, turned off
// when the workspace is on another machine. TaskOutput and TaskStop stay:
// they also serve background subagents.
var localTools = []string{"Bash", "BashOutput", "KillShell", "Read", "Write", "Edit", "MultiEdit", "NotebookEdit", "NotebookRead", "Glob", "Grep", "LS", "LSP"}

// remoteTool is the name Claude gives the remote tool of a built-in.
func remoteTool(name string) string { return "mcp__" + tools.ServerName + "__" + name }

// builtinName is the built-in a remote tool stands in for, else name.
func builtinName(name string) string {
	if rest, ok := strings.CutPrefix(name, "mcp__"+tools.ServerName+"__"); ok && slices.Contains(tools.Names, rest) {
		return rest
	}
	return name
}

// remoteArgs are the flags that make a conversation work on spec.Remote.
func remoteArgs(spec driver.Spec) []string {
	r := spec.Remote
	if r == nil || len(r.Tools) == 0 {
		return nil
	}
	config, _ := json.Marshal(map[string]any{"mcpServers": map[string]any{
		// alwaysLoad keeps the tools in the prompt rather than behind tool
		// search: they replace the built-ins the agent always has.
		tools.ServerName: map[string]any{"type": "stdio", "command": r.Tools[0], "args": r.Tools[1:], "alwaysLoad": true},
	}})
	var allowed []string
	for _, name := range tools.ReadOnly {
		allowed = append(allowed, remoteTool(name))
	}
	return []string{
		"--mcp-config", string(config),
		"--disallowedTools", strings.Join(localTools, ","),
		// Reading needs no approval, as with the built-ins.
		"--allowedTools", strings.Join(allowed, ","),
		"--append-system-prompt", remotePrompt(r),
	}
}

func remotePrompt(r *driver.Remote) string {
	host := strings.TrimPrefix(r.Target, "ssh:")
	return fmt.Sprintf(`# Remote workspace
The project you work on is on the machine %[1]q, in %[2]s. Claude Code itself runs on another machine, in a scratch directory that is not the project: ignore that directory and its git status.
Work on the project only with the %[3]s tools (Bash, Read, Write, Edit, Glob, Grep, BashOutput, KillShell); they act on %[1]q. Give paths under %[2]s, absolute or relative to it. Each Bash call starts in %[2]s.
Before starting, read %[2]s/CLAUDE.md (and AGENTS.md) if they exist: they are the project's instructions.`, host, r.Dir, "mcp__"+tools.ServerName+"__*")
}

// autoAllowed tells whether the CLI asks about a tool that the current mode
// allows without asking: the CLI allows its own edits in acceptEdits mode,
// but not the remote ones that stand in for them.
func (c *conn) autoAllowed(toolName string) bool {
	switch builtinName(toolName) {
	case "Edit", "Write":
		if toolName == builtinName(toolName) {
			return false
		}
		c.mu.Lock()
		mode := c.settings.Mode
		plan := c.settings.Plan
		c.mu.Unlock()
		return !plan && (mode == "acceptEdits" || mode == "bypassPermissions")
	}
	return false
}
