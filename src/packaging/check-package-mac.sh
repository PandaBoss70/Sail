#!/bin/sh
# Checks a built Sail.app has every file it needs and universal binaries. Usage: check-package-mac.sh <Sail.app>
set -eu
APP="${1:?usage: check-package-mac.sh <Sail.app>}"
fail=0
for f in Contents/MacOS/Sail Contents/MacOS/sail-engine Contents/Info.plist \
  Contents/Resources/Sail.icns Contents/Resources/MenuBarIcon.png "Contents/Resources/MenuBarIcon@2x.png" \
  Contents/Resources/Browser-Extension/manifest.json Contents/Resources/LICENSE \
  Contents/Resources/THIRD_PARTY.md Contents/Resources/SOURCE-OFFER.txt; do
  [ -f "$APP/$f" ] || { echo "MISSING: $f" >&2; fail=1; }
done
for b in Contents/MacOS/Sail Contents/MacOS/sail-engine; do
  [ -f "$APP/$b" ] || continue
  archs="$(lipo -archs "$APP/$b" 2>/dev/null || true)"
  case " $archs " in *" arm64 "*) ;; *) echo "NOT UNIVERSAL (no arm64): $b [$archs]" >&2; fail=1;; esac
  case " $archs " in *" x86_64 "*) ;; *) echo "NOT UNIVERSAL (no x86_64): $b [$archs]" >&2; fail=1;; esac
done
[ "$fail" = 0 ] || exit 1
echo "check-package-mac: OK ($APP)"
