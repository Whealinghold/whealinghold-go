-- date: the date on the player's clock. It is the time command (time.lua) with `which` set.
local Time = inherit("lode/cmds/players/time")
local Date = setmetatable({}, { __index = Time })
Date.which = "date"
return Date
