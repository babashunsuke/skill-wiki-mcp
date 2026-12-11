package mcpserver

import (
	"context"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"fmt"
	"sort"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/google/uuid"
	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/syun/skill-wiki-mcp/internal/security"
	"github.com/syun/skill-wiki-mcp/internal/storage"
	"github.com/syun/skill-wiki-mcp/internal/store"
)

// FileInput represents a single file transferred over MCP for skill registration.
type FileInput struct {
	Path     string `json:"path" jsonschema:"Relative path inside the skill directory (must include SKILL.md)"`
	Content  string `json:"content" jsonschema:"File content as UTF-8 text or base64"`
	Encoding string `json:"encoding,omitempty" jsonschema:"Content encoding: 'utf8' (default) or 'base64'"`
}

// SkillRegisterInput defines parameters for skill_register.
type SkillRegisterInput struct {
	Project       string      `json:"project" jsonschema:"Project name that owns this skill"`
	Name          string      `json:"name" jsonschema:"Human-readable skill name"`
	Description   string      `json:"description" jsonschema:"Concise summary of what the skill does"`
	Category      string      `json:"category,omitempty" jsonschema:"Skill category (default: general)"`
	Tags          []string    `json:"tags,omitempty" jsonschema:"Searchable tags"`
	SourceAgent   string      `json:"source_agent,omitempty" jsonschema:"Origin agent name (e.g. hermes, pi, kiro)"`
	SourcePath    string      `json:"source_path,omitempty" jsonschema:"Original path on the client filesystem"`
	Version       string      `json:"version,omitempty" jsonschema:"Semantic version string (default: 1.0.0)"`
	RequiredTools []string    `json:"required_tools,omitempty" jsonschema:"Tools or CLIs required by this skill"`
	Dependencies  []string    `json:"dependencies,omitempty" jsonschema:"External packages or skill dependencies"`
	OriginType    string      `json:"origin_type,omitempty" jsonschema:"Origin type: 'raw' (default) or 'wiki_generated'"`
	Files         []FileInput `json:"files" jsonschema:"Files in the skill directory (must include SKILL.md)"`
}

// SkillRegisterOutput returns registration metadata.
type SkillRegisterOutput struct {
	SkillID           string `json:"skill_id"`
	Project           string `json:"project"`
	Slug              string `json:"slug"`
	Version           string `json:"version"`
	SHA256            string `json:"sha256"`
	AlreadyRegistered bool   `json:"already_registered"`
	FileCount         int    `json:"file_count"`
}

// SkillListInput defines parameters for skill_list.
type SkillListInput struct {
	Project       string `json:"project,omitempty" jsonschema:"Filter by project name"`
	Category      string `json:"category,omitempty" jsonschema:"Filter by category"`
	PublishStatus string `json:"publish_status,omitempty" jsonschema:"Filter by publish status"`
	Limit         int    `json:"limit,omitempty" jsonschema:"Maximum items to return (default 50)"`
	Offset        int    `json:"offset,omitempty" jsonschema:"Pagination offset"`
}

// SkillListOutput returns matching skill metadata without full SKILL.md content.
type SkillListOutput struct {
	Skills []store.Skill `json:"skills"`
	Count  int           `json:"count"`
}

// SkillSearchInput defines parameters for skill_search.
type SkillSearchInput struct {
	Query        string   `json:"query,omitempty" jsonschema:"Keyword, skill name, or natural-language task goal"`
	Project      string   `json:"project,omitempty" jsonschema:"Filter by project name"`
	Category     string   `json:"category,omitempty" jsonschema:"Filter by category"`
	Tags         []string `json:"tags,omitempty" jsonschema:"Filter by required tags"`
	RequiredTool string   `json:"required_tool,omitempty" jsonschema:"Filter by required tool name"`
	Mode         string   `json:"mode,omitempty" jsonschema:"Search mode: hybrid (default), keyword, or semantic"`
	Limit        int      `json:"limit,omitempty" jsonschema:"Maximum results to return (default 20)"`
}

// SkillSearchOutput returns progressive-disclosure search results.
type SkillSearchOutput struct {
	Results []store.SkillSearchResult `json:"results"`
	Count   int                       `json:"count"`
}

// SkillGetInput defines parameters for skill_get.
type SkillGetInput struct {
	SkillID string `json:"skill_id,omitempty" jsonschema:"Skill ID (optional if project and name are provided)"`
	Project string `json:"project,omitempty" jsonschema:"Project name (used with name when skill_id is omitted)"`
	Name    string `json:"name,omitempty" jsonschema:"Skill name or slug (used with project)"`
	Version string `json:"version,omitempty" jsonschema:"Specific version (defaults to active version)"`
}

