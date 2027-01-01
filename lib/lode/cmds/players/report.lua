-- /report: the newest fight report in full, with nothing cut for the word budget (R66). Slash, because a
-- chat line may start with "report" (Q18).
local Command = inherit("lode/cmds/command")
local Report = setmetatable({}, { __index = Command })
Report.slash = true

function Report:run(who, w)
  local k = load_object("lode/std/encounter").kept(who)
  if not (k and k.full) then return who:show("You have no fight report.\n") end
  who:tell(k.full .. "\n")
end

return Report
