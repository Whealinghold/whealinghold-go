-- The builder layer (ADR 0007). The master's prelude(path) gives each builder file the
-- constructors room, item and npc. A file just says what the thing is:
--
--   return room { name = "Square", desc = "...", exits = { north = "gate" } }
--
-- The constructor checks the fields against lode/std/schema.lua and returns a class that inherits
-- the std class and keeps the fields as class data. Errors name the field and say what to do.
local Schema = load_object("lode/std/schema")
local Prelude = {}

-- Warnings for the files loaded so far: path -> { sentence, ... }. A file's entry is made again each
-- time it loads, so a fixed file has none. lode/util/lint.lua reads it for `just check-game`.
Prelude.warnings = {}

local Species = load_object("lode/util/species")
local Covers = load_object("lode/util/covers")
local suggest = load_object("lode/util/suggest").hint

local function kind_of(v)
  return type(v) == "table" and "table" or type(v)
end

-- A room path written in a file at `dir`: a bare name is next to the file, "../" works, a
-- leading "/" is the lib root. Returns the path or nil.
local function resolve(dir, target, rooted)
  local parts = {}
  if not rooted and target:sub(1, 1) ~= "/" then
    for seg in dir:gmatch("[^/]+") do parts[#parts + 1] = seg end
  end
  for seg in target:gmatch("[^/]+") do
    if seg == ".." then
      if #parts == 0 then return nil end
      parts[#parts] = nil
    elseif seg ~= "." then
      parts[#parts + 1] = seg
    end
  end
  local path = table.concat(parts, "/")
  if path == "" or #path > 110 or not path:match("^[a-z0-9_/%-]+$") then return nil end
  return path
end

local function check_strings(v, where)
  if type(v) ~= "table" then error(where .. ": expected a list of strings, got " .. kind_of(v), 0) end
  for i, s in ipairs(v) do
    if type(s) ~= "string" or #s > 64 then error(where .. "[" .. i .. "]: expected a short string, got " .. kind_of(s), 0) end
  end
end

local CHECK = {
  string = function(v, where)
    if type(v) ~= "string" then error(where .. ": expected a string, got " .. kind_of(v), 0) end
    if #v > 4000 then error(where .. ": longer than 4000 bytes", 0) end
  end,
  number = function(v, where)
    if type(v) ~= "number" then error(where .. ": expected a number, got " .. kind_of(v), 0) end
  end,
  boolean = function(v, where)
    if type(v) ~= "boolean" then error(where .. ": expected true or false, got " .. kind_of(v), 0) end
  end,
  strings = check_strings,
  species = function(v, where)
    local ok, why = Species.resolve(v)
    if not ok then error(where .. ": " .. why, 0) end
  end,
  covers = function(v, where)
    check_strings(v, where)
    local _, why = Covers.parse_covers(v)
    if why then error(where .. why:gsub("^covers", ""), 0) end
  end,
  data = function(v, where)
    local ok, why = Species.plain(v)
    if not ok then error(where .. ": " .. why, 0) end
  end,
  label = function(v, where)
    if type(v) ~= "string" then error(where .. ": expected a string, got " .. kind_of(v), 0) end
    if #v < 1 or #v > 40 or v:find("%c") then error(where .. ": expected 1 to 40 printable characters", 0) end
  end,
  ident = function(v, where)
    if type(v) ~= "string" then error(where .. ": expected a string, got " .. kind_of(v), 0) end
    if #v > 32 or not v:match("^[a-z][a-z0-9_]*$") then
      error(where .. ": expected a lower case word (a-z, 0-9, _), at most 32 characters", 0)
    end
  end,
  hook = function(v, where)
    if type(v) ~= "function" then error(where .. ": expected a function, got " .. kind_of(v), 0) end
  end,
}

-- Exits become { dir = "resolved/path" }; the targets are not loaded here.
local function exits(v, where, dir)
  if type(v) ~= "table" then error(where .. ": expected a table of exits, got " .. kind_of(v), 0) end
  local out = {}
  for d, t in pairs(v) do
    if type(d) ~= "string" or #d > 24 or not d:match("^[a-z][a-z ]*$") then
      error(where .. ": bad exit name " .. tostring(d) .. " (use a-z and spaces, at most 24)", 0)
    end
    local to = type(t) == "table" and t.to or t
    if type(to) ~= "string" then
      error(where .. "." .. d .. ": expected a room path or { to = ... }, got " .. kind_of(t), 0)
    end
    out[d] = resolve(dir, to) or error(where .. "." .. d .. ": '" .. to .. "' is not a valid room path", 0)
  end
  return out
end

-- Spawn paths start at the lib root, so the same text works from any file.
local function spawn(v, where)
  if type(v) ~= "table" then error(where .. ": expected a list of { path, max = n }, got " .. kind_of(v), 0) end
  local out = {}
  for i, s in ipairs(v) do
    local at = where .. "[" .. i .. "]"
    if type(s) ~= "table" or type(s[1]) ~= "string" then error(at .. ": expected { \"path\", max = n }", 0) end
    local max = s.max or 1
    if type(max) ~= "number" or max < 1 or max > 20 or max ~= math.floor(max) then
      error(at .. ".max: expected a whole number from 1 to 20", 0)
    end
    out[i] = { resolve("", s[1], true) or error(at .. ": '" .. s[1] .. "' is not a valid program path", 0), max = max }
  end
  return out
end

-- A clock name: also checked against the registry when there is one. The check is made again when
-- the clock is looked up, because the registry can change (doc/lib/calendar.md).
function CHECK.clockname(v, where)
  CHECK.ident(v, where)
  local T = find_object("lode/daemons/clocks")
  local set = {}
  for _, n in ipairs(T and T:names() or {}) do set[n] = true end
  if next(set) and not set[v] then
    error(where .. ": unknown clock '" .. v .. "'" .. suggest(v, set), 0)
  end
end

local function build(kind, dir, spec)
  local def = Schema[kind]
  if type(spec) ~= "table" or getmetatable(spec) ~= nil then
    error(kind .. ": expected a table of fields, like " .. kind .. " { name = ..., desc = ... }", 0)
  end
  local class = {}
  for k, v in pairs(spec) do
    local where = kind .. "." .. tostring(k)
    local t = type(k) == "string" and def.fields[k]
    if not t then
      error(where .. ": unknown field" .. (type(k) == "string" and suggest(k, def.fields) or ""), 0)
    end
    t = t:gsub("!$", "")
    if t == "exits" then v = exits(v, where, dir)
    elseif t == "spawn" then v = spawn(v, where)
    else CHECK[t](v, where) end
    class[def.keep and def.keep[k] or k] = v
  end
  for f, t in pairs(def.fields) do
    if t:sub(-1) == "!" and class[def.keep and def.keep[f] or f] == nil then error(kind .. "." .. f .. ": required", 0) end
  end
  -- Something the builder layer accepts but the lib never uses: say so, once, in plain words.
  local warns = {}
  for f, why in pairs(def.unused or {}) do
    if spec[f] ~= nil then warns[#warns + 1] = kind .. "." .. f .. ": " .. why end
  end
  table.sort(warns)
  return setmetatable(class, { __index = load_object(def.base) }), warns
end

-- species { ... } for game/species files: checks the shape and returns the table. Bases are
-- looked up when the species is used, not here, so two species may sit in any load order.
local function species(path)
  return function(spec)
    local good, why = Species.check(spec)
    if not good then error(path .. ".lua: species: " .. why, 0) end
    return good
  end
end

-- The globals for the file at `path`: the constructors, each knowing the file's directory.
function Prelude.env(path)
  local dir = path:match("^(.*)/[^/]*$") or ""
  local env = { species = species(path) }
  for kind, def in pairs(Schema) do
    if type(def) == "table" and def.base then -- (the driver adds an __index field to the file's table)
    env[kind] = function(spec)
      local ok, res, warns = pcall(build, kind, dir, spec)
      -- Lua's own position would point at a tail call, so the message names the file itself.
      if not ok then error(path .. ".lua: " .. res, 0) end
      Prelude.warnings[path] = #warns > 0 and warns or nil
      for _, w in ipairs(warns) do log(path .. ".lua: warning: " .. w) end
      return res
    end
    end
  end
  return env
end

return Prelude
