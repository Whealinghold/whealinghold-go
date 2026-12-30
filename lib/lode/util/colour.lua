-- Colour words a player may type, turned into the driver's markup tags (doc/lib/theme.md).
--
--   local Colour = load_object("lode/util/colour")
--   local spec, why = Colour.parse("bold deepskyblue1")  --> { bold = true, stops = {"c39"} }
--   Colour.open(spec)                                    --> "{bold}{c39}"
--   Colour.hex("c39")                                    --> "#00afff"
--
-- A colour is one of: an ANSI name (black red green yellow blue magenta cyan white, bright_<name>,
-- grey), an xterm 256 name (orange1, deepskyblue1, grey50; case and "_" or "-" ignored; c0 to
-- c255 or a bare 0 to 255 for an index), or #rrggbb. A value is an optional leading "bold", then
-- up to 8 colours (more than one is a gradient, for the roles that allow it). "none" or "default"
-- alone parses to { none = true }. Pure functions, no state.
local Colour = {}

local ANSI = { black = 0, red = 1, green = 2, yellow = 3, blue = 4, magenta = 5, cyan = 6, white = 7 }

-- xterm indexes 16 to 255, in order. Where a name repeats, the first index wins (c<N> reaches the rest).
local XTERM = [[
Grey0 NavyBlue DarkBlue Blue3 Blue3 Blue1 DarkGreen DeepSkyBlue4 DeepSkyBlue4 DeepSkyBlue4
DodgerBlue3 DodgerBlue2 Green4 SpringGreen4 Turquoise4 DeepSkyBlue3 DeepSkyBlue3 DodgerBlue1
Green3 SpringGreen3 DarkCyan LightSeaGreen DeepSkyBlue2 DeepSkyBlue1 Green3 SpringGreen3
SpringGreen2 Cyan3 DarkTurquoise Turquoise2 Green1 SpringGreen2 SpringGreen1 MediumSpringGreen
Cyan2 Cyan1 DarkRed DeepPink4 Purple4 Purple4 Purple3 BlueViolet Orange4 Grey37 MediumPurple4
SlateBlue3 SlateBlue3 RoyalBlue1 Chartreuse4 DarkSeaGreen4 PaleTurquoise4 SteelBlue SteelBlue3
CornflowerBlue Chartreuse3 DarkSeaGreen4 CadetBlue CadetBlue SkyBlue3 SteelBlue1 Chartreuse3
PaleGreen3 SeaGreen3 Aquamarine3 MediumTurquoise SteelBlue1 Chartreuse2 SeaGreen2 SeaGreen1
SeaGreen1 Aquamarine1 DarkSlateGray2 DarkRed DeepPink4 DarkMagenta DarkMagenta DarkViolet Purple
Orange4 LightPink4 Plum4 MediumPurple3 MediumPurple3 SlateBlue1 Yellow4 Wheat4 Grey53
LightSlateGrey MediumPurple LightSlateBlue Yellow4 DarkOliveGreen3 DarkSeaGreen LightSkyBlue3
LightSkyBlue3 SkyBlue2 Chartreuse2 DarkOliveGreen3 PaleGreen3 DarkSeaGreen3 DarkSlateGray3
SkyBlue1 Chartreuse1 LightGreen LightGreen PaleGreen1 Aquamarine1 DarkSlateGray1 Red3 DeepPink4
MediumVioletRed Magenta3 DarkViolet Purple DarkOrange3 IndianRed HotPink3 MediumOrchid3
MediumOrchid MediumPurple2 DarkGoldenrod LightSalmon3 RosyBrown Grey63 MediumPurple2
MediumPurple1 Gold3 DarkKhaki NavajoWhite3 Grey69 LightSteelBlue3 LightSteelBlue Yellow3
DarkOliveGreen3 DarkSeaGreen3 DarkSeaGreen2 LightCyan3 LightSkyBlue1 GreenYellow DarkOliveGreen2
PaleGreen1 DarkSeaGreen2 DarkSeaGreen1 PaleTurquoise1 Red3 DeepPink3 DeepPink3 Magenta3 Magenta3
Magenta2 DarkOrange3 IndianRed HotPink3 HotPink2 Orchid MediumOrchid1 Orange3 LightSalmon3
LightPink3 Pink3 Plum3 Violet Gold3 LightGoldenrod3 Tan MistyRose3 Thistle3 Plum2 Yellow3 Khaki3
LightGoldenrod2 LightYellow3 Grey84 LightSteelBlue1 Yellow2 DarkOliveGreen1 DarkOliveGreen1
DarkSeaGreen1 Honeydew2 LightCyan1 Red1 DeepPink2 DeepPink1 DeepPink1 Magenta2 Magenta1
OrangeRed1 IndianRed1 IndianRed1 HotPink HotPink MediumOrchid1 DarkOrange Salmon1 LightCoral
PaleVioletRed1 Orchid2 Orchid1 Orange1 SandyBrown LightSalmon1 LightPink1 Pink1 Plum1 Gold1
LightGoldenrod2 LightGoldenrod2 NavajoWhite1 MistyRose1 Thistle1 Yellow1 LightGoldenrod1 Khaki1
Wheat1 Cornsilk1 Grey100 Grey3 Grey7 Grey11 Grey15 Grey19 Grey23 Grey27 Grey30 Grey35 Grey39
Grey42 Grey46 Grey50 Grey54 Grey58 Grey62 Grey66 Grey70 Grey74 Grey78 Grey82 Grey85 Grey89 Grey93
]]

