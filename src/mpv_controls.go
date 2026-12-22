package main

import (
	"embed"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"runtime"
	"sort"
	"strconv"
	"strings"
	"unicode"
)

// Player controls for the mpv player that Sail starts for Watch now and Stream only. Sail writes these small
// files into its own data folder at every start of the player, so a change here reaches the player on the next
// launch: the key bindings below, the helper script, the Sail skin (mpvSkinLua) and the skin fonts.
//
// The Sail skin replaces mpv's on-screen controller and owns the everyday keys: Space play/pause, Left/Right
// accelerating seek, Up/Down volume, F fullscreen, M mute, Esc close menu / leave fullscreen, mouse wheel seek.
//
// Keys still bound here (the skin does not use them):
//
//	K pause   V subtitles on/off   C next subtitle track   T list of subtitle tracks (Up/Down, Enter, Esc)
//	A next aspect ratio   Shift+A back to the video's own ratio   N next episode   U next online subtitle
//	Ctrl+Up/Down subtitle height   Ctrl+Left/Right subtitle size   Ctrl+B subtitle box (not saved)
//	3/4 brightness down/up   1/2 contrast down/up   7/8 saturation down/up   B picture back to normal
//	3/4 brightness down/up   1/2 contrast down/up   7/8 saturation down/up   B picture back to normal
//	3/4 brightness down/up   1/2 contrast down/up   7/8 saturation down/up   B picture back to normal
const mpvInputConf = `# Sail player keys. This file is rewritten every time Sail starts the player.
# Space, F, M, Up/Down, Left/Right and the mouse wheel belong to the Sail skin (sail-osc.lua). Left and Right are
# deliberately not bound here: a second binding for the same key made one press seek through a different code path
# that showed mpv's own "+20 s" text instead of the Sail flash.
# Esc and left double-click also belong to the skin, so mpv's builtin "Esc toggles fullscreen" and
# "double-click anywhere toggles fullscreen" can never fire over a Sail control.
ESC script-message sail-esc
MBTN_LEFT_DBL script-message sail-dblclick
SPACE cycle pause
f cycle fullscreen
k cycle pause
v cycle sub-visibility
c cycle sub
a script-message sail-aspect next
A script-message sail-aspect reset
n script-message sail-next
N script-message sail-next
p script-message sail-prev
P script-message sail-prev
u script-message sail-sub
U script-message sail-sub
t script-message sail-tracks
T script-message sail-tracks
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
local opts = { next = "", hasnext = "no", prev = "", hasprev = "no", sub = "", subk = "0", subnote = "", subfile = "" }
mp_options.read_options(opts, "sail")

-- mp.utils is a module: it is nil until it is required, and this script reads Sail's files through it.
local utils = nil
pcall(function() utils = require 'mp.utils' end)

-- A skip is one immediate step of the amount asked for. It used to add presses up and seek once after a pause of
-- 0.6 s, which meant one press could look like nothing had happened and the text on screen was mpv's own; now the
-- seek happens at once and the skin draws the flash for it.
mp.register_script_message("sail-skip", function(sec)
  local d = tonumber(sec) or 0
  if d == 0 then return end
  mp.commandv("seek", tostring(d), "relative+exact")
  mp.commandv("script-message", "sail-seek-flash", tostring(d))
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
  mp.commandv("script-message", "sail-aspect-sync", tostring(ai))
end)
-- The skin's aspect panel applies the shape itself and reports it here, so the A key cycles
-- from the shape on screen instead of from wherever it last was. This message used to be
-- sent into the void: panel and key each kept their own idea of the current shape.
mp.register_script_message("sail-aspect-set", function(val)
  local idx = { auto = 1, ["16:9"] = 2, ["4:3"] = 3, ["21:9"] = 4, ["1:1"] = 5, fill = 6 }
  if idx[val] then ai = idx[val] end
end)

-- Subtitles from the web: U asks Sail for the next subtitle it found for this video (Sail uses the keys from Settings).
local subk = tonumber(opts.subk) or 0
-- The U key steps through this file's results from the start: a position carried over from the
-- episode before would skip this episode's first options (or run past its end).
mp.register_event("file-loaded", function() subk = tonumber(opts.subk) or 0 end)
local subbusy = false
local subgen = 0 -- one pick at a time wins: a newer pick supersedes an older one still loading
-- One subtitle on screen at a time. The old external subtitle is removed only after the new one has loaded and
-- been selected, so a failed pick leaves the subtitle that was on screen instead of none. keep is the track id
-- to spare (the one just selected); nil removes every external subtitle.
local function drop_external_subs(keep)
  local tl = mp.get_property_native("track-list") or {}
  for _, t in ipairs(tl) do
    if t.type == "sub" and t.external and t.id ~= keep then mp.commandv("sub-remove", tostring(t.id)) end
  end
end
-- add_sub_url loads and selects one subtitle file. done(ok) runs only if this pick is still the latest; a
-- superseded pick's late answer changes nothing (the newer pick removes it on its own success).
local function add_sub_url(url, title, done)
  subgen = subgen + 1
  local gen = subgen
  subbusy = true
  mp.command_native_async({ name = "sub-add", url = url, flags = "select", title = title }, function(ok)
    if gen ~= subgen then return end
    subbusy = false
    if ok then drop_external_subs(mp.get_property_number("sid")) end
    done(ok)
  end)
end
local function try_sub(k, wrapped, title)
  -- The row the user picked carries the subtitle's real name; Sail downloads that file now, and the track is
  -- titled with the same name the panel showed.
  if not title or title == "" then title = "Online " .. tostring(k + 1) end
  add_sub_url(opts.sub .. "/" .. tostring(k) .. "/sub", title, function(ok)
    if ok then
      subk = k + 1
      mp.osd_message("Subtitles: option " .. tostring(k + 1), 2)
    elseif not wrapped and k > 0 then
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
  if t.external and t.title and t.title:sub(1, 9) == "Online - " then return t.title end
  if t.external and t.title and t.title:sub(1, 9) == "Online - " then return t.title end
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
  if last < #menu_items then lines[#lines + 1] = "{\\an7\\fs20\\bord2}  ... " .. (#menu_items - last) .. " more below" end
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
  mp.add_forced_key_binding("PGUP", "sail-menu-pgup", function() menu_sel = math.max(1, menu_sel - 10) menu_draw() end, { repeatable = true })
  mp.add_forced_key_binding("PGDWN", "sail-menu-pgdn", function() menu_sel = math.min(#menu_items, menu_sel + 10) menu_draw() end, { repeatable = true })
  mp.add_forced_key_binding("PGUP", "sail-menu-pgup", function() menu_sel = math.max(1, menu_sel - 10) menu_draw() end, { repeatable = true })
  mp.add_forced_key_binding("PGDWN", "sail-menu-pgdn", function() menu_sel = math.min(#menu_items, menu_sel + 10) menu_draw() end, { repeatable = true })
  mp.add_forced_key_binding("ENTER", "sail-menu-enter", function() local it = menu_items[menu_sel] menu_close() if it then it.act() end end)
  mp.add_forced_key_binding("ESC", "sail-menu-esc", menu_close)
  mp.add_forced_key_binding("t", "sail-menu-t", menu_close)
  menu_draw()
end)

-- Online subtitles Sail already downloaded are listed here so each one has a readable title (language and
-- service). This block used to be pasted four times, so one file was added four times over: four copies of the
-- same cues, and more than one of them could end up drawn at once. It is one handler now, and it never selects a
-- track by itself: a subtitle is applied only when the user picks it.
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
local subs_seen = {}
local function load_downloaded_subs()
  local d = sail_dir()
  if not d then return end
  local f = io.open(d .. "/sail-subs.txt", "r")
  if not f then return end
  for line in f:lines() do
    local path, lang, svc = line:match("^A\t([^\t]*)\t([^\t]*)\t(.*)$")
    if path and not subs_seen[path] then
      subs_seen[path] = true
      mp.commandv("sub-add", path, "auto", "Online - " .. lang_title(lang) .. " (" .. svc .. ")", lang)
    end
  end
  f:close()
end
mp.register_event("file-loaded", function()
  subs_seen = {}
  load_downloaded_subs()
end)
-- Sail's subtitle search finishes after the player opens; new files land in sail-subs.txt.
mp.add_periodic_timer(2, load_downloaded_subs)

-- If the automatic online search failed or found nothing, say so once when the video starts.
local notes = {
  none = "No online subtitles found for this video. Press T to see the subtitle tracks.",
  error = "The online subtitle search failed. Check the keys in Sail Settings. Press T to see the tracks.",
}
if opts.subnote ~= "" and notes[opts.subnote] then
  mp.register_event("file-loaded", function() mp.osd_message(notes[opts.subnote], 6) end)
end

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
  mp.add_forced_key_binding("PGUP", "sail-menu-pgup", function() menu_sel = math.max(1, menu_sel - 10) menu_draw() end, { repeatable = true })
  mp.add_forced_key_binding("PGDWN", "sail-menu-pgdn", function() menu_sel = math.min(#menu_items, menu_sel + 10) menu_draw() end, { repeatable = true })
  mp.add_forced_key_binding("ENTER", "sail-menu-enter", function() local it = menu_items[menu_sel] menu_close() if it then it.act() end end)
  mp.add_forced_key_binding("ESC", "sail-menu-esc", menu_close)
  mp.add_forced_key_binding("t", "sail-menu-t", menu_close)
  menu_draw()
end)

-- If the automatic online search failed or found nothing, say so once when the video starts.
local notes = {
  none = "No online subtitles found for this video. Press T to see the subtitle tracks.",
  error = "The online subtitle search failed. Check the keys in Sail Settings. Press T to see the tracks.",
}
if opts.subnote ~= "" and notes[opts.subnote] then
  mp.register_event("file-loaded", function() mp.osd_message(notes[opts.subnote], 6) end)
end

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

-- If the automatic online search failed or found nothing, say so once when the video starts.
local notes = {
  none = "No online subtitles found for this video. Press T to see the subtitle tracks.",
  error = "The online subtitle search failed. Check the keys in Sail Settings. Press T to see the tracks.",
}
if opts.subnote ~= "" and notes[opts.subnote] then
  mp.register_event("file-loaded", function() mp.osd_message(notes[opts.subnote], 6) end)
end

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
  local lines = { "{\\an7\\pos(30,30)\\fs26\\bord2\\shad1}{\\b1}Subtitles{\\b0}  (Up/Down, Enter to pick, Esc to close)" }
  for i = first, last do
    local mark = (i == menu_sel) and "{\\c&H00FFFF&}> " or "{\\c&HFFFFFF&}  "
    lines[#lines + 1] = "{\\an7\\fs24\\bord2}" .. mark .. ass_escape(menu_items[i].label) .. "{\\c&HFFFFFF&}"
  end
  local out = {}
  for i, l in ipairs(lines) do out[i] = l end
  menu_ov.data = table.concat(out, "\\N")
  menu_ov:update()
end
local function menu_close()
  if not menu_open then return end
  menu_open = false
  for _, n in ipairs({ "sail-menu-up", "sail-menu-down", "sail-menu-enter", "sail-menu-esc", "sail-menu-t" }) do mp.remove_key_binding(n) end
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
  mp.add_forced_key_binding("ENTER", "sail-menu-enter", function() local it = menu_items[menu_sel] menu_close() if it then it.act() end end)
  mp.add_forced_key_binding("ESC", "sail-menu-esc", menu_close)
  mp.add_forced_key_binding("t", "sail-menu-t", menu_close)
  menu_draw()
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

-- Picture back to normal: brightness, contrast and saturation (keys 3/4, 1/2, 7/8 change them).
mp.register_script_message("sail-picture-reset", function()
  mp.set_property_number("brightness", 0)
  mp.set_property_number("contrast", 0)
  mp.set_property_number("saturation", 0)
  mp.osd_message("Picture: back to normal", 1.5)
end)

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
-- Position and track memory across episodes: mpv reports the address it asked for, not the redirect target,
-- so the current video's own stream address (from sail-pn.json, rewritten by Sail on every hop) is the key.
local ep_mem, ep_cur, ep_next, ep_prev = {}, "", "", ""
local function read_pn_cur()
  local dir = mp.get_script_directory and mp.get_script_directory() or nil
  if not dir or not utils then return end
  local raw = utils.read_file(dir .. "/sail-pn.json")
  local t = nil
  if raw and utils.parse_json then
    local ok, v = pcall(utils.parse_json, raw)
    if ok then t = v end
  end
  if type(t) == "table" then
    if type(t.cur_url) == "string" then ep_cur = t.cur_url end
    if type(t.next_url) == "string" then ep_next = t.next_url end
    if type(t.prev_url) == "string" then ep_prev = t.prev_url end
  end
end
read_pn_cur()
-- A remembered position belongs to one file and is only ever restored on that file. The key is the address the
-- player is on, which the arrows now always make that file's own address. It used to fall back to the address in
-- sail-pn.json, which is rewritten as the hop happens: read a moment early it still named the episode before, so
-- that episode's position (592 MB in) was restored into the new one and the new episode opened near its end,
-- which looks exactly like "the arrow stayed on the same episode".
local function ep_key()
  return mp.get_property("path", "")
end
-- A position is restored only when Sail's own record of the playing file agrees it is this file, so a rewrite
-- that lands late can never hand one episode's position to another.
local function ep_key_ok(k)
  if k == "" then return false end
  if ep_cur == "" then return true end
  return ep_cur == k
end
local function save_here()
  local k = ep_key()
  if k == "" then return end
  ep_mem[k] = { pos = mp.get_property_number("time-pos"), sid = mp.get_property("sid"), aid = mp.get_property("aid") }
end
mp.register_event("file-loaded", function()
  read_pn_cur()
  local k = ep_key()
  if not ep_key_ok(k) then return end
  local m = ep_mem[k]
  if not m then return end
  -- A remembered position belongs to the file it was saved on. It is only restored when it is inside this file:
  -- a position carried over from the episode before (592 MB into a file that is shorter than that) makes the
  -- player ask for a range that does not exist, and the stream answers 416 "invalid range: failed to overlap".
  local dur = mp.get_property_number("duration", 0) or 0
  if m.pos and m.pos > 2 and (dur <= 0 or m.pos < dur - 5) then mp.set_property_number("time-pos", m.pos) end
  -- A remembered track id is only restored when this file really has that track: an external
  -- subtitle's id from the episode before names nothing (or the wrong track) here.
  local function track_exists(id, kind)
    if not id or id == "no" then return false end
    for _, t in ipairs(mp.get_property_native("track-list") or {}) do
      if t.type == kind and tostring(t.id) == tostring(id) then return true end
    end
    return false
  end
  if track_exists(m.sid, "sub") then mp.set_property("sid", m.sid) end
  if track_exists(m.aid, "audio") then mp.set_property("aid", m.aid) end
end)
mp.register_script_message("sail-next", function()
  -- The neighbour is the one Sail wrote down last, not the one this launch started with: after a hop the launch
  -- options still name the episode before, so a second click would reload the episode already on screen.
  read_pn_cur()
  local url = (ep_next ~= "") and ep_next or opts.next
  if url == "" then
    mp.osd_message("This is the last video in the torrent", 2)
    return
  end
  save_here()
  -- The next episode starts at its own beginning the first time it is opened. If it was
  -- visited before, its own remembered position is restored on load: deleting the target's
  -- memory here (as this used to) made Next-then-Prev restart the previous episode at zero
  -- and the whole per-episode memory dead code.
  mp.osd_message("Next episode...", 2)
  mp.commandv("loadfile", url, "replace")
end)
-- The skin's subtitle panel asks for a track here: an online result (net), a subtitle file from the torrent
-- (tor) or an embedded track (emb).
mp.register_script_message("sail-sub-pick", function(kind, id, name)
  name = name or ""
  if kind == "emb" then
    subgen = subgen + 1 -- a pick still loading must not override this choice when it lands
    subbusy = false
    drop_external_subs()
    mp.set_property_number("sid", tonumber(id) or -1)
  elseif kind == "net" then
    if opts.sub == "" then return end
    local k = tonumber(id)
    if not k then return end
    mp.osd_message("Loading subtitle...", 10)
    try_sub(k, true, name)
  elseif kind == "tor" then
    if opts.subfile == "" then return end
    local title = name ~= "" and name or id
    add_sub_url(opts.subfile .. "/" .. id, title, function(ok)
      if not ok then mp.osd_message("That subtitle file could not be read from the torrent", 3) end
    end)
  end
end)
mp.register_script_message("sail-prev", function()
  read_pn_cur()
  local url = (ep_prev ~= "") and ep_prev or opts.prev
  if url == "" then
    mp.osd_message("This is the first video in the torrent", 2)
    return
  end
  save_here()
  mp.osd_message("Previous episode...", 2)
  mp.commandv("loadfile", url, "replace")
end)
`

