package mcpserver_test

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/babashunsuke/skill-wiki-mcp/internal/auth"
	"github.com/babashunsuke/skill-wiki-mcp/internal/config"
	"github.com/babashunsuke/skill-wiki-mcp/internal/mcpserver"
	"github.com/babashunsuke/skill-wiki-mcp/internal/storage"
	"github.com/babashunsuke/skill-wiki-mcp/internal/store"
	"github.com/babashunsuke/skill-wiki-mcp/migrations"
)

func TestSemanticAndHybridSearch(t *testing.T) {
	// Mock OpenAI-compatible embedding server that maps deployment concepts to [1,0]
	// and database concepts to [0,1], with zero lexical overlap required.
	embSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var req struct {
			Input string `json:"input"`
		}
		_ = json.NewDecoder(r.Body).Decode(&req)
		vec := []float32{0, 1}
		lower := strings.ToLower(req.Input)
		if strings.Contains(lower, "kubernetes") || strings.Contains(lower, "container orchestration") || strings.Contains(lower, "コンテナ") {
			vec = []float32{1, 0}
		}
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{
			"data": []map[string]any{{"embedding": vec}},
		})
	}))
	defer embSrv.Close()

	dataDir := t.TempDir()
	cfg := config.Default()
	cfg.Server.DataDir = dataDir
	cfg.Auth.Tokens = []config.TokenConfig{
		{ID: "editor-all", Name: "editor", TokenHash: hashToken("tok-editor"), Role: "editor", Projects: []string{"*"}},
	}
	cfg.Embedding = config.EmbeddingConfig{
		Enabled:        true,
		Endpoint:       embSrv.URL + "/v1",
		Model:          "mock-embed",
		TimeoutSeconds: 5,
	}

	st, err := store.Open(cfg.DBPath())
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = st.Close() }()
	if err := st.Migrate(context.Background(), migrations.All()...); err != nil {
		t.Fatal(err)
	}
	repo, err := storage.NewRepo(cfg.RepoDir(), true, cfg.Server.GitAuthorName, cfg.Server.GitAuthorEmail)
	if err != nil {
		t.Fatal(err)
	}
	authn, err := auth.NewAuthenticator(cfg.Auth)
	if err != nil {
		t.Fatal(err)
	}
	srv, err := mcpserver.New(cfg, st, repo)
	if err != nil {
		t.Fatal(err)
	}
	httpSrv := httptest.NewServer(srv.HTTPHandler(authn))
	defer func() {
		httpSrv.CloseClientConnections()
		httpSrv.Close()
	}()

	editor := connectMCPClient(t, httpSrv.URL, "tok-editor")
	defer func() { _ = editor.Close() }()

	// Register a Kubernetes skill and a Postgres skill.
	skK8s, isErr := callToolJSON[mcpserver.SkillRegisterOutput](t, editor, "skill_register", mcpserver.SkillRegisterInput{
		Project:     "alpha",
		Name:        "k8s-ops",
		Description: "Kubernetes cluster operations",
		Files:       []mcpserver.FileInput{{Path: "SKILL.md", Content: "# Kubernetes\nManage pods."}},
	})
	if isErr {
		t.Fatal("failed to register k8s skill")
	}

	_, isErr = callToolJSON[mcpserver.SkillRegisterOutput](t, editor, "skill_register", mcpserver.SkillRegisterInput{
		Project:     "alpha",
		Name:        "pg-backup",
		Description: "PostgreSQL backup procedure",
		Files:       []mcpserver.FileInput{{Path: "SKILL.md", Content: "# Postgres\nRun pg_dump."}},
	})
	if isErr {
		t.Fatal("failed to register pg skill")
	}

	// Query with zero lexical overlap ("コンテナ基盤") -> semantic search must match k8s-ops!
	semSkillOut, isErr := callToolJSON[mcpserver.SkillSearchOutput](t, editor, "skill_search", mcpserver.SkillSearchInput{
		Query: "コンテナ基盤",
		Mode:  "semantic",
	})
	if isErr || semSkillOut.Count != 1 || semSkillOut.Results[0].Skill.ID != skK8s.SkillID {
		t.Fatalf("expected semantic skill_search to match k8s-ops, got %+v (isErr=%v)", semSkillOut, isErr)
	}

	// Create a Wiki article and verify semantic wiki_search.
	_, isErr = callToolJSON[mcpserver.WikiWriteOutput](t, editor, "wiki_create", mcpserver.WikiCreateInput{
		Slug:       "container-platform",
		Title:      "Kubernetes Platform Guide",
		Category:   "concepts",
		Content:    "Kubernetes orchestration best practices.",
		SourceRefs: []store.WikiSourceRef{{SkillID: skK8s.SkillID, SkillVersion: skK8s.Version}},
	})
	if isErr {
		t.Fatal("failed to create wiki article")
	}

	semWikiOut, isErr := callToolJSON[mcpserver.WikiSearchOutput](t, editor, "wiki_search", mcpserver.WikiSearchInput{
		Query: "コンテナ運用",
		Mode:  "semantic",
	})
	if isErr || semWikiOut.Count != 1 || semWikiOut.Results[0].Article.Slug != "container-platform" {
		t.Fatalf("expected semantic wiki_search to match container-platform, got %+v (isErr=%v)", semWikiOut, isErr)
	}
}
