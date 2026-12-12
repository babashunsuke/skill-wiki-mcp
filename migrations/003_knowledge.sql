-- Migration 003: workspaces, knowledge domains, skill types and metadata,
-- policies, MCP tool prerequisites, contexts, experiences, wiki revisions.
-- Additive only: existing rows are moved into the 'default' workspace.

CREATE TABLE IF NOT EXISTS workspaces (
    name TEXT PRIMARY KEY,
    description TEXT NOT NULL DEFAULT '',
    -- 1: only tokens marked trusted_environment may access (e.g. corporate data).
    require_trusted_agent INTEGER NOT NULL DEFAULT 0,
    created_at DATETIME NOT NULL DEFAULT CURRENT_TIMESTAMP,
    updated_at DATETIME NOT NULL DEFAULT CURRENT_TIMESTAMP
);
INSERT OR IGNORE INTO workspaces (name, description) VALUES ('default', 'Default workspace (pre-workspace data)');

-- A project belongs to exactly one workspace, so skill:// URIs keyed by project stay valid.
CREATE TABLE IF NOT EXISTS projects (
    name TEXT PRIMARY KEY,
    workspace TEXT NOT NULL REFERENCES workspaces(name),
    description TEXT NOT NULL DEFAULT '',
    created_at DATETIME NOT NULL DEFAULT CURRENT_TIMESTAMP
);
CREATE INDEX IF NOT EXISTS idx_projects_workspace ON projects(workspace);
INSERT OR IGNORE INTO projects (name, workspace) SELECT DISTINCT project, 'default' FROM skills;

ALTER TABLE skills ADD COLUMN workspace TEXT NOT NULL DEFAULT 'default';
ALTER TABLE skills ADD COLUMN skill_type TEXT NOT NULL DEFAULT 'knowledge';
ALTER TABLE skills ADD COLUMN priority INTEGER NOT NULL DEFAULT 0;
ALTER TABLE skills ADD COLUMN required INTEGER NOT NULL DEFAULT 0;
ALTER TABLE skills ADD COLUMN applies_to_json TEXT NOT NULL DEFAULT '{}';
ALTER TABLE skills ADD COLUMN required_env_json TEXT NOT NULL DEFAULT '[]';
ALTER TABLE skills ADD COLUMN effective_at DATETIME;
ALTER TABLE skills ADD COLUMN expires_at DATETIME;
ALTER TABLE skills ADD COLUMN approval_status TEXT NOT NULL DEFAULT 'none';
ALTER TABLE skills ADD COLUMN approved_by TEXT NOT NULL DEFAULT '';
ALTER TABLE skills ADD COLUMN approved_at DATETIME;
-- The version served to standard clients; updates do not change it until re-published.
ALTER TABLE skills ADD COLUMN published_version TEXT NOT NULL DEFAULT '';
UPDATE skills SET published_version = active_version WHERE publish_status = 'published';
CREATE INDEX IF NOT EXISTS idx_skills_workspace ON skills(workspace);
CREATE INDEX IF NOT EXISTS idx_skills_type ON skills(skill_type);

-- Knowledge domains: classification only, never access control.
CREATE TABLE IF NOT EXISTS domains (
    id TEXT PRIMARY KEY,               -- slug, e.g. 'embedded-linux'
    name TEXT NOT NULL,
    parent_id TEXT REFERENCES domains(id) ON DELETE SET NULL,
    description TEXT NOT NULL DEFAULT '',
    created_at DATETIME NOT NULL DEFAULT CURRENT_TIMESTAMP,
    updated_at DATETIME NOT NULL DEFAULT CURRENT_TIMESTAMP
);
CREATE INDEX IF NOT EXISTS idx_domains_parent ON domains(parent_id);

CREATE TABLE IF NOT EXISTS domain_aliases (
    alias TEXT PRIMARY KEY,
    domain_id TEXT NOT NULL REFERENCES domains(id) ON DELETE CASCADE
);

CREATE TABLE IF NOT EXISTS domain_relations (
    from_domain TEXT NOT NULL REFERENCES domains(id) ON DELETE CASCADE,
    to_domain TEXT NOT NULL REFERENCES domains(id) ON DELETE CASCADE,
    relation TEXT NOT NULL DEFAULT 'related',
    PRIMARY KEY (from_domain, to_domain)
);

CREATE TABLE IF NOT EXISTS skill_domains (
    skill_id TEXT NOT NULL REFERENCES skills(id) ON DELETE CASCADE,
    domain_id TEXT NOT NULL REFERENCES domains(id) ON DELETE CASCADE,
    PRIMARY KEY (skill_id, domain_id)
);
CREATE INDEX IF NOT EXISTS idx_skill_domains_domain ON skill_domains(domain_id);

-- Seed domains from existing categories so nothing loses its classification.
INSERT OR IGNORE INTO domains (id, name) SELECT DISTINCT category, category FROM skills WHERE category != '';
INSERT OR IGNORE INTO skill_domains (skill_id, domain_id) SELECT id, category FROM skills WHERE category != '';

-- An ingest session works inside one workspace and belongs to the token that began it.
ALTER TABLE ingest_sessions ADD COLUMN workspace TEXT NOT NULL DEFAULT 'default';
ALTER TABLE ingest_sessions ADD COLUMN token_id TEXT NOT NULL DEFAULT '';