// writeMpvPnFile records the episode order next to the skin, where it reads it as sail-pn.json. A JSON
// file (not script options) because file names may contain commas, which script options cannot carry.
func writeMpvPnFile(dir string, x playerExtra, curDirect string) error {
	b, err := json.Marshal(pnJSON(x, curDirect, x.PrevDirect, x.NextDirect))
	if err != nil {
		return err
	}
	return os.WriteFile(filepath.Join(dir, "sail-pn.json"), b, 0o600)
}

func pnJSON(x playerExtra, curDirect, prevDirect, nextDirect string) map[string]interface{} {
	return map[string]interface{}{
		// the stream address of the video that is playing now
		"cur_url":   curDirect,
		"single":    x.VidCount <= 1,
		"has_prev":  x.PrevURL != "",
		"has_next":  x.NextURL != "",
		"prev_name": x.PrevName,
		"next_name": x.NextName,
		"prev_idx":  x.PrevPos,
		"next_idx":  x.NextPos,
		"count":     x.VidCount,
		// the stream address of the neighbour itself: the player remembers positions under this stable
		// address, because mpv reports the pre-redirect address after a hop.
		"prev_url": prevDirect,
		"next_url": nextDirect,
		// hover-card frames captured from the downloaded siblings, "" = the card shows its placeholder
		"prev_thumb": x.PrevThumb,
		"next_thumb": x.NextThumb,
		// the episode each card stands for, so the card names it and tells what it is about
		"prev_ep":    x.PrevEp,
		"next_ep":    x.NextEp,
		"prev_title": x.PrevTitle,
		"next_title": x.NextTitle,
		"prev_plot":  x.PrevPlot,
		"next_plot":  x.NextPlot,
		// the title's own artwork, drawn behind the spinner while the video has no frame yet
		"art_bg":   x.ArtBG,
		"art_logo": x.ArtLogo,
	}
}

