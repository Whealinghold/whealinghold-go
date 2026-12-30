-- /quit: leave the game. Works before you have arrived in a room.
local Command = inherit("lode/cmds/command")
local Quit = setmetatable({}, { __index = Command })
Quit.slash = true
Quit.needs_room = false
Quit.always = true

function Quit:accepts(_, rest) return rest == "" end

function Quit:run(who)
  local bye = load_object("lode/util/texts").screen("goodbye", "Goodbye.\n")
  kick(who.id, load_object("lode/util/text").wrap_for(who.id, bye))
end

return Quit
