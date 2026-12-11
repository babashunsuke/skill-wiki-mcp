package mcpserver

import (
	"context"
	"errors"
	"fmt"
	"strings"

	"github.com/google/uuid"
	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/syun/skill-wiki-mcp/internal/ingest"
	"github.com/syun/skill-wiki-mcp/internal/security"
	"github.com/syun/skill-wiki-mcp/internal/storage"
	"github.com/syun/skill-wiki-mcp/internal/store"
	"github.com/syun/skill-wiki-mcp/internal/wiki"
)

// WikiSearchInput defines parameters for wiki_search.
type WikiSearchInput struct {
	Query    string `json:"query,omitempty" jsonschema:"Keyword or natural-language search query"`
	Category string `json:"category,omitempty" jsonschema:"Filter by Wiki category"`
	Status   string `json:"status,omitempty" jsonschema:"Filter by status (active, conflict_review, archived)"`
	Mode     string `json:"mode,omitempty" jsonschema:"Search mode: hybrid (default), keyword, or semantic"`
	Limit    int    `json:"limit,omitempty" jsonschema:"Maximum results to return (default 20)"`
}

// WikiSearchOutput returns matching Wiki article summaries.
type WikiSearchOutput struct {
	Results []store.WikiSearchResult `json:"results"`
	Count   int                      `json:"count"`
}

// WikiReadInput defines parameters for wiki_read.
type WikiReadInput struct {
	Slug   string `json:"slug,omitempty" jsonschema:"Article slug (or special files: SCHEMA.md, index.md, changelog.md)"`
	WikiID string `json:"wiki_id,omitempty" jsonschema:"Wiki article ID"`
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
	Slug             string                `json:"slug" jsonschema:"Target article slug"`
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
	Slug    string `json:"slug,omitempty" jsonschema:"Starting Wiki article slug"`
	SkillID string `json:"skill_id,omitempty" jsonschema:"Starting Skill ID"`
	Depth   int    `json:"depth,omitempty" jsonschema:"Link traversal depth (1-3, default 1)"`
}

