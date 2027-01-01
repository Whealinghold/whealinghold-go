-- The encounter clock (doc/prd/tactical-combat.md, U3). One clock per encounter: every
-- fighter acts once at the end of each round, and the round is short while anyone is in
-- melee and long otherwise. A player may set a pace, the shortest round they want; the
-- whole fight takes the longest pace anyone in it set (R28, R60). std owns the clock and
-- the events. The game owns what an action does, who is in melee, how long a round is and
-- who has a pace: those are hooks with dull defaults.
-- A fighter is in one encounter at a time (R55); lode/daemons/encounters.lua keeps the books.
-- Spike: no battlefield yet, and an action is an opaque value std never reads. Only nil
-- means no choice: false is an action like any other, and default_action does not replace it.
-- A player's pace is the saved preference "pace" (whole seconds, 0 for none; registered by the
-- master, doc/lib/prefs.md), unless pace(f) is overridden. A fighter whose link is dead (present(f)
-- answers false) holds position, stops counting toward the pace floor, and drops out after a few
-- missed rounds (R60, and "Leaving or disconnecting" in U3).
-- The round report (doc/lib/report.md, U8): act calls self:event{...} for what happened, and at the end of each
-- round, before on_round, report(n) sends every fighter one report. A round with no events says "No actions."
-- Ending: finish() on a fight that is not running frees its fighters and tells nobody (R98); a round
-- that breaks ends the fight with "error" through a guard call_out (R99). calm_rounds under 1 counts as 1 (R97).
local Prefs = load_object("lode/util/prefs")
local Report = load_object("lode/util/report")
local Text = load_object("lode/util/text")

local Enc = {}
-- Enc.sink is nil in a game. The reader test kit sets it to hear which tells are the clock's notices (S61).

-- One notice line to a fighter: a player gets it wrapped to their window (R71), the same as a report.
-- A line is still sent at once and whole: the word budget never touches it (R88).
local function say(f, text)
  if f.is_player and f.id ~= nil then
    local ok, w = pcall(Text.wrap_for, f.id, text)
    if ok and type(w) == "string" then text = w end
  end
  if Enc.sink then Enc.sink(f, "notice") end
  f:tell(text)
end

-- Metrics (doc/lib/encounter.md, "Metrics"). Labels come from fixed sets, never a name.
local function count(name, label) pcall(metric_count, name, 1, label) end
local ENDS = { error = true, empty = true } -- a game's own reasons all count as "other"

local function try(self, m, ...)
  local ok, res, why = pcall(self[m], self, ...)
  if ok then return res, why end -- false stays false: it is an action; why is a refusal's reason
  log("encounter " .. m .. " failed in " .. object_name(self) .. ": " .. tostring(res))
  count("encounter_hook_errors", m)
  self:finish("error")
  return nil
end

function Enc:create()
  self.fighters, self.pending, self.fresh, self.missed = {}, {}, {}, {} -- missed: fighter -> rounds missed in a row
  self.mode = "two-speed" -- or "slow" or "fast" (R32)
  self.speed, self.round, self.quiet, self.floor = "slow", 0, 0, 0
  self.running, self.resolving = false, false
  self.gen = 0 -- counts the fights that ended: a round that finds it changed stops (a hook may end or restart the fight)
end

-- Hooks. A game overrides these.
function Enc:length(speed) return speed == "fast" and 2 or 6 end -- seconds per round
function Enc:calm_rounds() return 3 end -- rounds without melee before the fight slows (under 1 counts as 1, R97)
function Enc:pace_cap() return 20 end -- the longest pace anyone may ask for (R28)
function Enc:in_melee(f) return false end
-- Seconds this fighter's player wants a round to last at least: the player's saved pace, or nil.
function Enc:pace(f)
  if not (objectp(f) and f.is_player) then return nil end -- non-player fighters set no pace (R60)
  local secs = Prefs.get(f, "pace")
  return secs > 0 and secs or nil
