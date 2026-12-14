package mcpserver_test

import (
	"context"
	"io"
	"net/http"
	"strings"
	"testing"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/babashunsuke/skill-wiki-mcp/internal/config"
	"github.com/babashunsuke/skill-wiki-mcp/internal/mcpserver"
	"github.com/babashunsuke/skill-wiki-mcp/internal/store"
)

// TestWikiSlugPerWorkspace checks that two workspaces can use the same wiki
// slug: separate files, lookups without a workspace resolve among readable
// workspaces (or ask for one), and every write stays in its workspace.
func TestWikiSlugPerWorkspace(t *testing.T) {
	tokens := []config.TokenConfig{
		{ID: "root", Name: "root", TokenHash: hashToken("tok-root"), Role: "admin", Workspaces: []string{"*"}, TrustedEnvironment: true},
		{ID: "a-ed", Name: "alpha-editor", TokenHash: hashToken("tok-a-ed"), Role: "editor", Workspaces: []string{"alpha"}, Projects: []string{"*"}},
		{ID: "ab", Name: "both-reader", TokenHash: hashToken("tok-ab"), Role: "reader", Workspaces: []string{"alpha", "beta"}, Projects: []string{"*"}},
	}
	httpSrv, cleanup := startTestServerWithTokens(t, t.TempDir(), tokens)
	defer cleanup()
	root := connectMCPClient(t, httpSrv.URL, "tok-root")
	aEd := connectMCPClient(t, httpSrv.URL, "tok-a-ed")
	ab := connectMCPClient(t, httpSrv.URL, "tok-ab")

	mustCall[mcpserver.WorkspaceWriteOutput](t, root, "workspace_create", mcpserver.WorkspaceWriteInput{Name: "alpha", Projects: []string{"cam"}})
	mustCall[mcpserver.WorkspaceWriteOutput](t, root, "workspace_create", mcpserver.WorkspaceWriteInput{Name: "beta", Projects: []string{"ops"}})
	reg := func(project, name string) string {
		return mustCall[mcpserver.SkillRegisterOutput](t, root, "skill_register", mcpserver.SkillRegisterInput{Project: project,
			Files: []mcpserver.FileInput{{Path: "SKILL.md", Content: skillMD(name, "About "+name+".", "# "+name)}}}).SkillID
	}
	aSkill, bSkill := reg("cam", "alpha-setup"), reg("ops", "beta-setup")
	create := func(ws, skill, title string) mcpserver.WikiWriteOutput {
		return mustCall[mcpserver.WikiWriteOutput](t, root, "wiki_create", mcpserver.WikiCreateInput{Workspace: ws, Slug: "setup-guide", Title: title,
			Content: title + " body", SourceRefs: []store.WikiSourceRef{{SkillID: skill, SkillVersion: "1.0.0"}}})
	}
	create("alpha", aSkill, "Alpha setup")
	create("beta", bSkill, "Beta setup")
	if _, isErr := callToolJSON[mcpserver.WikiWriteOutput](t, root, "wiki_create", mcpserver.WikiCreateInput{Workspace: "beta", Slug: "setup-guide", Title: "Dup",
		Content: "x", SourceRefs: []store.WikiSourceRef{{SkillID: bSkill, SkillVersion: "1.0.0"}}}); !isErr {
		t.Fatal("a slug must stay unique within a workspace")
	}

	// A caller who sees one of them gets it without naming the workspace.
	r := mustCall[mcpserver.WikiReadOutput](t, aEd, "wiki_read", mcpserver.WikiReadInput{Slug: "setup-guide"})
	if r.Article.Workspace != "alpha" || r.Article.Title != "Alpha setup" {
		t.Fatalf("alpha editor read: %+v", r.Article)
	}
	// Separate files in the repository.
	rb := mustCall[mcpserver.WikiReadOutput](t, ab, "wiki_read", mcpserver.WikiReadInput{Slug: "setup-guide", Workspace: "beta"})
	if rb.Article.Title != "Beta setup" || rb.Article.StoragePath == r.Article.StoragePath || !strings.HasPrefix(rb.Article.StoragePath, "workspaces/beta/") {
		t.Fatalf("beta article: %+v (alpha path %s)", rb.Article, r.Article.StoragePath)
	}
	// A caller who sees both must choose; the error names only readable workspaces.
	msg := toolErrorText(t, ab, "wiki_read", mcpserver.WikiReadInput{Slug: "setup-guide"})
	if !strings.Contains(msg, "alpha") || !strings.Contains(msg, "beta") || !strings.Contains(msg, "workspace") {
		t.Fatalf("ambiguous slug should ask for a workspace: %s", msg)
	}
	if msg := toolErrorText(t, aEd, "wiki_read", mcpserver.WikiReadInput{Slug: "setup-guide", Workspace: "beta"}); !strings.Contains(msg, "not found") {
		t.Fatalf("a hidden workspace must look like not found: %s", msg)
	}

	// Updates touch only the named workspace.
	mustCall[mcpserver.WikiWriteOutput](t, aEd, "wiki_update", mcpserver.WikiUpdateInput{Slug: "setup-guide", Title: "Alpha setup v2", Content: "new",
		ExpectedRevision: r.Revision, SourceRefs: []store.WikiSourceRef{{SkillID: aSkill, SkillVersion: "1.0.0"}}})
	if rb2 := mustCall[mcpserver.WikiReadOutput](t, ab, "wiki_read", mcpserver.WikiReadInput{Slug: "setup-guide", Workspace: "beta"}); rb2.Article.Title != "Beta setup" || rb2.Revision != rb.Revision {
		t.Fatalf("updating alpha changed beta: %+v", rb2.Article)
	}
	hist := mustCall[mcpserver.WikiHistoryOutput](t, ab, "wiki_history", mcpserver.WikiHistoryInput{Slug: "setup-guide", Workspace: "alpha"})
	if len(hist.Revisions) != 2 {
		t.Fatalf("alpha history: %+v", hist)
	}

	// Resource URIs: the workspace form is unambiguous; the short form resolves when unique.
	read := func(s *mcp.ClientSession, uri string) (string, error) {
		res, err := s.ReadResource(context.Background(), &mcp.ReadResourceParams{URI: uri})
		if err != nil {
			return "", err
		}
		return res.Contents[0].Text, nil
	}
	if txt, err := read(ab, "wiki://workspace/beta/article/setup-guide"); err != nil || !strings.Contains(txt, "Beta setup body") {
		t.Fatalf("workspace URI: %q %v", txt, err)
	}
	if _, err := read(ab, "wiki://article/setup-guide"); err == nil {
		t.Fatal("ambiguous short URI should fail")
	}
	if txt, err := read(aEd, "wiki://article/setup-guide"); err != nil || !strings.Contains(txt, "new") {
		t.Fatalf("short URI for a single match: %q %v", txt, err)
	}
	if _, err := read(aEd, "wiki://workspace/beta/article/setup-guide"); err == nil {
		t.Fatal("a hidden workspace URI must not be readable")
	}

	// Search results and the graph keep the two apart.
	sr := mustCall[mcpserver.WikiSearchOutput](t, ab, "wiki_search", mcpserver.WikiSearchInput{Query: "setup"})
	seen := map[string]bool{}
	for _, h := range sr.Results {
		if h.Article.Slug == "setup-guide" {
			seen[h.Article.Workspace] = true
		}
	}
	if !seen["alpha"] || !seen["beta"] {
		t.Fatalf("search should return both articles: %+v", sr.Results)
	}
	for _, id := range []string{"alpha:wiki/setup-guide", "beta:wiki/setup-guide"} {
		e := mustCall[mcpserver.GraphEntityOutput](t, ab, "graph_get_entity", mcpserver.GraphEntityInput{EntityID: id})
		if e.Entity.RefID != "setup-guide" {
			t.Fatalf("graph entity %s: %+v", id, e.Entity)
		}
	}

	// Web UI: ambiguous slugs offer a choice; ?workspace= opens one.
	get := func(token, path string) (int, string) {
		req, _ := http.NewRequest(http.MethodGet, httpSrv.URL+path, nil)
		req.Header.Set("Authorization", "Bearer "+token)
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		defer resp.Body.Close()
		b, _ := io.ReadAll(resp.Body)
		return resp.StatusCode, string(b)
	}
	if code, body := get("tok-ab", "/ui/wiki/setup-guide"); code != http.StatusMultipleChoices || !strings.Contains(body, "workspace=beta") || !strings.Contains(body, "workspace=alpha") {
		t.Fatalf("ambiguous web page: %d %s", code, body)
	}
	if code, body := get("tok-ab", "/ui/wiki/setup-guide?workspace=beta"); code != http.StatusOK || !strings.Contains(body, "Beta setup") {
		t.Fatalf("web page with workspace: %d", code)
	}
	if code, body := get("tok-a-ed", "/ui/wiki/setup-guide"); code != http.StatusOK || !strings.Contains(body, "Alpha setup v2") {
		t.Fatalf("single match web page: %d", code)
	}
	if code, _ := get("tok-a-ed", "/ui/wiki/setup-guide?workspace=beta"); code != http.StatusNotFound {
		t.Fatalf("hidden workspace page: %d", code)
	}
}
