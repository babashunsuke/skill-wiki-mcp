# skill-wiki-mcp

A Go MCP server for centrally managing Agent Skills across projects and AI agents (Hermes, Pi, Kiro, etc.) and synthesizing them into a 3-layer LLM Wiki (`Raw Sources` / `Wiki` / `Published Skills`).

## Features
- **MCP over Streamable HTTP** (`github.com/modelcontextprotocol/go-sdk`) + Bearer Token RBAC (`readonly`, `editor`, `admin`) & project ACLs
- **22 MCP Tools + MCP Resources + SEP-2640 (`io.modelcontextprotocol/skills`)**
- **SQLite WAL + FTS5 `trigram`** full-text search for Japanese & English (Pure Go `modernc.org/sqlite`, `CGO_ENABLED=0`)
- **Transactional LLM Wiki Ingestion** (`ingest_begin`, `ingest_context`, `ingest_commit`, `ingest_abort`) with optimistic revision locking and conflict review queue
- **Git-backed 3-layer storage** (`raw/skills/`, `wiki/`, `published/skills/`)
- **Web Management UI** (`/ui`) built with Go `html/template` + HTMX

## Architecture & Workflow

![System Architecture](docs/diagrams/architecture.png)

![LLM Wiki Workflow](docs/diagrams/workflow.png)

## Download

Pre-built binaries for Linux (`amd64`) and Windows (`amd64`) are available on the [GitHub Releases](https://github.com/babashunsuke/skill-wiki-mcp/releases/latest) page:
- `skill-wiki-mcp-<version>-linux-amd64.tar.gz`
- `skill-wiki-mcp-<version>-windows-amd64.zip`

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

### Build Release Packages
```bash
VERSION=v0.4.0 ./scripts/package.sh
# Outputs dist/skill-wiki-mcp-v0.4.0-linux-amd64.tar.gz and dist/skill-wiki-mcp-v0.4.0-windows-amd64.zip
```

See:
- [docs/usage-guide.md](docs/usage-guide.md) — Step-by-step usage guide (Japanese)
- [deploy/caddy/README.md](deploy/caddy/README.md) — One-command Docker Compose / Ubuntu + Caddy deployment
- [deploy/mcp-clients/README.md](deploy/mcp-clients/README.md) — MCP client setup (Hermes, Pi, Kiro)
- [docs/backup-restore.md](docs/backup-restore.md) — Backup and restore instructions

## License

Licensed under the [Apache License, Version 2.0](LICENSE).
