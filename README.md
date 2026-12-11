# skill-wiki-mcp

A Go MCP server for centrally managing Agent Skills across projects and AI agents (Hermes, Pi, Kiro, etc.) and synthesizing them into a 3-layer LLM Wiki (`Raw Sources` / `Wiki` / `Published Skills`).

## Features
- **MCP over Streamable HTTP** (`github.com/modelcontextprotocol/go-sdk`) + Bearer Token RBAC (`readonly`, `editor`, `admin`) & project ACLs
- **22 MCP Tools + MCP Resources + SEP-2640 (`io.modelcontextprotocol/skills`)**
- **SQLite WAL + FTS5 `trigram`** full-text search for Japanese & English (Pure Go `modernc.org/sqlite`, `CGO_ENABLED=0`)
- **Transactional LLM Wiki Ingestion** (`ingest_begin`, `ingest_context`, `ingest_commit`, `ingest_abort`) with optimistic revision locking and conflict review queue
- **Git-backed 3-layer storage** (`raw/skills/`, `wiki/`, `published/skills/`)
- **Web Management UI** (`/ui`) built with Go `html/template` + HTMX

## Quick Start

```bash
# Build
CGO_ENABLED=0 GOOS=linux GOARCH=amd64 go build -o skill-wiki-mcp ./cmd/skill-wiki-mcp

# Run with config
./skill-wiki-mcp -config deploy/config.example.yaml
```

See:
- [docs/usage-guide.md](docs/usage-guide.md) — Step-by-step usage guide (Japanese)
- [deploy/mcp-clients/README.md](deploy/mcp-clients/README.md) — MCP client setup (Hermes, Pi, Kiro)
- [docs/backup-restore.md](docs/backup-restore.md) — Backup and restore instructions

## License

Licensed under the [Apache License, Version 2.0](LICENSE).
