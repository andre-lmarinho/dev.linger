#!/usr/bin/env bash
# Generates the PKGBUILD of a published release.
set -euo pipefail
source "$(dirname "${BASH_SOURCE[0]}")/common.sh"

version="${1:?Usage: $0 VERSION}"
check_version "$version"

checksum=$(
  curl --fail --location --retry 3 "$REPO_URL/archive/refs/tags/v$version.tar.gz" |
    sha256sum | cut -d ' ' -f 1
)

mkdir -p "$root/dist/aur"
expand packaging/aur/PKGBUILD.in "VERSION=$version" "SHA256=$checksum" > "$root/dist/aur/PKGBUILD"
bash -n "$root/dist/aur/PKGBUILD"

echo "Generated PKGBUILD for v$version"