// SkillGetOutput returns full skill details, SKILL.md, file manifest, and related Wiki references.
type SkillGetOutput struct {
	Skill         store.Skill            `json:"skill"`
	Version       string                 `json:"version"`
	SHA256        string                 `json:"sha256"`
	SkillMD       string                 `json:"skill_md"`
	RequiredTools []string               `json:"required_tools"`
	Dependencies  []string               `json:"dependencies"`
	Tags          []string               `json:"tags"`
	Files         []store.SkillFile      `json:"files"`
	RelatedWiki   []store.RelatedWikiRef `json:"related_wiki,omitempty"`
}

// SkillReadFileInput defines parameters for skill_read_file.
type SkillReadFileInput struct {
	SkillID  string `json:"skill_id" jsonschema:"Target skill ID"`
	Version  string `json:"version,omitempty" jsonschema:"Skill version (defaults to active version)"`
	FilePath string `json:"file_path" jsonschema:"Relative path of the file inside the skill"`
}

// SkillReadFileOutput returns the contents of a single file within a skill.
type SkillReadFileOutput struct {
	SkillID  string `json:"skill_id"`
	Version  string `json:"version"`
	FilePath string `json:"file_path"`
	Encoding string `json:"encoding"`
	Content  string `json:"content"`
	SHA256   string `json:"sha256"`
	Size     int64  `json:"size_bytes"`
}

func (s *Server) registerSkillTools() {
	mcp.AddTool(s.mcpServer, &mcp.Tool{
		Name:        "skill_register",
		Description: "Register a new Agent Skill (SKILL.md and related files) into immutable raw storage. Prevents duplicates and scans for secrets.",
	}, s.handleSkillRegister)

	mcp.AddTool(s.mcpServer, &mcp.Tool{
		Name:        "skill_list",
		Description: "List registered skills with optional project, category, or status filters without loading full SKILL.md bodies.",
	}, s.handleSkillList)

	mcp.AddTool(s.mcpServer, &mcp.Tool{
		Name:        "skill_search",
		Description: "Search skills by name, keyword, natural-language goal, project, category, tags, or required tools.",
	}, s.handleSkillSearch)

	mcp.AddTool(s.mcpServer, &mcp.Tool{
		Name:        "skill_get",
		Description: "Retrieve full metadata, SKILL.md content, file list, and related Wiki articles for a specific skill.",
	}, s.handleSkillGet)

	mcp.AddTool(s.mcpServer, &mcp.Tool{
		Name:        "skill_read_file",
		Description: "Read a specific related file (scripts, references, assets, templates) belonging to a registered skill.",
	}, s.handleSkillReadFile)
}

