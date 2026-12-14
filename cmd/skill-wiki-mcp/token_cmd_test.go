package main

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"

	"github.com/babashunsuke/skill-wiki-mcp/internal/config"
)

// TestTokenCommandPrintsWorkingEntry checks that the printed entry, pasted
// into a config, is accepted and matches the printed token.
func TestTokenCommandPrintsWorkingEntry(t *testing.T) {
	var out bytes.Buffer
	if err := runToken(&out, []string{"-id", "hermes", "-role", "editor", "-workspaces", "default, personal", "-trusted"}); err != nil {
		t.Fatal(err)
	}
	token := regexp.MustCompile(`(?m)^  ([0-9a-f]{64})$`).FindStringSubmatch(out.String())
	if token == nil {
		t.Fatalf("no token in output:\n%s", out.String())
	}
	sum := sha256.Sum256([]byte(token[1]))
	if !strings.Contains(out.String(), `token_hash: "`+hex.EncodeToString(sum[:])+`"`) {
		t.Fatalf("token_hash does not match the token:\n%s", out.String())
	}
	entry := out.String()[strings.Index(out.String(), "    - id:"):strings.Index(out.String(), "\nThen run")]
	dir := t.TempDir()
	p := filepath.Join(dir, "config.yaml")
	body := "server:\n  listen_addr: \"127.0.0.1:1\"\n  data_dir: \"" + dir + "\"\nauth:\n  tokens:\n" + entry
	if err := os.WriteFile(p, []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}
	cfg, err := config.Load(p)
	if err != nil {
		t.Fatalf("pasted entry rejected: %v\n%s", err, body)
	}
	tk := cfg.Auth.Tokens[0]
	if tk.ID != "hermes" || tk.Role != "editor" || !tk.TrustedEnvironment || strings.Join(tk.Workspaces, ",") != "default,personal" {
		t.Fatalf("entry: %+v", tk)
	}
}

func TestTokenCommandRejectsBadInput(t *testing.T) {
	for _, args := range [][]string{{}, {"-id", "x", "-role", "root"}, {"-id", "x", "extra"}} {
		if err := runToken(&bytes.Buffer{}, args); err == nil {
			t.Fatalf("%v: want an error", args)
		}
	}
}
