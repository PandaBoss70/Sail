# Third-party software

Sail's own code is under GPL-3.0. The Sail release package contains Sail and these libraries and assets, and each keeps its own license:

| Component | Use in Sail | License |
|---|---|---|
| [Lucide](https://lucide.dev) | Icons | ISC |
| [go-webview2](https://github.com/jchv/go-webview2) (MIT), [go-winloader](https://github.com/jchv/go-winloader) (ISC), [golang.org/x/net](https://pkg.go.dev/golang.org/x/net) and [golang.org/x/sys](https://pkg.go.dev/golang.org/x/sys) (BSD-3-Clause), Go standard library (BSD-3-Clause) | Built into Sail | See their license files in the release package |

## Programs Sail downloads on your request

The release package does not contain these programs. When you select **Download tools** (or use the **External tools** page), Sail downloads them to your computer from the official release pages below and checks each file against the checksum that the release publishes. They are separate programs with their own licenses, and the release page of each one holds its source and license.

| Program | Use in Sail | License | Downloaded from |
|---|---|---|---|
| [yt-dlp](https://github.com/yt-dlp/yt-dlp) | Video and audio extraction | Unlicense | github.com/yt-dlp/yt-dlp |
| [Deno](https://deno.com) | JavaScript runtime used by yt-dlp | MIT | github.com/denoland/deno |
| [FFmpeg](https://ffmpeg.org) (win64 build by [gyan.dev](https://www.gyan.dev/ffmpeg/builds/)) | Merging, converting | GPL v3 build, with its libraries' own licenses | github.com/GyanD/codexffmpeg |

This list records how Sail works today. It is not legal advice.
