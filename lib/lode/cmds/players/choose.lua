-- /choose <action>: choose what you do at the end of this round (R22). One short line answers (R68).
-- Slash, because a chat line may start with "choose" (Q18). What an action is, is the game's: the fight's
-- check_choice and act hooks. Not in a fight: one line says so.
local Command = inherit("lode/cmds/command")
local Choose = setmetatable({}, { __index = Command })
Choose.slash = true

function Choose:run(who, w)
  w = w:match("^%s*(.-)%s*$")
  if w == "" then return who:show("Use /choose <action>.\n") end
  local fight = find_object("lode/daemons/encounters"):of(who)
  if not fight then return who:show("You are not in a fight.\n") end
  fight:answer_choice(who, w) -- says its own line
end

return Choose
