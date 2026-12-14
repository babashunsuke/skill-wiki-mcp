# DATABASE_SCHEMA

The server uses SQLite (modernc, no CGO, WAL). Migrations live in `migrations/`, and `schema_migrations` tracks which have been applied. **003 only adds.** Existing rows move to the `default` workspace, and each existing `category` becomes a domain of the same name.

Git is the source of truth for file contents; SQLite is the source of truth for management metadata ([ARCHITECTURE.md](ARCHITECTURE.md) §2).

## 001_init / 002_embeddings (existing)

| Table | Contents |
|---|---|
| `skills` | The Skill itself. `UNIQUE(project, slug)` |
| `skill_versions` | Immutable versions (SHA-256, storage path, SKILL.md text, tags, etc.) |
| `skill_files` | Files per version (relative path, SHA-256, size, MIME) |
| `skills_fts` | Full-text search over Skills (trigram) |
| `wiki_articles` | Wiki articles (slug unique per workspace; changed in 006) |
| `wiki_sources` / `wiki_links` / `wiki_conflicts` | Sources, links between articles, conflicts |
| `wiki_fts` | Full-text search over the wiki |
| `ingest_sessions` | Wiki ingestion sessions |
| `audit_logs` | Audit log |
| `embeddings` | Vectors for semantic search (optional) |

## 003_knowledge (additions)

### Workspaces and projects

