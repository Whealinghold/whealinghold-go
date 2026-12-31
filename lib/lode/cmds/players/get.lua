-- get <thing>: pick something up.
local Command = inherit("lode/cmds/command")
local Get = setmetatable({}, { __index = Command })
Get.aliases = { "take", "grab" }

function Get:run(who, w)
  if w == "" then return who:show("Get what?\n") end
  self:said(who, who:take(w))
end

return Get
