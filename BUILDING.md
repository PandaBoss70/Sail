# Building Sail

The Go source is in the `src/` folder. You need Go (see `src/go.mod`; this version needs Go 1.27.0). From a clean clone:

    cd src
    GOOS=windows GOARCH=amd64 CGO_ENABLED=0 go build -trimpath -ldflags "-H=windowsgui -s -w" -o Sail.exe .

Add `-buildvcs=false` if you want a byte-identical copy of a release build (otherwise Go stamps the git commit into the program).

On Windows, run the same `go build` without the GOOS and GOARCH lines. `src/packaging/build.sh` builds the x64 and x86 programs, and `src/packaging/make-portable.sh` packs a portable folder.

Run the tests from `src/` with `go test ./...` (they run on Linux and Windows; features that need real Windows are not covered by them).

The release package contains `Sail.exe` and a `Browser-Extension` folder (the `src/extension` folder). It does not contain yt-dlp, Deno or FFmpeg: Sail downloads them on first start (External tools). See SOURCE-OFFER.txt and THIRD_PARTY.md. Only Windows x64 is supported for now.

Before a package is shared, run `src/packaging/check-package.sh <folder-or-zip>`. It fails when a file the program needs (for example `sail-portable.txt`, which keeps the data in `SailData` next to `Sail.exe`) is missing.
