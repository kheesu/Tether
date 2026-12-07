package knowledge

import (
	"cmp"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"google.golang.org/protobuf/types/known/timestamppb"

	nodev1 "github.com/kheesu/tether/server/gen/tether/node/v1"
)

// encodeClaudeProjectPath encodes a workspace path the way Claude Code names
// directories under ~/.claude/projects/, replacing every non-alphanumeric rune
// with '-'.
func encodeClaudeProjectPath(p string) string {
	if resolved, err := filepath.EvalSymlinks(p); err == nil {
		p = resolved
	}
	p = filepath.Clean(p)
	var b strings.Builder
	b.Grow(len(p))
	for _, r := range p {
		if (r >= 'a' && r <= 'z') || (r >= 'A' && r <= 'Z') || (r >= '0' && r <= '9') {
			b.WriteRune(r)
		} else {
			b.WriteByte('-')
		}
	}
	return b.String()
}

// listAgentMemory returns the instruction, rule and memory files for every
// detected agent, grouped by agent in presentation order with global files
// before workspace files.
func listAgentMemory(home, wsDir string, detected map[string]bool) []*nodev1.AgentMemoryFile {
	var out []*nodev1.AgentMemoryFile
	addFile := func(agent string, scope nodev1.AgentMemoryScope, kind nodev1.AgentMemoryKind, path string, always bool) {
		info, err := os.Stat(path)
		if err != nil {
			if !always {
				return
			}
			out = append(out, &nodev1.AgentMemoryFile{
				Agent: agent,
				Scope: scope,
				Kind:  kind,
				Path:  filepath.ToSlash(path),
			})
			return
		}
		if info.IsDir() {
			return
		}
		out = append(out, &nodev1.AgentMemoryFile{
			Agent:      agent,
			Scope:      scope,
			Kind:       kind,
			Path:       filepath.ToSlash(path),
			Exists:     true,
			Size:       info.Size(),
			ModifyTime: timestamppb.New(info.ModTime()),
		})
	}
	addGlob := func(agent string, scope nodev1.AgentMemoryScope, kind nodev1.AgentMemoryKind, dir, suffix string) {
		entries, err := os.ReadDir(dir)
		if err != nil {
			return
		}
		var names []string
		for _, e := range entries {
			if !e.IsDir() && strings.HasSuffix(e.Name(), suffix) {
				names = append(names, e.Name())
			}
		}
		slices.SortFunc(names, cmp.Compare)
		for _, name := range names {
			addFile(agent, scope, kind, filepath.Join(dir, name), false)
		}
	}

	if detected["claude"] {
		addFile("claude", nodev1.AgentMemoryScope_AGENT_MEMORY_SCOPE_GLOBAL, nodev1.AgentMemoryKind_AGENT_MEMORY_KIND_INSTRUCTIONS, filepath.Join(home, ".claude", "CLAUDE.md"), true)
		addFile("claude", nodev1.AgentMemoryScope_AGENT_MEMORY_SCOPE_PROJECT, nodev1.AgentMemoryKind_AGENT_MEMORY_KIND_INSTRUCTIONS, filepath.Join(wsDir, "CLAUDE.md"), true)
		addFile("claude", nodev1.AgentMemoryScope_AGENT_MEMORY_SCOPE_PROJECT, nodev1.AgentMemoryKind_AGENT_MEMORY_KIND_INSTRUCTIONS, filepath.Join(wsDir, "CLAUDE.local.md"), false)
		addGlob("claude", nodev1.AgentMemoryScope_AGENT_MEMORY_SCOPE_PROJECT, nodev1.AgentMemoryKind_AGENT_MEMORY_KIND_RULE, filepath.Join(wsDir, ".claude", "rules"), ".md")
		addGlob("claude", nodev1.AgentMemoryScope_AGENT_MEMORY_SCOPE_PROJECT, nodev1.AgentMemoryKind_AGENT_MEMORY_KIND_MEMORY, filepath.Join(home, ".claude", "projects", encodeClaudeProjectPath(wsDir), "memory"), ".md")
	}
	if detected["codex"] {
		addFile("codex", nodev1.AgentMemoryScope_AGENT_MEMORY_SCOPE_GLOBAL, nodev1.AgentMemoryKind_AGENT_MEMORY_KIND_INSTRUCTIONS, filepath.Join(home, ".codex", "AGENTS.md"), true)
		addFile("codex", nodev1.AgentMemoryScope_AGENT_MEMORY_SCOPE_GLOBAL, nodev1.AgentMemoryKind_AGENT_MEMORY_KIND_INSTRUCTIONS, filepath.Join(home, ".codex", "AGENTS.override.md"), false)
		addFile("codex", nodev1.AgentMemoryScope_AGENT_MEMORY_SCOPE_PROJECT, nodev1.AgentMemoryKind_AGENT_MEMORY_KIND_INSTRUCTIONS, filepath.Join(wsDir, "AGENTS.md"), true)
		addFile("codex", nodev1.AgentMemoryScope_AGENT_MEMORY_SCOPE_PROJECT, nodev1.AgentMemoryKind_AGENT_MEMORY_KIND_INSTRUCTIONS, filepath.Join(wsDir, "AGENTS.override.md"), false)
	}
	if detected["antigravity"] {
		addFile("antigravity", nodev1.AgentMemoryScope_AGENT_MEMORY_SCOPE_GLOBAL, nodev1.AgentMemoryKind_AGENT_MEMORY_KIND_INSTRUCTIONS, filepath.Join(home, ".gemini", "GEMINI.md"), true)
		addFile("antigravity", nodev1.AgentMemoryScope_AGENT_MEMORY_SCOPE_PROJECT, nodev1.AgentMemoryKind_AGENT_MEMORY_KIND_INSTRUCTIONS, filepath.Join(wsDir, "GEMINI.md"), true)
	}
	if detected["opencode"] {
		addFile("opencode", nodev1.AgentMemoryScope_AGENT_MEMORY_SCOPE_GLOBAL, nodev1.AgentMemoryKind_AGENT_MEMORY_KIND_INSTRUCTIONS, filepath.Join(home, ".config", "opencode", "AGENTS.md"), true)
	}
	if detected["copilot"] {
		addFile("copilot", nodev1.AgentMemoryScope_AGENT_MEMORY_SCOPE_PROJECT, nodev1.AgentMemoryKind_AGENT_MEMORY_KIND_INSTRUCTIONS, filepath.Join(wsDir, ".github", "copilot-instructions.md"), true)
		addGlob("copilot", nodev1.AgentMemoryScope_AGENT_MEMORY_SCOPE_PROJECT, nodev1.AgentMemoryKind_AGENT_MEMORY_KIND_RULE, filepath.Join(wsDir, ".github", "instructions"), ".instructions.md")
	}
	return out
}
