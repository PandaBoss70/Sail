# Sail user guide

For Sail 0.10.0 Beta build 2, Windows 10 and 11, 64-bit.

> **Beta, tested on Windows, still waiting for feedback.** Please report anything that behaves differently (see the end).

## 1. What Sail is

Sail is a free download manager for Windows. It splits a file into several connections, resumes after a pause or a lost connection, takes over downloads from your browser, and saves video and audio from many sites. It has no ads, no account and no activation. It comes as a Setup installer and as a portable ZIP.

## 2. Install and first start

1. Download the ZIP from the **Releases** page of the Sail repository and extract it to a new folder, for example `D:\Sail`. Do not use Program Files.
2. Run `Sail.exe`. If Windows SmartScreen shows "Windows protected your PC", select **More info**, then **Run anyway**.
3. Your data (settings, queues, history, downloaded tools) is kept in the `SailData` folder next to `Sail.exe`. To move Sail, move the whole folder.

The step-by-step install guide with pictures is `INSTALL-AND-CONNECT.md` (also attached to releases as a PDF).

## 3. The video tools (External tools)

Direct file downloads work right away. Video and audio downloads need three helper programs, and Sail does not include them in the package:

| Tool | What it does |
|---|---|
| yt-dlp | Reads video pages and downloads the video and audio. |
| Deno | Lets yt-dlp run the small scripts some sites need. |
| FFmpeg (with ffprobe) | Joins video and audio, converts files and reads file information. |

**How to get them (about a minute, needs the internet):**

1. Start Sail. If a tool is missing, a message appears at the top: "Sail needs some tools to download video and audio...". On the very first start it also explains why.
2. Select **Download tools**. Sail downloads each tool from its official release page, checks it against the checksum published with the release, and keeps it in `SailData`. Keep Sail open until it says "Tools are ready."
3. That is all. You do not need to download anything yourself or run a script.

![The tools message at the top of Sail](images/guide-tools-banner.png)

**Good to know**

- **Check tools again** looks for the tools again without downloading anything. Use it after you copy a tool in by hand or after a download was interrupted. It says "All the tools Sail needs were found." when everything is in place.
- **Open External tools** shows the installed versions. Sail checks the tools every time it starts and offers **Update tools** when a newer stable version exists.
- **Not now** hides the message for this session. Direct downloads keep working.
- If you already have the tools, you can put `yt-dlp.exe`, `deno.exe`, `ffmpeg.exe` and `ffprobe.exe` in a folder named `tools` next to `Sail.exe`, then select **Check tools again**. (Not yet verified on Windows.)
- If the download fails, check your internet connection and try again. A message tells you the reason. Copy the log from **Developer Log** if you need help.

## 4. Connect your browser (the Sail extension)

Sail receives downloads from your browser through a small extension called **Sail Download Bridge**. It works in Chromium browsers (Chrome, Brave, Edge, Opera, Vivaldi, Yandex Browser). Chrome and Brave were checked; the others use the same steps. Firefox is not supported. Without the extension Sail still works: you add links in Sail yourself. The extension is loaded by hand once, because it is not in a browser store yet.

1. Open the extensions page. Type its address in the browser's address bar: `chrome://extensions` (Chrome), `brave://extensions` (Brave), `edge://extensions` (Edge), `opera://extensions` (Opera), `vivaldi://extensions` (Vivaldi) or `browser://extensions` (Yandex Browser).
2. Turn on **Developer mode** (top right of that page).

   ![Developer mode switch](images/step-devmode.png)
3. Select **Load unpacked** and choose the `Browser-Extension` folder that is next to `Sail.exe`. In Sail you can select **Open extension files** on the **Browser connection** tab to open that folder. Keep the folder in a permanent place. If you move or delete it, the extension stops working.

   ![Sail Download Bridge in the extensions list](images/step-loaded.png)
4. Pin the extension: select the puzzle-piece icon in the browser toolbar, then the pin next to Sail Download Bridge.
5. In Sail open **Browser connection** and select **Copy private connection link**. Keep this link private.
6. Click the Sail icon in the browser toolbar and paste the link into the first box. Tick **Send new browser downloads to Sail**.

   ![The extension popup with the link pasted](images/step-popup.png)
7. Select **Apply** at the bottom of the extension popup. Ticking an option does nothing until you press Apply.

   ![The Apply button](images/step-apply.png)
8. Check the connection. The **Browser connection** tab in Sail shows **Extension status**. After the extension contacts Sail it reads "Connected. Last request received at ...". Until then it reads "Not connected yet".

**What happens after you connect.** When you start a download in the browser, the extension hands it to Sail and cancels the browser's own copy. Sail opens a review window where you choose where to save it, then **Start now** or **Schedule**. Nothing is downloaded before you confirm. If Sail is not running or not connected, the browser downloads the file the normal way.

**Good to know**

- Sail keeps the connection link between restarts. Copy and paste it again only if the status says the extension uses an old link.
- For a link that needs your sign-in, the extension gives Sail your browser's cookies for that exact site. Sail keeps them in memory only and never saves or logs them.
- Turn off the extension of any other download manager. Two extensions competing for the same download make both unreliable.
- If the extension disappeared or shows an error, the `Browser-Extension` folder was moved or deleted. Put it back or load it again (step 3).
- After you use a newer Sail, replace the contents of your `Browser-Extension` folder with the new one and press the reload icon on the extension's card.
- Downloads still open in the browser? Check that **Send new browser downloads to Sail** is ticked, that you pressed **Apply**, and that the site is not on the extension's exclusion list.

The full guide with all pictures is `INSTALL-AND-CONNECT.md`.

## 5. Adding downloads

- **From the browser.** With the Sail extension connected, a download link you click opens in Sail's review window. See `INSTALL-AND-CONNECT.md` for connecting the extension.
- **New download.** Paste a link. Sail shows the file name, size when known, and the destination.
- **Drop links** onto the Downloads page.
- **Batch links.** Paste many links, one per line, or a numbered range such as `file[01:20].zip`. Review the list before adding.

The **review window** lets you choose the folder, the queue and the category, then **Start now**, **Add to queue** or **Schedule**. The folder list remembers your last 10 folders (**Recent folders**). Nothing downloads before you confirm.

## 6. Video and audio

1. Open **Video & audio** and paste a link. Sail reads it and lists the quality choices.
2. Choose a quality (or audio only) and a folder, then start the download.

**Playlists.** Paste a playlist link in the **Playlist** section. Tick the videos you want. Choose one quality for all, audio only (MP3) for all, or a quality for each video. Choose the folder, whether to use a folder named after the playlist, and whether to number the files. Then **Start download** or **Add to queue**. Videos are read one at a time with a progress line and a **Stop** button. A video that cannot be added is listed with the reason.

When the whole playlist has finished, Sail shows **one** window and **one** notification: how many videos finished, and which failed and why. It no longer opens a window for every video.

For audio-only playlist items the file size is an estimate (shown with `~`) until the real size is known.

## 7. The downloads list and the right-click menu

Right-click works across the program. The Actions button on a row opens the same menu. The large detail card opens from **Properties**.

![A downloads row menu](images/guide-row-menu.png)

| Where you right-click | What you get |
|---|---|
| A download row | Review, Open file, Open containing folder, Pause, Resume / retry, Redownload, Refresh address, Speed limit, Move to queue, Category, Move up, Move down, Copy (link, file name), Properties, More (Verify checksum, Convert, Make smaller, Pack into ZIP, Open referring page, Separate progress window, Mirrors, Hide details), Remove from list. Items that do not apply to the file's state are hidden or greyed. |
| Several selected rows | Resume, Pause, Move to queue, Category, Copy and Remove for the whole selection. |
| Empty area of the list | Select all, Clear selection. |
| The table header | Download list appearance. |
| A text field | Undo, Cut, Copy, Paste, Select all. Password fields never offer Cut or Copy. |
| Selected text or a link | Copy, Copy link address. |
| A queue tab | Start queue, Hold after active files, Stop active files, Delete empty queue. |
| A job inside a queue | The same menu as a download row. |
| A playlist row | Select or deselect this video, Select all, Select none, Copy title, Copy link. |
| External tools | Check tools again. |
| A category card | Remove. |

**Remove from list** asks whether to remove only the entries (files stay) or also delete the files Sail made for them. Deleting asks you to confirm and cannot be undone.

## 8. Queues, categories and settings

- **Queues.** Create queues with their own folder and number of simultaneous files. Start a queue, hold it after the active files, or stop the active files. Move downloads between queues from the row menu.
- **Categories** sort finished files into folders by file type.
- **Download rules** (in Settings) decide once where and when downloads go. A rule has conditions (file type, site or all its subdomains, size above or below a number of megabytes) and actions (save into a folder, put into a named queue, or start only between two times, overnight windows included). Each rule has an on and off switch, Edit and Delete. A rule runs on its own when a download is added, the first matching rule wins over the default folder and queue, and a choice you make in the review window wins over the rule. The download list and the review window show which rule applied.
- **Settings** has a side list of sections: Settings (language, default folder, speed limit, connections, notifications), Theme, Customize toolbar, Download list appearance, Temporary storage, Categories, Direct-file proxy, Download byte quota and Manual download user agent. Changes on those sections apply after you select **Apply**.
- **Notifications.** In **Settings**, turn off "Show notifications" to stop the download-complete and playlist-finished notifications.

![The Settings side list](images/guide-settings-nav.png)

The program is available in eleven languages: Arabic (right-to-left), English, German, Spanish, Latin American Spanish, French, Hindi, Latin, Portuguese, Russian and Simplified Chinese. Choose it in **Settings**.

