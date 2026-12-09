package hub_test

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"connectrpc.com/connect/v2"

	hubv1 "github.com/kheesu/tether/server/gen/tether/hub/v1"
	"github.com/kheesu/tether/server/gen/tether/hub/v1/hubv1connect"
	nodev1 "github.com/kheesu/tether/server/gen/tether/node/v1"
	"github.com/kheesu/tether/server/gen/tether/node/v1/nodev1connect"
	"github.com/kheesu/tether/server/hub"
)

func TestFleetConfigThroughHub(t *testing.T) {
	bin := tools(t)
	th := startHub(t, bin, hub.Config{})
	waitFor(t, th.events, "local node online", nodeOnline("nodes/"+th.local))

	fleet := hubv1connect.NewFleetServiceClient(th.client(""))
	got, err := fleet.GetFleetConfig(th.ctx, &hubv1.GetFleetConfigRequest{})
	if err != nil {
		t.Fatalf("GetFleetConfig: %v", err)
	}
	if got.Config.GetGlobalInstructions() != "" || len(got.Config.GetSkills()) != 0 {
		t.Fatalf("expected empty initial fleet config, got %+v", got.Config)
	}

	// Update fleet config on hub and verify it syncs cleanly to the online local node.
	want := &nodev1.FleetConfig{
		GlobalInstructions: "Always verify changes with unit tests.",
		Skills: []*nodev1.FleetSkill{
			{
				Id:      "hub-review",
				Title:   "Hub Review",
				Content: "---\nname: hub-review\ndescription: Review checklist\n---\nCheck edge cases.\n",
				Enabled: true,
			},
		},
		PluginDefaults: map[string]*nodev1.PluginSettings{
			"tailnet-worker": {
				Enabled: true,
				Values: map[string]string{
					"base_url": "https://openrouter.ai/api/v1",
					"api_key":  "sk-or-test",
				},
			},
		},
	}
	upd, err := fleet.UpdateFleetConfig(th.ctx, &hubv1.UpdateFleetConfigRequest{Config: want})
	if err != nil {
		t.Fatalf("UpdateFleetConfig: %v", err)
	}
	if len(upd.SyncErrors) != 0 {
		t.Fatalf("unexpected sync errors: %v", upd.SyncErrors)
	}

	home, err := os.UserHomeDir()
	if err != nil {
		t.Fatal(err)
	}
	skillPath := filepath.Join(home, ".claude", "skills", "hub-review", "SKILL.md")
	if b, err := os.ReadFile(skillPath); err != nil || !strings.Contains(string(b), "Check edge cases.") {
		t.Fatalf("expected hub skill materialized on node at %s: err=%v got=%q", skillPath, err, b)
	}
	claudeMD := filepath.Join(home, ".claude", "CLAUDE.md")
	if b, err := os.ReadFile(claudeMD); err != nil || !strings.Contains(string(b), "Always verify changes with unit tests.") {
		t.Fatalf("expected fleet instructions in %s: err=%v got=%q", claudeMD, err, b)
	}

	// Direct SyncFleetConfig through /nodes/{node}/ proxy must be forbidden (hub-only).
	nodeSys := nodev1connect.NewSystemServiceClient(th.client("/nodes/" + th.local))
	if _, err := nodeSys.SyncFleetConfig(th.ctx, &nodev1.SyncFleetConfigRequest{Config: want}); connect.CodeOf(err) != connect.CodePermissionDenied {
		t.Fatalf("expected PermissionDenied for proxied SyncFleetConfig, got %v", err)
	}

	// Validation rejects reserved skill id.
	bad := &nodev1.FleetConfig{
		Skills: []*nodev1.FleetSkill{{Id: "tether-delegation", Content: "x", Enabled: true}},
	}
	if _, err := fleet.UpdateFleetConfig(th.ctx, &hubv1.UpdateFleetConfigRequest{Config: bad}); connect.CodeOf(err) != connect.CodeInvalidArgument {
		t.Fatalf("expected InvalidArgument for reserved skill id, got %v", err)
	}
}
