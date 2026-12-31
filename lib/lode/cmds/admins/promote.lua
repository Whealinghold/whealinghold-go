-- /promote <character> <role>: change a character's role. This folder lets admins and above type
-- it. Whether the change is allowed is the accounts service's call: it needs role.set, which admin
-- and site_owner have by default (doc/lib/accounts.md, "Changing a role").
local Command = inherit("lode/cmds/command")
local Promote = setmetatable({}, { __index = Command })
Promote.slash = true
Promote.needs_room = false
Promote.perm = "role.set"

function Promote:run(who, rest, ctx)
  local target, role = rest:match("^(%S+)%s*(.*)$")
  ctx.master.accounts:promote(who.id, target, role)
end

return Promote
