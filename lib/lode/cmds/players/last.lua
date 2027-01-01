-- /last [n]: hear the last fight reports again, oldest first, up to 10 (R67). The kept reports stay after
-- the fight, until the next one begins. Slash, because a chat line may start with "last" (Q18).
local Command = inherit("lode/cmds/command")
local Last = setmetatable({}, { __index = Command })
Last.slash = true

local USAGE = "Use /last or /last <number from 1 to 10>.\n"

function Last:run(who, w)
  w = w:match("^%s*(.-)%s*$")
  local n = 1
  if w ~= "" then
    if not w:match("^%d+$") or tonumber(w) < 1 then return who:show(USAGE) end
    n = math.min(tonumber(w), 10) -- 50 gives 10
  end
  local k = load_object("lode/std/encounter").kept(who)
  if not (k and #k.list > 0) then return who:show("You have no fight reports.\n") end
  for i = math.max(1, #k.list - n + 1), #k.list do who:tell(k.list[i] .. "\n") end
end

return Last