ALTER TABLE wiki_articles ADD COLUMN workspace TEXT NOT NULL DEFAULT 'default';
CREATE INDEX IF NOT EXISTS idx_wiki_workspace ON wiki_articles(workspace);

CREATE TABLE IF NOT EXISTS wiki_domains (
    wiki_id TEXT NOT NULL REFERENCES wiki_articles(id) ON DELETE CASCADE,
    domain_id TEXT NOT NULL REFERENCES domains(id) ON DELETE CASCADE,
    PRIMARY KEY (wiki_id, domain_id)
);

CREATE TABLE IF NOT EXISTS wiki_revisions (
    wiki_id TEXT NOT NULL REFERENCES wiki_articles(id) ON DELETE CASCADE,
    revision INTEGER NOT NULL,
    title TEXT NOT NULL,
    summary TEXT NOT NULL DEFAULT '',
    status TEXT NOT NULL,
    content_sha256 TEXT NOT NULL,
    source_refs_json TEXT NOT NULL DEFAULT '[]',
    author TEXT NOT NULL DEFAULT '',
    note TEXT NOT NULL DEFAULT '',
    created_at DATETIME NOT NULL,
    PRIMARY KEY (wiki_id, revision)
);

-- depends_on | related | conflicts_with | supersedes
CREATE TABLE IF NOT EXISTS skill_relations (
    skill_id TEXT NOT NULL REFERENCES skills(id) ON DELETE CASCADE,
    target_skill_id TEXT NOT NULL REFERENCES skills(id) ON DELETE CASCADE,
    relation TEXT NOT NULL,
    note TEXT NOT NULL DEFAULT '',
    PRIMARY KEY (skill_id, target_skill_id, relation)
);
CREATE INDEX IF NOT EXISTS idx_skill_relations_target ON skill_relations(target_skill_id);

-- Service-specific metadata (not part of the MCP spec): which skills to read
-- before an agent uses a given MCP server/tool.
CREATE TABLE IF NOT EXISTS tool_bindings (
    id TEXT PRIMARY KEY,
    skill_id TEXT NOT NULL REFERENCES skills(id) ON DELETE CASCADE,
    server TEXT NOT NULL,              -- MCP server id, '*' or 'prefix*'
    tool TEXT NOT NULL DEFAULT '*',    -- tool name, '*' or 'prefix*'
    operation TEXT NOT NULL DEFAULT '*' -- read | write | delete | *
);
CREATE INDEX IF NOT EXISTS idx_tool_bindings_skill ON tool_bindings(skill_id);

-- Per-request/session working context. Never global server state.
CREATE TABLE IF NOT EXISTS contexts (
    id TEXT PRIMARY KEY,
    token_id TEXT NOT NULL,
    agent TEXT NOT NULL DEFAULT '',
    workspace TEXT NOT NULL,
    project TEXT NOT NULL DEFAULT '',
    task TEXT NOT NULL DEFAULT '',
    domains_json TEXT NOT NULL DEFAULT '[]',
    created_at DATETIME NOT NULL,
    updated_at DATETIME NOT NULL,
    expires_at DATETIME NOT NULL
);

-- Distinguishes "skill retrieved" from "preparation actually completed".
CREATE TABLE IF NOT EXISTS prerequisite_acks (
    context_id TEXT NOT NULL REFERENCES contexts(id) ON DELETE CASCADE,
    skill_id TEXT NOT NULL REFERENCES skills(id) ON DELETE CASCADE,
    skill_version TEXT NOT NULL,
    status TEXT NOT NULL,              -- retrieved | completed
    evidence TEXT NOT NULL DEFAULT '',
    token_id TEXT NOT NULL,
    updated_at DATETIME NOT NULL,
    PRIMARY KEY (context_id, skill_id)
);

CREATE TABLE IF NOT EXISTS experiences (
    id TEXT PRIMARY KEY,
    workspace TEXT NOT NULL,
    project TEXT NOT NULL DEFAULT '',
    agent TEXT NOT NULL DEFAULT '',
    kind TEXT NOT NULL,                -- success | failure | fix | test-result | config | parameter | hardware-note | version-issue | tool-usage
    title TEXT NOT NULL,
    summary TEXT NOT NULL DEFAULT '',
    content TEXT NOT NULL,
    environment_json TEXT NOT NULL DEFAULT '{}',
    evidence TEXT NOT NULL DEFAULT '',
    domains_json TEXT NOT NULL DEFAULT '[]',
    tags_json TEXT NOT NULL DEFAULT '[]',
    related_skill_ids_json TEXT NOT NULL DEFAULT '[]',
    related_wiki_slugs_json TEXT NOT NULL DEFAULT '[]',
    status TEXT NOT NULL DEFAULT 'unverified', -- unverified | verified | rejected | incorporated
    created_by TEXT NOT NULL DEFAULT '',
    reviewed_by TEXT NOT NULL DEFAULT '',
    review_note TEXT NOT NULL DEFAULT '',
    created_at DATETIME NOT NULL,
    updated_at DATETIME NOT NULL
);
CREATE INDEX IF NOT EXISTS idx_experiences_workspace ON experiences(workspace, status);

CREATE VIRTUAL TABLE IF NOT EXISTS experiences_fts USING fts5(
    experience_id UNINDEXED,
    title,
    summary,
    content,
    tags,
    tokenize = 'trigram'
);
