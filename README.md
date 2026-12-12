# skill-wiki-mcp

A Go MCP server for centrally managing Agent Skills across projects and AI agents (Hermes, Pi, Kiro, etc.) and synthesizing them into a 3-layer LLM Wiki (`Raw Sources` / `Wiki` / `Published Skills`).

## Features
- **MCP over Streamable HTTP** (`github.com/modelcontextprotocol/go-sdk`) + Bearer Token RBAC (`reader` < `contributor` < `editor` < `reviewer` < `publisher` < `admin`)
- **Workspaces** for information separation (personal / corporate / customer …), per-workspace grants, and trusted-agent-only workspaces
- **Knowledge domains** (hierarchy, aliases, multiple domains per skill) and skill types (procedure, troubleshooting, policy, prerequisite, …)
- **Context Resolver** (`context_resolve`): the policies, prerequisites, skills, wiki articles, and experiences for a task, with reasons
- **MCP tool prerequisites** (`skill_resolve_for_tool`, `prerequisite_ack`), policy approval and priority, dependency resolution with cycle detection
- **Experiences**: agents record what they learned; reviewers verify it
- **Ontology & Knowledge Graph**: RDFS classes/properties with governed versioning, knowledge domains as SKOS, facts with provenance (PROV-O), a rule-based reasoner (a subset of OWL 2 RL), SHACL-like validation, Turtle import/export, and graph-aware context resolution
- **70 MCP Tools** (shown per role) + MCP Resources + **Skills Extension SEP-2640** (`skills/list`, `skills/get`, `resources/directory/read`)
- **Bootstrap Skills** embedded in the binary (`skill-wiki-mcp bootstrap-skills -dir .claude/skills`)
- **SQLite WAL + FTS5 `trigram`** full-text search for Japanese & English (Pure Go `modernc.org/sqlite`, `CGO_ENABLED=0`)
- **Transactional LLM Wiki Ingestion** (`ingest_begin`, `ingest_context`, `ingest_commit`, `ingest_abort`) with optimistic revision locking and conflict review queue
- **Git-backed 3-layer storage** (`raw/skills/`, `wiki/`, `published/skills/`)
- **Web Management UI** (`/ui`) built with Go `html/template` + HTMX

## Architecture & Workflow

![System Architecture](docs/diagrams/architecture.png)

![LLM Wiki Workflow](docs/diagrams/workflow.png)

## Download

Pre-built binaries for Linux (`amd64`) and Windows (`amd64`) are available on the [GitHub Releases](https://github.com/babashunsuke/skill-wiki-mcp/releases/latest) page:
- `skill-wiki-mcp_<version>_amd64.deb` (Ubuntu 24.04 / 26.04)
- `skill-wiki-mcp-<version>-linux-amd64.tar.gz`
- `skill-wiki-mcp-<version>-windows-amd64.zip`

### Install on Ubuntu (`.deb`)
```bash
sudo apt install ./skill-wiki-mcp_<version>_amd64.deb
sudo systemctl enable --now skill-wiki-mcp
sudo cat /etc/skill-wiki-mcp/admin-token   # admin token for the MCP client
```
A fresh install creates the first admin token: its hash goes into the config, the token into `/etc/skill-wiki-mcp/admin-token` (root only).
Change `server.listen_addr` first if port 8080 is already in use.
Add more tokens with `skill-wiki-mcp token -id <name> -role <role>`, which prints the token and the entry to paste under `auth.tokens`.
The package installs `/usr/bin/skill-wiki-mcp` and a systemd unit, and creates the `skillwiki` user and `/var/lib/skill-wiki-mcp`.
The service is not started until you enable it.
Step-by-step setup: `/usr/share/skill-wiki-mcp/docs/SETUP.md` ([docs/SETUP.md](docs/SETUP.md)), also shown as `Docs:` in `systemctl status skill-wiki-mcp`.
If startup fails because of a setup mistake (placeholder `token_hash`, port already in use, missing config), the service stops with exit status 78 instead of restarting, and `systemctl status` ends with `setup:` lines that tell you what to fix.
`apt purge` removes the config but keeps `/var/lib/skill-wiki-mcp`, so wiki data is never deleted by the package.

## Quick Start

### Linux (`linux/amd64`)
```bash
CGO_ENABLED=0 GOOS=linux GOARCH=amd64 go build -o skill-wiki-mcp ./cmd/skill-wiki-mcp
./skill-wiki-mcp -config deploy/config.example.yaml
```

### Windows (`windows/amd64`)
```powershell
$env:CGO_ENABLED="0"; $env:GOOS="windows"; $env:GOARCH="amd64"
go build -o skill-wiki-mcp.exe ./cmd/skill-wiki-mcp
.\deploy\start-windows.ps1
```

### Sync Local Skills via CLI (`push`)
```bash
./skill-wiki-mcp push -dir . -project my-app -url http://127.0.0.1:8080/mcp -token "$SKILL_WIKI_TOKEN"
```

### Install Bootstrap Skills for an Agent
```bash
./skill-wiki-mcp bootstrap-skills -dir .claude/skills   # or .agents/skills, .kiro/skills, .pi/skills
```

### Build Release Packages
```bash
VERSION=v0.4.0 ./scripts/package.sh
# Outputs to dist/: skill-wiki-mcp_0.4.0_amd64.deb (needs dpkg-deb),
# skill-wiki-mcp-v0.4.0-linux-amd64.tar.gz and skill-wiki-mcp-v0.4.0-windows-amd64.zip
# Smoke-test the .deb in a clean container:
docker run --rm -v "$PWD/dist:/dist:ro" -v "$PWD/scripts/test-deb.sh:/t.sh:ro" ubuntu:26.04 bash -c 'bash /t.sh /dist/*.deb'
```

See:
- [docs/usage-guide.md](docs/usage-guide.md) — Step-by-step usage guide (Japanese)
- [docs/ARCHITECTURE.md](docs/ARCHITECTURE.md), [docs/MCP_TOOLS.md](docs/MCP_TOOLS.md), [docs/DATABASE_SCHEMA.md](docs/DATABASE_SCHEMA.md), [docs/SECURITY.md](docs/SECURITY.md) — Design and reference (Japanese)
- [docs/SKILLS_EXTENSION.md](docs/SKILLS_EXTENSION.md), [docs/WIKI_SCHEMA.md](docs/WIKI_SCHEMA.md), [docs/AGENT_INTEGRATION.md](docs/AGENT_INTEGRATION.md), [docs/TEST_REPORT.md](docs/TEST_REPORT.md)
- [deploy/caddy/README.md](deploy/caddy/README.md) — One-command Docker Compose / Ubuntu + Caddy deployment
- [deploy/mcp-clients/README.md](deploy/mcp-clients/README.md) — MCP client setup (Hermes, Pi, Kiro)
- [docs/backup-restore.md](docs/backup-restore.md) — Backup and restore instructions

## License

Licensed under the [Apache License, Version 2.0](LICENSE).
