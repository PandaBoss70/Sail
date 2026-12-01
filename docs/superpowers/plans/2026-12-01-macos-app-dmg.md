# Sail for macOS, phase 1: Implementation Plan

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:subagent-driven-development (recommended) or superpowers:executing-plans to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** A Universal `Sail.app` (Swift host + Go engine) that does direct downloads on macOS, shipped as a designed drag-to-Applications DMG.

**Architecture:** The Swift host owns windows, the menu-bar icon and notifications; it starts `sail-engine` (the existing Go program) with `SAIL_HOST=mac` and talks to it over the engine's stdin/stdout (`@sail-host {json}` lines out, `quit` in). The Go side gets darwin versions of the file-publishing primitives that are stubs today, plus small darwin helpers. A shell script builds both, assembles and ad-hoc signs the bundle, and makes the DMG with `create-dmg`.

**Tech Stack:** Go 1.26 (`golang.org/x/sys/unix`), Swift 5 / AppKit / WebKit / UserNotifications (built with `swiftc`, no Xcode project), `lipo`, `sips`, `iconutil`, `codesign`, `create-dmg` (Homebrew).

**Spec:** `docs/superpowers/specs/2026-12-01-macos-app-dmg-design.md`

## Global Constraints

- macOS 13.0 minimum (`LSMinimumSystemVersion 13.0`, Swift target `-target arm64-apple-macos13` / `x86_64-apple-macos13`).
- Universal: both engine and host are `lipo`-joined arm64 + x86_64.
- Windows behavior and Windows/Linux tests must not change. Every Go change is in a `_darwin.go` file, or behind `runtime.GOOS == "darwin"` / `macHost()`.
- Nothing is written inside `Sail.app` at runtime. Data folder: `~/Library/Application Support/Sail` (passed as `SAIL_DATA_DIR`).
- Ad-hoc signing only: `codesign --force --deep --sign -`. No hardened runtime, no entitlements.
- Version comes from `src/version.go` (`baseVersion`, `buildNumber`); the Mac build never changes it. DMG name: `Sail-<baseVersion>-beta.<buildNumber>-mac.dmg` (builder: match the Windows ZIP naming in `packaging/make-portable.sh`, replacing `-Portable.zip` with `-mac.dmg`).
- Features not ported in phase 1 (video tools, saved logins, clipboard watch, sounds, start at login, Download and install update) are hidden or show "Not available on macOS yet" — never a button that fails.
- Every new UI string is added to all 11 files in `src/locales/` (English text where no translation is written, as the project already does).
- Bundle id: `io.github.pandaboss70.sail`.

## Review Focus

1. **Final name already exists** in the download folder → Sail never overwrites it; it behaves exactly as on Linux (the existing name-clash path). Test in Task 1.
2. **Download folder on a volume without hard links** (exFAT USB stick, SMB share) → `link` fails with `ENOTSUP`/`EPERM`/`EXDEV`; publish falls back to `renamex_np(RENAME_EXCL)` after a dev/inode check and the file is never lost. Test with an injected link error in Task 1.
3. **Host killed (Force Quit, crash)** → engine sees stdin EOF, runs the clean shutdown and exits; relaunching Sail gets the same port and token. Test in Task 2.
4. **Folder paths with spaces, quotes, Arabic text** in the folder picker's initial folder → passed to `osascript` as an argument (`on run argv`), never spliced into the script text. Test in Task 3.
5. **Engine fails to start or exits early** (port block busy, data folder unwritable) → the host shows an alert naming the log folder and quits; no window stuck on a blank page. Checked in Task 5's manual run.

---

### Task 0: Toolchain and baseline

**Files:** none committed.

- [ ] **Step 1:** `brew install go create-dmg`. Check: `go version` prints `go1.26` or newer (if Homebrew's Go is older than `src/go.mod`'s `go 1.26.0`, let `GOTOOLCHAIN=auto` fetch it).
- [ ] **Step 2:** From `src/`: `go build ./... && go vet ./...` on darwin. Record what fails to compile.
- [ ] **Step 3:** From `src/`: `go test ./... 2>&1 | tee "$SCRATCH/baseline-darwin.txt"` (SCRATCH = the session scratchpad). This list of failing tests is the baseline that Tasks 1–3 must bring to green or tag.

### Task 1: Darwin file-publishing primitives

