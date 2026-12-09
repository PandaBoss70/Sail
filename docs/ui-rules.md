# Sail UI rules

Standing rules from Ziad. Every build must keep every one of them. Each line says where the rule came from and how it is checked.

- **Auto** rules are checked by `scripts/check-ui-rules.sh`, which runs before any package is built.
- **Manual** rules cannot be checked from the source tree. They are checked by hand on Windows before a build is sent.

Message ids are Ziad's messages on the Instinct chat. "Brief" means the instruction Main gave on Dec 9 for this checklist.

Run it: `scripts/check-ui-rules.sh <build>` (for example `scripts/check-ui-rules.sh 3.7`). It exits 1 and lists what failed.

## Automatic rules

| Id | Rule | Came from | How it is checked |
|---|---|---|---|
| UI-01 | The layout is never wider than the window. No horizontal scroll. | Brief; sail-product "tables and panels must fit their area" (Dec 7 ~2:57 AM) | `overflow-x:hidden` on html/body in theme.css or ui.html |
| UI-02 | The left navigation never scrolls away with the page. | Brief | The `nav` rule in ui.html is `position:sticky` with a viewport height |
| UI-03 | The window fits the monitor work area, including display scaling (his laptop runs 125%). A saved size that is too big is not restored. | Brief; comments in window_geometry_windows.go and window_policy.go | `clampSavedWindow`, `fitWindow`, the work-area query and the DPI query are present and called |
| UI-04 | Page zoom is pinned to 1 after the view is created and after every navigation. An old WebView2 profile must not make pages bigger than the window. | Brief; Dec 9 2:11 AM "not a zoom problem" report, where the same build behaved differently over an old install | `PinZoom` sets factor 1; every `Navigate(` in the Go source has `PinZoom(` within 2 lines |
| UI-05 | Progress bars animate while a download or torrent runs. | Brief | `@keyframes sailstripes`, `.fill.running`, and script that sets `running` are present |
| UI-06 | Every table sorts by any column header. First click puts the active rows first, a second click reverses. | phonemsg-01M9BA7XAT3AF9Z931NASM60MY (Dec 8 7:11 PM, "in the whole program"); phonemsg-01M9BFFE2T4FTDJYRFME0GFXM7 | `sortableTable` exists and wraps the Downloads list and the four torrent tables. A warning lists any other table built without it |
| UI-07 | The port and connection pills show on the Torrents tab only, and the edition pill with them. | phonemsg-01M9BA9RAZ1N2A1QH7HYAYC5F5 (Dec 8 7:12 PM); phonemsg-01M9BFCH6BHVKYSBP4BQW7X39Y (Dec 8 8:41 PM); again Dec 9 1:29 AM | Both pills toggle `hidden` on `currentTabId!=='torrents'`, and `tab()` re-evaluates them on every tab change |
| UI-08 | A corrupt piece database never takes the app down. The torrent stays in the list as broken and can be removed. | phonemsg-01M9BXN0VT01GJFC4H1RZJAFA0 (Dec 9 12:51 AM, app would not open); phonemsg-01M9C0K18HDYZN9ZJS8PXTPEQD; phonemsg-01M9C2AMS4X748HZFKMGYXMHRB | Every storage is built through `fileStorage`; no raw piece database or file storage outside piece_db_guard.go; the client `DefaultStorage` is the guarded one; the guard recovers panics and validates before opening |
| UI-09 | A corrupt saved-torrents file or entry never stops startup. | Same messages as UI-08 | `Restore` recovers per torrent; `startup_resilience_test.go` exists |
| UI-10 | Deleting unfinished downloads and torrents deletes their `.part` files and segments. | phonemsg-01M8MJYVY2G8KJ7TD21HVFTH5F (Nov 29); phonemsg-01M9C0FGPD3J5QC39HJ2F9BQ2R (Dec 9 1:40 AM) | `delete_files.go` collects `.sail-<id>*`; torrent removal deletes `name.part`; `delete_files_test.go` covers `.part` |
| UI-11 | The state route never blocks on the engine lock. | Brief; torrent_connect_nowait_test.go | `listenPort` and `connectability` use `TryLock`; the state route block takes no engine lock; the no-wait test file exists |
| UI-12 | Nothing he already had disappears between builds. | phonemsg-01M96BEZDT1V8BSY388F8C3NGG (Dec 6); phonemsg-01M96R7R9S4E9JPQBQMQ99AEB9; sail-product "Fixes never change anything else" | Routes, tab names, element ids, language files and English strings of the last published build are in `scripts/ui-baseline.txt`; every one must still exist |
| UI-13 | The version string matches the build number, and the builds are named version first (0.10.0 Beta build 3.7). | sail-product, version rules (msgs phonemsg-01M8PD7BZDF0PQFS21G1G2AMYN, Dec 3 private/public numbering) | `version.go` is compared with the build number given to the script |

