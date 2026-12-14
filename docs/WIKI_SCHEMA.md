# WIKI_SCHEMA

The structure and rules of LLM Wiki articles. The rules for agents are also written in `SCHEMA.md` at the repository root (returned by `ingest_begin`). `SCHEMA.md` is created only on first startup, so an existing environment may have an older version of it.

## Storage layout

```text
repo/
├── SCHEMA.md            rules for agents
├── index.md             index of all articles (every workspace; agents get it filtered by permission)
├── changelog.md         change history (same as above)
├── raw/skills/{project}/{slug}/v{version}/   sources (never modified)
├── published/skills/{project}/{slug}/        published Skills
├── wiki/{category}/{slug}.md                 wiki articles (default workspace)
└── workspaces/{workspace}/wiki/{category}/{slug}.md   wiki articles (other workspaces)
```

A slug is unique per workspace (different workspaces can use the same slug). Older articles in non-default workspaces stay at `wiki/{category}/{slug}.md` until their category changes.

## Article frontmatter

```yaml
---
wiki_id: "…"
slug: "camera-build"
title: "Camera image build"
workspace: "corporate"
category: "workflows"
domains:
  - "yocto"
status: "active"            # active | conflict_review | archived
revision: 3
updated_at: "2026-12-12T00:00:00Z"
sources:
  - skill_id: "…"
    version: "1.0.0"
    raw_ref: "raw/skills/camera/yocto-gstreamer-build/v1.0.0"
---
```

## Rules

1. **Sources are required.** Every article has `source_refs` (skill_id and skill_version). Sources are **limited to Skills in the same workspace**.
2. **Do not copy the sources.** Organize the knowledge, procedures, constraints, dependencies and caveats shared by several Skills.
3. **Do not overwrite contradictions.** Report disagreements between Skills in `conflicts_detected` of `ingest_commit`. The article becomes `conflict_review` and is resolved under Conflicts in the Web UI.
4. **Links:** `[[slug]]` or `[Title](wiki://slug)`. Links can point only to articles in the same workspace.
5. **Classification:** An article can belong to several domains (`domains`). `category` is the existing field used for the storage path and the index headings.
6. **Updates:** Optimistic locking with `expected_revision`. When two updates race, the later one fails.
7. **History:** Every create, update and merge records the author, note, sources and SHA-256 of the content in `wiki_revisions` (`wiki_history`).

## Ingestion flow

```text
ingest_begin(skill_ids: same workspace)   → ingest_id, SCHEMA.md
ingest_context(ingest_id)                 → target Skills, related articles in the same workspace, index
wiki_create / wiki_update(ingest_id, …)   → staged (not applied yet)
ingest_status(ingest_id)                  → state and staged articles (resume after interruption)
ingest_commit(ingest_id, conflicts)       → apply to DB and Git at once
ingest_abort(ingest_id)                   → discard
```

## When a source is updated

`wiki_lint` reports articles that refer to an old version (stale). Run ingestion again on the new version and update the article with `wiki_update` (Bootstrap Skill `skill-wiki-maintenance`).

## Creating a Skill from the wiki

- `skill_register` with `origin_type: "wiki_generated"` saves the Skill as a draft.
- To fix an existing Skill, add a new version with `skill_update`. Existing versions (sources) are never overwritten.
- A publisher publishes with `skill_publish`, which validates the Agent Skills format.