**Files:**
- Modify build tags: `src/stage_handle_other.go`, `src/move_aside_rename_other.go`, `src/server_date_other.go`, `src/sync_baseline_other.go` → `//go:build !linux && !windows && !darwin`; `src/sync_candidate_commit_other.go` → `//go:build !linux && !darwin`.
- Create: `src/stage_handle_darwin.go`, `src/move_aside_rename_darwin.go`, `src/server_date_darwin.go`, `src/sync_baseline_darwin.go`, `src/sync_candidate_commit_darwin.go`
- Test: `src/stage_handle_darwin_test.go`, `src/server_date_darwin_test.go`

**Interfaces (unchanged signatures, must match the Linux files):**
- `openExclusiveStage(dir, name string) (*os.File, error)` — same as `_other` (os.OpenRoot + O_EXCL).
- `linkStageNoReplace(f *os.File, final string) error`
- `isCrossDevice(e error) bool`
- `openPartForPublish(path string, flags int) (*os.File, error)` — `O_NOFOLLOW`, refuse non-regular (copy Linux).
- `openUnnamedStage(dir string) (*os.File, bool)` — returns `nil, false` (macOS has no O_TMPFILE; callers already handle false).
- `reopenReadOnly(f *os.File) (*os.File, error)`
- `openOutputForCheck(path string) (*os.File, error)`, `openExclusiveVerifyCopy(dir, name string) (*os.File, error)` — copy Linux.
- `renameNoReplaceIn(root *os.Root, folder, old, new string) error`
- `openServerDateStage(path string) (*os.File, error)`, `setOpenFileServerDate(f *os.File, when time.Time) error`, `linkOpenServerDateStage(f *os.File, stage, final string) error`
- `openSyncBaselineFile(path string) (*os.File, error)` — copy Linux.
- `commitSyncCandidateCopy(root *os.Root, source, target string) error`, `supportsSyncCandidateCopy() bool` → true.
- New internal helper in `stage_handle_darwin.go`: `currentPath(f *os.File) (string, error)` via `fcntl(F_GETPATH)` (`unix.FcntlGetpath` or a raw `unix.Syscall(SYS_FCNTL, fd, F_GETPATH, buf)` with a `MAXPATHLEN` buffer), and `sameFile(a, b *unix.Stat_t) bool` comparing `Dev` and `Ino`.

**Algorithms (not determined by the signatures):**
- `linkStageNoReplace`: `p := currentPath(f)`; `fstat(f)`; open `filepath.Dir(final)` with `os.OpenRoot`, take its fd; `unix.Linkat(AT_FDCWD, p, dirfd, base(final), 0)` (no follow). On success `fstatat(dirfd, base, AT_SYMLINK_NOFOLLOW)` and require `sameFile` with f; if not the same, `unlinkat` the name just created and return an error ("the temporary data changed while it was being published"). If `Linkat` fails with `ENOTSUP`, `EPERM` or `EXDEV` (volumes without hard links): `fstatat` p, require `sameFile` with f, then `unix.RenameatxNp(AT_FDCWD, p, dirfd, base, unix.RENAME_EXCL)`; `EEXIST` passes through unchanged so the existing clash handling runs. Write the remaining race window (between F_GETPATH and link) as a comment: it is the documented macOS gap the spec asks for.
- `reopenReadOnly`: `p := currentPath(f)`; open `p` with `O_RDONLY|O_NOFOLLOW|O_CLOEXEC`; require `sameFile` with f, else close and error.
- `renameNoReplaceIn` and `commitSyncCandidateCopy`: `root.Open(".")` fd, then `unix.RenameatxNp(fd, old, fd, new, unix.RENAME_EXCL)`.
- `openServerDateStage`: Linux version with `O_NONBLOCK` dropped if it misbehaves on darwin; same single-link regular check.
- `setOpenFileServerDate`: `fstat`; require `Nlink == 1`; `unix.Futimes(fd, []unix.Timeval{atime from st.Atimespec, mtime from when})` — access time kept, modification time set.
- `linkOpenServerDateStage`: same as `linkStageNoReplace(f, final)`.

