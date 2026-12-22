#!/usr/bin/env bash
# Packages the install tree with nFPM. Releases use it for the RPM; the layout
# test also builds a DEB, which it can unpack anywhere.
set -euo pipefail
source "$(dirname "${BASH_SOURCE[0]}")/common.sh"

usage="Usage: $0 PACKAGER OUTPUT_DIR BINARY"
packager="${1:?$usage}"
output_dir=$(realpath -m "${2:?$usage}")
binary=$(realpath "${3:?$usage}")

tmp=$(mktemp -d)
trap 'rm -rf "$tmp"' EXIT

"$root/scripts/stage-install.sh" system "$tmp/package-root" "$binary"
expand packaging/nfpm.yaml.in "VERSION=$(<"$root/VERSION")" > "$tmp/nfpm.yaml"
mkdir -p "$output_dir"
cd "$tmp"
go run github.com/goreleaser/nfpm/v2/cmd/nfpm@v2.43.0 \
  package --config nfpm.yaml --packager "$packager" --target "$output_dir"
