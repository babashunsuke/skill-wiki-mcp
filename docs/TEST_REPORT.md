# TEST_REPORT

- Date: 2026-12-12
- Target: v0.5.0 + knowledge model extension (workspaces, domains, Context Resolver, etc.)
- Environment: Linux amd64, Go 1.26.0
- Commands: `go vet ./...`, `go test -race -count=1 ./...`
- Result: **all tests pass** (22 top-level tests, including 14 subtests in `TestDesignKnowledgeModel`). `-race` found no data races

No verification was done with real agents or small LLMs. Such items are marked **not verified** and are not treated as tested.

## Requirements and tests

| Requirement | Result | Tests |
|---|---|---|
| Regression of existing features | Pass | `TestPhase1EndToEnd`, `TestPhase2WikiAndIngestWorkflow`, `TestPhase3SkillLifecycleAndPublish`, `TestPhase4WebUIAndSEP2640`, `TestSemanticAndHybridSearch`, `TestWebMaintenanceImportExportAndMerge` |
| Registering many Skills at once | Pass | `TestPhase1EndToEnd` (1), `TestBootstrapSkillsSyncAndServe` (registers and publishes 6) |
| Preventing duplicate registration | Pass | `TestPhase1EndToEnd` (3), `…/duplicate_registration_is_idempotent` |
| Membership in several categories (domains) | Pass | `…/multiple_domains_and_cross-domain_search` |
| Cross-category search (child domains and aliases included) | Pass | Same as above; multiple domain selection in the Web UI (`…/web_UI_pages`) |
| Isolation between workspaces | Pass | `…/workspace_isolation` (Skills, search, wiki, index.md, trusted environment), `…/per-workspace_grants`, Skills Extension and Web UI tests |
| Concurrent contexts | Pass | `…/tool_prerequisites_and_context_acknowledgements` (two contexts used in parallel do not affect each other and cannot be used from another token) |
| Policy precedence | Pass | `…/policy_priority_and_conflicts` (priority, a tie is blocked, changes to approved policies refused) |
| A required policy that cannot be obtained | Pass | `…/required_policy_that_is_not_approved_blocks_the_context` |
| Binding MCP tools to prerequisites | Pass | `…/tool_prerequisites_and_context_acknowledgements` (wildcards, operation kinds, retrieved vs. completed) |
| Dependency resolution | Pass | `…/dependencies_and_cycle_detection` |
| Cycle detection | Pass | Same as above (rejected at registration) |
| Japanese and English search | Pass | `TestPhase1EndToEnd` (5), `…/Japanese_and_English_natural-language_search` (natural language), `TestExtractTerms` |
| Integrating knowledge into the LLM Wiki | Pass | `TestPhase2WikiAndIngestWorkflow` (2) |
| Detecting contradictions | Pass | `TestPhase2WikiAndIngestWorkflow` (5) |
| Re-ingesting after a source update | Partial | Stale detection by `wiki_lint` is covered by existing tests. No end-to-end test of re-ingesting after an update |
| Concurrent wiki updates | Pass | `TestPhase2WikiAndIngestWorkflow` (3, optimistic locking) |
| Recovery from an interrupted ingest | Pass | `TestPhase2WikiAndIngestWorkflow` (4, abort). No dedicated test for `ingest_status` |
| Separation of drafts and published Skills | Pass | `…/draft_and_published_separation_and_Skills_Extension_conformance` (drafts are not delivered; the published version is delivered until published again) |
| Conformance to the Skills Extension spec | Pass (own checks) | Same as above (`resultType` / `ttlMs` / `cacheScope`, URI matches name, `sha256:` digest, `-32602`, `resources/directory/read`), `TestPhase4WebUIAndSEP2640` |
| Agent Skills format validation on publish | Pass | `…/publish_validates_the_Agent_Skills_format`, `TestValidate` |
| Compatibility with existing MCP tools | Pass | Existing tests pass with unchanged inputs. For changes, see "Compatibility" in MCP_TOOLS.md |
| Migration from an existing database | Pass | `TestMigrationUpgradesExistingDatabase` (data kept, applying twice changes nothing) |
| Connection from Hermes, Pi, Kiro | Pass except Kiro (2026-12-14) | See "Real agent connections" below. Kiro **not verified** |
| Preventing illegal file access | Pass | `TestValidateRelativePath`, `TestEnsureNoSymlink`, `TestPhase1EndToEnd` (4) |
| Authentication and authorization | Pass | `TestAuthenticatorMiddleware`, `TestPhase1EndToEnd` (7), `…/tools_are_filtered_by_role`, separation of approval (cannot approve your own version) |
| Refusing secrets | Pass | `TestScanSecrets`, `TestPhase1EndToEnd` (4), `…/experiences_start_unverified_and_refuse_secrets` |
| Backup and restore | Partial | `TestWebMaintenanceImportExportAndMerge` (DB / repository export). No end-to-end restore test |
| Accuracy with small local LLMs | **Not verified** | No evaluation of Skill search, tool selection or Context Resolver accuracy |

