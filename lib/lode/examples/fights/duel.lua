-- A fight that keeps the reader rules: every fact goes through self:event, so the kit passes it.
-- Try it: Kit = load_object("lode/util/fight_test_kit"); Kit.run{ fight = "lode/examples/fights/duel" }
local Enc = inherit("lode/std/encounter")
local Duel = setmetatable({}, { __index = Enc })

function Duel:act(f, action)
  self:event{ fmt = "%s %s.", args = { f:name(), action }, about = f, prio = 8 }
end

return Duel
