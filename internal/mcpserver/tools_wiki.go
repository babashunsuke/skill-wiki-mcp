package mcpserver

import (
	"context"
	"errors"
	"fmt"
	"strings"

	"github.com/google/uuid"
	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/babashunsuke/skill-wiki-mcp/internal/auth"

	"github.com/babashunsuke/skill-wiki-mcp/internal/access"
	"github.com/babashunsuke/skill-wiki-mcp/internal/ingest"
	"github.com/babashunsuke/skill-wiki-mcp/internal/security"
	"github.com/babashunsuke/skill-wiki-mcp/internal/storage"
	"github.com/babashunsuke/skill-wiki-mcp/internal/store"
	"github.com/babashunsuke/skill-wiki-mcp/internal/wiki"
)

// WikiSearchInput defines parameters for wiki_search.
type WikiSearchInput struct {
	Query       string   `json:"query,omitempty" jsonschema:"Keyword or natural-language search query"`
	Workspace   string   `json:"workspace,omitempty" jsonschema:"Filter by workspace"`
	Domains     []string `json:"domains,omitempty" jsonschema:"Filter by knowledge domains (includes sub-domains)"`
	Category    string   `json:"category,omitempty" jsonschema:"Filter by Wiki category"`
	Status      string   `json:"status,omitempty" jsonschema:"Filter by status (active, conflict_review, archived)"`
	Mode        string   `json:"mode,omitempty" jsonschema:"Search mode: hybrid (default), keyword, or semantic"`
	Limit       int      `json:"limit,omitempty" jsonschema:"Maximum results to return (default 20)"`
	ExpandGraph bool     `json:"expand_graph,omitempty" jsonschema:"Also return articles related through the knowledge graph, with paths"`
}

// WikiSearchOutput returns matching Wiki article summaries.
type WikiSearchOutput struct {
	Results []store.WikiSearchResult `json:"results"`
	Count   int                      `json:"count"`
	// GraphRelated lists articles reached through the knowledge graph (expand_graph).
	GraphRelated []GraphRelated `json:"graph_related,omitempty"`
}

// WikiReadInput defines parameters for wiki_read.
type WikiReadInput struct {
	Slug      string `json:"slug,omitempty" jsonschema:"Article slug (or special files: SCHEMA.md, index.md, changelog.md)"`
	Workspace string `json:"workspace,omitempty" jsonschema:"Workspace of the article (needed only when the slug exists in several workspaces you can read)"`
	WikiID    string `json:"wiki_id,omitempty" jsonschema:"Wiki article ID"`
}

// WikiReadOutput returns Wiki article content, provenance, and links.
type WikiReadOutput struct {
	Article      *store.WikiArticle    `json:"article,omitempty"`
	Slug         string                `json:"slug"`
	Content      string                `json:"content"`
	SourceRefs   []store.WikiSourceRef `json:"source_refs,omitempty"`
	RelatedSlugs []string              `json:"related_slugs,omitempty"`
	Revision     int                   `json:"revision"`
}

// WikiCreateInput defines parameters for wiki_create.
type WikiCreateInput struct {
	Workspace    string                `json:"workspace,omitempty" jsonschema:"Workspace (defaults to the source skills' workspace)"`
	Domains      []string              `json:"domains,omitempty" jsonschema:"Knowledge domain IDs"`
	Slug         string                `json:"slug" jsonschema:"URL/filename-safe article slug"`
	Title        string                `json:"title" jsonschema:"Article title"`
	Category     string                `json:"category,omitempty" jsonschema:"Wiki category (concepts, workflows, tools, troubleshooting)"`
	Summary      string                `json:"summary,omitempty" jsonschema:"One-line summary for index.md"`
	Content      string                `json:"content" jsonschema:"Markdown body of the Wiki article"`
	SourceRefs   []store.WikiSourceRef `json:"source_refs" jsonschema:"Mandatory source skill references ({skill_id, skill_version})"`
	RelatedSlugs []string              `json:"related_slugs,omitempty" jsonschema:"Slugs of related Wiki articles"`
	IngestID     string                `json:"ingest_id,omitempty" jsonschema:"Optional active ingest_id to stage this creation transactionally"`
}

