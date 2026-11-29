# Changelog

Version numbers only.

## 0.8.0 Beta build 5
- Links sent to Sail for review (the "Send link to Sail" option and link clicks): when the site refuses Sail (HTTP 401, 403, 404 or 410), for example a private download that needs your sign-in, the download is now handed back to the browser automatically. Before, it only showed a failed download.
- The Sail log now records each browser handoff step (host and path only, no cookies or query text): what Sail asked, what the site answered, whether it asked again from the original address, and why a download was or was not handed back.

## 0.8.0 Beta build 4
- Browser extension: the popup no longer says "this guest copy needs an invitation first" after saving the connection. It now confirms the connection.
- Removed the last unused guest and activation texts from all 10 languages.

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
