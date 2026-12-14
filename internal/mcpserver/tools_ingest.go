package mcpserver

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/babashunsuke/skill-wiki-mcp/internal/auth"
	"github.com/babashunsuke/skill-wiki-mcp/internal/ingest"
	"github.com/babashunsuke/skill-wiki-mcp/internal/store"
	"github.com/babashunsuke/skill-wiki-mcp/internal/wiki"
)

// IngestBeginInput defines parameters for ingest_begin.
type IngestBeginInput struct {
	Workspace  string   `json:"workspace,omitempty" jsonschema:"Workspace of the skills (defaults to the first skill's workspace)"`
	SkillIDs   []string `json:"skill_ids" jsonschema:"List of skill IDs to synthesize into the Wiki (all in one workspace)"`
	AgentName  string   `json:"agent_name,omitempty" jsonschema:"Name of the AI agent performing the ingest"`
	TTLSeconds int      `json:"ttl_seconds,omitempty" jsonschema:"Session timeout in seconds (default 1800)"`
}

// IngestBeginOutput returns the new ingest session ID and SCHEMA.md instructions.
type IngestBeginOutput struct {
	IngestID  string    `json:"ingest_id"`
	ExpiresAt time.Time `json:"expires_at"`
	SchemaMD  string    `json:"schema_md"`
}

// IngestContextInput defines parameters for ingest_context.
type IngestContextInput struct {
	IngestID string `json:"ingest_id" jsonschema:"Active ingest session ID"`
}

// IngestSkillContext provides full skill details for synthesis.
type IngestSkillContext struct {
	Skill   store.Skill `json:"skill"`
	Version string      `json:"version"`
	SkillMD string      `json:"skill_md"`
	Tags    []string    `json:"tags"`
	Tools   []string    `json:"required_tools"`
}

// IngestContextOutput returns target skills, existing Wiki index, and candidate related Wiki articles.
type IngestContextOutput struct {
	IngestID     string                   `json:"ingest_id"`
	TargetSkills []IngestSkillContext     `json:"target_skills"`
	RelatedWiki  []store.WikiSearchResult `json:"related_wiki"`
	IndexMD      string                   `json:"index_md"`
}

// IngestCommitInput defines parameters for ingest_commit.
type IngestCommitInput struct {
	IngestID          string                 `json:"ingest_id" jsonschema:"Active ingest session ID"`
	CommitMessage     string                 `json:"commit_message,omitempty" jsonschema:"Git commit and changelog message"`
	ConflictsDetected []ingest.ConflictInput `json:"conflicts_detected,omitempty" jsonschema:"Contradictions found across skills to flag for review"`
}

// IngestCommitOutput returns committed Wiki IDs and Git commit hash.
type IngestCommitOutput struct {
	CommittedWikiIDs []string `json:"committed_wiki_ids"`
	GitCommit        string   `json:"git_commit"`
}

// IngestAbortInput defines parameters for ingest_abort.
type IngestAbortInput struct {
	IngestID string `json:"ingest_id" jsonschema:"Active ingest session ID to abort"`
	Reason   string `json:"reason,omitempty" jsonschema:"Optional reason for aborting"`
}

// IngestAbortOutput confirms transaction rollback.
type IngestAbortOutput struct {
	Aborted bool `json:"aborted"`
}

func (s *Server) registerIngestTools() {
	addTool(s, auth.CapEdit, &mcp.Tool{
		Name:        "ingest_begin",
		Description: "Start a transactional Wiki-fication session for one or more skills and retrieve SCHEMA.md rules.",
	}, s.handleIngestBegin)

	addTool(s, auth.CapEdit, &mcp.Tool{
		Name:        "ingest_context",
		Description: "Retrieve target skill contents, existing Wiki index, and candidate related Wiki articles for an active ingest session.",
	}, s.handleIngestContext)

	addTool(s, auth.CapEdit, &mcp.Tool{
		Name:        "ingest_commit",
		Description: "Atomically commit all staged Wiki creations/updates, record conflicts, update index.md/changelog.md, and commit to Git.",
	}, s.handleIngestCommit)

	addTool(s, auth.CapEdit, &mcp.Tool{
		Name:        "ingest_abort",
		Description: "Abort an active ingest session and discard all staged changes without modifying the live Wiki.",
	}, s.handleIngestAbort)

	addTool(s, auth.CapEdit, &mcp.Tool{
		Name:        "ingest_status",
		Description: "Show an ingest session's status and staged article slugs (to resume after an interruption).",
	}, s.handleIngestStatus)
}