func (s *Server) handleSkillRegister(ctx context.Context, _ *mcp.CallToolRequest, in SkillRegisterInput) (*mcp.CallToolResult, SkillRegisterOutput, error) {
	project := strings.TrimSpace(in.Project)
	name := strings.TrimSpace(in.Name)
	if project == "" || name == "" {
		return nil, SkillRegisterOutput{}, errors.New("project and name are required")
	}
	principal, err := requireWrite(ctx, project)
	if err != nil {
		return nil, SkillRegisterOutput{}, err
	}
	if len(in.Files) == 0 {
		return nil, SkillRegisterOutput{}, errors.New("files must not be empty and must include SKILL.md")
	}

	category := strings.TrimSpace(in.Category)
	if category == "" {
		category = "general"
	}
	version := strings.TrimSpace(in.Version)
	if version == "" {
		version = "1.0.0"
	}

	payloads, skillMDContent, bundleSHA, err := s.validateAndBuildPayloads(in.Files)
	if err != nil {
		_ = s.store.RecordAudit(ctx, principal.TokenID, string(principal.Role), "skill_register", "skill", name, "denied", map[string]string{"error": err.Error()})
		return nil, SkillRegisterOutput{}, err
	}

	projectSlug := security.Slugify(project)
	skillSlug := security.Slugify(name)

	existing, err := s.store.GetSkillByProjectAndSlug(ctx, project, skillSlug)
	if err == nil {
		ver, _, verErr := s.store.GetSkillVersion(ctx, existing.ID, existing.ActiveVersion)
		if verErr == nil && ver.SHA256 == bundleSHA {
			return nil, SkillRegisterOutput{
				SkillID:           existing.ID,
				Project:           existing.Project,
				Slug:              existing.Slug,
				Version:           existing.ActiveVersion,
				SHA256:            bundleSHA,
				AlreadyRegistered: true,
				FileCount:         len(payloads),
			}, nil
		}
		return nil, SkillRegisterOutput{}, fmt.Errorf("skill %q already exists in project %q with different content; use skill_update to register a new version", skillSlug, project)
	} else if !errors.Is(err, store.ErrNotFound) {
		return nil, SkillRegisterOutput{}, err
	}

	now := time.Now().UTC()
	skillID := uuid.NewString()
	versionID := uuid.NewString()
	storageRelDir := storage.RawSkillRelDir(projectSlug, skillSlug, version)

	commitMsg := fmt.Sprintf("skill: register %s/%s v%s", projectSlug, skillSlug, version)
	if err := s.repo.WriteRawSkill(ctx, storageRelDir, payloads, commitMsg); err != nil {
		return nil, SkillRegisterOutput{}, fmt.Errorf("write raw skill: %w", err)
	}

	fileRecords := make([]store.SkillFile, 0, len(payloads))
	for _, p := range payloads {
		fileRecords = append(fileRecords, store.SkillFile{
			ID:             uuid.NewString(),
			SkillVersionID: versionID,
			RelPath:        p.RelPath,
			SHA256:         p.SHA256,
			SizeBytes:      p.SizeBytes,
			MimeType:       p.MimeType,
		})
	}

	originType := "raw"
	publishStatus := "private"
	if in.OriginType == "wiki_generated" {
		originType = "wiki_generated"
		publishStatus = "draft"
	}

	params := store.RegisterSkillParams{
		Skill: store.Skill{
			ID:            skillID,
			Project:       project,
			Name:          name,
			Slug:          skillSlug,
			Category:      category,
			Description:   strings.TrimSpace(in.Description),
			SourceAgent:   strings.TrimSpace(in.SourceAgent),
			SourcePath:    strings.TrimSpace(in.SourcePath),
			OriginType:    originType,
			PublishStatus: publishStatus,
			ActiveVersion: version,
			Revision:      1,
			CreatedAt:     now,
			UpdatedAt:     now,
		},
		Version: store.SkillVersion{
			ID:             versionID,
			SkillID:        skillID,
			Version:        version,
			SHA256:         bundleSHA,
			StoragePath:    storageRelDir,
			SkillMDContent: skillMDContent,
			RequiredTools:  in.RequiredTools,
			Dependencies:   in.Dependencies,
			Tags:           in.Tags,
			Changelog:      "Initial registration",
			CreatedBy:      principal.Name,
			CreatedAt:      now,
		},
		Files: fileRecords,
	}

	if err := s.store.RegisterSkill(ctx, params); err != nil {
		_ = s.repo.RemoveRawSkillDir(storageRelDir)
		return nil, SkillRegisterOutput{}, err
	}
	s.indexEmbedding(ctx, "skill", skillID, name+"\n"+in.Description+"\n"+skillMDContent)

	_ = s.store.RecordAudit(ctx, principal.TokenID, string(principal.Role), "skill_register", "skill", skillID, "ok", map[string]any{
		"project": project,
		"slug":    skillSlug,
		"version": version,
	})

	return nil, SkillRegisterOutput{
		SkillID:           skillID,
		Project:           project,
		Slug:              skillSlug,
		Version:           version,
		SHA256:            bundleSHA,
		AlreadyRegistered: false,
		FileCount:         len(payloads),
	}, nil
}

