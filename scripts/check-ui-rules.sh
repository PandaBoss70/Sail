#!/usr/bin/env bash
# Sail UI rules check. Runs before a package is built (src/packaging/build.sh calls it) and by hand.
#
#   scripts/check-ui-rules.sh <build>            e.g.  scripts/check-ui-rules.sh 3.7
#   scripts/check-ui-rules.sh <build> --notes    also prints the "Rules checked" block for the release notes
#   scripts/check-ui-rules.sh --update-baseline  rewrite scripts/ui-baseline.txt from this tree (see UI-12)
#
# <build> is the build number the package will carry: "3" for a public build, "3.7" for a private one.
# Exit code 0 = every automatic check passed. Non-zero = the list at the end names what failed.
# The rules, where each came from and what stays manual are in docs/ui-rules.md. Rule ids (UI-01...) match.
# This script only reads files. It changes nothing in the program.
set -u
ROOT="$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)"
SRC="$ROOT/src"
BASELINE="$ROOT/scripts/ui-baseline.txt"

# ---- the facts that UI-12 compares between builds -------------------------------------------------------------------
extract_facts() {
  {
    grep -ho 'route == "[A-Za-z0-9/_-]*"' "$SRC"/*.go | sed 's/route == "\(.*\)"/route:\1/'
    grep -ho 'data-tab="[A-Za-z0-9_-]*"' "$SRC/ui.html" | sed 's/data-tab="\(.*\)"/tab:\1/'
    grep -ho ' id="[A-Za-z0-9_-]*"' "$SRC/ui.html" | sed 's/ id="\(.*\)"/id:\1/'
    for f in "$SRC"/locales/*.json; do echo "locale:$(basename "$f")"; done
    grep -ho '^ *"[^"]*" *:' "$SRC/locales/en.json" | sed 's/^ *//; s/ *:$//; s/^/key:en:/'
  } | LC_ALL=C sort -u
}

if [ "${1:-}" = "--update-baseline" ]; then
  extract_facts > "$BASELINE"
  echo "baseline written: $BASELINE ($(wc -l < "$BASELINE") facts). Review the diff: a removed line is a feature or text that is gone."
  exit 0
fi

BUILD="${1:-}"
NOTES=0
[ "${2:-}" = "--notes" ] && NOTES=1
if [ -z "$BUILD" ]; then
  echo "usage: scripts/check-ui-rules.sh <build> [--notes]   (for example: 3.7)" >&2
  exit 2
fi

FAILS=()
PASSED=()
pass() { PASSED+=("$1  $2"); printf 'PASS  %s  %s\n' "$1" "$2"; }
fail() { FAILS+=("$1  $2"); printf 'FAIL  %s  %s\n' "$1" "$2"; }
warn() { printf 'WARN  %s  %s\n' "$1" "$2"; }
need() { [ -f "$1" ] || { fail "$2" "file missing: ${1#$ROOT/}"; return 1; }; }

# ---- UI-01 no horizontal overflow -----------------------------------------------------------------------------------
if grep -Eq '(html|body)[^{}]*\{[^}]*overflow-x:[[:space:]]*hidden' "$SRC/theme.css" "$SRC/ui.html" 2>/dev/null; then
  pass UI-01 "overflow-x:hidden on html/body is present"
else
  fail UI-01 "no 'overflow-x:hidden' rule on html/body in theme.css or ui.html"
fi

# ---- UI-02 left navigation never scrolls away -----------------------------------------------------------------------
if grep -Eq '(^|[}; ])nav\{[^}]*position:sticky[^}]*height:calc\(100vh' "$SRC/ui.html"; then
  pass UI-02 "nav is sticky with a fixed viewport height"
else
  fail UI-02 "the nav rule in ui.html lost position:sticky with height:calc(100vh ...)"
fi

