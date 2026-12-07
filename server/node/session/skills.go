package session

import (
	"bufio"
	"os"
	"path/filepath"
	"slices"
	"strings"

	nodev1 "github.com/kheesu/tether/server/gen/tether/node/v1"
)

// DiscoverSkills scans standard global and workspace SKILL.md directories across
// Claude, Codex, and Agent Skills conventions. Workspace skills override global
// skills sharing the same lowercase name.
func DiscoverSkills(homeDir, workspaceDir string) []*nodev1.Skill {
	byName := make(map[string]*nodev1.Skill)
	scan := func(root, source string) {
		if root == "" {
			return
		}
		entries, err := os.ReadDir(root)
		if err != nil {
			return
		}
		for _, e := range entries {
			if !e.IsDir() {
				continue
			}
			skillFile := filepath.Join(root, e.Name(), "SKILL.md")
			sk, ok := parseSkillFile(skillFile, e.Name(), source)
			if !ok {
				continue
			}
			key := strings.ToLower(sk.Name)
			// Workspace entries always win over global entries; first seen wins within same scope.
			if prev, exists := byName[key]; !exists || (prev.Source != "workspace" && source == "workspace") {
				byName[key] = sk
			}
		}
	}

	if homeDir != "" {
		scan(filepath.Join(homeDir, ".agents", "skills"), "global")
		scan(filepath.Join(homeDir, ".claude", "skills"), "global")
		scan(filepath.Join(homeDir, ".codex", "skills"), "global")
	}
	if workspaceDir != "" {
		scan(filepath.Join(workspaceDir, ".agents", "skills"), "workspace")
		scan(filepath.Join(workspaceDir, ".claude", "skills"), "workspace")
		scan(filepath.Join(workspaceDir, ".codex", "skills"), "workspace")
	}

	out := make([]*nodev1.Skill, 0, len(byName))
	for _, sk := range byName {
		out = append(out, sk)
	}
	slices.SortFunc(out, func(a, b *nodev1.Skill) int {
		if a.Source != b.Source {
			if a.Source == "workspace" {
				return -1
			}
			return 1
		}
		return strings.Compare(strings.ToLower(a.Name), strings.ToLower(b.Name))
	})
	return out
}

func parseSkillFile(path, fallbackName, source string) (*nodev1.Skill, bool) {
	f, err := os.Open(path)
	if err != nil {
		return nil, false
	}
	defer f.Close()

	sk := &nodev1.Skill{
		Name:   fallbackName,
		Source: source,
		Path:   filepath.ToSlash(path),
	}

	sc := bufio.NewScanner(f)
	sc.Buffer(make([]byte, 0, 8192), 64*1024)
	inFrontmatter := false
	lineNo := 0
	for sc.Scan() {
		line := strings.TrimRight(sc.Text(), "\r")
		lineNo++
		if lineNo == 1 {
			if strings.TrimSpace(line) == "---" {
				inFrontmatter = true
				continue
			}
			break
		}
		if inFrontmatter {
			if strings.TrimSpace(line) == "---" {
				break
			}
			k, v, ok := strings.Cut(line, ":")
			if !ok {
				continue
			}
			key := strings.ToLower(strings.TrimSpace(k))
			val := trimYAMLQuote(strings.TrimSpace(v))
			switch key {
			case "name":
				if val != "" {
					sk.Name = val
				}
			case "description":
				sk.Description = val
			case "argument-hint", "argument_hint":
				sk.ArgumentHint = val
			}
		}
	}
	if sk.Name == "" {
		return nil, false
	}
	return sk, true
}

func trimYAMLQuote(s string) string {
	if len(s) >= 2 && ((s[0] == '"' && s[len(s)-1] == '"') || (s[0] == '\'' && s[len(s)-1] == '\'')) {
		return s[1 : len(s)-1]
	}
	return s
}

// mergeSkillCommands appends discovered cross-agent skills to a session's
// command list without duplicating commands already provided by the agent.
func mergeSkillCommands(existing []*nodev1.SlashCommand, skills []*nodev1.Skill) []*nodev1.SlashCommand {
	if len(skills) == 0 {
		return existing
	}
	seen := make(map[string]bool, len(existing))
	for _, c := range existing {
		seen[strings.ToLower(c.Name)] = true
		for _, a := range c.Aliases {
			seen[strings.ToLower(a)] = true
		}
	}
	out := slices.Clone(existing)
	for _, sk := range skills {
		key := strings.ToLower(sk.Name)
		if seen[key] {
			continue
		}
		seen[key] = true
		desc := sk.Description
		if desc == "" {
			desc = "Skill (" + sk.Source + ")"
		}
		out = append(out, &nodev1.SlashCommand{
			Name:         sk.Name,
			Description:  desc,
			ArgumentHint: sk.ArgumentHint,
		})
	}
	return out
}
