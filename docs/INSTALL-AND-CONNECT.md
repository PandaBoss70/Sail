# Sail: install it and connect your browser

For Sail 0.9.0 Beta, Windows 10 and 11, 64-bit. Mac users: see section 8. This guide is in English.

> **Beta, tested on Windows, still waiting for feedback.** Expect some rough edges and please report them (see the end).

## 1. Get Sail

1. Open the **Releases** page of the Sail repository and open the newest release.
2. Scroll to **Assets** and click the file ending in `-Portable.zip`.
3. Optional: `SHA256SUMS.txt` in the same release lists the expected SHA-256 of the ZIP. The Windows command `certutil -hashfile <file> SHA256` prints the value of your file so you can compare. For the Mac, use the `.sha256` file attached to the release next to the DMG; on a Mac, `shasum -a 256 <file>` prints the value of your file.

## 2. Install (there is no installer)

Sail is portable. Installing means extracting it.

1. Extract the ZIP to a new folder, for example `D:\Sail`. Do not use Program Files.
2. Keep everything that came in the ZIP together: `Sail.exe`, the `Browser-Extension` folder and the other files. The ZIP does not contain the video tools.
3. Run `Sail.exe`.
4. Windows SmartScreen may show "Windows protected your PC". It judges how widely a file has been downloaded, and a new app has no history yet. Select **More info**, then **Run anyway**. If Smart App Control is on in Windows, it can block unsigned apps with no "Run anyway" button.
5. If a message about WebView2 appears, it is a Microsoft component that most Windows 10 and 11 systems already have. Send us a screenshot of the message.
6. The first time, Sail shows a message that it needs its video tools (yt-dlp, Deno and FFmpeg). Select **Download tools**. Sail downloads them from their official release pages, checks them against the published checksums and keeps them in `SailData`. This needs an internet connection. Later, Sail checks them each time it starts and offers updates. The **External tools** page shows the versions.
7. In **Settings**, choose your download folder if you want a different one.

Your data lives in the `SailData` folder next to `Sail.exe`. Sail does not change the registry or startup entries.

## 3. Connect your browser (Chrome, Brave, Edge and other Chromium browsers)

The extension sends your browser downloads to Sail. It is loaded by hand once, because it is not in a browser store yet.

**Step 1. Open the extensions page.** Type its address in the browser's address bar:

| Browser | Address |
|---|---|
| Chrome | `chrome://extensions` |
| Brave | `brave://extensions` |
| Edge | `edge://extensions` |
| Opera | `opera://extensions` |
| Vivaldi | `vivaldi://extensions` |
| Yandex Browser | `browser://extensions` |

Sail's own guide says Chrome and Brave were checked, and that the others use the same Chromium steps but were not tested.

**Step 2. Turn on Developer mode** (top right of the extensions page).

![Developer mode switch](images/step-devmode.png)

**Step 3. Load the extension.** Select **Load unpacked** and choose the `Browser-Extension` folder next to `Sail.exe`. Keep that folder where it is. If you move or delete it, the extension stops working.

**Step 4. Pin it.** **Sail Download Bridge** now appears in the list. Use the puzzle-piece icon in the browser toolbar to pin it. (The picture is from an older version, so the version number differs.)

![Sail Download Bridge in the extensions list](images/step-loaded.png)

**Step 5. Copy the connection link.** In Sail, open the **Browser connection** tab and select **Copy private connection link**. Never share this link with anyone.

**Step 6. Paste it into the extension.** Click the Sail icon in the browser toolbar and paste the link into the first box. Tick **Send new browser downloads to Sail**.

![The Sail extension popup with the link pasted](images/step-popup.png)

**Step 7. Press Apply.** Ticking an option does nothing until you press **Apply** at the bottom of the popup. (The link in the pictures is an example.)

![Apply button at the bottom of the popup](images/step-apply.png)

**Step 8. Check.** In Sail, the **Browser connection** tab shows **Extension status**. After the extension has contacted Sail it reads "Connected. Last request received at ...". Until then it reads "Not connected yet".

Sail keeps the link between restarts. You only need to copy and paste it again if the status says the extension is using an old connection link.

## 4. Using it

