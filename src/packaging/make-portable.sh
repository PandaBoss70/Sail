#!/bin/sh
# Builds the portable ZIP from dist/x64/Sail.exe: the program, the marker file
# sail-portable.txt (its presence makes data live in .\SailData), the browser
# extension and the documents check-package.sh requires. Windows x64 only.
# Run build.sh first. VERSION is the release name, e.g. VERSION=0.10.0-Beta-Build5
set -eu
cd "$(dirname "$0")/.."
VERSION="${VERSION:?set VERSION, e.g. VERSION=0.10.0-Beta-Build5}"
BUILD="${BUILD:?set BUILD to the build number, e.g. BUILD=5}"
bash ../scripts/check-ui-rules.sh "$BUILD" || { echo "make-portable.sh: refusing to pack, the UI rules check failed" >&2; exit 1; }
[ -f dist/x64/Sail.exe ] || { echo "missing dist/x64/Sail.exe (run build.sh)" >&2; exit 1; }
name="Sail-$VERSION-Portable"
stage="dist/portable-x64"
rm -rf "$stage"
mkdir -p "$stage/$name"
cp dist/x64/Sail.exe "$stage/$name/Sail.exe"
printf 'Portable Sail. Keep this file next to Sail.exe. Data is stored in the SailData folder here.\n' > "$stage/$name/sail-portable.txt"
cp -R extension "$stage/$name/Browser-Extension"
for f in CHANGELOG.md README.md LICENSE THIRD_PARTY.md SOURCE-OFFER.txt SECURITY.md; do
  cp "../$f" "$stage/$name/$f"
done
cp ../docs/INSTALL-AND-CONNECT.md "$stage/$name/INSTALL-AND-CONNECT.md"
bash packaging/check-package.sh "$stage/$name"
(cd "$stage" && zip -qr "../$name.zip" "$name")
bash packaging/check-package.sh "dist/$name.zip"
echo "built dist/$name.zip"
