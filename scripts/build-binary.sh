#!/usr/bin/env bash
# Builds the release binary every package ships.
set -euo pipefail
source "$(dirname "${BASH_SOURCE[0]}")/common.sh"

output=$(realpath -m "${1:?Usage: $0 OUTPUT}")

mkdir -p "$(dirname "$output")"
CGO_ENABLED=0 GOOS=linux GOARCH=amd64 \
  go -C "$root" build -trimpath -ldflags='-s -w' -o "$output" .
