-- The ancestor of every command file, in lode/cmds/<role>s/<verb>.lua (doc/lib/commands.md).
-- Cmd.run finds the file for a verb and calls :invoke, so counting, logging and any guard
-- for all commands live here. A command file overrides :run, and where it needs to :accepts.
--
--   local Command = inherit("lode/cmds/command")
--   local Wave = setmetatable({}, { __index = Command })
--   Wave.aliases = { "w" }                  -- other verbs for the same command
--   function Wave:run(who, rest, ctx) who:show("You wave.\n") end
--   return Wave
--
-- Cmd sets these on the command object when it loads the file:
--   name   the file name, which is also the verb (typed "/name" when slash is true)
--   role   the role whose folder holds it; rank is that role's rank (1 is the lowest)
local Command = {}

Command.aliases = {} -- more verbs that run this command
Command.slash = false -- true: the verb is typed "/name", never "name"
Command.syntax = nil -- parts of the text after the verb (lode/util/args.lua); run gets them in ctx.args
Command.perm = nil -- a permission (defaults/accounts.lua) that lets a lower role run it too
Command.always = false -- true: runs even while a question (lode/util/modal.lua) is open
Command.needs_room = true -- false: also runs before the player has arrived in a room (/quit)
Command.audit = nil -- true: invoke logs who ran it. Unset: only commands above the lowest role

-- Whether this line is the command. `verb` is the word typed (a verb or an alias) and `rest` the
-- text after it. Return false to leave the line as chat ("i think so" is not "i").
function Command:accepts(_, _) return true end

-- Do the work. Override this. ctx is { verb = the word typed, master = the master object, args = the
-- parts of the text if the command has a syntax }; a
-- command that needs a service reaches it through ctx.master (ctx.master.accounts, .bugs).
function Command:run(_, _, _) end

-- A metric label: the text cut down to what metric_count takes (letters, digits and "_", 32 long).
local function label(text) return (tostring(text):gsub("[^%w_]", "_"):sub(1, 32)) end

-- The one way Cmd starts a command. Every run is tracked here, for every command and every role:
--   wheal_lib_command{<verb>}       runs of each command (the file name, so aliases count together)
--   wheal_lib_command_role{<role>}  runs by the role of the player
-- Cmd.run adds wheal_lib_command_denied{<verb>} for a slash command refused to a lower role. The
-- driver already times every apply, so a slow or failing command shows in its apply metrics.
-- Staff commands are also logged (who and which, never the text). Then it runs.
function Command:invoke(who, rest, ctx)
  pcall(metric_count, "command", 1, label(self.name))
  pcall(metric_count, "command_role", 1, label(who.role or "none"))
  local audit = self.audit
  if audit == nil then audit = (self.rank or 1) > 1 end
  if audit then log("command " .. self.name .. " by " .. who:name() .. " (" .. tostring(who.role) .. ")") end
  if self.syntax then
    local args, why = load_object("lode/util/args").parse(rest, self.syntax, self.name)
    if not args then return who:show(escape(why) .. "\n") end
    ctx.args = args
  end
  self:run(who, rest, ctx)
end

-- Helpers for commands that act on what the player carries or takes.
-- who:take, who:drop, who:wear and who:unwear answer (ok, message): show the message.
function Command:said(who, _, msg) who:show(msg .. "\n") end

-- The thing named by w in the player's inventory, or nil after telling the player.
function Command:carried(who, w, ask)
  if w == "" then return who:show(ask .. " what?\n") end
  local o = who.find_in(who, w)
  if not o then who:show("You are not carrying " .. escape(w) .. ".\n") end
  return o
end

return Command
