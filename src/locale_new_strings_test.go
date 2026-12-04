package main

import (
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

// Strings added with the retry and video checks must be translated in every locale, in both locale sets, not fall back to
// the English key.
func TestNewStringsAreTranslatedInEveryLocale(t *testing.T) {
	keys := []string{
		"Choose a saved login",
		"This download cannot take a saved login",
		"The downloaded video could not be played back to check it. The file was kept where it is and was not changed.",
		"The downloaded stream could not be played back, so it was not saved.",
		"The stream tool is not installed. Install N_m3u8DL-RE in External tools first.",
		"Destination already exists. The finished download was kept at %s",
		"Could not publish without overwriting. The finished download was kept at %s and existing files were not changed: %w",
		"A file at the destination does not match the finished download. Both were kept: %w",
		"The finished file changed after it was checked. Nothing was published.",
		"The proxy refused the login. Check the login saved for this proxy",
		"SOCKS5 proxy refused the login",
		"SOCKS5 proxy did not accept a username and password",
		"The proxy login is not valid",
		"The saved proxy login belongs to a different proxy",
		"The saved proxy login was not found",
		"The saved proxy login is damaged",
		"Proxy logins are not available yet",
		"Too many saved proxy logins",
		"A saved login for this proxy and user already exists. Delete it first",
		"A login for the separate HTTPS proxy needs that proxy address",
		"A proxy login is sent without encryption to an http or SOCKS5 proxy. It is allowed only for a proxy on this computer or on a private network",
		"Enter the proxy as http://, socks5:// or socks5h:// with a host name and port, without login details",
	}
	for _, dir := range []string{"locales", "extension/locales"} {
		for _, loc := range []string{"ar", "es", "es-419", "fr", "hi", "la", "pt", "ru", "zh-CN", "de"} {
			raw, e := os.ReadFile(filepath.Join(dir, loc+".json"))
			if e != nil {
				t.Fatal(e)
			}
			m := map[string]string{}
			if json.Unmarshal(raw, &m) != nil {
				t.Fatal("bad json", dir, loc)
			}
			for _, k := range keys {
				if v, ok := m[k]; !ok || v == "" || v == k {
					t.Errorf("%s/%s: %q not translated", dir, loc, k)
				}
			}
		}
	}
}

// An inner error wrapped with %w is translated when the wrapper matches, and unknown inner text stays as it is.
func TestNestedErrorTextIsTranslated(t *testing.T) {
	node, e := exec.LookPath("node")
	if e != nil {
		t.Skip("needs node")
	}
	cwd, _ := os.Getwd()
	if out, e := exec.Command(node, "testdata/nested_error_test.js", cwd).CombinedOutput(); e != nil {
		t.Fatal(string(out))
	}
}

// Every key in the list has been translated in every non-English locale, in both locale sets.
func TestTranslatedKeyListStaysTranslated(t *testing.T) {
	raw, e := os.ReadFile("testdata/translated_keys.json")
	if e != nil {
		t.Fatal(e)
	}
	var keys []string
	if json.Unmarshal(raw, &keys) != nil || len(keys) < 70 {
		t.Fatal("key list missing or too short")
	}
	for _, dir := range []string{"locales", "extension/locales"} {
		for _, loc := range []string{"ar", "es", "es-419", "fr", "hi", "la", "pt", "ru", "zh-CN", "de"} {
			b, _ := os.ReadFile(filepath.Join(dir, loc+".json"))
			m := map[string]string{}
			if json.Unmarshal(b, &m) != nil {
				t.Fatal("bad json", dir, loc)
			}
			for _, k := range keys {
				if v := m[k]; v == "" || v == k {
					t.Errorf("%s/%s: %q not translated", dir, loc, k)
				}
			}
		}
	}
}

// Address exceptions with a folder ("name/path") parse strictly and match by folder boundary on every address the extension
// checks; a path entry never excludes a bare host and a plain list behaves as before.
func TestAddressExceptionFolderEntries(t *testing.T) {
	node, e := exec.LookPath("node")
	if e != nil {
		t.Skip("needs node")
	}
	cwd, _ := os.Getwd()
	if out, e := exec.Command(node, "testdata/host_path_test.js", cwd).CombinedOutput(); e != nil {
		t.Fatal(string(out))
	}
}

// Strings the macOS build shows for features that are not ported yet, and the release-page button, are translated in
// every locale in both locale sets, and each one is still used by the UI.
func TestMacStringsAreTranslatedInEveryLocale(t *testing.T) {
	keys := map[string]string{
		"Not available on macOS yet.":                                       "app.js",
		"Video and audio downloads are coming to macOS in a later version.": "app.js",
		"Show extension folder":                                             "app.js",
		"Select Load unpacked, then choose the Browser-Extension folder (Show extension folder). Keep that folder in a permanent place.": "app.js",
		"Open release page": "ui.html",
		// The mpv row on the macOS External tools page.
		"Download mpv": "tools_ui.js",
		"Update mpv":   "tools_ui.js",
		"Downloading and checking mpv. Keep Sail open.": "tools_ui.js",
		"mpv is ready.":           "tools_ui.js",
		"Installed with Homebrew": "tools_ui.js",
		"Not installed":           "tool_manager.go",
		"Needs macOS 15 or newer, or mpv installed with Homebrew":             "mpv_darwin.go",
		"The mpv app did not pass its code signature check and was discarded": "mpv_darwin.go",
		// Torrents & Streaming, Watch now and torrent folders on macOS.
		"Open magnet links and .torrent files with Sail": "app.js",
		"macOS then opens these links in Sail, also when Sail is already running. This changes only your macOS user account. Turning it off gives them back to the app that had them before. macOS may ask you to confirm the change.": "app.js",
		"Another app opens magnet links or .torrent files now. Turn this on to open them with Sail.":                                                                                                                                   "app.js",
		"Starting the player. The first time, mpv is downloaded, so this can take a moment.":                                                                                                                                           "torrents_ui.js",
		"That folder already has a file with the same name as a file in this torrent. Sail does not replace files, so choose another folder.":                                                                                          "torrent_place.go",
		"Files already in that folder have the names of files in this torrent, but their contents are different. Sail did not change them. Choose another folder.":                                                                     "torrent_place.go",
		"Sail is checking the files that are already in the folder. Try again when the check is done.":                                                                                                                                 "torrent_place.go",
		"The torrent changed while its files were being checked, so nothing was moved. Try again.":                                                                                                                                     "torrent_place.go",
	}
	for k, file := range keys {
		b, e := os.ReadFile(file)
		if e != nil {
			t.Fatal(e)
		}
		if !strings.Contains(string(b), k) {
			t.Errorf("%s no longer uses %q", file, k)
		}
	}
	for _, dir := range []string{"locales", "extension/locales"} {
		for _, loc := range []string{"en", "ar", "es", "es-419", "fr", "hi", "la", "pt", "ru", "zh-CN", "de"} {
			raw, e := os.ReadFile(filepath.Join(dir, loc+".json"))
			if e != nil {
				t.Fatal(e)
			}
			m := map[string]string{}
			if json.Unmarshal(raw, &m) != nil {
				t.Fatal("bad json", dir, loc)
			}
			for k := range keys {
				v, ok := m[k]
				if loc == "en" {
					if v != k {
						t.Errorf("%s/en: %q must map to itself", dir, k)
					}
				} else if !ok || v == "" || v == k {
					t.Errorf("%s/%s: %q not translated", dir, loc, k)
				}
				if loc != "en" && strings.Contains(k, "macOS") && !strings.Contains(v, "macOS") {
					t.Errorf("%s/%s: %q must keep the name macOS", dir, loc, k)
				}
			}
		}
	}
}
