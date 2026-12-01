# Sail for macOS, phase 1: the app and the DMG

Date: 2026-12-01
Status: draft, waiting for approval (builder check done)

## Intent

Sail today runs only on Windows. The README lists macOS as "coming later" and asks for help. The owner wants a real
Mac version that people download as a `.dmg`, open, and install the usual Mac way: a designed window shows the Sail
icon on the left and the Applications folder on the right, and the user drags the icon onto Applications.

This document covers **phase 1 only**: a working `Sail.app` and its DMG. Phases 2 (video tools on macOS) and 3
(Keychain for saved logins, clipboard watch, sounds, start at login, in-app update) get their own designs later.

## Goals

- `Sail.app`, a Universal app (Apple Silicon and Intel), macOS 13 Ventura or newer.
- The same Sail UI as on Windows (the existing HTML/JS in `src/`), shown in a native window.
- The separate windows Windows has (preflight/review, progress, quality, complete, playlistdone) open as their own
  Mac windows.
- A menu-bar icon (the Mac equivalent of the Windows tray icon): Open Sail, and Quit Sail (pauses downloads).
- Closing the main window keeps Sail running in the menu bar, like closing to tray on Windows. Cmd-Q and the menu
  bar's Quit really quit.
- Direct downloads, queues, schedules, categories, batch, checksums and the browser extension connection work.
- Choosing a download folder opens the native Mac folder picker. "Open folder" and links open in Finder / the default
  browser.
- Data lives in `~/Library/Application Support/Sail`, never inside the app bundle.
- A `Sail-<version>-mac.dmg` built by one script, with the designed install window.

## Non-goals (phase 1)

- Video and audio download (yt-dlp, Deno, FFmpeg). The UI must say clearly that video tools are not available on
  macOS yet instead of offering a Download tools button that fails.
- Saved logins (today they are protected with Windows DPAPI). On macOS the feature reports "not available on this
  system yet", the same way it already behaves on non-Windows.
- Clipboard watch, completion sounds, start at login, in-app update. Each must be hidden or show "not available on
  macOS yet", never a broken button.
- Apple Developer ID signing and notarization (the owner has no paid Apple account for now).
- Mac App Store.

## Anti-goals

- Breaking or changing the Windows build. Every Go change is behind a `darwin` build tag or a `runtime.GOOS ==
  "darwin"` check; Windows behavior and the Windows tests stay identical.
- A Mac version where buttons appear and then fail. Anything not ported is hidden or clearly labelled.
- Storing anything inside `Sail.app` at runtime (it breaks the code signature and is read-only for many users).

## Constraints

- No paid Apple account: the app is **ad-hoc signed** (`codesign --sign -`), which Apple Silicon requires to run at
  all. Gatekeeper will block the first open. Since macOS 15, Control-click > Open no longer bypasses it; the user
  must use System Settings > Privacy & Security > Open Anyway. The DMG and the README explain this.
- Built on a Mac: needs Xcode Command Line Tools (present) and Go (not installed yet; install with Homebrew).
- The Go module stays one module; the engine is built twice (`GOARCH=arm64` and `amd64`) and joined with `lipo`.
- License is GPL-3.0; the Swift host is part of this repository under the same license.

## Approaches considered

1. **Go with a small cgo/Objective-C layer** (`desktop_darwin.go` opening a WKWebView and an NSStatusItem from
   inside the Go process). One language, fits the existing `runDesktop` design. Rejected by the owner in favor of 2.
2. **Swift host app that runs the Go engine as a child process** — **chosen by the owner.** Native Mac code in
   Swift (window, menu bar, notifications are easiest there); the Go engine runs without a window. Costs: two
   languages, and a small message channel between them because the engine decides when separate windows open.
3. Open the UI in the default browser. Cheapest, but it is not a Mac app; dropped.

## Design

### Bundle layout

```
Sail.app/
  Contents/
    Info.plist            CFBundleIdentifier io.github.pandaboss70.sail (builder may adjust), LSMinimumSystemVersion 13.0,
                          LSUIElement false, CFBundleShortVersionString = baseVersion, CFBundleVersion = buildNumber
    MacOS/Sail            Swift host (Universal)
    MacOS/sail-engine     Go engine (Universal)
    Resources/Sail.icns   from assets/sail-icon.svg / src/sail-icon.png
    Resources/Browser-Extension/   copy of src/extension
```

The browser extension folder ships inside the bundle; Sail's Browser connection page gets a "Show extension folder"
action that copies it to `~/Library/Application Support/Sail/Browser-Extension` and reveals it in Finder (Chrome's
Load unpacked cannot easily pick a folder inside an app bundle, and the copy must survive app updates).

### The Swift host (`src/mac/`)

A small AppKit app in Swift, built with `swiftc` (or a SwiftPM package) from a script — no Xcode project required.

- On launch: create `~/Library/Application Support/Sail`, start `sail-engine` with environment
  `SAIL_DATA_DIR=<that folder>` and `SAIL_HOST=mac`, read its stdout.