// WikiWriteOutput returns the result of wiki_create or wiki_update.
type WikiWriteOutput struct {
	WikiID   string `json:"wiki_id,omitempty"`
	Slug     string `json:"slug"`
	Revision int    `json:"revision"`
	Staged   bool   `json:"staged"`
	IngestID string `json:"ingest_id,omitempty"`
}

// WikiUpdateInput defines parameters for wiki_update.
type WikiUpdateInput struct {
	Domains          []string              `json:"domains,omitempty" jsonschema:"Replace knowledge domains (omit to keep)"`
	Note             string                `json:"note,omitempty" jsonschema:"Short change note for the history"`
	Slug             string                `json:"slug" jsonschema:"Target article slug"`
	Workspace        string                `json:"workspace,omitempty" jsonschema:"Workspace of the article (needed only when the slug exists in several workspaces you can read)"`
	ExpectedRevision int                   `json:"expected_revision" jsonschema:"Expected current revision for optimistic concurrency control"`
	Title            string                `json:"title" jsonschema:"Updated title"`
	Category         string                `json:"category,omitempty" jsonschema:"Updated category"`
	Summary          string                `json:"summary,omitempty" jsonschema:"Updated summary"`
	Content          string                `json:"content" jsonschema:"Updated Markdown body"`
	SourceRefs       []store.WikiSourceRef `json:"source_refs" jsonschema:"Mandatory source skill references"`
	RelatedSlugs     []string              `json:"related_slugs,omitempty" jsonschema:"Slugs of related Wiki articles"`
	Status           string                `json:"status,omitempty" jsonschema:"Status: active, conflict_review, or archived"`
	IngestID         string                `json:"ingest_id,omitempty" jsonschema:"Optional active ingest_id to stage this update transactionally"`
}

// WikiRelatedInput defines parameters for wiki_related.
type WikiRelatedInput struct {
	Slug      string `json:"slug,omitempty" jsonschema:"Starting Wiki article slug"`
	Workspace string `json:"workspace,omitempty" jsonschema:"Workspace of the article (needed only when the slug exists in several workspaces you can read)"`
	SkillID   string `json:"skill_id,omitempty" jsonschema:"Starting Skill ID"`
	Depth     int    `json:"depth,omitempty" jsonschema:"Link traversal depth (1-3, default 1)"`
}

// WikiRelatedOutput returns connected Wiki articles and Skills.
type WikiRelatedOutput struct {
	RelatedWiki   []store.WikiArticle `json:"related_wiki"`
	RelatedSkills []store.Skill       `json:"related_skills"`
}

// WikiLintInput defines parameters for wiki_lint.
type WikiLintInput struct {
	Scope string `json:"scope,omitempty" jsonschema:"Lint scope: all (default), links, sources, conflicts, or stale"`
}

// WikiLintOutput returns detected integrity issues.
type WikiLintOutput struct {
	Issues []store.WikiLintIssue `json:"issues"`
	Count  int                   `json:"count"`
}

// WikiHistoryInput defines parameters for wiki_history.
type WikiHistoryInput struct {
	Slug      string `json:"slug" jsonschema:"Article slug"`
	Workspace string `json:"workspace,omitempty" jsonschema:"Workspace of the article (needed only when the slug exists in several workspaces you can read)"`
}

// WikiHistoryOutput returns an article's revision history (newest first).
type WikiHistoryOutput struct {
	Slug      string               `json:"slug"`
	Revisions []store.WikiRevision `json:"revisions"`
}

