// Package cli implements client-side CLI subcommands (such as `push`) for syncing local skills over MCP.
package cli

import (
	"context"
	"encoding/base64"
	"errors"
	"flag"
	"fmt"
	"io/fs"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"unicode/utf8"

	"github.com/modelcontextprotocol/go-sdk/mcp"
	"gopkg.in/yaml.v3"

	"github.com/babashunsuke/skill-wiki-mcp/internal/mcpserver"
	"github.com/babashunsuke/skill-wiki-mcp/internal/version"
)

var defaultSkillRoots = []string{
	".agents/skills",
	".agent/skills",
	".claude/skills",
	".kiro/skills",
	".pi/skills",
}

// DiscoveredSkill holds a local skill directory ready to be registered over MCP.
type DiscoveredSkill struct {
	Name        string
	Description string
	SourcePath  string
	Files       []mcpserver.FileInput
}

// DiscoverSkills scans standard agent skill directories (or customDirs if provided) for SKILL.md.
func DiscoverSkills(rootDir string, customDirs []string) ([]DiscoveredSkill, error) {
	roots := defaultSkillRoots
	if len(customDirs) > 0 {
		roots = customDirs
	}

	seenDirs := make(map[string]struct{})
	var out []DiscoveredSkill

	for _, relRoot := range roots {
		scanBase := filepath.Join(rootDir, filepath.FromSlash(relRoot))
		info, err := os.Stat(scanBase)
		if err != nil || !info.IsDir() {
			continue
		}

		err = filepath.WalkDir(scanBase, func(p string, d fs.DirEntry, walkErr error) error {
			if walkErr != nil {
				return walkErr
			}
			if d.Type()&os.ModeSymlink != 0 {
				if d.IsDir() {
					return filepath.SkipDir
				}
				return nil
			}
			if !d.IsDir() && d.Name() == "SKILL.md" {
				skillDir := filepath.Dir(p)
				if _, dup := seenDirs[skillDir]; dup {
					return nil
				}
				seenDirs[skillDir] = struct{}{}

				sk, err := loadSkillDir(rootDir, skillDir)
				if err != nil {
					return err
				}
				out = append(out, sk)
			}
			return nil
		})
		if err != nil {
			return nil, err
		}
	}
	return out, nil
}

func loadSkillDir(repoRoot, skillDir string) (DiscoveredSkill, error) {
	relSource, err := filepath.Rel(repoRoot, skillDir)
	if err != nil {
		relSource = skillDir
	}

	var files []mcpserver.FileInput
	var skillMDData []byte

	err = filepath.WalkDir(skillDir, func(p string, d fs.DirEntry, walkErr error) error {
		if walkErr != nil {
			return walkErr
		}
		if d.Type()&os.ModeSymlink != 0 {
			if d.IsDir() {
				return filepath.SkipDir
			}
			return nil
		}
		if d.IsDir() {
			return nil
		}
		rel, err := filepath.Rel(skillDir, p)
		if err != nil {
			return err
		}
		data, err := os.ReadFile(p)
		if err != nil {
			return err
		}
		slashRel := filepath.ToSlash(rel)
		if slashRel == "SKILL.md" {
			skillMDData = data
		}
		enc := "utf8"
		content := string(data)
		if !utf8.Valid(data) {
			enc = "base64"
			content = base64.StdEncoding.EncodeToString(data)
		}
		files = append(files, mcpserver.FileInput{
			Path:     slashRel,
			Content:  content,
			Encoding: enc,
		})
		return nil
	})
	if err != nil {
		return DiscoveredSkill{}, err
	}

	name, desc := parseFrontmatter(string(skillMDData))
	if name == "" {
		name = filepath.Base(skillDir)
	}

	return DiscoveredSkill{
		Name:        name,
		Description: desc,
		SourcePath:  filepath.ToSlash(relSource),
		Files:       files,
	}, nil
}

