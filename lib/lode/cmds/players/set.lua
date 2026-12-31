-- /set [colour|utf8|reader|emoji <value>]: how output is drawn for this client.
local Command = inherit("lode/cmds/command")
local Set = setmetatable({}, { __index = Command })
Set.slash = true
Set.needs_room = false

function Set:run(who, rest, ctx) ctx.master:set(who, rest) end

return Set
