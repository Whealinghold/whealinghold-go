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
  self.linkdead = {} -- character name -> player object kept after its connection dropped in a fight
  self.beats = 0
  -- Accounts and login (lode/daemons/accounts.lua, lode/daemons/login.lua; settings in lode/defaults/accounts.lua).
  self.accounts = clone_object("lode/daemons/accounts")
  self.accounts.master = self
  self.accounts:boot()
  -- Player bug reports (lode/daemons/bugs.lua; settings in lode/defaults/bugs.lua).
  self.bugs = clone_object("lode/daemons/bugs")
  self.bugs.master, self.bugs.accounts = self, self.accounts
  self.bugs:boot()
  -- Clocks (lode/daemons/time.lua; doc/lib/calendar.md). Time is not essential to play: a failure is logged and play goes on.
  local made, err = pcall(function()
    self.time = clone_object("lode/daemons/time")
    get_object("lode/daemons/clocks"):attach(self.time) -- std reads the clocks through this view
    self.time:boot()
  end)
  if not made then
    pcall(metric_count, "time_config_errors", 1, "state")
    log("time: cannot start: " .. tostring(err))
  end
  -- The time and accuracy preferences. The accuracy values are the level names of the calendar config.
  local levels = load_object("lode/util/timefmt").levels()
  local names = {}
  for i, l in ipairs(levels) do names[i] = l.name end
  local Prefs = load_object("lode/util/prefs")
  Prefs.define("time", { type = "enum", values = { "local", "home", "off" }, default = "local",
    help = "Which clock time and date read: local (where you stand), home (the site clock) or off." })
  Prefs.define("accuracy", { type = "enum", values = names, default = names[1],
    help = "How exact time and date are: " .. table.concat(names, ", ") .. ". The clock may allow less." })
  -- A player's pace in a fight (lode/std/encounter.lua, doc/prd/tactical-combat.md R28): whole seconds, 0 for none.
  Prefs.define("pace", { type = "int", min = 0, max = 20, default = 0,
    help = "The shortest round you want in a fight, in seconds (0 for none, 20 at most)." })
  -- How much of a fight round report a player wants to hear (lode/util/report.lua, doc/lib/report.md).
  Prefs.define("report_length", { type = "enum", values = { "short", "normal", "long" }, default = "normal",
    help = "How long fight reports are: short, normal or long. The shortest is never under 12 words." })
  -- The world: rooms, items and where players start (lode/daemons/world.lua; settings in lode/defaults/world.lua).
  self.world = get_object("lode/daemons/world")
  self.world:boot()
  -- Who is in which encounter (lode/daemons/encounters.lua); std/encounter.lua finds it with find_object.
  get_object("lode/daemons/encounters")
  Cmd.load() -- find the command files (lode/cmds/cmd.lua)
end

-- Lib code, not builder files: these directories get no room { } constructors.
local LIB_DIRS = {
  "lode/std/", "lode/daemons/", "lode/cmds/", "lode/util/", "lode/defaults/", "lode/master", "lode/version",
  "game/std/", "game/cmds/", "game/config/", "game/master",
}

-- Command files in a role folder (lode/cmds/players/wave) get command { }, checked before the
-- list above. The ancestor and the finder sitting directly in cmds/ do not.
local function is_role_command(path)
  return path:match("^[%w_]+/cmds/[%w_]+/[^/]+$") ~= nil
end

-- Builder files get room { }, item { }, npc { } and command { } (lode/std/prelude.lua). The lib
-- itself gets none.
function Master:prelude(path)
  if is_role_command(path) then return load_object("lode/std/prelude").env(path) end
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

-- A kept character takes a new connection (doc/contracts/accounts.md, link dead). No new object,
-- no "joined": the player never left the game. The preferences load again for the new id.
local function resume(self, p, id, role)
  load_object("lode/util/prefs").release(p) -- while p.id is still the old id
  self.linkdead[p:name()] = nil
  p.id, p.role, p.linkdead, p.linkdead_since = id, role, nil, nil
  self.players[id] = p
  pcall(metric_count, "linkdead", 1, "resumed")
  online(self)
  p:tell("Welcome back. Your connection was lost.\n")
  p:see_room(true)
end

function Master:enter(id, name, role)
  self.linkdead = self.linkdead or {} -- a reload keeps fields: an older master has none
  local kept = self.linkdead[name]
  if objectp(kept) then return resume(self, kept, id, role) end
  self.linkdead[name] = nil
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
  ["time/"] = "lode/daemons/time.lua", -- the saved clocks
}