### Changing the baseline (UI-12)

`scripts/ui-baseline.txt` is the last build published on GitHub. Update it only after a build is published: `scripts/check-ui-rules.sh --update-baseline`. If a line has to go because Ziad asked for its removal, remove that line in the same change and name his message in the commit. A removal nobody asked for must fail the build.

## Manual rules (not verifiable from the source)

Check each one on Windows with the new Setup and Portable builds, and over an existing install with a real data folder.

| Id | Rule | Came from |
|---|---|---|
| M-01 | The update window shows once per launch. After Cancel it stays away until the program is closed completely and opened again. | phonemsg-01M9BG8N7FYEBGB40WTS3KF8J9 (Dec 8 8:57 PM) |
| M-02 | Exit from the tray leaves no process behind. Opening Sail again never says it is already running. | phonemsg-01M9BHPVF3T2127BBYZ1S26BW2 (Dec 8 9:22 PM) |
| M-03 | The log records from launch and is never empty. | Dec 9 1:09 AM and phonemsg-01M9C29V4Y7D0BM60V3VEEY5C2; sail-product logging rule |
| M-04 | One build carries everything Ziad listed. No "in the next build" for something he asked for in this one. | phonemsg-01M9BFFE2T4FTDJYRFME0GFXM7; phonemsg-01M9C2Q3FWH8N691QZX8BWE94K |
| M-05 | A fix changes only what was asked. Compare with the last good build before sending. | sail-product, Dec 6 to 7 |
| M-06 | The source code is uploaded with every build, so a wiped workspace cannot lose it. | Dec 9 12:18 AM |
| M-07 | Updating over an existing install works, including a data folder that holds a bad `torrents.json`. | Dec 9 2:11 AM |
| M-08 | Add torrent starts the torrent and it appears in the Torrents list, from the window, a dropped magnet and the extension. | Dec 9 1:02 to 1:06 AM |
| M-09 | The Help page is not blank. Batch links does not crash the program. | Dec 9 2:06 AM |
| M-10 | On the 125% display the window opens inside the screen, nothing is clipped, the sidebar is in place. | Brief |
| M-11 | Progress bars visibly animate. Tables visibly sort when a header is clicked. | Brief |
| M-12 | Standing rules from sail-product: no CMD windows, Arabic first in the language list, Apply and Cancel last, right-click menus, no Windows menu bar, 11 languages, Keep or Delete after streaming, tool folders repair themselves. | `/memory/knowledge/preferences/sail-product.md` |
| M-13 | Release steps in `sail-release` are followed, and the Guide file goes to Discord only when it changed. | `/memory/knowledge/procedures/sail-release.md`; Dec 9 12:24 AM |

## Adding a rule

When Ziad states a new standing rule, or a fault is fixed after he reports it, add a row here the same day. If it can be checked in the tree, add a check to `scripts/check-ui-rules.sh` with the same id and a negative test (break the thing on a copy and see the check fail).
