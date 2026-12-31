-- Something that acts: a player or an NPC. Commands call these (lode/cmds/cmd.lua).
local Living = setmetatable({}, { __index = inherit("lode/std/object") })
Living.is_living = true

-- Species and tags (doc/lib/species.md). The resolved body is runtime state in self._sp; std
-- reads the kinds and ids and nothing else.
local Species = load_object("lode/util/species")
local EMPTY = { body = {}, tags = {} }
local function printable(x) return (tostring(x):sub(1, 60):gsub("%c", "?")) end

-- spec is a species name or an inline table; nil gives the empty species. A species that cannot
-- be resolved is logged once and also gives the empty species: this never raises or refuses.
function Living:set_species(spec)
  local r = EMPTY
  if spec ~= nil then
    local res, why = Species.resolve(spec)
    if res then
      r = res
    else
      log("species of " .. object_name(self) .. " (" .. printable(type(spec) == "string" and spec or "inline") .. "): " .. printable(why))
    end
  end
  self._sp = { name = type(spec) == "string" and r ~= EMPTY and spec or nil, body = r.body, tags = r.tags, game = r.game }
  if self.refresh_body then self:refresh_body() end
  return r ~= EMPTY or spec == nil
end

local function sp(self)
  if not self._sp then
    local ok, cfg = pcall(load_object("lode/util/config").get, "slots")
    self:set_species(ok and cfg.default_species or nil)
  end
  return self._sp
end

function Living:species_name() return sp(self).name end
function Living:body() return sp(self).body end -- list of { id, kind }; do not change it
function Living:has_tag(t) return sp(self).tags[t] == true end
function Living:species_game() return sp(self).game end -- the opaque game table, or nil
function Living:tags()
  local out = {}
  for t in pairs(sp(self).tags) do out[#out + 1] = t end
  table.sort(out)
  return out
end

-- Where it is: the area and the clock name of its environment, the defaults in the void.
local Area = load_object("lode/std/area")
function Living:area()
  local here = environment(self)
  return here and here.area and here:area() or Area.default("")
end
function Living:clock()
  local here = environment(self)
  return here and here.clock and here:clock() or Area.resolve_clock(nil, Area.default(""), "the void")
end

function Living:tell(text) end -- an NPC hears nothing
function Living:show(text) self:tell(text) end

-- The first thing here that answers to `word`, not `self`: this container's contents first.
local function find_in(box, word, except)
  for _, o in ipairs(all_inventory(box)) do
    if o ~= except and o:matches(word) then return o end
  end
end
Living.find_in = find_in

-- Carried persistent items are capped (doc/contracts/object-model.md, rule 7).
function Living:accept(what)
  if what.persist then
    local w = find_object("lode/daemons/world")
    if w and w:count(self) >= w.CAP then return "You are carrying too much." end
  end
  return true
end

-- Walk through an exit. The target is resolved first, so a bad exit changes nothing.
function Living:go(dir)
  local here = environment(self)
  local path = here and here.exits and here.exits[dir]
  if not path then return false, "You can't go that way." end
  local dest = find_object("lode/daemons/world"):room(path)
  if not dest then return false, "You can't go there." end
  return self:move(dest)
end

local function name(o) return escape(o:short()) end

function Living:take(word)
  local here = environment(self)
  local o = here and find_in(here, word, self)
  if not o or o.is_living then return false, "You see no " .. escape(word) .. " here." end
  local ok, why = o:move(self)
  if not ok then return false, why end
  if o.on_get then pcall(o.on_get, o, self) end
  -- The destination first (doc/contracts/object-model.md, rule 5): the floor's own save waits
  -- for its debounce, so without this a crash in between loses the item.
  if o.persist == true and self.save then self:save() end
  here:tell_room(name(self) .. " takes " .. name(o) .. ".\n", self)
  return true, "You take " .. name(o) .. "."
end

function Living:drop(word)
  local here = environment(self)
  local o = find_in(self, word)
  if not o then return false, "You are not carrying " .. escape(word) .. "." end
  if not here then return false, "There is nowhere to put it." end
  local ok, why = o:move(here)
  if not ok then return false, why end
  if o.on_drop then pcall(o.on_drop, o, self) end
  here:tell_room(name(self) .. " drops " .. name(o) .. ".\n", self)
  return true, "You drop " .. name(o) .. "."
end

load_object("lode/std/traits").uses(Living, load_object("lode/std/wearer"))
return Living
