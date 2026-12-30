-- /reset <account or character>: give an account a temporary password. Needs account.reset,
-- which the accounts service checks again, with a rate limit and an audit record.
local Command = inherit("lode/cmds/command")
local Reset = setmetatable({}, { __index = Command })
Reset.slash = true
Reset.needs_room = false
Reset.perm = "account.reset"

function Reset:run(who, rest, ctx) ctx.master.accounts:reset(who.id, rest:match("^(%S+)%s*$")) end

return Reset
