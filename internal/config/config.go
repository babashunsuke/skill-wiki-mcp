// Package config loads and validates server configuration for skill-wiki-mcp.
package config

import (
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"net"
	"os"
	"path/filepath"
	"strings"

	"gopkg.in/yaml.v3"
)

// Config holds the top-level configuration for skill-wiki-mcp.
type Config struct {
	Server    ServerConfig    `yaml:"server"`
	Auth      AuthConfig      `yaml:"auth"`
	Embedding EmbeddingConfig `yaml:"embedding"`
}

// EmbeddingConfig defines optional OpenAI-compatible Embedding API settings for semantic search.
type EmbeddingConfig struct {
	Enabled        bool   `yaml:"enabled"`
	Endpoint       string `yaml:"endpoint"`
	APIKey         string `yaml:"api_key,omitempty"`
	APIKeyEnv      string `yaml:"api_key_env,omitempty"`
	Model          string `yaml:"model"`
	TimeoutSeconds int    `yaml:"timeout_seconds"`
}

// ServerConfig defines HTTP, storage, and limit settings.
type ServerConfig struct {
	ListenAddr        string `yaml:"listen_addr"`
	DataDir           string `yaml:"data_dir"`
	MaxFileSizeBytes  int64  `yaml:"max_file_size_bytes"`
	MaxSkillSizeBytes int64  `yaml:"max_skill_size_bytes"`
	GitEnabled        bool   `yaml:"git_enabled"`
	GitAuthorName     string `yaml:"git_author_name"`
	GitAuthorEmail    string `yaml:"git_author_email"`
	// DisableBootstrapSkills stops the server from registering and
	// publishing the embedded bootstrap skills (project "skill-wiki") at startup.
	DisableBootstrapSkills bool `yaml:"disable_bootstrap_skills"`
}

// AuthConfig defines Bearer token authentication and RBAC settings.
type AuthConfig struct {
	AllowAnonymousReadonly bool          `yaml:"allow_anonymous_readonly"`
	SessionSecret          string        `yaml:"session_secret,omitempty"`
	Tokens                 []TokenConfig `yaml:"tokens"`
}

// TokenConfig defines a single API token with role, workspace, and project ACLs.
type TokenConfig struct {
	ID        string   `yaml:"id"`
	Name      string   `yaml:"name"`
	Token     string   `yaml:"token,omitempty"`
	TokenHash string   `yaml:"token_hash,omitempty"`
	Role      string   `yaml:"role"`
	Projects  []string `yaml:"projects"`
	// Workspaces the token's role applies to. Defaults to ["default"], which
	// holds all data created before workspaces existed. "*" means all.
	Workspaces []string `yaml:"workspaces,omitempty"`
	// Grants give per-workspace roles. When set, they are used in addition
	// to (role, workspaces, projects).
	Grants []GrantConfig `yaml:"grants,omitempty"`
	// TrustedEnvironment marks an agent/LLM environment approved for
	// workspaces that set require_trusted_agent (e.g. corporate data).
	TrustedEnvironment bool `yaml:"trusted_environment,omitempty"`
}

// GrantConfig assigns a role within one workspace (optionally limited to projects).
type GrantConfig struct {
	Workspace string   `yaml:"workspace"`
	Role      string   `yaml:"role"`
	Projects  []string `yaml:"projects,omitempty"`
}

// ValidRoles lists accepted role names, lowest to highest privilege.
// "readonly" is an alias of "reader".
var ValidRoles = []string{"readonly", "reader", "contributor", "editor", "reviewer", "publisher", "admin"}

func validRole(r string) bool {
	for _, v := range ValidRoles {
		if v == r {
			return true
		}
	}
	return false
}

// Default returns a Config populated with safe default values.
func Default() *Config {
	return &Config{
		Server: ServerConfig{
			ListenAddr:        "127.0.0.1:8080",
			DataDir:           "./data",
			MaxFileSizeBytes:  1 * 1024 * 1024,  // 1 MiB
			MaxSkillSizeBytes: 10 * 1024 * 1024, // 10 MiB
			GitEnabled:        true,
			GitAuthorName:     "skill-wiki-mcp",
			GitAuthorEmail:    "skill-wiki-mcp@localhost",
		},
		Auth: AuthConfig{
			AllowAnonymousReadonly: false,
		},
		Embedding: EmbeddingConfig{
			Enabled:        false,
			Model:          "text-embedding-3-small",
			TimeoutSeconds: 10,
		},
	}
}

// Overrides holds command-line values that take precedence over the config
// file and environment variables. Empty fields are ignored.
type Overrides struct {
	ListenAddr string
	DataDir    string
}

// Load reads configuration from a YAML file if path is non-empty, otherwise returns defaults.
func Load(path string) (*Config, error) {
	return LoadWithOverrides(path, Overrides{})
}

