# BACKLOG — open items

Updated: 2026-12-14 / Target: `main` 8dc0765 (v0.6.0) + real agent checks

This collects the "not verified", "not implemented" and "known limitation" notes spread across the documents, plus improvements noticed during implementation. See the linked documents for details.

Priority: **High** = affects use or safety / **Medium** = operations or quality improvement / **Low** = future extension

## 1. Verification (not done for lack of a real environment)

| # | Item | Priority | Reference |
|---|---|---|---|
| V1 | Remaining agent checks: **Kiro** (not logged in on the test machine); Codex's Skills directory; startup initialization and pre-tool-use hooks in Codex, Hermes and Pi. **Claude Code, Codex, Hermes and Pi connect** and Claude Code's PreToolUse hook is verified (2026-12-14, see below) | High | [AGENT_INTEGRATION.md](AGENT_INTEGRATION.md) |
| V2 | Use of the Skills Extension (`skills/list` / `skills/get`) from a real client. As of 2026-12-14 none of Claude Code, Codex, Hermes and Pi declares or calls it (they use `skill_list` / `skill_get`); the server side works when called directly. Re-check when clients add support | Medium | [SKILLS_EXTENSION.md](SKILLS_EXTENSION.md) |
| V3 | Accuracy of Skill search, tool selection and `context_resolve` with small local LLMs (7B–14B class). Seen in the agent checks: `context_resolve` recommends Skills that match only short words such as "go" or "test" | High | [TEST_REPORT.md](TEST_REPORT.md) |
| V4 | How well small local LLMs use the graph tools (`graph_*`, `ontology_*`) | Medium | [TEST_REPORT.md](TEST_REPORT.md) |
| V5 | Following changes in the Skills Extension spec from Beta to Final | Medium | [SKILLS_EXTENSION.md](SKILLS_EXTENSION.md) |

### Confirmed with real agents (2026-12-14)

- Claude Code 2.1.346, Codex 0.177.3, Hermes 0.23.4 and Pi 1.10.0 connect with a reader token, see 40 tools, and call `server_capabilities`, `context_resolve` and `skill_get`. Bootstrap Skills load from `.claude/skills/`, the Hermes profile's `skills/` and `.pi/skills/`
- Claude Code PreToolUse hook (`deploy/mcp-clients/claude-code-pretooluse.py`) denies a call until the bound prerequisite is acknowledged
- Read tools carry `readOnlyHint`, so Codex calls them without asking for approval
- Details: [TEST_REPORT.md](TEST_REPORT.md) "Real agent connections"

### Confirmed on a real machine (2026-12-13, Ubuntu, `.deb` 0.5.0+28.gcfaefd8)

- Fresh `.deb` install and reinstall over an existing one (including replacing the configuration file), startup under systemd, and the admin token created at install
- On configuration mistakes (`token_hash` left at the placeholder, port in use), `systemctl status` shows `setup:` hints and the service stops with exit code 78
- From Claude Code (Streamable HTTP, user scope): `server_capabilities`, `skill_list`, `skill_register`, `skill_search` (Japanese query) and `skill_publish`
- A reader token sees only the 40 read tools; write tools are rejected with `unknown tool` even when called directly
- `server_capabilities` and `-version` show the built version (`git describe`)

## 2. Missing tests

| # | Item | Priority | Reference |
|---|---|---|---|
| T1 | End-to-end test of source update → stale detection → re-ingest | Medium | [TEST_REPORT.md](TEST_REPORT.md) |
| T2 | End-to-end test of restoring from a backup | Medium | [backup-restore.md](backup-restore.md) |
| T3 | Dedicated test for `ingest_status` | Low | [TEST_REPORT.md](TEST_REPORT.md) |
| T4 | Performance with large data (thousands of Skills, tens to hundreds of thousands of graph statements) | Medium | [TEST_REPORT.md](TEST_REPORT.md), [KNOWLEDGE_GRAPH_DESIGN.md](KNOWLEDGE_GRAPH_DESIGN.md) §8 |

## 3. Known limitations (features)

### Knowledge model

| # | Item | Priority | Reference |
|---|---|---|---|
| K1 | ~~Wiki article slugs are unique across all workspaces~~ **Resolved**: unique per workspace (migration 006; files are also stored per workspace) | — | [DATABASE_SCHEMA.md](DATABASE_SCHEMA.md) |
| K2 | No automatic wiki generation by a server-side LLM (by design, the connected agent does the extraction) | Low | [IMPLEMENTATION_PLAN.md](IMPLEMENTATION_PLAN.md) §7 |
| K3 | No down migrations (to roll back, restore from a backup) | Low | [DATABASE_SCHEMA.md](DATABASE_SCHEMA.md) |
| K4 | Skills Extension change notifications (`notifications/...`) are not implemented because the spec does not define them | Low | [SKILLS_EXTENSION.md](SKILLS_EXTENSION.md) |

