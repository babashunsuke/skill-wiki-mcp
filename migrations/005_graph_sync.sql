-- 005: mark workspaces whose source records changed, so the system graph
-- (skills, relations, tool bindings, wiki, experiences mirrored into
-- graph_entities / graph_facts) is rebuilt before the next graph read instead
-- of waiting for the periodic sync. Triggers cover every write path (MCP
-- tools, Web UI, CLI push). gen counts changes; a sync clears the mark only if
-- no change arrived while it ran.
CREATE TABLE IF NOT EXISTS graph_sync_dirty (
    workspace TEXT PRIMARY KEY,
    gen INTEGER NOT NULL DEFAULT 0
);

CREATE TRIGGER IF NOT EXISTS trg_graph_dirty_projects_insert AFTER INSERT ON projects
BEGIN
    INSERT OR IGNORE INTO graph_sync_dirty (workspace, gen) SELECT NEW.workspace, 0 WHERE NEW.workspace IS NOT NULL;
    UPDATE graph_sync_dirty SET gen = gen + 1 WHERE workspace = NEW.workspace;
END;

CREATE TRIGGER IF NOT EXISTS trg_graph_dirty_projects_update AFTER UPDATE ON projects
BEGIN
    INSERT OR IGNORE INTO graph_sync_dirty (workspace, gen) SELECT NEW.workspace, 0 WHERE NEW.workspace IS NOT NULL;
    UPDATE graph_sync_dirty SET gen = gen + 1 WHERE workspace = NEW.workspace;
    INSERT OR IGNORE INTO graph_sync_dirty (workspace, gen) SELECT OLD.workspace, 0 WHERE OLD.workspace IS NOT NULL;
    UPDATE graph_sync_dirty SET gen = gen + 1 WHERE workspace = OLD.workspace;
END;

CREATE TRIGGER IF NOT EXISTS trg_graph_dirty_projects_delete AFTER DELETE ON projects
BEGIN
    INSERT OR IGNORE INTO graph_sync_dirty (workspace, gen) SELECT OLD.workspace, 0 WHERE OLD.workspace IS NOT NULL;
    UPDATE graph_sync_dirty SET gen = gen + 1 WHERE workspace = OLD.workspace;
END;

CREATE TRIGGER IF NOT EXISTS trg_graph_dirty_skills_insert AFTER INSERT ON skills
BEGIN
    INSERT OR IGNORE INTO graph_sync_dirty (workspace, gen) SELECT NEW.workspace, 0 WHERE NEW.workspace IS NOT NULL;
    UPDATE graph_sync_dirty SET gen = gen + 1 WHERE workspace = NEW.workspace;
END;

CREATE TRIGGER IF NOT EXISTS trg_graph_dirty_skills_update AFTER UPDATE ON skills
BEGIN
    INSERT OR IGNORE INTO graph_sync_dirty (workspace, gen) SELECT NEW.workspace, 0 WHERE NEW.workspace IS NOT NULL;
    UPDATE graph_sync_dirty SET gen = gen + 1 WHERE workspace = NEW.workspace;
    INSERT OR IGNORE INTO graph_sync_dirty (workspace, gen) SELECT OLD.workspace, 0 WHERE OLD.workspace IS NOT NULL;
    UPDATE graph_sync_dirty SET gen = gen + 1 WHERE workspace = OLD.workspace;
END;

CREATE TRIGGER IF NOT EXISTS trg_graph_dirty_skills_delete AFTER DELETE ON skills
BEGIN
    INSERT OR IGNORE INTO graph_sync_dirty (workspace, gen) SELECT OLD.workspace, 0 WHERE OLD.workspace IS NOT NULL;
    UPDATE graph_sync_dirty SET gen = gen + 1 WHERE workspace = OLD.workspace;
END;

CREATE TRIGGER IF NOT EXISTS trg_graph_dirty_skill_relations_insert AFTER INSERT ON skill_relations
BEGIN
    INSERT OR IGNORE INTO graph_sync_dirty (workspace, gen) SELECT (SELECT workspace FROM skills WHERE id = NEW.skill_id), 0 WHERE (SELECT workspace FROM skills WHERE id = NEW.skill_id) IS NOT NULL;
    UPDATE graph_sync_dirty SET gen = gen + 1 WHERE workspace = (SELECT workspace FROM skills WHERE id = NEW.skill_id);
END;

CREATE TRIGGER IF NOT EXISTS trg_graph_dirty_skill_relations_update AFTER UPDATE ON skill_relations
BEGIN
    INSERT OR IGNORE INTO graph_sync_dirty (workspace, gen) SELECT (SELECT workspace FROM skills WHERE id = NEW.skill_id), 0 WHERE (SELECT workspace FROM skills WHERE id = NEW.skill_id) IS NOT NULL;
    UPDATE graph_sync_dirty SET gen = gen + 1 WHERE workspace = (SELECT workspace FROM skills WHERE id = NEW.skill_id);
    INSERT OR IGNORE INTO graph_sync_dirty (workspace, gen) SELECT (SELECT workspace FROM skills WHERE id = OLD.skill_id), 0 WHERE (SELECT workspace FROM skills WHERE id = OLD.skill_id) IS NOT NULL;
    UPDATE graph_sync_dirty SET gen = gen + 1 WHERE workspace = (SELECT workspace FROM skills WHERE id = OLD.skill_id);