func (s *Server) registerWikiTools() {
	addTool(s, auth.CapRead, &mcp.Tool{
		Name:        "wiki_search",
		Description: "Search synthesized Wiki knowledge articles by keyword, category, or status.",
	}, s.handleWikiSearch)

	addTool(s, auth.CapRead, &mcp.Tool{
		Name:        "wiki_read",
		Description: "Read a Wiki article (or SCHEMA.md / index.md / changelog.md) with its source attributions and revision.",
	}, s.handleWikiRead)

	addTool(s, auth.CapEdit, &mcp.Tool{
		Name:        "wiki_create",
		Description: "Create a new Wiki article with mandatory source skill references. Stages if ingest_id is provided.",
	}, s.handleWikiCreate)

	addTool(s, auth.CapEdit, &mcp.Tool{
		Name:        "wiki_update",
		Description: "Update an existing Wiki article with optimistic revision locking. Stages if ingest_id is provided.",
	}, s.handleWikiUpdate)

	addTool(s, auth.CapRead, &mcp.Tool{
		Name:        "wiki_related",
		Description: "Find related Wiki articles and Skills connected to a given Wiki slug or Skill ID.",
	}, s.handleWikiRelated)

	addTool(s, auth.CapRead, &mcp.Tool{
		Name:        "wiki_lint",
		Description: "Check Wiki integrity for broken links, missing sources, unresolved conflicts, and stale skill references.",
	}, s.handleWikiLint)

	addTool(s, auth.CapRead, &mcp.Tool{
		Name:        "wiki_history",
		Description: "List an article's revisions: author, note, sources, and content hash.",
	}, s.handleWikiHistory)
}

func (s *Server) handleWikiSearch(ctx context.Context, _ *mcp.CallToolRequest, in WikiSearchInput) (*mcp.CallToolResult, WikiSearchOutput, error) {
	principal, err := requireRead(ctx)
	if err != nil {
		return nil, WikiSearchOutput{}, err
	}
	acl := s.acl(ctx, principal, auth.CapRead)
	var domains []string
	if len(in.Domains) > 0 {
		if domains, err = s.store.ExpandDomains(ctx, in.Domains); err != nil {
			return nil, WikiSearchOutput{}, err
		}
	}
	mode := strings.ToLower(strings.TrimSpace(in.Mode))
	if mode == "" {
		mode = "hybrid"
	}

	var results []store.WikiSearchResult
	if mode != "semantic" || s.embedder == nil || strings.TrimSpace(in.Query) == "" {
		results, err = s.store.SearchWiki(ctx, store.SearchWikiFilter{
			Query:     in.Query,
			Category:  in.Category,
			Status:    in.Status,
			Workspace: in.Workspace,
			Domains:   domains,
			ACL:       acl,
			Limit:     in.Limit,
		})
		if err != nil {
			return nil, WikiSearchOutput{}, err
		}
	}

	if (mode == "hybrid" || mode == "semantic") && s.embedder != nil && strings.TrimSpace(in.Query) != "" {
		if qVec, embErr := s.embedder.Embed(ctx, in.Query); embErr == nil {
			limit := in.Limit
			if limit <= 0 || limit > 100 {
				limit = 20
			}
			semHits, semErr := s.store.SearchSemantic(ctx, "wiki", s.embedder.Name(), qVec, limit)
			if semErr == nil {
				seen := make(map[string]struct{}, len(results))
				for _, r := range results {
					seen[r.Article.ID] = struct{}{}
				}
				for _, sh := range semHits {
					if _, ok := seen[sh.ID]; ok {
						continue
					}
					art, refs, _, artErr := s.store.GetWikiArticleByID(ctx, sh.ID)
					if artErr != nil || !acl.AllowsWorkspace(art.Workspace) {
						continue
					}
					if in.Workspace != "" && art.Workspace != in.Workspace {
						continue
					}
					if len(domains) > 0 && !overlaps(art.Domains, domains) {
						continue
					}
					if in.Category != "" && art.Category != in.Category {
						continue
					}
					if in.Status != "" && art.Status != in.Status {
						continue
					}
					srcIDs := make([]string, 0, len(refs))
					for _, ref := range refs {
						srcIDs = append(srcIDs, ref.SkillID)
					}
					results = append(results, store.WikiSearchResult{
						Article:        *art,
						SourceSkillIDs: srcIDs,
					})
					seen[art.ID] = struct{}{}
					if len(results) >= limit {
						break
					}
				}
			}
		}
	}
	out := WikiSearchOutput{Results: nonNil(results), Count: len(results)}
	if in.ExpandGraph && strings.TrimSpace(in.Query) != "" {
		out.GraphRelated = s.graphRelatedRefs(ctx, principal, in.Workspace, in.Query, "wiki://")
	}
	return nil, out, nil
}

