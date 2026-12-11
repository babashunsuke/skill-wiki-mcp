package cli

import (
	"os"
	"path/filepath"
	"testing"
)

func TestDiscoverSkills(t *testing.T) {
	root := t.TempDir()

	// Create .agents/skills/deploy/SKILL.md and .claude/skills/review/SKILL.md
	deployDir := filepath.Join(root, ".agents", "skills", "deploy")
	if err := os.MkdirAll(filepath.Join(deployDir, "scripts"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(deployDir, "SKILL.md"), []byte("---\nname: deploy-app\ndescription: Deploy safely\n---\n# Deploy\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(deployDir, "scripts", "run.sh"), []byte("echo ok\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	reviewDir := filepath.Join(root, ".claude", "skills", "review")
	if err := os.MkdirAll(reviewDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(reviewDir, "SKILL.md"), []byte("# Code Review\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	// Symlinked file inside skill dir must be skipped.
	outside := filepath.Join(t.TempDir(), "secret.txt")
	_ = os.WriteFile(outside, []byte("secret"), 0o644)
	_ = os.Symlink(outside, filepath.Join(reviewDir, "link.txt"))

	skills, err := DiscoverSkills(root, nil)
	if err != nil {
		t.Fatalf("DiscoverSkills failed: %v", err)
	}
	if len(skills) != 2 {
		t.Fatalf("expected 2 skills, got %d", len(skills))
	}
	if skills[0].Name != "deploy-app" || skills[0].Description != "Deploy safely" || len(skills[0].Files) != 2 {
		t.Fatalf("unexpected first skill: %+v", skills[0])
	}
	if skills[1].Name != "review" || len(skills[1].Files) != 1 {
		t.Fatalf("expected symlink skipped in second skill, got %+v", skills[1])
	}
}
