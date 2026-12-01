#!/bin/sh
# Builds Sail.icns from sail-icon.svg. Usage: make-icns.sh <out.icns>   (needs rsvg-convert, sips, iconutil)
set -eu
cd "$(dirname "$0")/../.."
OUT="${1:?usage: make-icns.sh <out.icns>}"
command -v rsvg-convert >/dev/null || { echo "rsvg-convert not found (brew install librsvg)" >&2; exit 1; }
work="$(mktemp -d)"; trap 'rm -rf "$work"' EXIT
rsvg-convert -w 1024 -h 1024 sail-icon.svg -o "$work/base.png"
set="$work/Sail.iconset"; mkdir "$set"
for s in 16 32 128 256 512; do
  d=$((s * 2))
  sips -z "$s" "$s" "$work/base.png" --out "$set/icon_${s}x${s}.png" >/dev/null
  sips -z "$d" "$d" "$work/base.png" --out "$set/icon_${s}x${s}@2x.png" >/dev/null
done
mkdir -p "$(dirname "$OUT")"
iconutil -c icns "$set" -o "$OUT"
echo "built $OUT"
