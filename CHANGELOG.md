# Changelog

Version numbers only.

## 0.10.0 Beta build 2 🎉

🧠 Smart download rules and better file names! ✨

### 🚀 Highlights
- 📐 Download rules: a new screen in Settings where you decide, once, where and when downloads go. Each rule has an on and off switch, Edit and Delete.
- 🏷️ Downloads from links like a "download for Windows" button now keep their real file name and extension.

### 📐 Download rules
- 🎯 Conditions: file type, site (a site or all its subdomains) and a size above or below a number of megabytes.
- 📁 Actions: save into a folder, put into a named queue, or start only between two times, overnight windows included.
- ⚡ A rule runs on its own when a download is added. The first matching rule wins over the default folder and queue, and a choice you make in the review window wins over the rule.
- 🔎 The download list and the review window show which rule applied.
- 🌍 All new text is in all 11 languages.

### 🏷️ File names
- 🔗 The name now comes from the server's file name first, then from the address, then from the address the link was redirected to, and the right extension is added from the file type when the name has none.
- 🧩 The same applies to the review window and to downloads handed over by the browser.
- 🛡️ A name that already has an extension, or that you typed, is never changed, and an existing file is never overwritten (the new one gets (2)).

### ✅ Checked
- Beta, tested on Windows, still waiting for feedback.

## 0.10.0 Beta build 1 🎉

🎬 Sail now plays what you download, knows what you are watching and finds subtitles for it! ✨

### 🚀 Headline: the Sail Player
- 🎮 The Sail Player: its own skin, a seek bar that shows what has downloaded, previous and next video cards, a subtitle panel and quick buttons for audio, speed and aspect ratio. The top bar has back, title and fullscreen; the bottom bar has seek, skip, play, next, volume and the quick buttons, drawn in the Inter typeface Sail brings, so it looks the same on every PC.
- 🟦 Seek bar: the bright part is what can play now, the part behind it is what has downloaded. Hold a skip button to keep seeking.
- ⏩ Skip that speeds up: +5 s more every 3 quick taps with a "+15 s" flash, on the buttons, Left and Right, and the mouse wheel.
- ⏮️⏭️ Previous and next video: edge arrows with hover cards (thumbnail, "Next - 5 of 10", episode title and a short summary).
- 💬 Subtitles panel: embedded tracks, online subtitles that appear while you watch, delay, size and position steppers, a close button, V to show or hide and C to cycle. The tracks panel on T has the audio tracks, a volume slider and mute.
- ⏱️ Speed: a slider from 0.25 to 3 times and chips 0.5, 0.75, 1.0, 1.25, 1.5, 2.0. 📐 Aspect ratio: Auto, Fill and fixed ratios (A to step, Shift+A to reset). 🎛️ Picture: brightness (3, 4), contrast (1, 2), saturation (7, 8), B to reset.
- ➕ More menu: Screenshot, Always on top, Video info, Stream and download info, Settings.
- 🙈 Hide button: clears every control and ignores keys and mouse until you click it again.
- ⌨️ Keys: Space or K, F, M, Esc, N, P, U, T, V, C, A, arrows, Ctrl+arrows for the subtitle text, B.
- 🌄 Loading: big artwork and live progress while it gets ready, a spinner when a seek waits for data, a clear message if a video cannot play.

### 🎁 Also
- 🎬 The wide card: press Watch now and a wide status window opens at once, with the title's big backdrop and logo behind it, saying in plain words what is happening (getting torrent info, connecting to peers, then "Downloading the start of the video... 12%" counting up live). When there is enough video the player opens and the card closes by itself. No artwork found? The same text on a dark card.
- 🍿 Movie and series info: poster, title, rating, plot and cast on the Add torrent card, and a picture, name, rating and summary for every episode file. Nine sources work together: Cinemeta, TVmaze, MyAnimeList and AniList need no key; TMDB, MDBList, TVDB, Fanart.tv and OMDb join with your free keys, checked as you enter them. If one is slow or down, the others fill in. Release names are read properly (title, year, season, episode, quality, source, codec, audio, group), and Pick the right title opens a search and reads a pasted release name.
- 💿 A Setup version next to the Portable ZIP: a wizard in Sail's own look, in all eleven languages (it follows your Windows language), with Welcome, Install folder, your options, Installing and Finish with Start Sail now. It adds a Desktop shortcut, start with Windows and magnet and .torrent file associations if you tick them, a Start menu entry and an entry in Windows Installed apps with the version. It installs for your Windows user only, with no admin needed, and your downloads and settings are not touched. Updates swap the new version in place and the Installed apps version follows. Uninstall removes the program, shortcuts, startup and file associations, and asks whether to also delete SailData (the default keeps it). If Sail is running, Setup asks you to close it first, also from the tray icon.
- 🧲 Streamed-only torrents show in the list, marked Streaming, with Keep or Delete. When a torrent finds no peers, Sail tells you what it measured, and the listen port is random by default.
- 🗂️ Same file name in the review window: Rename, Overwrite or Cancel. Seeking to a part that is not downloaded yet fetches it at once. Windows remember their size and taskbar progress, and stray browser keys are gone.
- ⚠️ Peers and trackers can see your IP address when you download or share a torrent. A VPN can help.