func (s *Server) handleWikiRead(ctx context.Context, _ *mcp.CallToolRequest, in WikiReadInput) (*mcp.CallToolResult, WikiReadOutput, error) {
	principal, err := requireRead(ctx)
	if err != nil {
		return nil, WikiReadOutput{}, err
	}

	switch in.Slug {
	case "SCHEMA.md":
		data, err := s.repo.ReadRepoFile(in.Slug)
		if err != nil {
			return nil, WikiReadOutput{}, err
		}
		return nil, WikiReadOutput{Slug: in.Slug, Content: string(data)}, nil
	case "index.md", "changelog.md":
		// These files cover every workspace, so they are rendered per caller.
		content, err := s.renderScopedWikiFile(ctx, principal, in.Slug)
		if err != nil {
			return nil, WikiReadOutput{}, err
		}
		return nil, WikiReadOutput{Slug: in.Slug, Content: content}, nil
	}

	slug := in.Slug
	if slug != "" {
		slug = security.Slugify(slug)
	}
	art, refs, related, err := s.visibleWiki(ctx, principal, auth.CapRead, in.Workspace, slug, in.WikiID)
	if err != nil {
		return nil, WikiReadOutput{}, err
	}

	data, err := s.repo.ReadRepoFile(art.StoragePath)
	if err != nil {
		return nil, WikiReadOutput{}, err
	}
	return nil, WikiReadOutput{
		Article:      art,
		Slug:         art.Slug,
		Content:      string(data),
		SourceRefs:   refs,
		RelatedSlugs: related,
		Revision:     art.Revision,
	}, nil
}

func (s *Server) handleWikiCreate(ctx context.Context, _ *mcp.CallToolRequest, in WikiCreateInput) (*mcp.CallToolResult, WikiWriteOutput, error) {
	principal, err := requireAny(ctx, auth.CapEdit)
	if err != nil {
		return nil, WikiWriteOutput{}, err
	}
	if strings.TrimSpace(in.Slug) == "" || strings.TrimSpace(in.Title) == "" || strings.TrimSpace(in.Content) == "" {
		return nil, WikiWriteOutput{}, errors.New("slug, title, and content are required")
	}
	if len(in.SourceRefs) == 0 {
		return nil, WikiWriteOutput{}, errors.New("source_refs is required: every Wiki article must cite at least one Skill")
	}
	if err := security.ScanSecrets([]byte(in.Content), in.Slug); err != nil {
		return nil, WikiWriteOutput{}, err
	}

	workspace, err := s.sourceWorkspace(ctx, principal, in.Workspace, in.SourceRefs)
	if err != nil {
		return nil, WikiWriteOutput{}, err
	}
	if !s.allowed(ctx, principal, auth.CapEdit, workspace, "") {
		return nil, WikiWriteOutput{}, permissionDenied(auth.CapEdit)
	}

	slug := security.Slugify(in.Slug)
	cat := security.Slugify(in.Category)
	if cat == "" {
		cat = "general"
	}
	related := mergeRelatedSlugs(in.RelatedSlugs, in.Content)

	if in.IngestID != "" {
		sess, err := s.ownIngest(ctx, principal, in.IngestID)
		if err != nil {
			return nil, WikiWriteOutput{}, err
		}
		if sess.Workspace != workspace {
			return nil, WikiWriteOutput{}, errors.New("source skills are not in the ingest session's workspace")
		}
		err = s.ingestMgr.Stage(ctx, in.IngestID, ingest.StagedOperation{
			Domains:      in.Domains,
			Author:       principal.Name,
			Slug:         slug,
			Title:        in.Title,
			Category:     cat,
			Status:       "active",
			Summary:      in.Summary,
			Content:      in.Content,
			SourceRefs:   in.SourceRefs,
			RelatedSlugs: related,
			IsUpdate:     false,
		})
		if err != nil {
			return nil, WikiWriteOutput{}, err
		}
		return nil, WikiWriteOutput{Slug: slug, Staged: true, IngestID: in.IngestID}, nil
	}

	rawPaths, err := s.resolveRawPaths(ctx, in.SourceRefs)
	if err != nil {
		return nil, WikiWriteOutput{}, err
	}

	art := store.WikiArticle{
		ID:          uuid.NewString(),
		Workspace:   workspace,
		Slug:        slug,
		Title:       in.Title,
		Category:    cat,
		Status:      "active",
		StoragePath: storage.WikiArticleRelPath(workspace, cat, slug),
		Summary:     in.Summary,
	}
	saved, err := s.store.SaveWikiArticle(ctx, store.SaveWikiParams{
		Article:      art,
		Content:      in.Content,
		SourceRefs:   in.SourceRefs,
		RelatedSlugs: related,
		IsUpdate:     false,
		Domains:      in.Domains,
		Author:       principal.Name,
		Note:         "created",
	})
	if err != nil {
		return nil, WikiWriteOutput{}, err
	}

	if err := s.commitWikiFiles(ctx, *saved, in.Content, in.SourceRefs, rawPaths, fmt.Sprintf("wiki: create %s", saved.Slug)); err != nil {
		return nil, WikiWriteOutput{}, err
	}
	s.indexEmbedding(ctx, "wiki", saved.ID, saved.Title+"\n"+saved.Summary+"\n"+in.Content)
	_ = s.store.RecordAudit(ctx, principal.TokenID, string(principal.Role), "wiki_create", "wiki", saved.ID, "ok", map[string]string{"slug": saved.Slug})

	return nil, WikiWriteOutput{WikiID: saved.ID, Slug: saved.Slug, Revision: saved.Revision}, nil
}

