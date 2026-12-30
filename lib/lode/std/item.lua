-- Something that can be picked up. Built by the item { } constructor (lode/std/prelude.lua).
local Item = setmetatable({}, { __index = inherit("lode/std/object") })

-- Call after the item's saved state changed, so the room that holds it saves again.
function Item:changed()
  local e = environment(self)
  if e and e.mark_dirty then e:mark_dirty() end
end

return Item
