-- The read-only view of the clocks for std code (doc/lib/calendar.md). The master makes the Time daemon
-- with clone_object, so builder code cannot reach it (it could pause or set the world clock). Builders
-- can find_object this file, so it holds the daemon in an upvalue and gives out only plain values.
local View = {}
local T -- the Time daemon; set once by the master

function View:attach(time)
  if T == nil and object_maker(self) == "lode/master.lua" then T = time end
end

function View:has(name) return T ~= nil and T:clock(name) ~= nil end
function View:names() return T and T:names() or {} end
function View:world_clock(world) return T and T:world_clock(world) end
-- The calendar fields now on a clock (with f.extra if extras), or nil and a message.
function View:fields(name, extras)
  if not T then return nil, "There is no clock." end
  return T:fields(name, extras)
end
-- The finest accuracy level a clock may show, or nil.
function View:accuracy_max(name)
  local c = T and T:clock(name)
  return c and c.accuracy_max
end
-- Boundary events: subscribe or leave. Same answers as the daemon's on and off.
function View:on(name, kind, obj)
  if not T then return false, "There is no clock." end
  return T:on(name, kind, obj)
end
function View:off(name, kind, obj) return T ~= nil and T:off(name, kind, obj) end
function View:default_name() return T and T:default_name() or "main" end

return View
