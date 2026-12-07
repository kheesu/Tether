package session

import (
	"fmt"
	"regexp"
	"strings"

	nodev1 "github.com/1molchuan/trizano/server/gen/trizano/node/v1"
)

// PermissionPosture is the coarse permission stance shared across agents when
// mapping a parent session's mode onto a delegated child of a different agent.
type PermissionPosture int

const (
	PostureUnknown PermissionPosture = iota
	PostureCautious
	PostureAutoEdit
	PostureAuto
	PostureFullAuto
)

// ClassifyMode categorizes an agent-specific permission mode id into a posture.
func ClassifyMode(mode string) PermissionPosture {
	m := strings.ToLower(strings.TrimSpace(mode))
	switch {
	case m == "":
		return PostureUnknown
	case strings.Contains(m, "bypass"), strings.Contains(m, "yolo"),
		strings.Contains(m, "danger"), strings.Contains(m, "full-auto"),
		strings.Contains(m, "full_auto"), strings.Contains(m, "full-access"),
		strings.Contains(m, "full_access"), strings.Contains(m, "never"),
		strings.Contains(m, "allow_all"), strings.Contains(m, "allow-all"),
		strings.Contains(m, "autopilot"), strings.Contains(m, "unattended"):
		return PostureFullAuto
	case m == "auto", strings.Contains(m, "auto-approve"), strings.Contains(m, "auto_approve"):
		return PostureAuto
	case strings.Contains(m, "accept"), strings.Contains(m, "auto-edit"),
		strings.Contains(m, "auto_edit"), strings.Contains(m, "workspace-write"),
		strings.Contains(m, "workspace_write"), m == "edit", m == "code":
		return PostureAutoEdit
	case strings.Contains(m, "dontask"), strings.Contains(m, "dont_ask"),
		strings.Contains(m, "default"), strings.Contains(m, "read-only"),
		strings.Contains(m, "read_only"), strings.Contains(m, "on-request"),
		strings.Contains(m, "ask"), strings.Contains(m, "plan"),
		strings.Contains(m, "manual"), strings.Contains(m, "suggest"),
		strings.Contains(m, "cautious"):
		return PostureCautious
	default:
		return PostureUnknown
	}
}

func modePosture(m *nodev1.AgentMode) PermissionPosture {
	switch m.Level {
	case nodev1.ModeLevel_MODE_LEVEL_FULL_ACCESS:
		return PostureFullAuto
	case nodev1.ModeLevel_MODE_LEVEL_AUTO:
		return PostureAuto
	case nodev1.ModeLevel_MODE_LEVEL_ACCEPT_EDITS:
		return PostureAutoEdit
	case nodev1.ModeLevel_MODE_LEVEL_READ_ONLY, nodev1.ModeLevel_MODE_LEVEL_ASK:
		return PostureCautious
	}
	return ClassifyMode(m.Id)
}

// ResolveDelegationMode selects the child session's permission mode with
// precedence: explicitMode > settingsDefault > default auto posture
// (PostureAuto -> PostureAutoEdit -> target.DefaultMode, never silently
// escalating to PostureFullAuto).
func ResolveDelegationMode(target *nodev1.Agent, explicitMode, settingsDefault, _, _ string) string {
	if explicitMode != "" {
		return explicitMode
	}
	if settingsDefault != "" && agentAllowsMode(target, settingsDefault) {
		return settingsDefault
	}
	for _, posture := range []PermissionPosture{PostureAuto, PostureAutoEdit} {
		for _, m := range target.Modes {
			if modePosture(m) == posture {
				return m.Id
			}
		}
	}
	return target.DefaultMode
}

// ResolveDelegationModel selects the child session's model with precedence:
// explicitModel > settingsDefault > target default.
func ResolveDelegationModel(target *nodev1.Agent, explicitModel, settingsDefault string) string {
	if explicitModel != "" {
		return explicitModel
	}
	if settingsDefault != "" && agentAllowsModel(target, settingsDefault) {
		return settingsDefault
	}
	return target.DefaultModel
}

// ResolveDiscussionMode selects a discussion participant's permission mode and
// plan flag. Unless explicitMode or canEdit is set, participants run with
// plan=false in a true read-only sandbox/mode (excluding Claude's dontAsk) or
// an ASK mode so session-level read-only policy can gate tool calls cleanly.
func ResolveDiscussionMode(target *nodev1.Agent, explicitMode string, canEdit bool) (mode string, plan bool) {
	if explicitMode != "" {
		return explicitMode, false
	}
	if canEdit {
		return ResolveDelegationMode(target, "", "", "", ""), false
	}
	for _, m := range target.Modes {
		if isReadOnlySandboxID(m.Id) || (m.Level == nodev1.ModeLevel_MODE_LEVEL_READ_ONLY && !isDontAskMode(m.Id)) {
			return m.Id, false
		}
	}
	for _, m := range target.Modes {
		if m.Level == nodev1.ModeLevel_MODE_LEVEL_ASK {
			return m.Id, false
		}
	}
	return target.DefaultMode, false
}

func isReadOnlySandboxID(id string) bool {
	s := strings.ToLower(strings.TrimSpace(id))
	return s == "read-only" || s == "read_only" || s == "readonly"
}

