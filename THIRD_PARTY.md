# Third-party software

Sail's own code is under GPL-3.0. The release package also ships these programs and assets. Each keeps its own license, and its license files are in the release package.

| Component | Use in Sail | License |
|---|---|---|
| [yt-dlp](https://github.com/yt-dlp/yt-dlp) | Video and audio extraction | Unlicense |
| [FFmpeg](https://ffmpeg.org) (win64 GPL build from yt-dlp/FFmpeg-Builds) | Merging, converting | GPL v3 build, with its libraries' own licenses |
| [Deno](https://deno.com) | JavaScript runtime used by yt-dlp | MIT |
| [Lucide](https://lucide.dev) | Icons | ISC |
| [go-webview2](https://github.com/jchv/go-webview2) (MIT), [go-winloader](https://github.com/jchv/go-winloader) (ISC), [golang.org/x/net](https://pkg.go.dev/golang.org/x/net) and [golang.org/x/sys](https://pkg.go.dev/golang.org/x/sys) (BSD-3-Clause), Go standard library (BSD-3-Clause) | Built into Sail | See their license files in the release package |

The FFmpeg build is the unmodified public release asset from <https://github.com/yt-dlp/FFmpeg-Builds> (tag autobuild-2026-11-16-23-35). Its source is available from that project.

This list records what ships today. It is not legal advice.