func (s *Server) handleWikiUpdate(ctx context.Context, _ *mcp.CallToolRequest, in WikiUpdateInput) (*mcp.CallToolResult, WikiWriteOutput, error) {
	principal, err := requireAny(ctx, auth.CapEdit)
	if err != nil {
		return nil, WikiWriteOutput{}, err
	}
	if strings.TrimSpace(in.Slug) == "" || strings.TrimSpace(in.Title) == "" || strings.TrimSpace(in.Content) == "" {
		return nil, WikiWriteOutput{}, errors.New("slug, title, and content are required")
	}
	if in.ExpectedRevision <= 0 {
		return nil, WikiWriteOutput{}, errors.New("expected_revision (> 0) is required for optimistic locking")
	}
	if len(in.SourceRefs) == 0 {
		return nil, WikiWriteOutput{}, errors.New("source_refs is required")
	}
	if err := security.ScanSecrets([]byte(in.Content), in.Slug); err != nil {
		return nil, WikiWriteOutput{}, err
	}

	slug := security.Slugify(in.Slug)
	existing, _, _, err := s.visibleWiki(ctx, principal, auth.CapEdit, in.Workspace, slug, "")
	if err != nil {
		return nil, WikiWriteOutput{}, err
	}
	if _, err := s.sourceWorkspace(ctx, principal, existing.Workspace, in.SourceRefs); err != nil {
		return nil, WikiWriteOutput{}, err
	}
	cat := security.Slugify(in.Category)
	if cat == "" {
		cat = "general"
	}
	status := in.Status
	if status == "" {
		status = "active"
	}
	related := mergeRelatedSlugs(in.RelatedSlugs, in.Content)

	if in.IngestID != "" {
		sess, err := s.ownIngest(ctx, principal, in.IngestID)
		if err != nil {
			return nil, WikiWriteOutput{}, err
		}
		if sess.Workspace != existing.Workspace {
			return nil, WikiWriteOutput{}, errors.New("article is not in the ingest session's workspace")
		}
		err = s.ingestMgr.Stage(ctx, in.IngestID, ingest.StagedOperation{
			Domains:          in.Domains,
			Author:           principal.Name,
			Slug:             slug,
			Title:            in.Title,
			Category:         cat,
			Status:           status,
			Summary:          in.Summary,
			Content:          in.Content,
			SourceRefs:       in.SourceRefs,
			RelatedSlugs:     related,
			ExpectedRevision: in.ExpectedRevision,
			IsUpdate:         true,
		})
		if err != nil {
			return nil, WikiWriteOutput{}, err
		}
		return nil, WikiWriteOutput{Slug: slug, Staged: true, IngestID: in.IngestID}, nil
	}

	rawPaths, err := s.resolveRawPaths(ctx, in.SourceRefs)
	if err != nil {
		return nil, WikiWriteOutput{}, err
	}

	saved, err := s.store.SaveWikiArticle(ctx, store.SaveWikiParams{
		Article: store.WikiArticle{
			Workspace:   existing.Workspace,
			Slug:        slug,
			Title:       in.Title,
			Category:    cat,
			Status:      status,
			StoragePath: storage.KeepWikiPath(existing.Workspace, existing.StoragePath, existing.Category, cat, slug),
			Summary:     in.Summary,
		},
		Content:          in.Content,
		SourceRefs:       in.SourceRefs,
		RelatedSlugs:     related,
		ExpectedRevision: in.ExpectedRevision,
		IsUpdate:         true,
		Domains:          in.Domains,
		Author:           principal.Name,
		Note:             in.Note,
	})
	if err != nil {
		return nil, WikiWriteOutput{}, err
	}

	if err := s.commitWikiFiles(ctx, *saved, in.Content, in.SourceRefs, rawPaths, fmt.Sprintf("wiki: update %s (rev %d)", saved.Slug, saved.Revision)); err != nil {
		return nil, WikiWriteOutput{}, err
	}
	s.indexEmbedding(ctx, "wiki", saved.ID, saved.Title+"\n"+saved.Summary+"\n"+in.Content)
	_ = s.store.RecordAudit(ctx, principal.TokenID, string(principal.Role), "wiki_update", "wiki", saved.ID, "ok", map[string]any{"slug": saved.Slug, "revision": saved.Revision})

	return nil, WikiWriteOutput{WikiID: saved.ID, Slug: saved.Slug, Revision: saved.Revision}, nil
}

