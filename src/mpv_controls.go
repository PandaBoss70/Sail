package main

import (
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"unicode"
)

// Keyboard controls for the mpv player that Sail starts for Watch now and Stream only. Sail writes these two small
// files into its own data folder at every start of the player, so a change here reaches the player on the next
// launch. mpv's own default keys stay available.
//
// Keys (Stremio-like):
//
//	Space/K pause   F fullscreen   M mute   Up/Down volume   V subtitles on/off   C next subtitle track   T list of subtitle tracks (Up/Down, Enter, Esc)
//	Left/Right skip 10 s (press again to add up: 10, 20, 30 ...)   Shift+Left/Right skip 15 s the same way
//	A next aspect ratio   Shift+A back to the video's own ratio   N next episode   U next online subtitle
//	Ctrl+Up/Down subtitle height   Ctrl+Left/Right subtitle size   Ctrl+B subtitle box (not saved)
//	3/4 brightness down/up   1/2 contrast down/up   7/8 saturation down/up   B picture back to normal
const mpvInputConf = `# Sail player keys. This file is rewritten every time Sail starts the player.
SPACE cycle pause
k cycle pause
f cycle fullscreen
m cycle mute
UP add volume 5
DOWN add volume -5
v cycle sub-visibility
c cycle sub
RIGHT script-message sail-skip 10
LEFT script-message sail-skip -10
SHIFT+RIGHT script-message sail-skip 15
SHIFT+LEFT script-message sail-skip -15
a script-message sail-aspect next
A script-message sail-aspect reset
n script-message sail-next
N script-message sail-next
u script-message sail-sub
t script-message sail-tracks
T script-message sail-tracks
U script-message sail-sub
Ctrl+UP add sub-pos -2
Ctrl+DOWN add sub-pos 2
Ctrl+RIGHT add sub-scale 0.1
Ctrl+LEFT add sub-scale -0.1
Ctrl+b script-message sail-subbox
3 add brightness -4
4 add brightness 4
1 add contrast -4
2 add contrast 4
7 add saturation -4
8 add saturation 4
b script-message sail-picture-reset
`

