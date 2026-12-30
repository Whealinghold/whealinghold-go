-- The input prompt line, and /prompt (kept as a short way into /pref: lode/util/prefs.lua).
-- The settings are the player's preferences "prompt" (on or off) and "prompt_format" (text with
-- {name}, {room}, {role} fields), saved with the rest of their preferences.
--
--   /prompt              show the setting
--   /prompt on | off     the prompt line comes back / stops
--   /prompt set <text>   turns it on; up to 40 printable ASCII characters; {fields} fill in
--   /prompt reset        back to the game defaults
--
-- Prompts go out with the prompt efun, so clients that separate them (EOR/GA) can.
--
-- This file is also the old per-character prompt state ("state/lode/cmds/prompt/<character>"):
-- a character's first load reads it once to move it into their preferences.
local traits = load_object("lode/std/traits")
local Prefs = load_object("lode/util/prefs")
local Theme = load_object("lode/util/theme")
local Prompt = {}

function Prompt:state_id() return self.owner end

-- The old state arrived (found or not): hand it to the new store and go.
function Prompt:on_restore(found)
  local target = self.target
  local st = found and self:state() or nil
  self.target = nil
  pcall(destruct, self)
  if target then pcall(function() target:legacy_prompt(st) end) end -- the player may have left
end

-- Send the prompt line unless the player turned it off.
function Prompt.show(id, p)
  if Prefs.get(p, "prompt") then prompt(id, Prefs.render(Prefs.get(p, "prompt_format"), p) .. " ") end
end

-- Handle "/prompt ..." and return true, or return false for any other line.
function Prompt.command(p, line, say)
  if line ~= "/prompt" and not line:match("^/prompt%s") then return false end
  local arg = line:sub(8):match("^%s*(.-)%s*$")
  if arg == "on" or arg == "off" then
    Prefs.set(p, "prompt", arg)
    say("Prompt " .. arg .. ".")
  elseif arg == "reset" then
    Prefs.reset(p, "prompt")
    Prefs.reset(p, "prompt_format")
    say("Prompt " .. (Prefs.get(p, "prompt") and "on." or "off."))
  elseif arg == "set" or arg:match("^set%s") then
    local text = arg:sub(4):match("^%s*(.-)$")
    local ok, why = Prefs.set(p, "prompt_format", text)
    say(ok and ("Prompt set to " .. escape(text)) or why)
  else
    say("Prompt is " .. (Prefs.get(p, "prompt") and ("on: " .. escape(Prefs.get(p, "prompt_format"))) or "off")
      .. ". Use /prompt on, /prompt off, /prompt set <text> or /prompt reset.")
  end
  return true
end

-- Wrap the master's enter, input and disconnect applies. Called once from master.lua.
function Prompt.hook(Master)
  local enter, input, disconnect = Master.enter, Master.input, Master.disconnect
  function Master:enter(id, name, role)
    enter(self, id, name, role)
    local p = self.players[id]
    if p then Prefs.store(p, function() Prompt.show(id, p) end) end
  end
  function Master:input(id, line)
    local p = self.players[id]
    if p then
      local function say(text) send(id, text .. "\n") end
      if Prompt.command(p, line, say) or Prefs.command(p, line, say) or Theme.command(p, line, say, self.accounts) then return Prompt.show(id, p) end
    end
    input(self, id, line)
    p = self.players[id]
    if p then Prompt.show(id, p) end
  end
  function Master:disconnect(id)
    local p = self.players[id]
    if p then Prefs.release(p) end
    return disconnect(self, id)
  end
end

traits.uses(Prompt, load_object("lode/std/persistent"))

return Prompt