// subLangDisplay is the human name of a subtitle language code, as the skin lists it.
var subLangDisplay = map[string]string{
	"en": "English", "ar": "Arabic", "fa": "Farsi", "de": "German", "es": "Spanish", "fr": "French",
	"pt": "Portuguese", "ru": "Russian", "tr": "Turkish", "it": "Italian", "hi": "Hindi", "id": "Indonesian",
	// common three-letter spellings found in file names
	"eng": "English", "ara": "Arabic", "fas": "Farsi", "per": "Farsi", "deu": "German", "ger": "German",
	"spa": "Spanish", "fre": "French", "fra": "French", "por": "Portuguese", "rus": "Russian",
	"tur": "Turkish", "ita": "Italian", "hin": "Hindi", "ind": "Indonesian",
	// full names as they appear in file names
	"english": "English", "arabic": "Arabic", "farsi": "Farsi", "farsi_persian": "Farsi", "persian": "Farsi",
	"german": "German", "spanish": "Spanish", "french": "French", "portuguese": "Portuguese",
	"russian": "Russian", "turkish": "Turkish", "italian": "Italian", "hindi": "Hindi", "indonesian": "Indonesian",
}

// guessSubDisplay reads the language out of a subtitle file name ("Show.S01E02.eng.srt" -> "English").
func guessSubDisplay(name string) string {
	b := strings.ToLower(filepath.Base(name))
	for _, tok := range strings.FieldsFunc(b, func(r rune) bool {
		return r == ' ' || r == '.' || r == '_' || r == '-' || r == '[' || r == ']' || r == '(' || r == ')'
	}) {
		if d, ok := subLangDisplay[tok]; ok {
			return d
		}
	}
	return ""
}

