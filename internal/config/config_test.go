package config

import (
	"errors"
	"path/filepath"
	"strings"
	"testing"
)

func TestLoadWithOverridesNormalizesDataDir(t *testing.T) {
	t.Setenv("SKILL_WIKI_DATA_DIR", "")
	t.Setenv("SKILL_WIKI_LISTEN_ADDR", "")
	cfg, err := LoadWithOverrides("", Overrides{DataDir: "./rel-data", ListenAddr: "127.0.0.1:9999"})
	if err != nil {
		t.Fatalf("LoadWithOverrides: %v", err)
	}
	if !filepath.IsAbs(cfg.Server.DataDir) {
		t.Fatalf("DataDir = %q, want absolute path", cfg.Server.DataDir)
	}
	if cfg.Server.ListenAddr != "127.0.0.1:9999" {
		t.Fatalf("ListenAddr = %q", cfg.Server.ListenAddr)
	}
}

func TestLoadWithOverridesTakesPrecedenceOverEnv(t *testing.T) {
	t.Setenv("SKILL_WIKI_LISTEN_ADDR", "127.0.0.1:1111")
	cfg, err := LoadWithOverrides("", Overrides{ListenAddr: "127.0.0.1:2222"})
	if err != nil {
		t.Fatalf("LoadWithOverrides: %v", err)
	}
	if cfg.Server.ListenAddr != "127.0.0.1:2222" {
		t.Fatalf("ListenAddr = %q, want override", cfg.Server.ListenAddr)
	}
}

func TestLoadRejectsInvalidListenAddr(t *testing.T) {
	t.Setenv("SKILL_WIKI_LISTEN_ADDR", "")
	for _, addr := range []string{"badhost", "badhost:", "127.0.0.1"} {
		if _, err := LoadWithOverrides("", Overrides{ListenAddr: addr}); err == nil {
			t.Errorf("listen addr %q: expected error", addr)
		}
	}
	for _, addr := range []string{":8080", "127.0.0.1:8080", "[::1]:8080"} {
		if _, err := LoadWithOverrides("", Overrides{ListenAddr: addr}); err != nil {
			t.Errorf("listen addr %q: unexpected error %v", addr, err)
		}
	}
}

func TestTokenHashMustBeSHA256(t *testing.T) {
	for _, h := range []string{"REPLACE_WITH_SHA256_HEX", "abc", strings.Repeat("zz", 32)} {
		c := Config{Server: ServerConfig{ListenAddr: "127.0.0.1:1", DataDir: t.TempDir()}, Auth: AuthConfig{Tokens: []TokenConfig{{ID: "a", Role: "admin", TokenHash: h}}}}
		err := c.normalizeAndValidate()
		if !errors.Is(err, ErrTokenHash) {
			t.Fatalf("%q: want ErrTokenHash, got %v", h, err)
		}
	}
	c := Config{Server: ServerConfig{ListenAddr: "127.0.0.1:1", DataDir: t.TempDir()}, Auth: AuthConfig{Tokens: []TokenConfig{{ID: "a", Role: "admin", TokenHash: " " + strings.Repeat("AB", 32) + " "}}}}
	if err := c.normalizeAndValidate(); err != nil {
		t.Fatal(err)
	}
}
