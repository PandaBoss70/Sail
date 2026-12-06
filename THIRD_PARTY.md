# Third-party software

Sail's own code is under GPL-3.0. The Sail release package contains Sail and these libraries and assets, and each keeps its own license:

| Component | Use in Sail | License |
|---|---|---|
| [Lucide](https://lucide.dev) | Icons | ISC |
| [anacrolix/torrent](https://github.com/anacrolix/torrent) v1.64.0 and its libraries (the full list with each license text is in `src/notices`) | BitTorrent engine for the Torrents tab | MPL-2.0 for anacrolix/torrent, anacrolix/dht and anacrolix/sync; MIT, BSD, Apache-2.0 and ISC for the others |
| [DB-IP.com IP to Country Lite](https://db-ip.com) | Country flags of torrent peers, looked up on this computer only | CC BY 4.0 |
| [flag-icons](https://github.com/lipis/flag-icons) 7.6.0 | Country flag images | MIT |
| [bodgit/sevenzip](https://github.com/bodgit/sevenzip) and its libraries (the full list with each license text is in `src/notices`) | Reads the .7z archive that mpv is published in | BSD-3-Clause, BSD-2-Clause, MIT, Apache-2.0 and MPL-2.0 (golang-lru, used unmodified) |
| [go-webview2](https://github.com/jchv/go-webview2) (MIT), [go-winloader](https://github.com/jchv/go-winloader) (ISC), [golang.org/x/net](https://pkg.go.dev/golang.org/x/net) and [golang.org/x/sys](https://pkg.go.dev/golang.org/x/sys) (BSD-3-Clause), Go standard library (BSD-3-Clause) | Built into Sail | See their license files in the release package |

## Programs Sail downloads on your request

The release package does not contain these programs. When you select **Download tools** (or use the **External tools** page), or the first time you use Watch now or Stream only (mpv), Sail downloads them to your computer from the official release pages below and checks each file against the checksum that the release publishes. They are separate programs with their own licenses, and the release page of each one holds its source and license.

| Program | Use in Sail | License | Downloaded from |
|---|---|---|---|
| [yt-dlp](https://github.com/yt-dlp/yt-dlp) | Video and audio extraction | Unlicense | github.com/yt-dlp/yt-dlp |
| [Deno](https://deno.com) | JavaScript runtime used by yt-dlp | MIT | github.com/denoland/deno |
| [mpv](https://mpv.io) (Windows x64 build by [shinchiro](https://github.com/shinchiro/mpv-winbuild-cmake)) | Video player for Watch now and Stream only in the Torrents tab. Downloaded the first time you use it; only mpv.exe is kept | GNU GPL. mpv is GPLv2 or later and the build includes FFmpeg built with `--enable-gpl --enable-version3`, so the build is used under GPL v3 or later. There is no LGPL variant of this build | github.com/shinchiro/mpv-winbuild-cmake |
| [FFmpeg](https://ffmpeg.org) (win64 build by [gyan.dev](https://www.gyan.dev/ffmpeg/builds/)) | Merging, converting | GPL v3 build, with its libraries' own licenses | github.com/GyanD/codexffmpeg |

mpv.exe is the only file Sail keeps from the mpv archive. Sail saves the mpv license texts (`mpv-LICENSE.GPL`, `mpv-Copyright.txt`) and a notice (`mpv-NOTICE.txt`) with the release, its source commit and its checksum next to it. The MPL-2.0 libraries are used unmodified. Their source code is at the links above, at the versions in `src/go.mod`.

This list records how Sail works today. It is not legal advice.

## Big Buck Bunny (preview still)

The still frame behind the subtitle preview in Settings is from the short film Big Buck Bunny, (c) copyright 2008, Blender Foundation, www.bigbuckbunny.org, licensed under Creative Commons Attribution 3.0 (https://creativecommons.org/licenses/by/3.0/). The frame is a 1920x1080 still from the 1080p release, compressed as a JPEG.

## Inter (player skin typeface)

The Sail player skin uses the Inter typeface by Rasmus Andersson (https://rsms.me/inter/), licensed under the SIL Open Font License 1.1. Sail ships the unmodified Inter-Regular and Inter-Bold font files plus the license text in `src/playerfonts/` and copies them next to the player controls so the skin looks the same on a computer that has no Inter installed.
