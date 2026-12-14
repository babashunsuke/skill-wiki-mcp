# MCP_TOOLS

70 tools in all. **`tools/list` shows only the tools available at the token's highest role.** A reader sees only the 40 read tools. Every tool also checks, when called, the caller's permission on the target workspace / project.

Tool annotations: the 40 read tools have `readOnlyHint: true`, except `context_resolve` and `prerequisite_ack`, which record a context or an acknowledgement (`readOnlyHint: false`, `destructiveHint: false`). Every tool has `openWorldHint: false`. Write tools have no other hints (clients treat them as possibly destructive). Clients such as Codex use these hints to decide whether to ask for approval.

Roles: `reader` (= `readonly`) < `contributor` < `editor` < `reviewer` < `publisher` < `admin`

## Recommended flow (for small LLMs)

1. `context_resolve` … always call at the start of a task. Returns policies, prerequisites, Skills, wiki articles and experiences, with reasons
2. `skill_get` … read only the Skills you need
3. `skill_resolve_for_tool` → `prerequisite_ack` … before using another MCP tool
4. `experience_register` … after the task

The other tools can wait until they are needed.

## Workspace management

| Tool | Role | Description |
|---|---|---|
| `workspace_list` | reader | Visible workspaces and counts |
| `workspace_get` | reader | A workspace and its projects |
| `workspace_create` | admin | Create (`require_trusted_agent`, `projects`) |
| `workspace_update` | admin | Change description and trust requirement, add projects |

## Knowledge domain management

| Tool | Role | Description |
|---|---|---|
| `domain_list` | reader | Domain tree (`parent_id`), aliases, relations, number of visible Skills |
| `domain_get` | reader | Get by ID or alias, with child domains |
| `domain_suggest` | reader | Infer domains from text (with reasons) |
| `domain_create` / `domain_update` | editor | Create, rename, move, aliases, relations |
| `domain_delete` | editor | Delete (children move to the parent; Skills only lose the label) |
| `domain_merge` | editor | Merge duplicate domains (the old ID stays as an alias) |

## Skill management

| Tool | Role | Description |
|---|---|---|
| `skill_register` | contributor | Register. `workspace`, `type`, `domains`, `required`, `priority`, `applies_to`, `tool_bindings`. name / description are filled from the frontmatter. Identical content returns `already_registered` |
| `skill_list` | reader | Structured filters: `workspace`, `project`, `domains` (children and aliases included, several allowed), `type`, `tags`, `required_tool`, `mcp_server`, `related_skill_id`, `related_wiki`, `publish_status`, `version` |
| `skill_search` | reader | Natural-language search (Japanese and English) plus the filters above. With `matched_terms` and `score` |
| `skill_get` | reader | Body, domains, relations (visible ones only), tool bindings, related wiki articles |
| `skill_read_file` | reader | Related files |
| `skill_update` | contributor | New version. Approved policies / prerequisites can be updated only by reviewer or higher, and an update puts them back into pending approval |
| `skill_history` | reader | Version history |
| `skill_publish` | publisher | Change publish status. Publishing validates the Agent Skills format and, for policies / prerequisites, checks that they are approved |
| `skill_rollback` | publisher | Roll back the active version |
| `skill_classify` | editor | Type, domains, conditions, priority, validity period, tool bindings, `depends_on` / `related` / `conflicts_with` / `supersedes` (SKILL.md is not changed) |
| `skill_review` | reviewer | Approve or reject. Nobody can approve a version they registered (except admin) |
| `skill_dependencies` | reader | Transitive dependency resolution, cycle reporting. Hidden dependencies are counted but not named |
| `skill_related` | reader | Explicit relations, same domain, cited by the same wiki article |

## LLM Wiki management

| Tool | Role | Description |
|---|---|---|
| `wiki_search` | reader | Supports filtering by `workspace` and `domains` |
| `wiki_read` | reader | An article. `index.md` / `changelog.md` are rebuilt with the caller's permissions. Slugs are unique per workspace; `workspace` is needed only when the same slug exists in several readable workspaces (same for `wiki_update` / `wiki_related` / `wiki_history`) |
| `wiki_create` / `wiki_update` | editor | Sources are limited to Skills in the same workspace. `domains`, `note` |
| `wiki_related` | reader | Related articles and Skills (visible ones only) |
| `wiki_lint` | reader | Broken links, missing sources, unresolved conflicts, stale references |
| `wiki_history` | reader | Revisions (author, note, sources, content hash) |

## Ingestion support

