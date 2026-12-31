-- /unlock <account or character>: undo /lock. Needs account.lock (checked by the accounts service).
local Command = inherit("lode/cmds/command")
local Unlock = setmetatable({}, { __index = Command })
Unlock.slash = true
Unlock.needs_room = false
Unlock.perm = "account.lock"

function Unlock:run(who, rest, ctx) ctx.master.accounts:unlock(who.id, rest:match("^(%S+)%s*$")) end

return Unlock