## Manual checks

- Started the real binary with an empty data directory → the 6 Bootstrap Skills were registered and published → `skills/list` returned `resultType: complete`, `ttlMs: 60000`, `cacheScope: private` and the 6 Skills.
- `skill-wiki-mcp bootstrap-skills -list` / `-dir` work, and existing files are not overwritten without `-force`.
- The example configuration `deploy/config.example.yaml` loads (startup fails as intended because of the placeholder hash).

## Not done / future work

1. ~~Real connections from Hermes, Pi, Kiro, Claude Code and Codex~~ Done on 2026-12-14 except Kiro (see "Real agent connections" below). No client uses the Skills Extension yet
2. Accuracy of search, tool selection and the Context Resolver with small local LLMs (e.g. 7B–14B class)
3. End-to-end test of source update → stale detection → re-ingest
4. End-to-end test of restoring from a backup
5. Search performance with large data (thousands of Skills)

---

# Ontology / Knowledge Graph extension tests

- Date: 2026-12-12
- Target: `feat/ontology-graph` (migration 004, 19 new MCP tools, 6 new Web UI pages)
- Commands: `go vet ./...`, `go test -race -count=1 ./...`
- Result: **all tests pass**. Existing tests pass unchanged (only the expected number of Bootstrap Skills changed from 6 to 11)

| Requirement | Result | Tests |
|---|---|---|
| Turning existing Skills into a graph | Pass | `TestSystemGraphSyncAndVisibility` (Skills, type → class, dependencies, tool bindings, projects, deletions applied, idempotent); confirmed that Bootstrap Skills enter the graph when the real binary starts |
| Synonyms and duplicates | Pass | `TestProposeReviewAndInfer` (aliases resolve to the same entity), `TestMergeAndTurtleRoundTrip` (merge, facts moved, merged entity forwards to the target), `TestOntologyAndKnowledgeGraph/ontology_governance` (searchable after a synonym proposal is approved) |
| Cross-category (class) search | Pass | `…/traversal,_path,_inference_explanation` (Japanese aliases, class filter including subclasses) |
| Exploring dependencies | Pass | Same as above (neighbors, paths, transitive `dependsOn`), `TestReasoner` |
| Conditional facts | Pass | `TestProposeReviewAndInfer` (software versions), `…/traversal…` (conditional premises shown in explanations); facts outside their validity period are excluded from premises and default views (`LoadGraph`) |
| Policies and prerequisites | Pass | `…/semantic_context_resolution` (the graph adds no policies). Explicit evaluation still passes in the existing tests (`TestDesignKnowledgeModel`) |
| Provenance | Pass | `TestProposeReviewAndInfer` (source, evidence, version and reviewer are stored), `rdf:Statement` / `prov:*` in Turtle export |
| RDF import and export | Pass | `TestTurtleRoundTrip`, `TestTurtleErrors`, `TestMergeAndTurtleRoundTrip` (export → import into another workspace → re-import is a duplicate), `…/turtle_export_and_import` (unknown properties reported) |
| Consistency of ontology changes | Pass | `TestOntologyGovernance` (approval is a draft, applied on publish, deprecation and migration, impact analysis, rollback), `TestValidateSchema`, `…/ontology_governance` (requires `*` permission, `dry_run`) |
| Detecting invalid relations | Pass | `TestValidateFacts` (range, unknown property, literal, irreflexive, cycle, contradiction, deprecated, dangling reference), `TestProposeReviewAndInfer` (rejected at proposal) |
| Explaining inference | Pass | `TestReasoner` (rule and justification), `…/traversal…` (derivation tree from `graph_explain`) |
| Workspace isolation | Pass | `TestSystemGraphSyncAndVisibility` (hidden per project, no inference through hidden entities, counts), `…/workspace_isolation` (search, get, export, query, writes, cross-workspace facts), `…/web_UI_pages`, impact analysis counts |
| Compatibility with existing features | Pass | All existing tests. Every new input to existing tools is optional |
| Semantic Context Resolver | Pass | `…/semantic_context_resolution` (matched entities, paths and reasons, warnings on conflicts with the environment, `expand_graph`) |
| Hermes, Pi, Kiro | Connection only (2026-12-14) | Hermes and Pi connect (see "Real agent connections" below); their use of graph tools is **not verified**. Kiro **not verified** |
| Small local LLMs using graph tools | **Not verified** | Not done |

