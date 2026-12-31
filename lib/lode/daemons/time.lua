-- The Time daemon (doc/lib/calendar.md): the clock registry, the saved anchors and staff changes.
--
-- This is the ONLY file that may use the key prefix time/ (see PROTECTED in master.lua):
--   time/clocks   { v = 1, clocks = { name -> {calendar, rate, anchor_real, anchor_game, paused} } }
--
-- The master makes one service object (clone_object("lode/daemons/time")) and calls boot() and
-- save_failed() on it. Everything stateful is in fields of self, so a reload keeps it.
--   state "loading": boot until got_clocks runs. Queries answer from config alone.
--   state "ready" or "degraded": play is the same. "degraded" is a document we could not use.
--   self.hold: a reason while writes are refused (read failed, or a document we do not understand),
--              so a good saved document is never overwritten.
--   self.unsaved: a save raised or failed; the pump retries it every 10 s.
-- Game seconds are derived, never ticked: anchor_game + floor((time() - anchor_real) * rate) + offset.
local Config = load_object("lode/util/config")
local Calendar = load_object("lode/util/calendar")
local Suggest = load_object("lode/util/suggest")
local Timefmt = load_object("lode/util/timefmt")
local Hooks = load_object("lode/util/hooks")

local Time = {}

local KEY = "time/clocks"
local MAX = 2 ^ 52
local MAX_CLOCKS, MAX_RECORDS = 32, 64
local RATE_MIN, RATE_MAX = 0.001, 10000
local RETRY_MIN, RETRY_MAX, PUMP = 30, 300, 10
local KINDS = { "hour", "day", "season" }
local MAX_SUBS, TICK_MIN, TICK_MAX = 1000, 1, 60
local KNOWN = { calendar = true, rate = true, origin = true, offset = true, accuracy_max = true }

local function count(name, label) pcall(metric_count, name, 1, label) end

local function name_ok(s) return type(s) == "string" and #s <= 32 and s:match("^[a-z][a-z0-9_]*$") ~= nil end
local function int(n, lo, hi) return type(n) == "number" and n == math.floor(n) and n >= lo and n <= hi end
local function num(n) return type(n) == "number" and n == n end

