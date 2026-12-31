-- The fallback room: always loads, has no exits and is never saved.
local Void = setmetatable({}, { __index = inherit("lode/std/room") })
Void.name, Void.no_persist = "The Void", true
Void.desc = "A grey nothing. Nothing here can be found, and nothing is kept."
return Void
