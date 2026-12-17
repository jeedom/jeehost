#!/usr/bin/env bash
set -Eeuo pipefail
cd "$(dirname "$0")/.."
arch="${1:-}"
case "$arch" in amd64|arm64) ;; *) echo 'Usage: bash scripts/build.sh amd64|arm64' >&2; exit 2 ;; esac
version="${JEEHOST_VERSION:-$(cat VERSION)}"
go run ./scripts/check-version.go "$version"
commit="$(git rev-parse --short=12 HEAD)"
build_date="$(date -u +%Y-%m-%dT%H:%M:%SZ)"
package_dir="$(mktemp -d)"
trap 'rm -rf "$package_dir"' EXIT
mkdir -p dist
CGO_ENABLED=0 GOOS=linux GOARCH="$arch" go build -trimpath \
  -ldflags "-s -w -X github.com/jeedom/jeehost/internal/buildinfo.Version=$version -X github.com/jeedom/jeehost/internal/buildinfo.Commit=$commit -X github.com/jeedom/jeehost/internal/buildinfo.Date=$build_date" \
  -o "$package_dir/jeehost" ./cmd/jeehost
cp README.md "$package_dir/README.md"
cp docs/installation.md "$package_dir/INSTALLATION.md"
tar -C "$package_dir" -czf "dist/jeehost_linux_${arch}.tar.gz" jeehost README.md INSTALLATION.md
(cd dist && sha256sum "jeehost_linux_${arch}.tar.gz" > "SHA256SUMS-${arch}")
