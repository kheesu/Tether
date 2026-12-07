package node

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestInstallManagedSkillRespectsUserEdits(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "tether-delegation")
	if err := installManagedSkill(dir, "v1 content"); err != nil {
		t.Fatal(err)
	}
	got, _ := os.ReadFile(filepath.Join(dir, "SKILL.md"))
	if string(got) != "v1 content" {
		t.Fatalf("got %q", got)
	}
	// Unmodified managed file upgrades cleanly.
	if err := installManagedSkill(dir, "v2 content"); err != nil {
		t.Fatal(err)
	}
	got, _ = os.ReadFile(filepath.Join(dir, "SKILL.md"))
	if string(got) != "v2 content" {
		t.Fatalf("upgrade failed, got %q", got)
	}
	// User-customized file must NEVER be overwritten.
	if err := os.WriteFile(filepath.Join(dir, "SKILL.md"), []byte("user custom"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := installManagedSkill(dir, "v3 content"); err != nil {
		t.Fatal(err)
	}
	got, _ = os.ReadFile(filepath.Join(dir, "SKILL.md"))
	if string(got) != "user custom" {
		t.Fatalf("user file was overwritten: %q", got)
	}
	if !strings.Contains(managedDelegationSkill, "delegate start") {
		t.Fatalf("managed skill missing delegate start guidance")
	}
}
