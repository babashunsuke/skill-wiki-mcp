package mcpserver

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/syun/skill-wiki-mcp/internal/security"
	"github.com/syun/skill-wiki-mcp/internal/storage"
	"github.com/syun/skill-wiki-mcp/internal/store"
)

// SkillUpdateInput defines parameters for skill_update.
type SkillUpdateInput struct {
	SkillID          string      `json:"skill_id" jsonschema:"Target skill ID"`
	ExpectedRevision int         `json:"expected_revision" jsonschema:"Expected current revision for optimistic concurrency control"`
	Version          string      `json:"version" jsonschema:"New version string (must differ from existing versions)"`
	Description      string      `json:"description,omitempty" jsonschema:"Updated description"`
	Category         string      `json:"category,omitempty" jsonschema:"Updated category"`
	Tags             []string    `json:"tags,omitempty" jsonschema:"Updated tags"`
	RequiredTools    []string    `json:"required_tools,omitempty" jsonschema:"Updated required tools"`
	Dependencies     []string    `json:"dependencies,omitempty" jsonschema:"Updated dependencies"`
	Changelog        string      `json:"changelog,omitempty" jsonschema:"Summary of changes in this version"`
	Files            []FileInput `json:"files" jsonschema:"Full file set for the new version (must include SKILL.md)"`
}

// SkillUpdateOutput returns the updated skill metadata.
type SkillUpdateOutput struct {
	SkillID    string `json:"skill_id"`
	NewVersion string `json:"new_version"`
	Revision   int    `json:"revision"`
	SHA256     string `json:"sha256"`
}

// SkillHistoryInput defines parameters for skill_history.
type SkillHistoryInput struct {
	SkillID string `json:"skill_id" jsonschema:"Target skill ID"`
}

// SkillHistoryOutput returns the immutable version history of a skill.
type SkillHistoryOutput struct {
	SkillID       string                    `json:"skill_id"`
	ActiveVersion string                    `json:"active_version"`
	Versions      []store.SkillHistoryEntry `json:"versions"`
}

// SkillPublishInput defines parameters for skill_publish.
type SkillPublishInput struct {
	SkillID      string `json:"skill_id" jsonschema:"Target skill ID"`
	Version      string `json:"version,omitempty" jsonschema:"Version to publish (defaults to active version)"`
	TargetStatus string `json:"target_status" jsonschema:"Target status: private, draft, review, published, or archived"`
	ReviewNote   string `json:"review_note,omitempty" jsonschema:"Optional review or approval note"`
}

// SkillPublishOutput returns the updated publish status and published path.
type SkillPublishOutput struct {
	SkillID       string `json:"skill_id"`
	PublishStatus string `json:"publish_status"`
	PublishedPath string `json:"published_path,omitempty"`
	Revision      int    `json:"revision"`
}

// SkillRollbackInput defines parameters for skill_rollback.
type SkillRollbackInput struct {
	SkillID       string `json:"skill_id" jsonschema:"Target skill ID"`
	TargetVersion string `json:"target_version" jsonschema:"Previously registered version to restore as active"`
	Reason        string `json:"reason,omitempty" jsonschema:"Reason for rollback"`
}

// SkillRollbackOutput confirms the active version after rollback.
type SkillRollbackOutput struct {
	SkillID       string `json:"skill_id"`
	ActiveVersion string `json:"active_version"`
	Revision      int    `json:"revision"`
}

func (s *Server) registerSkillLifecycleTools() {
	mcp.AddTool(s.mcpServer, &mcp.Tool{
		Name:        "skill_update",
		Description: "Register a new immutable version of an existing skill with optimistic revision locking.",
	}, s.handleSkillUpdate)

	mcp.AddTool(s.mcpServer, &mcp.Tool{
		Name:        "skill_history",
		Description: "List all registered versions, SHA-256 digests, and changelogs for a skill.",
	}, s.handleSkillHistory)

	mcp.AddTool(s.mcpServer, &mcp.Tool{
		Name:        "skill_publish",
		Description: "Change a skill's publish status (private, draft, review, published, archived). Requires admin role.",
	}, s.handleSkillPublish)

	mcp.AddTool(s.mcpServer, &mcp.Tool{
		Name:        "skill_rollback",
		Description: "Roll back a skill's active version to a previously registered immutable version. Requires admin role.",
	}, s.handleSkillRollback)
}

