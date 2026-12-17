#!/usr/bin/env bash
# Optional offline compatibility check; no privileged networking or NM daemon.
set -Eeuo pipefail
nm_fixture_dir="$(mktemp -d)"
trap 'rm -rf "$nm_fixture_dir"' EXIT
JEEHOST_NM_PROFILE_DIR="$nm_fixture_dir" go test -run '^TestExportNetworkManagerProfiles$' -count=1 ./internal/network
for distribution in 11 12 13; do
  echo "Validating generated profiles with Debian $distribution libnm"
  docker run --rm \
    -v "$nm_fixture_dir:/fixtures:ro" \
    -v "$PWD/.github/tests/nm-keyfiles.py:/verify.py:ro" \
    "debian:$distribution-slim" sh -ec '
      if [ -f /etc/apt/sources.list ]; then
        sed -i "s|deb.debian.org/debian-security|archive.debian.org/debian-security|g" /etc/apt/sources.list
      fi
      apt-get update -qq
      DEBIAN_FRONTEND=noninteractive apt-get install -y -qq --no-install-recommends python3-gi gir1.2-nm-1.0
      /usr/bin/python3 /verify.py /fixtures
    '
done
