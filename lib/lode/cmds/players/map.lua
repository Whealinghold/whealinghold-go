-- /map: send our position as GMCP, or a text line for clients without it.
local Command = inherit("lode/cmds/command")
local Map = setmetatable({}, { __index = Command })
Map.slash = true
Map.needs_room = false

function Map:accepts(_, rest) return rest == "" end

function Map:run(who, _, ctx) ctx.master:map(who) end

return Map
