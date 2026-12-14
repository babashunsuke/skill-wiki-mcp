# ARCHITECTURE

skill-wiki-mcp is a server that collects AI agents' Agent Skills, turns them into a wiki, and returns over MCP only the knowledge a task needs. It runs as a single Go binary (no CGO, embedded SQLite).

## 1. Structure

```text
AI agent (Claude Code / Codex / Hermes / Pi / Kiro ...)
        │  Streamable HTTP + Bearer Token
        ▼
┌────────────────────────────────────────────────────────────────┐
│ /mcp  auth.Middleware → sep2640 middleware → go-sdk handler     │
│        │                    │ skills/list, skills/get,          │
│        │                    │ resources/directory/read          │
│        ▼                    ▼                                   │
│  mcp.Server per role (6: reader … admin, each with its own      │
│  tools/list)                                                    │
│        │                                                        │
│  tools_* ── access (ACL: workspace × project × role × trust)    │
│        │                                                        │
│  store (SQLite: metadata, FTS5)    storage (Git: sources, wiki) │
│                                                                 │
│ /ui   html/template + HTMX Web UI (same ACL)                    │
└────────────────────────────────────────────────────────────────┘
```

## 2. Knowledge layers

| Layer | Stored in | How it changes |
|---|---|---|
| Raw Sources | Git `raw/skills/{project}/{slug}/v{version}/`, `skill_versions`, `skill_files` | Immutable. Add a new version |
| LLM Wiki | Git `wiki/{category}/{slug}.md` (`workspaces/{workspace}/wiki/...` outside default), `wiki_articles`, `wiki_revisions` | `wiki_create/update` or ingest. Always with sources |
| Published Skills | Git `published/skills/...`, `skills.published_version` | `skill_publish` (publisher). Validates the Agent Skills format |
| Policies / Prerequisites | Skills with `skill_type = policy / prerequisite` | Effective only when approved with `skill_review` (reviewer) |
| Experiences | `experiences`, `experiences_fts` | `experience_register` creates them unverified; a reviewer verifies them |
| Ontology | `onto_classes`, `onto_properties`, `onto_versions` | `ontology_propose` → `ontology_review` → `ontology_publish` |
| Knowledge Graph | `graph_entities`, `graph_facts` | Generated from existing data (system graph) plus `graph_propose_facts` → `graph_review_facts`. Inferred results carry justifications |

**Source of truth:** Git is the source of truth for file contents (SKILL.md, related files, wiki text). SQLite is the source of truth for management metadata (workspaces, domains, types, approvals, relations, contexts, experiences). SKILL.md is never rewritten, which keeps compatibility with standard Agent Skills.

## 3. Isolation

- The **workspace** is the unit of isolation. Every project belongs to exactly one workspace (`projects` table), so `skill://{project}/{slug}/{path}` URIs do not change.
- Every read is filtered by the SQL conditions built by `access.ACL()`. An object the caller has no permission for gets the same response as a nonexistent one (existence is not leaked).
- A `require_trusted_agent` workspace is visible only to tokens with `trusted_environment: true` (to keep business information away from unapproved LLM environments).
- A wiki article can cite only Skills in the same workspace. An ingest session is also fixed to one workspace.
- `index.md` and `changelog.md` cover every workspace, so `wiki_read` and `wiki://index` rebuild them with the caller's permissions on every request.

## 4. Roles and tool visibility

There are six levels: `reader < contributor < editor < reviewer < publisher < admin`. Internally the server holds one `mcp.Server` per role and picks one by the token's highest role, so a reader's `tools/list` shows only read tools (less context use and fewer wrong tool choices). Every handler also checks the caller's permission on the target workspace / project.

## 5. Context Resolver

```text
context_resolve(task, project, domains?, agent, environment)
  ├─ Decide the workspace (project → workspace, or the default)
  ├─ Domains: if not given, inferred from the task (same as domain_suggest)
  ├─ policy / prerequisite: matched by applies_to (projects/domains/keywords/agents) and validity period
  │    ├─ required but not approved → blocked
  │    ├─ conflicts_with: the higher priority wins; a tie is blocked
  │    └─ supersedes: the superseded one is dropped
  ├─ Reference Skills: search within the domains → the whole workspace if not enough (limited by max_results)
  ├─ Add dependencies (depends_on), warn on cycles
  ├─ Wiki, experiences (unverified ones are marked in trust)
  └─ Save in the contexts table (2 hours, per token) → context_id
```