local NAMES, count = {}, 0
for word in XTERM:gmatch("%S+") do
  local index = 16 + count
  count = count + 1
  local key = word:lower()
  if not NAMES[key] then NAMES[key] = index end
end
Colour.xterm_count = count -- 240: a test checks it

local SYSTEM = { "000000", "800000", "008000", "808000", "000080", "800080", "008080", "c0c0c0",
  "808080", "ff0000", "00ff00", "ffff00", "0000ff", "ff00ff", "00ffff", "ffffff" }
local LEVEL = { 0, 95, 135, 175, 215, 255 }

local BAD = "That is not a colour. Use a name such as red or bright_cyan, an xterm name such as"
  .. " orange1, c0 to c255, or #rrggbb."

-- One word to a tag the renderer knows ("red", "c39", "#33aaff"), or nil.
local function tag_of(tok)
  local hex = tok:match("^#(%x%x%x%x%x%x)$")
  if hex then return "#" .. hex end
  if ANSI[tok] then return tok end
  local bright = tok:match("^bright[_-]?(%a+)$")
  if bright and ANSI[bright] then return "c" .. (ANSI[bright] + 8) end
  if tok == "grey" or tok == "gray" then return "c8" end
  local n = tok:match("^c?(%d+)$")
  if n and not n:match("^0%d") and tonumber(n) <= 255 then return "c" .. n end
  local index = NAMES[(tok:gsub("[_%-]", ""))]
  if index then return "c" .. index end
end

-- Text to a spec { bold, stops = {tag...} } or { none = true }; or nil and a fixed reason (it holds
-- none of the text, so it is safe to show).
function Colour.parse(text)
  if type(text) ~= "string" then return nil, BAD end
  local toks = {}
  for t in text:lower():gmatch("%S+") do toks[#toks + 1] = t end
  if #toks == 0 or #toks > 9 then return nil, BAD end
  if #toks == 1 and (toks[1] == "none" or toks[1] == "default") then return { none = true } end
  local spec, first = { stops = {} }, 1
  if toks[1] == "bold" then spec.bold, first = true, 2 end
  for i = first, #toks do
    local tag = tag_of(toks[i])
    if not tag then return nil, BAD end
    spec.stops[#spec.stops + 1] = tag
  end
  if #spec.stops > 8 then return nil, BAD end
  return spec
end

-- The markup that starts the colour, or nil for none ("{bold}{c39}").
function Colour.open(spec)
  if not spec or spec.none then return nil end
  local out = (spec.bold and "{bold}" or "") .. (spec.stops[1] and ("{" .. spec.stops[1] .. "}") or "")
  return out ~= "" and out or nil
end

-- A tag as #rrggbb (a gradient needs hex), or nil.
function Colour.hex(tag)
  if tag:match("^#%x%x%x%x%x%x$") then return tag end
  local n = tag:match("^c(%d+)$")
  local i = ANSI[tag] or (n and tonumber(n))
  if not i then return nil end
  if i < 16 then return "#" .. SYSTEM[i + 1] end
  if i >= 232 then
    local g = 8 + 10 * (i - 232)
    return string.format("#%02x%02x%02x", g, g, g)
  end
  i = i - 16
  return string.format("#%02x%02x%02x", LEVEL[math.floor(i / 36) + 1], LEVEL[math.floor(i / 6) % 6 + 1],
    LEVEL[i % 6 + 1])
end

return Colour
