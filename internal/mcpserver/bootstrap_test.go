package mcpserver_test

import (
	"context"
	"net/http/httptest"
	"testing"

	"github.com/babashunsuke/skill-wiki-mcp/internal/auth"
	"github.com/babashunsuke/skill-wiki-mcp/internal/config"
	"github.com/babashunsuke/skill-wiki-mcp/internal/mcpserver"
	"github.com/babashunsuke/skill-wiki-mcp/internal/storage"
	"github.com/babashunsuke/skill-wiki-mcp/internal/store"
	"github.com/babashunsuke/skill-wiki-mcp/migrations"
)

func TestBootstrapSkillsSyncAndServe(t *testing.T) {
	ctx := context.Background()
	cfg := config.Default()
	cfg.Server.DataDir = t.TempDir()
	cfg.Auth.Tokens = []config.TokenConfig{{ID: "r", Name: "reader", TokenHash: hashToken("tok-r"), Role: "reader", Projects: []string{"*"}, Workspaces: []string{"default"}}}
	st, err := store.Open(cfg.DBPath())
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	if err := st.Migrate(ctx, migrations.All()...); err != nil {
		t.Fatal(err)
	}
	repo, err := storage.NewRepo(cfg.RepoDir(), true, "t", "t@example.invalid")
	if err != nil {
		t.Fatal(err)
	}
	srv, err := mcpserver.New(cfg, st, repo)
	if err != nil {
		t.Fatal(err)
	}
	for i := 0; i < 2; i++ { // idempotent
		if err := srv.SyncBootstrapSkills(ctx); err != nil {
			t.Fatalf("sync %d: %v", i, err)
		}
	}
	authn, err := auth.NewAuthenticator(cfg.Auth)
	if err != nil {
		t.Fatal(err)
	}
	httpSrv := httptest.NewServer(srv.HTTPHandler(authn))
	defer httpSrv.Close()

	res := rpc(t, httpSrv.URL, "tok-r", "skills/list", map[string]any{})["result"].(map[string]any)
	got := map[string]bool{}
	for _, e := range res["skills"].([]any) {
		got[e.(map[string]any)["frontmatter"].(map[string]any)["name"].(string)] = true
	}
	for _, n := range []string{"skill-wiki-discovery", "skill-wiki-ingest", "skill-wiki-context", "skill-wiki-tool-preparation", "skill-wiki-experience", "skill-wiki-maintenance"} {
		if !got[n] {
			t.Errorf("bootstrap skill %s not served: %v", n, got)
		}
	}
	list, err := st.ListSkills(ctx, store.SkillFilter{Project: mcpserver.BootstrapProject})
	if err != nil || len(list) != 11 {
		t.Fatalf("expected 11 bootstrap skills, got %d (%v)", len(list), err)
	}
}