// mpvSubFile is one subtitle file inside the torrent, listed in the skin's subtitle panel.
type mpvSubFile struct {
	Name string `json:"name"`
	Lang string `json:"lang"`
	Fmt  string `json:"fmt"`
	Idx  int    `json:"idx"`
}

// mpvSubOnline is one online subtitle result, grouped under its language.
type mpvSubOnline struct {
	Name string `json:"name"`
	Note string `json:"note"`
	Fmt  string `json:"fmt"`
	ID   int    `json:"id"`
}

// writeMpvSubsFile records what the skin's subtitle panel lists: the user's languages, the subtitle files
// inside the torrent and the online results grouped by language. Same file approach as sail-pn.json: names
// may contain characters script options cannot carry.
func writeMpvSubsFile(dir string, langs []string, files []mpvSubFile, online map[string][]mpvSubOnline) error {
	return writeMpvSubsFileNote(dir, langs, files, online, "")
}

// writeSubPanelNow puts the panel's language rows and the torrent's own subtitle files in front of the player
// before the player starts and before any provider is asked, so the rows are on screen from the first frame
// instead of after the online search finishes. The search writes the same file again when it is done, which is
// where the online results come from; a playback that never searches (a subtitle file already chosen) keeps the
// rows from this write.
func writeSubPanelNow(dir string, langs []string, files []mpvSubFile) error {
	return writeMpvSubsFile(dir, langs, files, nil)
}

