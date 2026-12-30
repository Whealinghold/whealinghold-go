-- /later: call_out demo. ding() runs on the player in 2 seconds.
local Command = inherit("lode/cmds/command")
local Later = setmetatable({}, { __index = Command })
Later.slash = true
Later.needs_room = false

function Later:accepts(_, rest) return rest == "" end

function Later:run(who)
  who:tell("Something will happen in 2 seconds.\n")
  call_out(who, "ding", 2)
end

return Later
