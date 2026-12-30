-- /bug <text>: report a problem. /typo and /idea inherit this and set `kind`.
-- The bug service (lode/daemons/bugs.lua) does the work, rate limits and keeps the reports.
local Command = inherit("lode/cmds/command")
local Bug = setmetatable({}, { __index = Command })
Bug.slash = true
Bug.needs_room = false
Bug.kind = "bug"

function Bug:run(who, rest, ctx) ctx.master.bugs:file(who.id, self.kind, rest) end

return Bug