func (s *Server) handleSkillUpdate(ctx context.Context, _ *mcp.CallToolRequest, in SkillUpdateInput) (*mcp.CallToolResult, SkillUpdateOutput, error) {
	if in.SkillID == "" || strings.TrimSpace(in.Version) == "" {
		return nil, SkillUpdateOutput{}, errors.New("skill_id and version are required")
	}
	if in.ExpectedRevision <= 0 {
		return nil, SkillUpdateOutput{}, errors.New("expected_revision (> 0) is required")
	}
	if len(in.Files) == 0 {
		return nil, SkillUpdateOutput{}, errors.New("files must not be empty")
	}

	sk, err := s.store.GetSkillByID(ctx, in.SkillID)
	if err != nil {
		return nil, SkillUpdateOutput{}, err
	}
	principal, err := requireWrite(ctx, sk.Project)
	if err != nil {
		return nil, SkillUpdateOutput{}, err
	}

	payloads, skillMDContent, bundleSHA, err := s.validateAndBuildPayloads(in.Files)
	if err != nil {
		return nil, SkillUpdateOutput{}, err
	}

	version := strings.TrimSpace(in.Version)
	projectSlug := security.Slugify(sk.Project)
	storageRelDir := storage.RawSkillRelDir(projectSlug, sk.Slug, version)

	commitMsg := fmt.Sprintf("skill: update %s/%s to v%s", projectSlug, sk.Slug, version)
	if err := s.repo.WriteRawSkill(ctx, storageRelDir, payloads, commitMsg); err != nil {
		return nil, SkillUpdateOutput{}, fmt.Errorf("write raw skill version: %w", err)
	}

	now := time.Now().UTC()
	versionID := uuid.NewString()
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

	updated, err := s.store.UpdateSkillVersion(ctx, store.UpdateSkillVersionParams{
		SkillID:          sk.ID,
		ExpectedRevision: in.ExpectedRevision,
		Description:      strings.TrimSpace(in.Description),
		Category:         strings.TrimSpace(in.Category),
		Version: store.SkillVersion{
			ID:             versionID,
			SkillID:        sk.ID,
			Version:        version,
			SHA256:         bundleSHA,
			StoragePath:    storageRelDir,
			SkillMDContent: skillMDContent,
			RequiredTools:  in.RequiredTools,
			Dependencies:   in.Dependencies,
			Tags:           in.Tags,
			Changelog:      in.Changelog,
			CreatedBy:      principal.Name,
			CreatedAt:      now,
		},
		Files: fileRecords,
	})
	if err != nil {
		_ = s.repo.RemoveRawSkillDir(storageRelDir)
		return nil, SkillUpdateOutput{}, err
	}
	s.indexEmbedding(ctx, "skill", sk.ID, sk.Name+"\n"+updated.Description+"\n"+skillMDContent)

	_ = s.store.RecordAudit(ctx, principal.TokenID, string(principal.Role), "skill_update", "skill", sk.ID, "ok", map[string]any{
		"version":  version,
		"revision": updated.Revision,
	})

	return nil, SkillUpdateOutput{
		SkillID:    updated.ID,
		NewVersion: updated.ActiveVersion,
		Revision:   updated.Revision,
		SHA256:     bundleSHA,
	}, nil
}

func (s *Server) handleSkillHistory(ctx context.Context, _ *mcp.CallToolRequest, in SkillHistoryInput) (*mcp.CallToolResult, SkillHistoryOutput, error) {
	principal, err := requireRead(ctx)
	if err != nil {
		return nil, SkillHistoryOutput{}, err
	}
	if in.SkillID == "" {
		return nil, SkillHistoryOutput{}, errors.New("skill_id is required")
	}
	sk, err := s.store.GetSkillByID(ctx, in.SkillID)
	if err != nil {
		return nil, SkillHistoryOutput{}, err
	}
	if !principal.CanAccessProject(sk.Project) {
		return nil, SkillHistoryOutput{}, errors.New("permission denied: project access restricted")
	}

	versions, err := s.store.ListSkillHistory(ctx, sk.ID)
	if err != nil {
		return nil, SkillHistoryOutput{}, err
	}
	return nil, SkillHistoryOutput{
		SkillID:       sk.ID,
		ActiveVersion: sk.ActiveVersion,
		Versions:      versions,
	}, nil
}

