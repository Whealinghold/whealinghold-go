-- The encounter clock (doc/prd/tactical-combat.md, U3). One clock per encounter: every
-- fighter acts once at the end of each round, and the round is short while anyone is in
-- melee and long otherwise. A player may set a pace, the shortest round they want; the
-- whole fight takes the longest pace anyone in it set (R28, R60). std owns the clock and
-- the events. The game owns what an action does, who is in melee, how long a round is and
-- who has a pace: those are hooks with dull defaults.
-- Spike: no battlefield yet, and an action is an opaque value std never reads.
local Enc = {}

local function try(self, m, ...)
  local ok, res = pcall(self[m], self, ...)
  if not ok then
    log("encounter " .. m .. " failed in " .. object_name(self) .. ": " .. tostring(res))
    self:finish("error")
  end
  return ok and res or nil
end

function Enc:create()
  self.fighters, self.pending, self.fresh = {}, {}, {}
  self.mode = "two-speed" -- or "slow" or "fast" (R32)
  self.speed, self.round, self.quiet, self.floor = "slow", 0, 0, 0
  self.running = false
end

-- Hooks. A game overrides these.
function Enc:length(speed) return speed == "fast" and 2 or 6 end -- seconds per round
function Enc:calm_rounds() return 3 end -- rounds without melee before the fight slows
function Enc:pace_cap() return 20 end -- the longest pace anyone may ask for (R28)
function Enc:in_melee(f) return false end
function Enc:pace(f) return nil end -- seconds this fighter's player wants a round to last at least
function Enc:default_action(f) return "hold" end -- R23
function Enc:act(f, action) end -- the game resolves one fighter's action
function Enc:on_join(f) end
function Enc:on_round(n) end
function Enc:on_end(reason) self:tell_all("The fight is over.\n") end
-- changed: the round really gets longer or shorter, which the pace floor can prevent (R61).
function Enc:on_speed(speed, changed)
  if changed then self:tell_all(speed == "fast" and "The fight quickens.\n" or "The fight slows.\n") end
end
-- Nobody is named and no reason is given (R31).
function Enc:on_pace(floor)
  self:tell_all(floor > 0 and ("Rounds now last at least " .. string.format("%g", floor) .. " seconds.\n")
    or "Rounds no longer have a minimum length.\n")
end

function Enc:tell_all(text)
  for _, f in ipairs(self.fighters) do
    if objectp(f) and f.tell then f:tell(text) end
  end
end

function Enc:add(f)
  if not objectp(f) then return false end
  for _, g in ipairs(self.fighters) do if g == f then return false end end
  self.fighters[#self.fighters + 1] = f
  if self.running then self.fresh[f] = true end -- acts from the next round (S15)
  try(self, "on_join", f)
  return true
end

function Enc:remove(f)
  for i, g in ipairs(self.fighters) do
    if g == f then table.remove(self.fighters, i) break end
  end
  self.pending[f], self.fresh[f] = nil, nil
end

-- The player's or NPC's choice for this round. The action is the game's to check in act().
function Enc:choose(f, action)
  for _, g in ipairs(self.fighters) do
    if g == f then self.pending[f] = action return true end
  end
  return false
end

-- The longest pace of a fighter in the fight. A hook that fails, or answers with anything
-- but a positive number, counts as no pace; a long pace is cut to the cap (R60).
function Enc:pace_floor()
  local cap, top = self:pace_cap(), 0
  for _, f in ipairs(self.fighters) do
    if objectp(f) then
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
  self.speed = self.mode == "fast" and "fast" or "slow"
  self.round, self.quiet, self.floor = 0, 0, 0 -- a fight that ended can start again
  self.pending, self.fresh = {}, {}
  self:refloor()
  if self.running then self:schedule() end
  return true
end

function Enc:arm() self.timer = call_out(self, "resolve", self:round_len(self.speed)) end
function Enc:schedule() try(self, "arm") end

function Enc:finish(reason)
  if not self.running then return end
  self.running = false
  if self.timer then remove_call_out(self.timer) end
  self:on_end(reason) -- not through try: a failing hook must not loop back here
end

-- The round's time is up: everyone acts, once.
function Enc:resolve()
  if not self.running then return end
  local live = {}
  for _, f in ipairs(self.fighters) do
    if objectp(f) then live[#live + 1] = f end
  end
  self.fighters = live
  for _, f in ipairs(live) do
    if not self.fresh[f] then
      try(self, "act", f, self.pending[f] or self:default_action(f))
      if not self.running then return end
    end
  end
  self.pending, self.fresh = {}, {}
  self.round = self.round + 1
  try(self, "on_round", self.round)
  if not self.running then return end
  local melee = false
  for _, f in ipairs(live) do
    if try(self, "in_melee", f) then melee = true end
    if not self.running then return end
  end
  self.quiet = melee and 0 or self.quiet + 1
  self:refloor()
  if not self.running then return end
  if self.mode == "two-speed" then -- takes effect next round (R20)
    local from, to = self.speed, nil
    if from == "slow" and melee then to = "fast"
    elseif from == "fast" and self.quiet >= self:calm_rounds() then to = "slow" end
    if to then
      self.speed = to
      local changed = try(self, "differs", from, to)
      if not self.running then return end
      try(self, "on_speed", to, changed or false)
      if not self.running then return end
    end
  end
  if #live == 0 then return self:finish("empty") end
  self:schedule()
end

return Enc
