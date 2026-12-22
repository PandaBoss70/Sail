package main

// mpvSkinLua is the Sail player skin (OSD replacement). It is written next to the player controls every
// time the player starts. The design follows Ziad's "Sail Player - Desktop UI concept" export exactly.
const mpvSkinLua = `-- Sail player skin (replaces the built-in mpv OSC). Built to the Sail Player
-- design export: navy #0B1220, panel #0D1421, mint #3DE8B4, text #E8EEF5,
-- muted #8FA0B5, Inter, design space 1000x562.
local assdraw = require 'mp.assdraw'
local msg = require 'mp.msg'

local C = {
  mint   = "B4E83D", -- #3DE8B4
  text   = "F5EEE8", -- #E8EEF5
  muted  = "B5A08F", -- #8FA0B5
  panel  = "21140D", -- #0D1421
  navy   = "20120B", -- #0B1220
  grad   = "0D0704", -- rgba(4,7,13) gradient base
  chiptx = "1A2306", -- #06231A text on mint chip
}
local function fill(rgb, a) return string.format("{\\bord0\\shad0\\1c&H%s&\\1a&H%02X&}", rgb, a or 0) end
local function txc(rgb, a) return string.format("{\\1c&H%s&\\1a&H%02X&}", rgb, a or 0) end
local FONT = "Inter"

-- Readable names for the ISO 639 codes subtitle tracks carry (mkv stores 3-letter codes).
local LANGNAMES = {
  ara="Arabic", eng="English", spa="Spanish", fre="French", fra="French", ger="German", deu="German",
  ita="Italian", por="Portuguese", rus="Russian", tur="Turkish", hin="Hindi", per="Persian", fas="Persian",
  heb="Hebrew", jpn="Japanese", kor="Korean", chi="Chinese", zho="Chinese", dut="Dutch", nld="Dutch",
  pol="Polish", swe="Swedish", nor="Norwegian", dan="Danish", fin="Finnish", gre="Greek", ell="Greek",
  cze="Czech", ces="Czech", hun="Hungarian", rum="Romanian", ron="Romanian", ukr="Ukrainian",
  ind="Indonesian", tha="Thai", vie="Vietnamese", may="Malay", msa="Malay", bul="Bulgarian",
  hrv="Croatian", srp="Serbian", slk="Slovak", slo="Slovenian", slv="Slovenian", est="Estonian",
  lav="Latvian", lit="Lithuanian", bel="Belarusian", cat="Catalan", eus="Basque", baq="Basque",
  glg="Galician", afr="Afrikaans", alb="Albanian", sqi="Albanian", arm="Armenian", hye="Armenian",
  aze="Azerbaijani", ben="Bengali", bos="Bosnian", bur="Burmese", mya="Burmese", geo="Georgian",
  kat="Georgian", guj="Gujarati", kan="Kannada", kaz="Kazakh", khm="Khmer", kir="Kyrgyz",
  lao="Lao", lat="Latin", mac="Macedonian", mkd="Macedonian", mal="Malayalam", mar="Marathi",
  mon="Mongolian", nep="Nepali", pan="Punjabi", pus="Pashto", sin="Sinhala", swa="Swahili",
  tam="Tamil", tel="Telugu", tgk="Tajik", tir="Tigrinya", tuk="Turkmen", urd="Urdu", uzb="Uzbek",
  amh="Amharic", kur="Kurdish", mlt="Maltese", som="Somali", ice="Icelandic", isl="Icelandic",
  gle="Irish", wel="Welsh", cym="Welsh", fil="Filipino", tgl="Tagalog",
}
local function sub_lang_name(code)
  if not code or code == "" then return nil end
  local n = LANGNAMES[code:lower()]
  if n then return n end
  if #code <= 3 then return code:upper() end
  return code
end

local state = {
  visible = false, last_show = 0, hide_after = 2.5,
  mouse = {x = -1, y = -1}, hit = {},
  osd_w = 1280, osd_h = 720,
  vol_drag = false, seek_drag = false, speed_drag = false,
  locked = false,
  pn = {single = false, has_prev = false, has_next = false, prev_name = "", next_name = "", prev_idx = 0, next_idx = 0, count = 0, prev_ep = "", next_ep = "", prev_title = "", next_title = "", prev_plot = "", next_plot = "", art_bg = "", art_logo = ""},
  hover_arrow = nil, hover_timer = nil, preview = nil,
  sub_base = 92, lift = 0, lift_timer = nil, sub_mine = {},
  menu = nil, demo = false,
  sub_sel_group = "lang", sub_sel_lang = 1, sub_sel_variant = 2,
  user_langs = {}, torrent_files = {}, online = {}, sub_note = "",
  sub_scroll = {lang = 0, var = 0},
  hover_id = nil, pressed_id = nil,
  loaded = 0, loaded_done = false, dmx = nil, dmx_sig = "",
  loading = true, buffering = false, load_err = nil, load_detail = "", spin = 0, no_frame = true,
  sub_delay = 0, sub_scale = 1, sub_pos = 100,
  aspect_sel = 1,
  skip = {dir = 0, last = 0, streak = 0, step = 5},
  flash = nil,
  thumb_key = nil,
}
local SKIP_BASE, SKIP_WINDOW = 5, 1.0
local SKIP_HOLD_EVERY = 0.35
local PANEL_VIS = 6 -- subtitle panel: rows visible per column, panel size never depends on track count
mp.set_property("osd-margin-x", 0)
mp.set_property("osd-margin-y", 0)

local ov = mp.create_osd_overlay("ass-events")
ov.z = 900
ov.res_x, ov.res_y = mp.get_osd_size()
mp.observe_property("osd-dimensions", "native", function()
  ov.res_x, ov.res_y = mp.get_osd_size()
  if state.visible and rawget(_G, "render") then render() end
end)
local function osd_dims()
  local w, h = mp.get_osd_size()
  if w and w > 0 then state.osd_w, state.osd_h = w, h end
  return state.osd_w, state.osd_h
end

-- Sail writes files next to the player controls: the subtitle list, the previous/next frame paths and the
-- buffered fraction. They are read with plain io.open, and the folder comes from the script option Sail passes
-- at launch. Depending on mp.get_script_directory made the whole player go quiet (no
-- subtitle list, no buffered band) on a player build that lacked either, with nothing in any log.
local function saildir()
  local d = nil
  if mp.get_property_native then
    local o = mp.get_property_native("script-opts")
    if type(o) == "table" and type(o["sail-dir"]) == "string" and o["sail-dir"] ~= "" then d = o["sail-dir"] end
  end
  if not d and mp.get_script_directory then d = mp.get_script_directory() end
  if not d or d == "" then d = "." end
  return d
end
-- The languages the user picked in Settings, passed by Sail on the command line, so the panel's rows are there
-- even before a file can be read. The panel file carries the same names and replaces them when it arrives.
do
  local o = mp.get_property_native and mp.get_property_native("script-opts") or nil
  local v = type(o) == "table" and o["sail-langs"] or nil
  if type(v) == "string" and v ~= "" then
    local langs = {}
    for one in v:gmatch("[^|]+") do langs[#langs+1] = one end
    if #langs > 0 then state.user_langs = langs end
  end
end
local function readfile(path)
  local f = io.open(path, "rb")
  if not f then return nil end
  local s = f:read("*a")
  f:close()
  return s
end
-- mp.utils is a module: it is nil until it is required, and every file Sail writes is read through it. Depending
-- on mp.utils being loaded already is what left the subtitle panel with no language rows and the arrows with no
-- neighbours: each read returned nothing and every caller fell back to its empty default.
local utils = nil
pcall(function() utils = require 'mp.utils' end)
local function parsejson(raw)
  if raw == nil then return nil end
  if utils and utils.parse_json then
    local ok, t = pcall(utils.parse_json, raw)
    if ok then return t end
  end
  return nil
end

-- drawing ---------------------------------------------------------------
local A
local function rrect(x0, y0, x1, y1, r, style)
  A:new_event(); A:pos(0, 0); A:append(style); A:draw_start()
  if A.round_rect_cw then A:round_rect_cw(x0, y0, x1, y1, r) else A:rect_cw(x0, y0, x1, y1) end
  A:draw_stop()
end
local function rect(x0, y0, x1, y1, style)
  A:new_event(); A:pos(0, 0); A:append(style); A:draw_start(); A:rect_cw(x0, y0, x1, y1); A:draw_stop()
end
-- seg_bar draws one horizontal segment of the seek bar. A segment narrower than the track's corner radius
-- gets a sharp rectangle: a rounded rectangle whose radius exceeds half its width draws nothing (or a blob).
local function seg_bar(x0, x1, cy, th, rgb, a)
  if x1 <= x0 then return end
  if x1 - x0 < th then rect(x0, cy - th/2, x1, cy + th/2, fill(rgb, a))
  else rrect(x0, cy - th/2, x1, cy + th/2, th/2, fill(rgb, a)) end
end
local function poly(style) A:new_event(); A:pos(0, 0); A:append(style); A:draw_start() end
local function rrect_o(x0, y0, x1, y1, r, t, style)
  A:new_event(); A:pos(0, 0); A:append(style); A:draw_start()
  A:round_rect_cw(x0, y0, x1, y1, r)
  A:round_rect_ccw(x0 + t, y0 + t, x1 - t, y1 - t, math.max(0.1, r - t))
  A:draw_stop()
end
-- Every string drawn here can carry a torrent file name, an episode title or a subtitle name.
-- Braces and backslashes in one of those are ASS override syntax, not text: unescaped, a name
-- like "{\\fs60}Show" restyles the whole overlay and a stray "}" breaks the event. Escape at
-- the one door all text passes through, the same way the controls script's menu does.
local function ass_escape(str)
  return (tostring(str or ""):gsub("\\", "/"):gsub("[{}]", ""):gsub("%c", " "))
end
-- utf8_cut truncates to at most n bytes without splitting a multi-byte character: byte
-- truncation used to cut Arabic titles mid-character and draw replacement glyphs.
local function utf8_cut(str, n)
  if #str <= n then return str end
  local cut = n
  while cut > 0 do
    local b = str:byte(cut + 1)
    if not b or b < 0x80 or b >= 0xC0 then break end
    cut = cut - 1
  end
  return str:sub(1, cut)
end
local function text(x, y, size, style, str, align, opts)
  A:new_event(); A:pos(x, y)
  A:append(string.format("{\\an%d\\fs%s\\fn%s\\bord0\\shad0%s}", align or 7, size, FONT, opts or "") .. style .. ass_escape(str))
end
local function vtext(x, y, size, style, str, align, opts)
  A:new_event(); A:pos(x, y)
  A:append(string.format("{\\an%d\\fs%s\\fn%s\\bord1.5\\3c&H000000&\\3a&H78&\\shad0%s}", align or 7, size, FONT, opts or "") .. style .. ass_escape(str))
end
local function circle(cx, cy, r, style, seg)
  seg = seg or 20
  poly(style); A:move_to(cx + r, cy)
  for i = 1, seg do
    local a = i * math.pi * 2 / seg
    A:line_to(cx + r * math.cos(a), cy + r * math.sin(a))
  end
  A:draw_stop()
end
local function ring(cx, cy, ro, ri, style, a0, a1, seg)
  seg = seg or 24
  poly(style); A:move_to(cx + ro * math.cos(a0), cy + ro * math.sin(a0))
  for i = 1, seg do local a = a0 + (a1 - a0) * i / seg; A:line_to(cx + ro * math.cos(a), cy + ro * math.sin(a)) end
  for i = seg, 0, -1 do local a = a0 + (a1 - a0) * i / seg; A:line_to(cx + ri * math.cos(a), cy + ri * math.sin(a)) end
  A:draw_stop()
end
-- multi-stop vertical alpha gradient; stops = {{pos0-1, alpha},...}
local function vgrad(x0, y0, x1, y1, rgb, stops, n)
  local function alpha_at(t)
    for i = 1, #stops - 1 do
      local p0, a0 = stops[i][1], stops[i][2]
      local p1, a1 = stops[i + 1][1], stops[i + 1][2]
      if t >= p0 and t <= p1 then return a0 + (a1 - a0) * (t - p0) / math.max(1e-6, p1 - p0) end
    end
    return stops[#stops][2]
  end
  for i = 0, n - 1 do
    local ya = math.floor(y0 + (y1 - y0) * i / n + 0.5)
    local yb = math.floor(y0 + (y1 - y0) * (i + 1) / n + 0.5)
    if yb > ya then rect(x0, ya, x1, yb, fill(rgb, 255 - math.floor(alpha_at(i / (n - 1)) + 0.5))) end -- stops are opacity, ASS alpha is inverted
  end
end
-- vgrad clipped to a rounded-rect silhouette (plain vgrad strips poke square corners out of rounded thumbs)
local function vgrad_r(x0, y0, x1, y1, r, rgb, stops, n)
  local function alpha_at(t)
    for i = 1, #stops - 1 do
      local p0, a0 = stops[i][1], stops[i][2]
      local p1, a1 = stops[i + 1][1], stops[i + 1][2]
      if t >= p0 and t <= p1 then return a0 + (a1 - a0) * (t - p0) / math.max(1e-6, p1 - p0) end
    end
    return stops[#stops][2]
  end
  for i = 0, n - 1 do
    local ya = math.floor(y0 + (y1 - y0) * i / n + 0.5)
    local yb = math.floor(y0 + (y1 - y0) * (i + 1) / n + 0.5)
    if yb > ya then
      local xa, xb = x0, x1
      local yc = ya + 0.5
      local function chord(dy)
        local d = r - dy
        return math.sqrt(math.max(0, r * r - d * d))
      end
      if yc < y0 + r then
        local c = chord(yc - y0)
        xa, xb = x0 + r - c, x1 - r + c
      elseif yc > y1 - r then
        local c = chord(y1 - yc)
        xa, xb = x0 + r - c, x1 - r + c
      end
      rect(xa, ya, xb, yb, fill(rgb, 255 - math.floor(alpha_at(i / (n - 1)) + 0.5))) -- stops are opacity, ASS alpha is inverted
    end
  end
end
-- stroke a polyline (flat coords) with round joints
local function stroke(pts, t, style, closed)
  local n = math.floor(#pts / 2)
  local function P(i) return pts[2*i-1], pts[2*i] end
  for i = 1, n - 1 do
    local x0, y0 = P(i); local x1, y1 = P(i + 1)
    local dx, dy = x1 - x0, y1 - y0
    local len = math.sqrt(dx*dx + dy*dy)
    if len > 0.01 then
      local px, py = -dy/len * t/2, dx/len * t/2
      poly(style)
      A:move_to(x0+px, y0+py); A:line_to(x1+px, y1+py); A:line_to(x1-px, y1-py); A:line_to(x0-px, y0-py)
      A:draw_stop()
    end
    circle(x1, y1, t/2, style, 8)
  end
  local fx, fy = P(1)
  circle(fx, fy, t/2, style, 8)
  if closed and n > 2 then
    local pts2 = {pts[#pts-1], pts[#pts], fx, fy}
    local dx, dy = fx - pts[#pts-1], fy - pts[#pts]
    local len = math.sqrt(dx*dx + dy*dy)
    if len > 0.01 then
      local px, py = -dy/len * t/2, dx/len * t/2
      poly(style)
      A:move_to(pts2[1]+px, pts2[2]+py); A:line_to(pts2[3]+px, pts2[4]+py); A:line_to(pts2[3]-px, pts2[4]-py); A:line_to(pts2[1]-px, pts2[2]-py)
      A:draw_stop()
    end
  end
end
local function arcpts(cx, cy, r, a0, a1, steps)
  local p = {}
  for i = 0, steps do
    local a = math.rad(a0 + (a1 - a0) * i / steps)
    p[#p+1] = cx + r * math.cos(a); p[#p+1] = cy + r * math.sin(a)
  end
  return p
end

-- icons: exact SVG paths from the design export (24x24, stroke 1.6, round caps)
local function PL(...) return {pts = {...}} end
local function CL(...) return {pts = {...}, closed = true} end
local function AR(cxp, cyp, r, a0, a1) return {pts = arcpts(cxp, cyp, r, a0, a1, 22)} end
local function CIR(cxp, cyp, r) return {pts = arcpts(cxp, cyp, r, 0, 360, 26), closed = true} end
local ICONS = {
  back  = {PL(19,12, 5,12), PL(11,6, 5,12, 11,18)},
  restore = {PL(9,4, 9,9, 4,9), PL(15,4, 15,9, 20,9), PL(9,20, 9,15, 4,15), PL(15,20, 15,15, 20,15)},
  full  = {PL(4,9, 4,4, 9,4), PL(20,9, 20,4, 15,4), PL(4,15, 4,20, 9,20), PL(20,15, 20,20, 15,20)},
  pause = {PL(8.5,5, 8.5,19), PL(15.5,5, 15.5,19)},
  play  = {CL(8,5.5, 19,12, 8,18.5)},
  next  = {CL(6,5.5, 15,12, 6,18.5), PL(19,5, 19,19)},
  vol   = {CL(4,9.5, 7.5,9.5, 12,6, 12,18, 7.5,14.5, 4,14.5), AR(15,12, 3.6, -55, 55), AR(15,12, 6.4, -48, 48)},
  subs  = {AR(0,0,0,0,0)}, -- placeholder replaced below
  audio = {PL(4,10, 4,14), PL(8,6, 8,18), PL(12,3.5, 12,20.5), PL(16,7, 16,17), PL(20,10, 20,14)},
  speed = {AR(12,17, 8, 180, 360), PL(12,17, 16,12)},
  aspect= {PL(0,0)},
  more  = {PL(5,12, 5.01,12), PL(12,12, 12.01,12), PL(19,12, 19.01,12)},
  minus = {PL(6,12, 18,12)},
  plus  = {PL(12,6, 12,18), PL(6,12, 18,12)},
  camera= {CL(4,8, 7,8, 8.5,6, 15.5,6, 17,8, 20,8, 20,19, 4,19), CIR(12,13.3, 3.2)},
  pin   = {CL(9,4, 15,4, 14,10, 17,13, 7,13, 10,10), PL(12,13, 12,20)},
  info  = {CIR(12,12, 9), PL(12,11, 12,16), PL(12,7.9, 12.01,7.9)},
  download = {PL(12,4, 12,15), PL(7,11, 12,16, 17,11), PL(5,20, 19,20)},
  gear  = {CIR(12,12, 3.5), PL(12,3, 12,6), PL(12,18, 12,21), PL(3,12, 6,12), PL(18,12, 21,12),
           PL(5.6,5.6, 7.7,7.7), PL(16.3,16.3, 18.4,18.4), PL(18.4,5.6, 16.3,7.7), PL(7.7,16.3, 5.6,18.4)},
  back5 = {AR(12,12.5, 7.5, 180, -90), PL(12,5, 8,5), PL(11,2, 8,5, 11,8)},
  fwd5  = {AR(12,12.5, 7.5, 0, 270), PL(12,5, 16,5), PL(13,2, 16,5, 13,8)},
  chevl = {PL(14.5,6, 8.5,12, 14.5,18)},
  chevr = {PL(9.5,6, 15.5,12, 9.5,18)},
}
local function icon_draw(name, cx, cy, s, style)
  if name == "subs" then
    local k = s / 24
    rrect_o(cx - 9*k, cy - 7*k, cx + 9*k, cy + 7*k, 2.5*k, 1.6*k, style)
    local function ln(x0, x1, yy)
      stroke({cx + (x0-12)*k, cy + (yy-12)*k, cx + (x1-12)*k, cy + (yy-12)*k}, 1.6*k, style)
    end
    ln(7, 11, 11); ln(13, 17, 11); ln(7, 10, 15); ln(13, 17, 15)
    return
  end
  if name == "aspect" then
    local k = s / 24
    rrect_o(cx - 9*k, cy - 6*k, cx + 9*k, cy + 6*k, 2*k, 1.6*k, style)
    rrect_o(cx - 4*k, cy - 2*k, cx + 4*k, cy + 2*k, 0.5*k, 1.6*k, style)
    return
  end
  if name == "lock" or name == "unlock" then
    local k = s / 24
    rrect_o(cx - 6*k, cy - 1*k, cx + 6*k, cy + 8*k, 1*k, 1.6*k, style)
    stroke({cx - 3.5*k, cy - 1*k, cx - 3.5*k, cy - 4*k}, 1.6*k, style)
    stroke(arcpts(cx, cy - 4*k, 3.5*k, 180, name == "lock" and 360 or 340, 14), 1.6*k, style)
    if name == "lock" then stroke({cx + 3.5*k, cy - 4*k, cx + 3.5*k, cy - 1*k}, 1.6*k, style) end
    stroke({cx, cy + 3*k, cx, cy + 5*k}, 1.6*k, style)
    return
  end
  local def = ICONS[name]
  if not def then return end
  local k = s / 24
  local t = 1.6 * k
  for _, pl in ipairs(def) do
    local pts = {}
    for i = 1, #pl.pts, 2 do
      pts[#pts+1] = cx + (pl.pts[i] - 12) * k
      pts[#pts+1] = cy + (pl.pts[i+1] - 12) * k
    end
    stroke(pts, t, style, pl.closed)
  end
  if name == "back5" or name == "fwd5" then
    text(cx, cy + 3.2*k, 8.5*k, style, "5", 5, "\\b1")
  end
end

-- helpers -----------------------------------------------------------------
local function fmt_time(t)
  if not t or t < 0 then return "--:--" end
  t = math.floor(t)
  local h = math.floor(t / 3600); local m = math.floor((t % 3600) / 60); local s = t % 60
  local hh = h == 0 and "00" or tostring(h)
  return string.format("%s:%02d:%02d", hh, m, s)
end
local function add_hit(x0, y0, x1, y1, id) state.hit[#state.hit + 1] = {x0, y0, x1, y1, id} end
local function prop(n, d) local v = mp.get_property(n); if v == nil then return d end return v end
local function propn(n, d) local v = mp.get_property_number(n); if v == nil then return d end return v end

-- data --------------------------------------------------------------------
local function audio_tracks()
  local out = {}
  for _, t in ipairs(mp.get_property_native("track-list") or {}) do
    if t.type == "audio" then
      local name = t.title or (t.lang and t.lang:upper()) or ("Track " .. t.id)
      local sub = t.codec or "audio"
      local ch = t["demux-channels"]
      if ch then sub = sub .. "    " .. ch end
      out[#out + 1] = {id = t.id, name = name, sub = sub, sel = t.selected}
    end
  end
  if state.demo and #out == 0 then
    out = {
      {id = 1, name = "English", sub = "E-AC3 · 5.1 surround", sel = true},
      {id = 2, name = "English commentary", sub = "AAC · 2.0 stereo"},
      {id = 3, name = "Arabic", sub = "AC3 · 5.1 surround"},
      {id = 4, name = "French", sub = "DTS · 5.1 surround"},
    }
  end
  return out
end
local function embedded_subs()
  local out = {}
  for _, t in ipairs(mp.get_property_native("track-list") or {}) do
    if t.type == "sub" and not t.external then
      out[#out + 1] = {id = t.id, name = t.title or sub_lang_name(t.lang) or ("Track " .. t.id), sel = t.selected}
    end
  end
  -- Tracks in the user's own languages first, then A-Z, so Arabic is never buried in a long list.
  local rank = {}
  for i, lg in ipairs(state.user_langs) do rank[lg] = i end
  table.sort(out, function(a, b)
    local ra, rb = rank[a.name] or 999, rank[b.name] or 999
    if ra ~= rb then return ra < rb end
    return a.name < b.name
  end)
  return out
end

-- loaded_subs lists the online subtitles Sail downloaded and added for this video (external tracks).
local function loaded_subs()
  local out = {}
  for _, t in ipairs(mp.get_property_native("track-list") or {}) do
    if t.type == "sub" and t.external then
      out[#out + 1] = {id = t.id, name = t.title or sub_lang_name(t.lang) or ("Track " .. t.id),
                       lang = sub_lang_name(t.lang) or "", sel = t.selected}
    end
  end
  return out
end
local function variant_rows()
  local g = state.sub_sel_group
  if g == "embedded" then
    local rows = {}
    for _, t in ipairs(embedded_subs()) do rows[#rows+1] = {name = t.name, note = "Embedded", fmt = "", id = t.id, kind = "emb"} end
    if state.demo and #rows == 0 then
      rows = {{name = "English", note = "Embedded", fmt = "", kind = "emb", id = 1},
              {name = "Arabic (forced)", note = "Embedded", fmt = "", kind = "emb", id = 2}}
    end
    return rows
  elseif g == "loaded" then
    local rows = {}
    for _, t in ipairs(loaded_subs()) do rows[#rows+1] = {name = t.name, note = "Online subtitle", fmt = "", id = t.id, kind = "ext"} end
    if state.demo and #rows == 0 then
      rows = {{name = "Online - Arabic (SubDL)", note = "Online subtitle", fmt = "", kind = "ext", id = 63}}
    end
    return rows
  elseif g == "torrent" then
    local rows = {}
    for _, f in ipairs(state.torrent_files) do rows[#rows+1] = {name = f.lang ~= "" and f.lang or f.name, note = f.name, fmt = f.fmt or "SRT", kind = "tor", id = f.idx or f.name} end
    return rows
  else
    local lang = state.user_langs[state.sub_sel_lang]
    local rows = {}
    for _, t in ipairs(loaded_subs()) do
      if t.lang == lang then rows[#rows+1] = {name = t.name, note = "Loaded, pick to show", fmt = "", kind = "ext", id = t.id} end
    end
    for _, f in ipairs(state.torrent_files) do
      if f.lang == lang then rows[#rows+1] = {name = f.name, note = "From the torrent", fmt = f.fmt or "SRT", kind = "tor", id = f.idx or f.name} end
    end
    -- One row per result Sail found for this language, best match first. A result with no name is not shown:
    -- a row nobody can read is worse than no row.
    for _, v in ipairs(state.online[lang] or {}) do
      if v.name and v.name ~= "" then
        rows[#rows+1] = {name = v.name, note = v.note, fmt = v.fmt, kind = "net", id = v.id or v.name}
      end
    end
    if #rows == 0 and state.sub_note == "searching" then
      rows[#rows+1] = {name = "Searching online subtitles...", note = "", fmt = "", kind = "info", id = 0}
    elseif #rows == 0 and (state.sub_note == "none" or state.sub_note == "done") then
      rows[#rows+1] = {name = "Nothing found online for this language", note = "", fmt = "", kind = "info", id = 0}
    elseif #rows == 0 and state.sub_note == "unreachable" then
      rows[#rows+1] = {name = "The subtitle service could not be reached - press U to search again", note = "", fmt = "", kind = "info", id = 0}
    elseif #rows == 0 and state.sub_note == "error" then
      rows[#rows+1] = {name = "The subtitle search failed - check the keys in Sail Settings", note = "", fmt = "", kind = "info", id = 0}
    end
    if #state.user_langs == 1 then
      rows[#rows+1] = {name = "Only one subtitle language is set. Add more in Torrent settings.", note = "", fmt = "", kind = "info", id = 0}
    end
    return rows
  end
end

-- layout (design space 1000x562 scaled by s) --------------------------------
local L = {}
local function layout()
  local w, h = osd_dims()
  local s = math.max(0.5, h / 562)
  L = {w = w, h = h, s = s}
  L.seek_cy = h - math.floor(78 * s)     -- seek track center (562-16-44-4-14=484 -> 78 from bottom)
  L.row_cy = h - math.floor(38 * s)      -- button row center (524)
  L.seek_x0 = math.floor(108 * s)
  L.seek_x1 = w - math.floor(108 * s)
end
local function header(x, y, str)
  text(x, y, 12 * L.s, txc(C.muted), str:upper(), 7, "\\fsp1.4")
end
local function badge(rx, cy, str)
  local w = #str * 7.4 * L.s + 16 * L.s
  rrect(rx - w, cy - 10 * L.s, rx, cy + 10 * L.s, 6 * L.s, fill("FFFFFF", 0xE6))
  text(rx - w/2, cy - 0.5 * L.s, 11 * L.s, txc("DED0C5"), str, 5, "\\b1\\fsp0.5")
  return w
end
local function row2(x0, x1, y, name, sub, o)
  o = o or {}
  local rh = 48 * L.s
  if o.sel then rrect(x0, y, x1, y + rh, 12 * L.s, fill(C.mint, 0xE0))
  elseif o.hov then rrect(x0, y, x1, y + rh, 12 * L.s, fill("FFFFFF", 0xE4)) end
  local ncol = o.sel and C.mint or C.text
  -- A long result name is cut to one line with an ellipsis and clipped to its own row and column: it used to run
  -- past the column, over the SETTINGS column and over the rows beside it, which made a long list unreadable.
  -- The chip at the end of the row takes its own width out of the line first, so the name is shortened to make
  -- room for it: the chip used to be drawn straight over the name, across the text, which hid both.
  local badge_w = 0
  if o.badge then badge_w = #o.badge * 7.4 * L.s + 16 * L.s + 8 * L.s end
  local sel_w = o.sel and 18 * L.s or 0
  local textw = x1 - x0 - 28 * L.s - badge_w - sel_w
  local maxc = math.max(4, math.floor(textw / (7.2 * L.s)))
  local function fit(str)
    if type(str) ~= "string" or #str <= maxc then return str end
    return utf8_cut(str, maxc - 3) .. "..."
  end
  local clip = string.format("\\clip(%d,%d,%d,%d)", math.floor(x0), math.floor(y), math.floor(x1), math.floor(y + rh))
  -- A name that does not fit scrolls inside its own row while the pointer rests on it, so the whole text can be
  -- read at any width instead of only its beginning. The line is clipped to the row, so the travel stays inside
  -- the column and never runs over the next one.
  local shown = fit(name)
  local xoff = 0
  if shown ~= name and o.hov then
    local span = (x1 - x0) - 28 * L.s
    local travel = #name * 7.2 * L.s - span + 24 * L.s
    if travel > 0 then
      local gap = 40 * L.s
      local t = (mp.get_time() - (state.scroll_t0 or mp.get_time())) * 55 * L.s
      xoff = -((t) % (travel + gap))
      shown = name
      state.scroll_on = true
    end
  end
  if sub then
    text(x0 + 14 * L.s + xoff, y + 11 * L.s, 15 * L.s, txc(ncol), shown, 7, clip)
    text(x0 + 14 * L.s, y + 29 * L.s, 12.5 * L.s, txc(C.muted), fit(sub), 7, clip)
  else
    text(x0 + 14 * L.s + xoff, y + 16 * L.s, 15 * L.s, txc(ncol), shown, 7, clip)
  end
  local rx = x1 - 14 * L.s
  if o.sel then circle(rx - 5 * L.s, y + rh/2, 4.5 * L.s, fill(C.mint), 14); rx = rx - 18 * L.s end
  if o.badge then badge(rx, y + rh/2, o.badge) end
  if o.id then add_hit(x0, y, x1, y + rh, o.id) end
  return rh
end
local function panel(x0, y0, x1, y1)
  rrect(x0, y0 + 8 * L.s, x1, y1 + 10 * L.s, 20 * L.s, fill("000000", 0x80))
  rrect(x0, y0, x1, y1, 20 * L.s, fill(C.panel, 0x08))
  rrect_o(x0, y0, x1, y1, 20 * L.s, 1, fill("FFFFFF", 0xEB))
  add_hit(x0, y0, x1, y1, "panel")
end
local function stepper(x0, x1, y, label, value, idminus, idplus)
  local s = L.s
  text(x0 + 6 * s, y, 13 * s, txc(C.muted), label, 7)
  local py = y + 19 * s
  local ph = 52 * s
  rrect(x0, py, x1, py + ph, 26 * s, fill("FFFFFF", 0xEE))
  local cr = 19 * s
  local bcy = py + ph / 2
  circle(x0 + 7*s + cr, bcy, cr, fill("FFFFFF", 0xE9), 22)
  icon_draw("minus", x0 + 7*s + cr, bcy, 20 * s, fill(C.text))
  add_hit(x0, py, x0 + 14*s + 2*cr, py + ph, idminus)
  circle(x1 - 7*s - cr, bcy, cr, fill("FFFFFF", 0xE9), 22)
  icon_draw("plus", x1 - 7*s - cr, bcy, 20 * s, fill(C.text))
  add_hit(x1 - 14*s - 2*cr, py, x1, py + ph, idplus)
  text((x0+x1)/2, bcy - 1 * s, 16 * s, txc(C.text), value, 5, "\\b1")
  return py + ph
end

local function panel_subs()
  local s = L.s
  local x0, x1 = 100 * s, L.w - 20 * s
  local y1 = L.h - 112 * s
  local pad = 10 * s
  local c1x, c2x, c3x = x0 + pad, x0 + pad + 250 * s, x0 + pad + 600 * s
  local c1w, c2w, c3w = 250 * s, 350 * s, 260 * s
  -- The panel has one fixed size however many tracks there are; long lists scroll inside their column.
  local VIS = PANEL_VIS
  local rows = {}
  rows[#rows+1] = {name = "Off", group = "off"}
  local emb = embedded_subs()
  local embn = state.demo and math.max(#emb, 2) or #emb
  if embn > 0 then rows[#rows+1] = {name = "Embedded", sub = embn .. " tracks in video", group = "embedded"} end
  local ldn = #loaded_subs()
  if state.demo then ldn = math.max(ldn, 1) end
  if ldn > 0 then rows[#rows+1] = {name = "Loaded", sub = ldn .. (ldn == 1 and " online subtitle" or " online subtitles"), group = "loaded"} end
  if #state.torrent_files > 0 then
    rows[#rows+1] = {name = "From the torrent", sub = (#state.torrent_files) .. (#state.torrent_files == 1 and " file" or " files"), group = "torrent"}
  end
  for i, lg in ipairs(state.user_langs) do rows[#rows+1] = {name = lg, group = "lang", lang_i = i} end
  local vrows = variant_rows()
  local rh = 48 * s
  local hgt = VIS * rh + 34 * s + 2 * pad
  local set_h = 34 * s + 3 * (19 * s + 52 * s + 12 * s) + 2 * pad
  hgt = math.max(hgt, set_h)
  local y0 = y1 - hgt
  panel(x0, y0, x1, y1)
  L.sub_panel = {x0, y0, x1, y1, c2x, c3x}
  rect(c2x - 1, y0 + 14 * s, c2x, y1 - 14 * s, fill("FFFFFF", 0xEB))
  rect(c3x - 1, y0 + 14 * s, c3x, y1 - 14 * s, fill("FFFFFF", 0xEB))
  local lang = state.user_langs[state.sub_sel_lang] or ""
  header(c1x + 14 * s, y0 + pad + 10 * s, "Languages")
  header(c2x + 20 * s, y0 + pad + 10 * s, state.sub_sel_group == "lang" and lang ~= "" and ("Variants    " .. lang) or "Variants")
  header(c3x + 20 * s, y0 + pad + 10 * s, "Settings")
  -- close button
  local kx, ky = x1 - 24 * s, y0 + 22 * s
  local hov = state.hover_id == "pclose"
  if hov then circle(kx, ky, 11 * s, fill("FFFFFF", 0xD8), 18) end
  stroke({kx - 5 * s, ky - 5 * s, kx + 5 * s, ky + 5 * s}, 1.8 * s, fill(C.text))
  stroke({kx - 5 * s, ky + 5 * s, kx + 5 * s, ky - 5 * s}, 1.8 * s, fill(C.text))
  add_hit(kx - 13 * s, ky - 13 * s, kx + 13 * s, ky + 13 * s, "pclose")
  -- scrollable columns: only the visible window of rows is drawn
  local ytop, ybot = y0 + pad + 34 * s, y1 - pad
  local function draw_col(list, cx, cw, scroll, draw_row)
    local maxs = math.max(0, #list - VIS)
    scroll = math.max(0, math.min(scroll, maxs))
    local y = ytop
    for i = scroll + 1, math.min(#list, scroll + VIS) do
      draw_row(list[i], i, cx, cw, y)
      y = y + rh
    end
    if maxs > 0 then
      local th = math.max(18 * s, (ybot - ytop) * VIS / #list)
      local ty = ytop + (ybot - ytop - th) * (scroll / maxs)
      rrect(cx + cw + 2 * s, ty, cx + cw + 5 * s, ty + th, 2.5 * s, fill("FFFFFF", 0xC8))
    end
    return scroll
  end
  state.sub_scroll.lang = draw_col(rows, c1x + 6 * s, c1w - 18 * s, state.sub_scroll.lang, function(r, i, cx, cw, y)
    local sel = (r.group == "off" and state.sub_sel_group == "off")
      or (r.group == "embedded" and state.sub_sel_group == "embedded")
      or (r.group == "loaded" and state.sub_sel_group == "loaded")
      or (r.group == "torrent" and state.sub_sel_group == "torrent")
      or (r.group == "lang" and state.sub_sel_group == "lang" and r.lang_i == state.sub_sel_lang)
    row2(cx, cx + cw, y, r.name, r.sub, {sel = sel, hov = state.hover_id == ("slang:" .. r.group .. ":" .. (r.lang_i or 0)), id = "slang:" .. r.group .. ":" .. (r.lang_i or 0)})
  end)
  state.sub_scroll.var = draw_col(vrows, c2x + 12 * s, c2w - 24 * s, state.sub_scroll.var, function(v, i, cx, cw, y)
    row2(cx, cx + cw, y, v.name, v.note, {sel = i == state.sub_sel_variant, hov = state.hover_id == ("svar:" .. i), badge = v.fmt ~= "" and v.fmt or nil, id = v.kind ~= "info" and ("svar:" .. i) or nil})
  end)
  local sx0, sx1 = c3x + 12 * s, x1 - pad - 8 * s
  local sy = y0 + pad + 34 * s
  sy = stepper(sx0, sx1, sy + 12 * s, "Delay", string.format("%.1f s", state.sub_delay), "sdel:-", "sdel:+") + 12 * s
  sy = stepper(sx0, sx1, sy, "Size", string.format("%d%%", math.floor(state.sub_scale * 100 + 0.5)), "ssiz:-", "ssiz:+") + 12 * s
  sy = stepper(sx0, sx1, sy, "Vertical position", string.format("%d%%", math.floor(state.sub_base + 0.5)), "spos:-", "spos:+")
end

local function panel_audio()
  local s = L.s
  local tracks = audio_tracks()
  local x1 = L.w - 172 * s
  local x0 = x1 - 420 * s
  local y1 = L.h - 112 * s
  local y0 = y1 - (#tracks * 48 * s + 20 * s)
  panel(x0, y0, x1, y1)
  local y = y0 + 10 * s
  for _, t in ipairs(tracks) do
    y = y + row2(x0 + 10 * s, x1 - 10 * s, y, t.name, t.sub, {sel = t.sel, id = "aid:" .. t.id})
  end
end

local function panel_speed()
  local s = L.s
  local x1 = L.w - 124 * s
  local x0 = x1 - 440 * s
  local y1 = L.h - 112 * s
  local y0 = y1 - 232 * s
  panel(x0, y0, x1, y1)
  local spd = propn("speed", 1)
  text((x0+x1)/2, y0 + 58 * s, 52 * s, txc(C.mint), string.format("%.2fx", spd), 5, "\\b1")
  local ry = y0 + 118 * s
  local cr = 19 * s
  circle(x0 + 24*s + cr, ry, cr, fill("FFFFFF", 0xE9), 22)
  icon_draw("minus", x0 + 24*s + cr, ry, 20 * s, fill(C.text))
  add_hit(x0 + 10 * s, ry - cr, x0 + 38*s + 2*cr, ry + cr, "spd:-")
  circle(x1 - 24*s - cr, ry, cr, fill("FFFFFF", 0xE9), 22)
  icon_draw("plus", x1 - 24*s - cr, ry, 20 * s, fill(C.text))
  add_hit(x1 - 38*s - 2*cr, ry - cr, x1 - 10 * s, ry + cr, "spd:+")
  local tx0, tx1 = x0 + 24*s + 2*cr + 16*s, x1 - 24*s - 2*cr - 16*s
  local th = math.max(3, 4 * s)
  rrect(tx0, ry - th/2, tx1, ry + th/2, th/2, fill("FFFFFF", 0xD6))
  local f = math.max(0, math.min(1, (spd - 0.25) / 2.75))
  if f > 0 then rrect(tx0, ry - th/2, tx0 + (tx1-tx0)*f, ry + th/2, th/2, fill(C.mint)) end
  local kx = tx0 + (tx1-tx0)*f
  circle(kx, ry, 11 * s, fill(C.mint, 0xDE), 18)
  circle(kx, ry, 7 * s, fill(C.mint), 18)
  add_hit(tx0, ry - 14 * s, tx1, ry + 14 * s, "spd:slide")
  local chips = {"0.5", "0.75", "1.0", "1.25", "1.5", "2.0"}
  local chh, cgap = 44 * s, 8 * s
  local chw = (x1 - x0 - 20*s - 28*s - 5 * cgap) / 6
  local cx = x0 + 10*s + 14*s
  local cy = y0 + 160 * s
  for _, v in ipairs(chips) do
    local act = math.abs(spd - tonumber(v)) < 0.001
    rrect(cx, cy, cx + chw, cy + chh, 22 * s, act and fill(C.mint) or fill("FFFFFF", 0xEB))
    text(cx + chw/2, cy + chh/2, 15 * s, txc(act and C.chiptx or C.text), v, 5, "\\b1")
    add_hit(cx, cy, cx + chw, cy + chh, "spd:set:" .. v)
    cx = cx + chw + cgap
  end
end

local function panel_aspect()
  local s = L.s
  local ar = propn("video-params/aspect", 2.39)
  local rows = {
    {name = "Auto", sub = string.format("Original %.2f:1", ar), id = "ar:auto"},
    {name = "16:9", id = "ar:16:9"},
    {name = "4:3", id = "ar:4:3"},
    {name = "21:9", id = "ar:21:9"},
    {name = "1:1", id = "ar:1:1"},
    {name = "Fill", sub = "Crop to fit screen", id = "ar:fill"},
  }
  local x1 = L.w - 76 * s
  local x0 = x1 - 340 * s
  local y1 = L.h - 112 * s
  local y0 = y1 - (#rows * 48 * s + 20 * s)
  panel(x0, y0, x1, y1)
  local y = y0 + 10 * s
  for i, r in ipairs(rows) do
    y = y + row2(x0 + 10 * s, x1 - 10 * s, y, r.name, r.sub, {sel = i == state.aspect_sel, id = r.id .. ":" .. i})
  end
end

local function panel_more()
  local s = L.s
  local rows = {
    {icon = "camera", name = "Screenshot", key = "S", id = "more:shot"},
    {icon = "pin", name = "Always on top", key = "T", id = "more:ontop"},
    {icon = "info", name = "Video info", key = "I", id = "more:vinfo"},
    {icon = "download", name = "Stream and download info", id = "more:sinfo"},
  }
  local x1 = L.w - 28 * s
  local x0 = x1 - 380 * s
  local y1 = L.h - 112 * s
  local y0 = y1 - (#rows * 48 * s + 20 * s)
  panel(x0, y0, x1, y1)
  local y = y0 + 10 * s
  for _, r in ipairs(rows) do
    icon_draw(r.icon, x0 + 10*s + 24 * s, y + 24 * s, 20 * s, fill(C.text))
    text(x0 + 10*s + 44 * s, y + 16 * s, 15 * s, txc(C.text), r.name, 7)
    if r.key then badge(x1 - 10*s - 14 * s, y + 24 * s, r.key) end
    add_hit(x0 + 10 * s, y, x1 - 10 * s, y + 48 * s, r.id)
    y = y + 48 * s
  end
end

-- hover-card frames ------------------------------------------------------------
-- Sail captures one real frame of each fully downloaded sibling video as raw BGRA pixels next to this
-- script and names the files in sail-pn.json. mpv only takes raw pixels for an overlay, so the card
-- resamples the frame into its own thumbnail rect when the card opens; anything missing keeps the drawn
-- placeholder underneath.
local THUMB_ID = 62
-- The reader that fills state.pn from sail-pn.json is defined further down with the other file readers; a card
-- that opens re-reads the whole file through it (see refresh_thumb_paths).
local read_prevnext
-- the frame's sidecar is a tiny {"w":,"h":} object; parse it by hand where mp.utils is missing (mpv < 0.36)
local function parse_meta(raw)
  if utils and utils.parse_json then
    local t = parsejson(raw)
    if type(t) == "table" then return t end
  end
  local w = raw:match('"w"%s*:%s*(%d+)')
  local h = raw:match('"h"%s*:%s*(%d+)')
  if w and h then return {w = tonumber(w), h = tonumber(h)} end
end
local function thumb_remove()
  if state.thumb_key then
    pcall(function() mp.commandv("overlay-remove", THUMB_ID) end)
    state.thumb_key = nil
  end
end
local function thumb_place(which, tx0, ty0, tx1, ty1)
  -- The card's own side only: a Previous card with no picture of its own used to borrow the Next one's frame.
  local path = (which == "prev") and state.pn.prev_thumb or state.pn.next_thumb
  if which == "prev" then path = state.pn.prev_thumb else path = state.pn.next_thumb end
  if not path or path == "" then thumb_remove() return end
  local tw, th = math.floor(tx1 - tx0 + 0.5), math.floor(ty1 - ty0 + 0.5)
  if tw < 8 or th < 8 then thumb_remove() return end
  local ix, iy = math.floor(tx0 + 0.5), math.floor(ty0 + 0.5)
  local key = which .. "|" .. path .. "|" .. tw .. "x" .. th .. "@" .. ix .. "," .. iy
  if state.thumb_key == key then return end
  local mf = io.open(path:gsub("%.bgra$", "") .. ".json", "rb")
  local mraw = mf and mf:read("*a"); if mf then mf:close() end
  local meta = mraw and parse_meta(mraw) or nil
  local sw = meta and tonumber(meta.w) or nil
  local sh = meta and tonumber(meta.h) or nil
  if not sw or not sh or sw < 1 or sh < 1 then thumb_remove() return end
  local bf = io.open(path, "rb")
  local pix = bf and bf:read("*a"); if bf then bf:close() end
  if not pix or #pix < sw * sh * 4 then thumb_remove() return end
  -- nearest-neighbour resample into the card rect, corners rounded like the placeholder under it
  local r = math.floor(12 * (L.s or 1) + 0.5)
  if r < 2 then r = 2 end
  local rows = {}
  for y = 0, th - 1 do
    local sy = math.floor(y * sh / th)
    if sy > sh - 1 then sy = sh - 1 end
    local row = {}
    local n = 0
    for x = 0, tw - 1 do
      local sx = math.floor(x * sw / tw)
      if sx > sw - 1 then sx = sw - 1 end
      local o = (sy * sw + sx) * 4
      local a = 255
      local cx, cy
      if x < r and y < r then cx, cy = x + 0.5 - r, y + 0.5 - r
      elseif x >= tw - r and y < r then cx, cy = x + 0.5 - (tw - r), y + 0.5 - r
      elseif x < r and y >= th - r then cx, cy = x + 0.5 - r, y + 0.5 - (th - r)
      elseif x >= tw - r and y >= th - r then cx, cy = x + 0.5 - (tw - r), y + 0.5 - (th - r) end
      if cx and (cx * cx + cy * cy) > r * r then a = 0 end
      n = n + 1
      -- raw bgra overlays composite premultiplied: transparent pixels must zero rgb too
      if a == 0 then
        row[n] = string.char(0, 0, 0, 0)
      else
        row[n] = string.char(pix:byte(o + 1), pix:byte(o + 2), pix:byte(o + 3), a)
      end
    end
    rows[#rows + 1] = table.concat(row)
  end
  local dir = saildir()
  local tmp = dir .. "/sail-thumb-card.bgra"
  local wf = io.open(tmp, "wb")
  if not wf then thumb_remove() return end
  wf:write(table.concat(rows)); wf:close()
  local ok = pcall(function()
    mp.commandv("overlay-add", THUMB_ID, ix, iy, tmp, "0", "bgra", tw, th, tw * 4)
  end)
  state.thumb_key = ok and key or nil
  if not ok then pcall(function() mp.commandv("overlay-remove", THUMB_ID) end) end
end
-- Sail may finish a capture, or move the stream to another episode, after the player already started, so a
-- card re-reads the whole file when it opens. It used to take only the frame paths and the episode text from the
-- newer file while the neighbour's name and its position stayed from the older one, and one card then described
-- two different episodes at once: "Next 2 of 8" beside episode 5's file and episode 2's label.
local function refresh_thumb_paths()
  if state.demo then return end
  if saildir() then read_prevnext() end
end

-- loading artwork: the title's wide background, dimmed, with its logo, composited into one
-- fullscreen raw-pixel overlay (mpv overlays only take raw pixels, so it is resampled here once
-- per path and window size). Drawn behind the spinner whenever the player is loading or buffering.
local ART_ID = 63
local function bgra_read(path)
  if not path or path == "" then return nil end
  local mf = io.open(path:gsub("%.bgra$", "") .. ".json", "rb")
  local mraw = mf and mf:read("*a"); if mf then mf:close() end
  local meta = mraw and parse_meta(mraw) or nil
  local sw, sh = meta and tonumber(meta.w) or nil, meta and tonumber(meta.h) or nil
  if not sw or not sh or sw < 1 or sh < 1 then return nil end
  local bf = io.open(path, "rb")
  local pix = bf and bf:read("*a"); if bf then bf:close() end
  if not pix or #pix < sw * sh * 4 then return nil end
  return {pix = pix, w = sw, h = sh}
end
local function busy_art_remove()
  if state.art_key then
    pcall(function() mp.commandv("overlay-remove", ART_ID) end)
    state.art_key = nil
    state.art_ok = false
  end
end
local function busy_art(w, h, s)
  local key = (state.pn.art_bg or "") .. "|" .. (state.pn.art_logo or "") .. "|" .. w .. "x" .. h
  if state.art_key == key then return state.art_ok end
  busy_art_remove()
  state.art_key = key
  state.art_ok = false
  local bg = bgra_read(state.pn.art_bg)
  if not bg then return false end
  local byte, char, floor = string.byte, string.char, math.floor
  local tw, th = w, h
  local scale = math.max(tw / bg.w, th / bg.h)
  local ox, oy = (bg.w * scale - tw) / 2, (bg.h * scale - th) / 2
  local bp = bg.pix
  -- transparent rounded hole where the ASS spinner and its text sit, so they show through
  local hx0 = floor(tw / 2 - 150 * s + 0.5)
  local hx1 = floor(tw / 2 + 150 * s + 0.5)
  local hy0 = floor(th / 2 - 26 * s - 18 * s + 0.5)
  local hy1 = floor(th / 2 + 26 * s + 56 * s + 0.5)
  local hr = floor(18 * s + 0.5)
  local logo = bgra_read(state.pn.art_logo)
  local lw, lh, lx, ly = 0, 0, 0, 0
  local lp = nil
  if logo then
    local lscale = math.min((tw * 0.44) / logo.w, (th * 0.22) / logo.h, 1.6)
    lw, lh = floor(logo.w * lscale + 0.5), floor(logo.h * lscale + 0.5)
    lx, ly = floor((tw - lw) / 2 + 0.5), floor(th * 0.5 - 46 * s - lh + 0.5)
    lp = logo.pix
  end
  local rows = {}
  for y = 0, th - 1 do
    local sy = floor((y + oy) / scale)
    if sy > bg.h - 1 then sy = bg.h - 1 end
    local in_ly = lp and y >= ly and y < ly + lh
    local lsy = 0
    if in_ly then lsy = floor((y - ly) / lh * logo.h); if lsy > logo.h - 1 then lsy = logo.h - 1 end end
    local row, n = {}, 0
    for x = 0, tw - 1 do
      local sx = floor((x + ox) / scale)
      if sx > bg.w - 1 then sx = bg.w - 1 end
      local o = (sy * bg.w + sx) * 4
      local b, g, r = byte(bp, o + 1, o + 3)
      b, g, r = b * 0.35, g * 0.35, r * 0.35
      if in_ly and x >= lx and x < lx + lw then
        local lsx = floor((x - lx) / lw * logo.w)
        if lsx > logo.w - 1 then lsx = logo.w - 1 end
        local lo = (lsy * logo.w + lsx) * 4
        local lb, lg, lr, la = byte(lp, lo + 1, lo + 4)
        if la > 0 then
          local f = la / 255
          local inv = 1 - f
          b = lb * f + b * inv
          g = lg * f + g * inv
          r = lr * f + r * inv
        end
      end
      local a = 255
      if x >= hx0 and x < hx1 and y >= hy0 and y < hy1 then
        -- raw bgra overlays composite premultiplied, so transparent pixels must zero rgb too
        a = 0
        b, g, r = 0, 0, 0
        local cx, cy
        if x < hx0 + hr and y < hy0 + hr then cx, cy = x + 0.5 - (hx0 + hr), y + 0.5 - (hy0 + hr)
        elseif x >= hx1 - hr and y < hy0 + hr then cx, cy = x + 0.5 - (hx1 - hr), y + 0.5 - (hy0 + hr)
        elseif x < hx0 + hr and y >= hy1 - hr then cx, cy = x + 0.5 - (hx0 + hr), y + 0.5 - (hy1 - hr)
        elseif x >= hx1 - hr and y >= hy1 - hr then cx, cy = x + 0.5 - (hx1 - hr), y + 0.5 - (hy1 - hr)
        end
        if cx and (cx * cx + cy * cy) > hr * hr then a = 255 end
      end
      n = n + 1
      row[n] = char(floor(b + 0.5), floor(g + 0.5), floor(r + 0.5), a)
    end
    rows[#rows + 1] = table.concat(row)
  end
  local dir = saildir()
  local tmp = dir .. "/sail-busy-art.bgra"
  local wf = io.open(tmp, "wb")
  if not wf then return false end
  wf:write(table.concat(rows)); wf:close()
  local ok = pcall(function()
    mp.commandv("overlay-add", ART_ID, 0, 0, tmp, "0", "bgra", tw, th, tw * 4)
  end)
  state.art_ok = ok and true or false
  if not ok then pcall(function() mp.commandv("overlay-remove", ART_ID) end) end
  return state.art_ok
end

-- loading / buffering / playback-error layer (drawn even while the controls are hidden)
local function draw_busy(w, h, s)
  local cx, cy = w / 2, h / 2
  if state.load_err then
    busy_art_remove()
    local pw, ph = 460 * s, 130 * s
    rrect(cx - pw/2, cy - ph/2, cx + pw/2, cy + ph/2, 18 * s, fill(C.panel, 0x10))
    text(cx, cy - 30 * s, 17 * s, txc(C.text), "Could not play this video", 5, "\\b1")
    if state.load_detail ~= "" then text(cx, cy - 4 * s, 13 * s, txc(C.muted), state.load_detail, 5) end
    text(cx, cy + 26 * s, 13 * s, txc(C.muted), "Close this window when you are ready", 5)
    return
  end
  -- artwork stands in only when the player has no frame to show (first load, a hop, a black
  -- frame); once video frames exist, loading and buffering keep the video and the spinner alone
  if state.no_frame and busy_art(w, h, s) then
    -- dark scrim card under the spinner; the artwork overlay has a matching transparent hole
    rrect(cx - 150 * s, cy - 44 * s, cx + 150 * s, cy + 82 * s, 18 * s, fill("000000", 0x38))
  else
    busy_art_remove()
  end
  local r, n = 26 * s, 20
  for i = 0, n - 1 do
    local a = (i / n) * 2 * math.pi
    local fade = ((i - state.spin) % n) / n
    local alpha = math.floor(0x20 + fade * 0xC0)
    stroke({cx + math.cos(a) * r, cy + math.sin(a) * r, cx + math.cos(a + 0.22) * r, cy + math.sin(a + 0.22) * r}, 3.2 * s, fill(C.mint, alpha))
  end
  text(cx, cy + r + 22 * s, 15 * s, txc(C.muted), state.buffering and "Buffering..." or "Loading...", 5)
end

-- render --------------------------------------------------------------------
local TOP_STOPS = {{0,217},{0.2,179},{0.45,117},{0.7,51},{0.88,15},{1,0}}
local BOT_STOPS = {{0,0},{0.08,13},{0.22,41},{0.42,97},{0.62,158},{0.82,209},{1,230}}
local function render_impl()
  layout()
  A = assdraw.ass_new()
  state.hit = {}
  local s = L.s
  local w, h = L.w, L.h
  if state.load_err or state.loading or state.buffering then draw_busy(w, h, s) else busy_art_remove() end
  if not state.visible then ov.data = A.text; ov:update(); return end

  if state.locked then
    -- locked: everything hidden except the padlock, half opacity, brighter on hover
    local lx, ly = 50 * s, h / 2 + 66 * s
    local hov = state.mouse.x >= lx - 26 * s and state.mouse.x <= lx + 26 * s
      and state.mouse.y >= ly - 26 * s and state.mouse.y <= ly + 26 * s
    local bga = hov and 0xEA or 0xF2
    local fga = hov and 0x4D or 0x80
    circle(lx, ly, 26 * s, fill("FFFFFF", bga))
    icon_draw("lock", lx, ly, 24 * s, fill(C.text, fga))
    add_hit(lx - 26 * s, ly - 26 * s, lx + 26 * s, ly + 26 * s, "lock")
    ov.data = A.text
    ov:update()
    return
  end

  vgrad(0, 0, w, 150 * s, C.grad, TOP_STOPS, math.ceil(75 * s))
  vgrad(0, h - 270 * s, w, h, C.grad, BOT_STOPS, math.ceil(135 * s))

  -- top bar
  local ty = 38 * s
  if state.hover_id == "back" then circle(46 * s, ty, 20 * s, fill("FFFFFF", 0xE2), 20) end
  icon_draw("back", 46 * s, ty, 24 * s, fill(C.text))
  add_hit(24 * s, ty - 22 * s, 68 * s, ty + 22 * s, "back")
  vtext(76 * s, ty - 9.5 * s, 18 * s, txc(C.text), prop("media-title", prop("filename", "")), 7, "\\b1")
  if state.hover_id == "full" then circle(w - 46 * s, ty, 20 * s, fill("FFFFFF", 0xE2), 20) end
  icon_draw(mp.get_property_bool("fullscreen") and "restore" or "full", w - 46 * s, ty, 24 * s, fill(C.text))
  add_hit(w - 68 * s, ty - 22 * s, w - 24 * s, ty + 22 * s, "full")

  -- seek row
  local dur = state.demo and 7725 or propn("duration", 0)
  local pos = state.demo and 2538 or propn("time-pos", 0)
  local sx0, sx1, sy = L.seek_x0, L.seek_x1, L.seek_cy
  local th = math.max(3, 4 * s)
  rrect(sx0, sy - th/2, sx1, sy + th/2, th/2, fill("FFFFFF", 0xD6))
  -- what the torrent has downloaded so far (the whole file, not the playhead)
  if state.loaded > 0 then
    seg_bar(sx0, sx0 + (sx1 - sx0) * math.min(1, state.loaded), sy, th, "FFFFFF", 0xD2)
  end
  -- what the player can really play ahead of the playhead: its own demuxer cache. mpv reports this for any
  -- network stream as seekable-ranges, in seconds, and its own on-screen controller draws the buffer from it.
  if dur > 0 and type(state.dmx) == "table" then
    local ranges = state.dmx["seekable-ranges"]
    if type(ranges) == "table" then
      for _, r in ipairs(ranges) do
        local a = math.max(0, math.min(1, (r["start"] or 0) / dur))
        local b = math.max(0, math.min(1, (r["end"] or 0) / dur))
        if b > a then seg_bar(sx0 + (sx1 - sx0) * a, sx0 + (sx1 - sx0) * b, sy, th, "FFFFFF", 0x8A) end
      end
    end
  end
  if dur > 0 then
    local frac = math.min(1, math.max(0, pos / dur))
    if frac > 0 then rrect(sx0, sy - th/2, sx0 + (sx1 - sx0) * frac, sy + th/2, th/2, fill(C.mint)) end
    local kx = sx0 + (sx1 - sx0) * frac
    circle(kx, sy, 13 * s, fill(C.mint, 0xDE), 20)
    circle(kx, sy, 8 * s, fill(C.mint), 20)
  end
  add_hit(sx0 - 8, sy - 14 * s, sx1 + 8, sy + 14 * s, "seek")
  vtext(28 * s, sy - 7.5 * s, 14 * s, txc(C.text), fmt_time(pos), 7, "\\fsp0.5")
  vtext(w - 28 * s, sy - 7.5 * s, 14 * s, txc(C.text), fmt_time(dur), 9, "\\fsp0.5")

  -- skip flash
  if state.flash and mp.get_time() < state.flash.tend then
    local ft = state.flash.text
    local fw = #ft * 9.5 * s + 26 * s
    rrect(w/2 - fw/2, sy - 60 * s, w/2 + fw/2, sy - 28 * s, 16 * s, fill(C.panel, 0x10))
    text(w/2, sy - 53 * s, 16 * s, txc(C.mint), ft, 5, "\\b1")
  else
    state.flash = nil
  end

  -- seek hover time preview
  do
    local mx, my = state.mouse.x, state.mouse.y
    if dur > 0 and my >= sy - 14 * s and my <= sy + 14 * s and mx >= sx0 - 8 and mx <= sx1 + 8 then
      local frac = math.max(0, math.min(1, (mx - sx0) / (sx1 - sx0)))
      local pt = fmt_time(frac * dur)
      local pw = #pt * 8 * s + 18 * s
      local px = math.max(sx0 + pw/2, math.min(sx1 - pw/2, mx))
      rrect(px - pw/2, sy - 44 * s, px + pw/2, sy - 20 * s, 7 * s, fill(C.panel, 0x08))
      text(px, sy - 38.5 * s, 12.5 * s, txc(C.text), pt, 5)
    end
  end

  -- button row
  local y = L.row_cy
  local bs = 44 * s
  local function mbutton(cx, id, name, active)
    if active then
      rrect(cx - bs/2, y - bs/2, cx + bs/2, y + bs/2, 12 * s, fill(C.mint, 0xE0))
      icon_draw(name, cx, y, 24 * s, fill(C.mint))
    else
      if state.pressed_id == id then rrect(cx - bs/2, y - bs/2, cx + bs/2, y + bs/2, 12 * s, fill("FFFFFF", 0xD2))
      elseif state.hover_id == id then rrect(cx - bs/2, y - bs/2, cx + bs/2, y + bs/2, 12 * s, fill("FFFFFF", 0xE2)) end
      icon_draw(name, cx, y, 24 * s, fill(C.text))
    end
    add_hit(cx - bs/2, y - bs/2, cx + bs/2, y + bs/2, id)
  end
  local paused = mp.get_property_bool("pause", false)
  local lx = {50, 98, 146, 194, 242}
  mbutton(lx[1] * s, "skipb", "back5")
  mbutton(lx[2] * s, "play", paused and "play" or "pause")
  mbutton(lx[3] * s, "skipf", "fwd5")
  if state.pn.single or not state.pn.has_next then
    icon_draw("next", lx[4] * s, y, 24 * s, fill(C.text, 0x80))
  else
    mbutton(lx[4] * s, "next", "next")
  end
  mbutton(lx[5] * s, "mute", "vol")
  -- volume slider
  local vx, vw = 270 * s, 88 * s
  local vh = math.max(3, 4 * s)
  local vol = propn("volume", 100)
  local vmuted = mp.get_property_bool("mute", false)
  rrect(vx, y - vh/2, vx + vw, y + vh/2, vh/2, fill("FFFFFF", 0xD6))
  local vf = math.max(0, math.min(1, vol / 100))
  if vf > 0 and not vmuted then rrect(vx, y - vh/2, vx + vw * vf, y + vh/2, vh/2, fill(C.text, 0x05)) end
  circle(vx + vw * (vmuted and 0 or vf), y, 6 * s, fill(C.text), 14)
  add_hit(vx - 8, y - bs/2, vx + vw + 8, y + bs/2, "vol")
  -- right group
  -- anchored to the right edge, so the group sits at the same spot in windowed and fullscreen
  local rxs = {{"subs", 242}, {"audio", 194}, {"speed", 146}, {"aspect", 98}, {"menu", 50}}
  for _, it in ipairs(rxs) do
    local id, off = it[1], it[2]
    local mname = id == "menu" and "more" or id
    mbutton(w - off * s, id, mname == "menu" and "more" or mname, state.menu == mname)
  end

  if state.menu == "subs" then panel_subs()
  elseif state.menu == "audio" then panel_audio()
  elseif state.menu == "speed" then panel_speed()
  elseif state.menu == "aspect" then panel_aspect()
  elseif state.menu == "more" then panel_more() end

  -- Previous / Next video arrows (edges, vertically centered) and the lock button below the left one
  local pn = state.pn
  -- One reading of a neighbour, used by the arrow and by its card: the arrow is dim exactly when the card has
  -- nothing to describe, so a missing neighbour can never leave a live-looking arrow (or a card for nothing).
  local function neighbour(which)
    local is_prev = which == "prev"
    local n = { on = false, idx = 0, name = "", title = "", ep = "", plot = "", thumb = "" }
    if is_prev then
      n.on = pn.has_prev == true
      n.idx, n.name, n.title, n.ep, n.plot, n.thumb =
        pn.prev_idx, pn.prev_name, pn.prev_title, pn.prev_ep, pn.prev_plot, pn.prev_thumb
    else
      n.on = pn.has_next == true
      n.idx, n.name, n.title, n.ep, n.plot, n.thumb =
        pn.next_idx, pn.next_name, pn.next_title, pn.next_ep, pn.next_plot, pn.next_thumb
    end
    n.idx = tonumber(n.idx) or 0
    n.name, n.title, n.ep, n.plot, n.thumb = n.name or "", n.title or "", n.ep or "", n.plot or "", n.thumb or ""
    -- a neighbour with no file behind it is not a neighbour, however the flag reads
    if n.name == "" then n.on = false end
    return n
  end
  -- Both arrows are always on screen, on a single video too: one whose neighbour does not exist is drawn dim
  -- and takes no click, so the first and last episode still show where the other episodes would be.
  if not state.menu then
    local ay = h / 2
    local function arrow(cx, which, enabled, icon)
      local hov = state.hover_arrow == ("pvarrow:" .. which) and enabled
      -- A disabled arrow is dim all over, the disc as well as the chevron. Only the chevron was dimmed, so the
      -- disc looked exactly like a live one and the first episode's Previous arrow read as enabled.
      local disc = enabled and (hov and fill(C.mint, 0xD0) or fill("FFFFFF", 0xE6)) or fill("FFFFFF", 0x3A)
      circle(cx, ay, 26 * s, disc)
      icon_draw(icon, cx, ay, 24 * s, enabled and (hov and fill(C.mint) or fill(C.text)) or fill(C.text, 0x4D))
      if enabled then add_hit(cx - 26 * s, ay - 26 * s, cx + 26 * s, ay + 26 * s, "pvarrow:" .. which) end
    end
    arrow(50 * s, "prev", neighbour("prev").on, "chevl")
    arrow(w - 50 * s, "next", neighbour("next").on, "chevr")
  end
  do
    local lx, ly = 50 * s, h / 2 + 66 * s
    if state.menu then goto lock_done end
    local hov = state.mouse.x >= lx - 26 * s and state.mouse.x <= lx + 26 * s
      and state.mouse.y >= ly - 26 * s and state.mouse.y <= ly + 26 * s
    circle(lx, ly, 26 * s, hov and fill(C.mint, 0xD0) or fill("FFFFFF", 0xE6))
    icon_draw("unlock", lx, ly, 24 * s, hov and fill(C.mint) or fill(C.text))
    add_hit(lx - 26 * s, ly - 26 * s, lx + 26 * s, ly + 26 * s, "lock")
    ::lock_done::
  end

  -- hover preview card beside the hovered arrow (2s hover, never for a disabled arrow)
  if state.preview and not pn.single then
    local which = state.preview
    -- Each side is read out of its own field. The old form ("which == 'prev' and pn.prev_x or pn.next_x") falls
    -- through to the OTHER side whenever the value it asks for is false or empty, so a Previous card could take
    -- the Next side's data, or open only because the Next arrow existed. That is how the Previous card came to
    -- show nothing at all while the Next one worked.
    local is_prev = which == "prev"
    local nb = neighbour(which)
    local enabled = nb.on
    if enabled then
      local cw, th_h, pad = 300 * s, 158 * s, 10 * s
      local idx, fname, epname, ep, plot = nb.idx, nb.name, nb.title, nb.ep, nb.plot
      local label = (is_prev and "Previous" or "Next") .. "    " .. tostring(idx or 0) .. " of " .. tostring(pn.count or 0)
      -- the episode's own name is what the card is about; the file name rides under it, small, so both are
      -- readable and the card still says what file is next when the title is not known yet
      local headline = (epname ~= "") and epname or fname
      local subname = (epname ~= "" and fname ~= "" and fname ~= epname) and fname or ""
      local maxc = math.floor((cw - 2 * pad - 8 * s) / (7.4 * s))
      local plines = {}
      if plot ~= "" then
        local line = ""
        for wd in plot:gmatch("%S+") do
          if #line + #wd + 1 > maxc then plines[#plines + 1] = line; line = wd else line = line == "" and wd or (line .. " " .. wd) end
          if #plines >= 2 then break end
        end
        if #plines < 2 and line ~= "" then plines[#plines + 1] = line end
      end
      local sub_h = (subname ~= "") and (16 * s) or 0
      local ep_h = (ep ~= "") and (20 * s) or 0
      local plot_h = #plines * (15 * s) + ((#plines > 0) and (6 * s) or 0)
      local ch = 2 * pad + th_h + 36 * s + 22 * s + sub_h + ep_h + plot_h
      local x0 = (which == "next") and (w - 92 * s - cw) or (92 * s)
      local y0 = h / 2 - ch / 2
      rrect(x0, y0 + 6 * s, x0 + cw, y0 + ch + 10 * s, 20 * s, fill("000000", 0x55))
      rrect(x0, y0, x0 + cw, y0 + ch, 20 * s, fill(C.panel, 0x08))
      rrect_o(x0, y0, x0 + cw, y0 + ch, 20 * s, 1, fill("FFFFFF", 0xEB))
      -- thumbnail: a real frame when Sail captured one, the drawn placeholder otherwise
      local tx0, ty0, tx1, ty1 = x0 + pad, y0 + pad, x0 + cw - pad, y0 + pad + th_h
      local tp = nb.thumb
      if tp and tp ~= "" then state._thumb_rect = {tx0, ty0, tx1, ty1, which = which} end
      rrect(tx0, ty0, tx1, ty1, 12 * s, fill("140C08"))
      vgrad_r(tx0, ty0, tx1, ty1, 12 * s, "332014", {{0, 200}, {1, 0}}, math.ceil((ty1 - ty0) / 2))
      rrect_o(tx0, ty0, tx1, ty1, 12 * s, 2 * s, fill(C.panel, 0x08))
      if not (tp and tp ~= "") then
        -- no frame and no still: name the episode the frame belongs to rather than leave a blank box
        local ph = (ep ~= "") and ep or "Preview"
        text(tx0 + 12 * s, ty0 + (ty1 - ty0) / 2 - 8 * s, 13 * s, txc(C.muted), ph, 7, "\fsp1")
      end
      text(tx0 + 4 * s, ty1 + 10 * s, 12 * s, txc(C.muted), label, 7, "\fsp1")
      if #headline > maxc then headline = utf8_cut(headline, maxc - 1) .. "   " end
      text(tx0 + 4 * s, ty1 + 10 * s + 22 * s, 15 * s, txc(C.text), headline, 7)
      local ey = ty1 + 10 * s + 22 * s + 20 * s
      if sub_h > 0 then
        if #subname > maxc then subname = utf8_cut(subname, maxc - 1) .. "   " end
        text(tx0 + 4 * s, ey - 3 * s, 11 * s, txc(C.muted), subname, 7, "\fsp1")
        ey = ey + sub_h
      end
      if ep ~= "" then
        local ept = ep
        if #ept > maxc then ept = utf8_cut(ept, maxc - 1) .. "   " end
        text(tx0 + 4 * s, ey, 13 * s, txc(C.mint), ept, 7)
        ey = ey + 20 * s
      end
      for _, pl in ipairs(plines) do
        text(tx0 + 4 * s, ey, 12 * s, txc(C.muted), pl, 7, "\fsp1")
        ey = ey + 15 * s
      end
    end
  end

  ov.data = A.text
  ov:update()
  if os.getenv("SAIL_OSC_DUMP") then
    local f = io.open(os.getenv("SAIL_OSC_DUMP"), "w"); if f then f:write(A.text); f:close() end
  end
end

-- render draws the controls, then places the hover-card frame overlay to match (or removes it).
local render_fault = 0
local function render()
  state._thumb_rect = nil
  -- A fault while drawing used to leave the hit list empty (it is cleared first), so every click found no
  -- control. The previous hit list is kept and the fault is logged once, so a draw problem cannot turn the
  -- controls dead.
  local kept = state.hit
  local ok, err = pcall(render_impl)
  if not ok then
    if #state.hit == 0 and kept and #kept > 0 then state.hit = kept end
    render_fault = render_fault + 1
    if render_fault <= 3 then mp.msg.error("draw fault: " .. tostring(err)) end
  end
  local r = state._thumb_rect
  if r then
    thumb_place(r.which, r[1], r[2], r[3], r[4])
  else
    thumb_remove()
  end
end

-- subtitle lift: subtitles move above the controls while they are shown, glide back when they hide
local function sub_apply()
  local h = (L.h and L.h > 0) and L.h or 720
  local s = L.s or 1
  local limit = h - 100 * s
  local delta = math.max(0, state.sub_base / 100 * h - limit) / h * 100
  local val = math.max(0, state.sub_base - delta * state.lift)
  val = math.floor(val + 0.5)
  state.sub_mine[#state.sub_mine + 1] = val
  if #state.sub_mine > 6 then table.remove(state.sub_mine, 1) end
  mp.set_property_number("sub-pos", val)
end
local function lift_to(target)
  if state.lift_timer then state.lift_timer:kill(); state.lift_timer = nil end
  if math.abs(target - state.lift) < 0.01 then state.lift = target; sub_apply(); return end
  state.lift_timer = mp.add_periodic_timer(0.03, function()
    local d = target - state.lift
    if math.abs(d) <= 0.15 then
      state.lift = target
      if state.lift_timer then state.lift_timer:kill(); state.lift_timer = nil end
    else
      state.lift = state.lift + (d > 0 and 0.15 or -0.15)
    end
    sub_apply()
  end)
end

-- visibility ---------------------------------------------------------------
-- The hide clock is a deadline timer armed only by a real mouse move. It used to be polled against a
-- timestamp that every mouse-pos notification refreshed, so anything that made the player report a position
-- (a redraw, a re-layout, a click, the wheel) pushed the deadline back and the controls never faded.
local hide_timer = nil
local function arm_hide() end
-- The pointer goes with the overlay: visible while the layout is up, hidden with it, so a still mouse leaves
-- only the video on screen. mpv owns the cursor, so this only sets its idle rule.
local function set_cursor(shown)
  -- "no" pins the pointer visible; "always" hides it at once and keeps it hidden until this says otherwise.
  pcall(function() mp.set_property("cursor-autohide", shown and "no" or "always") end)
end
local function try_hide()
  hide_timer = nil
  if not state.visible or state.locked or state.demo then return end
  mp.msg.info("hide check: visible=" .. tostring(state.visible) .. " hover=" .. tostring(state.hover_id)
    .. " idle=" .. string.format("%.1f", mp.get_time() - (state.last_move or 0))
    .. " sinceShow=" .. string.format("%.1f", mp.get_time() - (state.last_show or 0)))
  if mp.get_property_bool("pause", false) then return end        -- stay up while paused
  if state.vol_drag or state.seek_drag or state.speed_drag then return end -- stay up while a control is used
  -- The layout stays up while the pointer rests anywhere on it: an arrow, a button, the panel. Resting there is
  -- what the hover preview is for, and it used to fade out from under the pointer. It may only fade when the
  -- pointer rests over the middle of the video or near an edge away from the layout, where hover_id is nil.
  if state.hover_id then return end
  if state.menu or state.preview then return end
  state.visible = false
  set_cursor(false)
  lift_to(0)
  render()
end
arm_hide = function()
  if hide_timer then hide_timer:kill(); hide_timer = nil end
  if state.locked or state.demo or not state.visible then return end
  if mp.get_property_bool("pause", false) then return end
  hide_timer = mp.add_timeout(state.hide_after, try_hide)
end
local function show(permanent)
  state.visible = true
  set_cursor(true)
  state.last_show = mp.get_time()
  lift_to(state.locked and 0 or 1)
  render()
  arm_hide()
end
-- The name under the pointer scrolls: the overlay is redrawn while one is scrolling, and stops as soon as none is.
mp.add_periodic_timer(0.05, function()
  if state.scroll_on then
    state.scroll_on = false
    render()
  end
end)
-- safety net. A timer that was dropped, or a deadline that passed while the timer object was still around, used
-- to leave the controls on screen for ever; this checks the deadline itself and hides, whatever the timer did.
mp.add_periodic_timer(0.5, function()
  if not state.visible or state.locked or state.demo then return end
  if state.vol_drag or state.seek_drag or state.speed_drag or state.menu or state.preview then return end
  if mp.get_property_bool("pause", false) then return end
  if mp.get_time() - (state.last_show or 0) < state.hide_after then return end
  if hide_timer then pcall(function() hide_timer:kill() end); hide_timer = nil end
  try_hide()
end)
-- Sail reads this file to tell a paused player from a stalled download when it writes its stall line.
local function write_player_state()
  local dir = saildir()
  if not dir then return end
  local f = io.open(dir .. "/sail-player-state.json", "w")
  if not f then return end
  f:write('{"paused":' .. (mp.get_property_bool("pause", false) and "true" or "false") .. '}')
  f:close()
end
mp.observe_property("pause", "bool", function(_, v)
  write_player_state()
  if v then
    if hide_timer then hide_timer:kill(); hide_timer = nil end
  elseif state.visible then arm_hide() end
end)
write_player_state()
local function hide()
  if state.vol_drag or state.seek_drag or state.speed_drag then return end
  state.visible = false
  state.menu = nil
  state.preview = nil
  set_cursor(false)
  lift_to(0)
  render()
end

-- lock: hide every control and ignore all input until the padlock is clicked again
local LOCK_BLOCK = {"k","v","c","a","A","n","N","u","U","t","T","Ctrl+UP","Ctrl+DOWN","Ctrl+LEFT","Ctrl+RIGHT","Ctrl+b","1","2","3","4","7","8","b"}
local function lock_block_name(k) return "sail-lock-block-" .. k:gsub("[^%w]", "_") end
local function toggle_lock()
  state.locked = not state.locked
  state.menu = nil
  state.preview = nil
  state.hover_arrow = nil
  if state.hover_timer then state.hover_timer:kill(); state.hover_timer = nil end
  if state.locked then
    state.visible = true
    for _, k in ipairs(LOCK_BLOCK) do mp.add_forced_key_binding(k, lock_block_name(k), function() end) end
    lift_to(0)
  else
    for _, k in ipairs(LOCK_BLOCK) do mp.remove_key_binding(lock_block_name(k)) end
    show(false)
  end
  render()
end
local function unlock_reset()
  if not state.locked then return end
  state.locked = false
  for _, k in ipairs(LOCK_BLOCK) do mp.remove_key_binding(lock_block_name(k)) end
end
local hit_at
local apply_drag -- defined with the input handlers below; the mouse observer calls it while a slider is held
mp.observe_property("mouse-pos", "native", function(_, m)
  if not m then return end
  if state.demo then return end
  -- A mouse that sits still can still report positions that differ by a pixel, especially while the video is
  -- being drawn under it. Counting that as movement kept resetting the hide clock, so only a real move counts.
  local dx, dy = math.abs((m.x or -1) - state.mouse.x), math.abs((m.y or -1) - state.mouse.y)
  local moved = dx >= 3 or dy >= 3
  state.mouse.x, state.mouse.y = m.x or -1, m.y or -1
  if state.locked then render() return end
  -- A held slider follows the mouse: the press applied the click position, and every move after it applies the
  -- new one (seeks throttled inside apply_drag). Without this, dragging seek/volume/speed did nothing.
  if (state.seek_drag or state.vol_drag or state.speed_drag) and apply_drag then
    apply_drag(true)
    render()
  end
  if moved then
    state.last_move = mp.get_time()
    if not state.visible then show() else state.last_show = mp.get_time(); arm_hide() end
  end
  local id = state.visible and hit_at(state.mouse.x, state.mouse.y) or nil
  if id ~= state.hover_id then state.hover_id = id; state.scroll_t0 = mp.get_time(); render() end
  local arr = (id == "pvarrow:prev" or id == "pvarrow:next") and id or nil
  if arr ~= state.hover_arrow then
    state.hover_arrow = arr
    if state.preview then state.preview = nil end
    if state.hover_timer then state.hover_timer:kill(); state.hover_timer = nil end
    if arr then
      state.hover_timer = mp.add_timeout(2.0, function()
        state.hover_timer = nil
        if state.hover_arrow == arr and state.visible and not state.locked then
          refresh_thumb_paths()
          state.preview = arr:sub(9)
          render()
        end
      end)
    end
    render()
  end
end)

-- input ---------------------------------------------------------------------
local function hit_at_impl(mx, my)
  for i = #state.hit, 1, -1 do
    local hb = state.hit[i]
    if mx >= hb[1] and mx <= hb[3] and my >= hb[2] and my <= hb[4] then return hb[5] end
  end
  return nil
end
hit_at = hit_at_impl
-- A seek never lands on the very last moment of the file. The player runs with keep-open=no, so a seek that
-- reaches the end would close the window on its own; stopping just short leaves the last moment to playback.
local function seek_clamp(t)
  local dur = propn("duration", 0)
  if dur <= 0 then return math.max(0, t) end
  local lim = math.max(0, dur - 0.5)
  if t > lim then return lim end
  if t < 0 then return 0 end
  return t
end
-- throttle_seek is set while the mouse moves with the seek bar held: an exact seek per mouse event floods the
-- player, so moves seek at most ten times a second. The press and the release always apply at once.
apply_drag = function(throttle_seek)
  local mx = state.mouse.x
  for _, hb in ipairs(state.hit) do
    if hb[5] == "seek" and state.seek_drag then
      local now = mp.get_time()
      if throttle_seek and state.last_drag_seek and now - state.last_drag_seek < 0.1 then
        -- too soon after the last drag seek; the release applies the final position
      else
      state.last_drag_seek = now
      local frac = math.max(0, math.min(1, (mx - hb[1]) / (hb[3] - hb[1])))
      local dur = propn("duration", 0)
      if dur > 0 then
        mp.commandv("seek", string.format("%.2f", seek_clamp(frac * dur)), "absolute", "exact")
      else
        mp.commandv("seek", frac * 100, "absolute-percent", "exact")
      end
      end
    elseif hb[5] == "vol" and state.vol_drag then
      mp.commandv("set", "volume", tostring(math.floor(math.max(0, math.min(1, (mx - hb[1]) / (hb[3] - hb[1]))) * 100)))
    elseif hb[5] == "spd:slide" and state.speed_drag then
      mp.commandv("set", "speed", string.format("%.2f", 0.25 + math.max(0, math.min(1, (mx - hb[1]) / (hb[3] - hb[1]))) * 2.75))
    end
  end
end
local SKIP_STEPS = {5, 10, 20, 30}
local function do_skip(dir, fixed)
  local now = mp.get_time()
  local sk = state.skip
  -- Repeated presses in the same direction within the streak window grow the step
  -- (5, 10, 20, 30 s) as the guide promises; a pause or a direction change starts again at
  -- the base step. Shift+arrow passes a fixed 15 s. The flash always shows the step taken.
  if fixed then
    sk.streak = 0
    sk.step = fixed
  elseif sk.dir == dir and now - sk.last <= SKIP_WINDOW then
    sk.streak = math.min(sk.streak + 1, #SKIP_STEPS - 1)
    sk.step = SKIP_STEPS[sk.streak + 1]
  else
    sk.streak = 0
    sk.step = SKIP_BASE
  end
  sk.dir = dir
  sk.last = now
  local cur = propn("time-pos", 0)
  local dur = propn("duration", 0)
  local lim = dur > 0 and math.max(0, dur - 0.5) or nil
  if lim and dir > 0 and cur >= lim then
    -- the last moment is already on screen: there is nothing left to seek to, so do not run into the end
    return false
  end
  local want = seek_clamp(cur + dir * sk.step)
  if dur > 0 then
    mp.commandv("seek", string.format("%.2f", want), "absolute", "exact")
  else
    mp.commandv("seek", dir * sk.step, "relative", "exact")
  end
  state.flash = {text = (dir > 0 and "+" or "-") .. sk.step .. "s", tend = now + 1.2}
  show(false)
  mp.add_timeout(1.3, function() if state.visible then render() end end)
  return true
end
-- Hold-to-seek on the skip buttons: the press steps once, then keeps seeking for as long as the button is
-- held. Every way of letting go stops it: the mouse up (on the button or dragged off it), a new file, the end
-- of the file, the window losing focus, and a step that runs into the last moment of the file.
local hold = {timer = nil}
local function skip_hold_stop()
  if hold.timer then pcall(function() hold.timer:kill() end); hold.timer = nil end
end
local function skip_hold_start(dir)
  skip_hold_stop()
  if not do_skip(dir) then return end
  local timer
  timer = mp.add_periodic_timer(SKIP_HOLD_EVERY, function()
    if hold.timer ~= timer or state.locked then skip_hold_stop() return end
    -- Holding repeats the step the press took; it does not climb the accelerating ladder.
    if not do_skip(dir, state.skip.step) then skip_hold_stop() end
  end)
  hold.timer = timer
end
-- Video / stream info for the More menu, drawn with mpv's own OSD text (the same door the
-- aspect and picture messages use). These rows used to send script messages nothing handled.
local function show_video_info()
  local w = propn("video-params/w", 0)
  local h = propn("video-params/h", 0)
  local lines = {prop("media-title", prop("filename", ""))}
  if w > 0 and h > 0 then lines[#lines + 1] = string.format("%dx%d  %s  %.3g fps", w, h, prop("video-codec", ""), propn("container-fps", 0)) end
  local ac = prop("audio-codec", "")
  if ac ~= "" then lines[#lines + 1] = "Audio: " .. ac end
  lines[#lines + 1] = fmt_time(propn("time-pos", 0)) .. " / " .. fmt_time(propn("duration", 0))
  mp.osd_message(table.concat(lines, "\n"), 4)
end
local function show_stream_info()
  local lines = {}
  local raw = readfile(saildir() .. "/sail-progress.json")
  local t = raw and parsejson(raw) or nil
  if type(t) == "table" and type(t.loaded) == "number" then
    lines[#lines + 1] = string.format("Downloaded: %d%% of this file", math.floor(t.loaded * 100 + 0.5))
  end
  local buffered = propn("demuxer-cache-time", 0) - propn("time-pos", 0)
  if buffered > 0 then lines[#lines + 1] = string.format("Buffered ahead: %s", fmt_time(buffered)) end
  if #lines == 0 then lines[1] = "No stream information yet" end
  mp.osd_message(table.concat(lines, "\n"), 4)
end
-- The A key cycles aspect in the controls script; it tells the skin which shape is on so the
-- panel's selected row and the key never disagree.
mp.register_script_message("sail-aspect-sync", function(i)
  local n = tonumber(i)
  if n and n >= 1 and n <= 6 then state.aspect_sel = n end
end)
local function click(id)
  if id == "lock" then toggle_lock() return end
  if state.locked then return end
  state.preview = nil
  if id == "play" then mp.commandv("cycle", "pause")
  elseif id == "skipb" then skip_hold_start(-1)
  elseif id == "skipf" then skip_hold_start(1)
  elseif id == "next" then mp.commandv("script-message", "sail-next")
  elseif id == "pvarrow:prev" then mp.commandv("script-message", "sail-prev")
  elseif id == "pvarrow:next" then mp.commandv("script-message", "sail-next")
  elseif id == "mute" then mp.commandv("cycle", "mute")
  elseif id == "full" then mp.commandv("cycle", "fullscreen")
  elseif id == "back" then
    -- The top-left arrow goes back to Sail: it closes the player, and Sail then releases the stream and
    -- brings its own window forward. Before this it sent a script message nothing listened to, so it did
    -- nothing at all.
    mp.commandv("quit")
  elseif id == "pclose" then state.menu = nil
  elseif id == "subs" or id == "audio" or id == "speed" or id == "aspect" then
    -- A second click on the same tab closes it. Written out on purpose: the one-line form
    -- "(state.menu == id) and nil or id" always yields id in Lua, because nil is falsy, so the
    -- panel never closed from its own tab.
    if state.menu == id then state.menu = nil else state.menu = id end
    if state.menu == "subs" then
      local vr = variant_rows()
      state.sub_scroll.var = math.max(0, math.min(math.max(0, #vr - PANEL_VIS), state.sub_sel_variant - PANEL_VIS + 1))
      state.sub_scroll.lang = 0
    end
  elseif id == "menu" then
    if state.menu == "more" then state.menu = nil else state.menu = "more" end
  elseif id:sub(1, 6) == "slang:" then
    local g, i = id:match("slang:(%w+):(%d+)")
    state.sub_sel_group = g
    if g == "lang" then state.sub_sel_lang = tonumber(i) end
    state.sub_sel_variant = g == "lang" and 2 or 1
    state.sub_scroll.var = 0
    if g == "off" then mp.commandv("set", "sid", "no") end
  elseif id:sub(1, 5) == "svar:" then
    local i = tonumber(id:sub(6))
    state.sub_sel_variant = i
    local v = variant_rows()[i]
    if v then
      if v.kind == "emb" or v.kind == "ext" then mp.commandv("set", "sid", tostring(v.id))
      elseif v.kind ~= "info" then mp.commandv("script-message", "sail-sub-pick", tostring(v.kind), tostring(v.id), tostring(v.name or "")) end
    end
  elseif id:sub(1, 4) == "aid:" then mp.commandv("set", "aid", id:sub(5))
  elseif id == "sdel:-" then mp.commandv("add", "sub-delay", "-0.1")
  elseif id == "sdel:+" then mp.commandv("add", "sub-delay", "0.1")
  elseif id == "ssiz:-" then mp.commandv("add", "sub-scale", "-0.05")
  elseif id == "ssiz:+" then mp.commandv("add", "sub-scale", "0.05")
  elseif id == "spos:-" then state.sub_base = math.max(0, state.sub_base - 1); sub_apply()
  elseif id == "spos:+" then state.sub_base = math.min(100, state.sub_base + 1); sub_apply()
  elseif id == "spd:-" then mp.commandv("add", "speed", "-0.05")
  elseif id == "spd:+" then mp.commandv("add", "speed", "0.05")
  elseif id:sub(1, 8) == "spd:set:" then mp.commandv("set", "speed", id:sub(9))
  elseif id:sub(1, 3) == "ar:" then
    local val, i = id:match("ar:([%w%.:]+):(%d+)")
    state.aspect_sel = tonumber(i)
    if val == "auto" then mp.commandv("set", "video-aspect-override", "no"); mp.commandv("set", "panscan", "0")
    elseif val == "fill" then mp.commandv("set", "video-aspect-override", "no"); mp.commandv("set", "panscan", "1")
    else mp.commandv("set", "panscan", "0"); mp.commandv("set", "video-aspect-override", val) end
    mp.commandv("script-message", "sail-aspect-set", val)
  elseif id == "more:shot" then mp.commandv("screenshot", "window")
  elseif id == "more:ontop" then mp.commandv("cycle", "ontop")
  elseif id == "more:vinfo" then show_video_info()
  elseif id == "more:sinfo" then show_stream_info()
  end
end
mp.add_key_binding("mouse_btn0", "sail-osc-click", function(e)
  if e.event == "down" then
    -- The saved mouse position only follows mouse-pos notifications. A window that has just opened can take a
    -- click before it has reported any position, so the click is tested against the position asked for now.
    local okp, live = pcall(mp.get_property_native, "mouse-pos")
    if okp and type(live) == "table" and live.x and live.y and (live.x ~= state.mouse.x or live.y ~= state.mouse.y) then
      mp.msg.info("click: mouse position refreshed from " .. state.mouse.x .. "," .. state.mouse.y .. " to " .. live.x .. "," .. live.y)
      state.mouse.x, state.mouse.y = live.x, live.y
    end
    mp.msg.info("click at " .. state.mouse.x .. "," .. state.mouse.y .. " visible=" .. tostring(state.visible) .. " locked=" .. tostring(state.locked) .. " idle=" .. tostring(mp.get_property_bool("core-idle", false)) .. " time=" .. tostring(mp.get_property("time-pos")))
    local id = state.visible and hit_at(state.mouse.x, state.mouse.y) or nil
    state.pressed_id = id
    if state.locked then
      if id == "lock" then toggle_lock() end
      render()
      return
    end
    if not id then
      if not state.visible then show()
      elseif state.menu or state.preview then state.menu = nil; state.preview = nil
      else mp.commandv("cycle", "pause") end
    elseif id == "panel" then
    elseif id == "seek" then state.seek_drag = true; apply_drag()
    elseif id == "vol" then state.vol_drag = true; apply_drag()
    elseif id == "spd:slide" then state.speed_drag = true; apply_drag()
    else click(id) end
    render()
  elseif e.event == "up" then
    skip_hold_stop()
    -- Land exactly where the mouse was let go, even if the last move's seek was throttled away.
    if state.seek_drag or state.vol_drag or state.speed_drag then apply_drag() end
    state.seek_drag = false; state.vol_drag = false; state.speed_drag = false
    state.pressed_id = nil
    render()
    arm_hide()   -- the drag was holding the controls up; the countdown starts again from here
  end
end, {complex = true})
mp.register_event("shutdown", skip_hold_stop)
-- A release that lands outside the player window can go unseen, so losing focus stops the hold too.
pcall(function()
  mp.observe_property("focused", "bool", function(_, v) if v == false then skip_hold_stop() end end)
end)

-- keyboard + wheel ----------------------------------------------------------
local function vol_flash()
  state.flash = {text = math.floor(propn("volume", 100) + 0.5) .. "%", tend = mp.get_time() + 1.2}
  show(false)
  mp.add_timeout(1.3, function() if state.visible then render() end end)
end
-- The player has no window frame, so the keyboard always offers a way out besides the skin's close button.
mp.add_key_binding("ESC", "sail-quit", function() mp.commandv("quit") end)
mp.add_key_binding("q", "sail-quit-key", function() mp.commandv("quit") end)
mp.add_key_binding("SPACE", "sail-play-pause", function() if state.locked then return end mp.commandv("cycle", "pause") end, {repeatable = true})
mp.add_key_binding("LEFT", "sail-skip-left", function() if state.locked then return end do_skip(-1) end, {repeatable = true})
mp.add_key_binding("RIGHT", "sail-skip-right", function() if state.locked then return end do_skip(1) end, {repeatable = true})
mp.add_key_binding("Shift+LEFT", "sail-skip-left-big", function() if state.locked then return end do_skip(-1, 15) end, {repeatable = true})
mp.add_key_binding("Shift+RIGHT", "sail-skip-right-big", function() if state.locked then return end do_skip(1, 15) end, {repeatable = true})
mp.add_key_binding("UP", "sail-vol-up", function() if state.locked then return end mp.commandv("add", "volume", "5"); vol_flash() end, {repeatable = true})
mp.add_key_binding("DOWN", "sail-vol-down", function() if state.locked then return end mp.commandv("add", "volume", "-5"); vol_flash() end, {repeatable = true})
local function wheel_scroll_panel(dir)
  if state.menu ~= "subs" or not L.sub_panel then return false end
  local p = L.sub_panel
  local mx, my = state.mouse.x, state.mouse.y
  if mx < p[1] or mx > p[3] or my < p[2] or my > p[4] then return false end
  if mx < p[5] then state.sub_scroll.lang = math.max(0, state.sub_scroll.lang + dir)
  elseif mx < p[6] then state.sub_scroll.var = math.max(0, state.sub_scroll.var + dir) end
  render()
  return true
end
mp.add_key_binding("WHEEL_UP", "sail-wheel-fwd", function() if state.locked then return end if wheel_scroll_panel(-1) then return end do_skip(1) end, {repeatable = true})
mp.add_key_binding("WHEEL_DOWN", "sail-wheel-back", function() if state.locked then return end if wheel_scroll_panel(1) then return end do_skip(-1) end, {repeatable = true})
mp.add_key_binding("f", "sail-fullscreen", function() if state.locked then return end mp.commandv("cycle", "fullscreen") end)
mp.add_key_binding("m", "sail-mute", function() if state.locked then return end mp.commandv("cycle", "mute") end)
mp.register_script_message("sail-esc", function()
  if state.locked then return end
  if state.menu then state.menu = nil; render()
  elseif state.preview then state.preview = nil; render()
  elseif mp.get_property_bool("fullscreen") then mp.commandv("set", "fullscreen", "no") end
end)
mp.register_script_message("sail-dblclick", function()
  if state.locked then return end
  if state.menu then return end -- the two clicks already closed it
  local id = state.visible and hit_at(state.mouse.x, state.mouse.y) or nil
  if id then return end -- a control or panel: never a fullscreen toggle
  mp.commandv("cycle", "fullscreen")
end)

read_prevnext = function()
  if state.demo then return end
  -- Sail writes sail-pn.json next to this script (a file, not script options: names can contain commas)
  local t = nil
  local dir = saildir()
  if dir then
    local raw = readfile(dir .. "/sail-pn.json")
    if raw then t = parsejson(raw) end
  end
  if type(t) ~= "table" then t = {single = true} end -- no data: nothing to navigate
  state.pn.single = t.single == true
  state.pn.has_prev = t.has_prev == true
  state.pn.has_next = t.has_next == true
  state.pn.prev_name = type(t.prev_name) == "string" and t.prev_name or ""
  state.pn.next_name = type(t.next_name) == "string" and t.next_name or ""
  state.pn.prev_idx = tonumber(t.prev_idx) or 0
  state.pn.next_idx = tonumber(t.next_idx) or 0
  state.pn.count = tonumber(t.count) or 0
  state.pn.prev_thumb = type(t.prev_thumb) == "string" and t.prev_thumb or ""
  state.pn.next_thumb = type(t.next_thumb) == "string" and t.next_thumb or ""
  state.pn.prev_ep = type(t.prev_ep) == "string" and t.prev_ep or ""
  state.pn.next_ep = type(t.next_ep) == "string" and t.next_ep or ""
  state.pn.prev_title = type(t.prev_title) == "string" and t.prev_title or ""
  state.pn.next_title = type(t.next_title) == "string" and t.next_title or ""
  state.pn.prev_plot = type(t.prev_plot) == "string" and t.prev_plot or ""
  state.pn.next_plot = type(t.next_plot) == "string" and t.next_plot or ""
  state.pn.art_bg = type(t.art_bg) == "string" and t.art_bg or ""
  state.pn.art_logo = type(t.art_logo) == "string" and t.art_logo or ""
end
-- Sail also writes sail-subs.json next to this script: the languages, torrent subtitle files and online
-- results the subtitle panel lists.
local function read_subfeed()
  if state.demo then return end
  local dir = saildir()
  if not dir then return end
  local raw = readfile(dir .. "/sail-subs.json")
  local t = raw and parsejson(raw) or nil
  if type(t) ~= "table" then return end
  -- A missing or null field clears the rows: after a hop the file describes the new episode, and keeping the
  -- previous episode's online/torrent rows left them displayed and pickable for the wrong video.
  if type(t.user_langs) == "table" and #t.user_langs > 0 then state.user_langs = t.user_langs end
  state.torrent_files = type(t.torrent_files) == "table" and t.torrent_files or {}
  state.online = type(t.online) == "table" and t.online or {}
  state.sub_note = type(t.note) == "string" and t.note or ""
end
mp.register_event("file-loaded", function()
  skip_hold_stop()
  unlock_reset()
  state.loading = true
  state.buffering = false
  state.load_err = nil
  state.load_detail = ""
  read_prevnext()
  read_subfeed()
  state.sub_base = propn("sub-pos", state.sub_base)
  lift_to(state.visible and not state.locked and 1 or 0)
  if state.visible then render() end
end)
read_prevnext()
read_subfeed()

-- Sail rewrites sail-pn.json while the player runs (a hop to the next episode, the artwork, the hover-card
-- frames). The skin read it once when it loaded, so Sail says when it has written a new one and the arrows and
-- cards take that file instead of the one that was there at load.
mp.register_script_message("sail-pn", function()
  if state.demo then return end
  read_prevnext()
  if state.visible then render() end
end)

-- Sail rewrites sail-subs.json when the search has results and when the stream moves to another episode, so the
-- panel takes the episode on screen instead of the one that was there when the skin loaded.
mp.register_script_message("sail-subs", function()
  if state.demo then return end
  read_subfeed()
  if state.visible then render() end
end)

mp.register_event("playback-restart", function()
  if state.loading or state.buffering then
    state.loading = false
    state.buffering = false
    render()
  end
end)
-- A file that is already playing is not loading. playback-restart can arrive before file-loaded on a stream,
-- and then nothing would clear the flag; the first moving playback position does.
mp.observe_property("time-pos", "number", function(_, v)
  if v and v > 0 and state.loading and not state.load_err and not state.demo then
    mp.msg.info("loading flag cleared by playback position " .. tostring(v))
    state.loading = false
    render()
  end
end)
mp.observe_property("video-frame-info", "native", function(_, v)
  if state.demo then return end
  local nf = v == nil
  if nf ~= state.no_frame then state.no_frame = nf; render() end
end)
-- A seek into data that is not on disk yet used to show nothing: the spinner only followed paused-for-cache,
-- which mpv raises late or not at all while it waits for the first bytes of a new range. The seeking flag is
-- true for exactly that wait, so the spinner follows it too.
local seeking_now = false
mp.observe_property("seeking", "bool", function(_, v)
  seeking_now = v == true
  if state.demo then return end
  if seeking_now and not state.buffering then
    state.buffering = true
    render()
  elseif not seeking_now and state.buffering and mp.get_property_bool("paused-for-cache", false) ~= true then
    state.buffering = false
    render()
  end
end)
mp.observe_property("paused-for-cache", "bool", function(_, v)
  local b = (v == true and not state.loaded_done) or seeking_now
  if b ~= state.buffering then state.buffering = b; render() end
end)
mp.register_event("end-file", function(e)
  skip_hold_stop()
  if e and e.reason == "error" then
    state.loading = false
    state.load_err = true
    state.load_detail = type(e.error) == "string" and e.error or ""
    pcall(function() mp.set_property("keep-open", "yes") end)
    render()
  end
end)
-- spinner animation while loading or buffering
mp.add_periodic_timer(0.12, function()
  if state.loading or state.buffering then
    state.spin = state.spin + 1
    if state.spin % 16 == 0 then read_prevnext() end
    render()
  end
end)

-- Sail rewrites these files while it searches and downloads; pick the changes up live.
local last_subs_sig = nil
mp.add_periodic_timer(2, function()
  if state.demo then return end
  local dir = saildir()
  if not dir then return end
  local sig = "none"
  if utils and utils.file_info then
    local info = utils.file_info(dir .. "/sail-subs.json")
    if info then sig = tostring(info.mtime) .. ":" .. tostring(info.size) end
  end
  if sig == last_subs_sig then return end
  last_subs_sig = sig
  read_subfeed()
  if state.visible then render() end
end)
-- The player's own demuxer cache is the buffered band. Quantised so a growing cache re-renders a few times a
-- second at most instead of on every property change.
local function cache_sig()
  local d = state.dmx
  if type(d) ~= "table" then return "" end
  local ranges = d["seekable-ranges"]
  if type(ranges) ~= "table" then return "" end
  local dur = propn("duration", 0)
  local parts = {}
  for _, r in ipairs(ranges) do
    local a, b = r["start"] or 0, r["end"] or 0
    if dur > 0 then a, b = math.floor(a / dur * 200), math.floor(b / dur * 200) end
    parts[#parts + 1] = a .. "-" .. b
  end
  return table.concat(parts, ",")
end
mp.observe_property("demuxer-cache-state", "native", function(_, v)
  state.dmx = v
  local sig = cache_sig()
  if sig == state.dmx_sig then return end
  state.dmx_sig = sig
  if state.visible then render() end
end)

mp.add_periodic_timer(1, function()
  if state.demo then return end
  local dir = saildir()
  if not dir then return end
  local raw = readfile(dir .. "/sail-progress.json")
  local t = raw and parsejson(raw) or nil
  if type(t) == "table" and type(t.loaded) == "number" then
    local nl = math.max(0, math.min(1, t.loaded))
    local nd = t.done == true
    if math.abs(nl - state.loaded) >= 0.005 or nd ~= state.loaded_done then
      state.loaded = nl
      state.loaded_done = nd
      if state.visible then render() end
    end
  end
end)

-- Sail data integration ------------------------------------------------------
mp.register_script_message("sail-user-langs", function(json)
  local t = parsejson(json)
  if type(t) == "table" then state.user_langs = t end
  if state.visible then render() end
end)
mp.register_script_message("sail-torrent-subs", function(json)
  local t = parsejson(json)
  if type(t) == "table" then state.torrent_files = t end
  if state.visible then render() end
end)
mp.register_script_message("sail-online-subs", function(json)
  local t = parsejson(json)
  if type(t) == "table" then state.online = t end
  if state.visible then render() end
end)
-- A seek that came from outside the skin (the player script's skip message, a key bound elsewhere) shows the same
-- flash the mouse and the buttons do, so every way of seeking looks the same on screen.
mp.register_script_message("sail-seek-flash", function(sec)
  local d = tonumber(sec) or 0
  if d == 0 then return end
  state.flash = {text = (d > 0 and "+" or "") .. string.format("%g", d) .. "s", tend = mp.get_time() + 1.2}
  show(false)
  mp.add_timeout(1.3, function() if state.visible then render() end end)
end)
mp.register_script_message("sail-osc-show", function() if not state.locked then show(false) end end)
-- Sail watches the real cursor itself (the skin cannot see a still one) and asks for the layout to go. A pointer
-- resting on the layout keeps it: the same rule as the skin's own idle check.
mp.register_script_message("sail-osc-hide", function()
  if state.hover_id or state.preview or state.menu then return end
  hide()
end)
mp.register_script_message("sail-osc-refresh", function() if state.visible then render() end end)

-- demo mode for screenshots: sail-demo <menu|bar>
mp.register_script_message("sail-demo", function(menu)
  state.demo = true
  state.loading = false
  state.buffering = false
  state.load_err = nil
  state.user_langs = {"English", "Arabic", "French"}
  state.torrent_files = {{name = "Dune.Part.1080p.en", lang = "English", fmt = "SRT"}}
  state.online = {
    English = {
      {name = "OpenSubtitles", note = "Best match", fmt = "SRT"},
      {name = "Subdl", note = "98% match", fmt = "VTT"},
      {name = "Community", note = "Hearing impaired", fmt = "SRT"},
    },
    Arabic = {{name = "OpenSubtitles", note = "Best match", fmt = "SRT"}},
    French = {{name = "OpenSubtitles", note = "Best match", fmt = "VTT"}},
  }
  state.sub_sel_group = "lang"; state.sub_sel_lang = 1; state.sub_sel_variant = 2
  state.pn = {single = false, has_prev = true, has_next = true,
    prev_name = "Show.Name.S01E03.1080p.WEB.mkv", next_name = "Show.Name.S01E05.1080p.WEB.mkv",
    prev_idx = 3, next_idx = 5, count = 10,
    prev_thumb = os.getenv("SAIL_DEMO_THUMB_PREV") or "", next_thumb = os.getenv("SAIL_DEMO_THUMB_NEXT") or "",
    prev_ep = os.getenv("SAIL_DEMO_EP_PREV") or "", next_ep = os.getenv("SAIL_DEMO_EP_NEXT") or "",
    prev_title = os.getenv("SAIL_DEMO_TITLE_PREV") or "", next_title = os.getenv("SAIL_DEMO_TITLE_NEXT") or "",
    prev_plot = os.getenv("SAIL_DEMO_PLOT_PREV") or "", next_plot = os.getenv("SAIL_DEMO_PLOT_NEXT") or "",
    art_bg = os.getenv("SAIL_DEMO_ART_BG") or "", art_logo = os.getenv("SAIL_DEMO_ART_LOGO") or ""}
  state.sub_base = 92
  state.menu = (menu ~= "" and menu ~= "bar" and menu ~= "arrows" and menu ~= "arrows-prev" and menu ~= "sublift" and menu ~= "locked" and menu ~= "loading") and menu or nil
  show(true)
  state.lift = state.locked and 0 or 1
  sub_apply()
  if menu == "arrows" or menu == "arrows-prev" then
    local which = menu == "arrows" and "next" or "prev"
    state.mouse.x = which == "next" and ((L.w or 1280) - 50 * (L.s or 1)) or (50 * (L.s or 1))
    state.mouse.y = (L.h or 720) / 2
    state.hover_arrow = "pvarrow:" .. which
    state.preview = which
    render()
  elseif menu == "locked" then
    state.menu = nil
    state.locked = true
    lift_to(0)
    render()
  elseif menu == "loading" then
    state.menu = nil
    state.no_frame = true
    state.loading = true
    render()
  end
end)

mp.observe_property("sub-pos", "native", function(_, sp)
  if not sp then return end
  state.sub_pos = sp
  if state.sub_seen and math.abs(sp - state.sub_seen) < 0.02 then return end
  state.sub_seen = sp
  local ours = false
  for _, v in ipairs(state.sub_mine) do
    if math.abs(sp - v) < 0.02 then ours = true break end
  end
  if not ours then
    -- the user (or a new file) moved it: treat it as the base position
    local h = (L.h and L.h > 0) and L.h or 720
    local s = L.s or 1
    local delta = math.max(0, state.sub_base / 100 * h - (h - 100 * s)) / h * 100
    state.sub_base = state.lift > 0 and (sp + delta * state.lift) or sp
  end
  if state.visible then render() end
end)
for _, p in ipairs({"time-pos", "duration", "pause", "volume", "mute", "speed", "sub-delay", "sub-scale", "track-list", "current-tracks"}) do
  mp.observe_property(p, "native", function()
    state.sub_delay = propn("sub-delay", 0)
    state.sub_scale = propn("sub-scale", 1)
    if state.visible then render() end
  end)
end
state.sub_delay = propn("sub-delay", 0)
state.sub_scale = propn("sub-scale", 1)
state.sub_pos = propn("sub-pos", 100)
state.sub_base = propn("sub-pos", 92)
state.sub_seen = state.sub_base

msg.info("sail-osc loaded")
`