func (s *Server) handleSkillPublish(ctx context.Context, _ *mcp.CallToolRequest, in SkillPublishInput) (*mcp.CallToolResult, SkillPublishOutput, error) {
	principal, err := requirePrincipal(ctx)
	if err != nil {
		return nil, SkillPublishOutput{}, err
	}
	if !principal.Role.IsAdmin() {
		return nil, SkillPublishOutput{}, errors.New("permission denied: admin role required for skill_publish")
	}
	if in.SkillID == "" {
		return nil, SkillPublishOutput{}, errors.New("skill_id is required")
	}

	switch in.TargetStatus {
	case "private", "draft", "review", "published", "archived":
	default:
		return nil, SkillPublishOutput{}, fmt.Errorf("invalid target_status %q", in.TargetStatus)
	}

	sk, err := s.store.GetSkillByID(ctx, in.SkillID)
	if err != nil {
		return nil, SkillPublishOutput{}, err
	}
	if !principal.CanAccessProject(sk.Project) {
		return nil, SkillPublishOutput{}, errors.New("permission denied: project access restricted")
	}

	ver, _, err := s.store.GetSkillVersion(ctx, sk.ID, in.Version)
	if err != nil {
		return nil, SkillPublishOutput{}, err
	}

	var pubPath string
	projectSlug := security.Slugify(sk.Project)
	if in.TargetStatus == "published" {
		pubPath, err = s.repo.PublishSkill(ctx, ver.StoragePath, projectSlug, sk.Slug, ver.Version)
		if err != nil {
			return nil, SkillPublishOutput{}, fmt.Errorf("publish skill files: %w", err)
		}
	} else if sk.PublishStatus == "published" {
		if err := s.repo.UnpublishSkill(ctx, projectSlug, sk.Slug, in.TargetStatus); err != nil {
			return nil, SkillPublishOutput{}, fmt.Errorf("unpublish skill files: %w", err)
		}
	}

	updated, err := s.store.SetSkillPublishStatus(ctx, sk.ID, in.TargetStatus)
	if err != nil {
		return nil, SkillPublishOutput{}, err
	}

	_ = s.store.RecordAudit(ctx, principal.TokenID, string(principal.Role), "skill_publish", "skill", sk.ID, "ok", map[string]any{
		"target_status": in.TargetStatus,
		"version":       ver.Version,
		"review_note":   in.ReviewNote,
	})

	return nil, SkillPublishOutput{
		SkillID:       updated.ID,
		PublishStatus: updated.PublishStatus,
		PublishedPath: pubPath,
		Revision:      updated.Revision,
	}, nil
}

func (s *Server) handleSkillRollback(ctx context.Context, _ *mcp.CallToolRequest, in SkillRollbackInput) (*mcp.CallToolResult, SkillRollbackOutput, error) {
	principal, err := requirePrincipal(ctx)
	if err != nil {
		return nil, SkillRollbackOutput{}, err
	}
	if !principal.Role.IsAdmin() {
		return nil, SkillRollbackOutput{}, errors.New("permission denied: admin role required for skill_rollback")
	}
	if in.SkillID == "" || in.TargetVersion == "" {
		return nil, SkillRollbackOutput{}, errors.New("skill_id and target_version are required")
	}

	sk, err := s.store.GetSkillByID(ctx, in.SkillID)
	if err != nil {
		return nil, SkillRollbackOutput{}, err
	}
	if !principal.CanAccessProject(sk.Project) {
		return nil, SkillRollbackOutput{}, errors.New("permission denied: project access restricted")
	}

	updated, err := s.store.RollbackSkillVersion(ctx, sk.ID, in.TargetVersion)
	if err != nil {
		return nil, SkillRollbackOutput{}, err
	}

	_ = s.store.RecordAudit(ctx, principal.TokenID, string(principal.Role), "skill_rollback", "skill", sk.ID, "ok", map[string]any{
		"target_version": in.TargetVersion,
		"reason":         in.Reason,
	})

	return nil, SkillRollbackOutput{
		SkillID:       updated.ID,
		ActiveVersion: updated.ActiveVersion,
		Revision:      updated.Revision,
	}, nil
}