END;

CREATE TRIGGER IF NOT EXISTS trg_graph_dirty_skill_relations_delete AFTER DELETE ON skill_relations
BEGIN
    INSERT OR IGNORE INTO graph_sync_dirty (workspace, gen) SELECT (SELECT workspace FROM skills WHERE id = OLD.skill_id), 0 WHERE (SELECT workspace FROM skills WHERE id = OLD.skill_id) IS NOT NULL;
    UPDATE graph_sync_dirty SET gen = gen + 1 WHERE workspace = (SELECT workspace FROM skills WHERE id = OLD.skill_id);
END;

CREATE TRIGGER IF NOT EXISTS trg_graph_dirty_tool_bindings_insert AFTER INSERT ON tool_bindings
BEGIN
    INSERT OR IGNORE INTO graph_sync_dirty (workspace, gen) SELECT (SELECT workspace FROM skills WHERE id = NEW.skill_id), 0 WHERE (SELECT workspace FROM skills WHERE id = NEW.skill_id) IS NOT NULL;
    UPDATE graph_sync_dirty SET gen = gen + 1 WHERE workspace = (SELECT workspace FROM skills WHERE id = NEW.skill_id);
END;

CREATE TRIGGER IF NOT EXISTS trg_graph_dirty_tool_bindings_update AFTER UPDATE ON tool_bindings
BEGIN
    INSERT OR IGNORE INTO graph_sync_dirty (workspace, gen) SELECT (SELECT workspace FROM skills WHERE id = NEW.skill_id), 0 WHERE (SELECT workspace FROM skills WHERE id = NEW.skill_id) IS NOT NULL;
    UPDATE graph_sync_dirty SET gen = gen + 1 WHERE workspace = (SELECT workspace FROM skills WHERE id = NEW.skill_id);
    INSERT OR IGNORE INTO graph_sync_dirty (workspace, gen) SELECT (SELECT workspace FROM skills WHERE id = OLD.skill_id), 0 WHERE (SELECT workspace FROM skills WHERE id = OLD.skill_id) IS NOT NULL;
    UPDATE graph_sync_dirty SET gen = gen + 1 WHERE workspace = (SELECT workspace FROM skills WHERE id = OLD.skill_id);
END;

CREATE TRIGGER IF NOT EXISTS trg_graph_dirty_tool_bindings_delete AFTER DELETE ON tool_bindings
BEGIN
    INSERT OR IGNORE INTO graph_sync_dirty (workspace, gen) SELECT (SELECT workspace FROM skills WHERE id = OLD.skill_id), 0 WHERE (SELECT workspace FROM skills WHERE id = OLD.skill_id) IS NOT NULL;
    UPDATE graph_sync_dirty SET gen = gen + 1 WHERE workspace = (SELECT workspace FROM skills WHERE id = OLD.skill_id);
END;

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

CREATE TRIGGER IF NOT EXISTS trg_graph_dirty_experiences_insert AFTER INSERT ON experiences
BEGIN
    INSERT OR IGNORE INTO graph_sync_dirty (workspace, gen) SELECT NEW.workspace, 0 WHERE NEW.workspace IS NOT NULL;
    UPDATE graph_sync_dirty SET gen = gen + 1 WHERE workspace = NEW.workspace;
END;

CREATE TRIGGER IF NOT EXISTS trg_graph_dirty_experiences_update AFTER UPDATE ON experiences
BEGIN
    INSERT OR IGNORE INTO graph_sync_dirty (workspace, gen) SELECT NEW.workspace, 0 WHERE NEW.workspace IS NOT NULL;
    UPDATE graph_sync_dirty SET gen = gen + 1 WHERE workspace = NEW.workspace;
    INSERT OR IGNORE INTO graph_sync_dirty (workspace, gen) SELECT OLD.workspace, 0 WHERE OLD.workspace IS NOT NULL;
    UPDATE graph_sync_dirty SET gen = gen + 1 WHERE workspace = OLD.workspace;
END;

CREATE TRIGGER IF NOT EXISTS trg_graph_dirty_experiences_delete AFTER DELETE ON experiences
BEGIN
    INSERT OR IGNORE INTO graph_sync_dirty (workspace, gen) SELECT OLD.workspace, 0 WHERE OLD.workspace IS NOT NULL;
    UPDATE graph_sync_dirty SET gen = gen + 1 WHERE workspace = OLD.workspace;
END;
