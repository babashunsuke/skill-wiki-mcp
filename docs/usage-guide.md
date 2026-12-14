# `skill-wiki-mcp` usage guide

`skill-wiki-mcp` is an MCP server that manages, in one place, the **Agent Skills (`SKILL.md` and related files)** scattered across projects and AI agents (Hermes, Pi, Kiro, etc.), and organizes and reuses that knowledge following Karpathy's **LLM Wiki approach**.

---

## 1. Overview (three layers)

Data in the server is managed in a Git repository and SQLite, split into three layers.

```mermaid
flowchart LR
    A["AI agent<br/>(Hermes / Pi / Kiro)"] -->|"1. skill_register<br/>(MCP Streamable HTTP)"| B["Raw Sources<br/>raw/skills/ (originals, immutable)"]
    B -->|"2. ingest_begin -> wiki_create/update -> ingest_commit"| C["Wiki<br/>wiki/ + SCHEMA.md + index.md"]
    C -->|"3. Draft general Skills & publisher approval<br/>(skill_publish)"| D["Published Skills<br/>published/skills/"]
    D -->|"skill_search / skill_get / SEP-2640"| A
```

1. **Raw Sources (`raw/skills/`)**: Imported `SKILL.md` files and `scripts/` are stored per version, unchanged.
2. **Wiki (`wiki/`)**: A cross-cutting knowledge base that AI agents build by combining the knowledge of several Skills. Every article records its sources (Skill ID and version).
3. **Published Skills (`published/skills/`)**: Only the general Skills built from the wiki that passed review are published.

---

## 2. Quick start (local)

### Step 1: Build

```bash
CGO_ENABLED=0 GOOS=linux GOARCH=amd64 go build -o skill-wiki-mcp ./cmd/skill-wiki-mcp
```

### Step 2: Prepare a token and the configuration file

`skill-wiki-mcp` stores the SHA-256 hash of each Bearer token in the configuration file (plaintext tokens are not kept in the server configuration).

```bash
# Create a token; prints the token and the entry to paste under auth.tokens
./skill-wiki-mcp token -id admin-1 -role admin -workspaces '*' -trusted
```

Create `config.yaml` (copy [deploy/config.example.yaml](../deploy/config.example.yaml) and edit it):

```yaml
server:
  listen_addr: "127.0.0.1:8080"   # with Tailscale, use the Tailscale IP
  data_dir: "./data"
  git_enabled: true

auth:
  allow_anonymous_readonly: false
  tokens:
    - id: "admin-1"
      name: "my-admin"
      token_hash: "<the 64-character SHA-256 hash printed above>"
      role: "admin"               # reader / contributor / editor / reviewer / publisher / admin
      workspaces: ["*"]
      trusted_environment: true
```

### Step 3: Start the server and check it

```bash
./skill-wiki-mcp -config config.yaml
```

From another terminal, check the health endpoint:

```bash
curl http://127.0.0.1:8080/healthz
# => {"status":"ok"}
```

---

## 3. Production (Ubuntu + systemd + Tailscale)

To install as a resident service on an Ubuntu server, you can use the bundled script:

```bash
sudo ./deploy/install.sh
skill-wiki-mcp token -id admin-1 -role admin -workspaces '*' -trusted   # prints the token and the entry to paste
sudoedit /etc/skill-wiki-mcp/config.yaml    # set listen_addr and token_hash
sudo systemctl enable --now skill-wiki-mcp
sudo systemctl status skill-wiki-mcp
```

With the `.deb`, an admin token is created at install (`/etc/skill-wiki-mcp/admin-token`). The steps are in [SETUP.md](SETUP.md), which the `Docs:` line of `systemctl status` also points to. When startup fails because of a configuration mistake — `token_hash` left at the placeholder, the port in use, a missing configuration file — the service does not restart in a loop: it stops with exit code 78, and the end of `systemctl status` shows how to fix it in lines starting with `setup:`.

> [!TIP]
> For security, avoid exposing the server directly to the internet; bind it to a private IP reached through Tailscale / Headscale.

---

## 4. Connecting from AI agents (Hermes / Pi / Kiro)

### MCP client configuration

Register the Streamable HTTP endpoint and the Bearer token in the client's MCP configuration.

```json
{
  "mcpServers": {
    "skill-wiki": {
      "type": "http",
      "url": "http://127.0.0.1:8080/mcp",
      "headers": {
        "Authorization": "Bearer ${SKILL_WIKI_TOKEN}"
      }
    }
  }
}
```

### Installing the agent meta-Skills (recommended)

Put the Bootstrap Skills in the agent's skills directory (`.agents/skills/`, `.claude/skills/`, `.pi/skills/`, `.kiro/skills/`, etc.) so the agent knows the procedures. They are embedded in the binary and can be written out with:

```bash
./skill-wiki-mcp bootstrap-skills -dir .claude/skills
```

