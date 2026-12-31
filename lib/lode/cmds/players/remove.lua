-- remove <thing>: take off something you wear (doc/lib/slots.md).
local Command = inherit("lode/cmds/command")
local Remove = setmetatable({}, { __index = Command })

function Remove:run(who, w)
  local o = self:carried(who, w, "Remove")
  if o then self:said(who, who:unwear(o)) end
end

return Remove