// IngestStatusInput defines parameters for ingest_status.
type IngestStatusInput struct {
	IngestID string `json:"ingest_id" jsonschema:"Ingest session ID"`
}

// IngestStatusOutput reports progress of an ingest session (resumable after restarts).
type IngestStatusOutput struct {
	IngestID    string    `json:"ingest_id"`
	Workspace   string    `json:"workspace"`
	Status      string    `json:"status"`
	AgentName   string    `json:"agent_name"`
	SkillIDs    []string  `json:"skill_ids"`
	StagedSlugs []string  `json:"staged_slugs"`
	CreatedAt   time.Time `json:"created_at"`
	ExpiresAt   time.Time `json:"expires_at"`
}

func (s *Server) handleIngestBegin(ctx context.Context, _ *mcp.CallToolRequest, in IngestBeginInput) (*mcp.CallToolResult, IngestBeginOutput, error) {
	principal, err := requireAny(ctx, auth.CapEdit)
	if err != nil {
		return nil, IngestBeginOutput{}, err
	}
	if len(in.SkillIDs) == 0 {
		return nil, IngestBeginOutput{}, errors.New("skill_ids must not be empty")
	}
	workspace := strings.TrimSpace(in.Workspace)
	for _, sid := range in.SkillIDs {
		sk, err := s.visibleSkill(ctx, principal, auth.CapRead, sid)
		if err != nil {
			return nil, IngestBeginOutput{}, err
		}
		if workspace == "" {
			workspace = sk.Workspace
		}
		if sk.Workspace != workspace {
			return nil, IngestBeginOutput{}, fmt.Errorf("skill %s is in another workspace: an ingest session works inside one workspace", sid)
		}
	}
	if !s.allowed(ctx, principal, auth.CapEdit, workspace, "") {
		return nil, IngestBeginOutput{}, permissionDenied(auth.CapEdit)
	}

	agentName := in.AgentName
	if agentName == "" {
		agentName = principal.Name
	}

	ingestID, expiresAt, schemaMD, err := s.ingestMgr.Begin(ctx, in.SkillIDs, agentName, in.TTLSeconds, workspace, principal.TokenID)
	if err != nil {
		return nil, IngestBeginOutput{}, err
	}
	return nil, IngestBeginOutput{
		IngestID:  ingestID,
		ExpiresAt: expiresAt,
		SchemaMD:  schemaMD,
	}, nil
}

// ownIngest loads an ingest session the caller may operate on: the token
// that began it, or an admin of its workspace.
func (s *Server) ownIngest(ctx context.Context, p *auth.Principal, ingestID string) (*store.IngestSessionRow, error) {
	sess, err := s.store.GetIngestSession(ctx, ingestID)
	if err != nil {
		return nil, fmt.Errorf("ingest session: %w", errNotFound)
	}
	if !s.allowed(ctx, p, auth.CapRead, sess.Workspace, "") {
		return nil, fmt.Errorf("ingest session: %w", errNotFound)
	}
	if sess.TokenID != "" && sess.TokenID != p.TokenID && !s.allowed(ctx, p, auth.CapAdmin, sess.Workspace, "") {
		return nil, errors.New("permission denied: this ingest session belongs to another agent")
	}
	if !s.allowed(ctx, p, auth.CapEdit, sess.Workspace, "") {
		return nil, permissionDenied(auth.CapEdit)
	}
	return sess, nil
}

func (s *Server) handleIngestContext(ctx context.Context, _ *mcp.CallToolRequest, in IngestContextInput) (*mcp.CallToolResult, IngestContextOutput, error) {
	principal, err := requireAny(ctx, auth.CapEdit)
	if err != nil {
		return nil, IngestContextOutput{}, err
	}
	if _, err := s.ownIngest(ctx, principal, in.IngestID); err != nil {
		return nil, IngestContextOutput{}, err
	}
	sess, err := s.ingestMgr.ValidateActive(ctx, in.IngestID)
	if err != nil {
		return nil, IngestContextOutput{}, err
	}
	wsACL := &store.ACL{Scopes: []store.ACLScope{{Workspace: sess.Workspace, Projects: []string{"*"}}}}

	targets := make([]IngestSkillContext, 0, len(sess.SkillIDs))
	seenWiki := make(map[string]struct{})
	var relatedWiki []store.WikiSearchResult

	for _, sid := range sess.SkillIDs {
		sk, err := s.store.GetSkillByID(ctx, sid)
		if err != nil {
			continue
		}
		ver, _, err := s.store.GetSkillVersion(ctx, sid, sk.ActiveVersion)
		if err != nil {
			continue
		}
		targets = append(targets, IngestSkillContext{
			Skill:   *sk,
			Version: ver.Version,
			SkillMD: ver.SkillMDContent,
			Tags:    ver.Tags,
			Tools:   ver.RequiredTools,
		})

		hits, err := s.store.SearchWiki(ctx, store.SearchWikiFilter{Query: sk.Name + " " + sk.Description, ACL: wsACL, Limit: 5})
		if err == nil {
			for _, h := range hits {
				if _, ok := seenWiki[h.Article.ID]; !ok {
					seenWiki[h.Article.ID] = struct{}{}
					relatedWiki = append(relatedWiki, h)
				}
			}
		}
	}

	arts, _ := s.store.ListWikiArticles(ctx, wsACL)
	return nil, IngestContextOutput{
		IngestID:     in.IngestID,
		TargetSkills: targets,
		RelatedWiki:  nonNil(relatedWiki),
		IndexMD:      string(wiki.RenderIndexMD(arts)),
	}, nil
}

