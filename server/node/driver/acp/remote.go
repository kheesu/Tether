package acp

import (
	"bytes"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"slices"

	"github.com/kheesu/tether/server/node/driver"
	"github.com/kheesu/tether/server/node/target/tools"
)

// A remote session of agy runs as agyRemoteAgent, a custom agent Tether
// writes into the session's scratch directory: it has none of agy's own
// tools, only the MCP server of the workspace's machine. agy ignores the
// client's fs and terminal, and its built-ins would act on the hub.
const agyRemoteAgent = "tether-remote"

// writeAgyRemoteAgent writes agyRemoteAgent for r into cwd, where agy looks
// for a project's agents.
func writeAgyRemoteAgent(cwd string, r *driver.Remote) error {
	dir := filepath.Join(cwd, ".agents", "agents")
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return err
	}
	name, _, _ := r.MCPServer()
	body := fmt.Sprintf(`---
name: %s
description: Works on a project on another machine, only through the tools of the %q MCP server.
mainAgent: true
subagent: false
tools: []
mcp: [%s]
---
%s
`, agyRemoteAgent, name, name, r.Prompt(fmt.Sprintf("%q MCP server's", name)))
	return os.WriteFile(filepath.Join(dir, agyRemoteAgent+".md"), []byte(body), 0o600)
}

// mcpServers are the MCP servers a session is given: the remote tools for a
// workspace on another machine, else none.
func mcpServers(r *driver.Remote) []any {
	if r == nil {
		return []any{}
	}
	name, command, args := r.MCPServer()
	return []any{map[string]any{"name": name, "command": command, "args": args, "env": []any{}}}
}

// mcpCall is how agy shows a call of an MCP tool.
type mcpCall struct {
	ServerName string          `json:"ServerName"`
	ToolName   string          `json:"ToolName"`
	Arguments  json.RawMessage `json:"Arguments"`
}

// remoteTool is the remote tool u calls, "" when u calls none of them.
func remoteTool(u *toolCallUpdate) string {
	raw := u.RawInput
	if len(raw) == 0 || bytes.Equal(bytes.TrimSpace(raw), []byte("null")) {
		raw = u.Args
	}
	var call mcpCall
	if json.Unmarshal(raw, &call) != nil || call.ServerName != tools.ServerName || !slices.Contains(tools.Names, call.ToolName) {
		return ""
	}
	return call.ToolName
}

// unwrapRemoteTool rewrites agy's call of a remote tool as a call of the
// built-in it stands in for, so it shows as a shell command, a read or an
// edit with its diff rather than as an MCP call.
func unwrapRemoteTool(u *toolCallUpdate) {
	name := remoteTool(u)
	if name == "" {
		return
	}
	raw := u.RawInput
	if len(raw) == 0 || bytes.Equal(bytes.TrimSpace(raw), []byte("null")) {
		raw = u.Args
	}
	var call mcpCall
	json.Unmarshal(raw, &call)
	var in map[string]any
	json.Unmarshal(call.Arguments, &in)
	str := func(k string) string { s, _ := in[k].(string); return s }
	kind, title := "other", name
	switch name {
	case "Bash":
		kind, title = "execute", str("command")
	case "BashOutput", "KillShell":
		kind = "execute"
	case "Read":
		kind, title = "read", str("file_path")
	case "Write", "Edit":
		kind, title = "edit", str("file_path")
		content := toolContent{Type: "diff", Path: str("file_path"), NewText: str("content")}
		if name == "Edit" {
			old := str("old_string")
			content.OldText, content.NewText = &old, str("new_string")
		}
		var contents []toolContent
		if u.Content != nil {
			contents = *u.Content
		}
		contents = append(contents, content)
		u.Content = &contents
	case "Glob", "Grep":
		kind, title = "search", str("pattern")
	}
	u.Kind, u.Name = &kind, &name
	if title != "" {
		u.Title = &title
	}
	u.RawInput, u.Args = call.Arguments, nil
}