### Follow-up fixes (graph freshness, review permissions, and later changes)

| Requirement | Result | Tests |
|---|---|---|
| Writes appear in the graph at the next read | Pass | `TestGraphFreshnessAndReviewScopes/writes_are_in_the_graph_at_the_next_read` (applied right after `skill_register` / `skill_classify` without `graph_sync`), `TestSystemGraphRefreshOnRead` (per-workspace marks cleared by sync; relations, deletions (including cascades), wiki in another workspace) |
| Scope of project-limited reviewers | Pass | `TestGraphFreshnessAndReviewScopes` (rejecting facts or entities involving other projects and synonym proposals is refused, in-scope succeeds, denial reasons do not name projects), `TestReviewScopes` |
| Creating and editing entities | Pass | `TestCreateAndUpdateEntity` (duplicate avoidance, renaming keeps the ID and keeps old labels as synonyms, removing synonyms, refusing class changes that break facts, unknown classes, optimistic locking, system entities: synonyms only and kept after sync, hidden entities are not found), `TestGraphEntityEditing` (contributors cannot edit, scope of project-limited editors, Web UI form and POST) |
| Showing the build version | Pass | `TestStringUsesLinkTimeValue`. Checked by hand that a value set with `-ldflags -X` appears in `-version`, that a plain `go build` shows the module version recorded by Go, and that `go run` shows `dev` |
| Simpler token setup | Pass | `TestTokenCommandPrintsWorkingEntry` (the output of `skill-wiki-mcp token` pasted into the configuration loads, and the hash matches the token), `TestTokenCommandRejectsBadInput`. Ran postinst in a temporary directory and checked by hand: the admin token is created, the hash is written, permissions are 0600, a second run does not recreate it, MCP initialize with that token returns 200 and a wrong token returns 401 |
| Hints for configuration mistakes | Pass | `TestSetupMistakesPrintSteps` (starts the real binary: placeholder token_hash, port in use and missing configuration exit with code 78 and print `setup:` steps), `TestSetupHintOnlyForSetupErrors`, `TestTokenHashMustBeSHA256` (anything but 64 hex digits is rejected) |
| Per-workspace wiki slugs | Pass | `TestWikiSlugPerWorkspaceMigration` (rebuild keeps child-table rows, foreign keys enabled again, the same slug allowed in another workspace but not the same one, no shared files, triggers work), `TestWikiSlugPerWorkspace` (separate files, resolution without a workspace and the ambiguity error, hidden workspaces are not found, update and history only in the given workspace, both resource URI forms, distinguished in search and graph, Web UI chooser page) |
| Review feedback on entity editing | Pass | `TestEntityEditReviewFixes` (pre-existing violations do not block a class change but new ones are refused, CRLF in descriptions is not treated as a change, sync advances `updated_at` only when values change, optimistic locking), `TestGraphEntityEditing` (synonyms containing commas survive a Web save, re-saving the same form records no change, deprecated classes do not change on save) |
| Proposing entities with a project does not hang | Pass | `TestGraphEntityEditing` (registration with `project`; fixes an existing bug that stalled by querying on another connection inside a transaction) |
| Re-importing Turtle does not turn reified statement provenance into facts | Pass | `TestMergeAndTurtleRoundTrip` (importing an export that contains system facts: `rdf:Statement` with `prov:wasDerivedFrom` does not become a fact) |

