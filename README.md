<p align="center">
  <img src="assets/sail-icon.png" width="120" alt="Sail">
</p>

<h1 align="center">Sail</h1>

<p align="center">
  <b>A free download manager for Windows and Mac, built by people who think good tools should not cost money.</b>
</p>

<p align="center">
  <img alt="License GPL-3.0" src="https://img.shields.io/badge/license-GPL--3.0-2ec4b6?style=flat-square">
  <img alt="Platform Windows x64" src="https://img.shields.io/badge/Windows-10%20%7C%2011%20(x64)-1b2a41?style=flat-square">
  <img alt="Platform macOS 13 or newer (Beta)" src="https://img.shields.io/badge/macOS-13%2B%20(Beta)-1b2a41?style=flat-square">
  <img alt="Status Beta" src="https://img.shields.io/badge/status-Beta-f4a261?style=flat-square">
</p>

<p align="center">
  <a href="#download">Download</a> ·
  <a href="#browser-extension">Browser extension</a> ·
  <a href="ROADMAP.md">Roadmap</a> ·
  <a href="#we-need-developers">Join us</a> ·
  <a href="https://discord.gg/sSReNd58fn">Discord</a> ·
  <a href="#faq">FAQ</a>
</p>

---

Sail splits a download into several connections, keeps going after a pause or a dropped line, takes over downloads from your browser, and saves videos and audio from many sites. It has no ads, no account, no activation and no license codes. It is free, and it will stay free.

> **Join the Sail community on Discord:** https://discord.gg/sSReNd58fn

> **Beta.** Sail is still under active work. Expect rough edges, and please tell us about them. That is how it gets better.

## Why we are building it

Good download managers are often paid, closed, or both. We think a tool that millions of people use every day should be open, and that nobody should have to pay to move their own files faster. Sail is made for people, not for a monopoly. If it saves you time, tell a friend. If you want to help, come build it with us.

We have been working on Sail since the start of November. Sail is an independent passion project, and we're looking for developers to help it grow.

Sail is inspired by well-known download managers. It is built with the help of AI. The app is available in eleven languages: Arabic, English, German, Spanish, Latin American Spanish, French, Hindi, Latin, Portuguese, Russian and Simplified Chinese.

## What it does

| | |
|---|---|
| Faster downloads | Several connections per file, resume after pause or a lost connection, and automatic retry. |
| Browser takeover | The extension sends a browser download to Sail and cancels the browser's own copy, so the file opens only in Sail. When Sail is not connected, your browser downloads normally. |
| Video and audio | Save video or audio from many sites, with a short and clear quality choice. The file goes directly to the folder you choose. |
| Playlists | Load a playlist link, tick the videos you want and choose one quality for all, audio only for all, or a quality for each. One window and one notification when the whole playlist is done. |
| Torrents | Add magnet links and .torrent files, choose files, see peers with country flags, edit trackers, set speed limits, a queue and a watch folder. The browser extension can send magnet and .torrent links to Sail. You can switch the tab off in Settings. Added in 0.9.0 Beta build 1. |
| Watch now and Stream only | Play a video from a torrent while it downloads, in the free mpv player (downloaded for you the first time, checked against its SHA-256). Stream only uses a private cache, uploads nothing and asks whether to keep or delete the video when you close the player. |
| Subtitles | Search SubSource, SubDL and OpenSubtitles with your own free keys (stored encrypted on your computer, never included with Sail). Up to three languages, and a Subtitle look page for font, size, colors, outline, box and shadow. |
| Player keys | Space pause, F full screen, Left/Right skip 10 s (Shift 15 s), A aspect ratio, N next episode, T subtitle list, U more online subtitles, Ctrl+arrows to move and resize subtitles, and keys for brightness, contrast and saturation. |
| Right-click menus | Right-click works across the program: downloads, queues, text fields, selected text and more. |
| Queues and schedules | Queues, start times, speed limits and a daily quota. |
| Categories | Sort files by type into folders you choose. |
| Batch | Add many links at once, including numbered ranges. |
| Checksums | Verify a finished file against a SHA-256 or other checksum. |
| Separate windows | Quality choice, progress and completion open in their own small windows, like the download managers you know. |
| Your language | Arabic, English, German, Spanish, Latin American Spanish, French, Hindi, Latin, Portuguese, Russian and Simplified Chinese. Arabic is fully right-to-left. |
| Updates | Check for updates in About, an automatic check when Sail starts (you can turn it off), and Download and install to update from inside the program. After an update, reload the browser extension. |
| Start with Windows | An optional switch in Settings. It is off by default. |
| Portable | Extract and run. Your data stays in the `SailData` folder next to `Sail.exe`. By default nothing is written to the registry or startup entries; only if you turn on Start with Windows, one startup entry is added for your Windows account. |

