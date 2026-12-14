package mcpserver

import (
	"context"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/babashunsuke/skill-wiki-mcp/internal/auth"
	"github.com/babashunsuke/skill-wiki-mcp/internal/version"

	"github.com/babashunsuke/skill-wiki-mcp/internal/store"
)

// CategoryListInput defines parameters for category_list.
type CategoryListInput struct{}

// CategoryListOutput returns category counts.
type CategoryListOutput struct {
	Categories []store.CategoryCount `json:"categories"`
}

// ProjectListInput defines parameters for project_list.
type ProjectListInput struct{}

// ProjectListOutput returns project counts.
type ProjectListOutput struct {
	Projects []store.ProjectCount `json:"projects"`
}

// ServerStatusInput defines parameters for server_status.
type ServerStatusInput struct{}

// ServerStatusOutput returns runtime health, Git commit, and aggregate counts.
type ServerStatusOutput struct {
	Service           string `json:"service"`
	Version           string `json:"version"`
	UptimeSeconds     int64  `json:"uptime_seconds"`
	GitCommit         string `json:"git_commit"`
	SkillCount        int    `json:"skill_count"`
	SkillVersionCount int    `json:"skill_version_count"`
	WikiArticleCount  int    `json:"wiki_article_count"`
	ActiveIngestCount int    `json:"active_ingest_count"`
	OpenConflictCount int    `json:"open_conflict_count"`
}

func (s *Server) registerAdminTools() {
	addTool(s, auth.CapRead, &mcp.Tool{
		Name:        "category_list",
		Description: "List legacy skill categories with counts (prefer domain_list).",
	}, s.handleCategoryList)

	addTool(s, auth.CapRead, &mcp.Tool{
		Name:        "project_list",
		Description: "List all accessible projects and their registered skill counts.",
	}, s.handleProjectList)

	addTool(s, auth.CapRead, &mcp.Tool{
		Name:        "server_status",
		Description: "Return server uptime, latest Git commit, and skill/wiki/ingest/conflict counts.",
	}, s.handleServerStatus)
}

func (s *Server) handleCategoryList(ctx context.Context, _ *mcp.CallToolRequest, _ CategoryListInput) (*mcp.CallToolResult, CategoryListOutput, error) {
	principal, err := requireRead(ctx)
	if err != nil {
		return nil, CategoryListOutput{}, err
	}
	cats, err := s.store.ListCategories(ctx, s.acl(ctx, principal, auth.CapRead))
	if err != nil {
		return nil, CategoryListOutput{}, err
	}
	return nil, CategoryListOutput{Categories: cats}, nil
}

func (s *Server) handleProjectList(ctx context.Context, _ *mcp.CallToolRequest, _ ProjectListInput) (*mcp.CallToolResult, ProjectListOutput, error) {
	principal, err := requireRead(ctx)
	if err != nil {
		return nil, ProjectListOutput{}, err
	}
	projs, err := s.store.ListProjects(ctx, s.acl(ctx, principal, auth.CapRead))
	if err != nil {
		return nil, ProjectListOutput{}, err
	}
	return nil, ProjectListOutput{Projects: projs}, nil
}

func (s *Server) handleServerStatus(ctx context.Context, _ *mcp.CallToolRequest, _ ServerStatusInput) (*mcp.CallToolResult, ServerStatusOutput, error) {
	principal, err := requireRead(ctx)
	if err != nil {
		return nil, ServerStatusOutput{}, err
	}
	counts, err := s.store.GetServerCounts(ctx, s.acl(ctx, principal, auth.CapRead))
	if err != nil {
		return nil, ServerStatusOutput{}, err
	}
	return nil, ServerStatusOutput{
		Service:           "skill-wiki-mcp",
		Version:           version.String(),
		UptimeSeconds:     int64(time.Since(s.startedAt).Seconds()),
		GitCommit:         s.repo.LatestCommit(ctx),
		SkillCount:        counts.SkillCount,
		SkillVersionCount: counts.SkillVersionCount,
		WikiArticleCount:  counts.WikiArticleCount,
		ActiveIngestCount: counts.ActiveIngestCount,
		OpenConflictCount: counts.OpenConflictCount,
	}, nil
}
