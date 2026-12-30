-- wear <thing>: put on something you carry (doc/lib/slots.md).
local Command = inherit("lode/cmds/command")
local Wear = setmetatable({}, { __index = Command })

function Wear:run(who, w)
  local o = self:carried(who, w, "Wear")
  if o then self:said(who, who:wear(o)) end
end

return Wear
