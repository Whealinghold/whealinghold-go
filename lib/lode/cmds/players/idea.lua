-- /idea <text>: suggest something. Same as /bug, with another kind (players/bug.lua).
local Bug = inherit("lode/cmds/players/bug")
local Idea = setmetatable({}, { __index = Bug })
Idea.kind = "idea"
return Idea
