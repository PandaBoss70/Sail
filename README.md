<p align="center">
  <img src="assets/sail-icon.png" width="120" alt="Sail">
</p>

<h1 align="center">Sail</h1>

<p align="center">
  <b>A free download manager for Windows, built by people who think good tools should not cost money.</b>
</p>

<p align="center">
  <img alt="License GPL-3.0" src="https://img.shields.io/badge/license-GPL--3.0-2ec4b6?style=flat-square">
  <img alt="Platform Windows x64" src="https://img.shields.io/badge/Windows-10%20%7C%2011%20(x64)-1b2a41?style=flat-square">
  <img alt="Status Beta" src="https://img.shields.io/badge/status-Beta-f4a261?style=flat-square">
</p>

<p align="center">
  <a href="#download">Download</a> ·
  <a href="https://sail-dm.vercel.app">Website</a> ·
  <a href="#browser-extension">Browser extension</a> ·
  <a href="ROADMAP.md">Roadmap</a> ·
  <a href="#we-need-developers">Join us</a> ·
  <a href="https://discord.gg/sSReNd58fn">Discord</a> ·
  <a href="#faq">FAQ</a>
</p>

---

Sail splits a download into several connections, keeps going after a pause or a dropped line, takes over downloads from your browser, and saves videos and audio from many sites. It has no ads, no account, no activation and no license codes. It is free, and it will stay free.

> **Join the Sail community on Discord:** https://discord.gg/sSReNd58fn

> **Website:** https://sail-dm.vercel.app

> **Beta.** Sail is still under active work. Expect rough edges, and please tell us about them. That is how it gets better.

## Why we are building it

Good download managers are often paid, closed, or both. We think a tool that millions of people use every day should be open, and that nobody should have to pay to move their own files faster. Sail is made for people, not for a monopoly. If it saves you time, tell a friend. If you want to help, come build it with us.

We have been working on Sail since the start of November. Sail is an independent passion project, and we're looking for developers to help it grow.

Sail is inspired by well-known download managers. It is built with the help of AI. The app is available in eleven languages: Arabic, English, German, Spanish, Latin American Spanish, French, Hindi, Latin, Portuguese, Russian and Simplified Chinese.

## What it does

<p align="center">
  <img src="docs/screenshots/downloads.png" width="820" alt="Sail downloads list">
</p>

| | |
|---|---|
| Faster downloads | Several connections per file, resume after pause or a lost connection, and automatic retry. |
| Browser takeover | The extension sends a browser download to Sail and cancels the browser's own copy, so the file opens only in Sail. When Sail is not connected, your browser downloads normally. |
| Video and audio | Save video or audio from many sites, with a short and clear quality choice. The file goes directly to the folder you choose. |
| Playlists | Load a playlist link, tick the videos you want and choose one quality for all, audio only for all, or a quality for each. One window and one notification when the whole playlist is done. |
| Right-click menus | Right-click works across the program: downloads, queues, text fields, selected text and more. |
| Queues and schedules | Queues, start times, speed limits and a daily quota. |
| Categories | Sort files by type into folders you choose. |
| Download rules | Decide once where and when downloads go: by file type, site or size, save into a folder, put into a queue, or start only between two times. |
| Batch | Add many links at once, including numbered ranges. |
| Checksums | Verify a finished file against a SHA-256 or other checksum. |
| Separate windows | Quality choice, progress and completion open in their own small windows, like the download managers you know. |
| Your language | Arabic, English, German, Spanish, Latin American Spanish, French, Hindi, Latin, Portuguese, Russian and Simplified Chinese. Arabic is fully right-to-left. |
| Updates | Check for updates in About, an automatic check when Sail starts (you can turn it off), and Download and install to update from inside the program. After an update, reload the browser extension. |
| Torrents and streaming | Magnet links and .torrent files, with Watch now and Stream only (not saved). A clear message when no peers are found. Peers and trackers can see your IP address; a VPN can help. |
| The Sail Player | Its own player skin: seek bar showing what has downloaded, previous and next video cards, subtitle panel, skip that speeds up, keys and a button that hides every control. |
| The wide card before the player | Press Watch now and a wide window opens at once with the title's big backdrop and logo and one live status line (getting torrent info, connecting to peers, downloading the start of the video with a percentage). It closes by itself when the player opens. |
| Movie and series info | Poster, plot, rating and cast for what you add, and a picture, title and summary for every episode, from nine sources working together. |
| Subtitles | SubSource, SubDL and OpenSubtitles with your own free keys, in the languages you choose, in a list that keeps filling while you watch. |
| Setup version | A Setup wizard next to the Portable ZIP. Installs for your user only, no admin needed. |
| Torrents and streaming | Magnet links and .torrent files, with Watch now and Stream only (not saved). A clear message when no peers are found. Peers and trackers can see your IP address; a VPN can help. |
| The Sail Player | Its own player skin: seek bar showing what has downloaded, previous and next video cards, subtitle panel, skip that speeds up, keys and a button that hides every control. |
| Movie and series info | Poster, plot, rating and cast for what you add, and a picture, title and summary for every episode, from nine sources working together. |
| Subtitles | SubSource, SubDL and OpenSubtitles with your own free keys, in the languages you choose, in a list that keeps filling while you watch. |
| Setup version | A Setup wizard next to the Portable ZIP. Installs for your user only, no admin needed. |
| Start with Windows | An optional switch in Settings. It is off by default. |
| Portable | Extract and run. Your data stays in the `SailData` folder next to `Sail.exe`. By default nothing is written to the registry or startup entries; only if you turn on Start with Windows, one startup entry is added for your Windows account. |

