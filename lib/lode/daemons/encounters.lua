-- Who is in which encounter (doc/prd/tactical-combat.md, R55: a fighter is in at most one
-- encounter at a time). One blueprint, made by the master, so a builder cannot clone a second
-- one with its own books. std/encounter.lua calls claim and release; commands ask of(fighter).
-- gopher-lua has no weak tables, so dead fighters and dead encounters are pruned on use.
-- Limit: a builder can still find_object this daemon and call it, so it is a guard against
-- mistakes in game code, not against a hostile builder.
local Reg = {}

-- The books' size, dead entries included: a number that never falls back is a leak (doc/lib/encounter.md).
local function gauge(self)
  local n = 0
  for _ in pairs(self.map) do n = n + 1 end
  pcall(metric_gauge, "encounter_fighters", n)
end

function Reg:create() self.map = {} end -- fighter -> encounter

-- A dead fighter, or one whose encounter is gone, is in none.
local function live(self, f)
  local e = self.map[f]
  if e ~= nil and objectp(f) and objectp(e) then return e end
  return nil
end

-- The encounter the fighter is in, or nil. It only reads; claim does the pruning.
function Reg:of(f) return live(self, f) end

-- Put f in enc. True, or false and the encounter it is in already.
function Reg:claim(f, enc)
  for k in pairs(self.map) do -- drop the dead (small: only fighters in a fight)
    if not live(self, k) then self.map[k] = nil end
  end
  local e = self.map[f]
  if e ~= nil and e ~= enc then return false, e end
  self.map[f] = enc
  gauge(self)
  return true
end

-- How many entries the books hold, dead ones not yet dropped included (for tests).
function Reg:size()
  local n = 0
  for _ in pairs(self.map) do n = n + 1 end
  return n
end

-- Take f out, only when enc is the encounter that holds it.
function Reg:release(f, enc)
  if self.map[f] == enc then
    self.map[f] = nil
    gauge(self)
  end
end

return Reg