### 🧪 Honest status
Beta. Tested on Windows, still waiting for feedback. Please tell us what you find! 💙

## 0.9.0 Beta build 1 🎉

🥳 Big news: Sail now has TORRENTS! 🧲🌊

### 🚀 Headline: the Torrents tab
- 🧲 Add magnet links and .torrent files, choose which files you want, see peers with country flags 🏳️, edit trackers (paste a whole list), set speed limits, use a queue and a watch folder. The browser extension can send magnet and .torrent links to Sail. Prefer not to use it? Switch the tab off in Settings.
- 🍿 Watch now and Stream only: play a torrent in mpv while it downloads. mpv is downloaded for you the first time (checked against its SHA-256). Stream only uses a private cache and uploads nothing, and when you close the player Sail asks whether to keep the video or delete it.
- 💬 Subtitles: search SubSource, SubDL and OpenSubtitles with your own free keys (stored encrypted on your computer). Choose up to three languages. Up to 10 results per site and language are listed in the player's T menu, and the best 2 per site are loaded at the start.
- 🎹 Player keys: Left/Right skip 10 s (Shift 15 s), A aspect ratio, N next episode, T subtitle list, U more online subtitles, plus picture keys for brightness, contrast and saturation.
- 🎨 New Subtitle look settings: font (Arial by default, covers Arabic), size, height, colors, outline, box, shadow and opacity, with a live preview.
- ⚙️ Torrents & Streaming is its own Settings page: random port, router port opening, DHT, PEX, local discovery, uTP and TCP, encryption mode, connections per torrent and stop seeding at a ratio.
- ✨ UI and UX polish across the new screens, in light, dark and right-to-left.

### 🎁 Also
- 🪟 Add torrent is its own window with Browse, Recent folders, Category, speed limits and a start time. Set location also moves unfinished files.
- ⏹️ Force stop in the torrent menu and one "Remove..." entry. Pause stops upload and download and shows 0 speed and 0 peers.
- 🔒 Public trackers are off by default; Settings can load a list from an address you choose.
- 🔔 Finished torrents show a notification.
- 🌐 Links to other sites open in your default browser. The player window opens in front of other windows.
- 🐞 Fixed: peers over uTP get a country flag, paused torrents no longer show every file as Skip, tracker messages stay inside the table.

### 🧪 Honest status
Beta, tested on Windows, still waiting for feedback. The torrent engine, Watch now and subtitles were tested by hand on Windows by the owner and by automated tests on Linux. Not tested on a real Windows machine yet: full screen in the player, the visible aspect-ratio change and the next-episode switch. Please tell us what you find! 💙

## 0.8.2 Beta build 2

### Highlights
- Settings is regrouped: the options you use most are first and the rest are folded under "More details". Apply, Default and Cancel stay in view at the bottom of the page.
- The video and audio tools show a progress bar while they download, and a switch in Settings (Download the video and audio tools automatically when they are missing) lets you turn the automatic download off. It is on by default. With it off, the Download tools button in the banner and the External tools tab still work.
- The Download video button in the browser can be closed with the x: for this video, for this site, or everywhere. Hidden sites are listed in the extension popup with Show again.

### Also
- The last tab is now called Developer Log. It starts with a note to review the log before sharing it, and the log text is shown on request. The log hides more private data: Authorization and cookie headers, passwords, tokens in quoted values and your user name in folder paths. File, folder and site names are not hidden.
- Help follows the dark theme and its text is updated in all ten languages.
- Queues: the run controls (start, hold, stop, schedule) are separated from the speed limit, whose button now reads Apply speed limit.
- Batch links and Browser connection fold their long text; the manual link history starts closed; the version is shown once at the end of the page.
- About: new tagline, in all ten languages.

