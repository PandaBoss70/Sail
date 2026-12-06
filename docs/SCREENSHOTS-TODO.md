# Screenshot to-do list

Every screen, window, dialog and state of Sail 0.10.0 Beta build 2 that a person can reach, so each one can be captured once. HAVE means a picture is already in `docs/screenshots` or `docs/images`. MISSING means none exists yet.

How this list was made: from the UI code on `main` (`src/ui.html`, `src/torrents_ui.js`, `src/tray_windows.go`), the release screenshots note, and the docs for the parts that are new in 0.10.0 (Download rules, the Setup wizard, the Sail Player). The source on `main` is still the 0.9.0 build 1 code, so the three 0.10.0 parts could not be read from code and follow the docs.

Existing pictures were made from 0.9.0 and 0.10.0 build 1 renders; re-shoot any that must show build 2 (the Settings side list now has one more entry, Download rules).


## Main Window And Side Bar

1. **Main window shell**. Left bar with Downloads, Queues, New download, Video & audio, Torrents, Batch links, Settings, External tools, Browser connection, About, Help, Developer Log; top bar and tools banner. Reach it: Start Sail. Status: MISSING.
2. **Downloads page**. Transfers table, queue buttons, drop-links banner, search and filters, compact view. Reach it: Side bar, Downloads. Status: HAVE (downloads.png).
3. **Downloads page, empty**. Same page with no downloads. Reach it: Fresh SailData. Status: MISSING.
4. **Tools banner**. Message at the top: Sail needs tools, Download tools, Not now; progress bar while installing. Reach it: Start with no tools installed. Status: HAVE (images/guide-tools-banner.png).
5. **Download row right-click menu**. Review, Open file, Pause, Redownload, Properties, More, Remove and the rest. Reach it: Right-click a download row. Status: HAVE (images/guide-row-menu.png).
6. **Download properties card**. Large detail card for one download. Reach it: Row menu, Properties. Status: MISSING.
7. **Queues page**. Create a queue, queue tabs, Start/Hold/Stop, speed limit, schedule, jobs. Reach it: Side bar, Queues. Status: HAVE (queues.png).
8. **Queue repeating schedule**. The folded recurring-schedule section of a queue. Reach it: Queues, open the repeating schedule. Status: MISSING.
9. **New download page**. Direct link box, file name, saved login, Review download. Reach it: Side bar, New download. Status: HAVE (new.png).
10. **Video & audio page**. Watch page address, Show formats, section times, manifest variants. Reach it: Side bar, Video & audio. Status: HAVE (media.png).
11. **Video formats list**. Quality rows per resolution with size, Advanced formats. Reach it: Video & audio, paste a link, Show formats. Status: MISSING.
12. **Playlist section**. Load playlist, video ticks, quality choice, folder, Start download. Reach it: Video & audio, Playlist. Status: MISSING.
13. **Batch links page**. Link box, Preview links, patterned batch, text import, site scan. Reach it: Side bar, Batch links. Status: HAVE (batch.png).
14. **Batch preview list**. Reviewed candidate links before adding to a held queue. Reach it: Batch links, paste links, Preview links. Status: MISSING.

## Dialogs And Windows Over The Main Window

15. **Review download dialog**. Folder, queue, category, file name, Start now, Add to queue, Schedule, rule applied note (0.10.0 build 2). Reach it: Click a link with the extension, or New download, Review download. Status: MISSING.
16. **Review dialog, same file name**. Rename, Overwrite or Cancel. Reach it: Review a download whose file already exists. Status: MISSING.
17. **Review dialog, Schedule**. The schedule time fields. Reach it: Review dialog, Schedule. Status: MISSING.
18. **Review dialog, ZIP preview**. ZIP contents preview panel. Reach it: Review dialog, Load ZIP preview. Status: MISSING.
19. **Remove downloads dialog**. Remove entries only, or entries and delete files. Reach it: Select rows, Remove. Status: MISSING.
20. **Retry with a saved login dialog**. Pick a login and retry. Reach it: Failed download needing sign-in, Retry with login. Status: MISSING.
21. **Progress window**. Small separate progress window for one download. Reach it: Row menu, More, Separate progress window. Status: MISSING.
22. **Completion window**. Small window shown when a download finishes. Reach it: Finish a download with completion windows on. Status: MISSING.
23. **Update available dialog**. Version, size, release notes, Download and install, Cancel. Reach it: Start Sail with a newer release published, or About, Check for updates. Status: MISSING.
24. **Update progress and wait-for-downloads choice**. Progress bar, and the pause-now or wait choice. Reach it: Update dialog, Download and install, with downloads running. Status: MISSING.