- Policies and required prerequisites are never cut by `max_results`.
- A context is not server-wide state; it is stored per `context_id`. One token can use several contexts at once.
- `skill_resolve_for_tool` finds prerequisites through `tool_bindings` (server/tool/operation, wildcards allowed) and treats them as done by `completed` in `prerequisite_acks`. `retrieved` (only read) does not count as done.
- This check is **advisory**. This server cannot stop calls to other MCP servers. If enforcement is needed, do it in agent hooks or an MCP gateway.

## 6. Search

- Single-term queries: FTS5 trigram phrase search (bm25). Under 3 characters, LIKE.
- Multiple terms or natural sentences: `store.ExtractTerms` splits them into terms (boundaries between ASCII alphanumerics / katakana / kanji / hiragana; hiragana and stop words are dropped; kanji runs of 4 or more characters are also split into 2-character pieces). Results are ranked by per-field weights (name 5, tags 3, description 3, domain 2, body 1) multiplied by term coverage. Results include `matched_terms`.
- Optional semantic search (hybrid / semantic) with OpenAI-compatible embeddings. Semantic results are re-checked with the same ACL and filters.

## 7. Skills Extension (SEP-2640)

go-sdk v1.9.1 does not support the Skills Extension and rejects unknown method names. So `skills/list`, `skills/get` and `resources/directory/read` are handled in HTTP middleware, and files are served through the standard `resources/read` (`skill://` template). See [SKILLS_EXTENSION.md](SKILLS_EXTENSION.md).

## 8. Bootstrap Skills

The 11 SKILL.md files in `bootstrap-skills/` are embedded in the binary (including 5 about the ontology).

- `skill-wiki-mcp bootstrap-skills -dir .claude/skills` writes them locally (usable before connecting over MCP, so there is no circular dependency).
- At startup they are registered and published in the `skill-wiki` project of the `default` workspace. A new version is created only when the content changes (disable with `server.disable_bootstrap_skills: true`).

## 9. Ontology and Knowledge Graph

- The ontology (RDFS classes and properties, SKOS domains) and the graph (S-P-O with provenance) are stored in SQLite. See [ONTOLOGY_DESIGN.md](ONTOLOGY_DESIGN.md) and [KNOWLEDGE_GRAPH_DESIGN.md](KNOWLEDGE_GRAPH_DESIGN.md).
- `context_resolve` uses the graph to add related Skills, articles and compatibility information, with paths and reasons. It is not used to decide policies or prerequisites.
- Storage is abstracted by `store.GraphBackend`, and inference by `ontology.Reasoner`.

## 10. Main packages

| Package | Role |
|---|---|
| `cmd/skill-wiki-mcp` | Startup; `push`, `bootstrap-skills` and `token` subcommands |
| `internal/auth` | Tokens, roles, grants, capabilities, Web sessions |
| `internal/access` | Principal → `store.ACL` (including trusted-environment exclusion) |
| `internal/store` | SQLite: Skills, wiki, domains, workspaces, relations, contexts, experiences, search |
| `internal/storage` | File storage in the Git repository |
| `internal/ingest` | Wiki ingestion sessions (staging → commit at once) |
| `internal/skillmd` | SKILL.md frontmatter parsing and Agent Skills format validation |
| `internal/rdf` | RDF terms and triples, Turtle reading and writing (subset) |
| `internal/ontology` | Schema model, inference (subset of OWL 2 RL rules), validation. Storage independent |
| `internal/mcpserver` | MCP tools, resources, Skills Extension, Bootstrap sync, semantic context |
| `internal/web` | Web UI |
| `internal/version` | Build version |
| `bootstrap-skills` | Embedded Bootstrap Skills |
| `migrations` | Schema (001 initial, 002 embeddings, 003 knowledge model, 004 ontology and graph, 005 graph sync, 006 per-workspace wiki slugs) |
