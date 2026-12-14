# KNOWLEDGE_GRAPH_DESIGN.md — Knowledge Graph design

Target: `feat/ontology-graph` (migration 004)

## 1. Data model

### Entities (`graph_entities`)

| Field | Contents |
|---|---|
| `id` | `<workspace>:<key>`. A **stable ID** (never changes) |
| `key` | System entities: `skill/<skill_id>`, `wiki/<slug>`, `project/<name>`, `experience/<id>`, `mcp-server/<server>`, `mcp-tool/<server>/<tool>`. Agent entities: `<class>/<slug of the label>` |
| `class_id` | Ontology class |
| `label`, `label_ja`, aliases (`graph_entity_aliases`) | Spelling variants and synonyms. Matched after normalization (lowercase, full-width alphanumerics to half-width, symbols removed) |
| `project` | Empty: visible in the whole workspace. Set: requires permission on that project |
| `status` | `proposed` / `approved` / `rejected` / `merged` (`merged_into` points to the target) |
| `origin` | `system` (mirror of an existing record) / `agent` / `import` |
| `same_as` | External IRI from the import source (`owl:sameAs`) |

### Facts (`graph_facts`)

One row holds S-P-O and its provenance.

| Group | Fields |
|---|---|
| Triple | `subject_id`, `predicate_id`, `object_id` or `object_literal` (+ `literal_lang`, `literal_datatype`) |
| Source | `source_kind` (skill / wiki / experience / import / agent / inference), `source_id`, `source_version`, `evidence` (quote or location) |
| Conditions | `conditions_json`, `software_versions_json`, `hardware_json` |
| Validity | `valid_from`, `valid_to`. Facts outside their period are left out of default reads and inference |
| State | `status` (proposed / approved / rejected / retracted), `verification` (unverified / verified / disputed) |
| Actors | `created_by` (agent / token name), `reviewed_by`, `reviewed_at`, `created_at`, `workspace` |
| Inference | `inferred`, `rule`, `justification_json` |

**Explicit and inferred facts are kept apart.** Inferred results have `inferred = 1`, with the IDs of their premise facts and the rule name. `graph_explain` returns the derivation tree.

### Graphing existing data (the system graph)

`SyncSystemGraph` builds facts from existing records. It is idempotent.

**When changes appear:** inserts, updates and deletes on the source tables (projects, skills, skill_relations, tool_bindings, wiki_articles, wiki_sources, wiki_links, experiences) are recorded per workspace in `graph_sync_dirty` by SQLite triggers (migration 005). Operations that read the graph (`LoadGraph`, `GetEntity`, `GetFact`, `ProposeFacts`, `graph_import`) first rebuild only the workspaces that changed (`RefreshSystemGraph`). Whichever path wrote the data — MCP tools, the Web UI or the CLI `push` — it shows up from the next read. With no changes, the cost is a single indexed lookup.

- If new changes arrive during a sync, their mark is kept and the workspace is rebuilt at the next read.
- A failed rebuild does not block reads: the previous graph is returned, a warning is logged, and the mark is kept for a retry at the next read.
- Syncs run one at a time (exclusive). If another caller finished a sync while this one waited, it does not rebuild again.
- A full sync also runs at startup, every 10 minutes (as a safety net), on `graph_sync`, and on ontology publish.

| Source data | Facts |
|---|---|
| projects | `swo:Project` |
| skills | `swo:Skill` and subclasses. `dcterms:isPartOf` → Project |
| skill_relations | `depends_on` → `swo:dependsOn`, `related` → `swo:relatedTo`, `conflicts_with` → `swo:conflictsWith`, `supersedes` → `swo:supersedes` |
| tool_bindings (concrete servers/tools only) | Tool `dcterms:isPartOf` Server. Policy: target `swo:governedBy` Skill; Prerequisite: target `swo:requiresBefore` Skill; others: Skill `swo:relatedTo` target. `*` and wildcards are skipped |
| wiki_articles / wiki_sources / wiki_links | `swo:WikiArticle`, `prov:wasDerivedFrom` → Skill, `swo:relatedTo` → article |
| experiences (except rejected) | `swo:Experience`, `swo:about` → Skill / article |

