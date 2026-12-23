#!/usr/bin/env bash
# Builds each package that installs into the system and compares its contents
# with the canonical tree from stage-install.sh. It does not publish, tag or use production keys.
set -euo pipefail
source "$(dirname "${BASH_SOURCE[0]}")/common.sh"
version=$(<"$root/VERSION")

tmp=$(mktemp -d)
trap 'rm -rf "$tmp"' EXIT

"$root/scripts/build-binary.sh" "$tmp/devlinger"
"$root/scripts/stage-install.sh" system "$tmp/expected-system" "$tmp/devlinger"

manifest() {
  (
    cd "$1"
    find . -mindepth 1 -printf '%P|%y|%m|%l\n' | sort
  )
}

compare_tree() {
  local expected=$1 actual=$2 label=$3
  diff -ruN --no-dereference "$expected" "$actual"
  diff -u <(manifest "$expected") <(manifest "$actual")
  echo "$label layout: OK"
}

# DEB: use the same builder that build-apt.sh publishes.
"$root/scripts/build-deb.sh" "$version" "$tmp/devlinger.deb" "$tmp/devlinger"
mkdir "$tmp/deb-root"
dpkg-deb -x "$tmp/devlinger.deb" "$tmp/deb-root"
compare_tree "$tmp/expected-system" "$tmp/deb-root" DEB

# nFPM: the RPM comes from the same configuration.
"$root/scripts/build-nfpm.sh" deb "$tmp/nfpm" "$tmp/devlinger"
mkdir "$tmp/nfpm-root"
dpkg-deb -x "$tmp"/nfpm/*.deb "$tmp/nfpm-root"
compare_tree "$tmp/expected-system" "$tmp/nfpm-root" nFPM

# AUR: generate and execute the actual PKGBUILD package() function.
source_dir="$tmp/aur/src/${REPO_URL##*/}-$version"
mkdir -p "$source_dir" "$tmp/aur/pkg"
cp -a "$root/LICENSE" "$root/metadata.sh" "$root/packaging" "$root/scripts" \
  "$tmp/devlinger" "$source_dir/"
expand packaging/aur/PKGBUILD.in "VERSION=$version" SHA256=not-used-by-layout-test > "$tmp/aur/PKGBUILD"
(
  srcdir="$tmp/aur/src"
  pkgdir="$tmp/aur/pkg"
  source "$tmp/aur/PKGBUILD"
  package
)
compare_tree "$tmp/expected-system" "$tmp/aur/pkg" AUR

echo "All package layouts match the canonical install tree"