### Also fixed and added
- Fixed: if a video tool file or folder (even the whole tools folder) is deleted or damaged, Sail now says so, recreates the folders and downloads the tools again by itself (when the automatic download switch is on). Check tools again repairs it.
- Added German (Deutsch) as a full language, in the app and in the browser extension.
- The language picker is ordered by how widely each language is spoken, with Arabic first.

## 0.8.2 Beta build 1

### Highlights
- Update Sail right from inside the program! In About, Updates, press Download and install. Sail downloads the new version with a progress bar, checks it against its published SHA-256, closes, replaces its program files and starts the new version by itself. Your SailData folder and your downloads are not touched. If the new version does not start, the old files are put back and Sail tells you so. If downloads are running, Sail warns first and lets you pause them and update now (they continue by themselves after the restart), or wait until they finish!
- Check for updates, whenever you like! The Check for updates button in About tells you plainly whether you are up to date or a newer version is waiting. Sail also checks by itself when it starts, and if there is a newer version, a window shows its version, size and release notes with Download and install and Cancel. When there is nothing new, or GitHub cannot be reached, it stays silent. Prefer to do it yourself? Turn the automatic check off with Check for updates when Sail starts in About, Updates.
- Start with Windows! Sail can open when you sign in to Windows, from Settings. It is off by default, it works in the portable package, it changes only your Windows account, and Sail tells you if the folder was moved.

### Also
- The browser extension finds Sail by itself after Sail restarts on another port. Sail prefers ports 47720 to 47739 and the extension looks for it there, so the connection link no longer has to be copied again after most restarts. If all those ports are busy, Sail says so and the link must be copied once.
- The log names the part of the program on every line, such as [DOWNLOAD], [PORT], [UPDATER], [EXTENSION], [STREAM] and [UI], so a problem shows which part it came from.

## 0.8.1 Beta build 2
- Right-click menus work across the whole program. Text fields and text areas get Undo, Cut, Copy, Paste and Select all (password fields never offer Cut or Copy). Selected text and links offer Copy. Downloads rows get Review, Open file, Open containing folder, Pause, Resume or retry, Redownload, Refresh address, Speed limit, Move to queue, Category, Move up, Move down, Copy (link, file name), Properties, More (Verify checksum, Convert, Make smaller, Pack into ZIP, Open referring page, Separate progress window, Mirrors, Hide details) and Remove from list. With several rows selected the menu acts on the whole selection. The empty area offers Select all and Clear selection, the table header opens Download list appearance, queue tabs offer Start queue, Hold after active files, Stop active files and Delete empty queue, queue rows use the downloads row menu, playlist rows offer select and copy items, External tools offers Check tools again, and category cards offer Remove.
- The Actions button in the downloads list now opens the same menu. The large detail card opens only from Properties.
- Playlists: the separate completion window and notification for every video are gone. One window and one notification appear when the whole playlist finishes, with how many videos finished and which failed and why.
- New Settings option to turn notifications off (download complete and playlist finished).
- Audio-only playlist downloads show an estimated file size (marked with ~) until the real size is known.
- Update check in About: clear messages for each outcome (up to date, newer version available, newer version published without a verifiable package, no release published yet, GitHub unreachable, rate limited, release list unreadable).
- Update check: a release tagged like v0.8.1-beta (first package of a version, no build number) is now recognized. Earlier builds ignored it and reported "up to date".
- External tools: a Check tools again button, and a message when all tools are found. Tools copied in by hand are noticed.
- Sidebar: Theme, Customize toolbar, Download list appearance, Temporary storage, Categories, Direct-file proxy, Download byte quota and Manual download user agent moved inside Settings as side sections. The sidebar no longer needs scrolling.
- Data folder: SailData is now directly next to Sail.exe. Data from the older folder layout inside SailData is moved over once at start. Sail is always portable. The startup entry and the single-instance name are now just "Sail".