const mpvLuaScript = `-- Sail player script. Rewritten every time Sail starts the player.
local mp_options = require 'mp.options'
local opts = { next = "", hasnext = "no", sub = "", subk = "0", subnote = "" }
mp_options.read_options(opts, "sail")

-- Skips add up while keys are pressed quickly: Right, Right, Right shows +30 s, then one seek happens.
local acc, timer = 0, nil
mp.register_script_message("sail-skip", function(sec)
  acc = acc + tonumber(sec)
  local sign = acc > 0 and "+" or ""
  mp.osd_message(sign .. tostring(acc) .. " s", 1.5)
  if timer then timer:kill() end
  timer = mp.add_timeout(0.6, function()
    timer = nil
    local d = acc
    acc = 0
    if d ~= 0 then mp.commandv("seek", tostring(d), "relative+exact") end
  end)
end)

-- Aspect ratio: the video's own, then common shapes, then fill the window (crops the edges).
local aspects = {
  { "Original", "-1", 0 },
  { "16:9", "16:9", 0 },
  { "4:3", "4:3", 0 },
  { "21:9", "21:9", 0 },
  { "1:1", "1:1", 0 },
  { "Fill the window", "-1", 1 },
}
local ai = 1
local function apply_aspect()
  local a = aspects[ai]
  mp.set_property("video-aspect-override", a[2])
  mp.set_property_number("panscan", a[3])
  mp.osd_message("Aspect ratio: " .. a[1], 1.5)
end
mp.register_script_message("sail-aspect", function(what)
  if what == "reset" then ai = 1 else ai = (ai % #aspects) + 1 end
  apply_aspect()
end)

-- Subtitles from the web: U asks Sail for the next subtitle it found for this video (Sail uses the keys from Settings).
local subk = tonumber(opts.subk) or 0
local subbusy = false
local function try_sub(k, wrapped)
  mp.command_native_async({ name = "sub-add", url = opts.sub .. "/" .. tostring(k) .. "/sub", flags = "select", title = "Online " .. tostring(k + 1) }, function(ok, res, err)
    subbusy = false
    if ok then
      subk = k + 1
      mp.osd_message("Subtitles: option " .. tostring(k + 1), 2)
    elseif not wrapped and k > 0 then
      subbusy = true
      try_sub(0, true)
    else
      mp.osd_message("No subtitles found. Check the keys in Sail Settings.", 3)
    end
  end)
end
mp.register_script_message("sail-sub", function()
  if opts.sub == "" then
    mp.osd_message("Add a subtitle key in Sail Settings first", 3)
    return
  end
  if subbusy then return end
  subbusy = true
  mp.osd_message("Looking for subtitles...", 10)
  try_sub(subk, false)
end)

-- Subtitle list (T): every subtitle track with its language name, then the online results Sail found. Up/Down move,
-- Enter picks, Esc or T closes. "Off" turns the subtitles off.
local langnames = {
  ara = "Arabic", eng = "English", fre = "French", fra = "French", spa = "Spanish", ger = "German", deu = "German",
  ita = "Italian", por = "Portuguese", rus = "Russian", tur = "Turkish", hin = "Hindi", per = "Persian", fas = "Persian",
  heb = "Hebrew", jpn = "Japanese", kor = "Korean", chi = "Chinese", zho = "Chinese", dut = "Dutch", nld = "Dutch",
  pol = "Polish", swe = "Swedish", nor = "Norwegian", dan = "Danish", fin = "Finnish", gre = "Greek", ell = "Greek",
  cze = "Czech", ces = "Czech", hun = "Hungarian", rum = "Romanian", ron = "Romanian", ukr = "Ukrainian", ind = "Indonesian",
  may = "Malay", msa = "Malay", tha = "Thai", vie = "Vietnamese", bul = "Bulgarian", hrv = "Croatian", srp = "Serbian",
  ar = "Arabic", en = "English", fr = "French", es = "Spanish", de = "German", it = "Italian", pt = "Portuguese",
  ru = "Russian", tr = "Turkish", fa = "Persian", he = "Hebrew", ja = "Japanese", ko = "Korean", zh = "Chinese",
}
local menu_ov, menu_items, menu_sel, menu_open = nil, {}, 1, false
local function ass_escape(s) return (tostring(s):gsub("\\", "/"):gsub("[{}]", "")) end
local function track_label(t)
  local code = t.lang and t.lang:lower() or nil
  if t.external and t.title and t.title:sub(1, 9) == "Online - " then return t.title end
  local s = code and (langnames[code] or t.lang) or "Unknown language"
  if t.title and t.title ~= "" and t.title:lower() ~= s:lower() then s = s .. " - " .. t.title end
  if t.forced then s = s .. " (forced)" end
  s = s .. (t.external and " (file)" or " (in the video)")
  return s
end
local function menu_draw()
  if not menu_ov then menu_ov = mp.create_osd_overlay("ass-events") end
  local first = math.max(1, math.min(menu_sel - 5, #menu_items - 11))
  local last = math.min(#menu_items, first + 11)
  local lines = { "{\\an7\\pos(30,30)\\fs26\\bord2\\shad1}{\\b1}Subtitles{\\b0}  " .. menu_sel .. "/" .. #menu_items .. "  (Up/Down, PgUp/PgDn, Enter to pick, Esc to close)" }
  if first > 1 then lines[#lines + 1] = "{\\an7\\fs20\\bord2}  ... " .. (first - 1) .. " more above" end
  for i = first, last do
    local mark = (i == menu_sel) and "{\\c&H00FFFF&}> " or "{\\c&HFFFFFF&}  "
    lines[#lines + 1] = "{\\an7\\fs24\\bord2}" .. mark .. ass_escape(menu_items[i].label) .. "{\\c&HFFFFFF&}"
  end
  if last < #menu_items then lines[#lines + 1] = "{\\an7\\fs20\\bord2}  ... " .. (#menu_items - last) .. " more below" end
  local out = {}
  for i, l in ipairs(lines) do out[i] = l end
  menu_ov.data = table.concat(out, "\\N")
  menu_ov:update()
end
local function menu_close()
  if not menu_open then return end
  menu_open = false
  for _, n in ipairs({ "sail-menu-pgup", "sail-menu-pgdn", "sail-menu-up", "sail-menu-down", "sail-menu-enter", "sail-menu-esc", "sail-menu-t" }) do mp.remove_key_binding(n) end
  if menu_ov then menu_ov:remove() end
end
local function read_online()
  local dir = mp.utils and nil
  local conf = mp.get_property("input-conf") or ""
  local d = conf:match("^(.*)[/\\][^/\\]*$")
  local res = {}
  if not d then return res end
  local f = io.open(d .. "/sail-subs.txt", "r")
  if not f then return res end
  for line in f:lines() do
    local k, svc, lang, name = line:match("^(%d+)\t([^\t]*)\t([^\t]*)\t(.*)$")
    if k then res[#res + 1] = { k = tonumber(k), svc = svc, lang = lang, name = name } end
  end
  f:close()
  return res
end
mp.register_script_message("sail-tracks", function()
  if menu_open then menu_close() return end
  mp.osd_message("", 0)
  menu_items = { { label = "Off", act = function() mp.set_property("sid", "no") mp.osd_message("Subtitles: off", 1.5) end } }
  local cur = 1
  local sid = mp.get_property_number("sid")
  for _, t in ipairs(mp.get_property_native("track-list") or {}) do
    if t.type == "sub" then
      local id = t.id
      menu_items[#menu_items + 1] = { label = track_label(t), act = function() mp.set_property_number("sid", id) mp.osd_message("Subtitles: " .. track_label(t), 2) end }
      if sid == id then cur = #menu_items end
    end
  end
  if not sid and mp.get_property("sid") == "no" then cur = 1 end
  for _, o in ipairs(read_online()) do
    local k = o.k
    local lang = langnames[(o.lang or ""):lower()] or o.lang
    menu_items[#menu_items + 1] = { label = "Online: " .. o.name .. " (" .. lang .. ", " .. o.svc .. ")", act = function()
      if subbusy then return end
      subbusy = true
      mp.osd_message("Loading subtitle...", 10)
      try_sub(k, true)
    end }
  end
  if #menu_items == 1 then menu_items[#menu_items + 1] = { label = "(no other subtitle tracks found)", act = function() end } end
  menu_sel = cur
  menu_open = true
  mp.add_forced_key_binding("UP", "sail-menu-up", function() menu_sel = (menu_sel - 2) % #menu_items + 1 menu_draw() end, { repeatable = true })
  mp.add_forced_key_binding("DOWN", "sail-menu-down", function() menu_sel = menu_sel % #menu_items + 1 menu_draw() end, { repeatable = true })
  mp.add_forced_key_binding("PGUP", "sail-menu-pgup", function() menu_sel = math.max(1, menu_sel - 10) menu_draw() end, { repeatable = true })
  mp.add_forced_key_binding("PGDWN", "sail-menu-pgdn", function() menu_sel = math.min(#menu_items, menu_sel + 10) menu_draw() end, { repeatable = true })
  mp.add_forced_key_binding("ENTER", "sail-menu-enter", function() local it = menu_items[menu_sel] menu_close() if it then it.act() end end)
  mp.add_forced_key_binding("ESC", "sail-menu-esc", menu_close)
  mp.add_forced_key_binding("t", "sail-menu-t", menu_close)
  menu_draw()
end)

-- Online subtitles Sail already downloaded are added here so each one has a readable title (language and service).
local function sail_dir()
  local conf = mp.get_property("input-conf") or ""
  return conf:match("^(.*)[/\\][^/\\]*$")
end
local function lang_title(code)
  return langnames[(code or ""):lower()] or (code ~= "" and code or "Unknown language")
end
-- Come to the front: on top for a moment, then back to normal so it does not stay over other windows.
mp.set_property_bool("ontop", true)
mp.add_timeout(2.5, function() mp.set_property_bool("ontop", false) end)
mp.register_event("file-loaded", function()
  local d = sail_dir()
  if not d then return end
  local f = io.open(d .. "/sail-subs.txt", "r")
  if not f then return end
  local first = true
  for line in f:lines() do
    local path, lang, svc = line:match("^A\t([^\t]*)\t([^\t]*)\t(.*)$")
    if path then
      mp.commandv("sub-add", path, first and "select" or "auto", "Online - " .. lang_title(lang) .. " (" .. svc .. ")", lang)
      first = false
    end
  end
  f:close()
end)

-- If the automatic online search failed or found nothing, say so once when the video starts.
local notes = {
  none = "No online subtitles found for this video. Press T to see the subtitle tracks.",
  error = "The online subtitle search failed. Check the keys in Sail Settings. Press T to see the tracks.",
}
if opts.subnote ~= "" and notes[opts.subnote] then
  mp.register_event("file-loaded", function() mp.osd_message(notes[opts.subnote], 6) end)
end

-- Picture back to normal: brightness, contrast and saturation (keys 3/4, 1/2, 7/8 change them).
mp.register_script_message("sail-picture-reset", function()
  mp.set_property_number("brightness", 0)
  mp.set_property_number("contrast", 0)
  mp.set_property_number("saturation", 0)
  mp.osd_message("Picture: back to normal", 1.5)
end)

-- Subtitle box on or off while playing (Settings keep the saved look).
local boxed = false
mp.register_script_message("sail-subbox", function()
  boxed = not boxed
  mp.set_property("sub-border-style", boxed and "background-box" or "outline-and-shadow")
  mp.osd_message("Subtitle box: " .. (boxed and "on" or "off"), 1.5)
end)

-- Next episode: Sail picks the next video file of the same torrent and serves it at the address it gave us.
mp.register_script_message("sail-next", function()
  if opts.hasnext ~= "yes" or opts.next == "" then
    mp.osd_message("This is the last video in the torrent", 2)
    return
  end
  mp.osd_message("Next episode...", 2)
  mp.commandv("loadfile", opts.next, "replace")
end)
`