| Table / column | Contents |
|---|---|
| `workspaces(name PK, description, require_trusted_agent, …)` | The unit of isolation. `default` is seeded |
| `projects(name PK, workspace FK, …)` | Each project belongs to one workspace |
| `skills.workspace` / `wiki_articles.workspace` / `ingest_sessions.workspace` | Denormalized columns (a Skill's project never changes, so they cannot drift) |
| `ingest_sessions.token_id` | The token that started the session |

### Knowledge domains (classification only; unrelated to permissions)

| Table | Contents |
|---|---|
| `domains(id PK, name, parent_id, description)` | Hierarchy. Deleting a parent moves its children to the grandparent |
| `domain_aliases(alias PK, domain_id)` | Aliases (e.g. Japanese names). IDs of merged domains also stay here |
| `domain_relations(from_domain, to_domain, relation)` | Related domains |
| `skill_domains(skill_id, domain_id)` / `wiki_domains(wiki_id, domain_id)` | Many-to-many. Files are not stored twice |

### Skill metadata (added to `skills`)

| Column | Contents |
|---|---|
| `skill_type` | knowledge / procedure / best-practice / troubleshooting / workflow / policy / prerequisite / tool-usage / lesson-learned |
| `priority`, `required` | Policy priority, whether required |
| `applies_to_json` | `{projects, domains, keywords, agents}`. Empty means the whole workspace |
| `required_env_json` | Required environment labels |
| `effective_at`, `expires_at` | Validity period |
| `approval_status`, `approved_by`, `approved_at` | none / pending / approved / rejected |
| `published_version` | The version delivered through the Skills Extension. It does not change on update until published again |

### Relations, tool bindings, contexts

| Table | Contents |
|---|---|
| `skill_relations(skill_id, target_skill_id, relation)` | depends_on / related / conflicts_with / supersedes. depends_on cycles are rejected at registration |
| `tool_bindings(id, skill_id, server, tool, operation)` | MCP server / tool (`*`, `prefix*`) / operation (read / write / delete / *). This service's own metadata, not part of the MCP spec |
| `contexts(id, token_id, agent, workspace, project, task, domains_json, expires_at)` | Task contexts. Not server-wide state |
| `prerequisite_acks(context_id, skill_id, skill_version, status, evidence, token_id)` | Distinguishes `retrieved` (read) from `completed` (done). For the same version, completed never goes back to retrieved |

### Wiki history and experiences

| Table | Contents |
|---|---|
| `wiki_revisions(wiki_id, revision, title, summary, status, content_sha256, source_refs_json, author, note)` | Article revisions. Added on every create, update and merge |
| `experiences(…, status)` | unverified / verified / rejected / incorporated |
| `experiences_fts` | Full-text search over experiences (trigram) |

## 004_ontology (additions)

For the design, see [ONTOLOGY_DESIGN.md](ONTOLOGY_DESIGN.md) and [KNOWLEDGE_GRAPH_DESIGN.md](KNOWLEDGE_GRAPH_DESIGN.md).

| Table / column | Contents |
|---|---|
| `domains.label_en`, `domains.label_ja` | SKOS `prefLabel` (falls back to `name` when empty). Domain IDs do not change |
| `onto_classes(id, iri, label_en, label_ja, comment, status, replaced_by, external)` | Classes (shared by all workspaces). `external = 1` marks standard vocabulary (cannot be changed) |
| `onto_subclass(class_id, parent_id)` | `rdfs:subClassOf` (multiple inheritance allowed, cycles rejected) |
| `onto_properties(id, iri, …, kind, domain_id, range_id, symmetric, transitive, irreflexive, acyclic, inverse_of, status, replaced_by, external)` | Properties |
| `onto_versions(version, published_by, note, snapshot_json)` | Snapshots of published schemas (for rollback) |
| `onto_proposals(id, kind, payload_json, rationale, workspace, status, proposed_by, proposer_token, reviewed_by, review_note, applied_version)` | Change proposals. An empty `workspace` means a schema change |
| `graph_entities(id, workspace, project, key, class_id, label, label_ja, description, status, merged_into, origin, ref_kind, ref_id, same_as, …)` | Individuals. `id = <workspace>:<key>`, `UNIQUE(workspace, key)` |
| `graph_entity_aliases(entity_id, alias, alias_norm)` | Synonyms (matched on the normalized value) |
| `graph_facts(id, workspace, subject_id, predicate_id, object_id / object_literal, status, verification, inferred, rule, justification_json, source_*, evidence, conditions_json, software_versions_json, hardware_json, valid_from, valid_to, created_by, reviewed_by, …)` | Facts and provenance. System facts are `sys-…`, inferred ones `inf-…` |

Seed data: 22 classes (including 4 PROV-O classes) and 18 properties.

## 005_graph_sync (additions)

| Table / trigger | Contents |
|---|---|
| `graph_sync_dirty(workspace, gen)` | Workspaces whose system graph must be rebuilt. `gen` counts changes |
| `trg_graph_dirty_<table>_<insert/update/delete>` | Changes to projects, skills, skill_relations, tool_bindings, wiki_articles, wiki_sources, wiki_links and experiences mark the workspace (24 triggers) |

Before the graph is read, only marked workspaces are rebuilt. The mark is cleared only when `gen` still matches the value read at the start of the sync, so changes made during a sync are not lost.

## Migration and compatibility

- At startup, pending migrations are applied in order, each in its own transaction.
- The test `internal/store/migrate_test.go` applies 003 and later to a v0.5 database (001 and 002 only) and checks that data is kept and that applying twice changes nothing. 004 only adds (new tables and columns on `domains`).
- To roll back, restore the database and the repository from backups taken before the migration ([backup-restore.md](backup-restore.md)). There is no down migration for 003.

## 006_wiki_slug_workspace (change)

`wiki_articles` is rebuilt, and slug uniqueness changes from **global → per workspace** (`UNIQUE(workspace, slug)`). `storage_path` also gets a unique constraint, so two articles never share one file in Git.

- SQLite cannot drop a column's `UNIQUE`, so the table is rebuilt. Dropping the old table would cascade-delete rows of sources, links, revisions, domains and conflicts, so this migration alone runs with foreign keys disabled (`-- migrate: foreign_keys=off` at the top of the file). Before committing, `PRAGMA foreign_key_check` verifies integrity; on any problem the migration fails without changing anything. Foreign keys are enabled again afterwards.
- Triggers that reference the table (005's wiki_articles / wiki_sources / wiki_links) are recreated.
- Paths of existing articles do not change. New articles go to `wiki/{category}/{slug}.md` in the `default` workspace as before, and to `workspaces/{workspace}/wiki/{category}/{slug}.md` elsewhere.
- The test `TestWikiSlugPerWorkspaceMigration` checks that child-table rows are kept, that foreign keys are enabled again, and that the triggers work.

## Known limitations

- ~~Wiki article slugs are unique across all workspaces~~ → resolved in 006.
