-- The reader test kit (doc/lib/report.md, "Reader test"; PRD U8: R72, S61). It plays a scripted fight for
-- listeners in reader mode, keeps every message each one was sent, and says which message broke which rule:
--   local Kit = load_object("lode/util/fight_test_kit")
--   local r = Kit.run{ fight = "game/fights/duel", fighters = 2, rounds = 3, width = 40,
--                      script = { [1] = { [1] = "shoot" } } }
--   r.ok, r.text, r.problems, r.log
-- Only what the builder (Report:send) and the clock's notices sent is trusted text. Any other tell to a fighter
-- is the game's own text, and it fails at R63. The kit sees text only: it makes no claim about a map (R11, R12).
-- shortcut: the kit swaps get_option and Prefs.get for the length of one run, and puts them back; it must not
-- run while real players are in a fight, and there is no lock. Upgrade when a test runs beside a live game.
local Report = load_object("lode/util/report")
local Prefs = load_object("lode/util/prefs")
local Enc = load_object("lode/std/encounter")

local Kit = {}

local BASE_ID = 900000000 -- fake connection ids, far above any real one

local function clip(s) s = s:gsub("%s+", " ") return #s > 40 and s:sub(1, 37) .. "..." or s end

-- Rules the kit names. Each has a short reason an author can act on.
local OWN = "R63: sent outside the report builder, so not one ordered, budgeted message. Use self:event{...}"

local function judge(e, secs, width, problems, round)
  local function add(rule, why) problems[#problems + 1] = { round = round, fighter = e.fighter, rule = rule, why = why,
    text = e.text } end
  local text = e.text:gsub("\n$", "")
  local own = e.src == nil
  if own then add("R63", OWN) end
  for _, p in ipairs(Report.check(text, secs, e.who, width)) do
    if p:find('the first line is not "Round N."', 1, true) then
      if e.src == "report" then add("R63", p) end -- a notice has no header; only a report does
    elseif p:find("word budget", 1, true) then add("R65", p)
    elseif p:find("timer", 1, true) then add("R69", p)
    elseif p:find("{reader}", 1, true) then add("R12", p)
    elseif p:find("wider than", 1, true) then add("R71", p)
    else add("R63", p) end
  end
  -- a line of only symbols says nothing to a listener (R12); the reader half is what a listener hears
  local heard = text:gsub("{visual}.-{/visual}", "") -- a11y:decorative
  heard = heard:gsub("%b{}", "")
  for line in (heard .. "\n"):gmatch("(.-)\n") do
    if line:find("%S") and not line:find("%w") then add("R12", "a line with no words, only symbols") break end
  end
end

-- o.fight: a path to clone, or an encounter object. o.fighters: a number (default 2) of listeners, cloned
-- from the kit's fighter and added to the fight. o.rounds (default 3). o.script[round][n] = the action of
-- fighter n that round (a choice, as /choose makes). o.width: client columns (default 0: none). o.reader
-- (default true). Answers { ok, text, problems, log, ended }.
function Kit.run(o)
  if type(o) ~= "table" or o.fight == nil then error("Kit.run needs fight, a path or an encounter", 2) end
  local fight = type(o.fight) == "string" and clone_object(o.fight) or o.fight
  local reader, width = o.reader ~= false, tonumber(o.width) or 0
  local log, problems, mine, ended = {}, {}, {}, nil
  local real_option, real_get, real_sink, real_enc = get_option, Prefs.get, Report.sink, Enc.sink
  local function sink(f, kind) f.src = kind end
  get_option = function(id, name) -- nil mine: a fake id, answered here; any other id goes on to the driver
    local f = mine[id]
    if not f then return real_option(id, name) end
    if name == "width" then return width end
    if name == "reader" then return reader and "on" or "off" end
    return real_option(id, name)
  end
  Prefs.get = function(p, name) -- a kit fighter has no saved settings: the defaults
    if p.kit_log and name == "report_length" then return "normal" end
    return real_get(p, name)
  end
  Report.sink, Enc.sink = sink, sink
  local ok, err = pcall(function()
    local list = {}
    for i = 1, type(o.fighters) == "number" and o.fighters or 2 do
      local f = clone_object("lode/util/fight_test_fighter")
      f.id, f.is_player, f.label, f.kit_log = BASE_ID + i, true, "Fighter " .. i, log
      mine[f.id], list[i] = f, f
      fight:add(f)
    end
    fight:start()
    local round = 0
    while round < (o.rounds or 3) and fight.running do
      round = round + 1
      for n, action in pairs((o.script or {})[round] or {}) do
        if list[n] then fight:choose(list[n], action) end
      end
      local secs, from = fight.secs or 0, #log
      fight:resolve()
      for i = from + 1, #log do log[i].round, log[i].secs = round, secs end
    end
    ended = not fight.running and round or nil
    if fight.running then
      local from = #log
      fight:finish("test")
      for i = from + 1, #log do log[i].round = round + 1 end
    end
  end)
  get_option, Prefs.get, Report.sink, Enc.sink = real_option, real_get, real_sink, real_enc
  for _, f in pairs(mine) do pcall(destruct, f) end
  if not ok then error(err, 0) end
  for _, e in ipairs(log) do
    e.who = nil
    judge(e, e.secs or 0, width > 0 and width or nil, problems, e.round or 0)
  end
  local lines = {}
  for _, p in ipairs(problems) do
    lines[#lines + 1] = string.format('round %d, %s, %s: "%s": %s', p.round, p.fighter, p.rule, clip(p.text), p.why)
  end
  return { ok = #problems == 0, text = table.concat(lines, "\n"), problems = problems, log = log, ended = ended }
end

return Kit
