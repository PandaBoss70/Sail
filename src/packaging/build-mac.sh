#!/bin/sh
# Builds the universal (arm64 + x86_64), ad-hoc signed Sail.app on macOS and its DMG. Run from src/;
# output: dist/mac/Sail.app, dist/mac/Sail-<version>-beta.<build>-mac.dmg (+ .sha256)
# Needs: go, swiftc (Command Line Tools), lipo, rsvg-convert, sips, iconutil, codesign, tiffutil, create-dmg.
set -euo pipefail
cd "$(dirname "$0")/.."
export PATH="$PATH:/opt/homebrew/bin:/usr/local/bin"

VERSION="$(sed -n 's/^[[:space:]]*baseVersion[[:space:]]*=[[:space:]]*"\(.*\)"/\1/p' version.go | head -n1)"
BUILD="$(sed -n 's/^[[:space:]]*buildNumber[[:space:]]*=[[:space:]]*\([0-9][0-9]*\).*/\1/p' version.go | head -n1)"
[ -n "$VERSION" ] && [ -n "$BUILD" ] || { echo "cannot read version from version.go" >&2; exit 1; }
echo "Sail $VERSION (build $BUILD)"

OUT=dist/mac
APP="$OUT/Sail.app"
TMP="$OUT/tmp"
rm -rf "$APP" "$TMP"
mkdir -p "$TMP" "$APP/Contents/MacOS" "$APP/Contents/Resources"

echo "== engine"
for arch in arm64 amd64; do
  GOOS=darwin GOARCH=$arch CGO_ENABLED=0 go build -trimpath -ldflags "-s -w" -o "$TMP/sail-engine-$arch" .
done
lipo -create "$TMP/sail-engine-arm64" "$TMP/sail-engine-amd64" -output "$APP/Contents/MacOS/sail-engine"

echo "== host"
for pair in arm64:arm64 x86_64:x86_64; do
  arch="${pair%%:*}"
  swiftc -O -target "$arch-apple-macos13" mac/Sources/*.swift -o "$TMP/Sail-$arch"
done
lipo -create "$TMP/Sail-arm64" "$TMP/Sail-x86_64" -output "$APP/Contents/MacOS/Sail"

echo "== icon"
sh packaging/mac/make-icns.sh "$APP/Contents/Resources/Sail.icns"

echo "== bundle"
sed -e "s/@VERSION@/$VERSION/" -e "s/@BUILD@/$BUILD/" mac/Info.plist.in > "$APP/Contents/Info.plist"
plutil -lint "$APP/Contents/Info.plist"
cp mac/MenuBarIcon.png "mac/MenuBarIcon@2x.png" "$APP/Contents/Resources/"
cp -R extension "$APP/Contents/Resources/Browser-Extension"
cp ../LICENSE ../THIRD_PARTY.md ../SOURCE-OFFER.txt "$APP/Contents/Resources/"
rm -rf "$TMP"

echo "== sign (ad-hoc)"
codesign --force --deep --sign - "$APP"
codesign --verify --deep --strict --verbose=2 "$APP"

sh packaging/check-package-mac.sh "$APP"
echo "built $APP"

echo "== dmg"
# Window design: packaging/mac/dmg-background.svg (rendered to the committed 1x/2x PNGs).
command -v create-dmg >/dev/null || { echo "create-dmg not found (brew install create-dmg)" >&2; exit 1; }
DMG="$OUT/Sail-$VERSION-beta.$BUILD-mac.dmg"
STAGE="$OUT/stage"
TIFF="$OUT/dmg-background.tiff"
trap 'rm -rf "$STAGE" "$TIFF"' EXIT
rm -rf "$STAGE" "$DMG" "$DMG.sha256" "$TIFF"
mkdir -p "$STAGE"
ditto "$APP" "$STAGE/Sail.app"
# A volume left mounted from an earlier build makes create-dmg fail or rename the new one.
hdiutil detach "/Volumes/Sail $VERSION" >/dev/null 2>&1 || true
tiffutil -cathidpicheck packaging/mac/dmg-background.png "packaging/mac/dmg-background@2x.png" -out "$TIFF"
# create-dmg drives Finder over AppleScript to lay out the window (macOS may ask for Automation permission).
create-dmg \
  --volname "Sail $VERSION" \
  --volicon "$APP/Contents/Resources/Sail.icns" \
  --background "$TIFF" \
  --window-size 660 420 \
  --icon-size 128 \
  --icon "Sail.app" 170 190 \
  --app-drop-link 490 190 \
  --hide-extension "Sail.app" \
  --no-internet-enable \
  "$DMG" "$STAGE/"
( cd "$OUT" && shasum -a 256 "$(basename "$DMG")" > "$(basename "$DMG").sha256" )
cat "$DMG.sha256"
echo "built $DMG"