- [skill-wiki-context](../bootstrap-skills/skill-wiki-context/SKILL.md): fetch policies, prerequisites and needed knowledge at the start of a task
- [skill-wiki-discovery](../bootstrap-skills/skill-wiki-discovery/SKILL.md): search and fetch the needed Skills step by step
- [skill-wiki-tool-preparation](../bootstrap-skills/skill-wiki-tool-preparation/SKILL.md): checks before using other MCP tools
- [skill-wiki-experience](../bootstrap-skills/skill-wiki-experience/SKILL.md): record task experience
- [skill-wiki-ingest](../bootstrap-skills/skill-wiki-ingest/SKILL.md): register local `SKILL.md` files and build the wiki (for administrators)
- [skill-wiki-maintenance](../bootstrap-skills/skill-wiki-maintenance/SKILL.md): check and improve wiki consistency (for administrators)
- [semantic-context-resolution](../bootstrap-skills/semantic-context-resolution/SKILL.md): context resolution using the graph
- [knowledge-graph-query](../bootstrap-skills/knowledge-graph-query/SKILL.md): explore relations between technologies, Skills, tools and failures
- [ontology-discovery](../bootstrap-skills/ontology-discovery/SKILL.md): find the classes and properties to use
- [ontology-ingest](../bootstrap-skills/ontology-ingest/SKILL.md): extract and propose facts from articles and Skills (for curators)
- [ontology-maintenance](../bootstrap-skills/ontology-maintenance/SKILL.md): propose, review and publish ontology changes and check quality (for curators)

The same Skills are also registered and published in the `skill-wiki` project of the `default` workspace when the server starts. See [AGENT_INTEGRATION.md](AGENT_INTEGRATION.md) for details.

---

## 5. Basic use (example instructions to an agent)

### 1. Register a project's Skills
Tell the agent something like:
> "Register the Skills in `.agents/skills/` and `.claude/skills/` of this repository in `skill-wiki` under the project name `my-app`."

The agent calls `skill_register` and sends `SKILL.md` along with `scripts/`, `references/` and so on to the server (anything containing private keys or API keys is blocked automatically).

### 2. Turn the collected knowledge into a wiki
> "Review the registered `my-app` Skills and integrate them into the `skill-wiki` wiki."

The agent updates the wiki safely with this transactional flow:
1. `ingest_begin` starts a session and returns the `SCHEMA.md` rules
2. `ingest_context` returns the target Skills and the related existing articles
3. `wiki_create` / `wiki_update` stage articles (not applied yet)
4. `ingest_commit` applies everything and commits to Git (`ingest_abort` discards an interrupted session)

### 3. Search and reuse from another project
> "Search `skill-wiki` for the `systemd` deployment procedure and tell me."

The agent first checks summaries with `skill_search` / `wiki_search`, then reads only what it needs with `skill_get` / `wiki_read` / `skill_read_file` (to keep context use low).

### 4. New versions, publishing, rollback
- **New version**: `skill_update` with `contributor` or higher (old versions stay in `raw/`)
- **Publish**: `skill_publish` with `publisher` or higher (`target_status: "published"` publishes to `published/skills/`)
- **Roll back**: `skill_rollback` with `publisher` or higher

---

## 6. Web admin UI (`/ui`)

From a browser (or any tool that can send an `Authorization: Bearer <token>` header) you can use these pages:

| Path | Purpose |
| :--- | :--- |
| `/ui` | Server status, Git commit, counts per project / category, drafts awaiting review |
| `/ui/skills` | Skill list, full-text search, filtering by project / category |
| `/ui/skills/{id}` | View `SKILL.md`, origin, version history, publish / unpublish (`publisher`) |
| `/ui/wiki` | Wiki article search and list |
| `/ui/wiki/{slug}` | Wiki article, links to source Skills and related articles. Use `?workspace=` outside the default workspace. If the same slug exists in several readable workspaces, a page to choose one is shown |
| `/ui/conflicts` | Consistency check results such as conflicts and broken links |

---

## 7. Permissions (RBAC) at a glance

| Role | Search / read (`skill_search`, `wiki_read`, ...) | Register / ingest (`skill_register`, `ingest_*`, ...) | Publish / roll back (`skill_publish`, `skill_rollback`) |
| :--- | :---: | :---: | :---: |
| `reader` | ✓ (allowed scope only) | – | – |
| `contributor` | ✓ | Register Skills and experiences | – |
| `editor` | ✓ | ✓ (wiki and ingest too) | – |
| `reviewer` | ✓ | ✓ | – (approves policies and experiences) |
| `publisher` | ✓ | ✓ | ✓ |
| `admin` | ✓ | ✓ | ✓ (and workspace management) |

All rights apply only within the workspaces and projects the token is allowed. See [SECURITY.md](SECURITY.md) for details.
