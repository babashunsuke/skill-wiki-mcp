-- migrate: foreign_keys=off
-- 006: wiki slugs are unique per workspace instead of globally.
--
-- SQLite cannot drop the column-level UNIQUE on wiki_articles.slug, so the
-- table is rebuilt. This migration runs with foreign keys off (see
-- store.Migrate): dropping the old table would otherwise cascade-delete the
-- articles' sources, links, revisions, domains, and conflicts. Child tables
-- reference wiki_articles by name, so they point at the rebuilt table.
-- storage_path becomes unique too, so two articles can never share a file in
-- the Git repository.

-- Triggers whose bodies reference wiki_articles are recreated afterwards.
DROP TRIGGER IF EXISTS trg_graph_dirty_wiki_articles_insert;
DROP TRIGGER IF EXISTS trg_graph_dirty_wiki_articles_update;
DROP TRIGGER IF EXISTS trg_graph_dirty_wiki_articles_delete;
DROP TRIGGER IF EXISTS trg_graph_dirty_wiki_sources_insert;
DROP TRIGGER IF EXISTS trg_graph_dirty_wiki_sources_update;
DROP TRIGGER IF EXISTS trg_graph_dirty_wiki_sources_delete;
DROP TRIGGER IF EXISTS trg_graph_dirty_wiki_links_insert;
DROP TRIGGER IF EXISTS trg_graph_dirty_wiki_links_update;
DROP TRIGGER IF EXISTS trg_graph_dirty_wiki_links_delete;

CREATE TABLE wiki_articles_new (
    id TEXT PRIMARY KEY,
    slug TEXT NOT NULL,
    title TEXT NOT NULL,
    category TEXT NOT NULL DEFAULT 'general',
    status TEXT NOT NULL DEFAULT 'active',
    storage_path TEXT NOT NULL UNIQUE,
    summary TEXT NOT NULL DEFAULT '',
    revision INTEGER NOT NULL DEFAULT 1,
    created_at DATETIME NOT NULL,
    updated_at DATETIME NOT NULL,
    workspace TEXT NOT NULL DEFAULT 'default',
    UNIQUE(workspace, slug)
);
INSERT INTO wiki_articles_new (id, slug, title, category, status, storage_path, summary, revision, created_at, updated_at, workspace)
    SELECT id, slug, title, category, status, storage_path, summary, revision, created_at, updated_at, workspace FROM wiki_articles;
DROP TABLE wiki_articles;
ALTER TABLE wiki_articles_new RENAME TO wiki_articles;
CREATE INDEX IF NOT EXISTS idx_wiki_workspace ON wiki_articles(workspace);
CREATE INDEX IF NOT EXISTS idx_wiki_slug ON wiki_articles(slug);

CREATE TRIGGER IF NOT EXISTS trg_graph_dirty_wiki_articles_insert AFTER INSERT ON wiki_articles
BEGIN
    INSERT OR IGNORE INTO graph_sync_dirty (workspace, gen) SELECT NEW.workspace, 0 WHERE NEW.workspace IS NOT NULL;
    UPDATE graph_sync_dirty SET gen = gen + 1 WHERE workspace = NEW.workspace;
END;

CREATE TRIGGER IF NOT EXISTS trg_graph_dirty_wiki_articles_update AFTER UPDATE ON wiki_articles
BEGIN
    INSERT OR IGNORE INTO graph_sync_dirty (workspace, gen) SELECT NEW.workspace, 0 WHERE NEW.workspace IS NOT NULL;
    UPDATE graph_sync_dirty SET gen = gen + 1 WHERE workspace = NEW.workspace;
    INSERT OR IGNORE INTO graph_sync_dirty (workspace, gen) SELECT OLD.workspace, 0 WHERE OLD.workspace IS NOT NULL;
    UPDATE graph_sync_dirty SET gen = gen + 1 WHERE workspace = OLD.workspace;
END;

CREATE TRIGGER IF NOT EXISTS trg_graph_dirty_wiki_articles_delete AFTER DELETE ON wiki_articles
BEGIN
    INSERT OR IGNORE INTO graph_sync_dirty (workspace, gen) SELECT OLD.workspace, 0 WHERE OLD.workspace IS NOT NULL;
    UPDATE graph_sync_dirty SET gen = gen + 1 WHERE workspace = OLD.workspace;
END;

