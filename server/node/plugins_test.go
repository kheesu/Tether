package node

import (
	"os"
	"path/filepath"
	"testing"

	nodev1 "github.com/kheesu/tether/server/gen/tether/node/v1"
)

func TestLoadAndResolvePlugins(t *testing.T) {
	pluginsRoot := t.TempDir()
	pdir := filepath.Join(pluginsRoot, "tailnet-worker")
	if err := os.MkdirAll(pdir, 0o755); err != nil {
		t.Fatal(err)
	}
	binPath := filepath.Join(pdir, "tailnet-worker")
	if err := os.WriteFile(binPath, []byte("#!/bin/sh\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	skillBody := "---\nname: tailnet-worker\ndescription: test\n---\nUse local_scan.\n"
	if err := os.WriteFile(filepath.Join(pdir, "SKILL.md"), []byte(skillBody), 0o644); err != nil {
		t.Fatal(err)
	}
	manifest := `{
		"id": "tailnet-worker",
		"title": "Tailnet Worker",
		"version": "0.1.0",
		"description": "Local worker",
		"mcp": { "name": "tailnet-worker", "type": "stdio", "command": "./tailnet-worker", "args": ["mcp"] },
		"skill": "SKILL.md",
		"settings": [
			{ "key": "api_format", "env": "TAILNET_LLM_API_FORMAT", "label": "API Format", "type": "select", "default": "openai", "options": [{"value":"openai","label":"OpenAI"}] },
			{ "key": "base_url", "env": "TAILNET_LLM_BASE_URL", "label": "Endpoint URL", "type": "url", "required": true },
			{ "key": "api_key", "env": "TAILNET_LLM_API_KEY", "label": "API Key", "type": "secret" }
		]
	}`
	if err := os.WriteFile(filepath.Join(pdir, "plugin.json"), []byte(manifest), 0o644); err != nil {
		t.Fatal(err)
	}

	loaded := loadPlugins([]string{pluginsRoot})
	if len(loaded) != 1 {
		t.Fatalf("expected 1 plugin, got %d", len(loaded))
	}
	p := loaded[0]
	if p.Proto.Error != "" || !p.Proto.HasMcp || !p.Proto.HasSkill || len(p.Proto.Settings) != 3 {
		t.Fatalf("unexpected loaded plugin: %+v", p.Proto)
	}

	// Disabled plugin produces no MCP servers.
	if got := resolvePluginMCPServers(loaded, &nodev1.NodeSettings{}, nil); len(got) != 0 {
		t.Fatalf("expected 0 servers when disabled, got %+v", got)
	}

	// Enabled plugin missing required base_url produces no MCP servers.
	nsMissing := &nodev1.NodeSettings{
		Plugins: map[string]*nodev1.PluginSettings{
			"tailnet-worker": {Enabled: true, Values: map[string]string{}},
		},
	}
	if got := resolvePluginMCPServers(loaded, nsMissing, nil); len(got) != 0 {
		t.Fatalf("expected 0 servers when required setting missing, got %+v", got)
	}

	// Enabled via Hub fleet defaults works with empty per-node NodeSettings.
	fleetDefaults := &nodev1.FleetConfig{
		PluginDefaults: map[string]*nodev1.PluginSettings{
			"tailnet-worker": {
				Enabled: true,
				Values: map[string]string{
					"base_url": "https://openrouter.ai/api/v1",
					"api_key":  "sk-or-fleet",
				},
			},
		},
	}
	gotFleet := resolvePluginMCPServers(loaded, &nodev1.NodeSettings{}, fleetDefaults)
	if len(gotFleet) != 1 || gotFleet[0].Env["TAILNET_LLM_BASE_URL"] != "https://openrouter.ai/api/v1" || gotFleet[0].Env["TAILNET_LLM_API_KEY"] != "sk-or-fleet" {
		t.Fatalf("expected fleet defaults to activate plugin, got %+v", gotFleet)
	}

	// Per-node override wins on base_url while inheriting api_key from fleet defaults.
	nsOverride := &nodev1.NodeSettings{
		Plugins: map[string]*nodev1.PluginSettings{
			"tailnet-worker": {
				Enabled: true,
				Values: map[string]string{
					"base_url": "http://127.0.0.1:9931/v1",
				},
			},
		},
	}
	got := resolvePluginMCPServers(loaded, nsOverride, fleetDefaults)
	if len(got) != 1 {
		t.Fatalf("expected 1 MCP server, got %d", len(got))
	}
	if got[0].Name != "tailnet-worker" || got[0].Command != binPath {
		t.Fatalf("unexpected server: %+v", got[0])
	}
	if got[0].Env["TAILNET_LLM_API_FORMAT"] != "openai" ||
		got[0].Env["TAILNET_LLM_BASE_URL"] != "http://127.0.0.1:9931/v1" ||
		got[0].Env["TAILNET_LLM_API_KEY"] != "sk-or-fleet" {
		t.Fatalf("unexpected env: %+v", got[0].Env)
	}

	// Skill sync installs on enable and cleanly removes on disable.
	home := t.TempDir()
	syncPluginSkills(home, loaded, nsOverride, fleetDefaults)
	claudeSkill := filepath.Join(home, ".claude", "skills", "tailnet-worker", "SKILL.md")
	if b, err := os.ReadFile(claudeSkill); err != nil || string(b) != skillBody {
		t.Fatalf("expected installed skill, err=%v got=%q", err, b)
	}
	syncPluginSkills(home, loaded, &nodev1.NodeSettings{}, nil)
	if _, err := os.Stat(claudeSkill); !os.IsNotExist(err) {
		t.Fatalf("expected managed skill removed when plugin disabled, err=%v", err)
	}
}