## Torrents

25. **Torrents page, General tab**. Magnet box, drop zone, filters, torrent table, General details. Reach it: Side bar, Torrents. Status: HAVE (torrents.png).
26. **Torrents, Files tab**. File list of the selected torrent. Reach it: Select a torrent, Files. Status: MISSING.
27. **Torrents, Peers tab**. Peers with country flags. Reach it: Select a torrent, Peers. Status: MISSING.
28. **Torrents, Trackers tab**. Tracker list. Reach it: Select a torrent, Trackers. Status: MISSING.
29. **Torrents, Speed tab**. Speed graph. Reach it: Select a torrent, Speed. Status: MISSING.
30. **Torrent right-click menu**. Force stop, Remove, Set location and the rest. Reach it: Right-click a torrent. Status: MISSING.
31. **Add torrent window**. File tree, save folder, recent folders, start mode, Download, Watch now, Stream only. Reach it: Paste a magnet, Add torrent. Status: HAVE (torrent-add.png, cropped above the buttons).
32. **Edit trackers dialog**. Tracker states, paste box, Save. Reach it: Torrent menu, Edit trackers. Status: HAVE (torrent-trackers.png).
33. **Set location dialog**. Choose a new folder for a torrent. Reach it: Torrent menu, Set location. Status: MISSING.
34. **Streamed-only torrent in the list**. Row tagged Streaming with Keep or Delete. Reach it: Stream only, close the player. Status: MISSING.

## Settings (Side List)

35. **Settings side list**. The section list inside Settings, now including Download rules (0.10.0 build 2). Reach it: Side bar, Settings. Status: HAVE (images/guide-settings-nav.png, one entry short).
36. **Settings, main page**. Default folder, speed limit, connections, windows, notifications, batch duplicates, more details. Reach it: Settings. Status: MISSING.
37. **Settings, Torrents & Streaming**. Torrent and streaming options. Reach it: Settings, Torrents & Streaming. Status: HAVE (torrent-settings.png).
38. **Torrent settings, subtitles**. Languages and service keys. Reach it: Torrents & Streaming, Subtitles. Status: HAVE (torrent-subtitles.png).
39. **Torrent settings, subtitle look**. Live preview, font, colours, outline. Reach it: Torrents & Streaming, Subtitle look. Status: HAVE (subtitle-look.png).
40. **Torrent settings, Metadata keys**. Movie and series info sources and keys. Reach it: Torrents & Streaming, Metadata. Status: MISSING.
41. **Download rules list (0.10.0 build 2)**. Rules with on/off switch, Edit, Delete. Reach it: Settings, Download rules. Status: MISSING.
42. **Download rule add/edit form (0.10.0 build 2)**. Conditions (type, site, size) and actions (folder, queue, time window). Reach it: Download rules, Add rule or Edit. Status: MISSING.
43. **Theme**. Light, dark, system. Reach it: Settings, Theme. Status: MISSING.
44. **Customize toolbar**. Toolbar choices. Reach it: Settings, Customize toolbar. Status: MISSING.
45. **Download list appearance**. Columns and fonts. Reach it: Settings, Download list appearance, or the table header menu. Status: MISSING.
46. **Temporary storage**. Temp folder, server file dates, portable preferences. Reach it: Settings, Temporary storage. Status: MISSING.
47. **Categories**. Category cards and rules. Reach it: Settings, Categories. Status: MISSING.
48. **Direct-file proxy**. Proxy mode and proxy login. Reach it: Settings, Direct-file proxy. Status: MISSING.
49. **Download byte quota**. Quota window and ledger. Reach it: Settings, Download byte quota. Status: MISSING.
50. **Manual download user agent**. User-Agent header. Reach it: Settings, Manual download user agent. Status: MISSING.
51. **Settings, option panels**. Video options, Digest sign-in, Power, File conversion, Hugging Face, After-download scan. Reach it: Settings, More details (each folded panel). Status: MISSING.

## Tools, Browser, About, Help, Log

