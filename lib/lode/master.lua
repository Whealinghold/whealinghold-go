-- The master object. The driver calls these applies (see doc/contracts/applies.md).
-- Keep state in fields of self, not in file-level locals: a reload (update)
-- replaces the code but keeps the object, so fields survive and locals do not.
local Master = {}
local Cmd = load_object("lode/cmds/cmd")

-- The shipped version (lode/version.lua). A game's master may set `requires_lode = "0.1"`: the
-- same major number and at least that minor. A mismatch stops the boot with a clear message.
local function check_version(self)
  local have = load_object("lode/version").version
  local req = self.requires_lode
  if req == nil then return end
  local rmaj, rmin = tostring(req):match("^(%d+)%.(%d+)$")
  local hmaj, hmin = have:match("^(%d+)%.(%d+)")
  if not rmaj or tonumber(rmaj) ~= tonumber(hmaj) or tonumber(rmin) > tonumber(hmin) then
    error("this game needs Lode " .. tostring(req) .. " but this is Lode " .. have, 0)
  end
end

-- A game adds a slash command: self:command("/shout", function(master, player, args) end). It
-- cannot replace a shipped command: those are checked first. Call it from the game master's create().
function Master:command(name, fn)
  if type(name) ~= "string" or not name:match("^/%a[%a%d_]*$") or type(fn) ~= "function" then
    error("command: bad name or function", 2)
  end
  self.slash[name] = fn
end

function Master:create()
  check_version(self)
  self.slash = {} -- game slash commands: "/name" -> function(master, player, args)
  self.players = {} -- connection id -> player object (characters being played)
  self.beats = 0
  -- Accounts and login (lode/daemons/accounts.lua, lode/daemons/login.lua; settings in lode/defaults/accounts.lua).
  self.accounts = clone_object("lode/daemons/accounts")
  self.accounts.master = self
  self.accounts:boot()
  -- Player bug reports (lode/daemons/bugs.lua; settings in lode/defaults/bugs.lua).
  self.bugs = clone_object("lode/daemons/bugs")
  self.bugs.master, self.bugs.accounts = self, self.accounts
  self.bugs:boot()
  -- The world: rooms, items and where players start (lode/daemons/world.lua; settings in lode/defaults/world.lua).
  self.world = get_object("lode/daemons/world")
  self.world:boot()
end

-- Lib code, not builder files: these directories get no room { } constructors.
local LIB_DIRS = {
  "lode/std/", "lode/daemons/", "lode/cmds/", "lode/util/", "lode/defaults/", "lode/master", "lode/version",
  "game/std/", "game/cmds/", "game/config/", "game/master",
}

