-- Calling hooks that builder or game code may override (doc/lib/slots.md, doc/contracts/object-model.md).
--   ask(o, m, ...)    -> true, or false and a reason (capped at 200 bytes)
--   notify(o, m, ...) -> false if the hook raised, else true (callers may ignore it)
-- Both call hook m of o under pcall. A missing hook allows. A failure is logged.
local Hooks = {}

-- Ask hook m of o. True allows. Anything else, or an error, refuses with a capped reason.
function Hooks.ask(o, m, ...)
  local f = o and o[m]
  if not f then return true end
  local ok, r = pcall(f, o, ...)
  if ok and r == true then return true end
  if not ok then log(m .. " failed in " .. object_name(o) .. ": " .. tostring(r)) end
  return false, type(r) == "string" and ok and r:sub(1, 200) or "You can't do that."
end

-- Tell hook m of o. A failure is logged and changes nothing; it is reported to the caller as false.
function Hooks.notify(o, m, ...)
  local f = o and o[m]
  if not f then return true end
  local ok, err = pcall(f, o, ...)
  if not ok then log(m .. " failed in " .. object_name(o) .. ": " .. tostring(err)) end
  return ok
end

return Hooks
