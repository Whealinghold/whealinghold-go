-- /bugs [help | list | show N | claim N ...]: manage reports. Anyone may type it, because
-- "/bugs help" tells a player how to report. The bug service checks the permission of each
-- sub-command (bug.manage, bug.admin) and refuses the rest.
local Command = inherit("lode/cmds/command")
local Bugs = setmetatable({}, { __index = Command })
Bugs.slash = true
Bugs.needs_room = false

function Bugs:run(who, rest, ctx)
  local bugs = ctx.master.bugs
  if rest == "help" then bugs:help(who.id) else bugs:manage(who.id, rest) end
end

return Bugs