## Manual checks

- Started the real binary with an empty data directory and confirmed that the startup sync puts the Bootstrap Skills into the graph (`graph_search`) and that the initial ontology (22 classes, 18 properties, version 0) is returned.

## Not done

- Performance with graphs of tens of thousands of statements
- Connection to external triple stores and reasoners (interfaces only)
- OWL / SHACL / SPARQL conformance tests (out of scope, since conformance is not claimed)

---

# Real agent connections

- Date: 2026-12-14
- Server: the installed `.deb` (0.5.0+28.gcfaefd8) and a scratch instance built from this branch, with a **reader** token
- Method: each agent was run non-interactively with a project-local or temporary configuration and asked to call `server_capabilities`, `context_resolve` and `skill_get`. A logging proxy between client and server recorded the JSON-RPC methods and the `initialize` capabilities. LLMs: Claude Code with Sonnet / Haiku, Codex with its default model, Hermes and Pi with a local model (qwen4 class, via the user's own LLM server)

| Agent | MCP connection | Tools seen (reader) | Bootstrap Skills loaded | Skills Extension | Result |
|---|---|---|---|---|---|
| Claude Code 2.1.346 | `.mcp.json`, Streamable HTTP | 40 | `.claude/skills/` | Not declared, not called | Pass |
| Codex 0.177.3 | `mcp_servers.*.url` + `bearer_token_env_var` | 40 | Not checked | Not declared, not called | Pass (see note 1) |
| Hermes 0.23.4 | `config.yaml` `mcp_servers` | 40 | Profile `skills/<category>/` | Not declared, not called | Pass (see note 2) |
| Pi 1.10.0 | `.pi/mcp.json` (`pi mcp add -l`) | 40 | `.pi/skills/` | Not declared, not called | Pass |
| Kiro CLI 3.6.2 | — | — | — | — | **Not verified** (not logged in) |

| Check | Result |
|---|---|
| Claude Code PreToolUse hook (`deploy/mcp-clients/claude-code-pretooluse.py`) with a required prerequisite bound to `builtin/bash` | Pass: `echo hello` was denied; the agent read the prerequisite with `skill_get`, called `prerequisite_ack` with the `context_id` from the deny message, and the retried command ran |
| Hook passes tools without bindings and never gates skill-wiki's own tools | Pass (by hand) |
| `skills/list` / `skills/get` called directly on the server | Pass (11 Skills, `resultType: complete`) |
| Read tools annotated `readOnlyHint` (`context_resolve`, `prerequisite_ack`: `destructiveHint: false`), `openWorldHint: false` | Pass: `…/read_tools_are_annotated_read-only`; Codex then calls them without approval |

Notes:

1. Before the annotations, Codex asked for approval for every skill-wiki tool, and `codex exec` rejected the calls. With the annotations they run; on older servers set `default_tools_approval_mode = "approve"`.
2. Hermes resolves `${VAR}` in MCP headers only from the profile's `.env` or a secret source, not from the shell environment (`hermes mcp test` does read the shell environment).
3. `context_resolve` for "write a Go unit test" recommended unrelated Skills that matched only "go" or "test" (e.g. `ontology-maintenance`). Search accuracy remains backlog item V3.
4. The small local models are not evaluated here; they only drove the agents.
