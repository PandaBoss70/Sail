#!/bin/sh
# Checks a finished portable package before it is shared: the folder (or ZIP) must hold everything Sail needs to run from
# that one folder, and every .exe in it must be a Windows program for this machine (PE32+ x86-64). A build made without
# GOOS=windows produces a Linux binary that Windows refuses with "This app can't run on your PC", so this check fails
# loudly instead of letting such a package go out.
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

# Every .exe must be a Windows PE32+ image for x86-64. Fail, never warn.
python3 - "$target" "$list" <<'PY'
import io, struct, sys, zipfile

target, listing = sys.argv[1], sys.argv[2]
names = [n for n in listing.splitlines() if n.lower().endswith(".exe")]
if not names:
    sys.exit("package check FAILED: no .exe in the package")
bad = 0
for name in names:
    if target.lower().endswith(".zip"):
        with zipfile.ZipFile(target) as z:
            member = next(n for n in z.namelist() if n.endswith("/" + name) or n == name)
            data = z.read(member)
    else:
        with open(target.rstrip("/") + "/" + name, "rb") as f:
            data = f.read()
    if data[:2] != b"MZ":
        print("package check FAILED: %s does not start with MZ (not a Windows program, first bytes %s)"
              % (name, data[:4].hex()), file=sys.stderr)
        bad = 1
        continue
    pe = struct.unpack_from("<I", data, 0x3C)[0]
    if data[pe:pe + 4] != b"PE\0\0":
        print("package check FAILED: %s has no PE header" % name, file=sys.stderr)
        bad = 1
        continue
    machine = struct.unpack_from("<H", data, pe + 4)[0]
    magic = struct.unpack_from("<H", data, pe + 24)[0]
    subsystem = struct.unpack_from("<H", data, pe + 24 + 68)[0]
    if machine != 0x8664:
        print("package check FAILED: %s is not x86-64 (machine 0x%04x)" % (name, machine), file=sys.stderr)
        bad = 1
    if magic != 0x20B:
        print("package check FAILED: %s is not PE32+ (optional header 0x%04x)" % (name, magic), file=sys.stderr)
        bad = 1
    if subsystem != 2:
        print("package check FAILED: %s is not a GUI program (subsystem %d)" % (name, subsystem), file=sys.stderr)
        bad = 1
    if not bad:
        print("%s: PE32+ x86-64, GUI subsystem" % name)
sys.exit(1 if bad else 0)
PY

echo "package check passed: $target"