// writeMpvSubsFileNote is writeMpvSubsFile with the search note ("none"/"error") the panel shows, and it
// writes atomically: the skin re-reads this file while the player runs.
func writeMpvSubsFileNote(dir string, langs []string, files []mpvSubFile, online map[string][]mpvSubOnline, note string) error {
	// Empty means empty, never JSON null: on an episode hop the previous episode's rows must be replaced by
	// nothing, and a null left the skin showing (and offering) the old episode's subtitles.
	if langs == nil {
		langs = []string{}
	}
	if files == nil {
		files = []mpvSubFile{}
	}
	if online == nil {
		online = map[string][]mpvSubOnline{}
	}
	m := map[string]interface{}{"user_langs": langs, "torrent_files": files, "online": online, "note": note}
	b, err := json.Marshal(m)
	if err != nil {
		return err
	}
	tmp := filepath.Join(dir, "sail-subs.tmp")
	if err := os.WriteFile(tmp, b, 0o600); err != nil {
		return err
	}
	return os.Rename(tmp, filepath.Join(dir, "sail-subs.json"))
}

// playerFonts holds the Inter typeface the player skin is designed in (SIL Open Font License, see
// playerfonts/LICENSE.txt). mpv gets the folder through --sub-fonts-dir so the skin looks the same on a
// computer that has no Inter installed. Subtitles keep their own font (Arial by default).
//
//go:embed playerfonts/Inter-Regular.ttf playerfonts/Inter-Bold.ttf playerfonts/LICENSE.txt
var playerFonts embed.FS

