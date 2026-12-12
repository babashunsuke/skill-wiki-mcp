package store_test

import (
	"context"
	"path/filepath"
	"testing"

	"github.com/syun/skill-wiki-mcp/internal/store"
	"github.com/syun/skill-wiki-mcp/migrations"
)

// TestMigrationUpgradesExistingDatabase checks that a v0.5 database (migrations
// 001 and 002 only) keeps its data and gains the knowledge model.
func TestMigrationUpgradesExistingDatabase(t *testing.T) {
	ctx := context.Background()
	path := filepath.Join(t.TempDir(), "db.sqlite")
	st, err := store.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	all := migrations.All()
	if err := st.Migrate(ctx, all[:2]...); err != nil {
		t.Fatal(err)
	}
	db := st.DB()
	mustExec := func(q string, args ...any) {
		t.Helper()
		if _, err := db.ExecContext(ctx, q, args...); err != nil {
			t.Fatalf("%s: %v", q, err)
		}
	}
	mustExec(`INSERT INTO skills (id, project, name, slug, category, publish_status, active_version, created_at, updated_at)
		VALUES ('s1', 'alpha', 'Deploy', 'deploy', 'devops', 'published', '1.0.0', CURRENT_TIMESTAMP, CURRENT_TIMESTAMP),
		       ('s2', 'beta', 'Notes', 'notes', 'general', 'private', '2.0.0', CURRENT_TIMESTAMP, CURRENT_TIMESTAMP)`)
	mustExec(`INSERT INTO wiki_articles (id, slug, title, storage_path, created_at, updated_at)
		VALUES ('w1', 'deploy-guide', 'Deploy guide', 'wiki/devops/deploy-guide.md', CURRENT_TIMESTAMP, CURRENT_TIMESTAMP)`)

	// Upgrade; running it again must be a no-op.
	for i := 0; i < 2; i++ {
		if err := st.Migrate(ctx, all...); err != nil {
			t.Fatal(err)
		}
	}

	sk, err := st.GetSkillByID(ctx, "s1")
	if err != nil {
		t.Fatal(err)
	}
	if sk.Workspace != "default" || sk.SkillType != store.TypeKnowledge || sk.PublishedVersion != "1.0.0" {
		t.Fatalf("legacy skill not upgraded: %+v", sk)
	}
	ws, err := st.ProjectWorkspace(ctx, "beta")
	if err != nil || ws != "default" {
		t.Fatalf("legacy project must be in default workspace: %q, %v", ws, err)
	}
	doms, err := st.SkillDomainsMap(ctx, []string{"s1"})
	if err != nil || len(doms["s1"]) != 1 || doms["s1"][0] != "devops" {
		t.Fatalf("legacy category must become a domain: %v, %v", doms, err)
	}
	art, _, _, err := st.GetWikiArticleBySlug(ctx, "deploy-guide")
	if err != nil || art.Workspace != "default" {
		t.Fatalf("legacy wiki article not upgraded: %+v, %v", art, err)
	}
	// Legacy calls without an ACL still see everything.
	list, err := st.ListSkills(ctx, store.SkillFilter{})
	if err != nil || len(list) != 2 {
		t.Fatalf("expected both legacy skills, got %d (%v)", len(list), err)
	}
}
