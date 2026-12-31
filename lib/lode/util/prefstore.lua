-- One character's saved preferences (made by lode/util/prefs.lua). The state is
-- { v = { name = value }, migrated = true }; a value that is absent means "use the default".
local traits = load_object("lode/std/traits")
local Persistent = load_object("lode/std/persistent")
local Store = {}

-- A store with `readonly` set reads another character's values (/colour copy) and never writes.
function Store:save()
  if not self.readonly then return Persistent.save(self) end
end

function Store:state_id() return self.owner end

function Store:values()
  local s = self:state()
  if type(s.v) ~= "table" then s.v = {} end
  return s.v
end

function Store:put(name, value)
  self:values()[name] = value
  self:save()
end

-- Runs fn now, or when the saved values arrive.
function Store:when_ready(fn)
  if self.loaded then return fn() end
  self.waiting = self.waiting or {}
  self.waiting[#self.waiting + 1] = fn
end

-- An old value (from the player record): kept only if the player has no value yet.
function Store:import(name, value)
  if self.loaded then
    if self:values()[name] == nil then self:put(name, value) end
  else
    self.pending = self.pending or {}
    self.pending[name] = value
  end
end

-- The old /prompt state (lode/cmds/prompt.lua) arrives here once, for a character with no
-- migrated store. st is nil if nothing was saved.
function Store:legacy_prompt(st)
  local v = self:values()
  if st and st.mode and v.prompt == nil then v.prompt = st.mode == "on" end
  if st and type(st.text) == "string" and v.prompt_format == nil then
    v.prompt_format = (st.text:gsub("{", "{{"))
  end
  self:finish()
end

function Store:finish()
  local s = self:state()
  for name, value in pairs(self.pending or {}) do
    if self:values()[name] == nil then self:values()[name] = value end
  end
  self.pending = nil
  if not s.migrated then s.migrated = true end
  self:save()
  self.loaded = true
  local waiting = self.waiting or {}
  self.waiting = nil
  for _, fn in ipairs(waiting) do pcall(fn) end
end

function Store:on_restore(found)
  if self.readonly or (found and self:state().migrated) then return self:finish() end
  local old = clone_object("lode/cmds/prompt")
  old.owner, old.target = self.owner, self
  old:restore()
end

traits.uses(Store, Persistent)

return Store