func isDontAskMode(id string) bool {
	s := strings.ToLower(strings.TrimSpace(id))
	return s == "dontask" || s == "dont_ask" || s == "dont-ask"
}

func agentAllowsMode(a *nodev1.Agent, mode string) bool {
	if len(a.Modes) == 0 {
		return true
	}
	return find(a.Modes, mode) != nil
}

func agentAllowsModel(a *nodev1.Agent, model string) bool {
	if len(a.Models) == 0 || a.CustomModels {
		return true
	}
	return find(a.Models, model) != nil
}

// DelegationMention is a parsed #agent or cross-node #node/agent reference.
type DelegationMention struct {
	NodeID    string
	AgentID   string
	Workspace string
}

var (
	// Matches composer-inserted chips like [#Claude Code](trizano-delegate://vps-89/claude?ws=workspaces/1)
	chipDelegateRe = regexp.MustCompile(`\[#([^\]]+)\]\(trizano-delegate://([^/\s)]+)/([^?\s)]+)(?:\?ws=([^\s)]+))?\)`)
	// Matches composer-inserted session chips like [@Title](trizano-session://vps-89/sessions/abc)
	chipSessionRe = regexp.MustCompile(`\[@([^\]]+)\]\(trizano-session://([^/\s)]+)/(sessions/[^\s)]+)\)`)
	// Matches plain #agent or ＃agent (also directly after CJK characters without requiring a space,
	// while avoiding URL/identifier fragments like foo#claude or example.com#codex).
	plainAgentRe = regexp.MustCompile(`(^|[^a-zA-Z0-9_/.:])[#＃]([a-zA-Z0-9_-]+(?:/[a-zA-Z0-9_-]+)?)`) // i18n-ignore
)

// RewriteDelegationMentions translates UI delegation chips and plain #agent /
// ＃agent mentions into clean natural text plus an explicit model-facing
// instruction pointing the agent to "$TRIZANO_CLI" and trizano-delegation.
func RewriteDelegationMentions(text string, knownAgents map[string]bool) string {
	var delegates []DelegationMention
	var sessions []string
	seen := make(map[string]bool)
	addDelegate := func(m DelegationMention) {
		key := m.NodeID + "/" + m.AgentID + "/" + m.Workspace
		if !seen[key] {
			seen[key] = true
			delegates = append(delegates, m)
		}
	}

	out := chipDelegateRe.ReplaceAllStringFunc(text, func(raw string) string {
		m := chipDelegateRe.FindStringSubmatch(raw)
		label, nodeID, agentID, ws := m[1], m[2], m[3], m[4]
		if nodeID == "local-self" {
			nodeID = ""
		}
		addDelegate(DelegationMention{NodeID: nodeID, AgentID: agentID, Workspace: ws})
		return label
	})

	out = chipSessionRe.ReplaceAllStringFunc(out, func(raw string) string {
		m := chipSessionRe.FindStringSubmatch(raw)
		label, nodeID, sess := m[1], m[2], m[3]
		ref := nodeID + "/" + sess
		sessions = append(sessions, ref)
		return fmt.Sprintf("%s (%s)", label, ref)
	})

	matches := plainAgentRe.FindAllStringSubmatch(out, -1)
	for _, m := range matches {
		token := m[2]
		var nodeID, agentID string
		if strings.Contains(token, "/") {
			nodeID, agentID, _ = strings.Cut(token, "/")
		} else {
			agentID = token
		}
		canonical := canonicalAgentAlias(agentID, knownAgents, nodeID != "")
		if canonical != "" {
			addDelegate(DelegationMention{NodeID: nodeID, AgentID: canonical})
		}
	}

	if len(delegates) == 0 && len(sessions) == 0 {
		return text
	}

	var b strings.Builder
	b.WriteString(out)
	b.WriteString("\n\n[trizano orchestration]")
	if len(delegates) > 0 {
		b.WriteString("\nDelegate to the requested agent(s) using \"$TRIZANO_CLI\" (see skill trizano-delegation):")
		for _, d := range delegates {
			fmt.Fprintf(&b, "\n- agent=%s", d.AgentID)
			if d.NodeID != "" {
				fmt.Fprintf(&b, " --node %s", d.NodeID)
			}
			if d.Workspace != "" {
				fmt.Fprintf(&b, " --workspace %s", d.Workspace)
			}
			b.WriteString(" (pass --watch to be resumed automatically when child sessions complete)")
		}
	}
	if len(sessions) > 0 {
		b.WriteString("\nReferenced sessions you can inspect via \"$TRIZANO_CLI\" thread read <ref>:")
		for _, ref := range sessions {
			fmt.Fprintf(&b, "\n- %s", ref)
		}
	}
	return b.String()
}

var builtinAgentIDs = map[string]bool{
	"claude":      true,
	"codex":       true,
	"antigravity": true,
	"opencode":    true,
	"copilot":     true,
}

func canonicalAgentAlias(raw string, known map[string]bool, remote bool) string {
	id := strings.ToLower(strings.TrimSpace(raw))
	aliases := map[string]string{
		"claude-code": "claude",
		"claudecode":  "claude",
		"agy":         "antigravity",
		"antigravity": "antigravity",
	}
	if mapped, ok := aliases[id]; ok {
		id = mapped
	}
	if known[id] || (remote && builtinAgentIDs[id]) {
		return id
	}
	return ""
}
