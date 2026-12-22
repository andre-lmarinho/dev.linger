#!/usr/bin/env bash
# Builds the AppImage and checks what it contains.
set -euo pipefail
source "$(dirname "${BASH_SOURCE[0]}")/common.sh"

usage="Usage: $0 OUTPUT_DIR BINARY"
output_dir=$(realpath -m "${1:?$usage}")
binary="${2:?$usage}"
version=$(<"$root/VERSION")
appimage="$output_dir/DevLinger-$version-x86_64.AppImage"

tmp=$(mktemp -d)
trap 'rm -rf "$tmp"' EXIT

curl --fail --location --retry 3 --output "$tmp/appimagetool" \
  https://github.com/AppImage/appimagetool/releases/download/1.9.0/appimagetool-x86_64.AppImage
sha256sum --check <<<"46fdd785094c7f6e545b61afcfb0f3d98d8eab243f644b4b17698c01d06083d1  $tmp/appimagetool"
chmod +x "$tmp/appimagetool"

"$root/scripts/stage-install.sh" appdir "$tmp/DevLinger.AppDir" "$binary"
mkdir -p "$output_dir"
# appimagetool embeds VERSION in the desktop file.
VERSION=$version ARCH=x86_64 APPIMAGE_EXTRACT_AND_RUN=1 \
  "$tmp/appimagetool" "$tmp/DevLinger.AppDir" "$appimage"
chmod +x "$appimage"

cd "$tmp"
"$appimage" --appimage-extract >/dev/null
test -x squashfs-root/usr/bin/devlinger
for file in AppRun "$APPID.desktop" "$APPID.svg" "usr/share/metainfo/$APPID.metainfo.xml"; do
  test -e "squashfs-root/$file"
done
