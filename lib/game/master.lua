-- Your game's master object. The driver loads this file (-master game/master). It inherits
-- the shipped master, so Lode upgrades reach your game without a merge. Add your own commands,
-- hooks and settings here, or in game/config/, game/std/, game/cmds/ and game/domains/.
--
-- A hook you define replaces the shipped one of the same name, so call the parent when you want
-- both: Base.enter(self, id, name, role).
local Base = inherit("lode/master")

local Game = setmetatable({}, { __index = Base })

Game.requires_lode = "0.1" -- the Lode release this game was written for

function Game:create()
  Base.create(self)
  -- self:command("/shout", function(master, player, args) ... end)
  -- load_object("lode/cmds/cmd").add("wave", function(player, rest) ... end)
end

return Game
