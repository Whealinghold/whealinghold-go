-- A place. Built by the room { } constructor (lode/std/prelude.lua); the definition (name, desc,
-- exits, spawn) is class data, so editing the file and running update shows at once.
-- A room holds paths to other rooms, never handles (doc/contracts/object-model.md, L4).
local Object = inherit("lode/std/object")
local Area = load_object("lode/std/area")
local Room = setmetatable({}, { __index = Object })
Room.is_room = true

local RESET, RETRY, TRIES = 300, 5, 5

-- The area of this room: the directory after game/domains/ (doc/lib/areas.md). Never nil.
function Room:area() return Area.of(object_path(self)) end

-- The clock name for this room: its own, its area's, its world's, the default (doc/lib/calendar.md).
function Room:clock() return Area.resolve_clock(self._clock, self:area(), object_name(self)) end

-- Fresh state only. The floor comes back later, in floor_restored.
function Room:create()
  self.ready = false
  local w = find_object("lode/daemons/world")
  if w and not self.no_persist and w:persistable(object_path(self)) then
    w:restore_room(self)
  else
    if w and not self.no_persist then log(object_path(self) .. ": name not saveable, the floor will not persist") end
    self.ready = true
  end
  self:top_up()
  call_out(self, "do_reset", self.reset or RESET)
end

-- The saved floor arrived (found or not). Never save before this: it would overwrite it.
function Room:floor_restored(key, data, err)
  local w = find_object("lode/daemons/world")
  if not err and data ~= nil and (type(data) ~= "table" or data.v ~= 1) then err = "unrecognised document" end
  if err then
    self.tries = (self.tries or 0) + 1
    log(key .. ": restore failed (" .. tostring(err) .. "), try " .. self.tries .. " of " .. TRIES)
    if self.tries < TRIES then call_out(self, "restore_floor", RETRY) end
    return
  end
  if data then self.lost = w:unpack(w:join(data.items, data.lost), self) end
  self.ready = true
end

function Room:restore_floor() find_object("lode/daemons/world"):restore_room(self) end

-- Make NPCs (or items) from `spawn` up to their max. A broken file is logged, not fatal.
function Room:top_up()
  for _, s in ipairs(self.spawn or {}) do
    local have = 0
    for _, o in ipairs(all_inventory(self)) do
      if object_path(o) == s[1] then have = have + 1 end
    end
    for _ = have + 1, s.max or 1 do
      local ok, o = pcall(clone_object, s[1])
      if ok then
        o.spawned = true
        move_object(o, self)
      else
        log(object_path(self) .. ": spawn " .. s[1] .. " failed: " .. tostring(o))
      end
    end
  end
end

function Room:do_reset()
  self:top_up()
  if self.on_reset then
    local ok, err = pcall(self.on_reset, self)
    if not ok then log("on_reset failed in " .. object_name(self) .. ": " .. tostring(err)) end
  end
  call_out(self, "do_reset", self.reset or RESET)
end

function Room:mark_dirty()
  local w = find_object("lode/daemons/world")
  if w then w:mark_dirty(self) end
end

function Room:remove()
  local w = find_object("lode/daemons/world")
  if not w then return end
  w:save_room(self)
  -- destruct moves the floor out and leaves it alive: wipe the saved items, or their ids stay
  -- live and the next load of this room cannot rebuild them.
  for _, o in ipairs(all_inventory(self)) do
    if o.persist == true and not o.spawned then w:wipe(o) end
  end
end

-- A persistent item needs a floor that finished loading, and room on it.
function Room:accept(what)
  if what.persist then
    if not self.ready then return "You cannot put that down here right now." end
    local w = find_object("lode/daemons/world")
    if w and w:count(self) >= w.CAP then return "There is too much on the floor." end
  end
  return true
end

function Room:tell_room(text, except)
  for _, o in ipairs(all_inventory(self)) do
    if o ~= except and o.is_living then o:tell(text) end
  end
end

function Room:_enter(what, from)
  if what.persist then self:mark_dirty() end
  if what.is_living then
    self:tell_room(escape(what:short()) .. (from and " arrives.\n" or " appears.\n"), what)
    if what.is_player then
      for _, o in ipairs(all_inventory(self)) do
        if o.is_npc then o:greet(what) end
      end
    end
  end
  Object._enter(self, what, from)
end

function Room:_leave(what, to)
  if what.persist then self:mark_dirty() end
  if what.is_living then self:tell_room(escape(what:short()) .. " leaves.\n", what) end
  Object._leave(self, what, to)
end

-- What a player sees. {visual}/{reader} pairs: the same facts in both modes. opts.brief returns
-- the title and the exits line (travel in brief mode; doc/lib/objects.md). Never blank-line padded.
function Room:describe(viewer, opts)
  local Text = load_object("lode/util/text")
  local Theme = load_object("lode/util/theme") -- the viewer's colours (doc/lib/theme.md)
  local function paint(role, text) return Theme.paint(viewer, role, text) end
  local title = escape(self:short())
  local dirs = {}
  for d in pairs(self.exits or {}) do dirs[#dirs + 1] = d end
  table.sort(dirs)
  local exits
  if #dirs == 0 then
    exits = "There are no obvious exits."
  else
    local shown = {}
    for i, d in ipairs(dirs) do shown[i] = paint("exits", d) end
    exits = "{visual}Exits: " .. table.concat(shown, ", ") .. "{/visual}"
      .. "{reader}" .. (#dirs == 1 and "One exit: " or "Exits: ") .. Text.list(dirs) .. ".{/reader}"
  end
  if opts and opts.brief then
    return "{visual}" .. paint("room_title", title) .. "{/visual}{reader}" .. title .. ".{/reader}\n" .. exits .. "\n"
  end
  local t = {
    "{visual}" .. paint("room_title", title) .. "{/visual}{reader}You are in " .. title .. ".{/reader}",
    paint("room_desc", self:long()),
    exits,
  }
  for _, o in ipairs(all_inventory(self)) do
    if o ~= viewer then
      local role = o.is_npc and "room_npcs" or o.is_player and "room_players" or "room_items"
      t[#t + 1] = paint(role, escape(o:short()) .. (o.is_living and " is here." or " lies here."))
    end
  end
  return table.concat(t, "\n") .. "\n"
end

return Room
