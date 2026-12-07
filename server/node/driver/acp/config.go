package acp

import (
	"encoding/json"
	"strconv"

	nodev1 "github.com/1molchuan/trizano/server/gen/trizano/node/v1"
	"github.com/1molchuan/trizano/server/node/driver"

	"github.com/1molchuan/trizano/server/internal/l10n"
)

// emptyChoice stands for a choice whose ACP value is "", which an option id
// cannot be.
const emptyChoice = "_empty"

// offer is what the agent offers for a conversation and what it runs with.
type offer struct {
	catalog   driver.Catalog
	selection driver.Selection
	// Ids of the config options choosing the model and the mode, if the agent has them.
	modelConfig string
	modeConfig  string
	booleans    map[string]bool // ids of boolean config options
}

// parseOffer reads config options and the older mode and model states. The
// thought level and model_config options belong to the current model; the
// other options belong to the agent. Catalog fields without a source stay nil.
func parseOffer(agentID string, config []configOption, legacyModes *modeState, legacyModels *modelState) offer {
	o := offer{
		catalog:   driver.Catalog{Options: []*nodev1.AgentOption{}},
		selection: driver.Selection{Options: map[string]string{}},
		booleans:  map[string]bool{},
	}
	var modelOptions []*nodev1.AgentOption
	for _, opt := range config {
		switch {
		case opt.Type == "select" && (opt.Category == "model" || opt.ID == "model"):
			o.modelConfig = opt.ID
			o.catalog.Models = []*nodev1.AgentModel{}
			for _, c := range choices(opt.Options) {
				o.catalog.Models = append(o.catalog.Models, &nodev1.AgentModel{Id: c.Value, Title: c.Name, Description: c.Description})
			}
			json.Unmarshal(opt.CurrentValue, &o.selection.Model)
		case opt.Type == "select" && (opt.Category == "mode" || opt.ID == "mode"):
			o.modeConfig = opt.ID
			o.catalog.Modes = []*nodev1.AgentMode{}
			for _, c := range choices(opt.Options) {
				o.catalog.Modes = append(o.catalog.Modes, &nodev1.AgentMode{Id: c.Value, Title: c.Name, Description: c.Description, Level: modeLevel(agentID, c.Value)})
			}
			json.Unmarshal(opt.CurrentValue, &o.selection.Mode)
		case opt.Type != "select" && opt.Type != "boolean":
		case opt.Category == "thought_level" || (opt.Category == "thinking" && opt.Type == "select"):
			modelOptions = append(modelOptions, o.option(opt, nodev1.OptionRole_OPTION_ROLE_REASONING))
		case opt.Category == "model_config":
			modelOptions = append(modelOptions, o.option(opt, nodev1.OptionRole_OPTION_ROLE_UNSPECIFIED))
		default:
			o.catalog.Options = append(o.catalog.Options, o.option(opt, nodev1.OptionRole_OPTION_ROLE_UNSPECIFIED))
		}
	}
	if o.modeConfig == "" && legacyModes != nil {
		o.catalog.Modes = []*nodev1.AgentMode{}
		for _, m := range legacyModes.AvailableModes {
			o.catalog.Modes = append(o.catalog.Modes, &nodev1.AgentMode{Id: m.ID, Title: m.Name, Description: m.Description, Level: modeLevel(agentID, m.ID)})
		}
		o.selection.Mode = legacyModes.CurrentModeID
	}
	if o.modelConfig == "" && legacyModels != nil {
		o.catalog.Models = []*nodev1.AgentModel{}
		for _, m := range legacyModels.AvailableModels {
			o.catalog.Models = append(o.catalog.Models, &nodev1.AgentModel{Id: m.ModelID, Title: m.Name, Description: m.Description})
		}
		o.selection.Model = legacyModels.CurrentModelID
	}
	if m := o.model(o.selection.Model); m != nil {
		m.Options = modelOptions
	}
	return o
}

// option describes a config option and records its current value.
func (o *offer) option(opt configOption, role nodev1.OptionRole) *nodev1.AgentOption {
	value := currentValue(opt)
	o.selection.Options[opt.ID] = value
	o.booleans[opt.ID] = opt.Type == "boolean"
	desc := &nodev1.AgentOption{Id: opt.ID, Title: opt.Name, Description: opt.Description, Role: role, DefaultValue: value}
	if opt.Type == "select" {
		for _, c := range choices(opt.Options) {
			desc.Choices = append(desc.Choices, &nodev1.OptionChoice{Id: choiceID(c.Value), Title: c.Name, Description: c.Description})
		}
	}
	return desc
}

func (o offer) model(id string) *nodev1.AgentModel {
	for _, m := range o.catalog.Models {
		if m.Id == id {
			return m
		}
	}
	return nil
}

// choices flattens the choices of a select option, which may come in groups.
func choices(raw json.RawMessage) []selectOption {
	var options []selectOption
	json.Unmarshal(raw, &options)
	var leaves []selectOption
	for _, o := range options {
		if len(o.Options) > 0 || o.Group != "" || o.GroupID != "" {
			leaves = append(leaves, o.Options...)
		} else {
			leaves = append(leaves, o)
		}
	}
	return leaves
}

func currentValue(opt configOption) string {
	if opt.Type == "boolean" {
		var b bool
		json.Unmarshal(opt.CurrentValue, &b)
		return strconv.FormatBool(b)
	}
	var s string
	json.Unmarshal(opt.CurrentValue, &s)
	return choiceID(s)
}

func choiceID(value string) string {
	if value == "" {
		return emptyChoice
	}
	return value
}

// wireValue is the value session/set_config_option takes for an option value.
func wireValue(boolean bool, value string) any {
	switch {
	case boolean:
		return value == "true"
	case value == emptyChoice:
		return ""
	}
	return value
}

// antigravitySkipPermissionsMode launches `agy acp --dangerously-skip-permissions`.
const antigravitySkipPermissionsMode = "dangerously-skip-permissions"

func appendAntigravitySkipMode(modes []*nodev1.AgentMode) []*nodev1.AgentMode {
	for _, m := range modes {
		if m.Id == antigravitySkipPermissionsMode {
			return modes
		}
	}
	return append(modes, &nodev1.AgentMode{
		Id:          antigravitySkipPermissionsMode,
		Title:       l10n.T("Full access"),
		Description: l10n.T("Skip permission checks and approve every tool action automatically (takes effect after the agent process restarts)"),
		Level:       nodev1.ModeLevel_MODE_LEVEL_FULL_ACCESS,
	})
}

// modeLevel tells how far a mode lets the agent act unasked, by the ids
// agents are known to use.
func modeLevel(agentID, id string) nodev1.ModeLevel {
	if agentID == "opencode" && id == "plan" {
		return nodev1.ModeLevel_MODE_LEVEL_READ_ONLY
	}
	switch id {
	case "read-only", "read_only":
		return nodev1.ModeLevel_MODE_LEVEL_READ_ONLY
	case "default":
		return nodev1.ModeLevel_MODE_LEVEL_ASK
	case "accept-edits", "acceptEdits", "auto_edit", "auto-edit":
		return nodev1.ModeLevel_MODE_LEVEL_ACCEPT_EDITS
	case "auto":
		return nodev1.ModeLevel_MODE_LEVEL_AUTO
	case "yolo", "bypassPermissions", "allow_all", "allow-all",
		antigravitySkipPermissionsMode,
		"https://agentclientprotocol.com/protocol/session-modes#autopilot":
		return nodev1.ModeLevel_MODE_LEVEL_FULL_ACCESS
	}
	return nodev1.ModeLevel_MODE_LEVEL_UNSPECIFIED
}