func (s *Server) handleWikiRelated(ctx context.Context, _ *mcp.CallToolRequest, in WikiRelatedInput) (*mcp.CallToolResult, WikiRelatedOutput, error) {
	principal, err := requireRead(ctx)
	if err != nil {
		return nil, WikiRelatedOutput{}, err
	}

	seenWiki := make(map[string]struct{})
	seenSkill := make(map[string]struct{})
	var wikiOut []store.WikiArticle
	var skillOut []store.Skill

	// Queue entries are "<workspace>\x00<slug>": slugs are unique per
	// workspace, and links never leave an article's workspace.
	key := func(ws, slug string) string { return ws + "\x00" + slug }
	var queue []string
	if in.Slug != "" {
		art, refs, relSlugs, err := s.visibleWiki(ctx, principal, auth.CapRead, in.Workspace, security.Slugify(in.Slug), "")
		if err != nil {
			return nil, WikiRelatedOutput{}, err
		}
		seenWiki[key(art.Workspace, art.Slug)] = struct{}{}
		for _, r := range refs {
			seenSkill[r.SkillID] = struct{}{}
		}
		for _, rs := range relSlugs {
			queue = append(queue, key(art.Workspace, rs))
		}
	} else if in.SkillID != "" {
		if _, err := s.visibleSkill(ctx, principal, auth.CapRead, in.SkillID); err != nil {
			return nil, WikiRelatedOutput{}, err
		}
		seenSkill[in.SkillID] = struct{}{}
		for _, r := range s.visibleWikiRefs(ctx, principal, in.SkillID) {
			queue = append(queue, key(r.Workspace, r.Slug))
		}
	} else {
		return nil, WikiRelatedOutput{}, errors.New("slug or skill_id is required")
	}

	depth := in.Depth
	if depth <= 0 || depth > 3 {
		depth = 1
	}

	for d := 0; d < depth && len(queue) > 0; d++ {
		var nextQueue []string
		for _, k := range queue {
			if _, ok := seenWiki[k]; ok {
				continue
			}
			seenWiki[k] = struct{}{}
			ws, slug, _ := strings.Cut(k, "\x00")
			art, refs, relSlugs, err := s.visibleWiki(ctx, principal, auth.CapRead, ws, slug, "")
			if err != nil {
				continue
			}
			wikiOut = append(wikiOut, *art)
			for _, r := range refs {
				seenSkill[r.SkillID] = struct{}{}
			}
			for _, rs := range relSlugs {
				nextQueue = append(nextQueue, key(art.Workspace, rs))
			}
		}
		queue = nextQueue
	}

	for sid := range seenSkill {
		if sid == in.SkillID {
			continue
		}
		sk, err := s.store.GetSkillByID(ctx, sid)
		if err == nil && s.allowed(ctx, principal, auth.CapRead, sk.Workspace, sk.Project) {
			skillOut = append(skillOut, *sk)
		}
	}

	return nil, WikiRelatedOutput{RelatedWiki: nonNil(wikiOut), RelatedSkills: nonNil(skillOut)}, nil
}

