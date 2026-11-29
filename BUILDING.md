# Building Sail

You need Go (see go.mod for the version). From a clean clone:

    GOOS=windows GOARCH=amd64 CGO_ENABLED=0 go build -trimpath -ldflags "-H=windowsgui -s -w" -o Sail.exe .

On Windows, run the same `go build` without the GOOS and GOARCH lines. `packaging/build.sh` builds the x64 and x86 programs, and `packaging/make-portable.sh` packs a portable folder.

Run the tests with `go test ./...` (they run on Linux and Windows; features that need real Windows are not covered by them).

The release package also contains a `tools` folder (yt-dlp, Deno, FFmpeg) and a `Browser-Extension` folder. See SOURCE-OFFER.txt and THIRD_PARTY notices. Only Windows x64 is supported for now.
