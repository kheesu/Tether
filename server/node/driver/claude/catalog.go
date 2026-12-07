package claude

import (
	"os"
	"slices"
	"strings"

	nodev1 "github.com/1molchuan/trizano/server/gen/trizano/node/v1"

	"github.com/1molchuan/trizano/server/internal/l10n"
)

// Option ids, see Session.options.
const (
	optEffort    = "effort"
	optFast      = "fast"
	optUltracode = "ultracode"
	optThinking  = "thinking"
)

var effortTitles = map[string]string{
	"low":    "Low",
	"medium": "Medium",
	"high":   "High",
	"xhigh":  "Extra high",
	"max":    "Max",
}

// catalog maps what initialize and get_settings report to the models and
// modes a session may choose.
func catalog(init *initializeResponse, s *settingsResponse) *nodev1.Agent {
	agent := &nodev1.Agent{
		DefaultModel: "default",
		DefaultMode:  "default",
		SupportsPlan: true,
		// set_model asks the server about ids the CLI does not list.
		CustomModels: true,
		Commands:     slashCommands(init.Commands),
	}
	auto := false
	for _, m := range init.Models {
		if m.Disabled {
			continue
		}
		agent.Models = append(agent.Models, agentModel(m, s))
		auto = auto || m.SupportsAutoMode
	}
	agent.Modes = modes(auto)
	return agent
}

func agentModel(m modelInfo, s *settingsResponse) *nodev1.AgentModel {
	model := &nodev1.AgentModel{Id: m.Value, Title: m.DisplayName, Description: m.Description}
	if m.ResolvedModel != m.Value {
		model.Resolved = m.ResolvedModel
	}
	if m.Value == "default" {
		model.Title = "Default · " + prettyModel(m.ResolvedModel)
	}
	if m.SupportsEffort {
		model.Options = append(model.Options, effortOption(m, s))
	}
	if m.SupportsFastMode {
		model.Options = append(model.Options, &nodev1.AgentOption{
			Id:           optFast,
			Title:        "Fast",
			Description:  l10n.T("Faster output"),
			Role:         nodev1.OptionRole_OPTION_ROLE_SPEED,
			DefaultValue: boolValue(s.Effective.FastMode),
		})
	}
	if slices.Contains(m.SupportedEffortLevels, "xhigh") {
		model.Options = append(model.Options, &nodev1.AgentOption{
			Id:           optUltracode,
			Title:        "Ultracode",
			Description:  l10n.T("xhigh effort + multi-agent workflow orchestration"),
			DefaultValue: "false",
		})
	}
	if m.SupportsThinkingOff {
		model.Options = append(model.Options, &nodev1.AgentOption{
			Id:           optThinking,
			Title:        l10n.T("Extended thinking"),
			Role:         nodev1.OptionRole_OPTION_ROLE_THINKING,
			DefaultValue: "true",
			Restarts:     true,
		})
	}
	return model
}

// effortOption offers the model's effort levels. Its default is the one the
// person's settings give, or "default" that sends none when they give none.
func effortOption(m modelInfo, s *settingsResponse) *nodev1.AgentOption {
	opt := &nodev1.AgentOption{Id: optEffort, Title: l10n.T("Effort"), Role: nodev1.OptionRole_OPTION_ROLE_REASONING}
	for _, level := range m.SupportedEffortLevels {
		opt.Choices = append(opt.Choices, &nodev1.OptionChoice{Id: level, Title: effortTitles[level]})
	}
	configured := []string{
		s.Effective.ModelSettings[m.Value].EffortLevel,
		s.Effective.ModelSettings[m.ResolvedModel].EffortLevel,
		s.Effective.EffortLevel,
	}
	for _, level := range configured {
		if slices.Contains(m.SupportedEffortLevels, level) {
			opt.DefaultValue = level
			return opt
		}
	}
	opt.Choices = append(opt.Choices, &nodev1.OptionChoice{Id: "default", Title: "Default", Description: l10n.T("Follow Claude Code settings")})
	opt.DefaultValue = "default"
	return opt
}

// modes are Claude's permission modes but plan, which is Session.plan.
// auto needs a model that supports it.
func modes(auto bool) []*nodev1.AgentMode {
	out := []*nodev1.AgentMode{
		{Id: "default", Title: l10n.T("Ask each time"), Description: l10n.T("Asks before changing files and running commands"), Level: nodev1.ModeLevel_MODE_LEVEL_ASK},
		{Id: "acceptEdits", Title: l10n.T("Accept edits automatically"), Description: l10n.T("Edits files directly; asks before running commands"), Level: nodev1.ModeLevel_MODE_LEVEL_ACCEPT_EDITS},
	}
	if auto {
		out = append(out, &nodev1.AgentMode{Id: "auto", Title: l10n.T("Auto-approve"), Description: l10n.T("A classifier decides what to let through"), Level: nodev1.ModeLevel_MODE_LEVEL_AUTO})
	}
	out = append(out, &nodev1.AgentMode{Id: "dontAsk", Title: l10n.T("Don't ask (deny anything not pre-approved)"), Description: l10n.T("Denies every action that wasn't allowed in advance"), Level: nodev1.ModeLevel_MODE_LEVEL_READ_ONLY})
	if !bypassPermissionsAvailable(nil) {
		return out
	}
	return append(out, &nodev1.AgentMode{Id: "bypassPermissions", Title: l10n.T("Full access"), Description: l10n.T("Don't ask again"), Level: nodev1.ModeLevel_MODE_LEVEL_FULL_ACCESS})
}

func slashCommands(in []slashCommand) []*nodev1.SlashCommand {
	out := make([]*nodev1.SlashCommand, len(in))
	for i, c := range in {
		out[i] = &nodev1.SlashCommand{Name: c.Name, Description: c.Description, ArgumentHint: c.ArgumentHint, Aliases: c.Aliases}
	}
	return out
}

// asRoot tells whether the node runs as root, for whom Claude Code refuses
// to skip permission checks unless the environment declares a deliberate sandbox.
var asRoot = os.Geteuid() == 0

// bypassPermissionsAvailable mirrors Claude Code's root gate: non-root always
// allows bypassPermissions; root requires IS_SANDBOX=1 or a truthy
// CLAUDE_CODE_BUBBLEWRAP flag in the process or session environment.
func bypassPermissionsAvailable(extraEnv []string) bool {
	if !asRoot {
		return true
	}
	lookup := func(key string) string {
		prefix := key + "="
		for i := len(extraEnv) - 1; i >= 0; i-- {
			if val, ok := strings.CutPrefix(extraEnv[i], prefix); ok {
				return val
			}
		}
		return os.Getenv(key)
	}
	if lookup("IS_SANDBOX") == "1" {
		return true
	}
	switch strings.ToLower(strings.TrimSpace(lookup("CLAUDE_CODE_BUBBLEWRAP"))) {
	case "1", "true", "yes", "on":
		return true
	}
	return false
}

// prettyModel names a model id as Claude's own picker does:
// claude-opus-5-5 is Opus 5.5, claude-haiku-4-5-20251001 is Haiku 4.5.
func prettyModel(id string) string {
	name, ok := strings.CutPrefix(strings.TrimSuffix(id, "[1m]"), "claude-")
	if !ok {
		return id
	}
	parts := strings.Split(name, "-")
	if last := parts[len(parts)-1]; len(parts) > 2 && len(last) == 8 {
		parts = parts[:len(parts)-1] // a release date
	}
	return strings.ToUpper(parts[0][:1]) + parts[0][1:] + " " + strings.Join(parts[1:], ".")
}

func boolValue(b bool) string {
	if b {
		return "true"
	}
	return "false"
}
