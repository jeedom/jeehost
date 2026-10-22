#!/usr/bin/env bash
set -Eeuo pipefail
cd "$(dirname "$0")/.."
arch="${1:-}"
case "$arch" in amd64|arm64) ;; *) echo 'Usage: bash scripts/build.sh amd64|arm64' >&2; exit 2 ;; esac
version="${JEEGO_VERSION:-$(cat VERSION)}"
if [[ ! "$version" =~ ^[0-9]+\.[0-9]+\.[0-9]+(-[a-zA-Z0-9.-]+)?(\+[a-zA-Z0-9.-]+)?$ ]]; then
  echo 'Invalid JEEGO_VERSION' >&2; exit 2
fi
commit="$(git rev-parse --short=12 HEAD)"
build_date="$(date -u +%Y-%m-%dT%H:%M:%SZ)"
package_dir="$(mktemp -d)"
trap 'rm -rf "$package_dir"' EXIT
mkdir -p dist
CGO_ENABLED=0 GOOS=linux GOARCH="$arch" go build -trimpath \
  -ldflags "-s -w -X github.com/jeedom/jeego/internal/buildinfo.Version=$version -X github.com/jeedom/jeego/internal/buildinfo.Commit=$commit -X github.com/jeedom/jeego/internal/buildinfo.Date=$build_date" \
  -o "$package_dir/jeego" ./cmd/jeego
cp README.md "$package_dir/README.md"
cp docs/installation.md "$package_dir/INSTALLATION.md"
tar -C "$package_dir" -czf "dist/jeego_linux_${arch}.tar.gz" jeego README.md INSTALLATION.md
(cd dist && sha256sum "jeego_linux_${arch}.tar.gz" > "SHA256SUMS-${arch}")