# ---- UI-03 window fits the monitor work area, display scaling included ----------------------------------------------
ok=1
need "$SRC/window_policy.go" UI-03 || ok=0
need "$SRC/window_geometry_windows.go" UI-03 || ok=0
if [ $ok = 1 ]; then
  grep -q 'func clampSavedWindow' "$SRC/window_policy.go" || { fail UI-03 "clampSavedWindow is gone from window_policy.go"; ok=0; }
  grep -q 'clampSavedWindow(' "$SRC/window_geometry_windows.go" || { fail UI-03 "window_geometry_windows.go no longer calls clampSavedWindow"; ok=0; }
  grep -q 'fitWindow(' "$SRC/window_geometry_windows.go" || { fail UI-03 "window_geometry_windows.go no longer calls fitWindow"; ok=0; }
  grep -q 'GetMonitorInfoW' "$SRC/window_geometry_windows.go" || { fail UI-03 "the monitor work-area query (GetMonitorInfoW) is gone"; ok=0; }
  grep -q 'GetDpiForMonitor' "$SRC/window_geometry_windows.go" || { fail UI-03 "the display scaling query (GetDpiForMonitor) is gone"; ok=0; }
  grep -q '\.Work\.' "$SRC/window_geometry_windows.go" || { fail UI-03 "the work area (not the full monitor) is no longer used"; ok=0; }
  [ $ok = 1 ] && pass UI-03 "work-area clamp and DPI query are present and called"
fi

# ---- UI-04 page zoom pinned, and re-pinned after every navigation ---------------------------------------------------
ok=1
if ! grep -q 'func PinZoom' "$SRC/third_party/go-webview2/sail_ext.go" 2>/dev/null || ! grep -q 'PutZoomFactor(1)' "$SRC/third_party/go-webview2/sail_ext.go"; then
  fail UI-04 "PinZoom is missing or no longer sets zoom factor 1 (third_party/go-webview2/sail_ext.go)"; ok=0