- Single instance comes from macOS itself (one copy of an app bundle). Re-opening the app (Dock click, Launchpad)
  shows the main window.
- Main window: `NSWindow` + `WKWebView` loading the engine's address. Size and position remembered with
  `setFrameAutosaveName`. Closing it hides it; the app keeps running in the menu bar.
- Menu bar icon (`NSStatusItem`, template image of the sail): Open Sail, Quit Sail.
- Standard app menu with Cmd-Q, Edit menu (so Cmd-C/Cmd-V/Cmd-A work inside the web view), Window menu.
- Separate windows: opened when the engine asks (see channel). One window per `kind=id`; a second request for the same
  one brings it to the front. Titles follow the Windows titles ("Sail · Download progress", …).
- `window.sailCloseView()` is provided to the page through a `WKUserScript` + `WKScriptMessageHandler`, so
  `closeAuxiliaryView()` in `app.js` closes the native window as on Windows.
- Links with `target=_blank` or to non-local hosts open in the default browser, never inside the web view.
- Notifications: `UNUserNotificationCenter` for "download complete" when the engine asks. If permission is refused
  or unavailable (ad-hoc signing), nothing breaks; the in-app completion window still appears.
- Quit: tell the engine to shut down (see channel), wait up to 5 s for it to exit, then terminate. If the engine
  exits by itself or crashes, the host shows an alert with the last log lines' location and quits.

### Engine ↔ host channel

Plain text lines, no new network surface.

- Engine → host: lines on stdout starting with `@sail-host ` followed by one JSON object, e.g.
  `{"op":"ready","url":"http://127.0.0.1:PORT/TOKEN/"}`, `{"op":"open","kind":"progress","url":"…#progress=ID"}`,
  `{"op":"notify","title":"…","body":"…"}`, `{"op":"raise"}`. Other stdout lines are ignored (logged).
- Host → engine: the host keeps the engine's stdin open. A line `quit` asks for a clean shutdown (the same path as
  closing the Windows main window: `prepareDesktopClose`, then exit). If stdin reaches EOF (host died), the engine
  shuts down the same way, so no orphan engine keeps the port.

### Go engine changes (all macOS-only)

- `main.go`: when `SAIL_HOST=mac`, set `a.desktop = true` but do not call `runDesktop`; print the `ready` line, serve,
  and wait for `quit`/EOF on stdin. Windows path unchanged.
- `preflight.go` `openAuxWindow`: on darwin with `SAIL_HOST=mac`, print an `open` line instead of returning early.
- `showMainBalloon` / completion notify on darwin: print a `notify` line.
- `raiseMainWindow` on darwin: print `raise`.
- `chooser_darwin.go`: `chooseFolder` runs `osascript` "choose folder" with the initial folder; Cancel returns the
  existing "cancelled" result the UI already handles.
- `openBrowser` / `openFolder`: use `/usr/bin/open` on darwin.
- `sailDataDir`: `SAIL_DATA_DIR` is already honored; the host always sets it. A bare `sail-engine` run without it
  keeps today's behavior (for tests).
- Desktop-only endpoints that check `runtime.GOOS == "windows"` keep refusing on darwin unless listed above.
- UI: where Windows-only features are offered (video tools download, saved logins, clipboard, sounds, start with
  Windows, Download and install update), use the existing `platform` value (`darwin/arm64`, `darwin/amd64`) to hide
  them or show "Not available on macOS yet". "Check for updates" may stay if it only links to the Releases page.
- Every new string goes through the existing locale files (all ten languages; English text where a translation is
  missing, following how the project already handles missing keys).

### Safe file publishing on macOS (the biggest Go task)

Found by the builder check: direct downloads do **not** work on darwin today. `stage_handle_other.go` (build tag
`!linux && !windows`) returns `errors.ErrUnsupported` for `linkStageNoReplace`, `openPartForPublish`,
`reopenReadOnly`, `openOutputForCheck` and `openExclusiveVerifyCopy`, and `ordinary_publish_handle.go`, `parallel.go`,
`part_ownership.go`, `resume_wire.go` and `login_retry_publish.go` depend on them. The Linux versions use `O_TMPFILE`
and `linkat` through `/proc/self/fd`, which macOS lacks.

Call (ours, the owner may override): write `stage_handle_darwin.go` (and narrow the `_other` tag to exclude darwin)
that keeps the **same guarantees** the Linux/Windows versions and their audit tests check — never overwrite an
existing final file, never follow a symlink planted at the target, publish the bytes that were verified — using
macOS tools: `O_NOFOLLOW`/`O_EXCL` opens, `renamex_np(..., RENAME_EXCL)` or `link(2)` for no-replace publish,
`fcntl(F_GETPATH)` and `fstat` device/inode comparison in place of `/proc/self/fd` re-opens. Where macOS cannot give
an identical guarantee, the gap is written down in the code and in this document, never silently dropped.

