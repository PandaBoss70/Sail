#!/bin/sh
# Builds portable ZIPs from dist/<arch>/Sail.exe: the program, the marker file
# sail-portable.txt (its presence makes data live in .\SailData and disables
# Windows startup changes) and a short README. Run build.sh first.
set -eu
cd "$(dirname "$0")/.."
VERSION="${VERSION:?set VERSION, e.g. VERSION=0.8.0}"
for dir in x64 x86; do
  [ -f "dist/$dir/Sail.exe" ] || { echo "missing dist/$dir/Sail.exe (run build.sh)" >&2; exit 1; }
  stage="dist/portable-$dir"; rm -rf "$stage"; mkdir -p "$stage/Sail"
  cp "dist/$dir/Sail.exe" "$stage/Sail/Sail.exe"
  printf 'Portable Sail. Keep this file next to Sail.exe. Data is stored in the SailData folder here.\n' > "$stage/Sail/sail-portable.txt"
  cp packaging/PORTABLE-README.txt "$stage/Sail/README.txt"
  (cd "$stage" && zip -qr "../Sail-portable-$dir-$VERSION.zip" Sail)
  echo "built dist/Sail-portable-$dir-$VERSION.zip"
done
