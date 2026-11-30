# Sail user guide

For Sail 0.8.1 Beta build 2, Windows 10 and 11, 64-bit.

> **Beta, tested on Linux only.** Sail has not been run on Windows by its author yet. This guide follows what the program does. Please report anything that behaves differently (see the end).

## 1. What Sail is

Sail is a free download manager for Windows. It splits a file into several connections, resumes after a pause or a lost connection, takes over downloads from your browser, and saves video and audio from many sites. It has no ads, no account and no activation. It is portable: there is no installer.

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
- If the download fails, check your internet connection and try again. A message tells you the reason. Copy the log from **Developer** if you need help.

## 4. Adding downloads

- **From the browser.** With the Sail extension connected, a download link you click opens in Sail's review window. See `INSTALL-AND-CONNECT.md` for connecting the extension.
- **New download.** Paste a link. Sail shows the file name, size when known, and the destination.
- **Drop links** onto the Downloads page.
- **Batch links.** Paste many links, one per line, or a numbered range such as `file[01:20].zip`. Review the list before adding.

The **review window** lets you choose the folder, the queue and the category, then **Start now**, **Add to queue** or **Schedule**. The folder list remembers your last 10 folders (**Recent folders**). Nothing downloads before you confirm.

## 5. Video and audio

1. Open **Video & audio** and paste a link. Sail reads it and lists the quality choices.
2. Choose a quality (or audio only) and a folder, then start the download.

**Playlists.** Paste a playlist link in the **Playlist** section. Tick the videos you want. Choose one quality for all, audio only (MP3) for all, or a quality for each video. Choose the folder, whether to use a folder named after the playlist, and whether to number the files. Then **Start download** or **Add to queue**. Videos are read one at a time with a progress line and a **Stop** button. A video that cannot be added is listed with the reason.

When the whole playlist has finished, Sail shows **one** window and **one** notification: how many videos finished, and which failed and why. It no longer opens a window for every video.

For audio-only playlist items the file size is an estimate (shown with `~`) until the real size is known.

## 6. The downloads list and the right-click menu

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

## 7. Queues, categories and settings

- **Queues.** Create queues with their own folder and number of simultaneous files. Start a queue, hold it after the active files, or stop the active files. Move downloads between queues from the row menu.
- **Categories** sort finished files into folders by file type.
- **Settings** has a side list of sections: Settings (language, default folder, speed limit, connections, notifications), Theme, Customize toolbar, Download list appearance, Temporary storage, Categories, Direct-file proxy, Download byte quota and Manual download user agent. Changes on those sections apply after you select **Apply**.
- **Notifications.** In **Settings**, turn off "Show notifications" to stop the download-complete and playlist-finished notifications.

![The Settings side list](images/guide-settings-nav.png)

The program is available in ten languages: Arabic (right-to-left), English, Spanish, Latin American Spanish, French, Hindi, Latin, Portuguese, Russian and Simplified Chinese. Choose it in **Settings**.

## 8. Updates

Open **About**, then **Check for updates**. Sail asks the Sail releases page on GitHub and tells you plainly one of these:

- you are up to date;
- a newer version is available (you can download it, and Sail checks the file against its published SHA-256);
- a newer version is published but its package is not ready or cannot be verified yet, so try later;
- no release has been published yet;
- GitHub could not be reached, is limiting checks right now, or its release list could not be read.

Sail does not replace itself. To use a newer version, extract it to a new folder and run it there. To keep your settings, copy your `SailData` folder next to the new `Sail.exe` (not yet verified on Windows).

## 9. Remove Sail

Exit Sail from the tray icon (right-click, **Exit Sail and pause downloads**) and delete the folder. Downloaded files stay where they are. Sail does not change the registry.

## 10. Report a problem

Open an issue on the repository. Include a screenshot, your Windows version (10 or 11), what you were doing just before, and the log from **Developer**, **Copy log** (private links, tokens and passwords are hidden). Do not post personal files or links that contain passwords.
