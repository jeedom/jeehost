#!/usr/bin/env bash
set -Eeuo pipefail
version="$(cat VERSION)"
if [[ "$version" = *+* ]]; then
  echo 'Build metadata is not allowed in release VERSION.' >&2; exit 2
fi
repo_root="$(cd -- "$(dirname -- "${BASH_SOURCE[0]}")/../.." && pwd)"
(cd "$repo_root" && go run ./scripts/check-version.go "$version")
tag="v$version"
if ! existing_draft="$(gh release view "$tag" --json isDraft --jq .isDraft 2>/dev/null)"; then
  existing_draft=''
fi
if [[ "$existing_draft" = false ]]; then
  echo "$tag is already published; bump VERSION to publish another release."
  exit 0
fi

cat dist/SHA256SUMS-amd64 dist/SHA256SUMS-arm64 >dist/SHA256SUMS
(cd dist && sha256sum -c SHA256SUMS)
test -s dist/jeehost_linux_amd64.tar.gz
test -s dist/jeehost_linux_arm64.tar.gz

# A tag created outside this workflow must identify the tested commit.
tag_error="$(mktemp)"
trap 'rm -f "$tag_error"' EXIT
if ! tag_object="$(gh api "repos/$GH_REPO/git/ref/tags/$tag" --jq '.object | [.type,.sha] | @tsv' 2>"$tag_error")"; then
  if ! grep -q '(HTTP 404)' "$tag_error"; then
    cat "$tag_error" >&2
    exit 1
  fi
  # gh api can print a JSON error body on stdout despite returning nonzero.
  tag_object=''
fi
if [[ -n "$tag_object" ]]; then
  read -r tag_type tag_commit <<<"$tag_object"
  if [[ "$tag_type" = tag ]]; then
    tag_commit="$(gh api "repos/$GH_REPO/git/tags/$tag_commit" --jq '.object.sha')"
  fi
  if [[ "$tag_commit" != "$RELEASE_COMMIT" ]]; then
    echo 'Release tag does not match the tested commit; refusing publication.' >&2
    exit 1
  fi
fi

if [[ "$existing_draft" != true ]]; then
  gh release create "$tag" --target "$RELEASE_COMMIT" --draft --title "Jeehost $tag" --generate-notes
fi
# Downloads remain invisible to the updater until both binaries and checksums exist.
gh release upload "$tag" dist/jeehost_linux_amd64.tar.gz dist/jeehost_linux_arm64.tar.gz dist/SHA256SUMS --clobber
if [[ "$version" = *-* ]]; then
  gh release edit "$tag" --draft=false --prerelease --latest=false
else
  gh release edit "$tag" --draft=false --prerelease=false --latest
fi