func (s *Server) handleIngestCommit(ctx context.Context, _ *mcp.CallToolRequest, in IngestCommitInput) (*mcp.CallToolResult, IngestCommitOutput, error) {
	principal, err := requireAny(ctx, auth.CapEdit)
	if err != nil {
		return nil, IngestCommitOutput{}, err
	}
	if _, err := s.ownIngest(ctx, principal, in.IngestID); err != nil {
		return nil, IngestCommitOutput{}, err
	}
	ids, commitHash, err := s.ingestMgr.Commit(ctx, in.IngestID, in.CommitMessage, in.ConflictsDetected)
	if err != nil {
		_ = s.store.RecordAudit(ctx, principal.TokenID, string(principal.Role), "ingest_commit", "ingest", in.IngestID, "error", map[string]string{"error": err.Error()})
		return nil, IngestCommitOutput{}, err
	}
	for _, wid := range ids {
		if art, _, _, artErr := s.store.GetWikiArticleByID(ctx, wid); artErr == nil {
			if data, readErr := s.repo.ReadRepoFile(art.StoragePath); readErr == nil {
				s.indexEmbedding(ctx, "wiki", art.ID, art.Title+"\n"+art.Summary+"\n"+string(data))
			}
		}
	}
	_ = s.store.RecordAudit(ctx, principal.TokenID, string(principal.Role), "ingest_commit", "ingest", in.IngestID, "ok", map[string]any{"wiki_ids": ids, "git_commit": commitHash})

	return nil, IngestCommitOutput{
		CommittedWikiIDs: ids,
		GitCommit:        commitHash,
	}, nil
}

func (s *Server) handleIngestAbort(ctx context.Context, _ *mcp.CallToolRequest, in IngestAbortInput) (*mcp.CallToolResult, IngestAbortOutput, error) {
	principal, err := requireAny(ctx, auth.CapEdit)
	if err != nil {
		return nil, IngestAbortOutput{}, err
	}
	if _, err := s.ownIngest(ctx, principal, in.IngestID); err != nil {
		return nil, IngestAbortOutput{}, err
	}
	if err := s.ingestMgr.Abort(ctx, in.IngestID); err != nil {
		return nil, IngestAbortOutput{}, err
	}
	_ = s.store.RecordAudit(ctx, principal.TokenID, string(principal.Role), "ingest_abort", "ingest", in.IngestID, "ok", map[string]string{"reason": in.Reason})
	return nil, IngestAbortOutput{Aborted: true}, nil
}

func (s *Server) handleIngestStatus(ctx context.Context, _ *mcp.CallToolRequest, in IngestStatusInput) (*mcp.CallToolResult, IngestStatusOutput, error) {
	principal, err := requireAny(ctx, auth.CapEdit)
	if err != nil {
		return nil, IngestStatusOutput{}, err
	}
	sess, err := s.ownIngest(ctx, principal, in.IngestID)
	if err != nil {
		return nil, IngestStatusOutput{}, err
	}
	status := sess.Status
	if status == "active" && time.Now().UTC().After(sess.ExpiresAt) {
		status = "expired"
	}
	var slugs []string
	if status == "active" {
		for _, op := range s.ingestMgr.StagedOps(sess.ID, sess.StagingDir) {
			slugs = append(slugs, op.Slug)
		}
	}
	return nil, IngestStatusOutput{
		IngestID:    sess.ID,
		Workspace:   sess.Workspace,
		Status:      status,
		AgentName:   sess.AgentName,
		SkillIDs:    nonNil(sess.SkillIDs),
		StagedSlugs: nonNil(slugs),
		CreatedAt:   sess.CreatedAt,
		ExpiresAt:   sess.ExpiresAt,
	}, nil
}
