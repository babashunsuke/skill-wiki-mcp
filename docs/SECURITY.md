# SECURITY

## 1. Authentication

- `Authorization: Bearer <token>`. The configuration file holds only the SHA-256 hash (`token_hash`). Specifying a plaintext `token` is deprecated.
- The server does not start while a hash is still the placeholder.
- The Web UI logs in with a token and uses a signed session cookie and a CSRF token (`auth.session_secret`).

## 2. Authorization (RBAC)

| Role | What it can do |
|---|---|
| `reader` (= `readonly`) | Search and read what it can see, resolve context, record prerequisites |
| `contributor` | Register Skills and experiences, add new Skill versions |
| `editor` | Create and update wiki articles, run wiki ingestion, manage domains, classify Skills |
| `reviewer` | Approve policies and prerequisites, review experiences, change approved policies |
| `publisher` | Publish and roll back Skills |
| `admin` | Create and change workspaces, operate other tokens' ingest sessions |

- Permissions are determined by workspace × project × role. In addition to a token's `role` / `workspaces` / `projects`, `grants` can give a different role per workspace.
- `tools/list` shows only the tools available at the token's highest role. Each tool also checks, on every call, that the caller has the required role in the target workspace / project.
- Policies and prerequisites have no effect until a reviewer other than the author approves them (except admin, nobody can approve a version they registered). After approval, nobody but a reviewer can change their conditions. Registering a new version puts it back into pending approval.

## 3. Isolation

- Skills, wiki articles, experiences, counts, relations and candidates from another workspace are never returned. For an object the caller has no permission for, the response is the same as "not found" (existence is not leaked).
- A workspace with `require_trusted_agent: true` is visible only to tokens with `trusted_environment: true`. This keeps business information away from LLM / agent environments that are not approved. Set `trusted_environment` only on tokens dedicated to agents running in such an environment.
- A wiki article can cite only Skills in the same workspace. An ingest session is also fixed to one workspace.
- `index.md` / `changelog.md` are rebuilt with the caller's permissions before being returned. Files in the Git repository (which include every workspace) should be handled only by administrators with access to the repository.
- The Web UI's workspace selection lives only in the URL query. It does not affect the agent's context.

### Knowledge Graph and ontology

- Graph reads (search, neighbors, paths, queries, explanations, export, counts, impact analysis, Web UI) are computed on a `GraphView` filtered by the caller's ACL. A fact is returned only when both its subject and object are visible.
- **An inferred result is returned only when all the facts it rests on are visible.** Inference through a hidden entity never reveals that entity's existence.
- Facts cannot cross workspaces. Individual proposals (merges, synonyms) belong to a workspace and are not even listed from other workspaces.
- The ontology (classes and properties) is a vocabulary shared by all workspaces and contains no data. Reviewing and publishing changes to it requires reviewer / publisher permission on the `*` workspace.
- **Graph relations (`governedBy`, `requiresBefore`, etc.) and inference are never grounds for authorization.** Policies and prerequisites to follow are evaluated by explicit rules (approval state, conditions, validity period, priority). The graph never adds policies or prerequisites.
- The open-world assumption is kept separate from permission. Something missing from the graph is not false, but anything not explicitly permitted is not permitted.
- Validation (SHACL-like) checks data quality; it is not access control.
- A proposer cannot approve their own proposals or facts (except admin).
- A review requires reviewer permission in every project the change touches (the subject and object of a fact, the other side of pending facts of a rejected entity, the targets of a merge or synonym). A reviewer for only some projects of a workspace cannot approve or reject changes involving other projects. Denial reasons never name projects.

## 4. Input safety

- **Paths:** `..`, absolute paths, drive letters and control characters are rejected. Symbolic links are not followed.
- **Size:** There are per-file and per-Skill limits (`max_file_size_bytes`, `max_skill_size_bytes`). Skills Extension delivery omits Skills over the spec's limits (512 resources, 16 MiB).
- **Secrets:** Registering or updating a Skill, creating or updating a wiki article, and registering an experience are rejected when a string shaped like a private key, API key or similar is detected.
- **Turtle:** Input is limited to 8 MiB and 5,000 triples. Unknown vocabulary is not imported but returned as a list. Everything imported becomes a proposal (unapproved).
- **Scripts:** The server never runs Skill scripts. `skill_get` returns a `trust_notice` so that fetched Skills are treated as untrusted input.

## 5. Relation to other MCP servers

`skill_resolve_for_tool` and `prerequisite_ack` are **advisory**. This server cannot stop calls to other MCP servers. If enforcement is needed, check `ready` from `skill_resolve_for_tool` in an agent-side pre-tool-use hook or in an MCP gateway.

## 6. Audit

Registration, updates, publishing, approvals, classification, workspace / domain changes, wiki ingestion, experience registration and review, and prerequisite records are written to `audit_logs` (Audit in the Web UI).

## 7. Operational notes

- Listen only on localhost or on a private network such as Tailscale. If you expose the server, terminate TLS in front of it (`deploy/caddy`).
- Backups need both the database and the repository ([backup-restore.md](backup-restore.md)).
