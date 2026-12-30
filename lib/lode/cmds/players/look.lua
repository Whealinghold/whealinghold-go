-- look [at <thing>]: the room, or one thing in it or carried.
local Command = inherit("lode/cmds/command")
local Look = setmetatable({}, { __index = Command })
Look.aliases = { "l", "exa", "examine" }

function Look:run(who, word)
  word = word:gsub("^at%s+", "")
  local here = environment(who)
  if word == "" then return who:see_room(true) end
  local o = who.find_in(here, word, who) or who.find_in(who, word)
  who:show(o and (o:long() .. "\n") or ("You see no " .. escape(word) .. " here.\n"))
end

return Look
