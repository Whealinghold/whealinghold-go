-- go <direction>, or just the direction: n, north, up, in ...
local Command = inherit("lode/cmds/command")
local Go = setmetatable({}, { __index = Command })

local DIRS = {
  n = "north", s = "south", e = "east", w = "west", u = "up", d = "down",
  ne = "northeast", nw = "northwest", se = "southeast", sw = "southwest",
}
Go.aliases = {}
for _, d in ipairs({ "north", "south", "east", "west", "up", "down", "northeast", "northwest", "southeast", "southwest", "in", "out" }) do
  DIRS[d] = d
end
for d in pairs(DIRS) do Go.aliases[#Go.aliases + 1] = d end
table.sort(Go.aliases)

-- "north" alone is a move; "north of here" is chat.
function Go:accepts(verb, rest) return verb == "go" or rest == "" end

function Go:run(who, rest, ctx)
  local w = ctx.verb == "go" and rest or ctx.verb
  local ok, why = who:go(DIRS[w] or w)
  if ok then who:see_room() else who:show(why .. "\n") end
end

return Go