fi
nav_total=0; nav_bad=0
for f in "$SRC"/*.go; do
  case "$f" in *_test.go) continue;; esac
  while IFS=: read -r ln _; do
    [ -z "$ln" ] && continue
    nav_total=$((nav_total+1))
    if ! sed -n "${ln},$((ln+2))p" "$f" | grep -q 'PinZoom('; then
      nav_bad=$((nav_bad+1)); fail UI-04 "Navigate() without PinZoom within 2 lines: ${f#$ROOT/}:$ln"; ok=0
    fi
  done < <(grep -n '\.Navigate(' "$f")
done
[ "$nav_total" -gt 0 ] || { fail UI-04 "found no Navigate() call to check; the rule's anchor moved, update this script"; ok=0; }
[ $ok = 1 ] && pass UI-04 "PinZoom defined; all $nav_total Navigate() calls are followed by PinZoom"

# ---- UI-05 progress bars animate ------------------------------------------------------------------------------------
ok=1
grep -q '@keyframes sailstripes' "$SRC/ui.html" || { fail UI-05 "the progress stripe animation (@keyframes sailstripes) is gone"; ok=0; }
grep -q '\.fill\.running' "$SRC/ui.html" || { fail UI-05 "the .fill.running bar style is gone"; ok=0; }
grep -Eq "running" "$SRC"/app.js "$SRC"/torrents_ui.js || { fail UI-05 "no script marks an active bar as running"; ok=0; }
[ $ok = 1 ] && pass UI-05 "stripe animation, .fill.running style and the script that sets it are present"

# ---- UI-06 tables sort by any column header -------------------------------------------------------------------------
ok=1
grep -q 'function sortableTable' "$SRC/app.js" || { fail UI-06 "sortableTable() is gone from app.js"; ok=0; }
for k in torrent-list torrent-files torrent-peers torrent-trackers; do
  grep -q "sortableTable(.*'$k'" "$SRC/torrents_ui.js" || { fail UI-06 "torrent table '$k' is no longer made sortable"; ok=0; }
done
grep -q 'downloadSort' "$SRC/app.js" || { fail UI-06 "the Downloads list sort is gone"; ok=0; }
[ $ok = 1 ] && pass UI-06 "sorting present on Downloads and the four torrent tables"
unsorted=$(grep -n "h('table'" "$SRC"/*.js 2>/dev/null | grep -v sortableTable | wc -l | tr -d ' ')
[ "$unsorted" -gt 0 ] && warn UI-06 "$unsorted table(s) built with h('table' on a line without sortableTable: check by hand that each one sorts"

# ---- UI-07 port and connection pills on the Torrents tab only -------------------------------------------------------
ok=1
n=$(grep -Ec "(bar|ed)\.classList\.toggle\('hidden', *currentTabId *!== *'torrents'\)" "$SRC/app.js")
[ "$n" -ge 2 ] || { fail UI-07 "the netBar pill and the edition pill must both toggle 'hidden' on currentTabId!=='torrents' (found $n of 2)"; ok=0; }
grep -E "^ *function tab\(" -A25 "$SRC/app.js" | grep -q 'refreshPortInUse()' || { fail UI-07 "tab() no longer calls refreshPortInUse(), so the pills would not hide when you leave Torrents"; ok=0; }
[ $ok = 1 ] && pass UI-07 "both header pills are gated to the Torrents tab and re-evaluated on every tab change"

# ---- UI-08 corrupt piece database cannot take the app down ----------------------------------------------------------
ok=1
G="$SRC/piece_db_guard.go"
need "$G" UI-08 || ok=0
if [ $ok = 1 ]; then
  grep -q 'func (e \*torrentEngine) fileStorage' "$G" || { fail UI-08 "fileStorage() (the guarded storage) is gone"; ok=0; }
  grep -q 'recover()' "$G" || { fail UI-08 "piece_db_guard.go no longer recovers panics"; ok=0; }
  # Nothing outside the guard may build a piece database or a file storage of its own.
  raw=$(grep -nE 'storage\.(NewBoltPieceCompletion|NewSqlitePieceCompletion|NewMapPieceCompletion|NewFile\(|NewMMap)' "$SRC"/*.go | grep -v '_test.go' | grep -v 'piece_db_guard.go')
  [ -z "$raw" ] || { fail UI-08 "unguarded storage construction outside piece_db_guard.go: $(echo "$raw" | head -3 | tr '\n' ' ')"; ok=0; }
  # Every torrent spec that sets Storage must use the guarded one.
  badspec=$(grep -nE '\.Storage *=' "$SRC"/torrent*.go | grep -v '_test.go' | grep -v 'e\.fileStorage(')
  [ -z "$badspec" ] || { fail UI-08 "a torrent spec uses storage other than e.fileStorage(): $(echo "$badspec" | head -3 | tr '\n' ' ')"; ok=0; }
  # Torrents added without their own spec (AddMagnet, AddTorrentSpec) fall back to the client default, so that must be guarded too.
  grep -qE 'DefaultStorage *= *e\.fileStorage\(' "$SRC"/torrent*.go || { fail UI-08 "the torrent client's DefaultStorage is not the guarded storage, so magnets and added .torrent files bypass the guard"; ok=0; }
  grep -q 'validatePieceDatabase(dir)' "$G" || { fail UI-08 "pieceGuardFor() no longer runs validatePieceDatabase() before a folder's piece database is opened"; ok=0; }
  [ $ok = 1 ] && pass UI-08 "guarded storage used everywhere, panics recovered, no raw piece database construction"
fi

# ---- UI-09 a corrupt saved-torrents file or entry cannot stop startup, and a broken torrent stays visible ---------------
ok=1
S="$SRC/torrent_store.go"
need "$S" UI-09 || ok=0
if [ $ok = 1 ]; then
  grep -q 'recover()' "$S" || { fail UI-09 "torrent_store.go has no recover(): one bad saved torrent could crash the restore"; ok=0; }
  grep -q 'func (e \*torrentEngine) Restore' "$S" || { fail UI-09 "Restore() is gone"; ok=0; }
  [ -f "$SRC/startup_resilience_test.go" ] || { fail UI-09 "startup_resilience_test.go (the restore regression tests) is gone"; ok=0; }
  [ $ok = 1 ] && pass UI-09 "restore recovers per torrent and its regression test file exists"
fi

# ---- UI-10 unfinished downloads delete their .part files ------------------------------------------------------------
ok=1
D="$SRC/delete_files.go"
need "$D" UI-10 || ok=0
if [ $ok = 1 ]; then
  grep -q 'prefix := "\.sail-" + j\.ID' "$D" || { fail UI-10 "delete_files.go no longer collects the job's .sail-<id> working files"; ok=0; }
  grep -q '"\.part"\|\.part' "$SRC/delete_files_test.go" || { fail UI-10 "delete_files_test.go no longer covers .part files"; ok=0; }
  grep -q 'p + "\.part"' "$SRC/torrent_engine.go" || { fail UI-10 "torrent removal no longer deletes name.part files"; ok=0; }
  [ $ok = 1 ] && pass UI-10 "working-file deletion for downloads and torrents present, test covers .part"
fi

# ---- UI-11 the state route never blocks on the engine lock ----------------------------------------------------------
ok=1
T1="$SRC/torrent_discovery.go"; T2="$SRC/torrent_port.go"
for fn in "listenPort:$T1" "connectability:$T2"; do
  name="${fn%%:*}"; file="${fn#*:}"
  if ! awk -v n="$name" '$0 ~ "func \\(e \\*torrentEngine\\) " n "\\(" {on=1} on&&/TryLock\(\)/{found=1} on&&/^}/{exit} END{exit !found}' "$file"; then
    fail UI-11 "$name() must use e.mu.TryLock(); it no longer does ($file)"; ok=0
  fi
done
# Inside the state route block, no blocking lock call on the engine.
blk=$(awk '/route == "state" && r\.Method == "GET"/{on=1} on{print} on&&/^\t}$/{exit}' "$SRC/main.go")
if [ -z "$blk" ]; then fail UI-11 "could not find the state route in main.go; the anchor moved, update this script"; ok=0
elif echo "$blk" | grep -Eq '\.torrents\.mu\.Lock|e\.mu\.Lock|torrents\.(Add|Restore|start)\('; then
  fail UI-11 "the state route now takes the engine lock or calls an engine method that does"; ok=0
fi
[ -f "$SRC/torrent_connect_nowait_test.go" ] || { fail UI-11 "torrent_connect_nowait_test.go is gone"; ok=0; }
[ $ok = 1 ] && pass UI-11 "state route reads the engine through TryLock only; its no-wait test exists"

# ---- UI-12 nothing he already had disappears between builds ---------------------------------------------------------
if [ -f "$BASELINE" ]; then
  extract_facts > /tmp/sail-ui-now.$$ 
  missing=$(LC_ALL=C comm -23 "$BASELINE" /tmp/sail-ui-now.$$)
  rm -f /tmp/sail-ui-now.$$
  if [ -z "$missing" ]; then
    pass UI-12 "every route, tab, element id, language file and English string in the last published build is still here ($(wc -l < "$BASELINE") facts)"
  else
    cnt=$(echo "$missing" | wc -l | tr -d ' ')
    fail UI-12 "$cnt thing(s) from the last published build are gone:"
    echo "$missing" | head -40 | sed 's/^/        missing: /'
    [ "$cnt" -gt 40 ] && echo "        ... and $((cnt-40)) more"
  fi
else
  fail UI-12 "scripts/ui-baseline.txt is missing (create it from the last published build with --update-baseline)"
fi

# ---- UI-13 version string matches the build number ------------------------------------------------------------------
V="$SRC/version.go"
if need "$V" UI-13; then
  base=$(sed -n 's/^[[:space:]]*baseVersion[[:space:]]*=[[:space:]]*"\(.*\)"/\1/p' "$V")
  major=$(sed -n 's/^[[:space:]]*buildMajor[[:space:]]*=[[:space:]]*\([0-9]*\).*/\1/p' "$V")
  sub=$(sed -n 's/^[[:space:]]*buildSub[[:space:]]*=[[:space:]]*\([0-9]*\).*/\1/p' "$V")
  if [ "${sub:-0}" = "0" ]; then have="$major"; else have="$major.$sub"; fi
  want="${BUILD##*build }"; want="${want##* }"
  if [ -z "$major" ]; then fail UI-13 "could not read buildMajor from version.go"
  elif [ "$have" = "$want" ]; then pass UI-13 "version.go says $base Beta build $have, matching build $want"
  else fail UI-13 "version.go says build $have but this package is build $want"; fi
fi

# ---- result ---------------------------------------------------------------------------------------------------------
echo
if [ "$NOTES" = 1 ]; then
  echo "Rules checked automatically (docs/ui-rules.md):"
  for p in "${PASSED[@]}"; do echo "- ${p%%  *}: ${p#*  }"; done
  echo "Checked by hand on Windows before sending: see the manual list in docs/ui-rules.md"
  echo
fi
if [ ${#FAILS[@]} -gt 0 ]; then
  echo "UI RULES CHECK FAILED for build $BUILD: ${#FAILS[@]} problem(s)"
  for f in "${FAILS[@]}"; do echo "  - $f"; done
  echo "No package may be built until these are fixed. docs/ui-rules.md says where each rule came from."
  exit 1
fi
echo "UI rules check passed for build $BUILD (${#PASSED[@]} automatic checks). The manual rules in docs/ui-rules.md still apply."
