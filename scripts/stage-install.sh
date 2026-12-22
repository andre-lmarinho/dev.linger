#!/usr/bin/env bash
# Builds the complete install tree consumed by every package format.
set -euo pipefail
source "$(dirname "${BASH_SOURCE[0]}")/common.sh"

usage="Usage: $0 system|appdir DESTDIR BINARY"
layout="${1:?$usage}"
dest="${2:?$usage}"
binary="${3:?$usage}"

case "$layout" in
  system) exec=/usr/bin/devlinger ;;
  appdir) exec=devlinger ;; # an AppImage must not depend on /usr/bin
  *) echo "$usage" >&2; exit 1 ;;
esac

desktop="usr/share/applications/$APPID.desktop"
metainfo="usr/share/metainfo/$APPID.metainfo.xml"
icon="usr/share/icons/hicolor/scalable/apps/$APPID.svg"

rm -rf "$dest"
install -Dm 755 "$binary" "$dest/usr/bin/devlinger"
install -Dm 644 "$root/LICENSE" "$dest/usr/share/licenses/devlinger/LICENSE"
install -Dm 644 "$root/packaging/linux/devlinger.svg" "$dest/$icon"
install -d "$dest/usr/share/applications" "$dest/usr/share/metainfo"
expand packaging/linux/devlinger.desktop.in "EXEC=$exec" > "$dest/$desktop"
expand packaging/linux/devlinger.metainfo.xml.in > "$dest/$metainfo"
chmod 644 "$dest/$desktop" "$dest/$metainfo"

if [[ "$layout" == system ]]; then
  install -Dm 644 "$dest/$desktop" "$dest/etc/xdg/autostart/$APPID.desktop"
else
  ln -s usr/bin/devlinger "$dest/AppRun"
  ln -s "$desktop" "$dest/$APPID.desktop"
  ln -s "$icon" "$dest/$APPID.svg"
fi
