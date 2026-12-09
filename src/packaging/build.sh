#!/bin/sh
# Cross-builds the Windows programs from Linux or Windows (Git Bash). Output: dist/x64/Sail.exe, dist/x86/Sail.exe
# -H=windowsgui builds a program with no console window.
set -eu
cd "$(dirname "$0")/.."
# A package cannot be built while the UI rules check fails. BUILD is the build number, for example BUILD=3.7.
BUILD="${BUILD:?set BUILD to the build number, e.g. BUILD=3.7}"
bash ../scripts/check-ui-rules.sh "$BUILD" || { echo "build.sh: refusing to build, the UI rules check failed" >&2; exit 1; }
for pair in amd64:x64 386:x86; do
  arch="${pair%%:*}"; dir="${pair##*:}"
  mkdir -p "dist/$dir"
  CGO_ENABLED=0 GOOS=windows GOARCH="$arch" go build -trimpath -ldflags "-H=windowsgui -s -w" -o "dist/$dir/Sail.exe" .
  echo "built dist/$dir/Sail.exe"
done