System facts have IDs `sys-<hash>` and are rebuilt on every sync (agents do not edit them). System entities whose source record is gone are deleted. Merged entities are redirected to the merge target.

## 2. Ingest flow

Extraction is done by the connected agent; the server has no LLM. The steps are written in the bootstrap skill `ontology-ingest`.

1. Read the source (`wiki_read` / `skill_get` / `experience_get`). Note its ID and version
2. List candidates (technologies, versions, hardware, tools, failures, solutions)
3. Look for existing entities with `graph_search` (synonyms are matched too)
4. Choose classes and properties (`ontology_list_classes` / `ontology_list_properties`)
5. Make one fact per claim
6. Attach provenance (source, version, evidence, conditions, validity period)
7. `graph_propose_facts`
8. The server validates: class, domain/range, literal kind, irreflexivity, cycles, duplicates, contradictions
9. Fix rejected facts according to the reasons
10. Propose `merge_entities` for duplicate candidates
11. Propose missing vocabulary with `ontology_propose`
12. A reviewer approves with `graph_review_facts` (not their own proposals). Approval also approves the entities and recomputes inference

### Creating and editing entities

- `graph_create_entity` (contributor): registers an entity without facts, as a proposal. Resolution is the same as for fact proposals (an existing entity of a compatible class with the same name or synonym is returned). Approve with `entity_ids` in `graph_review_facts`.
- `graph_update_entity` (editor; the Web UI entity page also has an edit form):
  - Can change the label, Japanese label, description, class and synonyms. **The ID (key) never changes**, so facts and external references do not break.
  - Changing the label keeps the old label as a synonym (disable with `keep_old_label: false`), so the old name still searches and resolves.
  - A class change validates the explicit facts (proposed and approved) involving the entity with the old and new class, and is rejected, with fact IDs and reasons, if it **introduces new** domain / range violations. Pre-existing violations (e.g. from a later narrowing of the ontology) do not block it. Deprecated or unknown classes are rejected.
  - Line breaks in descriptions are normalized to LF and surrounding whitespace is trimmed before comparing (so CRLF from a Web form does not count as a change).
  - **System entities** (mirrors of Skills, wiki articles, projects, experiences) allow only synonym changes. The source record is the source of truth for name, description and type, so change it there (a sync would overwrite them). Added synonyms survive syncs.
  - If another entity of a compatible class has the same name, a warning suggests a merge (`merge_entities`).
  - Optimistic locking with `if_updated_at` (rejected if someone else changed it after you read it). The system graph sync advances `updated_at` only when a mirrored value changes, and never moves it back (so a sync alone does not cause a conflict, and no change goes unnoticed).
  - In the Web form, synonyms are one per line (so they can contain commas). A deprecated current class stays in the choices so that saving does not change the class.
  - Permission: editor on the entity's project. Merged or rejected entities cannot be edited. Old and new values are written to the audit log.
  - The project (visibility scope) cannot be changed.

Entity resolution order: ID → `same_as` → label or alias (same workspace, visible, class in a sub/superclass relation). A single match is reused and the given aliases are added. Several matches are an ambiguity error. Same-named entities of an incompatible class lead to a new entity, returned as a "duplicate candidate".

## 3. Reads and permissions

