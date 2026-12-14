package mcpserver

import (
	"context"
	"errors"
	"net/url"
	"strings"
	"unicode/utf8"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/babashunsuke/skill-wiki-mcp/internal/auth"
	"github.com/babashunsuke/skill-wiki-mcp/internal/security"
	"github.com/babashunsuke/skill-wiki-mcp/internal/storage"
	"github.com/babashunsuke/skill-wiki-mcp/internal/store"
)

func (s *Server) registerResources() {
	s.addResourceTemplate(&mcp.ResourceTemplate{
		Name:        "skill_file",
		Title:       "Skill File Resource",
		Description: "Read SKILL.md or related files for a registered skill using skill://{project}/{slug}/{path}",
		URITemplate: "skill://{project}/{slug}/{+path}",
	}, s.handleReadSkillResource)

	s.addResource(&mcp.Resource{
		URI:         "wiki://schema",
		Name:        "wiki_schema",
		Title:       "Wiki SCHEMA.md",
		Description: "LLM Wiki structure, rules, and ingestion workflow",
		MIMEType:    "text/markdown",
	}, s.handleReadWikiStaticResource)

	s.addResource(&mcp.Resource{
		URI:         "wiki://index",
		Name:        "wiki_index",
		Title:       "Wiki index.md",
		Description: "Master index of all Wiki knowledge articles",
		MIMEType:    "text/markdown",
	}, s.handleReadWikiStaticResource)

	s.addResourceTemplate(&mcp.ResourceTemplate{
		Name:        "wiki_article",
		Title:       "Wiki Article",
		Description: "Read a Wiki knowledge article using wiki://article/{slug}",
		URITemplate: "wiki://article/{slug}",
		MIMEType:    "text/markdown",
	}, s.handleReadWikiArticleResource)

	s.addResourceTemplate(&mcp.ResourceTemplate{
		Name:        "wiki_workspace_article",
		Title:       "Wiki Article in a Workspace",
		Description: "Read a Wiki article of a given workspace using wiki://workspace/{workspace}/article/{slug} (slugs are unique per workspace)",
		URITemplate: "wiki://workspace/{workspace}/article/{slug}",
		MIMEType:    "text/markdown",
	}, s.handleReadWikiArticleResource)
}

// wikiURI is the resource URI of a wiki article: wiki://article/{slug} in the
// default workspace (unchanged), wiki://workspace/{workspace}/article/{slug}
// elsewhere, since slugs are unique per workspace.
func wikiURI(workspace, slug string) string {
	if workspace == "" || workspace == store.DefaultWorkspace {
		return "wiki://article/" + slug
	}
	return "wiki://workspace/" + url.PathEscape(workspace) + "/article/" + slug
}

// parseWikiURI returns the workspace ("" = resolve among readable
// workspaces) and slug of a wiki article URI.
func parseWikiURI(uri string) (workspace, slug string, ok bool) {
	u, err := url.Parse(uri)
	if err != nil || u.Scheme != "wiki" {
		return "", "", false
	}
	path := strings.TrimPrefix(u.Path, "/")
	switch u.Host {
	case "article":
		return "", security.Slugify(path), path != ""
	case "workspace":
		ws, rest, found := strings.Cut(path, "/article/")
		if !found || ws == "" || rest == "" {
			return "", "", false
		}
		if w, err := url.PathUnescape(ws); err == nil {
			ws = w
		}
		return ws, security.Slugify(rest), true
	}
	return "", "", false
}

func (s *Server) handleReadWikiStaticResource(ctx context.Context, req *mcp.ReadResourceRequest) (*mcp.ReadResourceResult, error) {
	principal, err := requireRead(ctx)
	if err != nil {
		return nil, err
	}
	var data []byte
	switch req.Params.URI {
	case "wiki://schema":
		data, err = s.repo.ReadRepoFile("SCHEMA.md")
	case "wiki://index":
		var text string
		text, err = s.renderScopedWikiFile(ctx, principal, "index.md")
		data = []byte(text)
	default:
		return nil, errors.New("unknown wiki resource URI")
	}
	if err != nil {
		return nil, err
	}
	return &mcp.ReadResourceResult{
		Contents: []*mcp.ResourceContents{{
			URI:      req.Params.URI,
			MIMEType: "text/markdown",
			Text:     string(data),
		}},
	}, nil
}

func (s *Server) handleReadWikiArticleResource(ctx context.Context, req *mcp.ReadResourceRequest) (*mcp.ReadResourceResult, error) {
	principal, err := requireRead(ctx)
	if err != nil {
		return nil, err
	}
	ws, slug, ok := parseWikiURI(req.Params.URI)
	if !ok {
		return nil, errors.New("invalid wiki article URI")
	}
	art, _, _, err := s.visibleWiki(ctx, principal, auth.CapRead, ws, slug, "")
	if err != nil {
		return nil, mcp.ResourceNotFoundError(req.Params.URI)
	}
	data, err := s.repo.ReadRepoFile(art.StoragePath)
	if err != nil {
		return nil, err
	}
	return &mcp.ReadResourceResult{
		Contents: []*mcp.ResourceContents{{
			URI:      req.Params.URI,
			MIMEType: "text/markdown",
			Text:     string(data),
		}},
	}, nil
}

func (s *Server) handleReadSkillResource(ctx context.Context, req *mcp.ReadResourceRequest) (*mcp.ReadResourceResult, error) {
	principal, err := requireRead(ctx)
	if err != nil {
		return nil, err
	}
	if req == nil || req.Params == nil || req.Params.URI == "" {
		return nil, errors.New("missing resource URI")
	}

	u, err := url.Parse(req.Params.URI)
	if err != nil || u.Scheme != "skill" {
		return nil, errors.New("invalid skill resource URI")
	}

	project := u.Host
	trimmedPath := strings.TrimPrefix(u.Path, "/")
	parts := strings.SplitN(trimmedPath, "/", 2)
	if project == "" || len(parts) < 2 || parts[0] == "" || parts[1] == "" {
		return nil, errors.New("resource URI must match skill://{project}/{slug}/{path}")
	}
	slug := security.Slugify(parts[0])
	relPath := parts[1]

	sk, err := s.store.GetSkillByProjectAndSlug(ctx, project, slug)
	if err != nil || !s.allowed(ctx, principal, auth.CapRead, sk.Workspace, sk.Project) {
		return nil, mcp.ResourceNotFoundError(req.Params.URI)
	}
	data, err := s.readServedSkillFile(ctx, *sk, relPath)
	if err != nil {
		return nil, mcp.ResourceNotFoundError(req.Params.URI)
	}

	rc := &mcp.ResourceContents{
		URI:      req.Params.URI,
		MIMEType: storage.DetectMimeType(relPath, data),
	}
	if utf8.Valid(data) {
		rc.Text = string(data)
	} else {
		rc.Blob = data
	}

	return &mcp.ReadResourceResult{
		Contents: []*mcp.ResourceContents{rc},
	}, nil
}

func (s *Server) addResource(r *mcp.Resource, h mcp.ResourceHandler) {
	for _, srv := range s.servers {
		srv.AddResource(r, h)
	}
}

func (s *Server) addResourceTemplate(t *mcp.ResourceTemplate, h mcp.ResourceHandler) {
	for _, srv := range s.servers {
		srv.AddResourceTemplate(t, h)
	}
}
