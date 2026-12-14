#!/usr/bin/env bash
set -euo pipefail

# Build and package skill-wiki-mcp for Linux (amd64) and Windows (amd64).
# Linux also gets a .deb for Ubuntu 24.04 / 26.04 (requires dpkg-deb).
ROOT_DIR="$(cd "$(dirname "$0")/.." && pwd)"
cd "$ROOT_DIR"

VERSION="${VERSION:-$(git describe --tags --always --dirty 2>/dev/null || echo "dev")}"
DIST_DIR="$ROOT_DIR/dist"
rm -rf "$DIST_DIR"
mkdir -p "$DIST_DIR"

echo "Generating THIRD_PARTY_NOTICES.txt..."
NOTICES_FILE="$DIST_DIR/THIRD_PARTY_NOTICES.txt"
{
  echo "skill-wiki-mcp Third-Party Software Notices"
  echo "Version: $VERSION"
  echo ""
  echo "This distribution includes the following Go modules:"
  echo "===================================================="
  go list -m -f '{{.Path}} {{.Version}}' all | grep -v '^github.com/babashunsuke/skill-wiki-mcp '
  echo ""
  echo "Note: Full license texts for each module are available in the respective upstream repositories."
  echo "In particular, github.com/hashicorp/golang-lru/v2 is licensed under MPL-2.0."
} > "$NOTICES_FILE"

package_target() {
  local goos="$1"
  local goarch="$2"
  local ext="$3"
  local pkg_name="skill-wiki-mcp-${VERSION}-${goos}-${goarch}"
  local stage="$DIST_DIR/$pkg_name"

  echo "Building $goos/$goarch..."
  mkdir -p "$stage/deploy/mcp-clients" "$stage/docs" "$stage/bootstrap-skills"
  CGO_ENABLED=0 GOOS="$goos" GOARCH="$goarch" go build -trimpath -ldflags="-s -w -X github.com/babashunsuke/skill-wiki-mcp/internal/version.version=$VERSION" -o "$stage/skill-wiki-mcp${ext}" ./cmd/skill-wiki-mcp

  cp README.md LICENSE "$NOTICES_FILE" "$stage/"
  cp deploy/config.example.yaml "$stage/deploy/"
  cp -r deploy/mcp-clients/* "$stage/deploy/mcp-clients/"
  # Ship only tracked docs, never local untracked notes.
  git ls-files -z docs | xargs -0 cp --parents -t "$stage/"
  # Every bootstrap skill directory (the Go embed file is not needed at runtime).
  for d in bootstrap-skills/*/; do cp -r "$d" "$stage/bootstrap-skills/"; done

  if [ "$goos" = "linux" ]; then
    cp deploy/install.sh deploy/skill-wiki-mcp.service "$stage/deploy/"
    tar -C "$DIST_DIR" -czf "$DIST_DIR/${pkg_name}.tar.gz" "$pkg_name"
    "$ROOT_DIR/scripts/build-deb.sh" "$stage/skill-wiki-mcp" "$goarch" "$VERSION" "$DIST_DIR" "$NOTICES_FILE"
  else
    cp deploy/start-windows.ps1 "$stage/deploy/"
    (cd "$DIST_DIR" && zip -qr "${pkg_name}.zip" "$pkg_name")
  fi

  rm -rf "$stage"
}

package_target linux amd64 ""
package_target windows amd64 ".exe"

rm -f "$NOTICES_FILE"
(cd "$DIST_DIR" && sha256sum *.tar.gz *.zip *.deb > checksums.txt)

echo "Created packages in $DIST_DIR:"
ls -lh "$DIST_DIR"
