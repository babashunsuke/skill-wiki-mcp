#!/usr/bin/env bash
set -euo pipefail

# One-shot setup for skill-wiki-mcp + Caddy on Ubuntu Linux (amd64).
ROOT_DIR="$(cd "$(dirname "$0")/../.." && pwd)"
cd "$ROOT_DIR"

DOMAIN="${1:-:80}"

echo "[1/3] Installing skill-wiki-mcp..."
bash deploy/install.sh

echo "[2/3] Installing Caddy..."
if ! command -v caddy >/dev/null 2>&1; then
  sudo apt-get update
  sudo apt-get install -y debian-keyring debian-archive-keyring apt-transport-https curl
  curl -1sLf 'https://dl.cloudsmith.io/public/caddy/stable/gpg.key' | sudo gpg --dearmor -o /usr/share/keyrings/caddy-stable-archive-keyring.gpg
  curl -1sLf 'https://dl.cloudsmith.io/public/caddy/stable/debian.deb.tar.txt' | sudo tee /etc/apt/sources.list.d/caddy-stable.list >/dev/null
  sudo apt-get update
  sudo apt-get install -y caddy
fi

echo "[3/3] Configuring Caddy for domain: $DOMAIN"
sudo sed "s|{\$SKILL_WIKI_DOMAIN::80}|$DOMAIN|g" deploy/caddy/Caddyfile.systemd | sudo tee /etc/caddy/Caddyfile >/dev/null

sudo systemctl enable --now skill-wiki-mcp
sudo systemctl reload caddy || sudo systemctl restart caddy

echo ""
echo "Done!"
echo "1. Edit /etc/skill-wiki-mcp/config.yaml to set your auth.tokens hashes."
echo "2. Restart service: sudo systemctl restart skill-wiki-mcp"
echo "3. Endpoint: http(s)://${DOMAIN#:}/mcp"
