#!/bin/sh
# Checks a finished portable package before it is shared: the folder (or ZIP) must hold everything Sail needs to run from
# that one folder. Usage: check-package.sh <folder-or-zip>
set -eu
target="${1:?usage: check-package.sh <folder-or-zip>}"
if [ -d "$target" ]; then
  list=$(cd "$target" && find . -type f | sed 's|^\./||')
else
  list=$(unzip -Z1 "$target" | sed 's|^[^/]*/||')
fi
missing=0
for f in Sail.exe sail-portable.txt CHANGELOG.md README.md LICENSE THIRD_PARTY.md SOURCE-OFFER.txt SECURITY.md INSTALL-AND-CONNECT.md Browser-Extension/manifest.json; do
  if ! printf '%s\n' "$list" | grep -qx "$f"; then echo "MISSING: $f" >&2; missing=1; fi
done
[ "$missing" = 0 ] || exit 1
echo "package check passed: $target"
