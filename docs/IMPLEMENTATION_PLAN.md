# IMPLEMENTATION_PLAN.md — gaps against the requirements and the implementation plan

Surveyed: 2026-12-12 / Target: v0.5.0 (`main` a437a9a)

## 1. Existing features (Phase 0 survey)

| Area | Implemented | Main files |
|---|---|---|
| Raw Sources | Receives SKILL.md and related files over MCP and stores them as immutable versions in a Git-managed repository. SHA-256, secret scanning, path traversal protection, size limits | `tools_skill.go`, `storage/`, `security/` |
| Skill management | `skill_register/list/search/get/read_file/update/history/publish/rollback`. Optimistic locking (revision) | `tools_skill*.go`, `store/` |
| LLM Wiki | `wiki_search/read/create/update/related/lint`. Sources required, cross-links, stale detection, conflict records, automatic index.md / changelog.md | `tools_wiki.go`, `wiki/` |
| Ingestion support | `ingest_begin/context/commit/abort`. Stage first, then commit at once | `tools_ingest.go`, `ingest/` |
| Search | FTS5 trigram (LIKE under 3 characters). Optional semantic search with OpenAI-compatible embeddings | `store/`, `search/` |
| Authentication | Bearer token (SHA-256), `readonly/editor/admin`, per-project ACL, audit log | `auth/` |
| SEP-2640 | `skills/list`, `skills/get` handled in HTTP middleware, `skill://` resource template | `sep2640.go`, `resources.go` |
| Web UI | Login, Skill / wiki lists, publish toggle, conflicts, audit, DB maintenance, manual wiki merge | `web/` |
| CLI | `push` (bulk registration of local SKILL.md files) | `cli/` |
| Operations | systemd unit, install.sh, Caddy/Docker, backup document, .deb | `deploy/`, `scripts/` |

## 2. Problems in the existing design

1. **The wiki has no access control.** `wiki_search/read/related` only check for read permission, so articles built from Skills of restricted projects are visible to everyone.
2. **The SEP-2640 implementation does not match the Final spec.** The entry format (`frontmatter`, `resources[{uri,digest,size}]`), `sha256:` digests and the required `ttlMs` / `cacheScope` / `resultType` are missing. Unpublished Skills are delivered too. There is no pagination.
3. **Classification is a single `category` string.** No hierarchy, multiple membership, aliases or merging.
4. **There is no notion of a workspace.** Projects are the only unit of isolation.
5. **Policies, prerequisites, experiences and the Context Resolver do not exist.**
6. **Search is weak with natural language.** The whole query is passed to FTS as one phrase, so a task sentence such as 「Yocto上でGStreamerを使用したRTSP録画」 ("RTSP recording with GStreamer on Yocto") returns nothing.
7. **Only three roles.** No separation of contributor / reviewer / publisher.
8. `ingest_status`, `wiki_history`, `skill_dependencies`, `skill_related` and `server_capabilities` are missing.
9. Wiki article slugs are globally unique (they collide across workspaces). Fixing this needs a table rebuild, so it is kept for now and recorded as a known limitation.

## 3. Design