- [ ] **Step 1: Write failing tests** in `stage_handle_darwin_test.go`:
  - `TestDarwinLinkStageNoReplacePublishes`: stage via `openExclusiveStage`, write `"abc"`, `linkStageNoReplace(f, dir/"out.bin")` → nil; `os.ReadFile` = `"abc"`.
  - `TestDarwinLinkStageNoReplaceRefusesExisting`: `out.bin` pre-exists with `"old"` → `errors.Is(err, fs.ErrExist)`; file still `"old"`.
  - `TestDarwinLinkStageNoReplaceRefusesSymlinkTarget`: `out.bin` is a symlink to `victim` → error; `victim` unchanged.
  - `TestDarwinLinkStageFallbackWithoutHardLinks`: with a package-level `var darwinLinkat = unix.Linkat` swapped to return `unix.ENOTSUP` → publish succeeds via rename, content `"abc"`, stage name gone. (Add the `darwinLinkat` indirection in the implementation for this test.)
  - `TestDarwinReopenReadOnlyIsSameFileAndReadOnly`: write through returned file fails; `Stat` dev/ino equal to f's.
  - `TestDarwinReopenReadOnlyRefusesSwappedName`: rename the stage away and put another file at the old name → `reopenReadOnly` still returns the original inode (F_GETPATH follows the inode) — assert content is the original.
  - `TestDarwinRenameNoReplaceIn`: `a`→`b` works; with `b` existing → `fs.ErrExist`, both files intact.
  - `TestDarwinOpenPartForPublishRefusesSymlinkAndDir`.
- [ ] **Step 2:** `go test -run 'TestDarwin' ./...` → FAIL (undefined / ErrUnsupported).
- [ ] **Step 3:** Implement the darwin files above; change the `_other` build tags.
- [ ] **Step 4:** `server_date_darwin_test.go`: `TestDarwinServerDateSetsModTimeKeepsAccessTime` (set 2001-02-03T04:05:06Z, check `ModTime` equal and atime unchanged); `TestDarwinServerDateRefusesHardLinkedStage` (Nlink 2 → error).
- [ ] **Step 5:** `go test ./...` on darwin. Every failure from the Task 0 baseline that is about publishing, move-aside, server date or sync copy must now pass. Tests that check Linux-only mechanics (`/proc`, `O_TMPFILE`, `renameat2`) get `//go:build linux` if they lack it; tests of shared behavior must pass, not be tagged.
- [ ] **Step 6:** `GOOS=linux go vet ./... && GOOS=windows go vet ./...` → clean (proves the other platforms still compile).
- [ ] **Step 7:** Commit `Darwin file publishing: no-replace link/rename, read-only reopen, server dates, sync copy`.

### Task 2: Engine ↔ host channel

**Files:**
- Create: `src/host_channel.go` (no build tag; pure logic), `src/host_channel_test.go`
- Create: `src/desktop_darwin.go`; change `src/desktop_other.go` tag to `//go:build !windows && !darwin`
- Modify: `src/main.go:2833-2853` (desktop start), `src/preflight.go:31-53` (`openAuxWindow`)

**Interfaces:**
- Produces (host_channel.go):
  - `func macHost() bool` — `runtime.GOOS == "darwin" && os.Getenv("SAIL_HOST") == "mac"`.
  - `type hostMessage struct { Op, URL, Kind, Title, Body string }` with JSON tags `op,url,kind,title,body` and `omitempty` on all but `op`.
  - `func hostEmit(w io.Writer, m hostMessage) error` — writes `"@sail-host " + json + "\n"` under a package mutex. Package var `hostOut io.Writer = os.Stdout`.
  - `func hostWaitQuit(r io.Reader) string` — reads lines until `quit` (returns `"quit"`) or EOF/error (returns `"eof"`).
- Produces (desktop_darwin.go): `desktopMessage(s)` (log only), `runDesktop(...)` (returns the same "requires Windows" error; unused under macHost), `raiseMainWindow()` → emit `{op:"raise"}`, `showMainBalloon(title, body)` → emit `{op:"notify"}`, `setMainTrayWindow(uintptr)` no-op.
- Consumed by Task 5 (Swift): the four ops `ready{url}`, `open{kind,url,title}`, `notify{title,body}`, `raise`; input line `quit`.

