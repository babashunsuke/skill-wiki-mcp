#!/usr/bin/env bash
set -euo pipefail

# Install the .deb on a host with systemd and check that the unit runs.
# Usage: sudo scripts/test-deb-systemd.sh path/to/skill-wiki-mcp_*.deb
DEB="$1"
export DEBIAN_FRONTEND=noninteractive

apt-get install -y -qq "$DEB" >/dev/null
systemd-analyze verify /usr/lib/systemd/system/skill-wiki-mcp.service
! systemctl is-enabled --quiet skill-wiki-mcp || { echo "FAIL: enabled on first install"; exit 1; }

# The first admin token is created on install, so the unit starts as shipped.
token="$(tr -d '[:space:]' < /etc/skill-wiki-mcp/admin-token)"
systemctl enable --now skill-wiki-mcp

for _ in $(seq 1 50); do
  curl -s -o /dev/null http://127.0.0.1:8080/ && break
  sleep 0.2
done
code="$(curl -s -o /dev/null -w '%{http_code}' -X POST http://127.0.0.1:8080/mcp)"
[ "$code" = "401" ] || { journalctl -u skill-wiki-mcp --no-pager; echo "FAIL: /mcp returned $code"; exit 1; }
code="$(curl -s -o /dev/null -w '%{http_code}' -X POST http://127.0.0.1:8080/mcp \
  -H "Authorization: Bearer $token" -H 'Content-Type: application/json' \
  -H 'Accept: application/json, text/event-stream' \
  -d '{"jsonrpc":"2.0","id":1,"method":"initialize","params":{"protocolVersion":"2025-06-18","capabilities":{},"clientInfo":{"name":"deb-test","version":"0"}}}')"
[ "$code" = "200" ] || { journalctl -u skill-wiki-mcp --no-pager; echo "FAIL: initialize with the admin token returned $code"; exit 1; }

# A setup mistake stops the unit with exit 78 and setup steps, without restarting.
cp /etc/skill-wiki-mcp/config.yaml /tmp/good-config.yaml
sed -i 's/token_hash: "[0-9a-f]*"/token_hash: "REPLACE_WITH_SHA256_HEX"/' /etc/skill-wiki-mcp/config.yaml
systemctl restart skill-wiki-mcp || true
sleep 7   # longer than RestartSec: a restart loop would show as activating
[ "$(systemctl show -p ExecMainStatus --value skill-wiki-mcp)" = 78 ] || { journalctl -u skill-wiki-mcp --no-pager; echo "FAIL: want exit status 78"; exit 1; }
[ "$(systemctl is-active skill-wiki-mcp)" = failed ] || { echo "FAIL: unit must stay failed, not restart"; exit 1; }
journalctl -u skill-wiki-mcp --no-pager | grep -q 'setup: ' || { echo "FAIL: no setup steps in the journal"; exit 1; }
cp /tmp/good-config.yaml /etc/skill-wiki-mcp/config.yaml
systemctl restart skill-wiki-mcp
sleep 1

# Upgrade path: reinstall must keep the service running.
apt-get install -y -qq --reinstall -o Dpkg::Options::=--force-confold "$DEB" >/dev/null
systemctl is-active --quiet skill-wiki-mcp || { journalctl -u skill-wiki-mcp --no-pager; echo "FAIL: not running after upgrade"; exit 1; }

apt-get remove -y -qq skill-wiki-mcp >/dev/null
! systemctl is-active --quiet skill-wiki-mcp || { echo "FAIL: still running after remove"; exit 1; }
echo "OK: systemd install/start/upgrade/remove"