### 3.1 Workspaces and projects
- Add a `workspaces` table and a `projects(name PK, workspace)` table. **Every project belongs to exactly one workspace.** The workspace can then be derived without changing the existing `skill://{project}/{slug}/...` URIs.
- Move all existing data to the `default` workspace.
- Add `skills.workspace` and `wiki_articles.workspace` (denormalized; a Skill's project never changes, so they cannot drift).
- Information from another workspace is never included in search results, counts, candidates or related information. Its existence is not leaked either (without permission, the response is the same as "not found").

### 3.2 Permissions (backward compatible)
- Add `workspaces` (default `["default"]`) and optional `grants: [{workspace, role, projects}]` to the token configuration.
- Roles: `reader` (= `readonly`) < `contributor` < `editor` < `reviewer` < `publisher` < `admin`.
  - contributor: register Skills and experiences / editor: edit the wiki, classify / reviewer: approve / publisher: publish and roll back / admin: manage workspaces
- Existing `readonly / editor / admin` keep working. Tokens without `workspaces` see only `default`, so what existing data looks like does not change.
- **Expose MCP tools per role.** A reader's `tools/list` returns only read tools (less context use, fewer mistakes).

### 3.3 Knowledge domains
- Add `domains(id, name, parent_id, description)`, `domain_aliases`, `domain_relations`, `skill_domains` and `wiki_domains`.
- Domains are for search and classification and are **unrelated to access permissions** (global). Counts are filtered by the caller's permissions.
- Files are not stored twice (many-to-many through link tables).
- The existing `category` stays; the migration creates a domain of the same name and registers it in `skill_domains`.

### 3.4 Skill types and metadata
- Add `skill_type`, `priority`, `required`, `applies_to_json`, `expires_at`, `effective_at`, `approval_status`, `approved_by`, `approved_at` and `required_env_json` to `skills`.
- Dependencies and related Skills are managed in `skill_relations(skill_id, target_skill_id, relation)` (`depends_on` / `related` / `conflicts_with` / `supersedes`).
- Bindings to MCP tools are `tool_bindings(skill_id, server, tool, operation)`, with wildcards (`*`, `prefix*`) and operation kinds (`read/write/delete/*`).
- SKILL.md itself is never changed. All custom metadata is held in the database (keeps Agent Skills compatibility).

### 3.5 Policies
- **A policy is a Skill with `skill_type = policy`.** Versioning, history, sources and file management are reused.
- Only those with `approval_status = approved` and within their effective and expiry dates are "applicable policies".
- `skill_update` on an approved policy requires reviewer or higher. Registering a new version puts approval back to `pending`.
- When a `required` policy is pending or expired, `blocked: true` is returned with the reason.
- When two policies in a `conflicts_with` relation apply at the same time, they are reported as `conflicts` with `blocked: true` (no automatic interpretation).

### 3.6 Context Resolver
- `context_resolve` takes the task, workspace, project, domains and tools and returns results in progressive-disclosure form (name, description, relevance, reasons, URI).
- **Required policies and required prerequisites are exempt from `max_results`** (always included).
- State is not global server state. It is stored per `context_id` in the `contexts` table; domains added mid-task are passed along with the `context_id`.
- Natural language is split at script boundaries (ASCII alphanumerics / katakana / kanji / hiragana) and scored as a weighted OR of terms without hiragana (particles, etc.). This handles task descriptions mixing Japanese and English.

### 3.7 Prerequisites
- `skill_resolve_for_tool(server, tool, operation)`: returns the matching prerequisites / policies.
- `prerequisite_ack`: records "only retrieved (`retrieved`)" separately from "completed (`completed`)" (per `context_id`).
- This service does not enforce anything on calls to other MCP servers. Document the assumption that enforcement, if needed, works with agent hooks or an MCP gateway.

### 3.8 Experiences
- `experiences` table + FTS. States `unverified → verified / rejected → incorporated`.
- Unverified experiences are left out of normal Context Resolver results (only counted). Folding them into the wiki goes through the existing ingest / wiki_update.

### 3.9 SEP-2640
- Fix the entry format to match the Final spec (ext-skills Beta spec, base protocol `2026-07-28`) and implement `ttlMs` / `cacheScope` / `resultType`, cursor pagination and `resources/directory/read` (`directoryRead: true`).
- Deliver **only published Skills the caller has access to**.
- Categories and context IDs are supplied by the server's own tools (`context_resolve`, etc.) without altering the spec.

### 3.10 Sources of truth
- **Raw / published Skill files: the Git repository** (the database holds SHA-256 and metadata).
- **Wiki text: Markdown in the Git repository.** The database holds the search index, relations and revisions.
- **Management metadata (workspaces, domains, types, approvals, relations, experiences): SQLite.**
- Inconsistencies are detected and repaired with `wiki_lint` and reindexing from the Web UI.

## 4. Migration

`migrations/003_knowledge.sql` (additions only; existing tables are extended with `ALTER TABLE ADD COLUMN`, and existing data moves to the `default` workspace). See `DATABASE_SCHEMA.md`.

## 5. Phased plan and priorities

| Phase | Contents | Priority | This round |
|---|---|---|---|
| 1 | Workspaces, projects, permissions, wiki ACL, domains, types, metadata, better Japanese search | Top (includes preventing information leaks) | Implemented |
| 2 | Context Resolver, policies, prerequisites, dependencies (cycle detection), approval | High | Implemented |
| 3 | SEP-2640 conformance fixes, `server_capabilities` | High | Implemented |
| 4 | Experiences, `wiki_history`, `ingest_status`, Agent Skills format validation before publishing | Medium | Implemented |
| 5 | Bootstrap Skills, agent integration document | Medium | Implemented (agent-specific features marked not verified) |
| 6 | Web UI extensions (workspaces, domains, types, policies, prerequisites, experiences) | Medium | Implemented |

## 6. Results (2026-12-12)

Phases 1–6 are all implemented. See [TEST_REPORT.md](TEST_REPORT.md) for test results. Deliverables:

- Design and specs: [ARCHITECTURE.md](ARCHITECTURE.md), [MCP_TOOLS.md](MCP_TOOLS.md), [DATABASE_SCHEMA.md](DATABASE_SCHEMA.md), [SECURITY.md](SECURITY.md), [SKILLS_EXTENSION.md](SKILLS_EXTENSION.md), [WIKI_SCHEMA.md](WIKI_SCHEMA.md), [AGENT_INTEGRATION.md](AGENT_INTEGRATION.md)
- Bootstrap Skills: `bootstrap-skills/` (6; the existing `skills/skill-wiki-ingest` was moved, and `skills/skill-wiki-search` renamed to `skill-wiki-discovery`)
- Sample configuration: `deploy/config.example.yaml` (workspaces, grants, trusted_environment, disable_bootstrap_skills)

Changes and additions relative to the plan:
- Added `skill_resolve` (lightweight; saves no context), `domain_suggest`, `domain_delete`, `skill_classify` and `skill_review`.
- Added `skills.published_version`. After an update, standard clients keep receiving the published version until it is published again.
- Tied ingest sessions to a workspace and to the token that started them.
- Set the Skills Extension `cacheScope` to `private` (results depend on permissions).

## 7. Out of scope this round (known limitations)
- ~~Global uniqueness of wiki slugs (§2-9)~~ → changed to per-workspace uniqueness in migration 006.
- Automatic wiki generation by a server-side LLM (treated as optional).
- Real connection tests with Hermes / Pi / Kiro. Treated as **not verified** for lack of real environments.
- Verifying tool selection accuracy with small local LLMs (not verified).

---

# Ontology / Knowledge Graph extension (2026-12-12)

## 8. Survey of the existing implementation

| Existing mechanism | Ontology / graph counterpart | Approach |
|---|---|---|
| `domains` (parent/child, aliases, relations) | SKOS Concept / ConceptScheme (`broader`, `altLabel`, `related`) | Export as SKOS keeping the IDs. Add `label_en` / `label_ja` |
| `skills.skill_type` | Classes (Skill / Policy / Prerequisite / Workflow) | Mapped to classes in the system graph |
| `skill_relations` | `swo:dependsOn` / `relatedTo` / `conflictsWith` / `supersedes` | Keep the existing cycle check and mirror into the graph |
| `tool_bindings` | MCPServer / MCPTool and `governedBy` / `requiresBefore` | Mirror only concrete servers and tools |
| `wiki_sources` / `wiki_links` | `prov:wasDerivedFrom` / `swo:relatedTo` | Mirror |
| `experiences` | `swo:Experience`, `swo:about` | Mirror |
| ACL (`store.ACL`, `access.ACL`) | Visible scope of the graph | Compute every read on an ACL-filtered `GraphView` |
| `resolveGoverned` | Explicit policy evaluation | Unchanged. The graph adds only informational results |
| Search (`ExtractTerms`) | Entity search | Uses the same term splitting |

Problems in the existing design (considered for the graph):
- Relations can only connect Skills; technologies, hardware, failures and the like cannot be subjects.
- Provenance is only wiki → Skill sources; there is no room for conditions (versions, hardware) or validity periods.
- Nothing distinguishes classification (domains) from "kind".

## 9. Phased plan

| Phase | Contents | This round |
|---|---|---|
| 1 | Survey, ontology tables (classes, properties, hierarchy), initial vocabulary, SKOS labels | Implemented |
| 2 | Knowledge Graph (entities, facts, provenance), proposals and review, graphing existing data, synonyms and duplicates | Implemented |
| 3 | Semantic Context Resolver (`graph` in `context_resolve`, `expand_graph` in `skill_search` / `wiki_search`) | Implemented |
| 4 | Turtle import and export, SHACL-like validation, provenance export with PROV-O | Implemented |
| 5 | Inference (subset of OWL 2 RL rules), BGP queries, `GraphBackend` / `Reasoner` abstractions | Implemented (full OWL inference, SPARQL and external stores out of scope) |
| 6 | Web UI (ontology, graph search, entities, provenance and inference explanations, review, duplicates and contradictions), governance (versioning, deprecation, migration, rollback, impact analysis), 5 Bootstrap Skills | Implemented |

Each phase ran `go vet ./...` and `go test -race -count=1 ./...` and confirmed that existing tests pass unchanged.

## 10. Deliverables

- Design: [ONTOLOGY_DESIGN.md](ONTOLOGY_DESIGN.md), [KNOWLEDGE_GRAPH_DESIGN.md](KNOWLEDGE_GRAPH_DESIGN.md)
- Migration: `migrations/004_ontology.sql` (additions only)
- Packages: `internal/rdf` (Turtle reading and writing), `internal/ontology` (schema, inference, validation; storage independent), `internal/store/ontology_store.go`, `graph_*.go`
- 19 MCP tools ([MCP_TOOLS.md](MCP_TOOLS.md))
- Web UI: `/ui/ontology`, `/ui/ontology.ttl`, `/ui/graph`, `/ui/graph/entity`, `/ui/graph/fact`, `/ui/graph/review`
- Bootstrap Skills: `ontology-discovery`, `ontology-ingest`, `ontology-maintenance`, `knowledge-graph-query`, `semantic-context-resolution`

## 11. Known limitations

- Inference covers only symmetric, transitive and inverse properties. No class inference (e.g. typing from `rdfs:domain`); mismatches are reported by validation instead.
- `graph_query` is BGP only, not SPARQL. No SPARQL endpoint is provided.
- Validation is SHACL-like; SHACL shapes graphs are not read.
- SKOS is export only. Importing domains from Turtle is not implemented.
- Turtle anonymous blank nodes `[ ]` and collections `( )` cannot be parsed.
- The graph is loaded into memory per workspace. Hundreds of thousands of statements would need an external store.
- ~~System graph sync lags by up to 10 minutes~~ → resolved. Changed workspaces are rebuilt before the next read (migration 005).
- Use from Hermes / Pi / Kiro and small local LLMs is **not verified**.