// writeMpvControls writes the key bindings, the script, the Sail skin and the skin fonts into dir and returns
// the paths of the key bindings, the script and the skin.
func writeMpvControls(dir string) (input, script, skin string, err error) {
	if err = os.MkdirAll(dir, 0o700); err != nil {
		return
	}
	input, script, skin = filepath.Join(dir, "input.conf"), filepath.Join(dir, "sail-player.lua"), filepath.Join(dir, "sail-osc.lua")
	if err = os.WriteFile(input, []byte(mpvInputConf), 0o600); err != nil {
		return
	}
	if err = os.WriteFile(script, []byte(mpvLuaScript), 0o600); err != nil {
		return
	}
	skinSrc := mpvSkinLua
	if playerNativeFrame {
		// The skin reads this one global; nothing else about it changes.
		skinSrc = "SAIL_NATIVE_FRAME = true\n" + skinSrc
	}
	if err = os.WriteFile(skin, []byte(skinSrc), 0o600); err != nil {
		return
	}
	fonts := filepath.Join(dir, "fonts")
	if err = os.MkdirAll(fonts, 0o700); err != nil {
		return
	}
	for _, n := range []string{"Inter-Regular.ttf", "Inter-Bold.ttf", "LICENSE.txt"} {
		var b []byte
		if b, err = playerFonts.ReadFile("playerfonts/" + n); err != nil {
			return
		}
		if err = os.WriteFile(filepath.Join(fonts, n), b, 0o600); err != nil {
			return
		}
	}
	return
}

