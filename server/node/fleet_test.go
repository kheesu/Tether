package node

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	nodev1 "github.com/kheesu/tether/server/gen/tether/node/v1"
)

func TestSpliceManagedBlockPreservesUserContent(t *testing.T) {
	// 1. Append to existing user file.
	user := "# My Personal Rules\nAlways use gofmt.\n"
	got, changed := spliceManagedBlock(user, "Use tailnet-worker for bulk scans.")
	if !changed {
		t.Fatal("expected change")
	}
	if !strings.HasPrefix(got, "# My Personal Rules\nAlways use gofmt.\n\n"+fleetBlockStart) {
		t.Fatalf("user content not preserved:\n%s", got)
	}

	// 2. Idempotent re-apply produces changed=false.
	got2, changed := spliceManagedBlock(got, "Use tailnet-worker for bulk scans.")
	if changed || got2 != got {
		t.Fatalf("expected idempotent splice, changed=%v", changed)
	}

	// 3. Update replaces only inside the fenced block, keeping surrounding text.
	withAfter := got + "\n# Footer\nKeep this.\n"
	updated, changed := spliceManagedBlock(withAfter, "Updated rule.")
	if !changed || !strings.Contains(updated, "Always use gofmt.") || !strings.Contains(updated, "Updated rule.") || !strings.Contains(updated, "# Footer\nKeep this.") {
		t.Fatalf("unexpected updated content:\n%s", updated)
	}

	// 4. Clearing body removes only the fenced block.
	cleared, changed := spliceManagedBlock(updated, "")
	if !changed || strings.Contains(cleared, fleetBlockStart) || !strings.Contains(cleared, "Always use gofmt.") || !strings.Contains(cleared, "# Footer\nKeep this.") {
		t.Fatalf("unexpected cleared content:\n%s", cleared)
	}
}

func TestSyncFleetSkillsAndInstructions(t *testing.T) {
	home := t.TempDir()
	detected := map[string]bool{"claude": true, "codex": true}

	// Pre-populate user content in ~/.claude/CLAUDE.md.
	claudeMD := filepath.Join(home, ".claude", "CLAUDE.md")
	if err := os.MkdirAll(filepath.Dir(claudeMD), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(claudeMD, []byte("# Local Claude Notes\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	v1 := &nodev1.FleetConfig{
		GlobalInstructions: "Prefer concise diffs.",
		Skills: []*nodev1.FleetSkill{
			{Id: "review-checklist", Title: "Review", Content: "---\nname: review-checklist\n---\nCheck tests.\n", Enabled: true},
			{Id: "disabled-skill", Title: "Off", Content: "ignored", Enabled: false},
		},
	}
	syncFleetInstructions(home, detected, v1.GlobalInstructions)
	syncFleetSkills(home, nil, v1)

	gotClaude, err := os.ReadFile(claudeMD)
	if err != nil || !strings.Contains(string(gotClaude), "# Local Claude Notes") || !strings.Contains(string(gotClaude), "Prefer concise diffs.") {
		t.Fatalf("unexpected CLAUDE.md: err=%v\n%s", err, gotClaude)
	}
	codexMD := filepath.Join(home, ".codex", "AGENTS.md")
	if b, err := os.ReadFile(codexMD); err != nil || !strings.Contains(string(b), "Prefer concise diffs.") {
		t.Fatalf("expected AGENTS.md for detected codex: err=%v\n%s", err, b)
	}
	// Undetected agent (opencode) with no existing dir should NOT be created.
	if _, err := os.Stat(filepath.Join(home, ".config", "opencode", "AGENTS.md")); !os.IsNotExist(err) {
		t.Fatalf("expected undetected opencode dir not to be created")
	}

	// Enabled skill installed in both ~/.claude/skills and ~/.agents/skills.
	skillFile := filepath.Join(home, ".claude", "skills", "review-checklist", "SKILL.md")
	if b, err := os.ReadFile(skillFile); err != nil || !strings.Contains(string(b), "Check tests.") {
		t.Fatalf("expected installed fleet skill: err=%v got=%q", err, b)
	}
	if _, err := os.Stat(filepath.Join(home, ".claude", "skills", "disabled-skill", "SKILL.md")); !os.IsNotExist(err) {
		t.Fatalf("disabled skill should not be installed")
	}

	// Removing skill and clearing instructions cleans up managed artifacts while keeping user notes.
	v2 := &nodev1.FleetConfig{}
	syncFleetInstructions(home, detected, v2.GlobalInstructions)
	syncFleetSkills(home, v1, v2)

	if _, err := os.Stat(skillFile); !os.IsNotExist(err) {
		t.Fatalf("removed fleet skill should be deleted")
	}
	gotClaude2, _ := os.ReadFile(claudeMD)
	if strings.TrimSpace(string(gotClaude2)) != "# Local Claude Notes" {
		t.Fatalf("user CLAUDE.md altered after clear: %q", gotClaude2)
	}
	// Codex file had only the managed block, so clearing removes the empty file.
	if _, err := os.Stat(codexMD); !os.IsNotExist(err) {
		t.Fatalf("expected empty AGENTS.md removed after clearing managed block")
	}
}
