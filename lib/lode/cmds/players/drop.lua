-- drop <thing>: put down something you carry.
local Command = inherit("lode/cmds/command")
local Drop = setmetatable({}, { __index = Command })

function Drop:run(who, w)
  if w == "" then return who:show("Drop what?\n") end
  self:said(who, who:drop(w))
end

return Drop