-- Programs that only one file may make. valid_clone covers clone_object and get_object, so a
-- builder cannot make a player and call its setup as an admin. Value: the file that may.
local MAKERS = {
  ["lode/std/player"] = "lode/master.lua", ["lode/daemons/accounts"] = "lode/master.lua", ["lode/daemons/bugs"] = "lode/master.lua",
  ["lode/daemons/world"] = "lode/master.lua", ["lode/daemons/time"] = "lode/master.lua", ["lode/daemons/encounters"] = "lode/master.lua",
  ["lode/daemons/login"] = "lode/daemons/accounts.lua",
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
  -- `check`: the check for a game (lode/util/lint.lua, `just check-game`); it needs no account.
  if args[1] == "check" then return load_object("lode/util/lint").operator() end
  return self.accounts:operator(args)
end

function Master:input(id, line)
  local p = self.players[id]
  if not p then return end
  pcall(metric_count, "commands")
  if Cmd.run(self, p, line, true) then return end -- /quit works even with a question open
  -- A question waiting for an answer (lode/util/modal.lua) takes the line before any command.
  if load_object("lode/util/modal").input(p, line) then return end
  -- A leading ' is chat, never a command ("'get lost" says "get lost").
  local quoted = line:match("^'%s*(.+)$")
  -- Every shipped command, slash or not, is a file under lode/cmds (doc/lib/commands.md).
  if not quoted and Cmd.run(self, p, line) then return end
  local word, rest = line:match("^(/%S+)%s*(.*)$")
  if word and self.slash[word] then return self.slash[word](self, p, rest) end -- game commands
  if quoted then line = quoted end
  -- Player text is untrusted: escape it so it cannot inject markup.
  self:say(p:name() .. ": " .. load_object("lode/util/emoji").expand(line) .. "\n")
end

-- Link dead is for one purpose: a fight holds a gone fighter (R86). Not in a fight, not placed yet
-- (no saved record read), or a take-over: the character is destructed as always.
local function keeps(self, id, p, name)
  if load_object("lode/daemons/settings").get().linkdead_seconds == 0 or not p.placed then return false end
  local reg = find_object("lode/daemons/encounters")
  return reg ~= nil and reg:of(p) ~= nil and not elsewhere(self, id, name)
end

function Master:disconnect(id)
  local p = self.players[id]
  if not p then return end
  local name = p:name()
  p:save() -- before remove(): the carried items are destroyed with the player
  self.accounts:left(id)
  if keeps(self, id, p, name) then
    self.players[id] = nil
    self.linkdead = self.linkdead or {}
    self.linkdead[name] = p
    p.linkdead, p.linkdead_since = true, time()
    load_object("lode/util/modal").clear(p) -- a question asked of a lost connection is stale
    pcall(metric_count, "linkdead", 1, "kept")
    return online(self)
  end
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

-- Let a kept character go: saved, destructed, and its preferences freed (a lazy read may have loaded them).
local function reap(self, name, p, how)
  self.linkdead[name] = nil
  if not objectp(p) then return end
  p:save()
  load_object("lode/util/prefs").release(p)
  destruct(p)
  pcall(metric_count, "linkdead", 1, how)
  self:say("* " .. name .. " left\n")
end

-- Every heartbeat: a kept character goes when its fight is over or linkdead_seconds have passed.
local function sweep(self)
  if not self.linkdead or next(self.linkdead) == nil then return end
  local limit = load_object("lode/daemons/settings").get().linkdead_seconds
  local reg = find_object("lode/daemons/encounters")
  for name, p in pairs(self.linkdead) do
    if not objectp(p) then self.linkdead[name] = nil
    elseif not (reg and reg:of(p)) then reap(self, name, p, "reaped_fight")
    elseif time() - p.linkdead_since >= limit then reap(self, name, p, "reaped_time") end
  end
end

function Master:heartbeat()
  self.beats = self.beats + 1
  sweep(self)
  self:say("* tick " .. self.beats .. "\n")
end

-- The driver could not write a save_object it had accepted (reason: "timeout" or
-- "database error"). The detail is in the driver log.
function Master:save_failed(key, reason)
  log("save failed: " .. key .. " (" .. reason .. ")")
  self.bugs:save_failed(key, reason) -- retries its own records
  self.world:save_failed(key) -- and the world its room floors
  if self.time then self.time:save_failed(key, reason) end -- and the clocks their saved anchors
end

-- Last call before the driver stops: write what is still waiting.
function Master:shutdown(left)
  if left ~= 0 then return end
  self.world:flush()
  for _, group in ipairs({ self.players, self.linkdead or {} }) do
    for _, p in pairs(group) do
      if objectp(p) then p:save() end
    end
  end
end

load_object("lode/cmds/prompt").hook(Master) -- /prompt and the prompt line (lode/cmds/prompt.lua)

return Master
