package main

import (
	"errors"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

// buildBinary builds the server once for the tests that run it.
func buildBinary(t *testing.T) string {
	t.Helper()
	bin := filepath.Join(t.TempDir(), "skill-wiki-mcp")
	if out, err := exec.Command("go", "build", "-o", bin, ".").CombinedOutput(); err != nil {
		t.Fatalf("build: %v\n%s", err, out)
	}
	return bin
}

func writeConfig(t *testing.T, listen, hash string) string {
	t.Helper()
	dir := t.TempDir()
	p := filepath.Join(dir, "config.yaml")
	body := "server:\n  listen_addr: \"" + listen + "\"\n  data_dir: \"" + filepath.Join(dir, "data") + "\"\n  git_enabled: false\n  disable_bootstrap_skills: true\n" +
		"auth:\n  tokens:\n    - id: admin-1\n      role: admin\n      token_hash: \"" + hash + "\"\n"
	if err := os.WriteFile(p, []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}
	return p
}

// TestSetupMistakesPrintSteps runs the server with setup mistakes and checks
// that it exits with status 78 and prints the steps to fix them.
func TestSetupMistakesPrintSteps(t *testing.T) {
	if testing.Short() {
		t.Skip("builds the binary")
	}
	bin := buildBinary(t)
	busy, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer busy.Close()
	valid := strings.Repeat("ab", 32)
	cases := []struct {
		name string
		args []string
		want []string
	}{
		{"placeholder token", []string{"-config", writeConfig(t, "127.0.0.1:0", "REPLACE_WITH_SHA256_HEX")},
			[]string{"is still the placeholder", "openssl rand -hex 32", "sha256sum", "systemctl restart skill-wiki-mcp", setupDoc}},
		{"port in use", []string{"-config", writeConfig(t, busy.Addr().String(), valid)},
			[]string{"another program already listens on " + busy.Addr().String(), "listen_addr", "127.0.0.1:8090"}},
		{"missing config", []string{"-config", filepath.Join(t.TempDir(), "none.yaml")},
			[]string{"does not exist", "config.example.yaml"}},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			out, err := exec.Command(bin, c.args...).CombinedOutput()
			var ee *exec.ExitError
			if !errors.As(err, &ee) || ee.ExitCode() != exitConfig {
				t.Fatalf("want exit %d, got %v\n%s", exitConfig, err, out)
			}
			for _, w := range c.want {
				if !strings.Contains(string(out), w) {
					t.Errorf("output lacks %q:\n%s", w, out)
				}
			}
		})
	}
}

func TestSetupHintOnlyForSetupErrors(t *testing.T) {
	if setupHint(errors.New("migrate database: boom")) != nil {
		t.Fatal("other failures must not print setup steps")
	}
}
