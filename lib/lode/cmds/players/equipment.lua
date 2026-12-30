-- equipment: what you wear (doc/lib/slots.md). Only alone, like inventory.
local Command = inherit("lode/cmds/command")
local Equipment = setmetatable({}, { __index = Command })

function Equipment:accepts(_, rest) return rest == "" end

function Equipment:run(who)
  local lines = who:equipment()
  if #lines == 0 then return who:show("You are wearing nothing.\n") end
  who:show("You are wearing:\n" .. table.concat(lines, ".\n") .. ".\n")
end

return Equipment