Every read is computed on a **`GraphView`** (the graph filtered by the caller's ACL).

- Entities: only those satisfying `acl.Allows(workspace, project)`.
- Facts: only when both subject and object are visible.
- **Inferred results: only when all premise facts are visible.** Inference through hidden entities is never shown.
- Search candidates, neighbors, paths, query results, counts (`GraphStatistics`, impact analysis) and the Web UI are all built from the same view.
- Hidden entities are treated as "not found" (their existence cannot be probed).
- Facts cannot cross workspaces (IDs from another workspace are rejected).
- Individual proposals (merges, synonyms) belong to a workspace and are not even listed from other workspaces.
- **A review requires reviewer permission in every project the change touches** (`store.ReviewScopes`). A project-limited reviewer cannot approve or reject a fact involving entities of other projects, even if the fact is readable.
  - Fact: the projects of subject and object (approval also approves proposed entities)
  - Entity: the entity, and the other side of its proposed facts (rejection also rejects those facts)
  - Merge and synonym proposals: every target entity (a merge rewrites the facts of the merged entity)
  - Entities without a project can be handled by any reviewer of the workspace
  - Denial reasons never say which project (no leaking of hidden projects)

## 4. Traversal

| Feature | Limits |
|---|---|
| Neighbors `graph_get_neighbors` | Depth 1–4, 100 edges (max 500), each node expanded once (stops on cycles) |
| Path `graph_find_path` | Breadth-first, at most 6 hops, gives up after visiting 20,000 nodes |
| Pattern `graph_query` | 1–6 patterns, 20,000 intermediate rows, 100 output rows (max 500) |
| Explanation `graph_explain` | Depth 12, 100 rows |
| Turtle export | Cut off at 512 KiB (`truncated`) |

## 5. Semantic Context Resolver

`context_resolve` has a `graph` section (on by default; `graph: false` turns it off; `graph_depth` 1–3).

1. Search entities with the task text (top 5) and add the entities of the chosen Skills as starting points
2. Traverse up to 2 hops in both directions from them (excluding `dcterms:isPartOf`: being in the same project alone does not make things related)
3. For each reached node, return the shortest path, the reason (kind of the last relation) and the sources (sources of the facts on the path). Paths that include inference say so
4. Find entities that exactly match each `environment` label, and put `conflictsWith` / `compatibleWith` / `runsOn` / `verifiedOn` within range into `compatibility`. `conflictsWith` also goes into `warnings`
5. Add the Skills (except policy / prerequisite) and wiki articles found through the graph to `skills` / `wiki`, within limits (reason `graph: ...`)
6. Limits: 10 related items, 2,000 visited nodes

`skill_search` and `wiki_search` gained `expand_graph`, which returns Skills / articles related to the query through the graph in `graph_related`.

## 6. Keeping policy apart from authorization

- **Graph inference is never grounds for authorization.** `swo:governedBy` / `swo:requiresBefore` are for display and search.
- Policies and prerequisites to follow are evaluated explicitly by `resolveGoverned`, as before (`applies_to`, approval state, validity period, priority, conflicts, `supersedes`).
- The graph never adds a Policy / Prerequisite to `skills`.
- Open-world assumption: something missing from the graph is not "false". Permission, however, is only what is explicit. **Unknown is not permitted.**
- SHACL-like validation checks data quality; it is not access control.

## 7. RDF import and export

- **Export** (`graph_export`, `ontology_get_schema format=turtle`, `/ui/ontology.ttl`)
  - Approved explicit facts → plain triples
  - `include_provenance` → reified as `rdf:Statement` with status, verification, `prov:generatedAtTime`, `prov:wasAttributedTo`, `prov:wasDerivedFrom` (source / inference premises), conditions and validity period
  - Inferred results and proposed facts are exported only as reified statements (never as plain triples)
  - Annotation terms such as `swo:status`, `swo:verification`, `swo:evidence` and `swo:condition` are export-only vocabulary (not registered in the ontology tables)
- **Import** (`graph_import`): vocabulary is matched to the ontology by IRI. Unknown vocabulary is skipped and returned as a list. Entities are resolved by own-workspace IRI → `owl:sameAs` → label. Everything comes in as a **proposal** (approval required). Re-importing is treated as a duplicate. Reified statements are not imported as facts.
- **Turtle coverage:** `@prefix` / `PREFIX`, `@base` / `BASE`, IRIs, prefixed names, `a`, `;` and `,`, labeled blank nodes, strings (short and long, with escapes), language tags, datatypes, integers, decimals, booleans, comments. **Not supported:** `[ ]` (anonymous blank nodes), `( )` (collections). Input limit 8 MiB, 5,000 triples.

## 8. Storage abstraction

- The `store.GraphBackend` interface (`LoadSchema`, proposals and publishing, `LoadGraph`, `ProposeFacts`, `ReviewFacts`, `RunInference`, `SyncSystemGraph`, `ImportGraphTurtle`, etc.). The SQLite implementation is `*store.Store`.
- Inference is swapped separately through `ontology.Reasoner`.
- To add an external triple store, implement `GraphBackend`. Traversal and search run on `GraphView` (in memory), so for huge graphs the design is to filter in the external store before building the `GraphView` (currently each workspace is loaded in full; tens of thousands of statements are expected).