func (s *Server) validateAndBuildPayloads(files []FileInput) ([]storage.FilePayload, string, string, error) {
	var totalSize int64
	var skillMDContent string
	hasSkillMD := false
	seenPaths := make(map[string]struct{}, len(files))
	payloads := make([]storage.FilePayload, 0, len(files))

	for _, f := range files {
		cleanRel, err := security.ValidateRelativePath(f.Path)
		if err != nil {
			return nil, "", "", fmt.Errorf("invalid file path %q: %w", f.Path, err)
		}
		if _, dup := seenPaths[cleanRel]; dup {
			return nil, "", "", fmt.Errorf("duplicate file path %q", cleanRel)
		}
		seenPaths[cleanRel] = struct{}{}

		var data []byte
		switch strings.ToLower(strings.TrimSpace(f.Encoding)) {
		case "", "utf8", "utf-8", "text":
			data = []byte(f.Content)
		case "base64":
			decoded, err := base64.StdEncoding.DecodeString(f.Content)
			if err != nil {
				return nil, "", "", fmt.Errorf("decode base64 for %q: %w", cleanRel, err)
			}
			data = decoded
		default:
			return nil, "", "", fmt.Errorf("unsupported encoding %q for %q", f.Encoding, cleanRel)
		}

		size := int64(len(data))
		if size > s.cfg.Server.MaxFileSizeBytes {
			return nil, "", "", fmt.Errorf("file %q exceeds max_file_size_bytes (%d > %d)", cleanRel, size, s.cfg.Server.MaxFileSizeBytes)
		}
		totalSize += size
		if totalSize > s.cfg.Server.MaxSkillSizeBytes {
			return nil, "", "", fmt.Errorf("total skill size exceeds max_skill_size_bytes (%d)", s.cfg.Server.MaxSkillSizeBytes)
		}

		if err := security.ScanSecrets(data, cleanRel); err != nil {
			return nil, "", "", err
		}

		if cleanRel == "SKILL.md" {
			hasSkillMD = true
			skillMDContent = string(data)
		}

		payloads = append(payloads, storage.FilePayload{
			RelPath:   cleanRel,
			Content:   data,
			SHA256:    storage.ComputeSHA256(data),
			SizeBytes: size,
			MimeType:  storage.DetectMimeType(cleanRel, data),
		})
	}

	if !hasSkillMD {
		return nil, "", "", errors.New("SKILL.md must be included in files")
	}

	sort.Slice(payloads, func(i, j int) bool {
		return payloads[i].RelPath < payloads[j].RelPath
	})

	h := sha256.New()
	for _, p := range payloads {
		_, _ = fmt.Fprintf(h, "%s:%s\n", p.RelPath, p.SHA256)
	}
	bundleSHA := hex.EncodeToString(h.Sum(nil))

	return payloads, skillMDContent, bundleSHA, nil
}

func (s *Server) handleSkillList(ctx context.Context, _ *mcp.CallToolRequest, in SkillListInput) (*mcp.CallToolResult, SkillListOutput, error) {
	principal, err := requireRead(ctx)
	if err != nil {
		return nil, SkillListOutput{}, err
	}
	if in.Project != "" && !principal.CanAccessProject(in.Project) {
		return nil, SkillListOutput{}, errors.New("permission denied: project access restricted")
	}

	skills, err := s.store.ListSkills(ctx, store.ListSkillsFilter{
		Project:         in.Project,
		Category:        in.Category,
		PublishStatus:   in.PublishStatus,
		AllowedProjects: principal.Projects,
		Limit:           in.Limit,
		Offset:          in.Offset,
	})
	if err != nil {
		return nil, SkillListOutput{}, err
	}
	return nil, SkillListOutput{
		Skills: skills,
		Count:  len(skills),
	}, nil
}

func (s *Server) handleSkillSearch(ctx context.Context, _ *mcp.CallToolRequest, in SkillSearchInput) (*mcp.CallToolResult, SkillSearchOutput, error) {
	principal, err := requireRead(ctx)
	if err != nil {
		return nil, SkillSearchOutput{}, err
	}
	if in.Project != "" && !principal.CanAccessProject(in.Project) {
		return nil, SkillSearchOutput{}, errors.New("permission denied: project access restricted")
	}

	mode := strings.ToLower(strings.TrimSpace(in.Mode))
	if mode == "" {
		mode = "hybrid"
	}

	var results []store.SkillSearchResult
	if mode != "semantic" || s.embedder == nil || strings.TrimSpace(in.Query) == "" {
		results, err = s.store.SearchSkills(ctx, store.SearchSkillsFilter{
			Query:           in.Query,
			Project:         in.Project,
			Category:        in.Category,
			Tags:            in.Tags,
			RequiredTool:    in.RequiredTool,
			AllowedProjects: principal.Projects,
			Limit:           in.Limit,
		})
		if err != nil {
			return nil, SkillSearchOutput{}, err
		}
	}

	if (mode == "hybrid" || mode == "semantic") && s.embedder != nil && strings.TrimSpace(in.Query) != "" {
		if qVec, embErr := s.embedder.Embed(ctx, in.Query); embErr == nil {
			limit := in.Limit
			if limit <= 0 || limit > 100 {
				limit = 20
			}
			semHits, semErr := s.store.SearchSemantic(ctx, "skill", s.embedder.Name(), qVec, limit)
			if semErr == nil {
				seen := make(map[string]struct{}, len(results))
				for _, r := range results {
					seen[r.Skill.ID] = struct{}{}
				}
				for _, sh := range semHits {
					if _, ok := seen[sh.ID]; ok {
						continue
					}
					sk, skErr := s.store.GetSkillByID(ctx, sh.ID)
					if skErr != nil || !principal.CanAccessProject(sk.Project) {
						continue
					}
					if in.Project != "" && sk.Project != in.Project {
						continue
					}
					if in.Category != "" && sk.Category != in.Category {
						continue
					}
					ver, _, verErr := s.store.GetSkillVersion(ctx, sk.ID, sk.ActiveVersion)
					if verErr != nil {
						continue
					}
					relWiki, _ := s.store.GetRelatedWikiForSkill(ctx, sk.ID)
					results = append(results, store.SkillSearchResult{
						Skill:         *sk,
						RequiredTools: ver.RequiredTools,
						Tags:          ver.Tags,
						RelatedWiki:   relWiki,
					})
					seen[sk.ID] = struct{}{}
					if len(results) >= limit {
						break
					}
				}
			}
		}
	}

	return nil, SkillSearchOutput{
		Results: results,
		Count:   len(results),
	}, nil
}

