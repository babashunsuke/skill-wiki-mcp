#!/usr/bin/env bash
set -euo pipefail

# Install the .deb on a host with systemd and check that the unit runs.
# Usage: sudo scripts/test-deb-systemd.sh path/to/skill-wiki-mcp_*.deb
DEB="$1"
export DEBIAN_FRONTEND=noninteractive

apt-get install -y -qq "$DEB" >/dev/null
systemd-analyze verify /usr/lib/systemd/system/skill-wiki-mcp.service
! systemctl is-enabled --quiet skill-wiki-mcp || { echo "FAIL: enabled on first install"; exit 1; }

hash="$(printf '%s' test-token | sha256sum | cut -d' ' -f1)"
sed -i "s/REPLACE_WITH_SHA256_HEX/$hash/" /etc/skill-wiki-mcp/config.yaml
systemctl enable --now skill-wiki-mcp

for _ in $(seq 1 50); do
  curl -s -o /dev/null http://127.0.0.1:8080/ && break
  sleep 0.2
done
code="$(curl -s -o /dev/null -w '%{http_code}' -X POST http://127.0.0.1:8080/mcp)"
[ "$code" = "401" ] || { journalctl -u skill-wiki-mcp --no-pager; echo "FAIL: /mcp returned $code"; exit 1; }

# Upgrade path: reinstall must keep the service running.
apt-get install -y -qq --reinstall -o Dpkg::Options::=--force-confold "$DEB" >/dev/null
systemctl is-active --quiet skill-wiki-mcp || { journalctl -u skill-wiki-mcp --no-pager; echo "FAIL: not running after upgrade"; exit 1; }

apt-get remove -y -qq skill-wiki-mcp >/dev/null
! systemctl is-active --quiet skill-wiki-mcp || { echo "FAIL: still running after remove"; exit 1; }
echo "OK: systemd install/start/upgrade/remove"
