-- /left: ask how long is left in this round (R69). One coarse sentence, and only on request: no
-- output or prompt carries a countdown (R65). Slash, because a chat line may start with "left" (Q18).
local Command = inherit("lode/cmds/command")
local Left = setmetatable({}, { __index = Command })
Left.slash = true

function Left:run(who, w)
  local fight = find_object("lode/daemons/encounters"):of(who)
  if not fight then return who:show("You are not in a fight.\n") end
  who:show(fight:left_line())
end

return Left