func (s *Server) handleWikiLint(ctx context.Context, _ *mcp.CallToolRequest, in WikiLintInput) (*mcp.CallToolResult, WikiLintOutput, error) {
	principal, err := requireRead(ctx)
	if err != nil {
		return nil, WikiLintOutput{}, err
	}
	acl := s.acl(ctx, principal, auth.CapRead)

	scope := in.Scope
	if scope == "" {
		scope = "all"
	}

	issues, err := s.store.LintWiki(ctx, scope, acl)
	if err != nil {
		return nil, WikiLintOutput{}, err
	}

	if scope == "all" || scope == "links" {
		articles, err := s.store.ListWikiArticles(ctx, acl)
		if err == nil {
			known := make(map[string]struct{}, len(articles))
			for _, a := range articles {
				if a.Status != "archived" {
					known[a.Slug] = struct{}{}
				}
			}
			for _, a := range articles {
				if a.Status == "archived" {
					continue
				}
				data, err := s.repo.ReadRepoFile(a.StoragePath)
				if err != nil {
					continue
				}
				for _, targetSlug := range wiki.ExtractWikiLinks(string(data)) {
					if _, ok := known[targetSlug]; !ok {
						issues = append(issues, store.WikiLintIssue{
							Type:        "broken_link",
							Severity:    "warning",
							WikiSlug:    a.Slug,
							Description: fmt.Sprintf("References non-existent or archived Wiki slug %q", targetSlug),
							Suggestion:  fmt.Sprintf("Create Wiki article %q or remove the link", targetSlug),
						})
					}
				}
			}
		}
	}

	return nil, WikiLintOutput{Issues: nonNil(issues), Count: len(issues)}, nil
}

func (s *Server) handleWikiHistory(ctx context.Context, _ *mcp.CallToolRequest, in WikiHistoryInput) (*mcp.CallToolResult, WikiHistoryOutput, error) {
	principal, err := requireRead(ctx)
	if err != nil {
		return nil, WikiHistoryOutput{}, err
	}
	art, _, _, err := s.visibleWiki(ctx, principal, auth.CapRead, in.Workspace, security.Slugify(in.Slug), "")
	if err != nil {
		return nil, WikiHistoryOutput{}, err
	}
	revs, err := s.store.ListWikiRevisions(ctx, art.ID)
	if err != nil {
		return nil, WikiHistoryOutput{}, err
	}
	return nil, WikiHistoryOutput{Slug: art.Slug, Revisions: nonNil(revs)}, nil
}