local function sorted_keys(t)
  local out = {}
  for k in pairs(t) do if type(k) == "string" then out[#out + 1] = k end end
  table.sort(out)
  return out
end

-- Text that came from a player or a file, made safe for a log line or a staff message.
local function shown(v) return (tostring(v):gsub("%c", ""):sub(1, 40)) end

------------------------------------------------------------------------------
-- State, gauges, logging

function Time:create()
  self.state = "loading"
  self.hold = nil             -- reason writes are refused, or nil
  self.unsaved = false
  self.saved = {}             -- name -> record: the live document, with records of clocks not in config
  self.clocks = {}            -- name -> clock (config plus its record)
  self.default = "main"
  self.worlds = {}
  self.logged, self.nlogged = {}, 0
  self.last_error = nil
  self.retry_delay = RETRY_MIN
  self.subs = {}              -- clock -> kind -> weak set of subscribers (Boundary events)
  self.last = {}              -- clock -> kind -> index of the last boundary reported
end

function Time:gauges()
  pcall(metric_gauge, "time_state", ({ loading = 0, ready = 1, degraded = 2 })[self.state])
  pcall(metric_gauge, "time_unsaved", self.unsaved and 1 or 0)
  local n = 0
  for _ in pairs(self.clocks) do n = n + 1 end
  pcall(metric_gauge, "time_clocks", n)
end

-- One timer per flag. If none can be set the retry would never come, so say so.
function Time:later(flag, method, delay)
  if self[flag] then return end
  if pcall(call_out, self, method, delay) then self[flag] = true
  else self:report("state", "cannot set the timer for " .. method .. "; nothing is retried until a restart") end
end

-- Every problem counts, the log line is once per text (up to 64 texts), /time shows the last one.
function Time:report(kind, text)
  count("time_config_errors", kind)
  self.last_error = text:sub(1, 200)
  if self.logged[text] then return end
  if self.nlogged < 64 then self.logged[text], self.nlogged = true, self.nlogged + 1 end
  log("time: " .. text)
end

------------------------------------------------------------------------------
-- Config: levels (for the accuracy ceiling), clocks, calendars

-- Names of the accuracy levels in game/config/calendar.lua. Only the names matter here; the formats
-- are checked where they are used. A bad list is reported and the shipped one is used.
function Time:level_names()
  local levels, why = Timefmt.levels()
  if why then self:report("levels", why .. "; using the shipped levels") end
  for _, w in ipairs(select(2, Timefmt.text())) do self:report("levels", w .. "; using the shipped text") end
  local names, set = {}, {}
  for i, l in ipairs(levels) do names[i], set[l.name] = l.name, true end
  return names, set
end

-- One clock entry: a clock table, or nil and the reason.
function Time:check_clock(name, spec, levels, cals)
  local who = "clock '" .. shown(name) .. "'"
  if not name_ok(name) then return nil, who .. ": the name must be lower case letters, digits and _, up to 32" end
  if type(spec) ~= "table" then return nil, who .. ": expected a table, got " .. type(spec) end
  for k in pairs(spec) do
    if not KNOWN[k] then return nil, who .. ": unknown field '" .. shown(k) .. "'" .. Suggest.hint(tostring(k), KNOWN) end
  end
  local rate, origin, offset = spec.rate or 1, spec.origin or 0, spec.offset or 0
  if not (num(rate) and rate >= RATE_MIN and rate <= RATE_MAX) then return nil, who .. ": rate must be 0.001 to 10000" end
  if not int(origin, 0, MAX) then return nil, who .. ": origin must be a whole number 0 to 2^52" end
  if not int(offset, -MAX, MAX) then return nil, who .. ": offset must be a whole number within 2^52" end
  local ceiling = spec.accuracy_max
  if ceiling == nil then ceiling = levels.names[1] end
  if type(ceiling) ~= "string" or not levels.set[ceiling] then
    return nil, who .. ": accuracy_max '" .. shown(ceiling) .. "' is not an accuracy level"
  end
  local cal_name = spec.calendar == nil and "standard" or spec.calendar
  if type(cal_name) ~= "string" then return nil, who .. ": calendar must be a name" end
  if cals.ok[cal_name] == nil and cals.bad[cal_name] == nil then
    local cal, why = Calendar.load(cal_name) -- logs and counts a bad calendar itself
    if cal then cals.ok[cal_name] = cal else cals.bad[cal_name] = why or "calendar not loaded" end
  end
  if cals.bad[cal_name] then
    return nil, who .. ": calendar '" .. shown(cal_name) .. "' is not available: " .. cals.bad[cal_name]
  end
  return { name = name, calendar = cal_name, cal = cals.ok[cal_name], rate = rate, origin = origin,
           offset = offset, accuracy_max = ceiling }
end

-- The clocks file, or the shipped one if the game's raised or has the wrong shape.
function Time:clocks_config()
  local shipped = load_object("lode/defaults/clocks")
  local ok, cfg = pcall(Config.get, "clocks")
  local why
  if not ok then why = "clocks config not loaded: " .. tostring(cfg)
  elseif type(cfg.clocks) ~= "table" then why = "clocks: expected a table"
  elseif cfg.worlds ~= nil and type(cfg.worlds) ~= "table" then why = "worlds: expected a table"
  elseif cfg.default ~= nil and type(cfg.default) ~= "string" then why = "default: expected a clock name" end
  if why then
    self:report("clocks", why .. "; using the shipped clocks")
    return shipped
  end
  return cfg
end

-- Build the registry from config. A bad entry is dropped and reported; "main" always exists.
function Time:configure()
  local cfg = self:clocks_config()
  local names, set = self:level_names()
  local levels = { names = names, set = set }
  local cals, clocks, n = { ok = {}, bad = {} }, {}, 0
  for k in pairs(cfg.clocks) do
    if type(k) ~= "string" then self:report("clocks", "clocks: a clock name must be a string") end
  end
  -- At most 32 clocks, "main" among them: it is always there, so the others get 31.
  for _, name in ipairs(sorted_keys(cfg.clocks)) do
    if name ~= "main" then
      if n >= MAX_CLOCKS - 1 then
        self:report("clocks", "clocks: more than " .. MAX_CLOCKS .. " clocks; '" .. shown(name) .. "' dropped")
      else
        local c, why = self:check_clock(name, cfg.clocks[name], levels, cals)
        if c then clocks[name], n = c, n + 1 else self:report("clocks", why) end
      end
    end
  end
  if cfg.clocks.main ~= nil then
    local c, why = self:check_clock("main", cfg.clocks.main, levels, cals)
    if c then clocks.main = c else self:report("clocks", why) end
  end
  if not clocks.main then
    local main = load_object("lode/defaults/clocks").clocks.main
    clocks.main = self:check_clock("main", main, levels, cals) -- the shipped one: cannot be bad
  end
  self.default = "main"
  if cfg.default ~= nil then
    if clocks[cfg.default] then self.default = cfg.default
    else self:report("clocks", "default: '" .. shown(cfg.default) .. "' is not a clock; using 'main'") end
  end
  self.worlds = {}
  for world, clock in pairs(cfg.worlds or {}) do
    if name_ok(world) and type(clock) == "string" and clocks[clock] then self.worlds[world] = clock
    else self:report("clocks", "worlds: '" .. shown(world) .. "' does not name a world and a clock") end
  end
  self.clocks = clocks
end

------------------------------------------------------------------------------
-- Records: the saved anchors

local function valid_rec(r)
  return type(r) == "table" and type(r.calendar) == "string" and type(r.paused) == "boolean"
    and num(r.rate) and r.rate >= RATE_MIN and r.rate <= RATE_MAX
    and int(r.anchor_real, 0, MAX) and int(r.anchor_game, 0, MAX)
end

local function fresh(c)
  return { calendar = c.calendar, rate = c.rate, anchor_real = 0, anchor_game = c.origin, paused = false }
end

-- The game second now (A1). A paused clock stands still. A wall clock that steps back holds at 0.
local function game_seconds(c, t)
  local r = c.rec
  local g = r.anchor_game
  if not r.paused then g = g + math.floor(math.max(0, t - r.anchor_real) * r.rate) end
  return math.min(MAX, math.max(0, g + c.offset))
end

-- Move the anchor to now at the rate it was made under, so what comes next never rewrites the past.
local function rebase(r, t)
  if not r.paused then r.anchor_game = math.min(MAX, r.anchor_game + math.floor(math.max(0, t - r.anchor_real) * r.rate)) end
  r.anchor_real = t
end

-- Give every clock its record. While the state is loading or held the records are throwaways
-- (the new-clock rule, nothing counted, nothing saved). Otherwise they live in self.saved and the
-- rules of "Who owns what on restart" run. Returns true if self.saved changed.
function Time:bind(live)
  local t, changed = time(), false
  for _, c in pairs(self.clocks) do
    if not live then
      c.rec = fresh(c)
    else
      local r = self.saved[c.name]
      if r and not valid_rec(r) then
        self:report("state", "the saved record of clock '" .. shown(c.name) .. "' is bad; starting it new")
        r, self.saved[c.name] = nil, nil
      end
      if not r then
        r = fresh(c)
        self.saved[c.name] = r
        count("time_rebases", "new")
        changed = true
      else
        if r.rate ~= c.rate then
          rebase(r, t)
          r.rate = c.rate
          count("time_rebases", "rate")
          changed = true
        end
        if r.calendar ~= c.calendar then
          r.calendar = c.calendar
          count("time_rebases", "calendar")
          changed = true
        end
      end
      c.rec = r
    end
  end
  self:gauges()
  return changed
end

------------------------------------------------------------------------------
-- Boot and the saved document

function Time:boot()
  if self.booted then return end
  self.booted = true
  self:configure()
  self:bind(false)
  self:read()
end

function Time:read()
  self.reading = true
  if not pcall(restore_object, KEY, self, "got_clocks") then
    self.reading = false
    self:load_failed("error", "the saved clocks cannot be read yet")
  end
end

-- Writes are refused until a read succeeds, so a good document is never overwritten.
function Time:load_failed(kind, why)
  count("time_state_loads", kind)
  self.state, self.hold = "degraded", why
  self:report("state", why .. "; retrying")
  self:gauges()
  self:later("retry_set", "retry_read", self.retry_delay)
  self.retry_delay = math.min(self.retry_delay * 2, RETRY_MAX)
end

function Time:retry_read()
  self.retry_set = false
  if self.hold then self:read() end
end

-- restore_object answers here: data is the saved table, nil if nothing was saved.
function Time:got_clocks(_, data, err)
  if not self.reading then return count("time_state_loads", "ignored") end -- a late or repeated answer
  self.reading = false
  if err then return self:load_failed("error", "the saved clocks could not be read (" .. shown(err) .. ")") end
  local saved, kind, replaced = {}, "empty", false
  if data == nil then
    kind = "empty"
  elseif type(data) ~= "table" then
    -- Not a document at all: nothing to lose. Play on, and the next save replaces it.
    kind, replaced = "bad", true
    self:report("state", "the saved clocks are not a table; starting them new")
  elseif data.v ~= 1 or type(data.clocks) ~= "table" then
    return self:load_failed("bad", "the saved clocks have version " .. shown(data.v) .. " or no clock list")
  else
    local n = 0
    for _ in pairs(data.clocks) do n = n + 1 end
    if n > MAX_RECORDS then
      return self:load_failed("bad", "the saved clocks have " .. n .. " records (more than " .. MAX_RECORDS .. ")")
    end
    kind = "ok"
    for name, r in pairs(data.clocks) do
      -- A record of a clock not in config is kept and left alone. bind() checks the others.
      if type(name) == "string" and type(r) == "table" then saved[name] = r end
    end
  end
  count("time_state_loads", kind)
  if self.hold then log("time: the saved clocks were read again; writes resume") end -- the end of "degraded"
  self.saved, self.hold = saved, nil
  self.retry_delay = RETRY_MIN
  self.state = replaced and "degraded" or "ready"
  if self:bind(true) or self.unsaved or replaced then self:save() end
  self:gauges()
end

------------------------------------------------------------------------------
-- Saving. save_object returns at once; the write may still fail later (save_failed).

function Time:save()
  if self.state == "loading" or self.hold then return false end
  local ok, err = pcall(save_object, KEY, { v = 1, clocks = self.saved })
  if not ok then
    count("time_saves", "refused")
    self:report("state", "the clocks cannot be saved yet (" .. shown(err) .. "); retrying")
    self:mark_unsaved()
    return false
  end
  count("time_saves", "queued")
  self.unsaved = false
  if self.state == "degraded" then self.state = "ready" end -- a document that was not a table is replaced
  self:gauges()
  return true
end

function Time:mark_unsaved()
  self.unsaved = true
  self:gauges()
  self:later("pump_set", "pump", PUMP)
end

function Time:pump()
  self.pump_set = false
  if self.unsaved then self:save() end
end

-- The master calls this for the save_failed apply.
function Time:save_failed(key, reason)
  if object_maker(self) ~= "lode/master.lua" then error("not the time service", 2) end
  if key ~= KEY then return end
  count("time_saves", "failed")
  log("time: save failed for " .. key .. " (" .. shown(reason) .. ")")
  self:mark_unsaved()
end

------------------------------------------------------------------------------
-- Asking the clocks

-- The clock named name (nil: the default), or nil.
function Time:clock(name)
  return self.clocks[name == nil and self.default or name]
end

function Time:names() return sorted_keys(self.clocks) end

function Time:default_name() return self.default end

-- The clock name a world maps to, or nil.
function Time:world_clock(world) return self.worlds[world] end

-- Game seconds now on a clock, or nil if there is no such clock.
function Time:now(name)
  local c = self:clock(name)
  return c and game_seconds(c, time())
end

-- The calendar fields now on a clock: fields, or nil and a message. With extras, f.extra holds what
-- the calendar's fields hook adds (a table, empty if it has none).
function Time:fields(name, extras)
  local c = self:clock(name)
  if not c then return nil, "There is no such clock." end
  local f, why = c.cal:fields(game_seconds(c, time()))
  if f and extras then f.extra = c.cal:extras(f) end
  return f, why
end

-- Everything /time shows (Phase 5).
function Time:status()
  local list = {}
  for _, name in ipairs(self:names()) do
    local c = self.clocks[name]
    list[#list + 1] = { name = name, calendar = c.calendar, rate = c.rate, paused = c.rec.paused,
                        accuracy_max = c.accuracy_max, now = game_seconds(c, time()) }
  end
  return { state = self.state, unsaved = self.unsaved, hold = self.hold, last_error = self.last_error,
           clocks = list, events = self:events_on(), subscribers = self.nsubs or 0 }
end

-- After an edit of the config files: build the registry again. Anchors are kept, and a changed rate
-- re-bases them. Staff use this through update(); it never loses a saved record.
function Time:reload()
  count("time_reloads")
  self:configure()
  if self.state == "loading" or self.hold then self:bind(false)
  elseif self:bind(true) then self:save() end
  self:arm()
end

------------------------------------------------------------------------------
-- Staff changes. The caller checks the permission (time.set) and the daemon checks the state.
-- Each returns true, or nil and a message for the staff member (the clock name is cleaned).

local function refuse(msg)
  count("time_changes", "refused")
  return nil, msg
end

function Time:change(kind, name, who, apply)
  if self.state == "loading" then return refuse("The clocks are still loading.") end
  if self.hold then return refuse("The saved clock state is unavailable.") end
  local c = self.clocks[name]
  if not c then
    local hint = type(name) == "string" and Suggest.hint(name, self.clocks) or ""
    return refuse("There is no clock '" .. escape(shown(name)) .. "'." .. hint)
  end
  local msg, label = apply(c, c.rec, time())
  if msg then return refuse(msg) end
  count("time_changes", kind)
  self:arm()
  log("time: " .. shown(who) .. " " .. kind .. " " .. name .. (label and (" " .. shown(label)) or ""))
  self:save()
  return true
end

-- Set a clock to a game second (the caller parsed the date with the calendar). label is only logged.
function Time:set(name, target, who, label)
  return self:change("set", name, who, function(c, r, t)
    local g = int(target, 0, MAX) and target - c.offset
    if not g or g < 0 or g > MAX then return "That date cannot be set on this clock." end
    r.anchor_real, r.anchor_game = t, g
    return nil, label
  end)
end

function Time:pause(name, who)
  return self:change("pause", name, who, function(_, r, t)
    if r.paused then return "That clock is already paused." end
    rebase(r, t)
    r.paused = true
  end)
end

function Time:resume(name, who)
  return self:change("resume", name, who, function(_, r, t)
    if not r.paused then return "That clock is not paused." end
    r.anchor_real, r.paused = t, false
  end)
end

------------------------------------------------------------------------------
-- Boundary events (doc/lib/calendar.md, "Boundary events"). One timer for every clock, at most 60 s
-- ahead; many boundaries at once give one event with skipped = n - 1.

function Time:events_on()
  local ok, cfg = pcall(Config.get, "calendar")
  return not (ok and type(cfg) == "table" and cfg.events == false)
end

-- Index of the boundary of this kind that game second g is in. It only grows with g. A season is
-- counted from the first season's month; months before it belong to the last season of the year before.
local function boundary(c, kind, g)
  local cal = c.cal
  if kind == "hour" then return math.floor(g / cal.hour_secs) end
  if kind == "day" then return math.floor(g / cal.day_secs) end
  local ss = cal.seasons
  if #ss == 0 then return 0 end
  local f = cal:fields(g)
  if not f then return 0 end
  if f.month < ss[1].at then return (f.year - 1) * #ss + #ss end
  local i = 1
  for n, e in ipairs(ss) do if e.at <= f.month then i = n end end
  return f.year * #ss + i
end

-- Drop what is destructed, return the live subscribers of a set as a list.
local function live(set)
  local out = {}
  for o in pairs(set) do
    if objectp(o) then out[#out + 1] = o else set[o] = nil end
  end
  return out
end

-- The exact count. on and off only adjust self.nsubs, so a full count (which also drops the
-- destructed) is made by the tick and when the limit is reached.
function Time:subscribers()
  local n = 0
  for _, kinds in pairs(self.subs) do
    for _, set in pairs(kinds) do n = n + #live(set) end
  end
  self.nsubs = n
  pcall(metric_gauge, "time_subscribers", n)
  return n
end

function Time:on(name, kind, obj)
  if not (type(kind) == "string" and (kind == "hour" or kind == "day" or kind == "season")) then
    count("time_subscribe_refused", "kind")
    return false, "The kind must be hour, day or season."
  end
  if type(name) ~= "string" or not self.clocks[name] then
    count("time_subscribe_refused", "clock")
    return false, "There is no such clock."
  end
  if not objectp(obj) then count("time_subscribe_refused", "object") return false, "The subscriber must be a live object." end
  if not self:events_on() then count("time_subscribe_refused", "off") return false, "Boundary events are off." end
  local kinds = self.subs[name] or {}
  local set = kinds[kind] or setmetatable({}, { __mode = "k" })
  if not set[obj] and (self.nsubs or 0) >= MAX_SUBS and self:subscribers() >= MAX_SUBS then
    count("time_subscribe_refused", "limit")
    if not self.limit_logged then
      self.limit_logged = true
      log("time: the limit of " .. MAX_SUBS .. " event subscribers is reached; more are refused")
    end
    return false, "There are already " .. MAX_SUBS .. " subscribers."
  end
  if not set[obj] then
    self.nsubs = (self.nsubs or 0) + 1
    pcall(metric_gauge, "time_subscribers", self.nsubs)
  end
  set[obj], kinds[kind], self.subs[name] = true, set, kinds
  self.last[name] = self.last[name] or {}
  -- the baseline is now, so a boundary between this call and the first tick is not missed (while
  -- loading the records are throwaways, so the first tick sets it)
  if self.state ~= "loading" and self.last[name][kind] == nil then
    self.last[name][kind] = boundary(self.clocks[name], kind, game_seconds(self.clocks[name], time()))
  end
  self:arm()
  return true
end

function Time:off(name, kind, obj)
  local set = type(name) == "string" and self.subs[name] and self.subs[name][kind]
  if not set or not set[obj] then return false end
  set[obj] = nil
  self.nsubs = math.max(0, (self.nsubs or 1) - 1)
  pcall(metric_gauge, "time_subscribers", self.nsubs)
  return true
end

-- Set the one timer for the nearest boundary of a running clock that has a subscriber (1 to 60 s).
function Time:arm()
  if not self:events_on() then return end
  local best
  for name, kinds in pairs(self.subs) do
    local c = self.clocks[name]
    if c and not c.rec.paused then
      local unit
      for _, kind in ipairs(KINDS) do
        if kinds[kind] and next(kinds[kind]) ~= nil then
          local u = kind == "hour" and c.cal.hour_secs or c.cal.day_secs
          if not unit or u < unit then unit = u end
        end
      end
      if unit then
        local g = game_seconds(c, time())
        local d = math.ceil(((math.floor(g / unit) + 1) * unit - g) / c.rec.rate)
        if not best or d < best then best = d end
      end
    end
  end
  if not best then return end
  best = math.max(TICK_MIN, math.min(TICK_MAX, best))
  -- a pending timer that is later than this one is not replaced: a second, nearer one is set, and
  -- the stale one is ignored by tick when it fires while a nearer-set one is still due
  local due = time() + best
  if self.tick_due and self.tick_due <= due then return end
  if pcall(call_out, self, "tick", best) then self.tick_due = due
  else self:report("state", "cannot set the timer for tick; nothing is retried until a restart") end
end

-- A copy of the fields that a subscriber may change without touching anyone else's.
local function copy(f)
  local c = {}
  for k, v in pairs(f) do c[k] = v end
  c.moon = {}
  for k, v in pairs(f.moon or {}) do c.moon[k] = v end
  return c
end

function Time:tick()
  -- an older, longer timer firing while a later-set one is still due is ignored (that one will tick)
  if self.tick_due and time() < self.tick_due - 1 then return end
  if self.tick_due then pcall(metric_observe, "time_tick_lag", math.max(0, time() - self.tick_due)) end
  self.tick_due = nil
  if not self:events_on() then return end
  if self.state ~= "loading" then
    local names = {}
    for name in pairs(self.subs) do names[#names + 1] = name end
    table.sort(names)
    for _, name in ipairs(names) do self:tick_clock(name) end
  end
  self:subscribers()
  self:arm()
end

function Time:tick_clock(name)
  local c, kinds = self.clocks[name], self.subs[name]
  if not c then -- the clock left the config: its subscribers would wait for ever
    self.subs[name], self.last[name] = nil, nil
    self:report("clocks", "clock '" .. shown(name) .. "' left the config; its event subscribers are dropped")
    return
  end
  local g = game_seconds(c, time())
  for _, kind in ipairs(KINDS) do
    local subs = kinds[kind] and live(kinds[kind]) or {}
    if #subs == 0 then
      self.last[name][kind] = nil
    else
      local idx, last = boundary(c, kind, g), self.last[name][kind]
      self.last[name][kind] = idx
      if last and idx > last then self:send(name, kind, subs, idx - last - 1) end
    end
  end
end

function Time:send(name, kind, subs, skipped)
  local f = self:fields(name)
  if not f then
    self:report("state", "clock '" .. shown(name) .. "' cannot give its fields; the " .. kind .. " event is not sent")
    return
  end
  count("time_events", kind) -- only an event that is sent
  if skipped > 0 then pcall(metric_observe, "time_skipped", skipped) end
  local method = "on_" .. kind
  for _, o in ipairs(subs) do
    if objectp(o) and not Hooks.notify(o, method, name, copy(f), skipped) then count("time_hook_failures", "event") end
  end
end

return Time