52. **External tools page**. Installed versions of yt-dlp, Deno, FFmpeg, mpv; Check tools again, Apply. Reach it: Side bar, External tools. Status: MISSING.
53. **Browser connection page**. Copy private connection link, status, step-by-step guide. Reach it: Side bar, Browser connection. Status: HAVE (browser.png).
54. **Browser connection, connected**. Status reads Connected. Reach it: Connect an extension. Status: MISSING.
55. **About page**. Made-by card, Updates card, Support Sail. Reach it: Side bar, About. Status: HAVE (about.png).
56. **Help page**. Built-in help text. Reach it: Side bar, Help. Status: MISSING.
57. **Developer Log page**. Copy log, Open log folder, Show log. Reach it: Side bar, Developer Log. Status: MISSING.

## Extension (Browser)

58. **Extension popup**. Connection link box, send-downloads tick, Apply. Reach it: Click the Sail icon in the browser. Status: HAVE (images/step-popup.png, step-apply.png).
59. **Extension in browser list**. Sail Download Bridge on the extensions page. Reach it: chrome://extensions. Status: HAVE (images/step-loaded.png, step-devmode.png).
60. **Download video button on a page**. Overlay button with its close x options. Reach it: Open a video page. Status: MISSING.
61. **Extension link grabber page**. Scan a page for links. Reach it: Extension, link grabber. Status: MISSING.

## The Sail Player

62. **Wide loading card**. Backdrop, logo, live status line. Reach it: Watch now or Stream only. Status: MISSING.
63. **Player, main playback**. Top bar, seek bar, bottom bar. Reach it: Watch now. Status: HAVE (images/sail-player-0.10.0-all-screens.png, panel).
64. **Player, controls hidden**. Hide button state. Reach it: Press the hide button. Status: HAVE (in the sheet).
65. **Player, subtitles panel**. Embedded and online subtitles, steppers. Reach it: Player, subtitle button. Status: HAVE (player-subtitles.png, player-menu.png).
66. **Player, tracks panel**. Audio tracks, volume, mute. Reach it: Player, T key. Status: HAVE (in the sheet).
67. **Player, speed panel**. Slider and chips. Reach it: Player, speed button. Status: HAVE (in the sheet).
68. **Player, aspect ratio panel**. Auto, Fill, ratios. Reach it: Player, aspect button. Status: HAVE (in the sheet).
69. **Player, More menu**. Screenshot, Always on top, Video info, Stream info, Settings. Reach it: Player, More. Status: HAVE (in the sheet).
70. **Player, next and previous cards**. Hover cards. Reach it: Hover the edge arrows for 2 seconds. Status: HAVE (in the sheet).
71. **Player, error**. Message when a video cannot play. Reach it: Open an unplayable file. Status: MISSING.
72. **Player, waiting for data spinner**. Spinner while a seek waits. Reach it: Seek to an undownloaded part. Status: MISSING.
73. **Player, Video info and Stream info**. Info panels from the More menu. Reach it: More, Video info or Stream and download info. Status: MISSING.

## Setup Wizard (0.10.0)

74. **Setup, Welcome**. First page. Reach it: Run the Setup .exe. Status: MISSING.
75. **Setup, Install folder**. Folder and Browse. Reach it: Setup, next. Status: MISSING.
76. **Setup, Options**. Desktop shortcut, start with Windows, file associations. Reach it: Setup, next. Status: MISSING.
77. **Setup, Installing**. Progress bar. Reach it: Setup, Install. Status: MISSING.
78. **Setup, Finish**. Sail is installed, Start Sail now. Reach it: Setup, end. Status: MISSING.
79. **Setup, close Sail first**. Asks to close a running Sail. Reach it: Run Setup while Sail runs. Status: MISSING.
80. **Uninstall, delete SailData question**. Keep or delete SailData. Reach it: Windows Installed apps, Uninstall. Status: MISSING.

## Windows Pieces

81. **Tray menu**. Restore Sail, Exit Sail and pause downloads. Reach it: Right-click the tray icon. Status: MISSING.
82. **Download complete notification**. Windows toast. Reach it: Finish a download. Status: MISSING.
83. **First-run WebView2 message**. Only if WebView2 is missing. Reach it: Run on a PC without WebView2. Status: MISSING.
84. **Windows SmartScreen warning**. Windows protected your PC. Reach it: First run of the unsigned program. Status: MISSING.

Total: 84 screens, 58 without a screenshot.
