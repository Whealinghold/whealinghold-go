-- Boxes with a border and an optional title (doc/lib/conventions.md, "Output").
--   local Box = load_object("lode/util/box")
--   send(id, Box.draw("Line one\nLine two", {title = "Notice", width = 40}))
--   send(id, Box.draw_for(id, text, {border = {"#ff5533", "#3355ff"}}))  -- fits the window
-- Box.draw_for also uses the player's own border colour when they set one (doc/lib/theme.md).
-- opts: title (plain text), width (whole box, borders included), style ("single", "double"
-- or "ascii") and border (a colour, a gradient, or false). A key you leave out comes from the
-- game's default: game/config/box.lua over lode/defaults/box.lua. `text` is markup, so escape
-- player text first.
-- The driver turns the box glyphs into + - | for a client without UTF-8, lowers colours the
-- client cannot show, and a reader client gets the title and the text but none of the border.
local Text = load_object("lode/util/text")
local Config = load_object("lode/util/config")
local Box = {}

-- tl, tr, bl, br, horizontal, vertical
local STYLES = {
  single = {"┌", "┐", "└", "┘", "─", "│"},
  double = {"╔", "╗", "╚", "╝", "═", "║"},
  ascii  = {"+", "+", "+", "+", "-", "|"},
}

local NAMES = {black = 1, red = 1, green = 1, yellow = 1, blue = 1, magenta = 1, cyan = 1, white = 1}

-- A border spec as a function column -> tag, or nil for no colour. A bad spec is ignored, so a
-- typo in a config file does not break every screen that draws a box.
local function painter(spec, width)
  if type(spec) == "string" then
    local index = spec == "c0" or spec:match("^c[1-9]%d*$") -- no leading zero: {c007} is not a tag
    local tag = spec:match("^#%x%x%x%x%x%x$") or index and tonumber(spec:sub(2)) <= 255 and spec
      or NAMES[spec] and spec
    if tag then return function() return "{" .. tag .. "}" end end
    return nil
  end
  if type(spec) ~= "table" or #spec < 2 then return nil end
  local stops = {}
  for _, c in ipairs(spec) do
    local r, g, b = tostring(c):match("^#(%x%x)(%x%x)(%x%x)$")
    if not r then return nil end
    stops[#stops + 1] = {tonumber(r, 16), tonumber(g, 16), tonumber(b, 16)}
  end
  return function(x)
    local t = (width > 1 and x / (width - 1) or 0) * (#stops - 1)
    local i = math.min(math.floor(t), #stops - 2)
    local f, a, b = t - i, stops[i + 1], stops[i + 2]
    return string.format("{#%02x%02x%02x}", math.floor(a[1] + (b[1] - a[1]) * f + 0.5),
      math.floor(a[2] + (b[2] - a[2]) * f + 0.5), math.floor(a[3] + (b[3] - a[3]) * f + 0.5))
  end
end

-- Border pieces are decoration: hidden from a reader.
local function vis(s) return "{visual}" .. s .. "{/visual}" end
-- The title is the one border part with meaning: a reader hears it.
local function spoken(s) return "{reader}" .. s .. ":{/reader}" end

-- shortcut: a word longer than the box overflows the right border, and a title wider
-- than the box widens it; counts characters, not cells, so CJK text misaligns.
function Box.draw(text, opts)
  local cfg = Config.get("box")
  local given = opts or {}
  -- A key the caller left out (nil) comes from the game default; false is a real value.
  opts = setmetatable({}, {__index = function(_, k)
    if given[k] ~= nil then return given[k] end
    return cfg[k]
  end})
  local g = STYLES[opts.style] or STYLES[cfg.style] or STYLES.single
  local tl, tr, bl, br, h, v = unpack(g)
  local title = type(opts.title) == "string" and opts.title ~= "" and opts.title or nil -- else none
  local width = opts.width
  if title then width = math.max(width, Text.width_of(title) + 6) end
  width = math.max(width, 6)
  local paint = painter(opts.border, width)

  -- The glyphs of s, which starts at column x0, in the border colour. Spaces stay plain.
  local function edge(s, x0)
    if not paint then return s end
    local out, x = {}, x0
    for ch in s:gmatch("[%z\1-\127\194-\244][\128-\191]*") do
      out[#out + 1] = ch == " " and ch or paint(x) .. ch
      x = x + 1
    end
    return table.concat(out) .. "{/}"
  end

  local top
  if title then
    local tw = Text.width_of(title)
    top = vis(edge(tl .. h, 0) .. " " .. title .. " " .. edge(string.rep(h, width - 5 - tw) .. tr, 4 + tw))
      .. spoken(title) .. "\n"
  else
    top = vis(edge(tl .. string.rep(h, width - 2) .. tr, 0) .. "\n")
  end

  local out = {top}
  local body = Text.wrap(text, width - 4) .. "\n"
  for line in body:gmatch("(.-)\n") do
    line = (line:gsub("%s+$", "")) -- trailing spaces would push the right border out
    local pad = string.rep(" ", width - 4 - Text.width_of(line))
    if line == "" then out[#out + 1] = vis(edge(v .. string.rep(" ", width - 2) .. v, 0) .. "\n")
    else out[#out + 1] = vis(edge(v, 0) .. " ") .. line .. vis(pad .. " " .. edge(v, width - 1)) .. "\n" end
  end
  out[#out + 1] = vis(edge(bl .. string.rep(h, width - 2) .. br, 0) .. "\n")
  return table.concat(out)
end

-- Box.draw that fits client `id`: opts.width (default from the game config) at most, and no
-- wider than the client's window when it reported one.
function Box.draw_for(id, text, opts)
  local o = {}
  for k, v in pairs(opts or {}) do o[k] = v end
  -- The player's own border colour (their /colour box_border or preset), unless the caller chose one.
  if o.border == nil then o.border = load_object("lode/util/theme").border_for(id) end
  local most = o.width or Config.get("box").width
  local w = tonumber(get_option(id, "width")) or 0
  o.width = w > 0 and math.min(w, most) or most
  return Box.draw(text, o)
end

return Box