- Click a download link in the browser. If Sail is running and connected, the extension hands it to Sail and cancels the browser's own copy. Sail opens a review window where you choose where to save it and press **Start now** or **Schedule**. Nothing is downloaded by Sail before you confirm.
- If Sail is closed or not connected, the browser downloads the file normally.
- A link that needs your sign-in (for example a private download): the extension gives Sail your browser's cookies for that site, Sail asks the site with them and downloads the file itself, following redirects. This works for links sent to Sail for review and for downloads the extension captured. It was tested with local test servers on Linux, not with a real signed-in site on Windows.
- If the website still refuses Sail's request (HTTP 401, 403, 404 or 410), Sail hands the file back to the browser automatically.
- Removing downloads (**Remove entry**, **Remove selected entries**, **Clear list**) asks you to choose: remove only the list entries, which keeps every file, or remove the entries and delete files. Deleting asks you to confirm. Sail deletes only the finished file it saved for that download (and only if the file is still the same size) and its own partial and temporary files, and only in the download's own folders. A file that was already there, a file that changed, files Sail kept for review, folders and links are never deleted. Deleted files go straight away and Sail cannot restore them. Running, queued and waiting downloads must be paused or cancelled first. This is in build 6, tested on Linux only.
- **Return to browser** in Sail sends a waiting download back to the browser by hand.
- If your browser shows a Save As window for every download, turn off "Ask where to save each file" in the browser's download settings. A Save As window can still appear for a moment.
- The extension asks to read cookies. It uses them only to pass your browser's sign-in for a download to Sail. Sail keeps them in memory only (they are gone when Sail closes, and at the latest after 24 hours), sends them only to the exact site of that download and not to any other site the link redirects to, and never saves or logs them. Cookies marked SameSite=Strict are left out unless the link was on the same site.
- Turn off the browser extension of any other download manager. Two extensions competing for the same download make both unreliable.

## 5. If something does not work

| What you see | What to do |
|---|---|
| Status says "Not connected yet" | Check that Sail is running, then repeat steps 5 to 7. |
| Status says the extension uses an old link | Copy the private connection link again and paste it into the extension, then press Apply. |
| The extension disappeared or shows an error | The `Browser-Extension` folder was moved or deleted. Put it back, or load it again (step 3). |
| Downloads still open in the browser | Make sure **Send new browser downloads to Sail** is ticked and you pressed **Apply**, and that the site is not on the extension's exclusion list. |
| You installed a newer Sail build | Replace the contents of your `Browser-Extension` folder with the new one, then press the reload icon on the extension card in the extensions page. |
| A download fails in Sail | Open the **Developer Log** page in Sail and choose **Copy log** (private links, tokens, passwords and your user name in folder paths are hidden; file, folder and site names are not, so review it before sharing and send it privately). |

## 6. Update and remove

- The easy way: **About**, **Check for updates**, then **Download and install**. Sail restarts into the new version and keeps your `SailData` folder and downloads. After the update, reload the extension on your browser's extensions page (or restart the browser), because the update replaces the `Browser-Extension` folder.
- By hand: to use a newer build, extract it to a new folder and run it there. To keep your settings, copy your `SailData` folder next to the new `Sail.exe` (this has not been tested).
- To remove Sail, exit it from the tray icon (right-click, **Exit Sail**), delete the folder, and remove the extension from the extensions page. Downloaded files stay where they are.

## 7. Report a problem

Open an issue on the repository. Include a screenshot, your Windows version (10 or 11) or macOS version, what you were doing just before, and the log from **Developer Log**, **Copy log**. Do not post personal files or links that contain passwords.

## 8. Sail on a Mac (Beta)

For macOS 13 Ventura or newer, Apple Silicon and Intel. The file is `Sail-<version>-beta.<build>-mac.dmg` attached to the same release as the Windows ZIP, together with its `.sha256` file.

**Install and first start**

1. Open the DMG and drag Sail onto Applications.
2. Open Sail from Applications.
3. macOS will say it cannot verify the developer. Open **System Settings**, then **Privacy & Security**, scroll down, select **Open Anyway** and confirm. This is needed because Sail is not yet signed with a paid Apple certificate. On macOS 15 and later, Control-click then **Open** no longer skips this.

**What works on a Mac.** Direct downloads, queues, schedules, categories, batch links, checksums, the browser extension and the menu-bar icon. Also the **Torrents** tab: add magnet links and .torrent files, choose files, see peers, edit trackers, set speed limits, use a queue and a watch folder, and get notifications, with the **Torrents & Streaming** settings page. Files already in the folder are checked piece by piece before seeding; a file that differs stops the torrent and is never changed.

- **Watch now** and **Stream only** play in mpv. On macOS 15 or newer Sail downloads the official mpv build. On macOS 13 and 14 it uses mpv installed with Homebrew; without it the buttons say `Needs macOS 15 or newer, or mpv installed with Homebrew`.
- **Online subtitles** work with your own keys. They are stored encrypted, with a key in the macOS Keychain. macOS may ask once to allow access.
- **Magnet links and .torrent files** open in Sail when the switch in Settings is on. macOS may ask you to confirm.

**What is not in the Mac Beta yet:** video and audio downloads, saved logins, clipboard watch, completion sounds, start at login, and in-app **Download and install**. **Check for updates** opens the release page.

**Connect your browser.** The steps in section 3 are the same, except for the extension folder:

1. In Sail, open **Browser connection** and select **Show extension folder**. Sail copies the extension to `~/Library/Application Support/Sail/Browser-Extension` and opens it.
2. On your browser's extensions page, turn on Developer mode, select **Load unpacked** and choose that folder.
3. Copy the private connection link in Sail, paste it into the extension and press **Apply** (steps 5 to 8 above).

**Your data** is in `~/Library/Application Support/Sail`.

**Remove Sail.** Quit Sail from the menu-bar icon, then drag Sail from Applications to the Bin. You can delete the data folder too, and remove the extension from the extensions page. Downloaded files stay where they are.