CREATE TRIGGER IF NOT EXISTS trg_graph_dirty_wiki_sources_insert AFTER INSERT ON wiki_sources
BEGIN
    INSERT OR IGNORE INTO graph_sync_dirty (workspace, gen) SELECT (SELECT workspace FROM wiki_articles WHERE id = NEW.wiki_id), 0 WHERE (SELECT workspace FROM wiki_articles WHERE id = NEW.wiki_id) IS NOT NULL;
    UPDATE graph_sync_dirty SET gen = gen + 1 WHERE workspace = (SELECT workspace FROM wiki_articles WHERE id = NEW.wiki_id);
END;

CREATE TRIGGER IF NOT EXISTS trg_graph_dirty_wiki_sources_update AFTER UPDATE ON wiki_sources
BEGIN
    INSERT OR IGNORE INTO graph_sync_dirty (workspace, gen) SELECT (SELECT workspace FROM wiki_articles WHERE id = NEW.wiki_id), 0 WHERE (SELECT workspace FROM wiki_articles WHERE id = NEW.wiki_id) IS NOT NULL;
    UPDATE graph_sync_dirty SET gen = gen + 1 WHERE workspace = (SELECT workspace FROM wiki_articles WHERE id = NEW.wiki_id);
    INSERT OR IGNORE INTO graph_sync_dirty (workspace, gen) SELECT (SELECT workspace FROM wiki_articles WHERE id = OLD.wiki_id), 0 WHERE (SELECT workspace FROM wiki_articles WHERE id = OLD.wiki_id) IS NOT NULL;
    UPDATE graph_sync_dirty SET gen = gen + 1 WHERE workspace = (SELECT workspace FROM wiki_articles WHERE id = OLD.wiki_id);
END;

CREATE TRIGGER IF NOT EXISTS trg_graph_dirty_wiki_sources_delete AFTER DELETE ON wiki_sources
BEGIN
    INSERT OR IGNORE INTO graph_sync_dirty (workspace, gen) SELECT (SELECT workspace FROM wiki_articles WHERE id = OLD.wiki_id), 0 WHERE (SELECT workspace FROM wiki_articles WHERE id = OLD.wiki_id) IS NOT NULL;
    UPDATE graph_sync_dirty SET gen = gen + 1 WHERE workspace = (SELECT workspace FROM wiki_articles WHERE id = OLD.wiki_id);
END;

CREATE TRIGGER IF NOT EXISTS trg_graph_dirty_wiki_links_insert AFTER INSERT ON wiki_links
BEGIN
    INSERT OR IGNORE INTO graph_sync_dirty (workspace, gen) SELECT (SELECT workspace FROM wiki_articles WHERE id = NEW.from_wiki_id), 0 WHERE (SELECT workspace FROM wiki_articles WHERE id = NEW.from_wiki_id) IS NOT NULL;
    UPDATE graph_sync_dirty SET gen = gen + 1 WHERE workspace = (SELECT workspace FROM wiki_articles WHERE id = NEW.from_wiki_id);
END;

CREATE TRIGGER IF NOT EXISTS trg_graph_dirty_wiki_links_update AFTER UPDATE ON wiki_links
BEGIN
    INSERT OR IGNORE INTO graph_sync_dirty (workspace, gen) SELECT (SELECT workspace FROM wiki_articles WHERE id = NEW.from_wiki_id), 0 WHERE (SELECT workspace FROM wiki_articles WHERE id = NEW.from_wiki_id) IS NOT NULL;
    UPDATE graph_sync_dirty SET gen = gen + 1 WHERE workspace = (SELECT workspace FROM wiki_articles WHERE id = NEW.from_wiki_id);
    INSERT OR IGNORE INTO graph_sync_dirty (workspace, gen) SELECT (SELECT workspace FROM wiki_articles WHERE id = OLD.from_wiki_id), 0 WHERE (SELECT workspace FROM wiki_articles WHERE id = OLD.from_wiki_id) IS NOT NULL;
    UPDATE graph_sync_dirty SET gen = gen + 1 WHERE workspace = (SELECT workspace FROM wiki_articles WHERE id = OLD.from_wiki_id);
END;

CREATE TRIGGER IF NOT EXISTS trg_graph_dirty_wiki_links_delete AFTER DELETE ON wiki_links
BEGIN
    INSERT OR IGNORE INTO graph_sync_dirty (workspace, gen) SELECT (SELECT workspace FROM wiki_articles WHERE id = OLD.from_wiki_id), 0 WHERE (SELECT workspace FROM wiki_articles WHERE id = OLD.from_wiki_id) IS NOT NULL;
    UPDATE graph_sync_dirty SET gen = gen + 1 WHERE workspace = (SELECT workspace FROM wiki_articles WHERE id = OLD.from_wiki_id);
END;
