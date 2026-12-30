-- /save <text>: persistence demo. Keeps a note on the character (lode/std/player.lua).
local Command = inherit("lode/cmds/command")
local Save = setmetatable({}, { __index = Command })
Save.slash = true
Save.needs_room = false

function Save:accepts(_, rest) return rest ~= "" end

function Save:run(who, rest)
  who.note = rest
  who:save()
  who:tell("Saved.\n")
end

return Save
