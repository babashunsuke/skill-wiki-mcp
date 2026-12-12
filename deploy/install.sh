#!/usr/bin/env bash
set -euo pipefail

# Build and install skill-wiki-mcp for Ubuntu Linux amd64.
BIN_DIR="/usr/local/bin"
CONF_DIR="/etc/skill-wiki-mcp"
DATA_DIR="/var/lib/skill-wiki-mcp"
SERVICE_FILE="/etc/systemd/system/skill-wiki-mcp.service"

echo "Building skill-wiki-mcp (linux/amd64, CGO_ENABLED=0)..."
CGO_ENABLED=0 GOOS=linux GOARCH=amd64 go build -o /tmp/skill-wiki-mcp ./cmd/skill-wiki-mcp

if ! id -u skillwiki >/dev/null 2>&1; then
  sudo useradd --system --home-dir "$DATA_DIR" --shell /usr/sbin/nologin skillwiki
fi

sudo install -m 0755 /tmp/skill-wiki-mcp "$BIN_DIR/skill-wiki-mcp"
sudo mkdir -p "$CONF_DIR" "$DATA_DIR"
sudo chown -R skillwiki:skillwiki "$DATA_DIR"

if [ ! -f "$CONF_DIR/config.yaml" ]; then
  sudo cp deploy/config.example.yaml "$CONF_DIR/config.yaml"
  sudo chmod 0640 "$CONF_DIR/config.yaml"
  sudo chown root:skillwiki "$CONF_DIR/config.yaml"
  echo "Created $CONF_DIR/config.yaml — set token_hash before starting:"
  echo "  skill-wiki-mcp token -id admin-1 -role admin -workspaces '*' -trusted"
fi

sudo cp deploy/skill-wiki-mcp.service "$SERVICE_FILE"
sudo systemctl daemon-reload
echo "Installed. Run: sudo systemctl enable --now skill-wiki-mcp"
