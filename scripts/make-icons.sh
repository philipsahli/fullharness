#!/bin/sh
# Rebuilds the app icon and the menu-bar image of fh.app from the interim
# "fh" monogram. Run it by hand on a Mac when the logo changes (#35); the
# results are committed, so `make app` and CI need none of these tools.
set -eu
cd "$(dirname "$0")/.."
tmp="$(mktemp -d)"
trap 'rm -rf "$tmp"' EXIT

swift scripts/make-icons.swift "$tmp/icon.png" internal/desktop/tray-template.png

set="$tmp/icon.iconset"
mkdir "$set"
for size in 16 32 128 256 512; do
  sips -z "$size" "$size" "$tmp/icon.png" --out "$set/icon_${size}x${size}.png" >/dev/null
  double=$((size * 2))
  sips -z "$double" "$double" "$tmp/icon.png" --out "$set/icon_${size}x${size}@2x.png" >/dev/null
done
iconutil -c icns "$set" -o build/darwin/icon.icns
echo "wrote build/darwin/icon.icns and internal/desktop/tray-template.png"