// sourceWorkspace checks that every cited skill is visible and in one
// workspace, and returns it. Wiki knowledge never mixes workspaces.
func (s *Server) sourceWorkspace(ctx context.Context, p *auth.Principal, workspace string, refs []store.WikiSourceRef) (string, error) {
	workspace = strings.TrimSpace(workspace)
	for _, r := range refs {
		sk, err := s.visibleSkill(ctx, p, auth.CapRead, r.SkillID)
		if err != nil {
			return "", fmt.Errorf("source_ref: %w", err)
		}
		if workspace == "" {
			workspace = sk.Workspace
		}
		if sk.Workspace != workspace {
			return "", fmt.Errorf("source skill %s is in another workspace: wiki articles may only cite skills from their own workspace", r.SkillID)
		}
	}
	if workspace == "" {
		workspace = access.DefaultWorkspace(p)
	}
	return workspace, nil
}

// renderScopedWikiFile renders index.md or changelog.md from only the articles the caller can read.
func (s *Server) renderScopedWikiFile(ctx context.Context, p *auth.Principal, name string) (string, error) {
	acl := s.acl(ctx, p, auth.CapRead)
	if name == "index.md" {
		arts, err := s.store.ListWikiArticles(ctx, acl)
		if err != nil {
			return "", err
		}
		return string(wiki.RenderIndexMD(arts)), nil
	}
	changes, err := s.store.RecentWikiChanges(ctx, acl, 200)
	if err != nil {
		return "", err
	}
	var b strings.Builder
	b.WriteString("# Wiki Changelog\n\n")
	for _, c := range changes {
		fmt.Fprintf(&b, "- %s [%s] %s rev %d: %s", c.CreatedAt.Format("2006-01-02 15:04"), c.Workspace, c.Slug, c.Revision, c.Title)
		if c.Note != "" {
			fmt.Fprintf(&b, " (%s)", c.Note)
		}
		if c.Author != "" {
			fmt.Fprintf(&b, " by %s", c.Author)
		}
		b.WriteString("\n")
	}
	return b.String(), nil
}

func overlaps(a, b []string) bool {
	set := make(map[string]struct{}, len(b))
	for _, x := range b {
		set[x] = struct{}{}
	}
	for _, x := range a {
		if _, ok := set[x]; ok {
			return true
		}
	}
	return false
}

func (s *Server) resolveRawPaths(ctx context.Context, refs []store.WikiSourceRef) (map[string]string, error) {
	rawPaths := make(map[string]string, len(refs))
	for _, ref := range refs {
		ver, _, err := s.store.GetSkillVersion(ctx, ref.SkillID, ref.SkillVersion)
		if err != nil {
			return nil, fmt.Errorf("invalid source_ref (%s v%s): %w", ref.SkillID, ref.SkillVersion, err)
		}
		rawPaths[ref.SkillID+":"+ref.SkillVersion] = ver.StoragePath
	}
	return rawPaths, nil
}

func (s *Server) commitWikiFiles(ctx context.Context, art store.WikiArticle, body string, refs []store.WikiSourceRef, rawPaths map[string]string, msg string) error {
	files := map[string][]byte{
		art.StoragePath: wiki.RenderArticleMarkdown(art, body, refs, rawPaths),
	}
	if all, err := s.store.ListAllWikiArticles(ctx); err == nil {
		files["index.md"] = wiki.RenderIndexMD(all)
	}
	existingChangelog, _ := s.repo.ReadRepoFile("changelog.md")
	files["changelog.md"] = wiki.AppendChangelog(existingChangelog, msg)
	_, err := s.repo.WriteAndCommitFiles(ctx, files, msg)
	return err
}

func mergeRelatedSlugs(explicit []string, content string) []string {
	seen := make(map[string]struct{})
	var out []string
	for _, s := range explicit {
		slug := security.Slugify(s)
		if slug != "" {
			if _, ok := seen[slug]; !ok {
				seen[slug] = struct{}{}
				out = append(out, slug)
			}
		}
	}
	for _, s := range wiki.ExtractWikiLinks(content) {
		if _, ok := seen[s]; !ok {
			seen[s] = struct{}{}
			out = append(out, s)
		}
	}
	return out
}
