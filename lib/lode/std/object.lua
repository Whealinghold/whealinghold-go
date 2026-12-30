-- Base of everything that can sit in a container (doc/lib/objects.md).
-- The driver owns containment (environment, all_inventory, move_object). This file adds the
-- policy: names, and a move that asks permission first and tells everyone after.
local Object = {}

-- Name for messages. Builder classes keep it in the `name` field; a player overrides this.
function Object:short() return self.name or "something" end
function Object:long() return self.desc or "You see nothing special." end

-- True if `word` (what a player typed) names this object.
function Object:matches(word)
  word = word:lower()
  for _, id in ipairs(self.ids or { self:short() }) do
    if id:lower() == word then return true end
  end
  return false
end

local REASON = {
  loop = "That would put it inside itself.",
  full = "There is no room for it.",
  deep = "That is nested too deeply.",
  dying = "That place is falling apart.",
}

-- Ask hook m of o. True allows. Anything else, or an error, refuses with a capped reason.
local function ask(o, m, ...)
  local f = o and o[m]
  if not f then return true end
  local ok, r = pcall(f, o, ...)
  if ok and r == true then return true end
  if not ok then log(m .. " failed in " .. object_name(o) .. ": " .. tostring(r)) end
  return false, type(r) == "string" and ok and r:sub(1, 200) or "You can't do that."
end

-- Tell hook m of o. A failure is logged and changes nothing.
local function notify(o, m, ...)
  local f = o and o[m]
  if not f then return end
  local ok, err = pcall(f, o, ...)
  if not ok then log(m .. " failed in " .. object_name(o) .. ": " .. tostring(err)) end
end

-- Move into dest (nil: to nowhere). Returns true, or false and a reason for the player.
-- Order: dest:accept, from:release (true allows), the driver's move, then the notifications
-- from:_leave, dest:_enter and self:on_moved. A notification cannot undo the move.
function Object:move(dest)
  if dest ~= nil and not objectp(dest) then return false, "That place is gone." end
  local from = environment(self)
  if from == dest then return true end
  local ok, why = ask(dest, "accept", self, from)
  if ok then ok, why = ask(from, "release", self, dest) end
  if not ok then return false, why end
  local moved, reason = move_object(self, dest)
  if not moved then return false, REASON[reason] or "You can't do that." end
  notify(from, "_leave", self, dest)
  notify(dest, "_enter", self, from)
  notify(self, "on_moved", from, dest)
  return true
end

-- Hooks a container runs after a move. A builder's on_enter / on_leave is optional.
function Object:_enter(what, from) if self.on_enter then self:on_enter(what, from) end end
function Object:_leave(what, to) if self.on_leave then self:on_leave(what, to) end end

return Object