-- Builder files get room { }, item { } and npc { } (lode/std/prelude.lua). The lib itself gets none.
function Master:prelude(path)
  for _, skip in ipairs(LIB_DIRS) do
    if path:sub(1, #skip) == skip then return nil end
  end
  return load_object("lode/std/prelude").env(path)
end

-- Tell everyone.
function Master:say(text)
  for _, p in pairs(self.players) do
    if objectp(p) then p:tell(text) end
  end
end

-- Returning a login object makes the driver send this connection's input and
-- disconnect to it until it hands the connection back (see lode/daemons/login.lua).
function Master:connect(id)
  return self.accounts:new_login(id)
end

-- A character was chosen (called by lode/daemons/accounts.lua). Start playing it; the
-- login object then gives the connection back to this master.
-- True if some connection other than id is already playing this character (a takeover).
local function elsewhere(self, id, name)
  for oid, q in pairs(self.players) do
    if oid ~= id and objectp(q) and q:name() == name then return true end
  end
  return false
end

-- Lib metrics (/metrics, wheal_lib_*). Metrics must never break gameplay, so errors are dropped.
local function online(self)
  local n = 0
  for _ in pairs(self.players) do n = n + 1 end
  pcall(metric_gauge, "players_online", n)
end

function Master:enter(id, name, role)
  local took = elsewhere(self, id, name)
  local p = clone_object("lode/std/player")
  p:setup(id, name, role)
  self.players[id] = p
  pcall(metric_count, "logins")
  online(self)
  p:tell("{green}Welcome{/}, you are " .. p:name() .. ".\n")
  local motd = load_object("lode/util/texts").screen("motd", "") -- screens/motd.txt, if the site has one
  if motd ~= "" then p:show(motd) end
  if not took then self:say("* " .. p:name() .. " joined\n") end -- a takeover is not a join
  self.bugs:greet(id, name) -- reports closed while the player was away
  p:enter_world() -- the saved room and belongings arrive, then the player is placed and looks
end

-- "/set colour 256", "/set utf8 on", "/set reader on", or "/set" to list.
function Master:set(p, args)
  local name, value = args:match("^(%S+)%s+(%S+)$")
  if not name then
    for _, n in ipairs({"colour", "utf8", "reader", "emoji"}) do
      p:tell(n .. " = " .. get_option(p.id, n) .. "\n")
    end
    return
  end
  local ok, err = pcall(set_option, p.id, name, value)
  if not ok then err = tostring(err):gsub("^[^:]+:%d+: ", "") end -- drop "file:line:"
  p:tell(ok and (name .. " = " .. value .. "\n") or (escape(err) .. "\n"))
end

-- "/map": send our position as GMCP (for clients with a mapper). Clients
-- without GMCP get a text version instead; gmcp() returns false for them.
function Master:map(p)
  local sent = gmcp(p.id, "Room.Info", {num = 1, name = "The Start", x = 0, y = 0, z = 0, exits = {n = 2}})
  p:tell(sent and "Map position sent to your client.\n"
              or "You are at The Start. {visual}[map]{/visual}{reader}No map is drawn for your client.{/reader}\n")
end

-- Persistence policy (doc/contracts/master-object.md). The driver passes the
-- file of the code that called save_object / restore_object / list_objects,
-- which lib code cannot forge. Each protected prefix has one file that may use
-- it, so a builder's object cannot overwrite another player's data. Everything
-- else is open.
local PROTECTED = {
  ["player/"] = "lode/std/player.lua",
  ["state/"] = "lode/std/persistent.lua", -- the trait; see lode/std/persistent.lua
  -- Accounts: one trusted file owns all four, so builder code cannot read
  -- password hashes or forge a character's role.
  ["account/"] = "lode/daemons/accounts.lua",
  ["identity/"] = "lode/daemons/accounts.lua",
  ["name/"] = "lode/daemons/accounts.lua",
  ["audit/"] = "lode/daemons/accounts.lua",
  ["bug/"] = "lode/daemons/bugs.lua", -- player bug reports
  ["world/"] = "lode/daemons/world.lua", -- room floors
}

-- Programs that only one file may make. valid_clone covers clone_object and get_object, so a
-- builder cannot make a player and call its setup as an admin. Value: the file that may.
local MAKERS = {
  ["lode/std/player"] = "lode/master.lua", ["lode/daemons/accounts"] = "lode/master.lua", ["lode/daemons/bugs"] = "lode/master.lua",
  ["lode/daemons/world"] = "lode/master.lua", ["lode/daemons/login"] = "lode/daemons/accounts.lua",
}
Master.valid_clone = function(_, caller, path)
  local owner = MAKERS[path]
  -- The accounts service also makes its own short-lived request objects.
  return owner == nil or owner == caller or (path == "lode/daemons/accounts" and caller == "lode/daemons/accounts.lua")
end
-- Objects of those programs are destroyed only by the master.
Master.valid_destruct = function(_, caller, obj)
  local owner = MAKERS[object_path(obj)]
  return owner == nil or caller == "lode/master.lua"
end

local function allowed(caller, key)
  for prefix, owner in pairs(PROTECTED) do
    if key:sub(1, #prefix) == prefix and caller ~= owner then return false end
  end
  return true
end
Master.valid_save = function(_, caller, key) return allowed(caller, key) end
Master.valid_restore = function(_, caller, key) return allowed(caller, key) end
-- Listing keys reveals which objects exist, so a prefix that could match a
-- protected key ("", "pl", "player/a") is allowed only to the owner.
Master.valid_list = function(_, caller, prefix)
  for protected, owner in pairs(PROTECTED) do
    local overlaps = prefix:sub(1, #protected) == protected or protected:sub(1, #prefix) == prefix
    if overlaps and caller ~= owner then return false end
  end
  return true
end

-- External identity: only the login class may start a provider sign-in. No hook would mean no.
Master.valid_idp = function(_, caller, _) return caller == "lode/daemons/login.lua" end

-- `wheal operator ARG...` (doc/contracts/accounts.md): manage accounts with no players online.
function Master:operator(args)
  return self.accounts:operator(args)
end

function Master:input(id, line)
  local p = self.players[id]
  if not p then return end
  pcall(metric_count, "commands")
  if line == "/quit" then
    local bye = load_object("lode/util/texts").screen("goodbye", "Goodbye.\n")
    return kick(id, load_object("lode/util/text").wrap_for(id, bye))
  end
  -- A question waiting for an answer (lode/util/modal.lua) takes the line before any command.
  if load_object("lode/util/modal").input(p, line) then return end
  -- The accounts service finds who you are from its own session table.
  local target = line:match("^/reset%s+(%S+)%s*$")
  if target or line == "/reset" then return self.accounts:reset(id, target) end
  local lock, why = line:match("^/lock%s+(%S+)%s*(.*)$")
  if lock or line == "/lock" then return self.accounts:lock(id, lock, why ~= "" and why or nil) end
  local who, role = line:match("^/promote%s+(%S+)%s*(.*)$")
  if who or line == "/promote" then return self.accounts:promote(id, who, role) end
  local unlock = line:match("^/unlock%s+(%S+)%s*$")
  if unlock or line == "/unlock" then return self.accounts:unlock(id, unlock) end
  if self.bugs:command(id, line) then return end -- /bug /typo /idea /bugs
  if line == "/map" then return self:map(p) end
  if line == "/later" then -- call_out demo: ding() runs on the player in 2 seconds
    p:tell("Something will happen in 2 seconds.\n")
    call_out(p, "ding", 2)
    return
  end
  local note = line:match("^/save%s+(.+)$") -- persistence demo; see lode/std/player.lua
  if note then
    p.note = note
    p:save()
    return p:tell("Saved.\n")
  end
  if line == "/recall" then return p:recall() end
  if line == "/saved" then return p:saved() end
  local args = line == "/set" and "" or line:match("^/set%s+(.*)$") -- not "/settle": a game command
  if args then return self:set(p, args) end
  local word, rest = line:match("^(/%S+)%s*(.*)$")
  if word and self.slash[word] then return self.slash[word](self, p, rest) end -- game commands
  -- A leading ' is chat, never a command ("'get lost" says "get lost").
  local quoted = line:match("^'%s*(.+)$")
  if quoted then line = quoted elseif Cmd.run(p, line) then return end -- look, go, get, drop, inventory (lode/cmds/cmd.lua)
  -- Player text is untrusted: escape it so it cannot inject markup.
  self:say(p:name() .. ": " .. load_object("lode/util/emoji").expand(line) .. "\n")
end

function Master:disconnect(id)
  local p = self.players[id]
  if not p then return end
  local name = p:name()
  p:save() -- before remove(): the carried items are destroyed with the player
  self.accounts:left(id)
  self.players[id] = nil
  online(self)
  destruct(p) -- cancels its call_outs and gives its connection back
  if not elsewhere(self, id, name) then self:say("* " .. name .. " left\n") end
end

-- An apply failed. The bug service keeps a ring of recent errors and may file a
-- report. It must never raise (doc/contracts/applies.md).
function Master:lib_error(file, line, message, conn)
  if self.bugs then pcall(self.bugs.on_error, self.bugs, file, line, message, conn) end
end

function Master:heartbeat()
  self.beats = self.beats + 1
  self:say("* tick " .. self.beats .. "\n")
end

-- The driver could not write a save_object it had accepted (reason: "timeout" or
-- "database error"). The detail is in the driver log.
function Master:save_failed(key, reason)
  log("save failed: " .. key .. " (" .. reason .. ")")
  self.bugs:save_failed(key, reason) -- retries its own records
  self.world:save_failed(key) -- and the world its room floors
end

-- Last call before the driver stops: write what is still waiting.
function Master:shutdown(left)
  if left ~= 0 then return end
  self.world:flush()
  for _, p in pairs(self.players) do
    if objectp(p) then p:save() end
  end
end

load_object("lode/cmds/prompt").hook(Master) -- /prompt and the prompt line (lode/cmds/prompt.lua)

return Master
