-- Player colour preferences: which colour each kind of output is drawn in (doc/lib/theme.md).
--
--   local Theme = load_object("lode/util/theme")
--   -- In your master's create: a role of your own, and a preset that colours it.
--   Theme.role("shop_name", { default = "bright_magenta", help = "Shop names." })
--   Theme.preset("swamp", { exits = "darkolivegreen3", shop_name = "#9cff00" }, "Mud and moss.")
--   -- Anywhere later:
--   send(id, Theme.paint(player, "shop_name", escape(name)))   --> "{c13}The Anvil{/}"
--
-- A role is a kind of output ("exits", "room_title"). Its colour for a player is the first of:
-- the player's own value, the player's preset (or the game's) if it names the role, the role's
-- default. "none" as a player's value for a role means the role's default and skips the preset.
-- Colours are written as lode/util/colour.lua reads them. Values are saved as hidden preferences
-- (colour_<role>, colour_preset), so they live in the character's prefs document. Register roles
-- and presets from your master's create; a reload of this file clears them.
local Prefs = load_object("lode/util/prefs")
local Colour = load_object("lode/util/colour")
local Config = load_object("lode/util/config")
local Theme = {}

local roles, role_order, presets, preset_order = {}, {}, {}, {}

local function check_for(def)
  return function(raw)
    local spec, why = Colour.parse(raw)
    if not spec then return why end
    if spec.stops and #spec.stops > 1 and not def.gradient then return "That one takes a single colour." end
  end
end

-- def: default (a colour text, or nil for no colour), gradient (true: more than one colour is
-- allowed), help (one line). Registering a name again replaces it.
function Theme.role(name, def)
  if type(name) ~= "string" or not name:match("^[a-z][a-z_]*$") then error("bad role name", 2) end
  def = def or {}
  if def.default ~= nil and not Colour.parse(def.default) then error("role " .. name .. ": bad default colour", 2) end
  if not roles[name] then role_order[#role_order + 1] = name end
  roles[name] = def
  Prefs.define("colour_" .. name,
    { type = "text", default = "", max = 80, hidden = true, check = check_for(def), help = def.help })
end

-- map: role name -> colour text. A role the preset leaves out uses its default. help: one line.
function Theme.preset(name, map, help)
  if type(name) ~= "string" or not name:match("^[a-z][a-z0-9_]*$") or name == "none" then
    error("bad preset name", 2)
  end
  for role, text in pairs(map or {}) do
    if not Colour.parse(text) then error("preset " .. name .. ": bad colour for " .. tostring(role), 2) end
  end
  if not presets[name] then preset_order[#preset_order + 1] = name end
  presets[name] = { map = map or {}, help = help }
end

Prefs.define("colour_preset", { type = "text", default = "", max = 24, hidden = true,
  help = "The colour preset, or none.",
  check = function(raw)
    local n = raw:lower()
    if n ~= "none" and not presets[n] then return "No such preset. Type /colour presets to list them." end
  end })

-- The preset name in force for a player: theirs, else the game's. nil for none.
local function preset_of(p)
  local n
  if p and p.is_player and Prefs.is_set(p, "colour_preset") then
    n = Prefs.get(p, "colour_preset"):lower()
  else
    n = Config.get("theme").preset
  end
  return type(n) == "string" and presets[n] and n or nil
end

-- The colour of `role` for player p (nil for the game's own look): spec, where it came from
-- ("yours", "preset" or "default"), and its text. nil when the role has no colour at all.
function Theme.resolve(p, role)
  local def = roles[role]
  if not def then return nil end
  local viewer = p and p.is_player and p or nil
  if viewer and Prefs.is_set(viewer, "colour_" .. role) then
    local text = Prefs.get(viewer, "colour_" .. role)
    local spec = Colour.parse(text)
    if spec and not spec.none then return spec, "yours", text end
    if spec then return def.default and Colour.parse(def.default) or nil, "default", def.default end
  end
  local n = preset_of(viewer)
  local text = n and presets[n].map[role]
  if text then return Colour.parse(text), "preset", text end
  return def.default and Colour.parse(def.default) or nil, "default", def.default
end

-- The markup that starts the role's colour for p, or nil.
function Theme.open(p, role) return Colour.open((Theme.resolve(p, role))) end

-- text in the role's colour for p. text is markup: escape player text first.
function Theme.paint(p, role, text)
  local open = Theme.open(p, role)
  if not open then return text end
  return open .. text .. "{/}"
end

-- The box border for the player on connection id, in the form lode/util/box.lua takes, or nil to
-- leave it to the game's box defaults.
function Theme.border_for(id)
  local p = Prefs.player(id)
  local spec = p and Theme.resolve(p, "box_border")
  if not spec or #spec.stops == 0 then return nil end
  if #spec.stops == 1 then return spec.stops[1] end
  local out = {}
  for _, tag in ipairs(spec.stops) do out[#out + 1] = Colour.hex(tag) end
  return out
end

-- /colour ------------------------------------------------------------------------------

local USAGE = "Use /colour <role> <colour>, /colour <role> none, /colour preset <name>, /colour presets,"
  .. " /colour copy <character> or /colour reset."

-- The role table, one line per role: the role in its colour, the colour in words, where it came from.
local function role_list(p)
  local rows, w1, w2 = {}, 0, 0
  for _, r in ipairs(role_order) do
    local spec, source, text = Theme.resolve(p, r)
    text = text and escape(text) or "-"
    rows[#rows + 1] = { r, Colour.open(spec), text, source }
    w1, w2 = math.max(w1, #r), math.max(w2, #text)
  end
  local lines = {}
  for _, row in ipairs(rows) do
    local name = row[2] and (row[2] .. row[1] .. "{/}") or row[1]
    lines[#lines + 1] = name .. string.rep(" ", w1 - #row[1] + 2) .. row[3]
      .. string.rep(" ", w2 - #row[3] + 2) .. row[4]
  end
  return table.concat(lines, "\n")
end

-- Copy the colour settings of another character on this account. Settings arrive asynchronously.
function Theme.copy(p, name, say, accounts)
  local sibs = accounts and accounts:siblings(p.id) or {}
  local real
  for _, n in ipairs(sibs) do
    if n:lower() == name:lower() then real = n end
  end
  if not real then
    say("No other character on your account is called that."
      .. (#sibs > 0 and (" Yours: " .. escape(table.concat(sibs, ", ")) .. ".") or ""))
    return
  end
  local src = clone_object("lode/util/prefstore")
  src.owner, src.readonly = real, true
  src:when_ready(function()
    local vals = src:values()
    pcall(destruct, src)
    if not objectp(p) then return end
    local found = false
    local names = { "colour_preset" }
    for _, r in ipairs(role_order) do names[#names + 1] = "colour_" .. r end
    for _, n in ipairs(names) do
      if vals[n] ~= nil then found = true end
    end
    if not found then return p:tell(escape(real) .. " has no colour settings to copy.\n") end
    for _, n in ipairs(names) do
      if vals[n] ~= nil then Prefs.set(p, n, vals[n]) else Prefs.reset(p, n) end
    end
    p:tell("Copied the colour settings of " .. escape(real) .. ".\n")
  end)
  src:restore()
  say("Copying the colour settings of " .. escape(real) .. "...")
end

-- Handle "/colour ..." (or "/color") and return true, or return false for any other line. say(text)
-- replies. accounts is the accounts service, for /colour copy.
function Theme.command(p, line, say, accounts)
  local arg = line:match("^/colou?r$") and "" or line:match("^/colou?r%s+(.-)%s*$")
  if not arg then return false end
  local word, rest = arg:match("^(%S*)%s*(.*)$")
  word = word:lower()

  if arg == "" then
    -- The preset name comes from a registered preset, never from player text.
    local title = "Your colours (preset: " .. (preset_of(p) or "none") .. ")"
    say(load_object("lode/util/box").draw_for(p.id, role_list(p), { title = title }) .. USAGE)
  elseif word == "presets" then
    local mine, lines = preset_of(p), {}
    for _, n in ipairs(preset_order) do
      lines[#lines + 1] = "  " .. n .. (n == mine and " (in use)" or "") .. (presets[n].help and (" - " .. escape(presets[n].help)) or "")
    end
    say("Presets:\n" .. table.concat(lines, "\n") .. "\nUse /colour preset <name>.")
  elseif word == "preset" then
    if rest == "" then
      say("Your preset is " .. (preset_of(p) or "none") .. ". Type /colour presets to list them.")
    elseif rest:lower() == "reset" then
      Prefs.reset(p, "colour_preset")
      say("Preset is " .. (preset_of(p) or "none") .. " (the game's choice).")
    else
      local ok, why = Prefs.set(p, "colour_preset", rest:lower())
      say(ok and ("Preset is now " .. escape(rest:lower()) .. ".") or why)
    end
  elseif word == "reset" and rest == "" then
    Prefs.reset(p, "colour_preset")
    for _, r in ipairs(role_order) do Prefs.reset(p, "colour_" .. r) end
    say("All your colour settings are cleared.")
  elseif word == "copy" then
    if rest == "" then say("Use /colour copy <character>, one of your other characters.")
    else Theme.copy(p, rest, say, accounts) end
  else
    local role = word == "reset" and rest:lower() or word
    if not roles[role] then
      say("No such colour role '" .. escape(role) .. "'. Type /colour to list them.")
    elseif word == "reset" then
      Prefs.reset(p, "colour_" .. role)
      say(role .. " is back to the preset or default colour.")
    elseif rest == "" then
      local _, source, text = Theme.resolve(p, role)
      say(role .. " is " .. escape(text or "no colour") .. " (" .. source .. ").")
    else
      local ok, why = Prefs.set(p, "colour_" .. role, rest)
      if ok then
        local spec = Colour.parse(rest)
        local shown = spec.none and "the default" or escape(rest:lower())
        say(role .. " is now " .. shown .. ". " .. Theme.paint(p, role, "Like this."))
      else
        say(why)
      end
    end
  end
  return true
end

-- The shipped roles and presets -------------------------------------------------------------

Theme.role("room_title", { default = "bold", help = "The room's name." })
Theme.role("room_desc", { help = "The room's description." })
Theme.role("exits", { default = "cyan", help = "The exits of a room." })
Theme.role("room_items", { help = "Things lying in a room." })
Theme.role("room_npcs", { help = "Creatures in a room." })
Theme.role("room_players", { help = "Other players in a room." })
Theme.role("box_border", { gradient = true, help = "The border of boxes and menus. One colour or more." })

Theme.preset("ice", {
  room_title = "bold lightskyblue1", room_desc = "lightsteelblue1", exits = "deepskyblue1",
  room_items = "lightskyblue3", room_npcs = "steelblue1", room_players = "bright_cyan",
  box_border = "#bfe9ff #2a6fdb",
}, "Frosty blues.")

Theme.preset("fire", {
  room_title = "bold orangered1", room_desc = "navajowhite1", exits = "orange1",
  room_items = "gold3", room_npcs = "bright_red", room_players = "#ff8c00",
  box_border = "#ff3d00 #ffb300",
}, "Flame reds and oranges.")

Theme.preset("poison", {
  room_title = "bold chartreuse1", room_desc = "palegreen1", exits = "springgreen2",
  room_items = "darkolivegreen3", room_npcs = "bright_green", room_players = "#9cff00",
  box_border = "#39ff14 #0b6623",
}, "Greens, toxic and deep.")

Theme.preset("lode", {
  room_title = "bold #e6b450", room_desc = "#c8c8c8", exits = "#5ccfe6",
  room_items = "#bae67e", room_npcs = "#ffa759", room_players = "#d4bfff",
  box_border = "#e6b450 #5ccfe6",
}, "Lode's own palette: gold on slate.")

return Theme