// LoadWithOverrides is like Load, but applies ov after the file and environment
// variables and before validation, so overrides are normalized like any other source.
func LoadWithOverrides(path string, ov Overrides) (*Config, error) {
	cfg := Default()
	if path != "" {
		data, err := os.ReadFile(path)
		if err != nil {
			return nil, fmt.Errorf("read config file: %w", err)
		}
		if err := yaml.Unmarshal(data, cfg); err != nil {
			return nil, fmt.Errorf("parse config yaml: %w", err)
		}
	}

	if envDir := os.Getenv("SKILL_WIKI_DATA_DIR"); envDir != "" {
		cfg.Server.DataDir = envDir
	}
	if envAddr := os.Getenv("SKILL_WIKI_LISTEN_ADDR"); envAddr != "" {
		cfg.Server.ListenAddr = envAddr
	}
	if envSecret := os.Getenv("SKILL_WIKI_SESSION_SECRET"); envSecret != "" {
		cfg.Auth.SessionSecret = envSecret
	}
	if ov.ListenAddr != "" {
		cfg.Server.ListenAddr = ov.ListenAddr
	}
	if ov.DataDir != "" {
		cfg.Server.DataDir = ov.DataDir
	}
	if cfg.Embedding.APIKey == "" && cfg.Embedding.APIKeyEnv != "" {
		cfg.Embedding.APIKey = os.Getenv(cfg.Embedding.APIKeyEnv)
	}
	if cfg.Embedding.TimeoutSeconds <= 0 {
		cfg.Embedding.TimeoutSeconds = 10
	}

	if err := cfg.normalizeAndValidate(); err != nil {
		return nil, err
	}
	return cfg, nil
}

// ErrTokenHash marks a token entry without a usable token_hash, so that the
// server can print setup steps instead of only the error.
var ErrTokenHash = errors.New("set token_hash to the SHA-256 of a token")

func (c *Config) normalizeAndValidate() error {
	if c.Server.ListenAddr == "" {
		return errors.New("server.listen_addr must not be empty")
	}
	if _, port, err := net.SplitHostPort(c.Server.ListenAddr); err != nil {
		return fmt.Errorf("invalid server.listen_addr %q: %w", c.Server.ListenAddr, err)
	} else if port == "" {
		return fmt.Errorf("invalid server.listen_addr %q: missing port", c.Server.ListenAddr)
	}
	if c.Server.DataDir == "" {
		return errors.New("server.data_dir must not be empty")
	}
	absDir, err := filepath.Abs(c.Server.DataDir)
	if err != nil {
		return fmt.Errorf("resolve data_dir: %w", err)
	}
	c.Server.DataDir = absDir

	if c.Server.MaxFileSizeBytes <= 0 {
		c.Server.MaxFileSizeBytes = 1 * 1024 * 1024
	}
	if c.Server.MaxSkillSizeBytes <= 0 {
		c.Server.MaxSkillSizeBytes = 10 * 1024 * 1024
	}

	for i := range c.Auth.Tokens {
		t := &c.Auth.Tokens[i]
		if t.ID == "" {
			t.ID = fmt.Sprintf("token-%d", i+1)
		}
		if t.TokenHash == "" && t.Token != "" {
			sum := sha256.Sum256([]byte(t.Token))
			t.TokenHash = hex.EncodeToString(sum[:])
			t.Token = ""
		}
		if t.TokenHash == "" {
			return fmt.Errorf("auth.tokens[%d] (%s): either token or token_hash is required: %w", i, t.ID, ErrTokenHash)
		}
		t.TokenHash = strings.ToLower(strings.TrimSpace(t.TokenHash))
		if b, err := hex.DecodeString(t.TokenHash); err != nil || len(b) != sha256.Size {
			what := "is not a SHA-256 hex digest (64 hex characters)"
			if strings.HasPrefix(t.TokenHash, "replace_with") {
				what = "is still the placeholder"
			}
			return fmt.Errorf("auth.tokens[%d] (%s): token_hash %s: %w", i, t.ID, what, ErrTokenHash)
		}
		if !validRole(t.Role) {
			return fmt.Errorf("auth.tokens[%d] (%s): invalid role %q", i, t.ID, t.Role)
		}
		if len(t.Projects) == 0 {
			t.Projects = []string{"*"}
		}
		if len(t.Workspaces) == 0 {
			t.Workspaces = []string{"default"}
		}
		for j := range t.Grants {
			g := &t.Grants[j]
			if g.Workspace == "" {
				return fmt.Errorf("auth.tokens[%d] (%s): grants[%d].workspace is required", i, t.ID, j)
			}
			if !validRole(g.Role) {
				return fmt.Errorf("auth.tokens[%d] (%s): grants[%d]: invalid role %q", i, t.ID, j, g.Role)
			}
			if len(g.Projects) == 0 {
				g.Projects = []string{"*"}
			}
		}
	}
	return nil
}

// DBPath returns the SQLite database file path inside DataDir.
func (c *Config) DBPath() string {
	return filepath.Join(c.Server.DataDir, "db", "skill-wiki.db")
}

// RepoDir returns the Git-managed repository directory inside DataDir.
func (c *Config) RepoDir() string {
	return filepath.Join(c.Server.DataDir, "repo")
}
