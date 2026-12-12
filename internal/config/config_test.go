package config

import (
	"path/filepath"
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
