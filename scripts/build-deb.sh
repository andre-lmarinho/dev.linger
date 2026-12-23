#!/usr/bin/env bash
# Builds the DEB of the APT repository. It runs with the signing key in reach,
# so it uses dpkg-deb and no downloaded tool.
set -euo pipefail
source "$(dirname "${BASH_SOURCE[0]}")/common.sh"

usage="Usage: $0 VERSION OUTPUT BINARY"
version="${1:?$usage}"
output="${2:?$usage}"
binary="${3:?$usage}"
check_version "$version"

tmp=$(mktemp -d)
trap 'rm -rf "$tmp"' EXIT

"$root/scripts/stage-install.sh" system "$tmp/package" "$binary"
mkdir -p "$tmp/package/DEBIAN" "$(dirname "$output")"

cat > "$tmp/package/DEBIAN/control" <<CONTROL
Package: devlinger
Version: $version
Architecture: amd64
Maintainer: $MAINTAINER
Section: utils
Priority: optional
Homepage: $REPO_URL
Depends: $DEPENDS
Recommends: $RECOMMENDS
Description: $SUMMARY
CONTROL
echo "/etc/xdg/autostart/$APPID.desktop" > "$tmp/package/DEBIAN/conffiles"

dpkg-deb --build --root-owner-group "$tmp/package" "$output"