func (s *Server) handleSkillGet(ctx context.Context, _ *mcp.CallToolRequest, in SkillGetInput) (*mcp.CallToolResult, SkillGetOutput, error) {
	principal, err := requireRead(ctx)
	if err != nil {
		return nil, SkillGetOutput{}, err
	}

	var sk *store.Skill
	if in.SkillID != "" {
		sk, err = s.store.GetSkillByID(ctx, in.SkillID)
	} else if in.Project != "" && in.Name != "" {
		sk, err = s.store.GetSkillByProjectAndSlug(ctx, in.Project, security.Slugify(in.Name))
	} else {
		return nil, SkillGetOutput{}, errors.New("either skill_id or (project and name) is required")
	}
	if err != nil {
		return nil, SkillGetOutput{}, err
	}
	if !principal.CanAccessProject(sk.Project) {
		return nil, SkillGetOutput{}, errors.New("permission denied: project access restricted")
	}

	ver, files, err := s.store.GetSkillVersion(ctx, sk.ID, in.Version)
	if err != nil {
		return nil, SkillGetOutput{}, err
	}
	relatedWiki, _ := s.store.GetRelatedWikiForSkill(ctx, sk.ID)

	return nil, SkillGetOutput{
		Skill:         *sk,
		Version:       ver.Version,
		SHA256:        ver.SHA256,
		SkillMD:       ver.SkillMDContent,
		RequiredTools: ver.RequiredTools,
		Dependencies:  ver.Dependencies,
		Tags:          ver.Tags,
		Files:         files,
		RelatedWiki:   relatedWiki,
	}, nil
}

func (s *Server) handleSkillReadFile(ctx context.Context, _ *mcp.CallToolRequest, in SkillReadFileInput) (*mcp.CallToolResult, SkillReadFileOutput, error) {
	principal, err := requireRead(ctx)
	if err != nil {
		return nil, SkillReadFileOutput{}, err
	}
	if in.SkillID == "" || in.FilePath == "" {
		return nil, SkillReadFileOutput{}, errors.New("skill_id and file_path are required")
	}

	sk, err := s.store.GetSkillByID(ctx, in.SkillID)
	if err != nil {
		return nil, SkillReadFileOutput{}, err
	}
	if !principal.CanAccessProject(sk.Project) {
		return nil, SkillReadFileOutput{}, errors.New("permission denied: project access restricted")
	}

	ver, _, err := s.store.GetSkillVersion(ctx, sk.ID, in.Version)
	if err != nil {
		return nil, SkillReadFileOutput{}, err
	}

	data, err := s.repo.ReadSkillFile(ver.StoragePath, in.FilePath)
	if err != nil {
		return nil, SkillReadFileOutput{}, err
	}

	encoding := "utf8"
	content := string(data)
	if !utf8.Valid(data) {
		encoding = "base64"
		content = base64.StdEncoding.EncodeToString(data)
	}

	return nil, SkillReadFileOutput{
		SkillID:  sk.ID,
		Version:  ver.Version,
		FilePath: in.FilePath,
		Encoding: encoding,
		Content:  content,
		SHA256:   storage.ComputeSHA256(data),
		Size:     int64(len(data)),
	}, nil
}
