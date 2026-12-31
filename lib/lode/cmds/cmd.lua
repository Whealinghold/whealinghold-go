-- Finds and runs commands. Each one is a file in lode/cmds/<role>s/ (or game/cmds/<role>s/) that
-- inherits lode/cmds/command; a player may run those of their own role and every lower one
-- (doc/lib/commands.md). Cmd.run(master, player, line) returns true if the line was a command, false to
-- let it be chat.
local Cmd = {}

local ROOTS = { "lode", "game" } -- shipped first, so a game file never takes a shipped verb
local Command = load_object("lode/cmds/command")

local index, rank -- verb -> command object, and role -> rank; both built on first use

local function register(verb, obj, path)
  verb = verb:lower()
  if index[verb] then
    log("cmds: " .. path .. " not loaded for " .. verb .. ": already " .. object_name(index[verb]))
    return
  end
  index[verb] = obj
end

local function load_command(path, name, role, rk)
  if #name > 32 or not name:match("^[%a][%a%d_]*$") then
    return log("cmds: " .. path .. " has no valid verb for a name")
  end
  local ok, obj = pcall(get_object, path)
  if not ok then return log("cmds: " .. path .. " failed: " .. tostring(obj)) end
  if type(obj.invoke) ~= "function" then return log("cmds: " .. path .. " does not inherit lode/cmds/command") end
  obj.name, obj.role, obj.rank = name, role, rk
  register((obj.slash and "/" or "") .. name, obj, path)
  for _, alias in ipairs(obj.aliases) do register(alias, obj, path) end
end

-- The shipped roles, lowest first. A game whose roles lack one of these (no "moderator", say) still
-- gets that folder: its commands go to the next shipped role above that the game has, and the
-- service behind each command still checks the permission.
local SHIPPED = { "player", "moderator", "wizard", "arch_wizard", "admin", "site_owner" }

local function folders(cfg)
  local out = {}
  for _, r in ipairs(cfg.role_order) do out[#out + 1] = { r, cfg.rank[r] } end
  for i, r in ipairs(SHIPPED) do
    if not cfg.rank[r] then
      for j = i + 1, #SHIPPED do
        local up = cfg.rank[SHIPPED[j]]
        if up then
          out[#out + 1] = { r, up }
          break
        end
      end
    end
  end
  return out
end

local function build()
  local cfg = load_object("lode/daemons/settings").get()
  index, rank = {}, cfg.rank
  for _, root in ipairs(ROOTS) do
    for _, f in ipairs(folders(cfg)) do
      local dir = root .. "/cmds/" .. f[1] .. "s"
      for _, name in ipairs(list_programs(dir)) do load_command(dir .. "/" .. name, name, f[1], f[2]) end
    end
  end
end

local function verbs()
  if not index then build() end
  return index
end

-- Find the commands now. The master calls this at boot, so the first player pays nothing and a
-- broken command folder shows at start.
function Cmd.load() verbs() end

-- Forget what was found and read the folders again, for a command file that was added or removed
-- while the game runs. Verbs added with Cmd.add are forgotten too.
function Cmd.reload() index, rank = nil, nil end

-- A game adds a one-off verb: Cmd.add("shout", function(who, rest) ... end). Anyone may run it. It
-- cannot replace a shipped verb, so an upgrade never changes what a game's verb means. For
-- anything bigger, or for staff, write a command file. Call it from the game master's create();
-- a reload of this file forgets added verbs.
function Cmd.add(verb, fn)
  verb = tostring(verb):lower()
  if not verb:match("^[%a][%a%d_]*$") or type(fn) ~= "function" then error("Cmd.add: bad verb or function", 2) end
  if verbs()[verb] then error("Cmd.add: " .. verb .. " is a shipped verb", 2) end
  index[verb] = setmetatable({
    name = verb, rank = 1, aliases = {}, audit = false, needs_room = true,
    run = function(_, who, rest) fn(who, rest) end,
  }, { __index = Command })
end

-- early: only commands that work even while a question is open (Command.always), such as /quit.
function Cmd.run(master, who, line, early)
  local verb, rest = line:match("^%s*(%S+)%s*(.-)%s*$")
  if not verb then return false end
  verb = verb:lower()
  local cmd = verbs()[verb]
  if not cmd or (early and not cmd.always) then return false end
  -- Above your role's folder, unless the game's roles give you the command's permission.
  local granted = cmd.perm and master.accounts and master.accounts:can(master.accounts:cfg(), who.role, cmd.perm)
  if cmd.rank > (rank[who.role] or 1) and not granted then
    -- A slash verb above your role is refused, not said aloud. A plain word is chat.
    if verb:sub(1, 1) ~= "/" then return false end
    pcall(metric_count, "command_denied", 1, cmd.name)
    who:show("You may not do that.\n")
    return true
  end
  if not cmd:accepts(verb, rest) then return false end
  if cmd.needs_room and not environment(who) then
    who:show("You are still arriving.\n")
    return true
  end
  cmd:invoke(who, rest, { verb = verb, master = master })
  return true
end

return Cmd