### Torrents
Sail has a **Torrents** tab. Paste a magnet link in the box and press **Add torrent**, or drop a .torrent file on the page. The Add torrent window opens by itself, even on top of your browser. Choose the files you want, the folder (Browse or Recent folders), and optionally a category, speed limits or a start time, then press **Download**. Select a torrent to see General, Files, Peers, Trackers and Speed, and right-click it for more actions. Edit trackers lets you paste a whole list. Settings, Torrents has speed limits, the number of active torrents, the incoming port, a watch folder and a switch to hide the tab. Public trackers are off unless you give a list address. Other peers and trackers can see your IP address when you download or share a torrent. A VPN can help, but Sail cannot check that your VPN works. The torrent engine, Watch now and subtitles have been tested by hand on Windows and by automated tests on Linux, but full screen in the player, the visible aspect-ratio change and the next-episode switch have not been tested on a real Windows machine yet, so please tell us what you find. **Watch now** plays the video while it downloads, and **Stream only (not saved)** plays it without keeping it (nothing is uploaded, and Sail asks to keep or delete when you close the player). Both use mpv. The first time, Sail downloads it for you (about 34 MB, checked against its SHA-256) into the Sail tools folder, together with its GPL license texts. You can also put your own mpv.exe in that folder.

### Watching a torrent: the Sail Player

![The Sail Player, all panels](images/sail-player-0.10.0-all-screens.png)
Sail plays a torrent with mpv and its own skin, the Sail Player. In the Add torrent window choose **Watch now** (plays while it downloads and saves the file) or **Stream only (not saved)**. The first time, Sail downloads mpv for you (see section 3).

While the video loads, a window shows the title's wide artwork and what is happening: getting torrent info, connecting to peers, downloading the start of the video with a live percentage. If nothing can be played, the player says why.

**Controls.** The top bar has a back arrow (returns to Sail), the title and fullscreen. The bottom bar has the seek bar, skip back and forward, play and pause, next video, volume and quick buttons for subtitles, audio, speed, aspect ratio and more. The controls fade a moment after the mouse stops and return when you move it. They stay up while paused, while you drag, and while a menu is open.

**Seek bar.** The bright part is what the player can play right now. The part behind it is what the torrent has already downloaded. The downloaded range stays visible even when the download is complete. Hold the skip buttons to keep seeking; they stop the moment you let go.

**Skip.** Tap skip again and again and the jumps grow (5 more seconds every 3 quick taps), with a small flash such as "+15 s". It works on the buttons, the Left and Right keys and the mouse wheel.

**Seeking to a part that is not downloaded.** Sail re-targets the download to the new position at once and closes the old request. A spinner shows until enough data has arrived. With few peers this can take time; the log (sail.log and sail-player.log, see section 11) records where the player asked to read and how fast data came.

**Previous and next video.** For a torrent with several videos, arrows appear on the screen edges. They are dimmed at the first and last video and hidden for a single video. Subtitle, nfo and image files are skipped. Order follows the season and episode numbers in the names, or natural name order if there are none. Hover an arrow for 2 seconds: a card shows a thumbnail, the position ("Next - 5 of 10"), the file name, and when the info card has it, the episode title and a short summary.

**Hide controls.** A button on the bar hides every control and gradient and ignores keys and mouse until you click it again.

**Keys.** Space play and pause, Left and Right seek, Up and Down volume, F fullscreen, M mute, N next, P previous, Esc closes the open menu first, then the preview, then leaves fullscreen. Click the video to pause and play; if the controls are hidden the first click only brings them up.

**Closing.** For a stream-only torrent Sail asks whether to keep the downloaded part as a normal download or delete it.

### The wide card before the player opens

When you press Watch now or Stream only, Sail does not make you stare at a frozen window. A **wide status window** opens at once, sits above everything else, and stays until the Sail Player is ready. Then it closes by itself.

- **The artwork.** It fills with the big wide backdrop of the title and the title logo, so you can see Sail knows what you are about to watch. If the title has no backdrop, Sail uses its poster. If it has neither, Sail takes a frame from the video itself as soon as there is one, and until then the card stays plain and dark.
- **What it says.** The headline is "Getting the video ready. The player opens by itself." Under it is the file name, and under that one live line that follows the real state of the torrent:
  - "Getting torrent info..." while Sail is still fetching the file list.
  - "Connecting to peers..." while it looks for people to download from.
  - "Downloading the start of the video... 12%" while the first part of the video arrives. The number moves up every second.
- **Nothing to click.** You do not need to do anything. When enough of the video is ready, the player opens and this window closes.
- **If a window cannot open,** the same card appears inside the Sail window instead, with the same text.
- **If the title is not found** (an unusual release name, no internet), the card still shows the headline, the file name and the live line, without artwork. Nothing is lost, only the picture.

### Movie and series info cards
When you add a torrent, Sail reads the release name and looks the title up. The Add torrent card shows the poster, title, rating and plot. Every episode file in the list shows its own picture, name, rating and summary. A movie's poster sits on its file row. The same artwork appears in the loading window and in the player's episode cards. To switch it off, untick **Look up movie and series info online** in **Settings, Torrents & Streaming**, section **Metadata**. Nothing is looked up then.

**Step 1, reading the name.** Sail takes the release name apart: the title, the year, the season and the episode, the quality, the source, the codec, the audio and the group. The episode's own name is kept apart from the show's. A show called 1923 keeps its name, and a name like Mad Max keeps every word of it.

**Step 2, asking the sources.** Sail asks all enabled sources at the same time. Each source gets 20 seconds (MyAnimeList only 4 seconds, because it is often slow), and the whole search gets 40 seconds. A source that could not be reached is not counted as one that answered.

**Step 3, choosing.** The candidates are scored by how well the title and year match. Sail tries the best three: if a source lists a title but cannot serve it, the next one is tried.

**Step 4, filling the card.** The full record comes from the source that found the title. Then every other source can add what is missing, one at a time, in this order: Cinemeta, TVmaze, MyAnimeList, AniList, TMDB, MDBList, TVDB, Fanart.tv, OMDb. Each gets 6 seconds. The first source that has a field keeps it, so the same title always gives the same card. Ratings are different: they are collected from every source that has one and listed together. An empty field stays empty rather than wrong.

**If a source is slow or fails.** The others fill in. If a source cannot be reached, it says nothing about whether the title exists. If no source could be reached at all, the card says so and asks you to check your connection; that failure is not remembered, so the card does not stay failed after the connection returns. If the sources answered but none knows the title, the card says that plainly with a search button. A lookup that found nothing is tried again after ten minutes.

**The sources.**

