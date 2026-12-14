package store_test

import (
	"context"
	"path/filepath"
	"testing"

	"github.com/babashunsuke/skill-wiki-mcp/internal/store"
	"github.com/babashunsuke/skill-wiki-mcp/migrations"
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
	art, _, _, err := st.GetWikiArticleBySlug(ctx, "default", "deploy-guide")
	if err != nil || art.Workspace != "default" {
		t.Fatalf("legacy wiki article not upgraded: %+v, %v", art, err)
	}
	// Legacy calls without an ACL still see everything.
	list, err := st.ListSkills(ctx, store.SkillFilter{})
	if err != nil || len(list) != 2 {
		t.Fatalf("expected both legacy skills, got %d (%v)", len(list), err)
	}
}

// TestWikiSlugPerWorkspaceMigration checks migration 006: the wiki_articles
// rebuild keeps every child row (it runs with foreign keys off), slugs become
// unique per workspace, storage paths stay unique, foreign keys are back on,
// and the graph change triggers still fire.
func TestWikiSlugPerWorkspaceMigration(t *testing.T) {
	ctx := context.Background()
	st, err := store.Open(filepath.Join(t.TempDir(), "db.sqlite"))
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	all := migrations.All()
	if err := st.Migrate(ctx, all[:5]...); err != nil {
		t.Fatal(err)
	}
	db := st.DB()
	mustExec := func(q string, args ...any) {
		t.Helper()
		if _, err := db.ExecContext(ctx, q, args...); err != nil {
			t.Fatalf("%s: %v", q, err)
		}
	}
	mustExec(`INSERT INTO workspaces (name, created_at) VALUES ('corp', CURRENT_TIMESTAMP)`)
	mustExec(`INSERT INTO skills (id, project, name, slug, active_version, created_at, updated_at) VALUES ('s1', 'alpha', 'Deploy', 'deploy', '1.0.0', CURRENT_TIMESTAMP, CURRENT_TIMESTAMP)`)
	mustExec(`INSERT INTO wiki_articles (id, workspace, slug, title, storage_path, created_at, updated_at) VALUES
		('w1', 'default', 'guide', 'Guide', 'wiki/general/guide.md', CURRENT_TIMESTAMP, CURRENT_TIMESTAMP),
		('w2', 'default', 'other', 'Other', 'wiki/general/other.md', CURRENT_TIMESTAMP, CURRENT_TIMESTAMP)`)
	mustExec(`INSERT INTO wiki_sources (wiki_id, skill_id, skill_version) VALUES ('w1', 's1', '1.0.0')`)
	mustExec(`INSERT INTO wiki_links (from_wiki_id, to_wiki_id) VALUES ('w1', 'w2')`)
	mustExec(`INSERT INTO wiki_revisions (wiki_id, revision, title, summary, status, content_sha256, source_refs_json, author, note, created_at) VALUES ('w1', 1, 'Guide', '', 'active', 'x', '[]', 'a', '', CURRENT_TIMESTAMP)`)
	mustExec(`INSERT INTO wiki_conflicts (id, wiki_id, description, status, created_at) VALUES ('c1', 'w1', 'conflict', 'open', CURRENT_TIMESTAMP)`)
	mustExec(`INSERT INTO domains (id, name, created_at, updated_at) VALUES ('ops', 'Ops', CURRENT_TIMESTAMP, CURRENT_TIMESTAMP)`)
	mustExec(`INSERT INTO wiki_domains (wiki_id, domain_id) VALUES ('w1', 'ops')`)
	count := func(q string) int {
		t.Helper()
		var n int
		if err := db.QueryRowContext(ctx, q).Scan(&n); err != nil {
			t.Fatalf("%s: %v", q, err)
		}
		return n
	}
	children := []string{`SELECT COUNT(*) FROM wiki_sources`, `SELECT COUNT(*) FROM wiki_links`, `SELECT COUNT(*) FROM wiki_revisions`, `SELECT COUNT(*) FROM wiki_conflicts`, `SELECT COUNT(*) FROM wiki_domains`}
	before := make([]int, len(children))
	for i, q := range children {
		before[i] = count(q)
	}
	for i := 0; i < 2; i++ { // the second run is a no-op
		if err := st.Migrate(ctx, all...); err != nil {
			t.Fatal(err)
		}
	}
	for i, q := range children {
		if n := count(q); n != before[i] || n == 0 {
			t.Fatalf("%s: %d rows before, %d after", q, before[i], n)
		}
	}
	if count(`PRAGMA foreign_keys`) != 1 {
		t.Fatal("foreign keys must be back on after the migration")
	}
	// Same slug in another workspace is allowed; not twice in one workspace; files never shared.
	mustExec(`INSERT INTO wiki_articles (id, workspace, slug, title, storage_path, created_at, updated_at) VALUES ('w3', 'corp', 'guide', 'Corp guide', 'workspaces/corp/wiki/general/guide.md', CURRENT_TIMESTAMP, CURRENT_TIMESTAMP)`)
	if _, err := db.ExecContext(ctx, `INSERT INTO wiki_articles (id, workspace, slug, title, storage_path, created_at, updated_at) VALUES ('w4', 'corp', 'guide', 'Dup', 'workspaces/corp/wiki/x/guide.md', CURRENT_TIMESTAMP, CURRENT_TIMESTAMP)`); err == nil {
		t.Fatal("duplicate slug in one workspace accepted")
	}
	if _, err := db.ExecContext(ctx, `INSERT INTO wiki_articles (id, workspace, slug, title, storage_path, created_at, updated_at) VALUES ('w5', 'corp', 'g2', 'Dup path', 'wiki/general/guide.md', CURRENT_TIMESTAMP, CURRENT_TIMESTAMP)`); err == nil {
		t.Fatal("shared storage path accepted")
	}
	// Foreign keys still cascade, and the graph change triggers still fire.
	mustExec(`DELETE FROM graph_sync_dirty`)
	mustExec(`DELETE FROM wiki_articles WHERE id = 'w1'`)
	if count(`SELECT COUNT(*) FROM wiki_sources`) != 0 || count(`SELECT COUNT(*) FROM wiki_revisions`) != 0 {
		t.Fatal("deleting an article must cascade to its children")
	}
	if count(`SELECT COUNT(*) FROM graph_sync_dirty WHERE workspace = 'default'`) != 1 {
		t.Fatal("wiki triggers were not recreated")
	}
	a, _, _, err := st.GetWikiArticleBySlug(ctx, "corp", "guide")
	if err != nil || a.ID != "w3" {
		t.Fatalf("lookup by workspace and slug: %+v %v", a, err)
	}
}
