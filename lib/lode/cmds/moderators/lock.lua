-- /lock <account or character> [reason]: lock an account. Needs account.lock, which the accounts
-- service checks again, with a rate limit and an audit record (lode/daemons/accounts.lua).
local Command = inherit("lode/cmds/command")
local Lock = setmetatable({}, { __index = Command })
Lock.slash = true
Lock.needs_room = false
Lock.perm = "account.lock"

function Lock:run(who, rest, ctx)
  local target, why = rest:match("^(%S+)%s*(.*)$")
  ctx.master.accounts:lock(who.id, target, why ~= "" and why or nil)
end

return Lock
