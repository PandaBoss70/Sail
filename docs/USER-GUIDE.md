# Sail user guide

For Sail 0.9.0 Beta build 1, Windows 10 and 11, 64-bit.

> **Beta, tested on Windows, still waiting for feedback.** Please report anything that behaves differently (see the end).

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
- **Settings** has a side list of sections: Settings (language, default folder, speed limit, connections, notifications), Theme, Customize toolbar, Download list appearance, Temporary storage, Categories, Direct-file proxy, Download byte quota and Manual download user agent. Changes on those sections apply after you select **Apply**.
- **Notifications.** In **Settings**, turn off "Show notifications" to stop the download-complete and playlist-finished notifications.

![The Settings side list](images/guide-settings-nav.png)

The program is available in eleven languages: Arabic (right-to-left), English, German, Spanish, Latin American Spanish, French, Hindi, Latin, Portuguese, Russian and Simplified Chinese. Choose it in **Settings**.

### Torrents (test build)
Version 0.9.0 Beta build 1 adds a **Torrents** tab. Paste a magnet link in the box and press **Add torrent**, or drop a .torrent file on the page. The Add torrent window opens by itself, even on top of your browser. Choose the files you want, the folder (Browse or Recent folders), and optionally a category, speed limits or a start time, then press **Download**. Select a torrent to see General, Files, Peers, Trackers and Speed, and right-click it for more actions. Edit trackers lets you paste a whole list. Settings, Torrents has speed limits, the number of active torrents, the incoming port, a watch folder and a switch to hide the tab. Public trackers are off unless you give a list address. Other peers and trackers can see your IP address when you download or share a torrent. A VPN can help, but Sail cannot check that your VPN works. This part has been tested on Linux only, so please tell us what you find on Windows. **Watch now** plays the video while it downloads, and **Stream only (not saved)** plays it without keeping it (nothing is uploaded, and Sail asks to keep or delete when you close the player). Both use mpv. The first time, Sail downloads it for you (about 34 MB, checked against its SHA-256) into the Sail tools folder, together with its GPL license texts. You can also put your own mpv.exe in that folder.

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

Exit Sail from the tray icon (right-click, **Exit Sail and pause downloads**) and delete the folder. Downloaded files stay where they are. Sail does not change the registry.

## 11. Report a problem

Open an issue on the repository. Include a screenshot, your Windows version (10 or 11), what you were doing just before, and the log from **Developer Log**, **Copy log** (private links, tokens, passwords and your user name in folder paths are hidden; file, folder and site names are not, so review it before sharing and send it privately). Do not post personal files or links that contain passwords.
