package security

import (
	"os"
	"path/filepath"
	"testing"
)

func TestValidateRelativePath(t *testing.T) {
	valid := []string{"SKILL.md", "scripts/run.sh", "references/guide.md", "a/b/c.txt"}
	for _, p := range valid {
		if _, err := ValidateRelativePath(p); err != nil {
			t.Errorf("expected %q to be valid, got %v", p, err)
		}
	}

	invalid := []string{"", "/etc/passwd", "../secret", "a/../../etc/passwd", ".git/config", "a\\b", "foo\x00bar"}
	for _, p := range invalid {
		if _, err := ValidateRelativePath(p); err == nil {
			t.Errorf("expected %q to be rejected, got nil", p)
		}
	}
}

func TestEnsureNoSymlink(t *testing.T) {
	tmp := t.TempDir()
	outside := t.TempDir()
	secretFile := filepath.Join(outside, "secret.txt")
	if err := os.WriteFile(secretFile, []byte("secret"), 0o644); err != nil {
		t.Fatal(err)
	}

	linkPath := filepath.Join(tmp, "evil-link")
	if err := os.Symlink(secretFile, linkPath); err != nil {
		t.Fatal(err)
	}

	if err := EnsureNoSymlink(tmp, "evil-link"); err == nil {
		t.Fatal("expected symlink to be rejected")
	}
	if err := EnsureNoSymlink(tmp, "normal/file.txt"); err != nil {
		t.Fatalf("expected non-existent normal path to pass, got %v", err)
	}
}

func TestScanSecrets(t *testing.T) {
	if err := ScanSecrets([]byte("# Normal Skill\nRun `go test ./...`"), "SKILL.md"); err != nil {
		t.Fatalf("unexpected secret detection: %v", err)
	}

	samples := [][]byte{
		[]byte("-----BEGIN RSA PRIVATE KEY-----\nMIIE..."),
		[]byte("AWS_ACCESS_KEY_ID=AKIAIOSFODNN7EXAMPLE"),
		[]byte("GITHUB_TOKEN=ghp_1234567890abcdef1234567890abcdef1234"),
	}
	for _, s := range samples {
		if err := ScanSecrets(s, "scripts/env.sh"); err == nil {
			t.Errorf("expected secret to be detected in %q", string(s))
		}
	}
}
