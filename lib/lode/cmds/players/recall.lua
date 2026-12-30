-- /recall: persistence demo. Reads the saved note back.
local Command = inherit("lode/cmds/command")
local Recall = setmetatable({}, { __index = Command })
Recall.slash = true
Recall.needs_room = false

function Recall:accepts(_, rest) return rest == "" end

function Recall:run(who) who:recall() end

return Recall
