-- /typo <text>: report a typo. Same as /bug, with another kind (players/bug.lua).
local Bug = inherit("lode/cmds/players/bug")
local Typo = setmetatable({}, { __index = Bug })
Typo.kind = "typo"
return Typo