<p align="center">
  <img src="docs/screenshots/downloads.png" width="820" alt="Sail downloads list">
</p>

| | |
|---|---|
| ![New download](docs/screenshots/new.png) | ![Video and audio](docs/screenshots/media.png) |
| **New download** | **Video and audio** |
| ![Queues](docs/screenshots/queues.png) | ![Browser connection](docs/screenshots/browser.png) |
| **Queues** | **Browser connection** |

**Torrents, Watch now and the player**

| | |
|---|---|
| ![Torrents tab](docs/screenshots/torrents.png) | ![Add torrent](docs/screenshots/torrent-add.png) |
| **Torrents tab** | **Add torrent** |
| ![Edit trackers](docs/screenshots/torrent-trackers.png) | ![Torrents and Streaming settings](docs/screenshots/torrent-settings.png) |
| **Edit trackers** | **Settings, Torrents & Streaming** |
| ![Subtitle services and languages](docs/screenshots/torrent-subtitles.png) | ![Subtitle look](docs/screenshots/subtitle-look.png) |
| **Subtitles** | **Subtitle look** |
| ![Player with two subtitles](docs/screenshots/player-subtitles.png) | ![Player subtitle list](docs/screenshots/player-menu.png) |
| **The player (mpv)** | **Subtitle list (press T)** |

Screenshots show sample data for the 0.9.0 Beta build 1 (a pre-release), so file names and folders on your screen will differ. The movie frame is from Big Buck Bunny, (c) Blender Foundation, CC BY 3.0.

## Download

Get the latest file from the **Releases** page of this repository.

New to GitHub? Click the Windows link below to open the Releases page, open the newest release, scroll to **Assets**, and click the `.zip` file (Windows) or the `.dmg` file (Mac) to download it.