// writeMpvControls writes the key bindings and the script into dir and returns their paths.
func writeMpvControls(dir string) (input, script string, err error) {
	if err = os.MkdirAll(dir, 0o700); err != nil {
		return
	}
	input, script = filepath.Join(dir, "input.conf"), filepath.Join(dir, "sail-player.lua")
	if err = os.WriteFile(input, []byte(mpvInputConf), 0o600); err != nil {
		return
	}
	err = os.WriteFile(script, []byte(mpvLuaScript), 0o600)
	return
}

// playerExtra is what Sail adds to the player's command line besides the video.
type playerExtra struct {
	NextURL  string    // address that opens the next episode, "" = none
	SubFile  string    // subtitle file to load at the start
	SubURL   string    // address the U key asks for online subtitles, "" = none
	SubStart int       // number of the first online subtitle the U key should try
	AutoSubs []autoSub // downloaded online subtitles, added with readable titles by the player script
	SubNote  string    // "none" or "error": shown when the player starts, so a failed search is not silent
	SubCands []subCand // online subtitles found for this video, listed in the T menu
	Style    []string
}

// mpvPlayerArgs builds the player's command line.
func mpvPlayerArgs(url, title, inputConf, script string, x playerExtra) []string {
	next := x.NextURL
	has := "no"
	if next != "" {
		has = "yes"
	}
	args := []string{"--force-window=yes", "--keep-open=no", "--title=" + title}
	if inputConf != "" {
		args = append(args, "--input-conf="+inputConf)
	}
	if script != "" {
		args = append(args, "--script="+script)
		args = append(args, "--script-opts=sail-hasnext="+has+",sail-next="+next+",sail-sub="+x.SubURL+",sail-subk="+strconv.Itoa(x.SubStart)+",sail-subnote="+x.SubNote)
	}
	args = append(args, x.Style...)
	if x.SubFile != "" {
		args = append(args, "--sub-file="+x.SubFile)
	}
	return append(args, url)
}

