-- The builder layer (ADR 0007). The master's prelude(path) gives each builder file the
-- constructors room, item and npc. A file just says what the thing is:
--
--   return room { name = "Square", desc = "...", exits = { north = "gate" } }
--
-- The constructor checks the fields against lode/std/schema.lua and returns a class that inherits
-- the std class and keeps the fields as class data. Errors name the field and say what to do.
local Schema = load_object("lode/std/schema")
local Prelude = {}

-- Edit distance, for "did you mean".
local function distance(a, b)
  local prev = {}
  for j = 0, #b do prev[j] = j end
  for i = 1, #a do
    local cur = { [0] = i }
    for j = 1, #b do
      local cost = a:sub(i, i) == b:sub(j, j) and 0 or 1
      cur[j] = math.min(prev[j] + 1, cur[j - 1] + 1, prev[j - 1] + cost)
    end
    prev = cur
  end
  return prev[#b]
end

local function suggest(name, fields)
  local best, bd = nil, 3
  for f in pairs(fields) do
    local d = distance(name, f)
    if d < bd then best, bd = f, d end
  end
  return best and (" (did you mean '" .. best .. "'?)") or ""
end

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
    class[k] = v
  end
  for f, t in pairs(def.fields) do
    if t:sub(-1) == "!" and class[f] == nil then error(kind .. "." .. f .. ": required", 0) end
  end
  return setmetatable(class, { __index = load_object(def.base) })
end

-- The globals for the file at `path`: the constructors, each knowing the file's directory.
function Prelude.env(path)
  local dir = path:match("^(.*)/[^/]*$") or ""
  local env = {}
  for kind, def in pairs(Schema) do
    if type(def) == "table" and def.base then -- (the driver adds an __index field to the file's table)
    env[kind] = function(spec)
      local ok, res = pcall(build, kind, dir, spec)
      -- Lua's own position would point at a tail call, so the message names the file itself.
      if not ok then error(path .. ".lua: " .. res, 0) end
      return res
    end
    end
  end
  return env
end

return Prelude