| Source | Needs a key? | What it gives |
|---|---|---|
| Cinemeta (Stremio's data) | No | Movies and series: poster, plot, logo, episode list with pictures. |
| TVmaze | No | Series: plot, episodes, ratings. |
| MyAnimeList (through Jikan) | No | Anime: plot, episodes, ratings. Limited to 4 seconds. |
| AniList | No | Anime: plot, episodes with pictures. |
| TMDB | Yes, free | Movies and series: plot, logo, artwork, episodes, ratings. |
| MDBList | Yes, free | Ratings collected from several services. It adds ratings to a title found elsewhere. |
| TVDB | Yes, free | Series: plot, episodes with names and summaries. |
| Fanart.tv | Yes, free | High-quality artwork and logos. It adds them to a title found elsewhere. |
| OMDb | Yes, free | Movie and series details, plot, ratings. |

The keyless sources work as soon as Sail starts. Keyed sources join only after you save a key. Free keys have the service's own daily limits; if a service refuses because a limit is reached, Sail simply uses the other sources.

**Adding a key.** Open **Settings, Torrents & Streaming**, section **Metadata**, find the service under **Metadata service keys**, select **Get a free key** (it opens the service's own page in your normal browser, never inside Sail), sign in there, and create a key:
- TMDB: themoviedb.org, your account settings, API.
- MDBList: mdblist.com, your preferences, API.
- TVDB: thetvdb.com, your dashboard, API key.
- Fanart.tv: fanart.tv, get an API key.
- OMDb: omdbapi.com, API key page (the key is sent by email).
Paste the key and wait a moment: Sail checks it and shows a green **Valid key** or a red **Invalid key**, or "Can't reach the service" if the check could not connect. Select **Save key**. After saving, the field stays filled and masked. **Remove key** deletes it. Keys are encrypted on this computer and are only ever sent to their own service. API keys and tokens are blanked in sail.log, which writes one line per request: the source, the address, the HTTP status, the time and the size.

**Wrong match.** Select **Pick the right title**. A search opens; type a name or paste the release name (Sail reads it the same way as the automatic lookup) and choose the right result. Picking by hand clears any remembered failure for that torrent.

**Artwork order.** While the video loads, Sail shows the wide backdrop first, then the poster, then a frame taken from the middle of the video if the title has neither. The frame is grabbed once and kept per torrent.

### Subtitles
In **Settings, Torrents & Streaming** choose your subtitle languages (set more than one if you like) and add your free key for each service you want: SubSource, SubDL and OpenSubtitles. A link beside each field opens the page for the key, and Sail checks it on entry. In the player, open the subtitle button. The panel has a fixed size, scrolls, and lists embedded tracks first (your languages first), then **Loaded** for subtitles found online. The search keeps running for about two minutes while you watch and adds new results as they arrive. A language with nothing found says so. If only one language is set, a hint reminds you to add more. The panel also has steppers for delay, size and vertical position. Font, colours, outline and background are in Settings, with a preview. Subtitles lift above the controls while they show.

### Stream-only torrents in the list
A torrent you only stream appears in the Torrent downloads window with the tag **Streaming**. **Delete** removes the entry and its cache. If you chose Keep when you closed the player, it stays as a normal torrent.

### Same file name in the review window
If a file with that name is already in the folder, the review window says so and offers **Rename** (adds the next free number), **Overwrite** (the old file is deleted only after the other checks pass) or **Cancel**. By default nothing is overwritten and your old file is kept.

### Ports and peer diagnostics
Sail picks a random listen port by default. A port you save in **Settings, Torrents & Streaming** is kept exactly. A router must allow incoming connections for the best speed.
If a torrent finds no peers, Sail now says what it measured: no tracker answered, no seeders reported, seeders but no address to dial, or peers dialed that never answered. If none of a magnet's own trackers answers, it also tries a short list of well-known web trackers (never for private torrents). sail.log lists, per tracker, how long it took and what it reported, the DHT node count, the ports it listens on, and a plain connection test to a few peers. The Add torrent window shows "Getting torrent info..." with a live counter, and the reason if it fails. Peers and trackers can see your IP address; a VPN can help, but Sail cannot check that your VPN works.

### The Setup version (install wizard)
Each release has two files: the Portable ZIP and `Sail-0.10.0-Beta-Build2-Setup.exe`. Use Setup if you want Sail installed like any Windows program; use the ZIP if you want to run it from a folder.

**Steps.** Setup has the Sail look (dark navy window, mint buttons and checkboxes with hover and pressed states, a dark title bar, an animated progress bar). It speaks all eleven languages and follows your Windows language.
1. **Welcome.** Says which version it installs and that your downloads and settings are not touched.
2. **Install folder.** The folder is shown; select **Browse** to change it. The default is a folder for your Windows account, so no administrator rights are needed.
3. **Options.** Tick what you want: **Add a Desktop shortcut**, **Start Sail when Windows starts**, **Open magnet links and .torrent files with Sail**. Select **Install** (or **Cancel**).
4. **Installing.** An animated progress bar.
5. **Finish.** "Sail is installed." Tick **Start Sail now** if you want it to open, then **Finish**.
If Sail is running, Setup asks you to close it first (also from its tray icon) and run Setup again. If something fails, Setup stops and shows the details.

**What it installs.** The program files for your Windows user, the `Browser-Extension` folder, a Start menu entry, the shortcuts and associations you ticked, and an entry in Windows Installed apps that shows the version. Updates work from inside the program (Check for updates, and the automatic check) and swap the new version in place; Installed apps shows the new version afterwards.

**Uninstall.** Use Windows Settings, Installed apps, Sail, Uninstall. It removes the program, the shortcuts and the startup and file-association entries. It asks: "Also delete your Sail settings and download list (the SailData folder)?" Choose No (the default) to keep them. Your downloaded files are never removed.

### Settings: Torrents & Streaming
Open **Settings** and choose **Torrents & Streaming**. Select **Apply** to save, **Default** to go back to the defaults, **Cancel** to undo.

**General**
- **Show the Torrents tab**: turn it off to hide the tab. Nothing is deleted.
- **Open magnet and .torrent links from the browser in Sail**: needs the connected extension. Turn it off to let the browser handle these links.
- **Open magnet links and .torrent files with Sail in Windows**: Windows opens these links in Sail, also when Sail is already running. It changes only your Windows account. If you move the Sail folder, turn it off and on again. If it was set up for another copy of Sail, a note says so; turn it on to use this folder.
- **Public tracker list address (optional)**: Sail adds these trackers to new torrents, except private ones. Empty means off. Only the address you type is contacted.
- **Download limit** and **Upload limit** for all torrents in KB/s (0 = no limit), **Maximum torrents downloading at the same time** (0 = no limit).
- **Incoming port** (0 = default; takes effect after a restart).
- **Watch folder**: new .torrent files placed there are added automatically. Empty means off. **Browse** picks the folder.
- **Streaming cache size, GB** and **Delete the streaming cache after watching**.

**Network and sharing** (applies after Sail restarts)
- **Use a random incoming port at every start** (on by default; a port you saved is kept), **Ask the router to open the port (UPnP / NAT-PMP)**, **Use DHT to find peers**, **Exchange peers with other peers (PEX)**, **Also look for peers on the local network**, **Allow uTP connections**, **Allow TCP connections**.
- **Encryption**: Prefer encryption, Require encryption, or Encryption off.
- **Hide the client name and version from peers**.
- **Connections per torrent** (0 = default, 50).
- **Stop seeding at this ratio** and **Stop seeding after this many minutes** (0 = no limit; they apply to the current session).

**Subtitles**
- **Subtitle language**, **Second subtitle language**, **Third subtitle language**.
- **Look for subtitles by itself when the player starts**.
- **Subtitle service keys**: SubSource, SubDL and OpenSubtitles, each with **Get a free key**, a short note on where to find the key (sign in, open your account's API page, create and copy a key; for OpenSubtitles choose API consumers, then New consumer), **Save key**, **Remove key** and the status "No key saved". Keys are checked as you type.

**Metadata**: **Look up movie and series info online**, the list of built-in sources, and **Metadata service keys** (see Movie and series info cards).

**Subtitle look**: a live preview (a frame from Big Buck Bunny, (c) Blender Foundation, CC BY 3.0), **Font**, **Text size**, **Height above the bottom edge (%)**, **Text color**, **Text opacity (%)**, **Outline** with width and color, **Drop shadow**, **Box behind the text** with color and opacity. This applies to plain subtitles (SRT, VTT). Styled ASS subtitles keep their own look.

### Player keys and menus, complete list
- Space or k: play and pause. Click the video: the same. F: fullscreen. M: mute. Esc: closes the open menu, then the preview, then leaves fullscreen. A double-click on a control does not toggle fullscreen.
- Left and Right: skip (accelerating). Mouse wheel: skip, or scroll the open panel. Up and Down: volume (5 per key press).
- N: next video. P: previous video.
- U: subtitle panel. T: tracks panel (audio and subtitle tracks). V: show or hide subtitles. C: cycle the subtitle track. A: next aspect ratio, Shift+A: back to automatic.
- Ctrl+Up and Ctrl+Down: move the subtitle text. Ctrl+Left and Ctrl+Right: resize it. Ctrl+B: switch the box behind it.
- 3 and 4: brightness down and up. 1 and 2: contrast. 7 and 8: saturation. B: picture back to normal.
- The speed panel has a slider (0.25 to 3 times) and quick chips 0.5, 0.75, 1.0, 1.25, 1.5 and 2.0. The aspect panel has Auto, Fill and fixed ratios.
- The **More** menu offers Screenshot, Always on top, Video info, Stream and download info (what the torrent is doing: peers and speed), and Settings (opens Torrents & Streaming).
- While the controls are hidden by the hide button, all of these keys are ignored until you click it again.

### Watching a torrent: the Sail Player
Sail plays a torrent with mpv and its own skin, the Sail Player. In the Add torrent window choose **Watch now** (plays while it downloads and saves the file) or **Stream only (not saved)**. The first time, Sail downloads mpv for you (see section 3).

While the video loads, a window shows the title's wide artwork and what is happening: getting torrent info, connecting to peers, downloading the start of the video with a live percentage. If nothing can be played, the player says why.

**Controls.** The top bar has a back arrow (returns to Sail), the title and fullscreen. The bottom bar has the seek bar, skip back and forward, play and pause, next video, volume and quick buttons for subtitles, audio, speed, aspect ratio and more. The controls fade a moment after the mouse stops and return when you move it. They stay up while paused, while you drag, and while a menu is open.

**Seek bar.** The bright part is what the player can play right now. The part behind it is what the torrent has already downloaded. The downloaded range stays visible even when the download is complete. Hold the skip buttons to keep seeking; they stop the moment you let go.

**Skip.** Tap skip again and again and the jumps grow (5 more seconds every 3 quick taps), with a small flash such as "+15 s". It works on the buttons, the Left and Right keys and the mouse wheel.

**Seeking to a part that is not downloaded.** Sail re-targets the download to the new position at once and closes the old request. A spinner shows until enough data has arrived. With few peers this can take time; the log (sail.log and sail-player.log, see section 11) records where the player asked to read and how fast data came.

**Previous and next video.** For a torrent with several videos, arrows appear on the screen edges. They are dimmed at the first and last video and hidden for a single video. Subtitle, nfo and image files are skipped. Order follows the season and episode numbers in the names, or natural name order if there are none. Hover an arrow for 2 seconds: a card shows a thumbnail, the position ("Next - 5 of 10"), the file name, and when the info card has it, the episode title and a short summary.

**Hide controls.** A button on the bar hides every control and gradient and ignores keys and mouse until you click it again.

**Keys.** Space play and pause, Left and Right seek, Up and Down volume, F fullscreen, M mute, N next, P previous, Esc closes the open menu first, then the preview, then leaves fullscreen. Click the video to pause and play; if the controls are hidden the first click only brings them up.

**Closing.** For a stream-only torrent Sail asks whether to keep the downloaded part as a normal download or delete it.

### Movie and series info cards
When you add a torrent, Sail reads the release name and looks the title up. The Add torrent card shows the poster, title, rating and plot. Every episode file in the list shows its own picture, name, rating and summary. A movie's poster sits on its file row. The same artwork appears in the loading window and in the player's episode cards. To switch it off, untick **Look up movie and series info online** in **Settings, Torrents & Streaming**, section **Metadata**. Nothing is looked up then.

**Step 1, reading the name.** Sail takes the release name apart: the title, the year, the season and the episode, the quality, the source, the codec, the audio and the group. The episode's own name is kept apart from the show's. A show called 1923 keeps its name, and a name like Mad Max keeps every word of it. Names of anime releases and studio-style names (site, date, performers) are read as their own kind.

**Step 2, asking the sources.** Sail asks all enabled sources at the same time. Each source gets 20 seconds (MyAnimeList only 4 seconds, because it is often slow), and the whole search gets 40 seconds. A source that could not be reached is not counted as one that answered.

**Step 3, choosing.** The candidates are scored by how well the title and year match. Sail tries the best three: if a source lists a title but cannot serve it, the next one is tried.

**Step 4, filling the card.** The full record comes from the source that found the title. Then every other source can add what is missing, one at a time, in this order: Cinemeta, TVmaze, MyAnimeList, AniList, TMDB, MDBList, TVDB, Fanart.tv, OMDb. Each gets 6 seconds. The first source that has a field keeps it, so the same title always gives the same card. Ratings are different: they are collected from every source that has one and listed together. An empty field stays empty rather than wrong.

**If a source is slow or fails.** The others fill in. If a source cannot be reached, it says nothing about whether the title exists. If no source could be reached at all, the card says so and asks you to check your connection; that failure is not remembered, so the card does not stay failed after the connection returns. If the sources answered but none knows the title, the card says that plainly with a search button. A lookup that found nothing is tried again after ten minutes.

**The sources.**

| Source | Needs a key? | What it gives |
|---|---|---|
| Cinemeta (Stremio's data) | No | Movies and series: poster, plot, logo, episode list with pictures. |
| TVmaze | No | Series: plot, episodes, ratings. |
| MyAnimeList (through Jikan) | No | Anime: plot, episodes, ratings. Limited to 4 seconds. |
| AniList | No | Anime: plot, episodes with pictures. |
| TMDB | Yes, free | Movies and series: plot, logo, artwork, episodes, ratings. |
| MDBList | Yes, free | Ratings collected from several services. It adds ratings to a title found elsewhere. |
| TVDB | Yes, free | Series: plot, episodes with names and summaries. |
| Fanart.tv | Yes, free | High-quality artwork and logos. It adds them to a title found elsewhere. |
| OMDb | Yes, free | Movie and series details, plot, ratings. |

The keyless sources work as soon as Sail starts. Keyed sources join only after you save a key. Free keys have the service's own daily limits; if a service refuses because a limit is reached, Sail simply uses the other sources.

**Adding a key.** Open **Settings, Torrents & Streaming**, section **Metadata**, find the service under **Metadata service keys**, select **Get a free key** (it opens the service's own page in your normal browser, never inside Sail), sign in there, and create a key:
- TMDB: themoviedb.org, your account settings, API.
- MDBList: mdblist.com, your preferences, API.
- TVDB: thetvdb.com, your dashboard, API key.
- Fanart.tv: fanart.tv, get an API key.
- OMDb: omdbapi.com, API key page (the key is sent by email).
Paste the key and wait a moment: Sail checks it and shows a green **Valid key** or a red **Invalid key**, or "Can't reach the service" if the check could not connect. Select **Save key**. After saving, the field stays filled and masked. **Remove key** deletes it. Keys are encrypted on this computer and are only ever sent to their own service. API keys and tokens are blanked in sail.log, which writes one line per request: the source, the address, the HTTP status, the time and the size.

**Wrong match.** Select **Pick the right title**. A search opens; type a name or paste the release name (Sail reads it the same way as the automatic lookup) and choose the right result. Picking by hand clears any remembered failure for that torrent.

**Artwork order.** While the video loads, Sail shows the wide backdrop first, then the poster, then a frame taken from the middle of the video if the title has neither. The frame is grabbed once and kept per torrent.

### Subtitles
In **Settings, Torrents & Streaming** choose your subtitle languages (set more than one if you like) and add your free key for each service you want: SubSource, SubDL and OpenSubtitles. A link beside each field opens the page for the key, and Sail checks it on entry. In the player, open the subtitle button. The panel has a fixed size, scrolls, and lists embedded tracks first (your languages first), then **Loaded** for subtitles found online. The search keeps running for about two minutes while you watch and adds new results as they arrive. A language with nothing found says so. If only one language is set, a hint reminds you to add more. The panel also has steppers for delay, size and vertical position. Font, colours, outline and background are in Settings, with a preview. Subtitles lift above the controls while they show.

### Stream-only torrents in the list
A torrent you only stream appears in the Torrent downloads window with the tag **Streaming**. **Delete** removes the entry and its cache. If you chose Keep when you closed the player, it stays as a normal torrent.

### Same file name in the review window
If a file with that name is already in the folder, the review window says so and offers **Rename** (adds the next free number), **Overwrite** (the old file is deleted only after the other checks pass) or **Cancel**. By default nothing is overwritten and your old file is kept.

### Ports and peer diagnostics
Sail picks a random listen port by default. A port you save in **Settings, Torrents & Streaming** is kept exactly. A router must allow incoming connections for the best speed.
If a torrent finds no peers, Sail now says what it measured: no tracker answered, no seeders reported, seeders but no address to dial, or peers dialed that never answered. If none of a magnet's own trackers answers, it also tries a short list of well-known web trackers (never for private torrents). sail.log lists, per tracker, how long it took and what it reported, the DHT node count, the ports it listens on, and a plain connection test to a few peers. The Add torrent window shows "Getting torrent info..." with a live counter, and the reason if it fails. Peers and trackers can see your IP address; a VPN can help, but Sail cannot check that your VPN works.

### The Setup version
Each release has two files: the Portable ZIP and `Sail-<version>-Setup.exe`. Setup is a wizard: welcome, install folder (Browse), shortcut, startup and .torrent options, progress, finish. It installs for your Windows user only (no admin needed), adds a Start menu entry and an optional desktop shortcut, can turn on Start with Windows and the .torrent and magnet association, and speaks all eleven languages. Updates work from inside the program. To remove it, use Windows Settings, Installed apps; it asks whether to keep your SailData folder (kept by default).

### Settings: Torrents & Streaming
Open **Settings** and choose **Torrents & Streaming**. Select **Apply** to save, **Default** to go back to the defaults, **Cancel** to undo.

**General**
- **Show the Torrents tab**: turn it off to hide the tab. Nothing is deleted.
- **Open magnet and .torrent links from the browser in Sail**: needs the connected extension. Turn it off to let the browser handle these links.
- **Open magnet links and .torrent files with Sail in Windows**: Windows opens these links in Sail, also when Sail is already running. It changes only your Windows account. If you move the Sail folder, turn it off and on again. If it was set up for another copy of Sail, a note says so; turn it on to use this folder.
- **Public tracker list address (optional)**: Sail adds these trackers to new torrents, except private ones. Empty means off. Only the address you type is contacted.
- **Download limit** and **Upload limit** for all torrents in KB/s (0 = no limit), **Maximum torrents downloading at the same time** (0 = no limit).
- **Incoming port** (0 = default; takes effect after a restart).
- **Watch folder**: new .torrent files placed there are added automatically. Empty means off. **Browse** picks the folder.
- **Streaming cache size, GB** and **Delete the streaming cache after watching**.

**Network and sharing** (applies after Sail restarts)
- **Use a random incoming port at every start** (on by default; a port you saved is kept), **Ask the router to open the port (UPnP / NAT-PMP)**, **Use DHT to find peers**, **Exchange peers with other peers (PEX)**, **Also look for peers on the local network**, **Allow uTP connections**, **Allow TCP connections**.
- **Encryption**: Prefer encryption, Require encryption, or Encryption off.
- **Hide the client name and version from peers**.
- **Connections per torrent** (0 = default, 50).
- **Stop seeding at this ratio** and **Stop seeding after this many minutes** (0 = no limit; they apply to the current session).

**Subtitles**
- **Subtitle language**, **Second subtitle language**, **Third subtitle language**.
- **Look for subtitles by itself when the player starts**.
- **Subtitle service keys**: SubSource, SubDL and OpenSubtitles, each with **Get a free key**, a short note on where to find the key (sign in, open your account's API page, create and copy a key; for OpenSubtitles choose API consumers, then New consumer), **Save key**, **Remove key** and the status "No key saved". Keys are checked as you type.

**Metadata**: **Look up movie and series info online**, the list of built-in sources, and **Metadata service keys** (see Movie and series info cards).

**Subtitle look**: a live preview (a frame from Big Buck Bunny, (c) Blender Foundation, CC BY 3.0), **Font**, **Text size**, **Height above the bottom edge (%)**, **Text color**, **Text opacity (%)**, **Outline** with width and color, **Drop shadow**, **Box behind the text** with color and opacity. This applies to plain subtitles (SRT, VTT). Styled ASS subtitles keep their own look.

### Player keys and menus, complete list
- Space or k: play and pause. Click the video: the same. F: fullscreen. M: mute. Esc: closes the open menu, then the preview, then leaves fullscreen. A double-click on a control does not toggle fullscreen.
- Left and Right: skip (accelerating). Mouse wheel: skip, or scroll the open panel. Up and Down: volume (5 per key press).
- N: next video. P: previous video.
- U: subtitle panel. T: tracks panel (audio and subtitle tracks). V: show or hide subtitles. C: cycle the subtitle track. A: next aspect ratio, Shift+A: back to automatic.
- Ctrl+Up and Ctrl+Down: move the subtitle text. Ctrl+Left and Ctrl+Right: resize it. Ctrl+B: switch the box behind it.
- 3 and 4: brightness down and up. 1 and 2: contrast. 7 and 8: saturation. B: picture back to normal.
- The speed panel has a slider (0.25 to 3 times) and quick chips 0.5, 0.75, 1.0, 1.25, 1.5 and 2.0. The aspect panel has Auto, Fill and fixed ratios.
- The **More** menu offers Screenshot, Always on top, Video info, Stream and download info (what the torrent is doing: peers and speed), and Settings (opens Torrents & Streaming).
- While the controls are hidden by the hide button, all of these keys are ignored until you click it again.

## 9. Updates

Open **About**, then **Check for updates**. Sail asks the Sail releases page on GitHub and tells you plainly one of these:

- you are up to date;
- a newer version is available (you can download it, and Sail checks the file against its published SHA-256);
- a newer version is published but its package is not ready or cannot be verified yet, so try later;
- no release has been published yet;
- GitHub could not be reached, is limiting checks right now, or its release list could not be read.

Press **Download and install**. Sail downloads the update with a progress bar, checks it against its published SHA-256, closes, replaces its program files and the `Browser-Extension` folder, and starts the new version. Your `SailData` folder and your downloaded files are not touched. If the new version does not start, the old files are put back and Sail starts again and tells you the update was undone. If the browser extension changed, reload it on the extensions page of your browser (or restart the browser).

If downloads are running, Sail warns first and offers two choices: pause them and update now (they continue by themselves after the restart), or wait until they finish and then update.

Sail also checks for a newer version when it starts. If there is one, a dialog shows its version, size and release notes. Untick **Check for updates when Sail starts** in About to turn this off.

You can still update by hand: extract the new ZIP to a new folder and copy your `SailData` folder next to the new `Sail.exe`.

After each update Sail reminds you to reload the extension on the extensions page of your browser (or restart the browser), so the browser uses the new files, because the update replaces the `Browser-Extension` folder.

### Start with Windows

Sail can open by itself when you sign in to Windows. It is off by default. Turn it on in **Settings**. It works in the portable package, adds one startup entry for your Windows account only, and turning the option off removes that entry. Sail tells you if the folder was moved.

## 10. Remove Sail

**Setup version:** open Windows Settings, then Apps, then Installed apps, find Sail and choose Uninstall. Sail asks if you also want to delete your settings and download list (the SailData folder); the default keeps them. Downloaded files stay where they are.

**Portable version:** exit Sail from the tray icon (right-click, **Exit Sail and pause downloads**) and delete the folder. Downloaded files stay where they are. If you turned on **Start with Windows**, turn it off first so its startup entry is removed. The Portable version does not change the registry otherwise.

## 11. Report a problem

Open an issue on the repository. Include a screenshot, your Windows version (10 or 11), what you were doing just before, and the log from **Developer Log**, **Copy log** (private links, tokens, passwords and your user name in folder paths are hidden; file, folder and site names are not, so review it before sharing and send it privately). Do not post personal files or links that contain passwords.

## 12. Reference: every screen, setting and button

This part lists each screen of Sail in the order of the side list, with its labels and the notes Sail shows on it. Sections 1 to 11 explain how to use them.

### Screen: Queues

  Start, hold or schedule each queue independently. Several queues can run at once only when you start them. Hold lets active files finish.

- Create a queue
- Name
- Default destination for new jobs assigned to this queue
- Browse...
- Simultaneous files, 1 to 8
- Create queue

### Screen: New download

  Review the destination and choose when to start before any bytes are downloaded.

- Direct HTTP / HTTPS file link
- Filename, optional
- Use saved login for this download
  Windows only, https only. Opening the review does not contact the site. The optional size check and the download act as that account, are sent only to this exact site, and stop if the server redirects somewhere else.

- Review download
  A web page is not a direct file. Protected or session-dependent links may not work.


### Screen: Video & audio

  Supported public, non-DRM sources. No browser cookies or sign-in sessions are copied.

- Watch page or public media manifest
- Show formats
- Review manifest variants
- Download as stream (.m3u8 / .mpd)
  For a public HLS (.m3u8) or DASH (.mpd) link, using N_m3u8DL-RE from External tools. You choose this yourself; Sail never switches to it automatically. Sail refuses streams whose playlist asks for a licence (DRM or similar). An ordinary HLS stream with its key in the playlist is decrypted by the tool as normal playback. The check reads the playlists when you add the link. Progress shows downloaded size only.

  Connects directly from this computer because no proxy applies. Reads one HLS or DASH playlist over HTTPS with Sail itself and lists its variants. It starts no download and does not use the stream tool.

- Filename without extension
- Start time (optional)
- End time (optional)
  Download only a part of the video. Use times such as 1:23 or 0:01:23. Leave both empty for the whole video.


**Playlist**

  Download a whole playlist or choose the videos you want. Works for YouTube playlists and other sites the video tool supports.

- Playlist address
- Load playlist
- Select all
- Select none
  Only the first 300 videos are shown.

- Quality
- Video quality
  Quality is chosen from what each video offers. If a video has nothing at or below the chosen size, its smallest quality is used.

- Destination folder
- Browse...
- Save in a folder named after the playlist
- Number files in playlist order
- Start download
- Add to queue

### Screen: Batch links

  Direct links only. One link per line, or a numeric range such as file[01:20].zip. Maximum 200 links.

- Preview links
- Add preview to held queue
  Batch jobs use the default destination. Review this list before adding.

- Patterned batch and text import
- URL template with one *
- From
- To
- Numeric padding
- Generate candidates
- Import text links
- Browse...
- Review text links
  Maximum 1000 candidates. Review URLs, filenames and destination before adding. Nothing starts automatically.

- Queue
- Use saved login for these links
  Windows only, https only. Every link must be on that login's exact site or the whole batch is refused. Nothing is requested until you start the queue.

  Duplicate URLs already in the download list are refused. Edit filenames when URL paths collide. Destination availability and permission are checked when transfer starts.

- Destination folder (blank uses queue default)
- Clear review
- Add checked to held queue
- Export text links
  Text links only, not a partial-file backup.

- Save text link file

### Screen: Customize toolbar


### Screen: Direct-file proxy

- Proxy mode
- HTTP or SOCKS5 proxy URL, no login details
- HTTPS proxy URL, optional, http:// only
  Optional. When set, https:// downloads use this proxy and plain http:// downloads use the address above. Needs an http:// address above, not SOCKS5. Leave empty to use one proxy for both.

- Connect directly to these servers, one per line
  Manual mode only. Servers listed here connect without the proxy. An entry like example.com also covers its subdomains. Use * only in front labels, for example *.example.com. IPv4 addresses match exactly. No ports, ranges or IPv6. At most 100 entries. Manual mode ignores the NO_PROXY variable.

  Listed servers are looked up by this computer's own DNS and connect directly, not through the proxy. Your network and DNS provider can see them, even when the proxy is SOCKS5h, which otherwise resolves names at the proxy.

  Applies to new direct-file downloads, including browser handoffs and batch links. Existing entries keep their captured policy. Metadata, resume, link refresh, and ZIP preview use that policy.

  Video tools, external-tool downloads, and license traffic ignore this setting. Environment uses HTTP_PROXY, HTTPS_PROXY, and NO_PROXY, not Windows or browser proxy settings. Manual mode ignores NO_PROXY.

  The proxy can read plain HTTP traffic and see HTTPS destination names. It can resolve redirect destinations, including private hosts. HTTPS certificates are still checked. Proxy failure does not silently switch to direct. This is not anonymity or a browser login session.

  Manual URLs support http://, socks5:// and socks5h://. Both SOCKS5 schemes resolve destination names at the proxy. No PAC, SOCKS4, or HTTPS-to-proxy support. Default stages Environment variables. Apply saves this tab. Cancel restores saved values.

  SOCKS5 connection setup is limited to 20 seconds, not the whole transfer. SOCKS5 environment URLs are refused; use Manual mode. ALL_PROXY is not read.


**Proxy login**

  A proxy login is sent without encryption to an http:// or SOCKS5 proxy. By default it is allowed only for a proxy on this computer or on a private network. The password is kept encrypted on this computer and is never shown again.

- Login for the proxy address above
- Login for the HTTPS proxy address
- Proxy user name
- Proxy password
- Send this login without encryption to a proxy outside this computer and private network
- Save proxy login
- Save proxy login for the HTTPS proxy address
- Apply
- Default
- Cancel

### Screen: Download byte quota

- Enable shared file-body quota
- Bytes per window
- Window duration, seconds
  Counts file-response body bytes delivered to Sail, including retries and decoded data. Not an ISP or wire-traffic limit.

  Metadata, ZIP preview, link-refresh checks and other apps are not counted. Video tools are blocked while enabled.

  Disabled traffic is not counted. Re-enabling the same policy keeps its previous allowance. Pause all transfers before changing settings.

  Apply never resets an existing window. Use the separate reset action to change the budget or period, recover a missing ledger, or recover after a clock change.

  A failed settings commit blocks all direct downloads until Sail restarts. Old ledgers are retained, never deleted automatically.

  At most 64 ledger files, including the current one. Further resets are refused at the limit. Review the exact folder below; do not blindly delete current ledgers or guard files.

  Charged includes durable reservations and may exceed received data after a crash. Read error and redirect bodies count too. Transport prefetch, headers and TLS overhead are not measured.

- Apply
- Cancel
- Start a new quota window

### Screen: Manual download user agent

- User-Agent header
  Applies only to new manual direct and batch downloads. Existing entries, browser handoffs, and video tools keep their own behavior. Empty uses SailDownloads/0.1. This header identifies the client to download servers, it does not provide a browser login session.

- Apply
- Default
- Cancel

### Screen: Theme

  Applies to Sail windows. Browser extension pages keep their current style. Default stages the original dark theme.

- Apply
- Default
- Cancel

### Screen: Download list appearance


### Screen: Temporary storage

- Temporary download folder
- Browse...
  Empty uses each download destination. Changes affect new downloads only. Existing partial files stay in place. Final files are verified before temporary data is removed. Finalization can need free space on both drives.

- Apply
- Default
- Cancel

**Server file dates**

- Keep server dates for new direct-file downloads
  Uses the server Last-Modified claim, not a proven original creation date. Windows sets creation and modification fields; Linux sets modification only. Video tools are excluded. Existing jobs keep their captured setting.

  Missing or invalid dates and unsupported timestamp writes leave dates unchanged and show a warning. Access time may change during verification. Native Windows date behavior is not yet verified.

  Enabling server dates adds a full-file verification read and may need an extra full-size temporary copy. Unsafe stages stop publication and keep temporary data for review.

  Server dates require a link-capable destination filesystem; Linux also requires /proc/self/fd. There is no move fallback with this option. Verification and temporary copy costs still apply when the server date is missing. Windows publication with this option is not yet natively verified.


**Portable preferences**

  Preferences only, not a full backup. Excludes downloads, partial files, paths, categories, queues, schedules, proxy, connection rules, history, quota, tools, browser login data and licenses. Keep exported files private: the manual user agent is included.

  Pause downloads and wait for video requests before applying. Appearance and language change now. Inherited speed limits and connection counts affect later transfer starts, including queued, scheduled and resumed jobs; server connection rules and job speed overrides remain. Existing jobs keep their captured user agent and server-date choice. New jobs capture the imported defaults.

  If server dates are enabled, extra full-file verification and temporary-copy costs apply, even without a server date. A link-capable filesystem and Linux /proc/self/fd are required, with no move fallback. Native Windows publication is unverified.

  Choose a UTF-8 Sail preferences JSON file, at most 64 KiB. Preview does not apply changes or contact download servers. Any change to the file or saved preferences requires a new preview.

- Export preferences
- Preview preferences file
- Apply reviewed preferences

### Screen: Categories


### Screen: Settings

- Default download folder
- Browse...
- Speed limit, KB/s
- Maximum direct-file connections, 1 to 32
  Applies to the next direct-file transfer. A server must support validated byte ranges; actual connections can be lower. Video-tool connections are controlled by that tool.

  0 means unlimited. Each queue controls simultaneous files. The speed limit is shared by all active transfers. Server support is required for resume and multiple connections.

- Download the video and audio tools automatically when they are missing
  Turn this off if you prefer to download them yourself. The Download tools button in the banner and the External tools tab still work.


**Server connection rules**

  One rule per line: server name, space, connections. Use *.example.com for subdomains only. Applies to new direct-file transfers; redirects keep the original transfer limit.


**Window presentation**

- Open progress windows when starting downloads
- Show a window when each download finishes
  These settings affect windows only. Transfers and schedules are unchanged. Turn completion windows off for batches to avoid many popups.

- Show notifications (download complete, playlist finished)
- Show the review dialog for downloads captured from the browser
  Turn this off to start browser downloads at once with the suggested name and folder. If the name or folder is already taken, the dialog still opens. This choice is saved as soon as you change it.

- When a batch contains a link that is already in the list Ask me (refuse and let me edit)Skip the repeated linkAdd it with a new file name
  Existing entries and existing files are never changed or overwritten. A link repeated inside the same batch is handled the same way: the first one is kept. Imported plans always ask. This choice is saved as soon as you change it.

  Default stages the standard values. Apply saves this tab. Cancel restores saved values. Downloads and existing files are not reset.

- Apply
- Default
- Cancel
- Open default folder

**Video options**

- Cut sponsor segments from videos (SponsorBlock)
  Off by default. Needs ffmpeg and contacts the public SponsorBlock service with a short hash of the video ID. Sponsor, self-promotion and reminder segments are cut from the saved file, and the original is not kept.


**Server sign-in methods**

- Allow Digest sign-in for saved logins
  Off by default. Only when a server offers Digest and not Basic, Sail answers once with a digest of the saved login, for that exact site only. The password itself is not sent.


**Power options**

- Keep the computer awake while downloading
- Wake the computer for scheduled downloads
  Off by default. Windows only. Sail does not change your power plan and does not shut down or sleep the computer unless you choose that under When done. Waking from sleep also needs Windows to allow wake timers.


**File conversion**

- Allow converting finished files with FFmpeg
  Off by default. Converting writes a new file next to the original and never changes or removes the original. FFmpeg must be installed with the video tools.


**Hugging Face repositories**

- Allow browsing public Hugging Face repositories
  Off by default. Sail contacts only huggingface.co, lists the files of a public model or dataset and adds the ones you pick as normal downloads, checked against their SHA-256 when they finish. No account or token is used.

- Model or dataset (owner/name or link)
- List files
- Add selected files

**After-download scan**

- Run a scanner program on each file after it finishes
- Scanner program (full path)
- Arguments ({file} is replaced with the downloaded file)
  Off by default. Sail runs only the program you choose, without a shell, and only on files it downloaded. A non-zero exit code is shown as a warning. The file is never deleted or moved.

- Save scan settings

### Screen: External tools


**Installed versions**

  Unselected groups keep bundled tools. Mixed versions are not a compatibility guarantee. Switching is refused while video work is in use.

  Default stages the latest stable provider releases. Apply downloads, verifies and switches all choices together. Cancel restores the saved profile.

  Downloaded packages are checked against provider digests and local receipts. This is not a signature or protection from another program running as you.

- Check for updates
- Default
- Check tools again
- Restore bundled tools
- Apply
- Cancel

### Screen: Browser connection


**Connect this browser**

  Load the supplied Browser-Extension folder in Chrome, Edge or Brave with your consent. Automatic installation and Firefox release signing are not supplied.

- Open extension files
- Copy private connection link
  Paste the link into the Sail extension, enable capture and save. Sail keeps the link between restarts, so reconnect only when the status below says the link is out of date. Never share the connection link.

- More details
  Direct file links can be reviewed in Sail before a browser download starts. Other downloads use a browser fallback which may show the browser Save As dialog first. JavaScript, blob and signed-in Drive downloads are not guaranteed. Check Transfer outcome in the extension.

  Sail does not disable other download managers. To fetch a protected link, it receives your sign-in cookies for that site from the extension, keeps them in memory only and sends them only to that site. Cancel download cancels the pending browser fallback too. Return to browser resumes it. Closing the review leaves it waiting.


**Add the extension step by step**

  Open your browser's extensions page by typing its address in the address bar:

  Chrome, Brave, Edge, Opera, Vivaldi and Yandex Browser all use the same steps below. Chrome and Brave have been checked. Edge, Opera, Vivaldi and Yandex Browser use the same Chromium steps but have not been tested.

  The Sail Download Bridge asks for permission to read cookies. It uses this only to pass your browser's sign-in for a download to Sail, so protected links (for example Google Drive) can be fetched. The cookies stay in memory, are sent only to the site of that download, and are never saved or logged.

  If your browser shows a Save As window for every download, turn off Ask where to save each file in the browser's download settings. While Sail is connected, the extension cancels the browser's own download at once, but a browser can still show its Save As window for a moment.

  Open the extensions page in your browser, then turn on Developer mode at the top right.

  Select Load unpacked, then choose the Browser-Extension folder next to Sail.exe. Keep that folder in a permanent place.

  Sail Download Bridge now appears in the list. Use the puzzle-piece icon in the browser toolbar to pin it.

  Select Copy private connection link above. Then click the Sail extension icon and paste the link into the first box.

  Tick Send new browser downloads to Sail, then save the connection. Sail keeps the link between restarts.

  Press Apply after every change in the extension. Ticking an option does nothing until you press Apply at the bottom of the popup.

  The screenshots come from Chrome on another system, and Edge or Brave look slightly different. Loading an unpacked extension is a manual step until Sail is available in a browser store. This guide has not been tested on Windows yet.


### Screen: About

  Made for people, not for a monopoly.


**Updates**

- Check for updates when Sail starts
  Sail asks GitHub for the release list each time it starts. Nothing is sent about you or your downloads. Nothing is downloaded or installed unless you choose it.

- Check for updates
- Download and install
- Cancel
- Install and restart
- Open folder

**Support Sail**

  Sail is free for everyone. If it helps you, you can support its development.

- Donate
  Icons: Lucide (ISC license)


### Screen: Help


### Screen: Developer Log

  Having a problem? Copy the log and send it to us.

  Review the log before you share it. It can still contain file names, folder names and your Windows user name. Send it privately, not in a public channel.

  Sail records what it does in one log file, including browser requests, windows, downloads and video tools. Private links, tokens, passwords and the user name in folder paths are hidden. File names, folder names and site names are not. After a problem, choose Copy log.

- Copy log
- Open log folder
- Show log
- Refresh log

## Dialogs

### Dialog: updateDialog

- A new version of Sail is available
- Release notes are shown as published, in English.
- Download and install
- Install and restart
- Wait for downloads to finish, then update
- Cancel

### Dialog: removeDialog

- Remove downloads
- Choose what to remove. Removing only the list entries keeps every file on disk.
- Remove entries only
- Remove entries and delete files
- Cancel

### Dialog: authRetryDialog

- Retry with a saved login
- Choose the login to use. It is sent only to this exact site. Nothing is sent until you press Retry. This retries the same download; it does not add a new one.
- This restarts the download from the beginning in a single stream. Data already downloaded stays on disk, unused, and Sail does not remove it.
- If the queue is paused or stopped, the retried download waits there until the queue runs.
- Retry
- Cancel

### Dialog: reviewDialog

- Review download
- Compact review (fewer options)
- Start / next available runs after any active transfer. Add to queue holds the waiting queue until you start it.
- Continue from the earlier file
- Category
- Filename
- Find an unused filename
- Move existing file aside
- Stages a numbered filename when this destination is taken. Existing files and entries are unchanged. Review and accept the download separately.
- Move existing file aside renames the file already in that folder, only after you confirm the two names. It is not deleted or overwritten.
- Description
- Queue
- Destination folder, independent for this download
- Browse...
- Schedule in this computer's local time
- Sail must remain open. After a restart, scheduled jobs retain their time and run when Sail is open and the time has arrived. Start / next available runs after any active transfer. Add to queue holds the waiting queue until you start it. Cancel download also cancels an existing browser fallback. Return to browser resumes it. Keep pending closes this review without starting or canceling anything.
- ZIP contents preview
- Preview contacts the download server with your download headers and makes several requests. One-use links may stop working. It lists archive metadata only, without extracting files or checking safety. ZIP64, multi-disk, and unsupported range servers are refused.
- Too many entries or too-long filenames can exceed the preview metadata limit. This does not change the download.
- Load ZIP preview
- Cancel preview
- Start / next available
- Add to queue
- Schedule
- Cancel download
- Return to browser
- Keep pending

## 12. Reference: every screen, setting and button

This part lists each screen of Sail in the order of the side list, with its labels and the notes Sail shows on it. Sections 1 to 11 explain how to use them.

### Screen: Queues

  Start, hold or schedule each queue independently. Several queues can run at once only when you start them. Hold lets active files finish.

- Create a queue
- Name
- Default destination for new jobs assigned to this queue
- Browse...
- Simultaneous files, 1 to 8
- Create queue

### Screen: New download

  Review the destination and choose when to start before any bytes are downloaded.

- Direct HTTP / HTTPS file link
- Filename, optional
- Use saved login for this download
  Windows only, https only. Opening the review does not contact the site. The optional size check and the download act as that account, are sent only to this exact site, and stop if the server redirects somewhere else.

- Review download
  A web page is not a direct file. Protected or session-dependent links may not work.


### Screen: Video & audio

  Supported public, non-DRM sources. No browser cookies or sign-in sessions are copied.

- Watch page or public media manifest
- Show formats
- Review manifest variants
- Download as stream (.m3u8 / .mpd)
  For a public HLS (.m3u8) or DASH (.mpd) link, using N_m3u8DL-RE from External tools. You choose this yourself; Sail never switches to it automatically. Sail refuses streams whose playlist asks for a licence (DRM or similar). An ordinary HLS stream with its key in the playlist is decrypted by the tool as normal playback. The check reads the playlists when you add the link. Progress shows downloaded size only.

  Connects directly from this computer because no proxy applies. Reads one HLS or DASH playlist over HTTPS with Sail itself and lists its variants. It starts no download and does not use the stream tool.

- Filename without extension
- Start time (optional)
- End time (optional)
  Download only a part of the video. Use times such as 1:23 or 0:01:23. Leave both empty for the whole video.


**Playlist**

  Download a whole playlist or choose the videos you want. Works for YouTube playlists and other sites the video tool supports.

- Playlist address
- Load playlist
- Select all
- Select none
  Only the first 300 videos are shown.

- Quality
- Video quality
  Quality is chosen from what each video offers. If a video has nothing at or below the chosen size, its smallest quality is used.

- Destination folder
- Browse...
- Save in a folder named after the playlist
- Number files in playlist order
- Start download
- Add to queue

### Screen: Batch links

  Direct links only. One link per line, or a numeric range such as file[01:20].zip. Maximum 200 links.

- Preview links
- Add preview to held queue
  Batch jobs use the default destination. Review this list before adding.

- Patterned batch and text import
- URL template with one *
- From
- To
- Numeric padding
- Generate candidates
- Import text links
- Browse...
- Review text links
  Maximum 1000 candidates. Review URLs, filenames and destination before adding. Nothing starts automatically.

- Queue
- Use saved login for these links
  Windows only, https only. Every link must be on that login's exact site or the whole batch is refused. Nothing is requested until you start the queue.

  Duplicate URLs already in the download list are refused. Edit filenames when URL paths collide. Destination availability and permission are checked when transfer starts.

- Destination folder (blank uses queue default)
- Clear review
- Add checked to held queue
- Export text links
  Text links only, not a partial-file backup.

- Save text link file

### Screen: Customize toolbar


### Screen: Direct-file proxy

- Proxy mode
- HTTP or SOCKS5 proxy URL, no login details
- HTTPS proxy URL, optional, http:// only
  Optional. When set, https:// downloads use this proxy and plain http:// downloads use the address above. Needs an http:// address above, not SOCKS5. Leave empty to use one proxy for both.

- Connect directly to these servers, one per line
  Manual mode only. Servers listed here connect without the proxy. An entry like example.com also covers its subdomains. Use * only in front labels, for example *.example.com. IPv4 addresses match exactly. No ports, ranges or IPv6. At most 100 entries. Manual mode ignores the NO_PROXY variable.

  Listed servers are looked up by this computer's own DNS and connect directly, not through the proxy. Your network and DNS provider can see them, even when the proxy is SOCKS5h, which otherwise resolves names at the proxy.

  Applies to new direct-file downloads, including browser handoffs and batch links. Existing entries keep their captured policy. Metadata, resume, link refresh, and ZIP preview use that policy.

  Video tools, external-tool downloads, and license traffic ignore this setting. Environment uses HTTP_PROXY, HTTPS_PROXY, and NO_PROXY, not Windows or browser proxy settings. Manual mode ignores NO_PROXY.

  The proxy can read plain HTTP traffic and see HTTPS destination names. It can resolve redirect destinations, including private hosts. HTTPS certificates are still checked. Proxy failure does not silently switch to direct. This is not anonymity or a browser login session.

  Manual URLs support http://, socks5:// and socks5h://. Both SOCKS5 schemes resolve destination names at the proxy. No PAC, SOCKS4, or HTTPS-to-proxy support. Default stages Environment variables. Apply saves this tab. Cancel restores saved values.

  SOCKS5 connection setup is limited to 20 seconds, not the whole transfer. SOCKS5 environment URLs are refused; use Manual mode. ALL_PROXY is not read.


**Proxy login**

  A proxy login is sent without encryption to an http:// or SOCKS5 proxy. By default it is allowed only for a proxy on this computer or on a private network. The password is kept encrypted on this computer and is never shown again.

- Login for the proxy address above
- Login for the HTTPS proxy address
- Proxy user name
- Proxy password
- Send this login without encryption to a proxy outside this computer and private network
- Save proxy login
- Save proxy login for the HTTPS proxy address
- Apply
- Default
- Cancel

### Screen: Download byte quota

- Enable shared file-body quota
- Bytes per window
- Window duration, seconds
  Counts file-response body bytes delivered to Sail, including retries and decoded data. Not an ISP or wire-traffic limit.

  Metadata, ZIP preview, link-refresh checks and other apps are not counted. Video tools are blocked while enabled.

  Disabled traffic is not counted. Re-enabling the same policy keeps its previous allowance. Pause all transfers before changing settings.

  Apply never resets an existing window. Use the separate reset action to change the budget or period, recover a missing ledger, or recover after a clock change.

  A failed settings commit blocks all direct downloads until Sail restarts. Old ledgers are retained, never deleted automatically.

  At most 64 ledger files, including the current one. Further resets are refused at the limit. Review the exact folder below; do not blindly delete current ledgers or guard files.

  Charged includes durable reservations and may exceed received data after a crash. Read error and redirect bodies count too. Transport prefetch, headers and TLS overhead are not measured.

- Apply
- Cancel
- Start a new quota window

### Screen: Manual download user agent

- User-Agent header
  Applies only to new manual direct and batch downloads. Existing entries, browser handoffs, and video tools keep their own behavior. Empty uses SailDownloads/0.1. This header identifies the client to download servers, it does not provide a browser login session.

- Apply
- Default
- Cancel

### Screen: Theme

  Applies to Sail windows. Browser extension pages keep their current style. Default stages the original dark theme.

- Apply
- Default
- Cancel

### Screen: Download list appearance


### Screen: Temporary storage

- Temporary download folder
- Browse...
  Empty uses each download destination. Changes affect new downloads only. Existing partial files stay in place. Final files are verified before temporary data is removed. Finalization can need free space on both drives.

- Apply
- Default
- Cancel

**Server file dates**

- Keep server dates for new direct-file downloads
  Uses the server Last-Modified claim, not a proven original creation date. Windows sets creation and modification fields; Linux sets modification only. Video tools are excluded. Existing jobs keep their captured setting.

  Missing or invalid dates and unsupported timestamp writes leave dates unchanged and show a warning. Access time may change during verification. Native Windows date behavior is not yet verified.

  Enabling server dates adds a full-file verification read and may need an extra full-size temporary copy. Unsafe stages stop publication and keep temporary data for review.

  Server dates require a link-capable destination filesystem; Linux also requires /proc/self/fd. There is no move fallback with this option. Verification and temporary copy costs still apply when the server date is missing. Windows publication with this option is not yet natively verified.


**Portable preferences**

  Preferences only, not a full backup. Excludes downloads, partial files, paths, categories, queues, schedules, proxy, connection rules, history, quota, tools, browser login data and licenses. Keep exported files private: the manual user agent is included.

  Pause downloads and wait for video requests before applying. Appearance and language change now. Inherited speed limits and connection counts affect later transfer starts, including queued, scheduled and resumed jobs; server connection rules and job speed overrides remain. Existing jobs keep their captured user agent and server-date choice. New jobs capture the imported defaults.

  If server dates are enabled, extra full-file verification and temporary-copy costs apply, even without a server date. A link-capable filesystem and Linux /proc/self/fd are required, with no move fallback. Native Windows publication is unverified.

  Choose a UTF-8 Sail preferences JSON file, at most 64 KiB. Preview does not apply changes or contact download servers. Any change to the file or saved preferences requires a new preview.

- Export preferences
- Preview preferences file
- Apply reviewed preferences

### Screen: Categories


### Screen: Settings

- Default download folder
- Browse...
- Speed limit, KB/s
- Maximum direct-file connections, 1 to 32
  Applies to the next direct-file transfer. A server must support validated byte ranges; actual connections can be lower. Video-tool connections are controlled by that tool.

  0 means unlimited. Each queue controls simultaneous files. The speed limit is shared by all active transfers. Server support is required for resume and multiple connections.

- Download the video and audio tools automatically when they are missing
  Turn this off if you prefer to download them yourself. The Download tools button in the banner and the External tools tab still work.


**Server connection rules**

  One rule per line: server name, space, connections. Use *.example.com for subdomains only. Applies to new direct-file transfers; redirects keep the original transfer limit.


**Window presentation**

- Open progress windows when starting downloads
- Show a window when each download finishes
  These settings affect windows only. Transfers and schedules are unchanged. Turn completion windows off for batches to avoid many popups.

- Show notifications (download complete, playlist finished)
- Show the review dialog for downloads captured from the browser
  Turn this off to start browser downloads at once with the suggested name and folder. If the name or folder is already taken, the dialog still opens. This choice is saved as soon as you change it.

- When a batch contains a link that is already in the list Ask me (refuse and let me edit)Skip the repeated linkAdd it with a new file name
  Existing entries and existing files are never changed or overwritten. A link repeated inside the same batch is handled the same way: the first one is kept. Imported plans always ask. This choice is saved as soon as you change it.

  Default stages the standard values. Apply saves this tab. Cancel restores saved values. Downloads and existing files are not reset.

- Apply
- Default
- Cancel
- Open default folder

**Video options**

- Cut sponsor segments from videos (SponsorBlock)
  Off by default. Needs ffmpeg and contacts the public SponsorBlock service with a short hash of the video ID. Sponsor, self-promotion and reminder segments are cut from the saved file, and the original is not kept.


**Server sign-in methods**

- Allow Digest sign-in for saved logins
  Off by default. Only when a server offers Digest and not Basic, Sail answers once with a digest of the saved login, for that exact site only. The password itself is not sent.


**Power options**

- Keep the computer awake while downloading
- Wake the computer for scheduled downloads
  Off by default. Windows only. Sail does not change your power plan and does not shut down or sleep the computer unless you choose that under When done. Waking from sleep also needs Windows to allow wake timers.


**File conversion**

- Allow converting finished files with FFmpeg
  Off by default. Converting writes a new file next to the original and never changes or removes the original. FFmpeg must be installed with the video tools.


**Hugging Face repositories**

- Allow browsing public Hugging Face repositories
  Off by default. Sail contacts only huggingface.co, lists the files of a public model or dataset and adds the ones you pick as normal downloads, checked against their SHA-256 when they finish. No account or token is used.

- Model or dataset (owner/name or link)
- List files
- Add selected files

**After-download scan**

- Run a scanner program on each file after it finishes
- Scanner program (full path)
- Arguments ({file} is replaced with the downloaded file)
  Off by default. Sail runs only the program you choose, without a shell, and only on files it downloaded. A non-zero exit code is shown as a warning. The file is never deleted or moved.

- Save scan settings

### Screen: External tools


**Installed versions**

  Unselected groups keep bundled tools. Mixed versions are not a compatibility guarantee. Switching is refused while video work is in use.

  Default stages the latest stable provider releases. Apply downloads, verifies and switches all choices together. Cancel restores the saved profile.

  Downloaded packages are checked against provider digests and local receipts. This is not a signature or protection from another program running as you.

- Check for updates
- Default
- Check tools again
- Restore bundled tools
- Apply
- Cancel

### Screen: Browser connection


**Connect this browser**

  Load the supplied Browser-Extension folder in Chrome, Edge or Brave with your consent. Automatic installation and Firefox release signing are not supplied.

- Open extension files
- Copy private connection link
  Paste the link into the Sail extension, enable capture and save. Sail keeps the link between restarts, so reconnect only when the status below says the link is out of date. Never share the connection link.

- More details
  Direct file links can be reviewed in Sail before a browser download starts. Other downloads use a browser fallback which may show the browser Save As dialog first. JavaScript, blob and signed-in Drive downloads are not guaranteed. Check Transfer outcome in the extension.

  Sail does not disable other download managers. To fetch a protected link, it receives your sign-in cookies for that site from the extension, keeps them in memory only and sends them only to that site. Cancel download cancels the pending browser fallback too. Return to browser resumes it. Closing the review leaves it waiting.


**Add the extension step by step**

  Open your browser's extensions page by typing its address in the address bar:

  Chrome, Brave, Edge, Opera, Vivaldi and Yandex Browser all use the same steps below. Chrome and Brave have been checked. Edge, Opera, Vivaldi and Yandex Browser use the same Chromium steps but have not been tested.

  The Sail Download Bridge asks for permission to read cookies. It uses this only to pass your browser's sign-in for a download to Sail, so protected links (for example Google Drive) can be fetched. The cookies stay in memory, are sent only to the site of that download, and are never saved or logged.

  If your browser shows a Save As window for every download, turn off Ask where to save each file in the browser's download settings. While Sail is connected, the extension cancels the browser's own download at once, but a browser can still show its Save As window for a moment.

  Open the extensions page in your browser, then turn on Developer mode at the top right.

  Select Load unpacked, then choose the Browser-Extension folder next to Sail.exe. Keep that folder in a permanent place.

  Sail Download Bridge now appears in the list. Use the puzzle-piece icon in the browser toolbar to pin it.

  Select Copy private connection link above. Then click the Sail extension icon and paste the link into the first box.

  Tick Send new browser downloads to Sail, then save the connection. Sail keeps the link between restarts.

  Press Apply after every change in the extension. Ticking an option does nothing until you press Apply at the bottom of the popup.

  The screenshots come from Chrome on another system, and Edge or Brave look slightly different. Loading an unpacked extension is a manual step until Sail is available in a browser store. This guide has not been tested on Windows yet.


### Screen: About

  Made for people, not for a monopoly.


**Updates**

- Check for updates when Sail starts
  Sail asks GitHub for the release list each time it starts. Nothing is sent about you or your downloads. Nothing is downloaded or installed unless you choose it.

- Check for updates
- Download and install
- Cancel
- Install and restart
- Open folder

**Support Sail**

  Sail is free for everyone. If it helps you, you can support its development.

- Donate
  Icons: Lucide (ISC license)


### Screen: Help


### Screen: Developer Log

  Having a problem? Copy the log and send it to us.

  Review the log before you share it. It can still contain file names, folder names and your Windows user name. Send it privately, not in a public channel.

  Sail records what it does in one log file, including browser requests, windows, downloads and video tools. Private links, tokens, passwords and the user name in folder paths are hidden. File names, folder names and site names are not. After a problem, choose Copy log.

- Copy log
- Open log folder
- Show log
- Refresh log

## Dialogs

### Dialog: updateDialog

- A new version of Sail is available
- Release notes are shown as published, in English.
- Download and install
- Install and restart
- Wait for downloads to finish, then update
- Cancel

### Dialog: removeDialog

- Remove downloads
- Choose what to remove. Removing only the list entries keeps every file on disk.
- Remove entries only
- Remove entries and delete files
- Cancel

### Dialog: authRetryDialog

- Retry with a saved login
- Choose the login to use. It is sent only to this exact site. Nothing is sent until you press Retry. This retries the same download; it does not add a new one.
- This restarts the download from the beginning in a single stream. Data already downloaded stays on disk, unused, and Sail does not remove it.
- If the queue is paused or stopped, the retried download waits there until the queue runs.
- Retry
- Cancel

### Dialog: reviewDialog

- Review download
- Compact review (fewer options)
- Start / next available runs after any active transfer. Add to queue holds the waiting queue until you start it.
- Continue from the earlier file
- Category
- Filename
- Find an unused filename
- Move existing file aside
- Stages a numbered filename when this destination is taken. Existing files and entries are unchanged. Review and accept the download separately.
- Move existing file aside renames the file already in that folder, only after you confirm the two names. It is not deleted or overwritten.
- Description
- Queue
- Destination folder, independent for this download
- Browse...
- Schedule in this computer's local time
- Sail must remain open. After a restart, scheduled jobs retain their time and run when Sail is open and the time has arrived. Start / next available runs after any active transfer. Add to queue holds the waiting queue until you start it. Cancel download also cancels an existing browser fallback. Return to browser resumes it. Keep pending closes this review without starting or canceling anything.
- ZIP contents preview
- Preview contacts the download server with your download headers and makes several requests. One-use links may stop working. It lists archive metadata only, without extracting files or checking safety. ZIP64, multi-disk, and unsupported range servers are refused.
- Too many entries or too-long filenames can exceed the preview metadata limit. This does not change the download.
- Load ZIP preview
- Cancel preview
- Start / next available
- Add to queue
- Schedule
- Cancel download
- Return to browser
- Keep pending