var videoFileExts = map[string]bool{".mkv": true, ".mp4": true, ".avi": true, ".mov": true, ".webm": true, ".m4v": true, ".ts": true, ".m2ts": true, ".wmv": true, ".flv": true, ".mpg": true, ".mpeg": true}

func isVideoName(name string) bool { return videoFileExts[strings.ToLower(filepath.Ext(name))] }

// naturalLess orders names so that "E2" comes before "E10".
func naturalLess(a, b string) bool {
	a, b = strings.ToLower(a), strings.ToLower(b)
	for a != "" && b != "" {
		if unicode.IsDigit(rune(a[0])) && unicode.IsDigit(rune(b[0])) {
			i, j := 0, 0
			for i < len(a) && unicode.IsDigit(rune(a[i])) {
				i++
			}
			for j < len(b) && unicode.IsDigit(rune(b[j])) {
				j++
			}
			x, y := strings.TrimLeft(a[:i], "0"), strings.TrimLeft(b[:j], "0")
			if len(x) != len(y) {
				return len(x) < len(y)
			}
			if x != y {
				return x < y
			}
			a, b = a[i:], b[j:]
			continue
		}
		if a[0] != b[0] {
			return a[0] < b[0]
		}
		a, b = a[1:], b[1:]
	}
	return len(a) < len(b)
}