Written-down gap: on a volume with neither hard links nor `RENAME_EXCL` (exFAT, FAT) the publish copies into a final
created exclusively, so a crash in the middle of that copy leaves a truncated file under the final name; the verified
bytes stay at the stage and the publish recovery's hash check refuses that file instead of accepting it as finished.
Every darwin publish also sets `com.apple.quarantine` on the file through its handle, so Gatekeeper checks downloaded
apps, installers and scripts as it does for a browser's downloads.

The same goes for the other darwin stubs that matter for direct downloads:
- `move_aside_rename_other.go` → darwin version with `renamex_np(RENAME_EXCL)` (moving an existing file aside on a
  name clash).
- `server_date_other.go` → darwin version with `os.Chtimes` on the open file's path.
- `sync_candidate_commit_other.go` / `sync_baseline_other.go` → darwin versions on the same primitives.
- The no-replace move in the tools installer belongs to phase 2 (video tools) and stays unsupported.

### Separate windows when closed

Call (ours): closing a progress window on the Mac hides it; the menu-bar menu lists the currently open-able
separate windows ("Download progress — file name") so they can be brought back, matching the Windows behavior
where a closed progress window lives on behind its own tray icon (`tray_policy.go`). The host tells the engine nothing
about hiding; the engine's existing view state is unchanged.

### Build script (`src/packaging/build-mac.sh`)

1. `go build` the engine for arm64 and amd64 (`CGO_ENABLED=0`, `-trimpath -ldflags "-s -w"`), `lipo` them.
2. Build the Swift host for `arm64-apple-macos13` and `x86_64-apple-macos13`, `lipo` them.
3. Make `Sail.icns` from the PNG/SVG with `sips` + `iconutil`.
4. Assemble `Sail.app`, write `Info.plist` from the Go version constants.
5. `codesign --force --deep --sign -` (ad-hoc), with hardened runtime off (no entitlements needed).
6. Build the DMG (below), and write its SHA-256 next to it.

### The DMG

Built with `create-dmg` (Homebrew; a shell script around `hdiutil` and Finder AppleScript).

- Volume name: `Sail <version>`; volume icon: the Sail icon.
- Window about 660 × 420 points, no toolbar/sidebar, icon size 128.
- Background: `src/packaging/mac/dmg-background.png` plus `dmg-background@2x.png` (combined to a multi-resolution
  TIFF), made from an SVG source kept in the repo. Design: Sail's dark navy (`#1b2a41`) to deep teal gradient as on
  the Sail brand, soft wave line at the bottom, a light curved arrow from the app slot to the Applications slot, and
  under it one small line: "First open: System Settings › Privacy & Security › Open Anyway".
- `Sail.app` at the left slot, an `Applications` symlink at the right slot, aligned to the arrow.

Sketch:

```
┌──────────────────────── Sail 0.8.2 ────────────────────────┐
│                                                            │
│        ⛵                                    📁            │
│       Sail          ─────────────────▶     Applications    │
│                                                            │
│     First open: System Settings › Privacy & Security ›     │
│                       Open Anyway                          │
└────────────────────────────────────────────────────────────┘
```

### Versions and releases (decided by the owner)

The DMG and the Windows ZIP ship **in the same GitHub release with the same version** (`baseVersion` and
`buildNumber` from `version.go`). One build number covers both packages of a release; building the Mac package does
not raise it on its own. `SHA256SUMS.txt` lists both files. On macOS, "Check for updates" looks for a
`Sail-*-mac.dmg` asset (a darwin-only asset pattern next to the existing `Sail-*-Portable.zip` one in
`selfupdate.go`) and offers to open the release page; "Download and install" stays Windows-only in phase 1.

### Docs

- README: macOS row says "Available (DMG, Beta)", with install steps and the Open Anyway step with the reason (no
  paid Apple signing yet), and the phase-1 limits (no video yet).
- BUILDING.md: how to build on a Mac.
- CHANGELOG entry.

## Testing

- Existing `go test ./...` must stay green on Windows/Linux. On macOS, every test of shared logic must pass; tests
  that check Linux- or Windows-only mechanics get the matching build tag, and each darwin primitive above gets its own
  darwin test of the same guarantees (call: ours).
- New Go tests for the host channel (ready/open/notify lines are well formed; stdin EOF triggers shutdown) and the
  darwin chooser/open helpers where they can be tested without UI.
- Manual check on this Mac (arm64): mount the DMG, drag to Applications, Open Anyway, start a direct download, see
  the progress and complete windows, close and reopen the main window from the menu bar, Quit, relaunch and see the
  list restored, connect the browser extension.
- Intel: the Universal binary is checked with `lipo -info`; a real Intel run is a known gap unless a tester has one.

## Left to the builder

- Exact Swift file layout, SwiftPM vs. plain `swiftc`.
- The bundle identifier string.
- Exact pixel art of the DMG background within the description above (must be reviewed with the owner as an image
  before release).
- Whether `create-dmg` is vendored or installed from Homebrew by the script.