### Ontology / Knowledge Graph

| # | Item | Priority | Reference |
|---|---|---|---|
| G1 | ~~System graph sync lags by up to 10 minutes~~ **Resolved**: triggers record changes, and the workspace is rebuilt before the next read (migration 005) | — | [KNOWLEDGE_GRAPH_DESIGN.md](KNOWLEDGE_GRAPH_DESIGN.md) §1 |
| G2 | ~~Review permission is per workspace~~ **Resolved**: reviewer permission is checked in every project a change touches (facts, entities, merges, synonyms; both MCP and Web UI) | — | [KNOWLEDGE_GRAPH_DESIGN.md](KNOWLEDGE_GRAPH_DESIGN.md) §3 |
| G3 | ~~Entities cannot be edited directly or created on their own~~ **Resolved**: `graph_create_entity`, `graph_update_entity`, and an edit form on the Web UI entity page | — | [KNOWLEDGE_GRAPH_DESIGN.md](KNOWLEDGE_GRAPH_DESIGN.md) §2 |
| G4 | Inference covers only symmetric, transitive and inverse properties (a subset of OWL 2 RL rules). No class inference | Low | [ONTOLOGY_DESIGN.md](ONTOLOGY_DESIGN.md) §7 |
| G5 | `graph_query` supports BGP only. No SPARQL (OPTIONAL / UNION / FILTER / property paths) and no endpoint | Low | [ONTOLOGY_DESIGN.md](ONTOLOGY_DESIGN.md) §1 |
| G6 | Validation is SHACL-like. SHACL shapes graphs are not read | Low | [ONTOLOGY_DESIGN.md](ONTOLOGY_DESIGN.md) §8 |
| G7 | SKOS is export only. Domains cannot be imported from Turtle | Low | [ONTOLOGY_DESIGN.md](ONTOLOGY_DESIGN.md) §1 |
| G8 | Turtle anonymous blank nodes `[ ]` and collections `( )` cannot be parsed | Low | [KNOWLEDGE_GRAPH_DESIGN.md](KNOWLEDGE_GRAPH_DESIGN.md) §7 |
| G9 | The graph is loaded into memory per workspace. Large scale needs an external triple store (only the `GraphBackend` interface exists) | Low | [KNOWLEDGE_GRAPH_DESIGN.md](KNOWLEDGE_GRAPH_DESIGN.md) §8 |
| G10 | No connection to an external reasoner (only the `ontology.Reasoner` interface) | Low | [ONTOLOGY_DESIGN.md](ONTOLOGY_DESIGN.md) §7 |
| G11 | Wildcard (`*`, `prefix*`) tool associations are not mapped into the graph | Low | [KNOWLEDGE_GRAPH_DESIGN.md](KNOWLEDGE_GRAPH_DESIGN.md) §1 |

## 4. Operations and build

| # | Item | Priority | Reference |
|---|---|---|---|
| O1 | GitHub Actions shows Node.js 20 deprecation warnings (`actions/checkout@v4` and others). Update when new major versions are released | Low | `.github/workflows/` |
| O2 | The Web UI loads htmx from unpkg. Closed networks need it bundled | Low | `internal/web/web.go` |
| O3 | ~~The latest GitHub release is still v0.5.0, with no `.deb` attached~~ **Resolved**: v0.6.0 released with the `.deb`, tar.gz, zip and checksums (the release workflow runs on `v*` tags) | — | `.github/workflows/release.yml` |
| O4 | `/ui/` (with a trailing slash) returns 404. `/ui` works | Low | `internal/web/web.go` |
| O5 | Adding or removing even one token requires editing the configuration file and restarting (`skill-wiki-mcp token` only prints the entry to paste) | Low | [SETUP.md](SETUP.md) |
| O6 | ~~Initial setup is hard to follow~~ **Resolved**: `setup:` hints in `systemctl status` on startup failure (PR #10); admin token created at install, and `skill-wiki-mcp token` (PR #11) | — | [SETUP.md](SETUP.md) |
| O7 | ~~The version is always shown as `0.5.0`~~ **Resolved**: shows the `git describe` of the build, and adds `-version` (PR #13) | — | — |

## Suggested order

1. **V1** (Kiro, and hooks in the other agents) and **V3** (search accuracy)
2. **T1, T2**, then V2 once clients support the Skills Extension
3. The remaining low-priority items