// nextVideoIndex returns the index of the video file that comes after current when the files are put in natural
// name order, or -1 when current is the last one (or is not in the list).
func nextVideoIndex(names []string, current int) int {
	type f struct {
		i int
		n string
	}
	var vids []f
	for i, n := range names {
		if isVideoName(n) {
			vids = append(vids, f{i, n})
		}
	}
	sort.SliceStable(vids, func(x, y int) bool { return naturalLess(vids[x].n, vids[y].n) })
	for k, v := range vids {
		if v.i == current && k+1 < len(vids) {
			return vids[k+1].i
		}
	}
	return -1
}

// writeMpvSubList writes what the player script needs about online subtitles. Lines starting with A are files Sail
// already downloaded (the script adds them with readable titles); the others are further results for the T menu.
func writeMpvSubList(dir string, cands []subCand, auto []autoSub) {
	if os.MkdirAll(dir, 0o700) != nil {
		return
	}
	clean := func(s string) string {
		s = strings.Map(func(r rune) rune {
			if r < 32 || r == 0x7f || r == '|' {
				return ' '
			}
			return r
		}, s)
		s = strings.TrimSpace(s)
		if len(s) > 80 {
			s = strings.ToValidUTF8(s[:80], "")
		}
		return s
	}
	var b strings.Builder
	for _, a := range auto {
		fmt.Fprintf(&b, "A\t%s\t%s\t%s\n", strings.Map(func(r rune) rune {
			if r < 32 {
				return -1
			}
			return r
		}, a.Path), clean(a.Lang), clean(serviceTitle(a.Service)))
	}
	for i, c := range cands {
		if i < len(auto) || i >= 120 {
			continue
		}
		fmt.Fprintf(&b, "%d\t%s\t%s\t%s\n", i, clean(serviceTitle(c.Service)), clean(c.Lang), clean(c.Name))
	}
	_ = os.WriteFile(filepath.Join(dir, "sail-subs.txt"), []byte(b.String()), 0o600)
}

func serviceTitle(s string) string {
	switch s {
	case "subsource":
		return "SubSource"
	case "subdl":
		return "SubDL"
	case "opensubtitles":
		return "OpenSubtitles"
	}
	return s
}
