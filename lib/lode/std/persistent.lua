-- A trait for objects that keep some state across restarts.
--
--   local Box = {}
--   function Box:state_id() return "box/" .. self.name end  -- a stable name, a-z 0-9 _ - /
--   function Box:on_restore(found, err) ... end             -- optional
--   traits.uses(Box, load_object("lode/std/persistent"))
--
--   box:state().items = {"sword"}   -- put what must survive in the state table
--   box:save()                      -- write it (queued; returns at once)
--   box:restore()                   -- read it back; on_restore runs when it arrives
--
-- The key is "state/" .. object_path(self) .. "/" .. state_id(). The driver supplies
-- the program path, so two programs never share a key; state_id only has to be
-- unique among clones of the same program. The object must come from clone_object.
-- This file builds the key, and master.lua lets only this file touch "state/".
--
-- Only plain data fits in the state: tables, strings, numbers and booleans.
local Persistent = {}

local function key(self)
  local id = self:state_id()
  if type(id) ~= "string" then error("state_id() must return a string", 3) end
  -- The driver knows which program made this object, so the key cannot collide
  -- with an object of another program, whatever state_id returns.
  local path = object_path(self)
  if not path then error("persistent objects must come from clone_object", 3) end
  return "state/" .. path .. "/" .. id
end

-- The table that gets saved. Created on first use.
function Persistent:state()
  local s = rawget(self, "_state")
  if not s then
    s = {}
    self._state = s
  end
  return s
end

function Persistent:save() save_object(key(self), self:state()) end

function Persistent:restore() restore_object(key(self), self, "_restored") end

-- Called when a restore finishes. found is false if nothing was saved. A class
-- overrides this (its own method wins over the trait's).
function Persistent:on_restore(found, err) end

-- restore_object calls this; do not call it yourself.
function Persistent:_restored(_, data, err)
  if data then self._state = data end
  self:on_restore(data ~= nil, err)
end

return Persistent
