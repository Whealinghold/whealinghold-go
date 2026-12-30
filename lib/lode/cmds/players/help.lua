-- help [topic]: text files under help/ (lode/util/help.lua, doc/lib/texts.md).
local Command = inherit("lode/cmds/command")
local Help = setmetatable({}, { __index = Command })
Help.aliases = { "/help" }

function Help:run(who, w) who:show(load_object("lode/util/help").text(who.role, w)) end

return Help
