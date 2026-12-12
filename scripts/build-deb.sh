#!/usr/bin/env bash
set -euo pipefail

# Build a .deb for Ubuntu (24.04 and later) from a static linux binary.
# Usage: scripts/build-deb.sh <binary> <goarch> <version> <outdir> <notices-file>
BIN="$1"
ARCH="$2"
VERSION="$3"
OUT_DIR="$4"
NOTICES="$5"

ROOT_DIR="$(cd "$(dirname "$0")/.." && pwd)"
PKG_DIR="$ROOT_DIR/packaging/deb"

# Map a git tag/describe string to a Debian version that sorts correctly:
#   v0.5.0         -> 0.5.0
#   v0.6.0-rc1     -> 0.6.0~rc1        (pre-release sorts before 0.6.0)
#   v0.5.0-3-gabc  -> 0.5.0+3.gabc     (commits after a tag sort after it)
#   abc1234        -> 0.0.0~gitabc1234 (untagged build)
deb_version() {
  local v="${1#v}" base rest
  if ! [[ "$v" =~ ^[0-9] ]]; then
    printf '0.0.0~git%s' "${v//-/.}"
    return
  fi
  base="${v%%-*}"
  [ "$base" = "$v" ] && { printf '%s' "$v"; return; }
  rest="${v#*-}"
  if [[ "$rest" =~ ^[0-9]+-g ]]; then
    printf '%s+%s' "$base" "${rest//-/.}"
  else
    printf '%s~%s' "$base" "${rest//-/.}"
  fi
}
DEB_VERSION="$(deb_version "$VERSION")"

STAGE="$(mktemp -d)"
trap 'rm -rf "$STAGE"' EXIT
ROOT="$STAGE/root"

install -D -m 0755 "$BIN" "$ROOT/usr/bin/skill-wiki-mcp"

sed -e 's#/usr/local/bin/skill-wiki-mcp#/usr/bin/skill-wiki-mcp#' \
  "$ROOT_DIR/deploy/skill-wiki-mcp.service" > "$STAGE/skill-wiki-mcp.service"
install -D -m 0644 "$STAGE/skill-wiki-mcp.service" "$ROOT/usr/lib/systemd/system/skill-wiki-mcp.service"

install -D -m 0644 "$ROOT_DIR/deploy/config.example.yaml" "$ROOT/etc/skill-wiki-mcp/config.yaml"

DOC="$ROOT/usr/share/doc/skill-wiki-mcp"
install -D -m 0644 "$ROOT_DIR/LICENSE" "$DOC/copyright"
install -m 0644 "$ROOT_DIR/README.md" "$NOTICES" "$DOC/"
install -m 0644 "$ROOT_DIR/deploy/config.example.yaml" "$DOC/"

SHARE="$ROOT/usr/share/skill-wiki-mcp"
mkdir -p "$SHARE"
# Ship only tracked files, never local untracked notes.
(cd "$ROOT_DIR" && git ls-files -z docs bootstrap-skills | grep -zv '\.go$' | xargs -0 cp --parents -t "$SHARE/")
cp -r "$ROOT_DIR/deploy/mcp-clients" "$SHARE/"
find "$SHARE" -type d -exec chmod 0755 {} + && find "$SHARE" -type f -exec chmod 0644 {} +

mkdir -p "$ROOT/DEBIAN"
SIZE_KB="$(du -sk --exclude=DEBIAN "$ROOT" | cut -f1)"
sed -e "s/@VERSION@/$DEB_VERSION/" -e "s/@ARCH@/$ARCH/" -e "s/@SIZE@/$SIZE_KB/" \
  "$PKG_DIR/control.in" > "$ROOT/DEBIAN/control"
echo "/etc/skill-wiki-mcp/config.yaml" > "$ROOT/DEBIAN/conffiles"
install -m 0755 "$PKG_DIR/postinst" "$PKG_DIR/prerm" "$PKG_DIR/postrm" "$ROOT/DEBIAN/"

mkdir -p "$OUT_DIR"
OUT="$OUT_DIR/skill-wiki-mcp_${DEB_VERSION}_${ARCH}.deb"
dpkg-deb --root-owner-group -Zxz --build "$ROOT" "$OUT" >/dev/null
echo "Built $OUT"