| System | Status |
|---|---|
| [Windows 10 and 11, 64-bit](https://github.com/PandaBoss70/Sail/releases) | [Available (portable ZIP): open the Releases page](https://github.com/PandaBoss70/Sail/releases) |
| Windows 32-bit and ARM64 | Coming later |
| [macOS 13 or newer (Apple Silicon and Intel)](https://github.com/PandaBoss70/Sail/releases/tag/mac-v0.9.0-beta.1) | [Available (DMG file): download Sail-0.9.0-beta.1-mac.dmg](https://github.com/PandaBoss70/Sail/releases/download/mac-v0.9.0-beta.1/Sail-0.9.0-beta.1-mac.dmg). Some features are missing, see below. |
| Linux | Coming later. We need developers, see below. |

Check your download against `SHA256SUMS.txt` from the same release. For the Mac, use the `.sha256` file attached to the release next to the DMG.

**First start**

1. Extract the archive to a new folder, for example `D:\Sail` (not inside Program Files).
2. Run `Sail.exe`.
3. Windows SmartScreen may show "Windows protected your PC". SmartScreen judges how widely a file has been downloaded, and a new app has no history yet, so this can happen even to safe software. Select **More info**, then **Run anyway**. You can compare the file with `SHA256SUMS.txt`, and the code is in this repository. If Smart App Control is turned on in Windows, it can block unsigned apps with no "Run anyway" button. In that case Sail will not start until you turn Smart App Control off, which Windows does not let you turn back on without a reset. Only do that if you accept the risk. See Microsoft's page on [SmartScreen reputation](https://learn.microsoft.com/en-us/windows/apps/package-and-deploy/smartscreen-reputation).
4. Sail does not include its video tools. On first start it shows a message with a **Download tools** button (yt-dlp, Deno and FFmpeg, from their official release pages, checked against published checksums). It needs an internet connection. Direct file downloads work without them. Every time Sail starts it checks the tools again and tells you if one is missing or has a newer version.
5. If a message about WebView2 appears, it refers to a Microsoft component present on most Windows 10 and 11 systems. Please send us a screenshot.

To remove Sail, exit it from the tray icon and delete the folder. Downloaded files stay where they are.

A step-by-step guide with pictures is in [docs/INSTALL-AND-CONNECT.md](docs/INSTALL-AND-CONNECT.md). It is also attached to each release as a PDF.

The full user guide, including how the video tools are downloaded and what the right-click menus offer, is [docs/USER-GUIDE.md](docs/USER-GUIDE.md).

**First start on a Mac (Beta)**

1. Open the DMG and drag Sail onto Applications.
2. Open Sail from Applications.
3. macOS will say it cannot verify the developer. Open **System Settings**, then **Privacy & Security**, scroll down, select **Open Anyway** and confirm. This is needed because Sail is not yet signed with a paid Apple certificate. On macOS 15 and later, Control-click then **Open** no longer skips this.

The Mac version is a Beta. It supports direct downloads, queues, schedules, categories, batch links, checksums, the browser extension and a menu-bar icon. It also has the **Torrents** tab (magnet links and .torrent files, file choice, peers, trackers, speed limits, queue, watch folder and notifications). Files already in the folder are checked piece by piece before seeding, and a file that differs stops the torrent and is never changed. **Watch now** and **Stream only** play in mpv: on macOS 15 or newer Sail downloads the official mpv build, and on macOS 13 and 14 it uses mpv installed with Homebrew (otherwise the buttons say `Needs macOS 15 or newer, or mpv installed with Homebrew`). Online subtitles work with your own keys, stored encrypted with a key in the macOS Keychain (macOS may ask once to allow access). Magnet links and .torrent files open in Sail when the switch in Settings is on (macOS may ask you to confirm). It does not have these yet: video and audio downloads, saved logins, clipboard watch, completion sounds, start at login, and in-app **Download and install** (**Check for updates** opens the release page instead).

Sail keeps its data in `~/Library/Application Support/Sail`. To remove Sail, quit it from the menu-bar icon and drag Sail from Applications to the Bin. You can delete the data folder too. Downloaded files stay where they are.

## Browser extension

The extension sends your browser downloads to Sail. Until it is available in the browser stores, you load it by hand once:

1. Open the extensions page (`chrome://extensions`, `edge://extensions` or `brave://extensions`).
2. Turn on **Developer mode**.
3. Select **Load unpacked** and choose the `Browser-Extension` folder next to `Sail.exe`. Keep that folder in a permanent place. On a Mac, in Sail open **Browser connection** and select **Show extension folder**, then choose that folder.
4. In Sail, open **Browser connection** and select **Copy private connection link**. Click the Sail icon in the browser toolbar, paste the link and select **Save connection**.

The full guide is [docs/INSTALL-AND-CONNECT.md](docs/INSTALL-AND-CONNECT.md). The same steps, with pictures, are inside Sail in the **Browser connection** tab. The extension sends cookies to Sail in memory only, to download pages that need your sign-in. They are never saved or logged.

## Reporting a problem

Open an issue and include: a screenshot, your Windows version (10 or 11) or macOS version, what you were doing just before, and when it happened if the program closed or stopped responding. Do not post personal files or links that contain passwords. In Sail, open the **Developer Log** page and choose **Copy log**. Private links, tokens, passwords and your user name in folder paths are hidden in it. File names, folder names and site names are not, so read it before you share it and send it privately, not in a public channel.

## We need developers

Sail is built for free, for people. We want it to be a community and, if you like, a group of friends, not only a place to work. Everyone is welcome: developers, testers, translators, designers, and users with an idea. The community also has a wider goal: to build more free programs that help people. We read every suggestion and we use the good ones.

We have been working on Sail since the start of November. Sail is an independent passion project, and we're looking for developers to help it grow. Sail still has a lot of work ahead, and we say so openly. Here is where help matters most:

- **macOS version.** The first Beta is out, built by [@morsyv](https://github.com/morsyv). We still need developers and testers who know macOS.
- **Linux version.**
- **Windows 32-bit and ARM64 builds**, and testing on real machines.
- **Torrent support** (in 0.9.0 Beta build 1, a pre-release, waiting for feedback on Windows) and **faster video downloads**.
- **Translations.** Our Arabic and other languages deserve a second pair of eyes.
- **Tests on Windows.** Every report helps.

Read [CONTRIBUTING.md](CONTRIBUTING.md) to start. Join the Sail community on Discord for updates, progress, bug reports and discussion: https://discord.gg/sSReNd58fn

## Roadmap

A short look at where we are going: [ROADMAP.md](ROADMAP.md). It is a direction, not a promise of dates.

[![Sail roadmap progress](assets/roadmap-progress.svg)](ROADMAP.md)

## FAQ

**Is Sail really free?**
Yes. No price, no ads, no account, no trial, no activation. It is licensed under the GNU GPL v3.

**Windows says the app is unsafe. Is it?**
Windows shows that warning for any program without a paid code-signing certificate. Sail is not signed yet. The source is in this repository and each release has a `SHA256SUMS.txt` so you can check your file.

**Can I use it with another download manager?**
Yes, but turn off the other manager's browser extension. Two extensions competing for the same download will make both unreliable.

**What happens if Sail is closed when I click a download in my browser?**
The browser downloads it normally. Sail only takes over when the extension is connected to it.

**Which sites can it save video from?**
The sites supported by [yt-dlp](https://github.com/yt-dlp/yt-dlp), which ships with Sail. Please download only content you have the right to download.

**Where is my data?**
In the `SailData` folder next to `Sail.exe`. Delete the folder and it is gone.

**Does Sail send my data anywhere?**
No accounts and no analytics. The extension talks only to Sail on your own computer.

**Some features are switched off. Why?**
They are not ready yet (for example VirusTotal checks, proxy sign-in, closing or shutting down when finished, stream downloads, and FTP). They are not faulty, and they will arrive when they are finished and tested.

## Credits

Sail is made by **PandaBoss70**, with help from everyone who tests and contributes. Sail stands on the work of other people, and we thank every one of them.

The Mac version of Sail is by [@morsyv](https://github.com/morsyv) (Morsy). Thank you, Morsy!

**Programs Sail downloads for you** (they are not part of the Sail ZIP; Sail fetches them from their own release pages on your request, and each keeps its own license):

| Project | What Sail uses it for | License |
|---|---|---|
| [yt-dlp](https://github.com/yt-dlp/yt-dlp) | Finding and downloading video and audio | [Unlicense](https://github.com/yt-dlp/yt-dlp/blob/master/LICENSE) |
| [FFmpeg](https://ffmpeg.org) (win64 build from [gyan.dev](https://www.gyan.dev/ffmpeg/builds/), released at [GyanD/codexffmpeg](https://github.com/GyanD/codexffmpeg)) | Merging and converting media | [GPL v3 build, see FFmpeg legal](https://ffmpeg.org/legal.html) |
| [mpv](https://mpv.io) (Windows x64 build by [shinchiro](https://github.com/shinchiro/mpv-winbuild-cmake)) | Video player for Watch now and Stream only. Downloaded the first time you use it; only mpv.exe is kept | GNU GPL (see [THIRD_PARTY.md](THIRD_PARTY.md)) |
| [Deno](https://deno.com) | JavaScript runtime that yt-dlp needs for some sites | [MIT](https://github.com/denoland/deno/blob/main/LICENSE.md) |

**Libraries and assets built into Sail:**

| Project | What Sail uses it for | License |
|---|---|---|
| [anacrolix/torrent](https://github.com/anacrolix/torrent) and its libraries | BitTorrent engine for the Torrents tab | MPL-2.0 and others, see [THIRD_PARTY.md](THIRD_PARTY.md) |
| [DB-IP.com IP to Country Lite](https://db-ip.com) | Country flags of torrent peers, looked up on this computer only | CC BY 4.0 |
| [Lucide](https://lucide.dev) | Icons | [ISC](https://lucide.dev/license) |
| [go-webview2](https://github.com/jchv/go-webview2) | Showing the Sail window with Microsoft Edge WebView2 (a modified copy is in `src/third_party/`) | [MIT](https://github.com/jchv/go-webview2/blob/master/LICENSE) |
| [go-winloader](https://github.com/jchv/go-winloader) | Loading the WebView2 loader on Windows | [ISC](https://github.com/jchv/go-winloader/blob/master/LICENSE.md) |
| [golang.org/x/net](https://pkg.go.dev/golang.org/x/net) and [golang.org/x/sys](https://pkg.go.dev/golang.org/x/sys) | Networking and Windows system calls | [BSD-3-Clause](https://go.googlesource.com/net/+/refs/heads/master/LICENSE) |
| [The Go programming language](https://go.dev) | The language and standard library Sail is written in | [BSD-3-Clause](https://go.dev/LICENSE) |

Sail also needs Microsoft Edge WebView2 Runtime on the user's computer. It is not part of Sail.

**Thanks.** We found [Prism](https://github.com/FortoGraphy/prism-download-manager) after we had already started, and we thank its author. Prism is MIT licensed. Credit where it is due.

The full list is in [THIRD_PARTY.md](THIRD_PARTY.md).

## License and name

The code is released under the **GNU General Public License v3.0**, see [LICENSE](LICENSE). We chose it so that Sail stays free and open for good: anyone may use, study, change and share it, and anyone who shares a modified version must share its source under the same license, so nobody can take Sail closed. Copyright (C) PandaBoss70 and Sail contributors. The name "Sail" and the Sail logo are not part of that license, see [TRADEMARKS.md](TRADEMARKS.md).
