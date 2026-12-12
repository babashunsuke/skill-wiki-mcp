#!/usr/bin/env bash
set -euo pipefail

# Smoke-test the .deb inside a clean Ubuntu container (no systemd).
# Usage: scripts/test-deb.sh path/to/skill-wiki-mcp_*.deb
DEB="$1"
export DEBIAN_FRONTEND=noninteractive

fail() { echo "FAIL: $*" >&2; exit 1; }

. /etc/os-release
echo "== $PRETTY_NAME"

apt-get update -qq
apt-get install -y -qq curl >/dev/null
apt-get install -y -qq "$DEB" >/dev/null

echo "== installed files"
dpkg -L skill-wiki-mcp | grep -E '^/(usr/bin|usr/lib/systemd|etc)/' 
id skillwiki
[ "$(stat -c '%U:%G %a' /etc/skill-wiki-mcp/config.yaml)" = "root:skillwiki 640" ] || fail "config.yaml permissions"
[ "$(stat -c '%U:%G' /var/lib/skill-wiki-mcp)" = "skillwiki:skillwiki" ] || fail "data dir owner"
grep -q '^ExecStart=/usr/bin/skill-wiki-mcp ' /usr/lib/systemd/system/skill-wiki-mcp.service || fail "unit ExecStart"

echo "== admin token created on first install"
TOKEN_FILE=/etc/skill-wiki-mcp/admin-token
[ "$(stat -c '%U:%G %a' "$TOKEN_FILE")" = "root:root 600" ] || fail "admin-token permissions"
token="$(tr -d '[:space:]' < "$TOKEN_FILE")"
[[ "$token" =~ ^[0-9a-f]{64}$ ]] || fail "admin-token is not a 64-character hex token"
hash="$(printf '%s' "$token" | sha256sum | cut -d' ' -f1)"
grep -q "token_hash: \"$hash\"" /etc/skill-wiki-mcp/config.yaml || fail "admin token hash not written to config.yaml"
! grep -q REPLACE_WITH_SHA256_HEX /etc/skill-wiki-mcp/config.yaml || fail "placeholder left in config.yaml"

echo "== run as the service user"
AS_SVC=(setpriv --reuid=skillwiki --regid=skillwiki --init-groups)
# A placeholder token_hash must stop the server with setup steps (exit 78)
# before it creates the database.
bad=/tmp/bad-config.yaml
sed "s/$hash/REPLACE_WITH_SHA256_HEX/" /etc/skill-wiki-mcp/config.yaml > "$bad"
chmod 0644 "$bad"
rc=0; "${AS_SVC[@]}" /usr/bin/skill-wiki-mcp -config "$bad" -listen 127.0.0.1:18081 >/tmp/bad.log 2>&1 || rc=$?
[ "$rc" = 78 ] || { cat /tmp/bad.log; fail "placeholder token_hash: want exit 78, got $rc"; }
grep -q '^setup: ' /tmp/bad.log || { cat /tmp/bad.log; fail "no setup steps printed"; }
[ ! -e /var/lib/skill-wiki-mcp/db ] || fail "bad config must not create the database"
echo "version: $(/usr/bin/skill-wiki-mcp -version)"
pkgver="$(dpkg-query -W -f '${Version}' skill-wiki-mcp)"
binver="$(/usr/bin/skill-wiki-mcp -version)"
# Same build: the binary reports the git describe the package version came from.
[ "$binver" != dev ] && [ "${binver%%[-+~]*}" = "${pkgver%%[-+~]*}" ] || fail "-version $binver does not match package $pkgver"
"${AS_SVC[@]}" /usr/bin/skill-wiki-mcp -config /etc/skill-wiki-mcp/config.yaml -listen 127.0.0.1:18080 >/tmp/run.log 2>&1 &
pid=$!
for _ in $(seq 1 50); do
  curl -s -o /dev/null http://127.0.0.1:18080/ && break
  kill -0 "$pid" 2>/dev/null || { cat /tmp/run.log; fail "server exited"; }
  sleep 0.2
done
code="$(curl -s -o /dev/null -w '%{http_code}' -X POST http://127.0.0.1:18080/mcp)"
echo "POST /mcp without token -> $code"
[ "$code" = "401" ] || { cat /tmp/run.log; fail "expected 401 from /mcp"; }
code="$(curl -s -o /dev/null -w '%{http_code}' -X POST http://127.0.0.1:18080/mcp \
  -H "Authorization: Bearer $token" -H 'Content-Type: application/json' \
  -H 'Accept: application/json, text/event-stream' \
  -d '{"jsonrpc":"2.0","id":1,"method":"initialize","params":{"protocolVersion":"2025-06-18","capabilities":{},"clientInfo":{"name":"deb-test","version":"0"}}}')"
echo "MCP initialize with token -> $code"
[ "$code" = "200" ] || { cat /tmp/run.log; fail "expected 200 from initialize"; }
kill -TERM "$pid"; rc=0; wait "$pid" || rc=$?
[ "$rc" = 0 ] || { cat /tmp/run.log; fail "server exited with status $rc after SIGTERM"; }
[ -f /var/lib/skill-wiki-mcp/db/skill-wiki.db ] || fail "database not created"

echo "== keep edited config on reinstall"
echo "# local edit" >> /etc/skill-wiki-mcp/config.yaml
apt-get install -y -qq --reinstall -o Dpkg::Options::=--force-confold "$DEB" >/dev/null
grep -q '# local edit' /etc/skill-wiki-mcp/config.yaml || fail "config edit lost on reinstall"
[ "$(tr -d '[:space:]' < "$TOKEN_FILE")" = "$token" ] || fail "admin token changed on reinstall"

echo "== remove and purge"
apt-get remove -y -qq skill-wiki-mcp >/dev/null
[ ! -e /usr/bin/skill-wiki-mcp ] || fail "binary left after remove"
[ -f /etc/skill-wiki-mcp/config.yaml ] || fail "config removed by remove (should stay until purge)"
apt-get purge -y -qq skill-wiki-mcp >/dev/null
[ ! -e "$TOKEN_FILE" ] || fail "admin-token left after purge"
[ ! -e /etc/skill-wiki-mcp ] || fail "config dir left after purge"
[ -f /var/lib/skill-wiki-mcp/db/skill-wiki.db ] || fail "data must survive purge"

echo "OK: $PRETTY_NAME"
