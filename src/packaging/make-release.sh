#!/bin/sh
# One clean release build: Sail.exe (Windows x64) -> Portable ZIP -> Setup.exe
# with the portable package embedded as payload -> SHA256SUMS.txt over every file.
# Usage: VERSION=0.10.0-Beta-Build5 BUILD=5 VERSION_LABEL="0.10.0 Beta build 5" sh packaging/make-release.sh
# Set SAIL_SECRET=1 to compile the private part with -tags sailsecret (files must be present in src/).
set -eu
cd "$(dirname "$0")/.."
VERSION="${VERSION:?set VERSION, e.g. VERSION=0.10.0-Beta-Build5}"
BUILD="${BUILD:?set BUILD, e.g. BUILD=5}"
VERSION_LABEL="${VERSION_LABEL:-$VERSION}"
TAGS=""
[ "${SAIL_SECRET:-0}" = "1" ] && TAGS="-tags sailsecret"
bash ../scripts/check-ui-rules.sh "$BUILD" || { echo "make-release.sh: UI rules check failed" >&2; exit 1; }
mkdir -p dist/x64
CGO_ENABLED=0 GOOS=windows GOARCH=amd64 go build -trimpath -buildvcs=false $TAGS -ldflags "-H=windowsgui -s -w" -o dist/x64/Sail.exe .
VERSION="$VERSION" BUILD="$BUILD" sh packaging/make-portable.sh
cp "dist/Sail-$VERSION-Portable.zip" cmd/setup/payload.zip
CGO_ENABLED=0 GOOS=windows GOARCH=amd64 go build -trimpath -buildvcs=false -ldflags "-H=windowsgui -s -w -X 'main.version=$VERSION_LABEL'" -o "dist/Sail-$VERSION-Setup.exe" ./cmd/setup
: > cmd/setup/payload.zip
(cd dist && sha256sum "Sail-$VERSION-Portable.zip" "Sail-$VERSION-Setup.exe" > SHA256SUMS.txt)
echo "built dist/Sail-$VERSION-Portable.zip dist/Sail-$VERSION-Setup.exe dist/SHA256SUMS.txt"