- [ ] **Step 1: Failing tests** in `host_channel_test.go`:
  - `TestHostEmitFormat`: emit `{Op:"open",Kind:"progress",URL:"http://127.0.0.1:1/t/#progress=a",Title:"Sail · Download progress"}` into a buffer → exactly one line, prefix `@sail-host `, JSON round-trips to the same struct, ends with `\n`.
  - `TestHostEmitConcurrentLinesDoNotInterleave`: 50 goroutines emit; every line parses.
  - `TestHostWaitQuit`: `"noise\nquit\n"` → `"quit"`; `""` → `"eof"`; `"noise\n"` then EOF → `"eof"`.
- [ ] **Step 2:** `go test -run 'TestHost' ./...` → FAIL.
- [ ] **Step 3:** Implement `host_channel.go` and `desktop_darwin.go`.
- [ ] **Step 4:** `main.go`: `a.desktop = (runtime.GOOS == "windows" && os.Getenv("SAIL_NO_BROWSER") == "") || macHost()`. In the `if a.desktop` branch, when `macHost()`: start `srv.Serve(ln)` in a goroutine, `hostEmit(hostOut, hostMessage{Op:"ready", URL: address})`, `hostWaitQuit(os.Stdin)`, log which one, then the existing `a.prepareDesktopClose(); srv.Close(); return`. Windows branch untouched.
- [ ] **Step 5:** `preflight.go` `openAuxWindow`: guard becomes `if !a.desktop || (runtime.GOOS != "windows" && !macHost())`. After building `address`, when `macHost()`: emit `{Op:"open", Kind:kind, URL:address, Title: <same title runDesktop on Windows computes for this kind>}` and return nil. Move the kind→title mapping out of `desktop_windows.go` into a shared `func auxWindowTitle(dir, kind string) string` in `host_channel.go` and use it from both places (Windows behavior identical).
- [ ] **Step 6:** Test `TestOpenAuxWindowEmitsOnMacHost` (darwin build tag): set `SAIL_HOST=mac`, `hostOut` to a buffer, `a.desktop=true`, call `openAuxWindow("progress","id1")` → buffer has an `open` line with kind `progress` and URL ending `#progress=id1`.
- [ ] **Step 7:** Test `TestMacHostQuitOnStdinEOF` exercising the main-loop helper: extract the macHost block of Step 4 into `func (a *App) runMacHost(srv *http.Server, ln net.Listener, address string, in io.Reader)` so the test passes an empty reader and asserts the function returns and `a.closing` is true.
- [ ] **Step 8:** `go test ./...` (darwin) + `GOOS=windows go vet ./...` → clean. Commit `macOS host channel: engine runs headless under the Swift host`.

### Task 3: Darwin desktop helpers and update check

**Files:**
- Create: `src/chooser_darwin.go`; change `src/chooser_other.go` tag to `//go:build !windows && !darwin`
- Modify: `src/main.go` `openBrowser`/`openFolder` (~2736-2756), extension-folder route (~2717)
- Modify: `src/selfupdate.go:33` asset pattern
- Test: `src/chooser_darwin_test.go`, `src/selfupdate_test.go` (extend)

