-- Accuracy levels and their formats (doc/lib/calendar.md, "How exact the time is"). Pure: no clock,
-- no state; the Time daemon and the time and date verbs both use it.
--   Timefmt.levels()          -> levels, why   the game's levels, or the shipped ones and the reason
--   Timefmt.text()            -> text, whys    the three sentences, each falling back on its own
--   Timefmt.validate(levels)  -> nil | why
--   Timefmt.effective(levels, pref, ceiling) -> the less exact of the two levels
--   Timefmt.render(fmt, fields, extra)       -> escaped text, "" when every token is empty
-- A format is checked when the config is read, so play never meets a bad one.
local Config = load_object("lode/util/config")
local Suggest = load_object("lode/util/suggest")
local Timefmt = {}

local MAX_LEVELS, MAX_FMT, MAX_TEXT = 16, 120, 120
local NUMBER = { year = true, era_year = true, month = true, day = true, weekday = true, hour = true, minute = true, second = true }
local WORD = { era = true, month_name = true, weekday_name = true, daypart = true, season = true }
local LEVEL_KEYS = { name = true, time = true, date = true }
local TEXT_KEYS = { off = true, no_time = true, no_date = true }

local function shown(v) return (tostring(v):gsub("%c", ""):sub(1, 40)) end

-- A format as a list: a string is literal text, a table is { name, pad, kind } where kind is
-- "number", "word", "moon" or "extra". Returns nil and why for a bad format.
local function parse(fmt)
  if type(fmt) ~= "string" then return nil, "expected text, got " .. type(fmt) end
  if #fmt > MAX_FMT then return nil, "longer than " .. MAX_FMT .. " characters" end
  if fmt:find("%c") then return nil, "has a control character" end
  local parts, lit, i = {}, {}, 1
  while i <= #fmt do
    local c, two = fmt:sub(i, i), fmt:sub(i, i + 1)
    if two == "{{" or two == "}}" then lit[#lit + 1] = c; i = i + 2
    elseif c == "}" then return nil, "a lone } at " .. i .. " (write }} for a brace)"
    elseif c == "{" then
      local name, e = fmt:match("^{([%w_%.]+)}()", i)
      local pad
      if not name then name, pad, e = fmt:match("^{([%w_%.]+):(%w*)}()", i) end
      if not name then return nil, "a bad { at " .. i .. " (write {{ for a brace)" end
      local kind
      if NUMBER[name] then kind = "number"
      elseif WORD[name] then kind = "word"
      elseif name:match("^moon%.[a-z][a-z0-9_]*$") and #name <= 29 then kind = "moon"
      elseif name:match("^[a-z][a-z_]*$") and #name <= 24 and name ~= "moon" then kind = "extra"
      else return nil, "unknown field '" .. shown(name) .. "'" end
      if pad then
        local n = kind == "number" and pad:match("^0([1-6])$")
        if not n then return nil, "bad padding ':" .. shown(pad) .. "' (only a number takes :01 to :06)" end
        pad = tonumber(n)
      end
      if #lit > 0 then parts[#parts + 1] = table.concat(lit); lit = {} end
      parts[#parts + 1] = { name = name, pad = pad, kind = kind }
      i = e
    else lit[#lit + 1] = c; i = i + 1 end
  end
  if #lit > 0 then parts[#parts + 1] = table.concat(lit) end
  return parts
end

-- True if the format needs the fields the calendar's hook adds.
function Timefmt.needs_extra(fmt)
  local parts = parse(fmt)
  for _, p in ipairs(parts or {}) do
    if type(p) == "table" and p.kind == "extra" then return true end
  end
  return false
end

-- fields is what cal:fields gives, extra what the hook added (may be nil). Every shown value is
-- escaped, so a name with a { or a tag cannot inject markup. A token the calendar lacks (a moon,
-- an extra) is empty; a format whose tokens are all empty gives "": there is nothing to say.
function Timefmt.render(fmt, fields, extra)
  local parts = parse(fmt)
  if not parts or #parts == 0 then return "" end
  local out, tokens, filled = {}, 0, 0
  for _, p in ipairs(parts) do
    if type(p) == "string" then out[#out + 1] = escape(p)
    else
      tokens = tokens + 1
      local v
      if p.kind == "moon" then v = (fields.moon or {})[p.name:sub(6)]
      elseif p.kind == "extra" then v = (extra or {})[p.name]
      else v = fields[p.name] end
      if p.kind == "number" and type(v) == "number" then
        v = string.format("%0" .. (p.pad or 1) .. ".0f", v)
      end
      v = type(v) == "string" and v or (type(v) == "number" and string.format("%.0f", v)) or ""
      if v ~= "" then filled = filled + 1 end
      out[#out + 1] = escape(v)
    end
  end
  if tokens > 0 and filled == 0 then return "" end
  return table.concat(out)
end

-- nil if the levels are fine, else why. Level names are checked first, then each format.
function Timefmt.validate(levels)
  if type(levels) ~= "table" or #levels < 1 or #levels > MAX_LEVELS then
    return "levels: expected a list of 1 to " .. MAX_LEVELS .. " levels"
  end
  local seen = {}
  for i, l in ipairs(levels) do
    local n = type(l) == "table" and l.name
    if type(n) ~= "string" or #n > 24 or not n:match("^[a-z][a-z_]*$") or seen[n] then
      return "levels: level " .. i .. " has a missing, bad or repeated name"
    end
    seen[n] = true
    for k in pairs(l) do
      if not LEVEL_KEYS[k] then
        return "levels: level '" .. n .. "' has an unknown field '" .. shown(k) .. "'" .. Suggest.hint(tostring(k), LEVEL_KEYS)
      end
    end
    for _, k in ipairs({ "time", "date" }) do
      if l[k] ~= nil then
        local _, why = parse(l[k])
        if why then return "levels: level '" .. n .. "' " .. k .. ": " .. why end
      end
    end
  end
end

-- The game's levels, or the shipped ones and why. Never raises.
function Timefmt.levels()
  local ok, levels = pcall(function() return Config.get("calendar").levels end)
  local why = not ok and ("calendar config not loaded: " .. tostring(levels)) or Timefmt.validate(levels)
  if why then return load_object("lode/defaults/calendar").levels, why end
  return levels
end

-- The sentences the verbs say. A bad or missing one is the shipped one; whys lists what was wrong.
function Timefmt.text()
  local shipped = load_object("lode/defaults/calendar").text
  local ok, cfg = pcall(function() return Config.get("calendar").text end)
  local out, whys = {}, {}
  if not ok then cfg = nil -- Timefmt.levels reports a config that does not load
  elseif type(cfg) ~= "table" then
    if cfg ~= nil then whys[1] = "text: expected a table" end
    cfg = nil
  end
  for k in pairs(cfg or {}) do
    if not TEXT_KEYS[k] then whys[#whys + 1] = "text: unknown field '" .. shown(k) .. "'" .. Suggest.hint(tostring(k), TEXT_KEYS) end
  end
  for k, d in pairs(shipped) do
    local v = cfg and cfg[k]
    if v ~= nil and not (type(v) == "string" and #v >= 1 and #v <= MAX_TEXT and not v:find("%c")) then
      whys[#whys + 1] = "text." .. k .. ": expected 1 to " .. MAX_TEXT .. " printable characters"
      v = nil
    end
    out[k] = v or d
  end
  table.sort(whys)
  return out, whys
end

-- The level to show: the less exact (later in the list) of the player's choice and the clock's
-- ceiling. A pref that is not a level (the list changed since it was saved) counts as the first;
-- a ceiling that is not a level fails closed to the least exact level.
function Timefmt.effective(levels, pref, ceiling)
  local pi, ci, pf, cf = 1, 1, false, false
  if ceiling ~= nil then ci = #levels end
  for i, l in ipairs(levels) do
    if l.name == pref then pi, pf = i, true end
    if l.name == ceiling then ci, cf = i, true end
  end
  if not pf or (ceiling ~= nil and not cf) then pcall(metric_count, "time_fallbacks", 1, "level") end
  return levels[math.max(pi, ci)]
end

return Timefmt
