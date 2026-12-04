# Building Sail

The Go source is in the `src/` folder. You need Go (see `src/go.mod`; this version needs Go 1.27.0). From a clean clone:

    cd src
    GOOS=windows GOARCH=amd64 CGO_ENABLED=0 go build -trimpath -ldflags "-H=windowsgui -s -w" -o Sail.exe .

Add `-buildvcs=false` if you want a byte-identical copy of a release build (otherwise Go stamps the git commit into the program).

On Windows, run the same `go build` without the GOOS and GOARCH lines. `src/packaging/build.sh` builds the x64 and x86 programs, and `src/packaging/make-portable.sh` packs a portable folder.

Run the tests from `src/` with `go test ./...` (they run on Linux, Windows and macOS; features that need real Windows are not covered by them).

The release package contains `Sail.exe` and a `Browser-Extension` folder (the `src/extension` folder). It does not contain yt-dlp, Deno or FFmpeg: Sail downloads them on first start (External tools). See SOURCE-OFFER.txt and THIRD_PARTY.md. Windows x64 is the main supported build; the Mac Beta is described below.

Before a package is shared, run `src/packaging/check-package.sh <folder-or-zip>`. It fails when a file the program needs (for example `sail-portable.txt`, which keeps the data in `SailData` next to `Sail.exe`) is missing.

## Building on a Mac

Needs macOS 13 or newer with the Xcode Command Line Tools:

    brew install go create-dmg librsvg
    cd src
    packaging/build-mac.sh

This builds a Universal (Apple Silicon and Intel), ad-hoc signed `src/dist/mac/Sail.app`, and next to it the DMG `Sail-<version>-beta.<build>-mac.dmg` and its `.sha256` file. Building the DMG drives Finder through AppleScript, so macOS may ask once to let the terminal control Finder.

To run the Go tests on a Mac, first run `export TMPDIR=$(cd "$TMPDIR" && pwd -P)/`. macOS's temporary folder sits under a symlink, and Sail's safety checks refuse paths like that. Two video-tools audit tests need the video tools installed to pass.