| | |
|---|---|
| ![New download](docs/screenshots/new.png) | ![Video and audio](docs/screenshots/media.png) |
| **New download** | **Video and audio** |
| ![Queues](docs/screenshots/queues.png) | ![Browser connection](docs/screenshots/browser.png) |
| **Queues** | **Browser connection** |

![Sail Player: main playback, subtitles, audio, speed, aspect ratio, More menu, next and previous episode cards, hidden controls](docs/images/sail-player-0.10.0-all-screens.png)


## Download

Get the latest file from the **Releases** page of this repository.

New to GitHub? Click the Windows link below to open the Releases page, open the newest release, scroll to **Assets**, and click the `.zip` file to download it.

| System | Status |
|---|---|
| [Windows 10 and 11, 64-bit](https://github.com/PandaBoss70/Sail/releases) | [Available (Setup installer or portable ZIP): open the Releases page](https://github.com/PandaBoss70/Sail/releases) |
| Windows 32-bit and ARM64 | Coming later |
| [macOS](https://github.com/PandaBoss70/Sail/releases/tag/v0.9.0-beta.1) | [Available (DMG file): download Sail-0.9.0-beta.1-mac.dmg](https://github.com/PandaBoss70/Sail/releases/download/v0.9.0-beta.1/Sail-0.9.0-beta.1-mac.dmg). Available separately, made by Mohamed Elmorsy 🍎. Some features are not on Mac yet. |
| Linux | Coming later. We need developers, see below. |

Respect to Morsy, real legend! 🫡💙🔥

Check your download against `SHA256SUMS.txt` from the same release.

**First start**

1. Extract the archive to a new folder, for example `D:\Sail` (not inside Program Files).
2. Run `Sail.exe`.
3. Windows SmartScreen may show "Windows protected your PC". SmartScreen judges how widely a file has been downloaded, and a new app has no history yet, so this can happen even to safe software. Select **More info**, then **Run anyway**. You can compare the file with `SHA256SUMS.txt`, and the code is in this repository. If Smart App Control is turned on in Windows, it can block unsigned apps with no "Run anyway" button. In that case Sail will not start until you turn Smart App Control off, which Windows does not let you turn back on without a reset. Only do that if you accept the risk. See Microsoft's page on [SmartScreen reputation](https://learn.microsoft.com/en-us/windows/apps/package-and-deploy/smartscreen-reputation).
4. Sail does not include its video tools. On first start it shows a message with a **Download tools** button (yt-dlp, Deno, FFmpeg and mpv, from their official release pages, checked against published checksums). It needs an internet connection. Direct file downloads work without them. Every time Sail starts it checks the tools again and tells you if one is missing or has a newer version.
5. If a message about WebView2 appears, it refers to a Microsoft component present on most Windows 10 and 11 systems. Please send us a screenshot.

To remove Sail, exit it from the tray icon and delete the folder. Downloaded files stay where they are.

A step-by-step guide with pictures is in [docs/INSTALL-AND-CONNECT.md](docs/INSTALL-AND-CONNECT.md). It is also attached to each release as a PDF.

The full user guide, including how the video tools are downloaded and what the right-click menus offer, is [docs/USER-GUIDE.md](docs/USER-GUIDE.md).

## Browser extension

The extension sends your browser downloads to Sail. Until it is available in the browser stores, you load it by hand once:

1. Open the extensions page (`chrome://extensions`, `edge://extensions` or `brave://extensions`).
2. Turn on **Developer mode**.
3. Select **Load unpacked** and choose the `Browser-Extension` folder next to `Sail.exe`. Keep that folder in a permanent place.
4. In Sail, open **Browser connection** and select **Copy private connection link**. Click the Sail icon in the browser toolbar, paste the link and select **Save connection**.

The full guide is [docs/INSTALL-AND-CONNECT.md](docs/INSTALL-AND-CONNECT.md). The same steps, with pictures, are inside Sail in the **Browser connection** tab. The extension sends cookies to Sail in memory only, to download pages that need your sign-in. They are never saved or logged.

## Reporting a problem

Open an issue and include: a screenshot, your Windows version (10 or 11), what you were doing just before, and when it happened if the program closed or stopped responding. Do not post personal files or links that contain passwords. In Sail, open the **Developer Log** page and choose **Copy log**. Private links, tokens, passwords and your user name in folder paths are hidden in it. File names, folder names and site names are not, so read it before you share it and send it privately, not in a public channel.

## We need developers

Sail is built for free, for people. We want it to be a community and, if you like, a group of friends, not only a place to work. Everyone is welcome: developers, testers, translators, designers, and users with an idea. The community also has a wider goal: to build more free programs that help people. We read every suggestion and we use the good ones.

We have been working on Sail since the start of November. Sail is an independent passion project, and we're looking for developers to help it grow. Sail still has a lot of work ahead, and we say so openly. Here is where help matters most:

- **macOS features.** The Mac version exists, made by Mohamed Elmorsy. Developers who know macOS can help bring the missing features there.
- **Linux version.**
- **Windows 32-bit and ARM64 builds**, and testing on real machines.
- **Faster video downloads**, and tests of **Torrents** on real Windows machines (Watch now and Stream only use mpv, which Sail downloads the first time you need it).
- **Translations.** Our Arabic and other languages deserve a second pair of eyes.
- **Tests on Windows.** Every report helps.

Read [CONTRIBUTING.md](CONTRIBUTING.md) to start. Join the Sail community on Discord for updates, progress, bug reports and discussion: https://discord.gg/sSReNd58fn

## Roadmap

A short look at where we are going: [ROADMAP.md](ROADMAP.md). It is a direction, not a promise of dates.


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

**Can people see my IP address when I use torrents?**
Yes. That is how torrents work: the other peers and the trackers you connect to can see your IP address, and Sail has to connect to them to download or share. Sail does not look up your IP address on any website. A VPN may hide your address from them, but Sail cannot check that your VPN works, so do not count on it for privacy. Torrents are still a test feature.

**Where is my data?**
In the `SailData` folder next to `Sail.exe`. Delete the folder and it is gone.

**Does Sail send my data anywhere?**
No accounts and no analytics. The extension talks only to Sail on your own computer.

**Some features are switched off. Why?**
They are not ready yet (for example VirusTotal checks, proxy sign-in, closing or shutting down when finished, stream downloads, and FTP). They are not faulty, and they will arrive when they are finished and tested.

## Credits

Sail is made by **PandaBoss70**, with help from everyone who tests and contributes. Sail stands on the work of other people, and we thank every one of them.

**Programs Sail downloads for you** (they are not part of the Sail ZIP; Sail fetches them from their own release pages on your request, and each keeps its own license):

| Project | What Sail uses it for | License |
|---|---|---|
| [yt-dlp](https://github.com/yt-dlp/yt-dlp) | Finding and downloading video and audio | [Unlicense](https://github.com/yt-dlp/yt-dlp/blob/master/LICENSE) |
| [FFmpeg](https://ffmpeg.org) (win64 build from [gyan.dev](https://www.gyan.dev/ffmpeg/builds/), released at [GyanD/codexffmpeg](https://github.com/GyanD/codexffmpeg)) | Merging and converting media | [GPL v3 build, see FFmpeg legal](https://ffmpeg.org/legal.html) |
| [Deno](https://deno.com) | JavaScript runtime that yt-dlp needs for some sites | [MIT](https://github.com/denoland/deno/blob/main/LICENSE.md) |
| [mpv](https://mpv.io) (Windows x64 build by [shinchiro](https://github.com/shinchiro/mpv-winbuild-cmake)) | Video player for Watch now and Stream only in the Torrents tab | [GNU GPL, v3 or later as built](https://github.com/shinchiro/mpv-winbuild-cmake) (mpv is GPLv2 or later; the build includes FFmpeg built with `--enable-gpl --enable-version3`). Source: [mpv](https://github.com/mpv-player/mpv) and the build scripts linked here |

**Libraries and assets built into Sail:**

| Project | What Sail uses it for | License |
|---|---|---|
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