| Tool | Role | Description |
|---|---|---|
| `ingest_begin` | editor | Limited to Skills in one workspace. The session belongs to the token that started it |
| `ingest_context` | editor | Target Skills, plus related articles and the index in the same workspace |
| `ingest_commit` / `ingest_abort` | editor | Commit or abort (other tokens' sessions: admin only) |
| `ingest_status` | editor | State and staged articles (to resume after an interruption) |

## Context resolution

| Tool | Role | Description |
|---|---|---|
| `context_resolve` | reader | Policies and prerequisites (never cut by count), Skills, wiki, experiences, `blocked`, `warnings`, `context_id` |
| `skill_resolve` | reader | Only the Skills that fit the task, with reasons (lightweight; no context is saved) |
| `skill_resolve_for_tool` | reader | Prerequisites, policies and procedures bound to an MCP server / tool / operation. `ready`, `missing` |
| `policy_resolve` | reader | Applicable policies (by priority), `overridden`, `blocked` |
| `prerequisite_ack` | reader | Record a prerequisite as `retrieved` / `completed` (per context, per token) |

## Experiences

| Tool | Role | Description |
|---|---|---|
| `experience_register` | contributor | Saved as unverified. Anything containing secrets is rejected |
| `experience_search` | reader | Natural-language search. Filter by status, kind, domain, Skill |
| `experience_get` | reader | One experience (with a caution if unverified) |
| `experience_review` | reviewer | `verified` / `rejected` / `incorporated` |

## Ontology (schema)

The schema is shared by all workspaces. Reviewing and publishing schema changes requires permission on the `*` workspace. See [ONTOLOGY_DESIGN.md](ONTOLOGY_DESIGN.md).

| Tool | Role | Description |
|---|---|---|
| `ontology_get_schema` | reader | Classes, properties, version. `format: turtle`, `include_domains` (SKOS) |
| `ontology_list_classes` | reader | Classes with ancestors and children. `parent`, `query` (Japanese and English) |
| `ontology_list_properties` | reader | domain / range, symmetric, transitive, etc. `for_class` lists only those usable with that subject |
| `ontology_list_proposals` | reader | Proposals (individual proposals only from visible workspaces) |
| `ontology_validate` | reader | Validate the schema, a draft proposal, impact of a `term`, or the facts of a `workspace` with duplicate candidates |
| `ontology_propose` | contributor | `add_class` / `update_class` / `deprecate_class` / `add_property` / `update_property` / `deprecate_property` / `merge_entities` / `add_synonym`. Schema changes require `rationale` |
| `ontology_review` | reviewer | Approve or reject. Not your own proposals (except admin). An approved schema change is a draft |
| `ontology_publish` | publisher | Publish approved schema changes as a new version (with migration). `dry_run`, `rollback_to` |

## Knowledge Graph

All reads are computed only over what the caller can see. Relations are informational and never used for authorization. See [KNOWLEDGE_GRAPH_DESIGN.md](KNOWLEDGE_GRAPH_DESIGN.md).

| Tool | Role | Description |
|---|---|---|
| `graph_search` | reader | Search entities by name, synonym and description. `classes` (subclasses included) |
| `graph_get_entity` | reader | An entity with its incoming and outgoing facts (status, verification, sources, conditions) |
| `graph_get_neighbors` | reader | Neighbors (depth 1–4, count limit, cycle safe) |
| `graph_find_path` | reader | Shortest path between two entities |
| `graph_query` | reader | Triple patterns (BGP). Not SPARQL |
| `graph_explain` | reader | Provenance of a fact; for an inferred one, the rule and the derivation tree of its premises |
| `graph_export` | reader | Export a workspace graph as Turtle (provenance as PROV-O) |
| `graph_create_entity` | contributor | Register an entity without facts (as a proposal). Returns an existing entity of a compatible class with the same name or synonym |
| `graph_update_entity` | editor | Edit label, Japanese label, description, class and synonyms. The ID does not change and old labels stay as synonyms. Class changes that would break existing facts are rejected with reasons. System entities: synonyms only. Optimistic locking with `if_updated_at` |
| `graph_propose_facts` | contributor | Propose facts. Reuses entities, rejects violations with reasons, returns existing duplicates |
| `graph_import` | contributor | Import Turtle as proposals |
| `graph_review_facts` | reviewer | Approve, reject or retract facts and entities. Recomputes inference. Requires reviewer permission in every project the change touches |
| `graph_sync` | editor | Rebuild the system graph from existing data (normally unnecessary; changes are applied automatically on the next read) |

Extensions to existing tools (all are optional inputs):
- `context_resolve`: `graph` (default true), `graph_depth`. Output gains `graph` (matched entities, relations with paths, reasons and sources, compatibility)
- `skill_search` / `wiki_search`: `expand_graph`. Output gains `graph_related`
- `domain_create` / `domain_update`: `label_en`, `label_ja` (SKOS prefLabel)

## Server management

| Tool | Role | Description |
|---|---|---|
| `server_status` | reader | Status and counts (visible scope) |
| `server_capabilities` | reader | Server version (`git describe` at build time), supported specs, SDK, your role and workspaces, Skill types |
| `project_list` / `category_list` | reader | For compatibility |

## Resources

| URI | Contents |
|---|---|
| `skill://{project}/{slug}/{path}` | A Skill file. For a published Skill, the published version; otherwise the active version |
| `wiki://schema` | SCHEMA.md |
| `wiki://index` | The index built with the caller's permissions |
| `wiki://article/{slug}` | A wiki article. Returned if the slug exists in only one readable workspace; an error if it exists in several |
| `wiki://workspace/{workspace}/article/{slug}` | A wiki article in the given workspace (slugs are unique per workspace). Articles outside `default` are returned with URIs of this form |

## Compatibility

- All existing tool names and inputs are kept. Every added input is optional.
- Existing tokens (without `workspaces`) see only the `default` workspace. All existing data is in `default`, so what they see does not change.
- **Change:** tools above the token's role no longer appear in `tools/list`. Calling one returns "unknown tool" (previously a permission error).
- **Change:** publishing with `skill_publish` now requires Agent Skills frontmatter in SKILL.md (`name` = slug, `description`). Skills already published are unaffected.
- Publishing and rollback used to be admin only. They now need `publisher` or higher (admin still can).
