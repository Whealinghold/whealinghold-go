-- The few commands that move a player around the world: look, go, get, drop, inventory.
-- Cmd.run(player, line) returns true if the line was a command, false to let it be chat.
local Cmd = {}

local DIRS = {
  n = "north", s = "south", e = "east", w = "west", u = "up", d = "down",
  ne = "northeast", nw = "northwest", se = "southeast", sw = "southwest",
}
for _, d in pairs({ "north", "south", "east", "west", "up", "down", "northeast", "northwest", "southeast", "southwest", "in", "out" }) do
  DIRS[d] = d
end

local function look(who, word)
  word = word:gsub("^at%s+", "")
  local here = environment(who)
  if word == "" then return who:see_room(true) end
  local o = who.find_in(here, word, who) or who.find_in(who, word)
  who:show(o and (o:long() .. "\n") or ("You see no " .. escape(word) .. " here.\n"))
end

local function inventory(who)
  local names = {}
  for _, o in ipairs(all_inventory(who)) do names[#names + 1] = escape(o:short()) end
  who:show(#names == 0 and "You are carrying nothing.\n"
    or ("You are carrying: " .. table.concat(names, ", ") .. ".\n"))
end

local function said(who, _, msg) who:show(msg .. "\n") end

-- wear / remove take something you carry; equipment lists what is worn (doc/lib/slots.md).
local function carried(who, w, ask)
  if w == "" then return who:show(ask .. " what?\n") end
  local o = who.find_in(who, w)
  if not o then who:show("You are not carrying " .. escape(w) .. ".\n") end
  return o
end

local function wear(who, w)
  local o = carried(who, w, "Wear")
  if o then said(who, who:wear(o)) end
end

local function remove(who, w)
  local o = carried(who, w, "Remove")
  if o then said(who, who:unwear(o)) end
end

local function equipment(who)
  local lines = who:equipment()
  if #lines == 0 then return who:show("You are wearing nothing.\n") end
  who:show("You are wearing:\n" .. table.concat(lines, ".\n") .. ".\n")
end

-- /brief on|off: travel shows only the room title; look is always full. A preference
-- (lode/util/prefs.lua), so /pref brief works too.
local function brief(who, w)
  local Prefs = load_object("lode/util/prefs")
  w = w:lower()
  if w == "on" or w == "off" then
    Prefs.set(who, "brief", w)
    return who:show(w == "on" and "Brief mode on. Moving shows only the room name and exits. Use look for the full room.\n"
      or "Brief mode off.\n")
  end
  who:show("Brief mode is " .. (Prefs.get(who, "brief") and "on" or "off") .. ". Use /brief on or /brief off.\n")
end

-- help [topic]: text files under help/ (lode/util/help.lua, doc/lib/texts.md).
local function help(who, w) who:show(load_object("lode/util/help").text(who.role, w)) end

local VERBS = {
  ["/brief"] = brief,
  help = help, ["/help"] = help,
  look = look, l = look,
  i = inventory, inv = inventory, inventory = inventory, -- (only alone, see Cmd.run)
  wear = wear, remove = remove, equipment = equipment, -- (equipment only alone, see Cmd.run)
  get = function(who, w) if w == "" then return who:show("Get what?\n") end said(who, who:take(w)) end,
  drop = function(who, w) if w == "" then return who:show("Drop what?\n") end said(who, who:drop(w)) end,
  go = function(who, w)
    local dir = DIRS[w] or w
    local ok, why = who:go(dir)
    if ok then who:see_room() else who:show(why .. "\n") end
  end,
}
VERBS.take, VERBS.grab = VERBS.get, VERBS.get
VERBS.exa, VERBS.examine = look, look

-- A game adds its own verb: Cmd.add("shout", function(who, rest) ... end). It cannot replace a
-- shipped verb, so an upgrade never changes what a game's verb means. Call it from the game
-- master's create(); a reload of this file forgets added verbs.
function Cmd.add(verb, fn)
  verb = tostring(verb):lower()
  if not verb:match("^[%a][%a%d_]*$") or type(fn) ~= "function" then error("Cmd.add: bad verb or function", 2) end
  if VERBS[verb] or DIRS[verb] then error("Cmd.add: " .. verb .. " is a shipped verb", 2) end
  VERBS[verb] = fn
end

function Cmd.run(who, line)
  local verb, rest = line:match("^%s*(%S+)%s*(.-)%s*$")
  if not verb then return false end
  verb = verb:lower()
  local run = VERBS[verb]
  if not run and DIRS[verb] and rest == "" then run, rest = VERBS.go, verb end
  if (run == inventory or run == equipment) and rest ~= "" then return false end -- "i think so" is chat
  if not run then return false end
  if not environment(who) then
    who:show("You are still arriving.\n")
    return true
  end
  run(who, rest)
  return true
end

return Cmd
