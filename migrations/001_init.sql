-- Initial schema for skill-wiki-mcp (Phase 1 + foundation for Phase 2-4)

CREATE TABLE IF NOT EXISTS schema_migrations (
    version INTEGER PRIMARY KEY,
    applied_at DATETIME NOT NULL DEFAULT CURRENT_TIMESTAMP
);

CREATE TABLE IF NOT EXISTS skills (
    id TEXT PRIMARY KEY,
    project TEXT NOT NULL,
    name TEXT NOT NULL,
    slug TEXT NOT NULL,
    category TEXT NOT NULL DEFAULT 'general',
    description TEXT NOT NULL DEFAULT '',
    source_agent TEXT NOT NULL DEFAULT '',
    source_path TEXT NOT NULL DEFAULT '',
    origin_type TEXT NOT NULL DEFAULT 'raw',
    publish_status TEXT NOT NULL DEFAULT 'private',
    active_version TEXT NOT NULL,
    revision INTEGER NOT NULL DEFAULT 1,
    created_at DATETIME NOT NULL,
    updated_at DATETIME NOT NULL,
    UNIQUE(project, slug)
);

CREATE INDEX IF NOT EXISTS idx_skills_project ON skills(project);
CREATE INDEX IF NOT EXISTS idx_skills_category ON skills(category);
CREATE INDEX IF NOT EXISTS idx_skills_publish_status ON skills(publish_status);

CREATE TABLE IF NOT EXISTS skill_versions (
    id TEXT PRIMARY KEY,
    skill_id TEXT NOT NULL REFERENCES skills(id) ON DELETE CASCADE,
    version TEXT NOT NULL,
    sha256 TEXT NOT NULL,
    storage_path TEXT NOT NULL,
    skill_md_content TEXT NOT NULL,
    required_tools_json TEXT NOT NULL DEFAULT '[]',
    dependencies_json TEXT NOT NULL DEFAULT '[]',
    tags_json TEXT NOT NULL DEFAULT '[]',
    changelog TEXT NOT NULL DEFAULT '',
    created_by TEXT NOT NULL DEFAULT '',
    created_at DATETIME NOT NULL,
    UNIQUE(skill_id, version)
);

CREATE INDEX IF NOT EXISTS idx_skill_versions_skill_id ON skill_versions(skill_id);

CREATE TABLE IF NOT EXISTS skill_files (
    id TEXT PRIMARY KEY,
    skill_version_id TEXT NOT NULL REFERENCES skill_versions(id) ON DELETE CASCADE,
    rel_path TEXT NOT NULL,
    sha256 TEXT NOT NULL,
    size_bytes INTEGER NOT NULL,
    mime_type TEXT NOT NULL DEFAULT 'text/plain',
    UNIQUE(skill_version_id, rel_path)
);

CREATE TABLE IF NOT EXISTS wiki_articles (
    id TEXT PRIMARY KEY,
    slug TEXT NOT NULL UNIQUE,
    title TEXT NOT NULL,
    category TEXT NOT NULL DEFAULT 'general',
    status TEXT NOT NULL DEFAULT 'active',
    storage_path TEXT NOT NULL,
    summary TEXT NOT NULL DEFAULT '',
    revision INTEGER NOT NULL DEFAULT 1,
    created_at DATETIME NOT NULL,
    updated_at DATETIME NOT NULL
);

CREATE TABLE IF NOT EXISTS wiki_sources (
    wiki_id TEXT NOT NULL REFERENCES wiki_articles(id) ON DELETE CASCADE,
    skill_id TEXT NOT NULL REFERENCES skills(id) ON DELETE CASCADE,
    skill_version TEXT NOT NULL,
    note TEXT NOT NULL DEFAULT '',
    PRIMARY KEY(wiki_id, skill_id, skill_version)
);

CREATE TABLE IF NOT EXISTS wiki_links (
    from_wiki_id TEXT NOT NULL REFERENCES wiki_articles(id) ON DELETE CASCADE,
    to_wiki_id TEXT NOT NULL REFERENCES wiki_articles(id) ON DELETE CASCADE,
    link_type TEXT NOT NULL DEFAULT 'related',
    PRIMARY KEY(from_wiki_id, to_wiki_id)
);

CREATE TABLE IF NOT EXISTS wiki_conflicts (
    id TEXT PRIMARY KEY,
    wiki_id TEXT NOT NULL REFERENCES wiki_articles(id) ON DELETE CASCADE,
    description TEXT NOT NULL,
    conflicting_skill_ids_json TEXT NOT NULL DEFAULT '[]',
    status TEXT NOT NULL DEFAULT 'open',
    created_at DATETIME NOT NULL,
    resolved_at DATETIME
);

CREATE TABLE IF NOT EXISTS ingest_sessions (
    id TEXT PRIMARY KEY,
    agent_name TEXT NOT NULL,
    skill_ids_json TEXT NOT NULL DEFAULT '[]',
    staging_dir TEXT NOT NULL,
    status TEXT NOT NULL DEFAULT 'active',
    created_at DATETIME NOT NULL,
    expires_at DATETIME NOT NULL
);

CREATE TABLE IF NOT EXISTS audit_logs (
    id INTEGER PRIMARY KEY AUTOINCREMENT,
    timestamp DATETIME NOT NULL DEFAULT CURRENT_TIMESTAMP,
    token_id TEXT NOT NULL,
    role TEXT NOT NULL,
    action TEXT NOT NULL,
    target_type TEXT NOT NULL DEFAULT '',
    target_id TEXT NOT NULL DEFAULT '',
    status TEXT NOT NULL,
    detail_json TEXT NOT NULL DEFAULT '{}'
);

CREATE VIRTUAL TABLE IF NOT EXISTS skills_fts USING fts5(
    skill_id UNINDEXED,
    project,
    name,
    description,
    category,
    tags,
    required_tools,
    skill_md_content,
    tokenize = 'trigram'
);

CREATE VIRTUAL TABLE IF NOT EXISTS wiki_fts USING fts5(
    wiki_id UNINDEXED,
    slug,
    title,
    category,
    summary,
    content,
    tokenize = 'trigram'
);