// playerExtra is what Sail adds to the player's command line besides the video.
type playerExtra struct {
	NextURL    string                    // address that opens the next episode, "" = none
	PrevURL    string                    // address that opens the previous episode, "" = none
	PrevDirect string                    // stream address of the previous video itself, "" = none
	NextDirect string                    // stream address of the next video itself, "" = none
	PrevName   string                    // file name the Previous hover card shows
	NextName   string                    // file name the Next hover card shows
	PrevThumb  string                    // frame file the Previous hover card shows, "" = placeholder
	NextThumb  string                    // frame file the Next hover card shows, "" = placeholder
	PrevEp     string                    // season/episode mark the Previous card shows ("S01E02"), "" = none
	NextEp     string                    // season/episode mark the Next card shows
	PrevTitle  string                    // the previous episode's own name, "" = the card shows the file name only
	NextTitle  string                    // the next episode's own name
	PrevPlot   string                    // the previous episode's own summary, "" = none
	NextPlot   string                    // the next episode's own summary, "" = none
	ArtBG      string                    // raw-pixel backdrop the loading screen draws, "" = none
	ArtLogo    string                    // raw-pixel logo drawn over that backdrop, "" = none
	PrevPos    int                       // 1-based position of the previous video in episode order, 0 = none
	NextPos    int                       // 1-based position of the next video in episode order, 0 = none
	VidCount   int                       // number of video files in the torrent
	SubFile    string                    // subtitle file to load at the start
	SubURL     string                    // address the U key asks for online subtitles, "" = none
	SubStart   int                       // number of the first online subtitle the U key should try
	AutoSubs   []autoSub                 // downloaded online subtitles, added with readable titles by the player script
	SubNote    string                    // the panel's search note: "searching" at launch, then "none", "unreachable" or "error"
	SubBase    string                    // address that serves a subtitle file stored inside the torrent, "" = none
	SubLangs   []string                  // the user's subtitle languages, as the panel lists them
	SubFiles   []mpvSubFile              // subtitle files inside the torrent
	SubOnline  map[string][]mpvSubOnline // online results, grouped by language
	SubCands   []subCand                 // online subtitles found for this video, listed in the T menu
	Style      []string
	Hash       string // torrent this player belongs to, so its playback can close that torrent's card
}