**Interfaces:**
- `chooseFolder(initial string) (string, error)` — darwin.
- `func chooseFolderScript() string` and package var `runOsascript = func(args ...string) ([]byte, error)` for tests.
- `func extensionFolderForUser(dataDir string) (string, error)` (darwin path in `main.go` or a new `extension_folder_darwin.go`): copies `<executableDir>/../Resources/Browser-Extension` to `<dataDir>/Browser-Extension` (replace the copy's contents each time so it follows app updates), returns the destination.

- [ ] **Step 1: Failing tests** `chooser_darwin_test.go`:
  - `TestChooseFolderPassesInitialAsArgument`: stub `runOsascript`, call with `/Users/x/My "odd" folder/مجلد` → assert the initial folder appears **only** as the last argv element and nowhere inside any `-e` script text.
  - `TestChooseFolderCancelReturnsEmpty`: stub returns exit error with output containing `-128` → `("", nil)`.
  - `TestChooseFolderTrimsResult`: stub returns `"/Users/x/Downloads/\n"` → `"/Users/x/Downloads"`.
- [ ] **Step 2:** Run → FAIL. **Step 3:** Implement with AppleScript `on run argv` … `POSIX path of (choose folder with prompt "…" default location (POSIX file (item 1 of argv)))`, falling back to no default location when the initial folder does not exist.
- [ ] **Step 4:** `openBrowser`/`openFolder`: add `runtime.GOOS == "darwin"` branches using `exec.Command("/usr/bin/open", s)` (folder: same not-found check as Windows, message without "Sail.exe": "The folder was not found.").
- [ ] **Step 5:** Extension-folder route (`main.go:2717`): on darwin use `extensionFolderForUser(a.dir)` then `openFolder`. Test `TestExtensionFolderForUserCopiesBundleCopy` with a temp fake bundle layout.
- [ ] **Step 6:** `selfupdate.go`: on darwin match assets with `^Sail-[0-9A-Za-z.\-]+-mac\.dmg$`; elsewhere unchanged. On darwin the result offers the release page only (no download/install). Test `TestSailAssetPatternDarwin` selecting the dmg from a release listing both a `-Portable.zip` and a `-mac.dmg` (pattern chosen by a function `sailAssetPatternFor(goos string)` so it is testable on any OS).
- [ ] **Step 7:** `go test ./...` darwin; `GOOS=windows go vet ./...`. Commit `macOS: folder picker, open in Finder/browser, extension folder, update check finds the DMG`.

### Task 4: UI on macOS — hide or label what is not ported

**Files:**
- Modify: `src/app.js`, `src/ui.html` (where each feature is rendered), `src/tool_manager.go` / `src/main.go` only if an availability flag is missing
- Modify: all 11 `src/locales/*.json`
- Test: extend `src/locale_new_strings_test.go` (or the project's existing locale completeness test) for the new keys

**Interfaces:** consumes `state.platform` (`"darwin/arm64"` / `"darwin/amd64"`) already returned by the state endpoint (`main.go:1823`) and `tools.supported` (`tool_manager.go:286`).

- [ ] **Step 1:** Run the engine headless on darwin (`SAIL_DATA_DIR=$(mktemp -d) go run .` from `src/`, open the printed address in Safari) and walk every page. List each place one of these appears: video tools banner / Download tools, video & audio and playlist entry points, saved logins, clipboard capture, completion sounds, Start with Windows, Download and install update, any text naming `Sail.exe` or Windows-only steps.
- [ ] **Step 2:** For each: if an availability flag already hides it on darwin, leave it. Otherwise gate on `const isMac = state.platform?.startsWith('darwin/')` and either hide the control or show the new string `"Not available on macOS yet."`. Video entry points show `"Video and audio downloads are coming to macOS in a later version."`. "Start with Windows" is hidden on macOS. Browser connection page on macOS says "the Browser-Extension folder (Show extension folder)" instead of "next to Sail.exe".
- [ ] **Step 3:** Add the new keys to all 11 locale files (Arabic, German, Spanish, Latin American Spanish, French, Hindi, Latin, Portuguese, Russian, Simplified Chinese — translate; English in `en.json`). Run the locale tests (`go test -run Locale ./...` and `node dynamic_locale_test.cjs`) → PASS.
- [ ] **Step 4:** Re-walk the pages in Safari: no control remains that fails on click. Commit `macOS UI: hide or label features that are not ported yet`.

### Task 5: Swift host app

**Files:**
- Create: `src/mac/Sources/main.swift` (NSApplication bootstrap), `AppDelegate.swift` (menus, status item, lifecycle), `EngineProcess.swift` (spawn, stdout line parser, stdin `quit`), `HostMessage.swift` (`Decodable` struct mirroring Go `hostMessage`), `WebWindow.swift` (NSWindow + WKWebView, `sailCloseView` bridge, external link policy), `WindowRegistry.swift` (one window per `kind` + URL fragment; hidden windows listed for the status menu), `Notifier.swift` (UNUserNotificationCenter, failures ignored)
- Create: `src/mac/Info.plist.in`, `src/mac/MenuBarIcon.pdf` (or template PNG @1x/@2x from `assets/sail-icon.svg`)

**Interfaces:** consumes the Task 2 channel exactly: line prefix `@sail-host `, ops `ready/open/notify/raise`, input `quit\n`. Engine path: `Bundle.main.bundleURL/Contents/MacOS/sail-engine`. Environment added: `SAIL_HOST=mac`, `SAIL_DATA_DIR=~/Library/Application Support/Sail` (created with 0700 if missing).

Behavior to implement (from the spec):
- Main window "Sail Downloads", 1100×720 default, `setFrameAutosaveName("SailMain")`; close hides (`windowShouldClose` → `orderOut`, return false); Dock click / reopen (`applicationShouldHandleReopen`) shows it; `raise` shows and activates.
- Separate windows: `open` with a key equal to `kind + fragment`; existing key → bring to front; size per kind: preflight 560×520, progress 520×360, quality 560×560, complete 480×300, playlistdone 480×300 (builder may tune to match `nativeWindowBounds` in Go). Closing a progress window hides it and keeps it in the status menu as "Download progress — <window title>"; closing other kinds closes them.
- `window.sailCloseView` injected at document start: `window.sailCloseView=()=>webkit.messageHandlers.sail.postMessage('close')`; handler closes that window.
- Navigation policy: allow only `http://127.0.0.1:<engine port>/…`; anything else (and `target=_blank`) goes to `NSWorkspace.shared.open`.
- Menus: app menu (About Sail, Hide, Quit Sail ⌘Q), Edit (Undo, Redo, Cut, Copy, Paste, Select All — so web view shortcuts work), Window (Minimize, Close, Bring All to Front). Status item: template sail icon; menu: Open Sail, hidden progress windows, separator, Quit Sail.
- Quit (`applicationShouldTerminate`): write `quit\n` to engine stdin, wait up to 5 s on a background queue for exit, then `.terminateNow`; if the engine is still alive after 5 s, send SIGTERM first.
- Engine exits on its own (termination handler) while the app is not quitting → `NSAlert` "Sail stopped unexpectedly. The log is in ~/Library/Application Support/Sail." then terminate. Engine never sends `ready` within 20 s → same alert.

- [ ] **Step 1:** Write the files. Build locally for the current arch: `swiftc -O -target arm64-apple-macos13 src/mac/Sources/*.swift -o /tmp/SailHost` (in scratch) → compiles without warnings.
- [ ] **Step 2:** Unit-check the line parser with a tiny Swift script test (`src/mac/Tests/parse_test.swift` run with `swift`): parses an `open` line, ignores a non-prefixed line, survives a malformed JSON line. Expected output `OK`.
- [ ] **Step 3:** Commit `macOS: Swift host app (window, menu bar, separate windows, notifications)`.

### Task 6: Build script, bundle, signing

**Files:**
- Create: `src/packaging/build-mac.sh`, `src/packaging/mac/make-icns.sh`
- Modify: `src/packaging/check-package.sh` (accept a `.app`/`.dmg` and check the Mac layout) — or create `check-package-mac.sh` if the existing script is Windows-shaped.

Script steps (`set -euo pipefail`, run from repo root, output in `dist/mac/`, add `dist/` to `.gitignore` if absent):
1. Read `baseVersion`/`buildNumber` from `src/version.go` with `sed`.
2. Engine: `GOOS=darwin GOARCH=arm64|amd64 CGO_ENABLED=0 go build -trimpath -ldflags "-s -w" -o …` ×2, `lipo -create`.
3. Host: `swiftc -O -target arm64-apple-macos13` and `x86_64-apple-macos13`, `lipo -create`.
4. Icon: `sips` the 1024 px PNG (render `assets/sail-icon.svg` with `qlmanage -t -s 1024` or use `src/sail-icon.png` if it is ≥ 512 px) into an `.iconset`, `iconutil -c icns`.
5. Assemble `Sail.app` (layout in the spec), fill `Info.plist` from `Info.plist.in` (`CFBundleShortVersionString`=baseVersion, `CFBundleVersion`=buildNumber, `CFBundleIdentifier`=`io.github.pandaboss70.sail`, `LSMinimumSystemVersion`=13.0, `NSHighResolutionCapable` true), copy `src/extension` to `Resources/Browser-Extension`, copy `LICENSE`, `THIRD_PARTY.md`, `SOURCE-OFFER.txt` to `Resources/`.
6. `codesign --force --deep --sign - dist/mac/Sail.app`; `codesign --verify --deep --strict` must pass.

- [ ] **Step 1:** Write the scripts. **Step 2:** Run `src/packaging/build-mac.sh` → `dist/mac/Sail.app`; `lipo -info` on both binaries lists `x86_64 arm64`; `codesign --verify --deep --strict --verbose=2` passes; `plutil -lint` on Info.plist OK.
- [ ] **Step 3:** `open dist/mac/Sail.app` → main window shows the Sail UI; data appears in `~/Library/Application Support/Sail`; nothing new inside the bundle (`find dist/mac/Sail.app -newer <marker>` empty).
- [ ] **Step 4:** Commit `macOS build script: Universal Sail.app, ad-hoc signed`.

### Task 7: DMG and its background

**Files:**
- Create: `src/packaging/mac/dmg-background.svg`, `dmg-background.png` (660×420), `dmg-background@2x.png` (1320×840)
- Modify: `src/packaging/build-mac.sh` (DMG step)

Design (from the spec): navy `#1b2a41` → deep teal gradient, soft wave at the bottom, light curved arrow from the app slot (x≈170, y≈190 in points) to the Applications slot (x≈490, y≈190), and centred under them, small light text: "First open: System Settings › Privacy & Security › Open Anyway". Text in English (the DMG is shared by all languages).

- [ ] **Step 1:** Draw the SVG; render PNGs at 1× and 2× (`rsvg-convert` from Homebrew `librsvg`, or `qlmanage`); combine with `tiffutil -cathidpicheck dmg-background.png dmg-background@2x.png -out dmg-background.tiff` in the build.
- [ ] **Step 2:** **Show the rendered background to the owner and get their OK before Step 3** (spec: reviewed as an image before release).
- [ ] **Step 3:** Build step: `create-dmg --volname "Sail <version>" --volicon Sail.icns --background dmg-background.tiff --window-size 660 420 --icon-size 128 --icon "Sail.app" 170 190 --app-drop-link 490 190 --hide-extension "Sail.app" --no-internet-enable dist/mac/Sail-<…>-mac.dmg dist/mac/stage/`; then `shasum -a 256` into `dist/mac/Sail-<…>-mac.dmg.sha256`.
- [ ] **Step 4:** `open` the DMG → window matches the design, icons sit on the arrow ends, no toolbar/sidebar, Retina background sharp.
- [ ] **Step 5:** Commit `macOS DMG: designed drag-to-Applications window`.

### Task 8: Docs

**Files:** `README.md`, `BUILDING.md`, `CHANGELOG.md`, `docs/INSTALL-AND-CONNECT.md` (Mac section)

- [ ] **Step 1:** README Download table: macOS row → "Available (DMG, Beta) — macOS 13 or newer, Apple Silicon and Intel". Add "First start on a Mac": open the DMG, drag Sail to Applications, open it; when macOS says it cannot verify the developer, open System Settings › Privacy & Security and click **Open Anyway** (why: Sail is not signed with a paid Apple certificate yet). Phase-1 limits: no video/audio yet, no saved logins, no clipboard watch. Remove macOS from "We need developers" list only if the owner agrees — otherwise reword to "help us finish the macOS version". Badge "Platform" adds macOS.
- [ ] **Step 2:** BUILDING.md: "Building on a Mac" → `brew install go create-dmg`, `src/packaging/build-mac.sh`, output in `dist/mac/`.
- [ ] **Step 3:** CHANGELOG: entry under the current version: "macOS (Beta): Sail.app and DMG, direct downloads, menu-bar icon".
- [ ] **Step 4:** Commit `Docs: macOS install and build`.

### Task 9: End-to-end check on this Mac

- [ ] Fresh state: `rm -rf ~/Library/Application\ Support/Sail` only after confirming with the owner (it is their data if they ran Sail before); otherwise use a test user account.
- [ ] Mount DMG → drag to Applications → first open blocked → Open Anyway → main window.
- [ ] Direct download of a large file: progress window opens; close it → listed in menu-bar menu → reopen; complete window appears; file is in the chosen folder.
- [ ] Same name downloaded twice → no overwrite (Review Focus 1).
- [ ] Download to an exFAT disk image (`hdiutil create -fs ExFAT -size 200m …`, mount) → file published (Review Focus 2).
- [ ] Folder picker with a folder named `My "odd" مجلد` (Review Focus 4).
- [ ] Close main window → still in menu bar; Dock click reopens; ⌘Q quits; relaunch → list restored, same browser-extension connection works.
- [ ] Force Quit Sail in Activity Monitor → `pgrep sail-engine` empty within 5 s (Review Focus 3).
- [ ] Browser extension: Show extension folder → Load unpacked in Chrome → a browser download is taken over by Sail.
- [ ] `go test ./...` darwin green; `GOOS=windows go vet ./...` and `GOOS=linux go vet ./...` clean.
