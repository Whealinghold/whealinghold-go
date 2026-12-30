-- Per-player preferences: one saved document per character, an option schema, and /pref.
--
--   local Prefs = load_object("lode/util/prefs")
--   Prefs.define("colour_room", { type = "bool", default = true, help = "Colour room titles." })
--   Prefs.get(player, "brief")            --> the player's value, else the game default, else the schema's
--   Prefs.set(player, "brief", "on")      --> true, "brief is now on."  (or false, why)
--   Prefs.field("hp", function(player) return player.hp end)   -- a prompt field: {hp}
--
-- Types: "bool" (on/off), "int" (min, max), "enum" (values), "text" (max, printable ASCII).
-- `hidden = true` keeps an option out of the /pref list (it has its own command, e.g. /colour).
-- Game defaults come from game/config/prefs.lua over lode/defaults/prefs.lua. Register options
-- and fields from your master's create; a reload of this file clears them. doc/lib/prefs.md.
local Config = load_object("lode/util/config")
local Prefs = {}

local defs, order, fields = {}, {}, {}
local stores = setmetatable({}, { __mode = "k" }) -- player -> prefstore clone
local byid = setmetatable({}, { __mode = "v" })     -- connection id -> player, while they have a store

local BOOL = { on = true, yes = true, ["true"] = true, ["1"] = true,
  off = false, no = false, ["false"] = false, ["0"] = false }

