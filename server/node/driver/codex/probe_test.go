package codex

import (
	"encoding/json"
	"os"
	"slices"
	"testing"

	nodev1 "github.com/kheesu/tether/server/gen/tether/node/v1"
)

// fixture is what Codex 0.172.0 answered on a Mac without a login.
func fixture(t *testing.T) *probed {
	t.Helper()
	data, err := os.ReadFile("testdata/probe.json")
	if err != nil {
		t.Fatal(err)
	}
	var raw struct {
		Models  modelListResponse             `json:"model/list hidden"`
		Config  configReadResponse            `json:"config/read"`
		Account accountResponse               `json:"account/read"`
		Collab  collaborationModeListResponse `json:"collaborationMode/list"`
	}
	if err := json.Unmarshal(data, &raw); err != nil {
		t.Fatal(err)
	}
	return &probed{models: raw.Models.Data, config: raw.Config.Config, account: raw.Account, collab: raw.Collab}
}

func choiceIDs(opt *nodev1.AgentOption) []string {
	var ids []string
	for _, c := range opt.Choices {
		ids = append(ids, c.Id)
	}
	return ids
}

func findModel(t *testing.T, agent *nodev1.Agent, id string) *nodev1.AgentModel {
	t.Helper()
	i := slices.IndexFunc(agent.Models, func(m *nodev1.AgentModel) bool { return m.Id == id })
	if i < 0 {
		t.Fatalf("no model %s", id)
	}
	return agent.Models[i]
}

func option(t *testing.T, m *nodev1.AgentModel, id string) *nodev1.AgentOption {
	t.Helper()
	i := slices.IndexFunc(m.Options, func(o *nodev1.AgentOption) bool { return o.Id == id })
	if i < 0 {
		t.Fatalf("%s has no option %s", m.Id, id)
	}
	return m.Options[i]
}

func TestCatalog(t *testing.T) {
	agent := catalog(fixture(t))
	hidden := 0
	for _, m := range agent.Models {
		if m.Hidden {
			hidden++
		}
	}
	if len(agent.Models) != 14 || hidden != 3 {
		t.Fatalf("%d models, %d hidden", len(agent.Models), hidden)
	}
	if agent.DefaultModel != "gpt-6.2-sol" || !agent.SupportsPlan {
		t.Errorf("default model %q, plan %v", agent.DefaultModel, agent.SupportsPlan)
	}
	if agent.Warning != "Codex 未登录：在终端运行 codex login" {
		t.Errorf("warning %q", agent.Warning)
	}

	gpt55 := findModel(t, agent, "gpt-5.5")
	effort := option(t, gpt55, optEffort)
	if !slices.Equal(choiceIDs(effort), []string{"low", "medium", "high", "xhigh"}) || effort.DefaultValue != "medium" ||
		effort.Choices[3].Title != "Extra high" || effort.Role != nodev1.OptionRole_OPTION_ROLE_REASONING {
		t.Errorf("gpt-5.5 effort %v", effort)
	}
	if gpt55.Title != "GPT-5.5" || gpt55.Upgrade != "gpt-6-sol" {
		t.Errorf("gpt-5.5 %v", gpt55)
	}

	tier := option(t, findModel(t, agent, "gpt-6-sol"), optServiceTier)
	if !slices.Equal(choiceIDs(tier), []string{"default", "priority"}) || tier.DefaultValue != "priority" ||
		tier.Choices[0].Title != "Standard" || tier.Choices[1].Title != "Fast" || tier.Role != nodev1.OptionRole_OPTION_ROLE_SPEED {
		t.Errorf("gpt-6-sol tier %v", tier)
	}
	if tier := option(t, findModel(t, agent, "gpt-6.2-sol"), optServiceTier); tier.DefaultValue != "default" {
		t.Errorf("gpt-6.2-sol tier default %q", tier.DefaultValue)
	}
	if m := findModel(t, agent, "gpt-daybreak-blue-latest"); len(m.Options) != 1 || !m.Hidden {
		t.Errorf("daybreak %v", m)
	}
}

func TestCatalogConfig(t *testing.T) {
	r := fixture(t)
	model, effort, tier := "gpt-5.5", "high", "fast"
	r.config.Model, r.config.ModelReasoningEffort, r.config.ServiceTier = &model, &effort, &tier
	r.account.Account = json.RawMessage(`{"type":"chatgpt","email":"a@b.c"}`)
	agent := catalog(r)
	if agent.DefaultModel != "gpt-5.5" || agent.Warning != "" {
		t.Fatalf("default %q, warning %q", agent.DefaultModel, agent.Warning)
	}
	gpt55 := findModel(t, agent, "gpt-5.5")
	if v := option(t, gpt55, optEffort).DefaultValue; v != "high" {
		t.Errorf("configured effort default %q", v)
	}
	if v := option(t, gpt55, optServiceTier).DefaultValue; v != "priority" {
		t.Errorf("configured tier default %q", v)
	}
	if v := option(t, findModel(t, agent, "gpt-6.2-sol"), optEffort).DefaultValue; v != "low" {
		t.Errorf("other model's effort default %q", v)
	}
}

// Without a model in config.toml its effort is the default model's, and its
// tier wins over a model's own default.
func TestCatalogConfigNoModel(t *testing.T) {
	r := fixture(t)
	effort, tier := "high", "flex"
	r.config.ModelReasoningEffort, r.config.ServiceTier = &effort, &tier
	sol := slices.IndexFunc(r.models, func(m model) bool { return m.ID == "gpt-6-sol" })
	r.models[sol].ServiceTiers = append(r.models[sol].ServiceTiers, r.models[sol].ServiceTiers[0])
	r.models[sol].ServiceTiers[1].ID = "flex"
	agent := catalog(r)
	if v := option(t, findModel(t, agent, "gpt-6.2-sol"), optEffort).DefaultValue; v != "high" {
		t.Errorf("default model's effort default %q", v)
	}
	if v := option(t, findModel(t, agent, "gpt-5.5"), optEffort).DefaultValue; v != "medium" {
		t.Errorf("other model's effort default %q", v)
	}
	if v := option(t, findModel(t, agent, "gpt-6-sol"), optServiceTier).DefaultValue; v != "flex" {
		t.Errorf("configured tier default %q", v)
	}
	if v := option(t, findModel(t, agent, "gpt-6-luna"), optServiceTier).DefaultValue; v != "priority" {
		t.Errorf("model's own tier default %q", v)
	}
}