// mpvPlayerArgs builds the player's command line. The Sail skin replaces mpv's default on-screen controller;
// the folder of the skin carries the Inter fonts it is drawn with.
func mpvPlayerArgs(url, title, inputConf, script, skin string, x playerExtra) []string {
	next := x.NextURL
	has := "no"
	if next != "" {
		has = "yes"
	}
	// The player is a window of its own with the standard Windows frame: the file name in the title bar, and
	// minimise, maximise and close where Windows puts them, exactly as build 2 had it. Only mpv's own on-screen
	// controller is replaced, by the Sail skin. --no-config first: an mpv.conf next to the bundled mpv or in the
	// user profile must never re-enable the on-screen controller.
	args := []string{"--no-config", "--force-window=yes", "--keep-open=no", "--title=" + title, "--osc=no"}
	if runtime.GOOS == "windows" {
		// A command pipe, so Sail can tell the player to hide or show its controls itself rather than relying on
		// what the player reports about the mouse.
		args = append(args, "--input-ipc-server="+currentPlayerPipeName())
	}
	if skin != "" {
		args = append(args, "--script="+skin, "--sub-fonts-dir="+filepath.Join(filepath.Dir(skin), "fonts"))
	}
	if inputConf != "" {
		args = append(args, "--input-conf="+inputConf)
	}
	if script != "" {
		args = append(args, "--script="+script)
		prev := x.PrevURL
		hasPrev := "no"
		if prev != "" {
			hasPrev = "yes"
		}
		args = append(args, "--script-opts=sail-hasnext="+has+",sail-next="+next+",sail-hasprev="+hasPrev+",sail-prev="+prev+",sail-sub="+x.SubURL+",sail-subk="+strconv.Itoa(x.SubStart)+",sail-subnote="+x.SubNote+",sail-subfile="+x.SubBase+",sail-dir="+filepath.Dir(skin)+",sail-langs="+strings.Join(x.SubLangs, "|"))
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
// videoOrder lists the video files of a torrent in the order the player navigates them: by the episode
// numbers in the file names (S01E02, E02, 1x02, "Episode 2"), then by natural name order for anything
// without an episode marker. Episodes are never assumed consecutive: prev/next simply walk this list.
// Only video files appear; subtitles, nfo and images are skipped.
type videoRef struct {
	i int    // file index inside the torrent
	n string // display name
}

var (
	reSeasonEpisode = regexp.MustCompile(`(?i)[ ._-]s(\d{1,2})[ ._-]*e(\d{1,3})`)
	reBareEpisode   = regexp.MustCompile(`(?i)[ ._-]e(\d{1,3})(?:\b|[^0-9])`)
	reDigitXDigit   = regexp.MustCompile(`(?i)[ ._-](\d{1,2})x(\d{1,3})(?:\b|[^0-9])`)
	reEpisodeWord   = regexp.MustCompile(`(?i)episode[ ._-]*(\d{1,3})`)
)

// episodeMarker reads the season and episode numbers from a file name. ok is false when the name has no
// episode marker at all.
func episodeMarker(name string) (season, episode int, ok bool) {
	if m := reSeasonEpisode.FindStringSubmatch(name); m != nil {
		s, _ := strconv.Atoi(m[1])
		e, _ := strconv.Atoi(m[2])
		return s, e, true
	}
	for _, re := range []*regexp.Regexp{reBareEpisode, reDigitXDigit, reEpisodeWord} {
		if m := re.FindStringSubmatch(name); m != nil {
			e, _ := strconv.Atoi(m[len(m)-1])
			s := 1
			if len(m) == 3 {
				s, _ = strconv.Atoi(m[1])
			}
			return s, e, true
		}
	}
	return 0, 0, false
}

func videoOrder(names []string) []videoRef {
	var vids []videoRef
	for i, n := range names {
		if isVideoName(n) {
			vids = append(vids, videoRef{i, filepath.Base(n)})
		}
	}
	sort.SliceStable(vids, func(x, y int) bool {
		sx, ex, okx := episodeMarker(vids[x].n)
		sy, ey, oky := episodeMarker(vids[y].n)
		if okx != oky {
			return okx // episodes first, plain names after
		}
		if okx && (sx != sy || ex != ey) {
			if sx != sy {
				return sx < sy
			}
			return ex < ey
		}
		return naturalLess(vids[x].n, vids[y].n)
	})
	return vids
}

func nextVideoIndex(names []string, current int) int {
	vids := videoOrder(names)
	for k, v := range vids {
		if v.i == current && k+1 < len(vids) {
			return vids[k+1].i
		}
	}
	return -1
}

// prevVideoIndex is the mirror of nextVideoIndex for the Previous arrow and the P key.
func prevVideoIndex(names []string, current int) int {
	vids := videoOrder(names)
	for k, v := range vids {
		if v.i == current && k > 0 {
			return vids[k-1].i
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
		// Every result the search found is listed, not a first page of them: the T menu scrolls.
		if i < len(auto) {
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
