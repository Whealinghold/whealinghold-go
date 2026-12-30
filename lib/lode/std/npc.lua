-- A simple non-player character. Built by the npc { } constructor. Never saved: the room
-- makes it again from its file at each reset.
local Npc = setmetatable({}, { __index = inherit("lode/std/living") })
Npc.is_npc = true

-- A species written on the npc { } is applied when it is made.
function Npc:create()
  if self.species ~= nil then self:set_species(self.species) end
end

-- Someone arrived. A builder's on_greet wins; else say a line from `talk`, if any.
function Npc:greet(who)
  if self.on_greet then
    local ok, err = pcall(self.on_greet, self, who)
    if not ok then log("on_greet failed in " .. object_name(self) .. ": " .. tostring(err)) end
  elseif self.talk and #self.talk > 0 then
    who:tell(escape(self:short()) .. " says: " .. escape(self.talk[math.random(#self.talk)]) .. "\n")
  end
end

return Npc
