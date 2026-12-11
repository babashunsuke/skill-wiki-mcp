package mcpserver

import (
	"context"
	"errors"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/syun/skill-wiki-mcp/internal/ingest"
	"github.com/syun/skill-wiki-mcp/internal/store"
)

// IngestBeginInput defines parameters for ingest_begin.
type IngestBeginInput struct {
	SkillIDs   []string `json:"skill_ids" jsonschema:"List of skill IDs to synthesize into the Wiki"`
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
	IngestID      string                   `json:"ingest_id"`
	TargetSkills  []IngestSkillContext     `json:"target_skills"`
	RelatedWiki   []store.WikiSearchResult `json:"related_wiki"`
	IndexMD       string                   `json:"index_md"`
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
	mcp.AddTool(s.mcpServer, &mcp.Tool{
		Name:        "ingest_begin",
		Description: "Start a transactional Wiki-fication session for one or more skills and retrieve SCHEMA.md rules.",
	}, s.handleIngestBegin)

	mcp.AddTool(s.mcpServer, &mcp.Tool{
		Name:        "ingest_context",
		Description: "Retrieve target skill contents, existing Wiki index, and candidate related Wiki articles for an active ingest session.",
	}, s.handleIngestContext)

	mcp.AddTool(s.mcpServer, &mcp.Tool{
		Name:        "ingest_commit",
		Description: "Atomically commit all staged Wiki creations/updates, record conflicts, update index.md/changelog.md, and commit to Git.",
	}, s.handleIngestCommit)

	mcp.AddTool(s.mcpServer, &mcp.Tool{
		Name:        "ingest_abort",
		Description: "Abort an active ingest session and discard all staged changes without modifying the live Wiki.",
	}, s.handleIngestAbort)
}

func (s *Server) handleIngestBegin(ctx context.Context, _ *mcp.CallToolRequest, in IngestBeginInput) (*mcp.CallToolResult, IngestBeginOutput, error) {
	principal, err := requireWrite(ctx, "")
	if err != nil {
		return nil, IngestBeginOutput{}, err
	}
	for _, sid := range in.SkillIDs {
		sk, err := s.store.GetSkillByID(ctx, sid)
		if err != nil {
			return nil, IngestBeginOutput{}, err
		}
		if !principal.CanAccessProject(sk.Project) {
			return nil, IngestBeginOutput{}, errors.New("permission denied: project access restricted")
		}
	}

	agentName := in.AgentName
	if agentName == "" {
		agentName = principal.Name
	}

	ingestID, expiresAt, schemaMD, err := s.ingestMgr.Begin(ctx, in.SkillIDs, agentName, in.TTLSeconds)
	if err != nil {
		return nil, IngestBeginOutput{}, err
	}
	return nil, IngestBeginOutput{
		IngestID:  ingestID,
		ExpiresAt: expiresAt,
		SchemaMD:  schemaMD,
	}, nil
}

func (s *Server) handleIngestContext(ctx context.Context, _ *mcp.CallToolRequest, in IngestContextInput) (*mcp.CallToolResult, IngestContextOutput, error) {
	if _, err := requireWrite(ctx, ""); err != nil {
		return nil, IngestContextOutput{}, err
	}
	sess, err := s.ingestMgr.ValidateActive(ctx, in.IngestID)
	if err != nil {
		return nil, IngestContextOutput{}, err
	}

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

		hits, err := s.store.SearchWiki(ctx, store.SearchWikiFilter{Query: sk.Name, Limit: 5})
		if err == nil {
			for _, h := range hits {
				if _, ok := seenWiki[h.Article.ID]; !ok {
					seenWiki[h.Article.ID] = struct{}{}
					relatedWiki = append(relatedWiki, h)
				}
			}
		}
	}

	indexBytes, _ := s.repo.ReadRepoFile("index.md")
	return nil, IngestContextOutput{
		IngestID:     in.IngestID,
		TargetSkills: targets,
		RelatedWiki:  relatedWiki,
		IndexMD:      string(indexBytes),
	}, nil
}

func (s *Server) handleIngestCommit(ctx context.Context, _ *mcp.CallToolRequest, in IngestCommitInput) (*mcp.CallToolResult, IngestCommitOutput, error) {
	principal, err := requireWrite(ctx, "")
	if err != nil {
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
	principal, err := requireWrite(ctx, "")
	if err != nil {
		return nil, IngestAbortOutput{}, err
	}
	if err := s.ingestMgr.Abort(ctx, in.IngestID); err != nil {
		return nil, IngestAbortOutput{}, err
	}
	_ = s.store.RecordAudit(ctx, principal.TokenID, string(principal.Role), "ingest_abort", "ingest", in.IngestID, "ok", map[string]string{"reason": in.Reason})
	return nil, IngestAbortOutput{Aborted: true}, nil
}