func parseFrontmatter(md string) (string, string) {
	if !strings.HasPrefix(md, "---\n") && !strings.HasPrefix(md, "---\r\n") {
		return "", ""
	}
	rest := strings.TrimPrefix(md, "---\n")
	rest = strings.TrimPrefix(rest, "---\r\n")
	idx := strings.Index(rest, "\n---")
	if idx < 0 {
		return "", ""
	}
	var fm struct {
		Name        string `yaml:"name"`
		Description string `yaml:"description"`
	}
	_ = yaml.Unmarshal([]byte(rest[:idx]), &fm)
	return strings.TrimSpace(fm.Name), strings.TrimSpace(fm.Description)
}

type bearerRT struct {
	token string
	base  http.RoundTripper
}

func (b *bearerRT) RoundTrip(req *http.Request) (*http.Response, error) {
	clone := req.Clone(req.Context())
	if b.token != "" {
		clone.Header.Set("Authorization", "Bearer "+b.token)
	}
	return b.base.RoundTrip(clone)
}

// RunPush executes the `skill-wiki-mcp push` CLI subcommand.
func RunPush(args []string) error {
	fs := flag.NewFlagSet("push", flag.ContinueOnError)
	dir := fs.String("dir", ".", "Workspace directory to scan for SKILL.md files")
	project := fs.String("project", "", "Project name owning the skills (required)")
	endpoint := fs.String("url", os.Getenv("SKILL_WIKI_URL"), "MCP Streamable HTTP endpoint (e.g. http://127.0.0.1:8080/mcp)")
	token := fs.String("token", os.Getenv("SKILL_WIKI_TOKEN"), "Bearer token")
	agent := fs.String("agent", "cli", "Source agent name")
	category := fs.String("category", "general", "Default skill category")
	customDirs := fs.String("skills-dirs", "", "Comma-separated custom relative skill directories")
	if err := fs.Parse(args); err != nil {
		return err
	}
	if strings.TrimSpace(*project) == "" || strings.TrimSpace(*endpoint) == "" {
		return errors.New("-project and -url (or SKILL_WIKI_URL) are required")
	}

	var dirs []string
	if strings.TrimSpace(*customDirs) != "" {
		for _, d := range strings.Split(*customDirs, ",") {
			if s := strings.TrimSpace(d); s != "" {
				dirs = append(dirs, s)
			}
		}
	}

	skills, err := DiscoverSkills(*dir, dirs)
	if err != nil {
		return fmt.Errorf("discover skills: %w", err)
	}
	if len(skills) == 0 {
		fmt.Println("No SKILL.md files found.")
		return nil
	}

	httpClient := &http.Client{
		Transport: &bearerRT{token: *token, base: http.DefaultTransport},
	}
	client := mcp.NewClient(&mcp.Implementation{Name: "skill-wiki-cli", Version: version.String()}, nil)
	session, err := client.Connect(context.Background(), &mcp.StreamableClientTransport{
		Endpoint:   *endpoint,
		HTTPClient: httpClient,
	}, nil)
	if err != nil {
		return fmt.Errorf("connect to %s: %w", *endpoint, err)
	}
	defer func() { _ = session.Close() }()

	for _, sk := range skills {
		res, err := session.CallTool(context.Background(), &mcp.CallToolParams{
			Name: "skill_register",
			Arguments: mcpserver.SkillRegisterInput{
				Project:     *project,
				Name:        sk.Name,
				Description: sk.Description,
				Category:    *category,
				SourceAgent: *agent,
				SourcePath:  sk.SourcePath,
				Files:       sk.Files,
			},
		})
		if err != nil {
			return fmt.Errorf("register %s: %w", sk.Name, err)
		}
		if res.IsError {
			var errMsgs []string
			for _, c := range res.Content {
				if tc, ok := c.(*mcp.TextContent); ok && tc.Text != "" {
					errMsgs = append(errMsgs, tc.Text)
				}
			}
			fmt.Printf("[SKIP/ERR] %s (%s): %s\n", sk.Name, sk.SourcePath, strings.Join(errMsgs, "; "))
			continue
		}
		fmt.Printf("[OK] %s (%s, %d files)\n", sk.Name, sk.SourcePath, len(sk.Files))
	}
	return nil
}
