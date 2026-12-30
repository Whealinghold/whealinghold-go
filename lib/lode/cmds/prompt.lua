-- The input prompt: short, the same every time, and the player's to turn off or change.
-- One clone per connected character (made by hook() below). The setting lives in the
-- persistent state "state/lode/cmds/prompt/<character>", so it survives logout.
--
--   /prompt              show the setting
--   /prompt on | off     the prompt line comes back / stops
--   /prompt set <text>   turns it on; up to 40 printable ASCII characters; markup in it is escaped
--   /prompt reset        defaults: "> ", and on or off as DEFAULT_MODE says
--
-- Prompts go out with the prompt efun, so clients that separate them (EOR/GA) can.
-- Policy: the prompt starts OFF until a player turns it on. Set DEFAULT_MODE to "on" to
-- make it the default (the std lib's exact-output tests then need to expect "> ").
local traits = load_object("lode/std/traits")
local Prompt = {}

local DEFAULT, MAXLEN, DEFAULT_MODE = ">", 40, "off"

local function is_off(s) return (s.mode or DEFAULT_MODE) == "off" end

function Prompt:state_id() return self.owner end

local function tell(self, text) send(self.id, text .. "\n") end

-- Send the prompt line unless the player turned it off.
function Prompt:show()
  local s = self:state()
  if not is_off(s) then prompt(self.id, escape(s.text or DEFAULT) .. " ") end
end

-- The first prompt of a session comes when the saved setting has arrived.
function Prompt:on_restore() self:show() end

-- Handle "/prompt ..." and return true, or return false for any other line.
function Prompt:command(line)
  if line ~= "/prompt" and not line:match("^/prompt%s") then return false end
  local arg = line:sub(8):match("^%s*(.-)%s*$")
  local s = self:state()
  if arg == "on" or arg == "off" or arg == "reset" then
    s.mode = arg ~= "reset" and arg or nil
    if arg == "reset" then s.text = nil end
    self:save()
    tell(self, "Prompt " .. (is_off(s) and "off." or "on."))
  elseif arg == "set" or arg:match("^set%s") then
    local text = arg:sub(4):match("^%s*(.-)$")
    if #text < 1 or #text > MAXLEN or not text:match("^[\32-\126]+$") then
      tell(self, "Use 1 to " .. MAXLEN .. " printable letters, digits or symbols.")
    else
      s.text, s.mode = text, "on"
      self:save()
      tell(self, "Prompt set to " .. escape(text))
    end
  else
    tell(self, "Prompt is " .. (is_off(s) and "off" or ("on: " .. escape(s.text or DEFAULT)))
      .. ". Use /prompt on, /prompt off, /prompt set <text> or /prompt reset.")
  end
  return true
end

traits.uses(Prompt, load_object("lode/std/persistent"))

-- Wrap the master's enter, input and disconnect applies. Called once from master.lua.
function Prompt.hook(Master)
  local enter, input, disconnect = Master.enter, Master.input, Master.disconnect
  local function of(self, id)
    local p = self.players[id]
    if not p then return nil end
    self.prompts = self.prompts or {}
    local pr = self.prompts[id]
    if not pr then
      pr = clone_object("lode/cmds/prompt")
      pr.id, pr.owner = id, p:name()
      self.prompts[id] = pr
      pr:restore()
    end
    return pr
  end
  function Master:enter(id, name, role)
    enter(self, id, name, role)
    of(self, id)
  end
  function Master:input(id, line)
    local pr = of(self, id)
    if pr and pr:command(line) then return pr:show() end
    input(self, id, line)
    if pr and self.players[id] then pr:show() end
  end
  function Master:disconnect(id)
    if self.prompts then self.prompts[id] = nil end
    return disconnect(self, id)
  end
end

return Prompt