## 0.8.1 Beta
- The download review window offers a Recent folders list (the last 10 folders you saved to) next to Browse, so you do not have to browse every time. A new download opens on the folder of your last accepted download, unless a category you set has its own folder. Clear recent folders is in the same list.
- Video & audio has a new Playlist section: load a playlist link (YouTube and other supported sites), tick the videos you want, and choose one quality for all, audio only (MP3) for all, or a quality for each video. Pick the destination folder, whether to use a folder named after the playlist and whether to number the files, then Start download or Add to queue. Videos are read one at a time in the background with a progress line and a Stop button, and any video that cannot be added is listed with the reason.
- Sail no longer ships yt-dlp, Deno or FFmpeg in the package. When Sail starts it checks them. If one is missing it shows a message with a Download tools button (first start explains why). Downloads come from the official release pages and are checked against the published checksum. Sail also tells you when a newer stable version of a tool it installed is available.
- README and install guide: clearer Windows SmartScreen wording (and a note about Smart App Control). Third-party notices now describe tools that Sail downloads instead of ships.
- New texts are translated in all 10 languages.

## 0.8.0 Beta build 6
- Private and sign-in links now download inside Sail. Links sent to Sail for review carry your browser's cookies for that site, like captured downloads do. Sail asks the site with them, follows redirects, and saves the file. The cookies stay in memory, go only to the exact site of the link (not to sites it redirects to), and are never saved or logged.
- If the site still refuses Sail, the download goes back to the browser automatically, as before.
- Fixed: when a link redirected to another port or a sub-domain of the same site, the cookies could be carried along. They are now dropped at every redirect.
- The Browser connection tab no longer says Sail does not copy browser cookies. It now explains what is passed and where it goes (all 10 languages).
- Removing downloads now offers two choices: remove only the list entries (every file is kept), or remove the entries and delete the files. It asks you to confirm before deleting. Sail deletes only the finished file it saved for that download and its own partial and temporary files, in the download's own folders. Files it did not create, files that changed, files kept for review, folders and links stay. This applies to finished, failed, paused and video downloads.

## 0.8.0 Beta build 5
- Links sent to Sail for review (the "Send link to Sail" option and link clicks): when the site refuses Sail (HTTP 401, 403, 404 or 410), for example a private download that needs your sign-in, the download is now handed back to the browser automatically. Before, it only showed a failed download.
- The Sail log now records each browser handoff step (host and path only, no cookies or query text): what Sail asked, what the site answered, whether it asked again from the original address, and why a download was or was not handed back.

## 0.8.0 Beta build 4
- Browser extension: the popup no longer asks for an invitation after saving the connection. It now confirms the connection.
- Removed the last unused activation texts from all 10 languages.

## 0.8.0 Beta build 3
- Browser downloads from sites that hand out short-lived signed links (for example a private GitHub release): when the link has expired or the site refuses Sail, Sail asks again from the address the browser started with and follows the redirect to a fresh link.
- If the site still refuses Sail (HTTP 401, 403, 404 or 410), the download is handed back to the browser automatically, because the browser has your sign-in. Sail skips it.
- Browser cookies are now passed to Sail only for the exact address they belong to.

## 0.8.0 Beta build 1
- Video downloads and streams are now saved directly in the chosen folder, with no extra subfolder. A name already in use receives "(2)" and the existing file is never replaced.
- Video quality list simplified: one row per resolution with its size, and an "Advanced formats" section for codec variants. Audio only remains MP3.
- Section download: choose a start and end time in the Video window to download only that part.
- Pack into ZIP: a button on every finished download creates a ZIP beside the file.
- Make smaller: reduce the size of a finished video or image inside Sail.
- Hugging Face repositories: list and download the files of a public repository, with file verification.
- All new text is available in all 10 languages.

## 0.7.3 Beta build 5
- Browser extension: the download is held until Sail accepts it, then the browser's own download is cancelled. If Sail is not connected, the browser downloads normally. New option to keep small downloads in the browser.
- Downloads: more reliable connection detection when a server refuses a size check; the Log now states why only one connection is used. A server that limits connections is detected and respected.
- Downloads: files without a strong version tag can still use several connections when the server reports a modified time.
- Downloads: a connection that stops sending data now stops with a clear message after 60 seconds instead of waiting forever. A 429 answer with Retry-After is honoured.
- Speed limits: the global limit is now shared by all active downloads, and each queue can have its own limit.
- Free disk space is checked before a download starts.
- File names: fixes for names such as "company.pdf" being renamed wrongly, broken characters, very long names and server-provided names.
- New optional settings, all off by default: Digest sign-in, an after-download scan program, SponsorBlock for videos, file conversion with FFmpeg, keeping the computer awake and waking it for scheduled downloads (Windows only).
- Mirror addresses can be added to a download and are used only when they serve the same file.
- Links to a file page on Hugging Face are converted to the file itself.

Earlier internal versions are not listed.
