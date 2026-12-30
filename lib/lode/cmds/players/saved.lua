-- /saved: persistence demo. Lists the saved player keys.
local Command = inherit("lode/cmds/command")
local Saved = setmetatable({}, { __index = Command })
Saved.slash = true
Saved.needs_room = false

function Saved:accepts(_, rest) return rest == "" end

function Saved:run(who) who:saved() end

return Saved
