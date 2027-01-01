-- The check for a game: `just check-game` (doc/lib/lint.md). Lint.run() loads every room, item, NPC,
-- area, species, config file and command of the game, asks each registered linter, and returns the
-- problems as short plain sentences with a file name. It changes nothing.
--
-- A system adds its own checks with a tiny registry:
--
--   load_object("lode/util/lint").register("reputation", function(add, ctx)
--     add("game/config/reputation.lua", "the measure 'heat' has no bands.")
--   end)
--
-- `add(file, sentence)` records one problem. A linter that raises is itself reported. A system
-- registers from its own create() (or when its file loads), so it is there when the check runs.
local Lint = {}

local Suggest = load_object("lode/util/suggest")
local Prelude = load_object("lode/std/prelude")

local linters = {} -- { name = ..., fn = ... } in the order they were registered

function Lint.register(name, fn)
  if type(name) ~= "string" or not name:match("^[a-z][a-z0-9_]*$") then
    error("Lint.register: the name must be a lower case word (a-z, 0-9, _)", 2)
  end
  if type(fn) ~= "function" then error("Lint.register: expected a function(add, ctx)", 2) end
  for _, l in ipairs(linters) do
    if l.name == name then
      l.fn = fn -- the same name again replaces it, so a reload does not add it twice
      return
    end
  end
  linters[#linters + 1] = { name = name, fn = fn }
end

function Lint.names()
  local out = {}
  for _, l in ipairs(linters) do out[#out + 1] = l.name end
  return out
end

-- A load error as one short sentence: no stack, no copy of the file name.
local function clean(path, err)
  local msg = tostring(err):match("^[^\n]*")
  local at = msg:find(path .. ".lua:", 1, true)
  if at then
    local rest = msg:sub(at + #path + 4) -- starts at the ":" after ".lua"
    local n, text = rest:match("^:(%d+): (.*)$")
    msg = n and ("line " .. n .. ": " .. text) or rest:gsub("^: ", "")
  end
  return msg
end

local function programs_under(dir, out, depth)
  out = out or {}
  for _, name in ipairs(list_programs(dir)) do out[#out + 1] = dir .. "/" .. name end
  if (depth or 0) < 8 then
    for _, sub in ipairs(list_dirs(dir)) do programs_under(dir .. "/" .. sub, out, (depth or 0) + 1) end
  end
  return out
end

-- The folder the game's areas are in: yours, or the example game while yours is empty.
function Lint.root()
  if #list_dirs("game/domains") > 0 or #list_programs("game/domains") > 0 then return "game/domains" end
  return "lode/examples"
end

-- Load one file as a problem finder would see it. Returns the class when it loaded.
local function load(path, add)
  local ok, cls = pcall(load_object, path)
  if not ok then
    add(path .. ".lua", clean(path, cls))
    return nil
  end
  for _, w in ipairs(Prelude.warnings[path] or {}) do add(path .. ".lua", "warning: " .. w) end
  return cls
end

local function check_paths(cls, path, add)
  if type(cls) ~= "table" then return end
  local exits = rawget(cls, "exits")
  if type(exits) == "table" then
    local dirs = {}
    for d in pairs(exits) do dirs[#dirs + 1] = d end
    table.sort(dirs)
    for _, d in ipairs(dirs) do
      local to = exits[d]
      if type(to) == "string" and not has_program(to) then
        add(path .. ".lua", "the exit '" .. d .. "' goes to '" .. to .. "', and there is no file for it.")
      end
    end
  end
  local spawn = rawget(cls, "spawn")
  if type(spawn) == "table" then
    for _, s in ipairs(spawn) do
      if type(s[1]) == "string" and not has_program(s[1]) then
        add(path .. ".lua", "it spawns '" .. s[1] .. "', and there is no file for it.")
      end
    end
  end
end

local function check_world(root, add, count)
  for _, path in ipairs(programs_under(root)) do
    count()
    check_paths(load(path, add), path, add)
  end
  local ok, cfg = pcall(load_object("lode/util/config").get, "world")
  if ok and type(cfg.start) == "string" and not has_program(cfg.start) then
    add("game/config/world.lua", "the start room '" .. cfg.start .. "' has no file. Players would start in the void.")
  end
  for _, path in ipairs(programs_under("game/species")) do
    count()
    load(path, add)
  end
end

local function check_config(add, count)
  for _, name in ipairs(list_programs("game/config")) do
    local path, file = "game/config/" .. name, "game/config/" .. name .. ".lua"
    count()
    local shipped = has_program("lode/defaults/" .. name)
    if not shipped then
      local set = {}
      for _, n in ipairs(list_programs("lode/defaults")) do set[n] = true end
      add(file, "Lode has no settings called '" .. name .. "'" .. Suggest.hint(name, set) .. ".")
    end
    local mine = load(path, add)
    if type(mine) ~= "table" then
      if mine ~= nil then add(file, "it must return a table.") end
    elseif shipped then
      local base = load_object("lode/defaults/" .. name)
      local keys = {}
      for k in pairs(mine) do keys[#keys + 1] = tostring(k) end
      table.sort(keys)
      for _, k in ipairs(keys) do
        local hint = base[k] == nil and Suggest.hint(k, base) or ""
        if hint ~= "" then add(file, "'" .. k .. "' is not a setting here" .. hint .. ".") end
      end
    end
  end
end

-- The verbs Lode has, so a game command that clashes is named before it is skipped.
local function shipped_verbs()
  local verbs = {}
  for _, dir in ipairs(list_dirs("lode/cmds")) do
    for _, name in ipairs(list_programs("lode/cmds/" .. dir)) do
      local path = "lode/cmds/" .. dir .. "/" .. name
      local ok, cls = pcall(load_object, path)
      if ok and type(cls) == "table" then
        verbs[(cls.slash and "/" or "") .. name] = path
        for _, a in ipairs(cls.aliases or {}) do verbs[a:lower()] = path end
      end
    end
  end
  return verbs
end

local function check_commands(add, count)
  local Command = load_object("lode/cmds/command")
  local taken = shipped_verbs()
  for _, dir in ipairs(list_dirs("game/cmds")) do
    for _, name in ipairs(list_programs("game/cmds/" .. dir)) do
      local path, file = "game/cmds/" .. dir .. "/" .. name, "game/cmds/" .. dir .. "/" .. name .. ".lua"
      count()
      local cls = load(path, add)
      if cls then
        if #name > 32 or not name:match("^[%a][%a%d_]*$") then
          add(file, "the file name is not a verb. Use a letter, then letters, digits or _, at most 32.")
        elseif type(cls) ~= "table" or type(cls.invoke) ~= "function" then
          add(file, "it is not a command. Write it as command { run = function(self, who, rest) ... end }.")
        else
          if cls.run == Command.run then add(file, "it has no run function, so it does nothing.") end
          local verbs = { (cls.slash and "/" or "") .. name }
          for _, a in ipairs(cls.aliases or {}) do verbs[#verbs + 1] = a:lower() end
          for _, v in ipairs(verbs) do
            if taken[v] then
              add(file, "the verb '" .. v .. "' is already taken by " .. taken[v] .. ", so Lode skips it here.")
            else
              taken[v] = path
            end
          end
        end
      end
    end
  end
end

-- Lint.run(): { problems = { { file = ..., text = ... }, ... }, checked = n }, in file order.
function Lint.run()
  local problems, tally = {}, { n = 0 } -- a table, not a local number: a count kept in an upvalue was lost after a failed pcall
  local function add(file, text) problems[#problems + 1] = { file = tostring(file), text = tostring(text) } end
  local function count() tally.n = tally.n + 1 end
  local root = Lint.root()
  local ctx = { root = root }
  local steps = {
    { "world", function() check_world(root, add, count) end },
    { "config", function() check_config(add, count) end },
    { "commands", function() check_commands(add, count) end },
  }
  for _, l in ipairs(linters) do steps[#steps + 1] = { l.name, function() l.fn(add, ctx) end } end
  for _, s in ipairs(steps) do
    local ok, err = pcall(s[2])
    if not ok then add("check " .. s[1], "the check stopped: " .. tostring(err):match("^[^\n]*")) end
  end
  table.sort(problems, function(a, b)
    if a.file ~= b.file then return a.file < b.file end
    return a.text < b.text
  end)
  return { problems = problems, checked = tally.n, root = root }
end

-- The answer as plain text: one sentence for each problem, then a count.
function Lint.format(res)
  local out = {}
  for _, p in ipairs(res.problems) do out[#out + 1] = p.file .. ": " .. p.text end
  local n = #res.problems
  local files = res.checked .. (res.checked == 1 and " file" or " files")
  if n == 0 then
    out[#out + 1] = "No problems found in " .. files .. " (" .. res.root .. ")."
  else
    out[#out + 1] = n .. (n == 1 and " problem" or " problems") .. " found in " .. files .. " (" .. res.root .. ")."
  end
  return table.concat(out, "\n")
end

-- `wheal operator check`: print the answer and exit non-zero when there are problems.
function Lint.operator()
  local res = Lint.run()
  operator_result(Lint.format(res), #res.problems == 0)
end

return Lint