function Prefs.define(name, def)
  if type(name) ~= "string" or not name:match("^[a-z][a-z_]*$") then error("bad option name", 2) end
  if type(def) ~= "table" or not ({ bool = 1, int = 1, enum = 1, text = 1 })[def.type] then
    error("option " .. name .. ": type must be bool, int, enum or text", 2)
  end
  if not defs[name] then order[#order + 1] = name end
  defs[name] = def
end

function Prefs.field(name, fn)
  if type(name) ~= "string" or not name:match("^[a-z_]+$") or type(fn) ~= "function" then
    error("a field needs a lower-case name and a function", 2)
  end
  fields[name] = fn
end

local function field_names()
  local names = {}
  for n in pairs(fields) do names[#names + 1] = n end
  table.sort(names)
  return names
end

-- Raw text -> typed value, or nil and why.
local function parse(def, raw)
  if def.type == "bool" then
    if type(raw) == "boolean" then return raw end
    local v = BOOL[tostring(raw):lower()]
    if v == nil then return nil, "Use on or off." end
    return v
  elseif def.type == "int" then
    local n = tonumber(raw)
    if not n or n ~= math.floor(n) or n < (def.min or -2 ^ 31) or n > (def.max or 2 ^ 31) then
      return nil, "Use a whole number from " .. (def.min or "any") .. " to " .. (def.max or "any") .. "."
    end
    return n
  elseif def.type == "enum" then
    local s = tostring(raw):lower()
    for _, v in ipairs(def.values) do if v == s then return v end end
    return nil, "Use one of: " .. table.concat(def.values, ", ") .. "."
  end
  if type(raw) ~= "string" or #raw < 1 or #raw > (def.max or 40) or not raw:match("^[\32-\126]+$") then
    return nil, "Use 1 to " .. (def.max or 40) .. " printable letters, digits or symbols."
  end
  if def.check then
    local why = def.check(raw)
    if why then return nil, why end
  end
  return raw
end

local function show(def, v)
  if def.type == "bool" then return v and "on" or "off" end
  return tostring(v)
end

local function default(name)
  local def = defs[name]
  local cfg = Config.get("prefs")[name]
  if cfg ~= nil then
    local v = parse(def, cfg)
    if v ~= nil then return v end
  end
  return def.default
end

-- The prompt template -----------------------------------------------------------------

-- nil if the template is fine, else a reason. "{name}" is a field; "{{" is a literal brace.
function Prefs.check_template(text)
  local i = 1
  while i <= #text do
    if text:sub(i, i + 1) == "{{" then i = i + 2
    elseif text:sub(i, i) == "{" then
      local name = text:match("^{([%a_]+)}", i)
      if not name or not fields[name] then
        return "No such field there. Fields: " .. table.concat(field_names(), ", ") .. ". Use {{{{ for a brace."
      end
      i = i + #name + 2
    else i = i + 1 end
  end
end

-- The template with its fields filled in, escaped for output.
function Prefs.render(text, player)
  local out, i = {}, 1
  while i <= #text do
    if text:sub(i, i + 1) == "{{" then out[#out + 1] = "{"; i = i + 2
    elseif text:sub(i, i) == "{" then
      local name = text:match("^{([%a_]+)}", i)
      if name and fields[name] then
        local ok, v = pcall(fields[name], player)
        v = ok and v ~= nil and tostring(v):gsub("%c", ""):sub(1, 30) or ""
        out[#out + 1] = v
        i = i + #name + 2
      else out[#out + 1] = "{"; i = i + 1 end
    else out[#out + 1] = text:sub(i, i); i = i + 1 end
  end
  return escape(table.concat(out))
end

-- Storage ---------------------------------------------------------------------------

-- The player's store (made on first use). ready, if given, runs once the saved values arrived.
function Prefs.store(p, ready)
  local s = stores[p]
  if not s then
    s = clone_object("lode/util/prefstore")
    s.owner = p:name()
    stores[p] = s
    if p.id then byid[p.id] = p end
    s:restore()
  end
  if ready then s:when_ready(ready) end
  return s
end

-- The player on connection id who has preferences loaded, or nil (a login screen has none).
function Prefs.player(id) return byid[id] end

function Prefs.release(p)
  local s = stores[p]
  stores[p] = nil
  if p.id and byid[p.id] == p then byid[p.id] = nil end
  if s then pcall(destruct, s) end
end

function Prefs.get(p, name)
  if not defs[name] then error("no such option: " .. tostring(name), 2) end
  local v = Prefs.store(p):values()[name]
  if v == nil then return default(name) end
  return v
end

function Prefs.is_set(p, name) return Prefs.store(p):values()[name] ~= nil end

-- Set from text. Returns true and a message, or false and why.
function Prefs.set(p, name, raw)
  local def = defs[name]
  if not def then return false, "No such option." end
  local v, why = parse(def, raw)
  if v == nil then return false, why end
  Prefs.store(p):put(name, v)
  if def.after then def.after(p, v) end
  return true, name .. " is now " .. escape(show(def, v)) .. "."
end

function Prefs.reset(p, name)
  if not defs[name] then return false, "No such option." end
  Prefs.store(p):put(name, nil)
  return true, name .. " is back to " .. escape(show(defs[name], default(name))) .. "."
end

-- Move an old saved value in, unless the player already has one. Used by the player record.
function Prefs.import(p, name, v) Prefs.store(p):import(name, v) end

-- /pref ----------------------------------------------------------------------------

-- Handle "/pref ..." and return true, or return false for any other line. say(text) replies.
function Prefs.command(p, line, say)
  if line ~= "/pref" and not line:match("^/pref%s") then return false end
  local arg = line:sub(6):match("^%s*(.-)%s*$")
  local function one(name)
    local def = defs[name]
    return name .. " = " .. escape(show(def, Prefs.get(p, name))) .. "  (game default "
      .. escape(show(def, default(name))) .. ")" .. (def.help and (" - " .. def.help) or "")
  end
  if arg == "" then
    local lines = {}
    for _, n in ipairs(order) do
      if not defs[n].hidden then lines[#lines + 1] = one(n) end -- hidden: has its own command
    end
    say(table.concat(lines, "\n") .. "\nUse /pref <name> <value> to change one, or /pref reset <name>.")
    return true
  end
  local name, rest = arg:match("^(%S+)%s*(.*)$")
  name = name:lower()
  if name == "reset" then
    local target = rest:lower()
    if not defs[target] then say("No such option '" .. escape(rest) .. "'. Type /pref to list them.")
    else say(select(2, Prefs.reset(p, target))) end
  elseif not defs[name] then
    say("No such option '" .. escape(name) .. "'. Type /pref to list them.")
  elseif rest == "" then
    say(one(name))
  else
    say(select(2, Prefs.set(p, name, rest)))
  end
  return true
end

-- The shipped options and prompt fields -------------------------------------------------

Prefs.define("brief", { type = "bool", default = false,
  help = "Moving shows only the room name and exits (look shows it all)." })
Prefs.define("prompt", { type = "bool", default = false, help = "Send a prompt line after each command." })
Prefs.define("prompt_format", { type = "text", default = ">", max = 40, check = Prefs.check_template,
  help = "The prompt text. Fields: {name} {room} {role}.",
  after = function(p) Prefs.set(p, "prompt", "on") end })

Prefs.field("name", function(p) return p:name() end)
Prefs.field("room", function(p)
  local here = environment(p)
  return here and here:short() or ""
end)
Prefs.field("role", function(p) return p.role end)

return Prefs