// WikiRelatedOutput returns connected Wiki articles and Skills.
type WikiRelatedOutput struct {
	RelatedWiki   []store.WikiArticle   `json:"related_wiki"`
	RelatedSkills []store.Skill         `json:"related_skills"`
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

func (s *Server) registerWikiTools() {
	mcp.AddTool(s.mcpServer, &mcp.Tool{
		Name:        "wiki_search",
		Description: "Search synthesized Wiki knowledge articles by keyword, category, or status.",
	}, s.handleWikiSearch)

	mcp.AddTool(s.mcpServer, &mcp.Tool{
		Name:        "wiki_read",
		Description: "Read a Wiki article (or SCHEMA.md / index.md / changelog.md) with its source attributions and revision.",
	}, s.handleWikiRead)

	mcp.AddTool(s.mcpServer, &mcp.Tool{
		Name:        "wiki_create",
		Description: "Create a new Wiki article with mandatory source skill references. Stages if ingest_id is provided.",
	}, s.handleWikiCreate)

	mcp.AddTool(s.mcpServer, &mcp.Tool{
		Name:        "wiki_update",
		Description: "Update an existing Wiki article with optimistic revision locking. Stages if ingest_id is provided.",
	}, s.handleWikiUpdate)

	mcp.AddTool(s.mcpServer, &mcp.Tool{
		Name:        "wiki_related",
		Description: "Find related Wiki articles and Skills connected to a given Wiki slug or Skill ID.",
	}, s.handleWikiRelated)

	mcp.AddTool(s.mcpServer, &mcp.Tool{
		Name:        "wiki_lint",
		Description: "Check Wiki integrity for broken links, missing sources, unresolved conflicts, and stale skill references.",
	}, s.handleWikiLint)
}

func (s *Server) handleWikiSearch(ctx context.Context, _ *mcp.CallToolRequest, in WikiSearchInput) (*mcp.CallToolResult, WikiSearchOutput, error) {
	if _, err := requireRead(ctx); err != nil {
		return nil, WikiSearchOutput{}, err
	}
	mode := strings.ToLower(strings.TrimSpace(in.Mode))
	if mode == "" {
		mode = "hybrid"
	}

	var results []store.WikiSearchResult
	var err error
	if mode != "semantic" || s.embedder == nil || strings.TrimSpace(in.Query) == "" {
		results, err = s.store.SearchWiki(ctx, store.SearchWikiFilter{
			Query:    in.Query,
			Category: in.Category,
			Status:   in.Status,
			Limit:    in.Limit,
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
					if artErr != nil {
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
	return nil, WikiSearchOutput{Results: results, Count: len(results)}, nil
}

func (s *Server) handleWikiRead(ctx context.Context, _ *mcp.CallToolRequest, in WikiReadInput) (*mcp.CallToolResult, WikiReadOutput, error) {
	if _, err := requireRead(ctx); err != nil {
		return nil, WikiReadOutput{}, err
	}

	switch in.Slug {
	case "SCHEMA.md", "index.md", "changelog.md":
		data, err := s.repo.ReadRepoFile(in.Slug)
		if err != nil {
			return nil, WikiReadOutput{}, err
		}
		return nil, WikiReadOutput{Slug: in.Slug, Content: string(data)}, nil
	}

	var art *store.WikiArticle
	var refs []store.WikiSourceRef
	var related []string
	var err error

	if in.WikiID != "" {
		art, refs, related, err = s.store.GetWikiArticleByID(ctx, in.WikiID)
	} else if in.Slug != "" {
		art, refs, related, err = s.store.GetWikiArticleBySlug(ctx, security.Slugify(in.Slug))
	} else {
		return nil, WikiReadOutput{}, errors.New("slug or wiki_id is required")
	}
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
	principal, err := requireWrite(ctx, "")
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

	slug := security.Slugify(in.Slug)
	cat := security.Slugify(in.Category)
	if cat == "" {
		cat = "general"
	}
	related := mergeRelatedSlugs(in.RelatedSlugs, in.Content)

	if in.IngestID != "" {
		err := s.ingestMgr.Stage(ctx, in.IngestID, ingest.StagedOperation{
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
		Slug:        slug,
		Title:       in.Title,
		Category:    cat,
		Status:      "active",
		StoragePath: storage.WikiArticleRelPath(cat, slug),
		Summary:     in.Summary,
	}
	saved, err := s.store.SaveWikiArticle(ctx, store.SaveWikiParams{
		Article:      art,
		Content:      in.Content,
		SourceRefs:   in.SourceRefs,
		RelatedSlugs: related,
		IsUpdate:     false,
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
	principal, err := requireWrite(ctx, "")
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
		err := s.ingestMgr.Stage(ctx, in.IngestID, ingest.StagedOperation{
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
			Slug:        slug,
			Title:       in.Title,
			Category:    cat,
			Status:      status,
			StoragePath: storage.WikiArticleRelPath(cat, slug),
			Summary:     in.Summary,
		},
		Content:          in.Content,
		SourceRefs:       in.SourceRefs,
		RelatedSlugs:     related,
		ExpectedRevision: in.ExpectedRevision,
		IsUpdate:         true,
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

	var queue []string
	if in.Slug != "" {
		art, refs, relSlugs, err := s.store.GetWikiArticleBySlug(ctx, security.Slugify(in.Slug))
		if err != nil {
			return nil, WikiRelatedOutput{}, err
		}
		seenWiki[art.Slug] = struct{}{}
		for _, r := range refs {
			seenSkill[r.SkillID] = struct{}{}
		}
		queue = append(queue, relSlugs...)
	} else if in.SkillID != "" {
		seenSkill[in.SkillID] = struct{}{}
		refs, err := s.store.GetRelatedWikiForSkill(ctx, in.SkillID)
		if err != nil {
			return nil, WikiRelatedOutput{}, err
		}
		for _, r := range refs {
			queue = append(queue, r.Slug)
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
		for _, slug := range queue {
			if _, ok := seenWiki[slug]; ok {
				continue
			}
			seenWiki[slug] = struct{}{}
			art, refs, relSlugs, err := s.store.GetWikiArticleBySlug(ctx, slug)
			if err != nil {
				continue
			}
			wikiOut = append(wikiOut, *art)
			for _, r := range refs {
				seenSkill[r.SkillID] = struct{}{}
			}
			nextQueue = append(nextQueue, relSlugs...)
		}
		queue = nextQueue
	}

	for sid := range seenSkill {
		if sid == in.SkillID {
			continue
		}
		sk, err := s.store.GetSkillByID(ctx, sid)
		if err == nil && principal.CanAccessProject(sk.Project) {
			skillOut = append(skillOut, *sk)
		}
	}

	return nil, WikiRelatedOutput{RelatedWiki: wikiOut, RelatedSkills: skillOut}, nil
}

func (s *Server) handleWikiLint(ctx context.Context, _ *mcp.CallToolRequest, in WikiLintInput) (*mcp.CallToolResult, WikiLintOutput, error) {
	if _, err := requireRead(ctx); err != nil {
		return nil, WikiLintOutput{}, err
	}

	scope := in.Scope
	if scope == "" {
		scope = "all"
	}

	issues, err := s.store.LintWiki(ctx, scope)
	if err != nil {
		return nil, WikiLintOutput{}, err
	}

	if scope == "all" || scope == "links" {
		articles, err := s.store.ListAllWikiArticles(ctx)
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

	return nil, WikiLintOutput{Issues: issues, Count: len(issues)}, nil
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
