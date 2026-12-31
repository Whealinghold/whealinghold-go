-- An area: the rooms under one directory of game/domains/ (doc/lib/areas.md, ADR 0014).
-- area.lua files are built by the area { } constructor (lode/std/prelude.lua), which keeps the
-- checked fields under _name, _world, _owner, _clock and _game so the methods can use the names.
-- std stores world and owner and never reads them; game is opaque plain data, copied on read.
local Area = {}
Area.is_area = true
Area.logged = Area.logged or {} -- text -> true: one log line per text (up to 64 texts)
Area.nlogged = Area.nlogged or 0
Area.seen = Area.seen or {}     -- directory -> "ok" | "default" | "broken": counts a change, not a lookup

local IDENT = "^[a-z][a-z0-9_]*$"

local function count(name, label) pcall(metric_count, name, 1, label) end

local function once(text)
  if Area.logged[text] then return end
  if Area.nlogged >= 64 then return end -- past the cap, say nothing: a bad name on a hot path must not flood the log
  Area.logged[text], Area.nlogged = true, Area.nlogged + 1
  log(text)
end

local function shown(v) return (tostring(v):gsub("%c", "?"):sub(1, 200)) end

local function deep(v)
  if type(v) ~= "table" then return v end
  local out = {}
  for k, x in pairs(v) do out[k] = deep(x) end
  return out
end

function Area:name() return self._name or self._dir or "" end
function Area:world() return self._world end
function Area:owner() return self._owner end
function Area:clock() return self._clock end
function Area:game() return deep(self._game or {}) end

-- The area with no file: the directory name and nothing else ("" for rooms outside domains/).
function Area.default(dir) return setmetatable({ _dir = dir }, { __index = Area }) end

local function note(dir, state)
  if Area.seen[dir] == state then return end
  Area.seen[dir] = state
  count("time_area_loads", state)
  if state == "broken" then count("time_config_errors", "area") end
end

-- The area of the room program at `path`. Never nil, never raises. A broken file is logged once and
-- gives the default area. shortcut: a broken file is parsed again on each lookup (a good one is
-- cached by load_object); upgrade if a broken area ever makes a hot path slow.
function Area.of(path)
  local dir = type(path) == "string" and path:match("^game/domains/([^/]+)/")
  if not dir then return Area.default("") end
  local file = "game/domains/" .. dir .. "/area"
  if #dir > 32 or not dir:match(IDENT) then
    -- No file is read from such a directory. If one is there, say so once: it is a silent mistake.
    local ok, has = pcall(has_program, file)
    if ok and has and Area.seen[dir] ~= "ignored" then
      Area.seen[dir] = "ignored"
      count("time_area_loads", "default")
      count("time_config_errors", "area")
      once("area: game/domains/" .. shown(dir) .. "/area.lua: the directory name must be a lower case word " ..
        "(a-z, 0-9, _) of at most 32 characters; the file is not read")
    end
    return Area.default(dir)
  end
  if not has_program(file) then
    note(dir, "default")
    return Area.default(dir)
  end
  local ok, res = pcall(load_object, file)
  if ok and not (type(res) == "table" and res.is_area) then ok, res = false, file .. ".lua: does not return area { }" end
  if not ok then
    note(dir, "broken")
    once("area: " .. shown(res))
    return Area.default(dir)
  end
  res._dir = dir
  note(dir, "ok")
  return res
end

-- The clock name for a place (doc/lib/calendar.md, "Which clock a room uses"): the room's own, the
-- area's, the area's world, then the site default. A name not in the registry is logged, counted
-- and skipped. `where` names the room for the log.
function Area.resolve_clock(room_clock, area, where)
  local T = find_object("lode/daemons/clocks")
  if not T then return "main" end
  local function pick(name, who)
    if name == nil then return nil end
    if T:has(name) then return name end
    count("time_fallbacks", "clock")
    once("time: " .. who .. " names the clock '" .. shown(name) .. "', which does not exist; using the next step")
  end
  local world = area:world()
  return pick(room_clock, shown(where))
    or pick(area:clock(), "area '" .. shown(area:name()) .. "'")
    or (world and T:world_clock(world))
    or T:default_name()
end

return Area