end
-- False when the fighter's player is not there (link dead). Only false counts as gone.
function Enc:present(f) return f.linkdead ~= true end
function Enc:absent_rounds() return 3 end -- rounds a gone fighter holds position before it drops out
function Enc:default_action(f) return "hold" end -- R23
function Enc:act(f, action) end -- the game resolves one fighter's action
function Enc:on_join(f) end
-- f may not join: it is in another fight (R55). The player is told, in plain words.
function Enc:on_refused(f, other)
  if objectp(f) and f.tell then say(f, "You are already in a fight.\n") end
end
function Enc:on_round(n) end
-- Send the round's report, one message to each fighter (R63). A game may override it. Presence and other
-- notice lines are not part of it: they are sent at once, whole (R88).
function Enc:report(n)
  local r = self.rep or Report.new{ round = n, secs = self.secs or 0 }
  r.round, r.secs = n, self.secs or 0 -- events from on_round or a join were filed under the round before
  for _, f in ipairs(self.fighters) do Enc.keep(f, r:send(f)) end
end
-- What a player was last sent (R67): cut texts, oldest first, at most KEEP of them, and the newest in full.
-- shortcut: kept in memory on the player object, so a logout or a restart forgets it; upgrade with Q17.
local KEEP = 10
function Enc.keep(f, sent, full)
  if not (sent and objectp(f) and f.is_player) then return end
  local k = f.kept_reports or { list = {} }
  k.list[#k.list + 1], k.full = sent, full
  if #k.list > KEEP then table.remove(k.list, 1) end
  f.kept_reports = k
end
-- The kept reports of f: { list = {cut texts, oldest first}, full = the newest in full }, or nil.
function Enc.kept(f) return objectp(f) and f.kept_reports or nil end
-- Nobody is named: the others hear one short line each time (no timers, no countdown).
function Enc:on_absent(f) self:tell_others(f, "A fighter has gone quiet.\n") end
function Enc:on_back(f) self:tell_others(f, "A fighter is back.\n") end
function Enc:on_dropped(f) self:tell_others(f, "A fighter has left the fight.\n") end
function Enc:on_end(reason) self:tell_all("The fight is over.\n") end
-- changed: the round really gets longer or shorter, which the pace floor can prevent (R61).
function Enc:on_speed(speed, changed)
  if changed then self:tell_all(speed == "fast" and "The fight quickens.\n" or "The fight slows.\n") end
end
-- Nobody is named and no reason is given (R31).
function Enc:on_pace(floor)
  local unit = floor == 1 and " second" or " seconds"
  self:tell_all(floor > 0 and ("Rounds now last at least " .. string.format("%g", floor) .. unit .. ".\n")
    or "Rounds no longer have a minimum length.\n")
end

function Enc:tell_all(text)
  for _, f in ipairs(self.fighters) do
    if objectp(f) and f.tell then say(f, text) end
  end
end

function Enc:tell_others(who, text)
  for _, f in ipairs(self.fighters) do
    if f ~= who and objectp(f) and f.tell then say(f, text) end
  end
end

-- Something happened this round. e is what Report:add takes (doc/lib/report.md); a bad one raises.
function Enc:event(e)
  self.rep = self.rep or Report.new{ round = self.round + 1, secs = self.secs or 0 }
  self.rep:add(e)
end

-- Set a player's pace (whole seconds, 0 for none, up to the PRD cap of 20). true and a message, or
-- false and why. A fight picks it up with its next round (R62).
function Enc.set_pace(f, secs)
  if not (objectp(f) and f.is_player) then return false, "Only players have a pace." end
  if type(secs) ~= "number" then return false, "Use a whole number from 0 to 20." end
  return Prefs.set(f, "pace", secs)
end

local function registry() return find_object("lode/daemons/encounters") end

local function copy(t)
  local c = {}
  for i, v in ipairs(t) do c[i] = v end
  return c
end

function Enc:has(f)
  for _, g in ipairs(self.fighters) do
    if g == f then return true end
  end
  return false
end

-- True, or false and a reason: "not a fighter", "already here", "busy" (in another fight) or
-- "ended" (on_join failed and that ended the fight, so the fighter is not in it).
function Enc:add(f)
  if not objectp(f) then return false, "not a fighter" end
  if self:has(f) then return false, "already here" end
  local reg = registry()
  if reg then
    local ok, other = reg:claim(f, self)
    if not ok then
      local hooked, err = pcall(self.on_refused, self, f, other) -- the refused fighter must not end this fight
      if not hooked then
        log("encounter on_refused failed in " .. object_name(self) .. ": " .. tostring(err))
        count("encounter_hook_errors", "on_refused")
      end
      count("encounter_join_refused")
      return false, "busy"
    end
  end
  self.fighters[#self.fighters + 1] = f
  if objectp(f) then f.kept_reports = nil end -- the next fight starts a fresh set (R67)
  -- acts from the next round (S15). One added while a round resolves is next round's anyway.
  if self.running and not self.resolving then self.fresh[f] = true end
  try(self, "on_join", f)
  if not self:has(f) then return false, "ended" end
  return true
end

function Enc:remove(f)
  for i, g in ipairs(self.fighters) do
    if g == f then table.remove(self.fighters, i) break end
  end
  self.pending[f], self.fresh[f], self.missed[f] = nil, nil, nil
  local reg = registry()
  if reg then reg:release(f, self) end
end

-- The player's or NPC's choice for this round. The action is the game's to check in act().
function Enc:choose(f, action)
  if not self:has(f) then return false end
  self.pending[f] = action
  return true
end

-- Hooks of a choice (R68). The game may refuse with false and a reason, and may word the answer.
function Enc:check_choice(f, action) return true end
function Enc:choice_line(f, action)
  return type(action) == "string" and ("You will " .. escape(action) .. " this round.\n") or "Your choice is set.\n"
end

-- What a player's command calls: checks, stores and says one line (R68). A refusal says why and the
-- earlier choice stays. A choice of false (no action, R90) is stored like any other. Answers true or false.
function Enc:answer_choice(f, action)
  if not self:has(f) then return false end
  local ok, why = try(self, "check_choice", f, action)
  if not self:has(f) then return false end -- the hook raised: the fight ended, and said so
  if ok ~= true then
    say(f, type(why) == "string" and why or "You cannot do that now.\n")
    return false
  end
  local line = try(self, "choice_line", f, action)
  if not self:has(f) then return false end
  if type(line) ~= "string" then line = Enc.choice_line(self, f, action) end
  if self.pending[f] ~= nil then line = "You change your choice. " .. line end
  self.pending[f] = action
  say(f, line)
  return true
end

-- The longest pace of a fighter in the fight. A hook that fails, or answers with anything
-- but a positive number, counts as no pace; a long pace is cut to the cap (R60). A fighter
-- who is gone counts for nothing.
function Enc:pace_floor()
  local cap, top = self:pace_cap(), 0
  for _, f in ipairs(self.fighters) do
    if objectp(f) and self:present(f) ~= false then
      local ok, p = pcall(self.pace, self, f)
      if ok and type(p) == "number" and p > 0 then top = math.max(top, math.min(p, cap)) end
    end
  end
  return top
end

-- Look at the paces again; a change takes effect with the next round (R62) and is told (R31).
function Enc:refloor()
  local floor = try(self, "pace_floor")
  if not self.running or floor == nil then return end
  if floor ~= self.floor then
    self.floor = floor
    try(self, "on_pace", floor)
  end
end

function Enc:round_len(speed) return math.max(self:length(speed), self.floor) end
function Enc:differs(a, b) return self:round_len(a) ~= self:round_len(b) end

function Enc:start()
  if self.running then return false end
  self.running = true
  count("encounter_started")
  self.speed = self.mode == "fast" and "fast" or "slow"
  self.round, self.quiet, self.floor = 0, 0, 0 -- a fight that ended can start again
  self.pending, self.fresh, self.missed, self.rep = {}, {}, {}, nil
  local gen = self.gen
  self:refloor()
  if self.running and self.gen == gen then self:schedule() end
  return true
end

-- A round lasts a second at least: a length of 0 or less would run the round again at once.
-- It drops a timer still pending, so a round called by hand on a running fight keeps one timer.
function Enc:arm()
  if self.timer then remove_call_out(self.timer) end
  self.secs = math.max(1, self:round_len(self.speed)) -- kept for the report's word budget: no second call of the hooks
  self.timer = call_out(self, "resolve", self.secs)
  self.ends = time() + self.secs -- time() is whole seconds, so time_left is right to about one second
end

-- Whole seconds left in this round (never under 0), or nil when no round is running (R69).
-- Only a player's request reads it: nothing the fight sends carries it (R65).
function Enc:time_left()
  if not self.running or not self.ends then return nil end
  return math.max(0, self.ends - time())
end

-- The one sentence of /left: coarse on purpose, and the only place time appears (R69).
function Enc:left_line()
  local n = self:time_left()
  if not n then return "No round is running.\n" end
  if n <= 1 then return "The round ends very soon.\n" end
  return "About " .. n .. " seconds are left in this round.\n"
end
function Enc:schedule() try(self, "arm") end

-- An ended fight holds nobody (R55).
function Enc:release_all()
  local reg = registry()
  for _, f in ipairs(self.fighters) do
    if reg then reg:release(f, self) end
  end
  self.fighters, self.pending, self.fresh, self.missed = {}, {}, {}, {}
end

function Enc:finish(reason)
  if not self.running then -- never started, or over: let the fighters go, silently (R98)
    self:release_all()
    return
  end
  self.running = false
  self.gen = self.gen + 1
  if self.timer then remove_call_out(self.timer) end
  count("encounter_ended", ENDS[reason] and reason or "other")
  pcall(metric_observe, "encounter_rounds", self.round) -- before on_end: it may start the fight again
  -- Not through try: a failing hook must not loop back here. The fight is over either way.
  local ok, err = pcall(self.on_end, self, reason)
  if not ok then
    log("encounter on_end failed in " .. object_name(self) .. ": " .. tostring(err))
    count("encounter_hook_errors", "on_end")
  end
  if self.running then return end -- on_end started the fight again: it keeps its fighters
  self:release_all()
end

-- The round's time is up: everyone acts, once. The hooks may add, remove, choose or end the
-- fight, so each loop walks a copy, and every step checks the fight is still the same one.
-- A guard call_out stands behind the round. If play dies (the apply time limit, or an error outside
-- try) nothing below runs, the guard stays pending and ends the fight (R99). pcall cannot do this:
-- a time limit is not caught by it.
function Enc:resolve()
  if not self.running then return end
  self.resolving = true
  local guard = call_out(self, "broke", 0)
  self:play()
  remove_call_out(guard)
  self.resolving = false
end

-- The guard of a round that did not come back (R99). A round that did is not in progress: no-op.
function Enc:broke()
  if not self.resolving then return end
  self.resolving = false
  log("encounter round failed in " .. object_name(self))
  count("encounter_hook_errors", "round")
  self:finish("error")
end

-- Each helper below answers true (or "stop") when a hook replaced or finished the fight: the caller returns at once.
local function stale(self, gen) return self.gen ~= gen end

-- The fighter was not here this round: count it, and say so the first time. Answers "stop" when stale.
function Enc:absent(f, gen)
  self.missed[f] = (self.missed[f] or 0) + 1
  if self.missed[f] == 1 then
    count("encounter_presence", "absent")
    try(self, "on_absent", f)
    if stale(self, gen) then return "stop" end
  end
end

-- The fighter is back after a miss. Answers "stop" when stale, "skip" when a hook removed or destroyed it (R82).
function Enc:back(f, gen)
  self.missed[f] = nil
  count("encounter_presence", "back")
  try(self, "on_back", f)
  if stale(self, gen) then return "stop" end
  if not (objectp(f) and self:has(f)) then return "skip" end
end

-- A fighter that was gone too long is dropped. Answers true when stale.
function Enc:maybe_drop(f, gen)
  local most = try(self, "absent_rounds")
  if stale(self, gen) then return true end
  if type(most) == "number" and (self.missed[f] or 0) >= most then
    self:remove(f)
    count("encounter_presence", "dropped")
    try(self, "on_dropped", f)
    if stale(self, gen) then return true end
  end
  return false
end

-- One fighter's turn. Answers true when stale.
function Enc:turn(f, gen)
  local here = try(self, "present", f)
  if stale(self, gen) then return true end
  local action, gone = self.pending[f], here == false
  local st
  if gone then -- holds position: a choice made before is not used
    action = nil
    st = self:absent(f, gen)
  elseif self.missed[f] then
    st = self:back(f, gen)
  end
  if st then return st == "stop" end
  if action == nil then -- a gone fighter always gets here, so this check also covers on_absent
    action = try(self, "default_action", f) -- a game's default may raise too (S17)
    if stale(self, gen) then return true end
    if not (objectp(f) and self:has(f)) then return false end -- a hook removed or destroyed the actor (R82)
  end
  try(self, "act", f, action)
  if stale(self, gen) then return true end
  if gone and objectp(f) and self:has(f) then return self:maybe_drop(f, gen) end
  return false
end

-- Is anyone in melee? Answers melee, stale.
function Enc:scan(gen)
  local melee = false
  for _, f in ipairs(copy(self.fighters)) do
    if objectp(f) and try(self, "in_melee", f) then melee = true end
    if stale(self, gen) then return melee, true end
  end
  return melee, false
end

-- The two-speed change, which takes effect next round (R20). Answers true when stale.
function Enc:shift(melee, gen)
  local from, to = self.speed, nil
  if from == "slow" and melee then to = "fast"
  elseif from == "fast" then
    local calm = try(self, "calm_rounds") -- a failing hook ends the fight, not the timer chain
    if stale(self, gen) then return true end
    if type(calm) == "number" and self.quiet >= math.max(1, calm) then to = "slow" end -- R97
  end
  if to then
    self.speed = to
    local changed = try(self, "differs", from, to)
    if stale(self, gen) then return true end
    try(self, "on_speed", to, changed or false)
    if stale(self, gen) then return true end
  end
  return false
end

-- The end of the round: report, hooks, melee, floor, speed. Answers true when stale.
function Enc:close_round(gen)
  self.pending, self.fresh = {}, {}
  self.round = self.round + 1
  try(self, "report", self.round)
  self.rep = nil
  if stale(self, gen) then return true end
  try(self, "on_round", self.round)
  if stale(self, gen) then return true end
  local melee, over = self:scan(gen)
  if over then return true end
  self.quiet = melee and 0 or self.quiet + 1
  self:refloor()
  if stale(self, gen) then return true end
  if self.mode == "two-speed" then return self:shift(melee, gen) end
  return false
end

function Enc:play()
  local gen = self.gen
  local live = {}
  for _, f in ipairs(self.fighters) do
    if objectp(f) then
      live[#live + 1] = f
    else -- destructed mid-fight: no hook and no log say so, the count does
      self.missed[f] = nil
      count("encounter_presence", "destroyed")
    end
  end
  self.fighters = live
  for _, f in ipairs(copy(live)) do
    if not self.fresh[f] and objectp(f) and self:has(f) and self:turn(f, gen) then return end
  end
  if self:close_round(gen) then return end
  local n = 0
  for _, f in ipairs(self.fighters) do
    if objectp(f) then n = n + 1 end
  end
  if n == 0 then return self:finish("empty") end
  self:schedule()
end

return Enc
