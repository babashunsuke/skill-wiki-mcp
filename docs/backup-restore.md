# Backup and Restore Guide

`skill-wiki-mcp` stores all state in `DATA_DIR` (default `/var/lib/skill-wiki-mcp`):
- `db/skill-wiki.db` (SQLite WAL database)
- `repo/` (Git repository containing `SCHEMA.md`, `index.md`, `changelog.md`, `raw/`, `wiki/`, and `published/`)

## Online Backup

```bash
BACKUP_DIR="/var/backups/skill-wiki-mcp/$(date +%Y%m%d-%H%M%S)"
mkdir -p "$BACKUP_DIR"

# 1. Consistent SQLite online backup
sqlite3 /var/lib/skill-wiki-mcp/db/skill-wiki.db ".backup '$BACKUP_DIR/skill-wiki.db'"

# 2. Archive Git repository
tar -C /var/lib/skill-wiki-mcp -czf "$BACKUP_DIR/repo.tar.gz" repo
```

## Restore

```bash
sudo systemctl stop skill-wiki-mcp
cp "$BACKUP_DIR/skill-wiki.db" /var/lib/skill-wiki-mcp/db/skill-wiki.db
rm -rf /var/lib/skill-wiki-mcp/repo
tar -C /var/lib/skill-wiki-mcp -xzf "$BACKUP_DIR/repo.tar.gz"
sudo chown -R skillwiki:skillwiki /var/lib/skill-wiki-mcp
sudo systemctl start skill-wiki-mcp
```
