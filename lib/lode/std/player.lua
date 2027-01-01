-- A connected player: a living thing with a connection, who is placed in the world.
local Text = load_object("lode/util/text")
local Prefs = load_object("lode/util/prefs")
local Player = setmetatable({}, { __index = inherit("lode/std/living") })
Player.is_player = true

-- A character being played. The name is the character's unique lower-case name;
-- the role comes from the account record (lode/daemons/accounts.lua).
function Player:setup(id, name, role)
  self.id, self.char_name, self.role = id, name, role
end

-- The name that decides the save key is kept here, not in a field: builder code that holds a
-- player handle (an on_enter hook's `who`) can write any field. After an update of this file
-- the table is empty, and a player's name is read once from its field again.
local names = {}
local function nameof(p)
  local n = names[p]
  if not n then n = p.char_name; names[p] = n end
  return n
end
-- Called as a local, never as p:key(): a field written on the object would shadow the method.
local function keyof(p) return "player/" .. nameof(p) end

function Player:name() return nameof(self) end
function Player:short() return nameof(self) end
function Player:long() return escape(nameof(self)) .. " is here." end

-- A link-dead player (kept by the master in a fight) has no connection: say nothing.
function Player:tell(text) if not self.linkdead then send(self.id, text) end end
-- Long text: wrapped to the client's width, and only the half of {visual}/{reader} it shows.
function Player:show(text) if not self.linkdead then send(self.id, Text.wrap_for(self.id, text)) end end

-- For bug reports: where the player is (two strings).
function Player:location()
  local here = environment(self)
  if not here then return "none", "an unknown place" end
  return object_path(here), here:short()
end

-- A call_out target (see /later in master.lua).
function Player:ding() self:tell("Ding!\n") end

-- Persistence demo. The key is "player/<name>"; master.lua only lets this file
-- touch keys under "player/" (valid_save / valid_restore). Names are unique
-- (lode/daemons/accounts.lua), so two characters never share a key.
function Player:key() return keyof(self) end

-- Called by the master when this character starts playing: the saved record decides where.
function Player:enter_world() restore_object(keyof(self), self, "arrived") end

function Player:arrived(key, data, err)
  local w = find_object("lode/daemons/world")
  if err then
    log(key .. ": restore failed: " .. tostring(err)) -- a later save would overwrite the record
    self.no_save = true
  end
  data = type(data) == "table" and data or {}
  self.note, self.tipped = data.note, data.tipped
  if data.brief ~= nil then Prefs.import(self, "brief", data.brief) end -- brief moved to preferences
  if type(data.species) == "string" and not self:set_species(data.species) then
    -- logged; saving would erase the species (and the worn items) until the game file is fixed
    log(key .. ": species did not resolve, not saving this session")
    self.no_save = true
  end
  self.lost = w:unpack(w:join(data.inv, data.lost), self)
  self:refresh_body() -- worn items that no longer fit are cleared and logged
  self.placed = true
  local ok, why = self:move(w:place_for(data.loc))
  if not ok then
    log(key .. ": could not place player: " .. tostring(why))
    self:move(get_object("lode/std/void"))
  end
  self:see_room(true) -- always the full room at login
  -- Offer brief mode once to a reader who has never chosen. Never forced.
  Prefs.store(self, function()
    if Prefs.is_set(self, "brief") or self.tipped then return end
    local ok, on = pcall(function()
      return get_option(self.id, "reader") == "on" or get_option(self.id, "mtts_reader") == "on"
    end)
    if ok and on then
      self:show("Tip: /brief on shows only room names and exits when you move. Use look for the full room.\n")
      self.tipped = true -- told once: saved so later logins stay quiet
      self:save()
    end
  end)
end

-- Show the room I am in. Brief mode (my setting) shows the title only, unless `full`.
-- Use this after a teleport or a builder move; look and login pass full=true.
function Player:see_room(full)
  local here = environment(self)
  if here then self:show(here:describe(self, { brief = Prefs.get(self, "brief") and not full })) end
end

-- The record: note, room path and what is carried (see doc/contracts/object-model.md). Not
-- written before the saved record arrived, or it would erase it.
function Player:save()
  if not self.placed or self.no_save then return end
  local here = environment(self)
  save_object(keyof(self), {
    v = 1, species = self:species_name(), note = self.note, tipped = self.tipped, loc = here and object_path(here),
    inv = find_object("lode/daemons/world"):pack(self), lost = self.lost,
  })
end

-- Items do not survive a logout unless they persist (already saved by save()).
function Player:remove()
  local w = find_object("lode/daemons/world")
  for _, o in ipairs(all_inventory(self)) do w:wipe(o) end -- a carried bag's contents go too
  local here = environment(self)
  if here then here:tell_room(escape(nameof(self)) .. " leaves.\n", self) end
  names[self] = nil
end

function Player:recall() restore_object(keyof(self), self, "recalled") end

-- "/saved": list_objects calls listed() later, with every saved player key.
function Player:saved() list_objects("player/", self, "listed") end

function Player:listed(prefix, keys, err)
  if err then return self:tell("Could not list: " .. escape(err) .. "\n") end
  self:tell(#keys .. " saved under " .. prefix .. ": " .. escape(table.concat(keys, ", ")) .. "\n")
end

-- restore_object calls this later, as its own apply.
function Player:recalled(key, data, err)
  if err then return self:tell("Could not load: " .. escape(err) .. "\n") end
  if not data or data.note == nil then return self:tell("Nothing saved yet.\n") end
  self.note = data.note
  self:tell("Your note: " .. escape(data.note or "") .. "\n")
end

return Player
