-- Calendar spec, checker and arithmetic (doc/lib/calendar.md). Pure: no clock, no state.
--   Calendar.check(spec, label, opts) -> compiled calendar | nil, message   (never raises)
--   Calendar.load(name)               -> compiled calendar | nil, message   (lode/ or game/calendars/)
--   cal:fields(game_seconds)          -> fields | nil, message
--   cal:seconds({year, month, day, hour, minute, second}) -> game_seconds | nil, message
--   cal:extras(fields)                -> table of extra string fields (the optional `fields` hook)
-- `opts.game` says the spec came from game/calendars/ (only those may carry a `fields` hook).
-- Leap years are counted in closed form, so conversion is O(months + log years), never O(years).
local Suggest = load_object("lode/util/suggest")
local Calendar = {}

local MAX_SEC = 2 ^ 52
local MAX_DEPTH, MAX_NAME, MAX_YEAR_DAYS, MAX_DAY_SECONDS = 4, 24, 100000, 1000000
local MAX_LCM = 1000000000
local FIELDS = {
  base = true, epoch_year = true, epoch_weekday = true, day = true, week = true, months = true,
  leap = true, eras = true, seasons = true, dayparts = true, moons = true, extra = true,
  fields = true, add = true, remove = true,
}
local LISTS = { week = true, months = true, eras = true, seasons = true, dayparts = true, moons = true }
local BUILTIN = {
  year = true, era = true, era_year = true, month = true, month_name = true, day = true,
  weekday = true, weekday_name = true, hour = true, minute = true, second = true,
  daypart = true, season = true, moon = true,
}
local SHIPPED = { standard = true, simple = true } -- for "did you mean"; there is no efun to list game/

-- One log line per distinct text (a hook that fails on every query must not flood the log). The
-- set is capped: past the cap a new text is still logged, just not remembered.
local logged, nlogged = {}, 0
local function note(text)
  if logged[text] then return end
  if nlogged < 64 then logged[text], nlogged = true, nlogged + 1 end
  log(text)
end

local function count(name, label, n) pcall(metric_count, name, n or 1, label) end

local function name_ok(s) return type(s) == "string" and #s <= 32 and s:match("^[a-z][a-z0-9_]*$") ~= nil end

local function int(n, lo, hi) return type(n) == "number" and n == math.floor(n) and n >= lo and n <= hi end

-- A displayed name: 1 to 24 bytes, no control characters.
local function shown(s) return type(s) == "string" and #s >= 1 and #s <= MAX_NAME and not s:find("%c") end

local function gcd(a, b)
  while b ~= 0 do -- (not `a, b = b, a % b`: gopher-lua evaluates that swap wrongly for locals)
    local r = a % b
    a = b
    b = r
  end
  return a
end

local function lcm(a, b) return a / gcd(a, b) * b end

-- Keys of `t` must all be in `allowed` (a set); returns nil, message on the first stranger.
local function only(t, allowed, what)
  local named = {}
  for k in pairs(allowed) do
    if type(k) == "string" then named[k] = true end
  end
  for k in pairs(t) do
    if k ~= "__index" and not allowed[k] then
      return nil, (what and what .. ": " or "") .. "unknown field '" .. tostring(k) .. "'" .. (type(k) == "string" and Suggest.hint(k, named) or "")
    end
  end
  return true
end

local function copy_list(l)
  local out = {}
  for i, v in ipairs(l) do out[i] = v end
  return out
end

local function entry_name(e) return type(e) == "table" and e[1] or e end

-- ---- composition --------------------------------------------------------------------------

local function load_named(name)
  if not name_ok(name) then return nil, "bad calendar name (a-z, 0-9 and _, at most 32)" end
  local lp, gp = "lode/calendars/" .. name, "game/calendars/" .. name
  local a, b = has_program(lp), has_program(gp)
  if a and b then return nil, "calendar '" .. name .. "' is in both lode/ and game/ (a game cannot shadow Lode)" end
  local path = (a and lp) or (b and gp)
  if not path then return nil, "unknown calendar '" .. name .. "'" .. Suggest.hint(name, SHIPPED) end
  local ok, t = pcall(load_object, path)
  if not ok then return nil, "calendar '" .. name .. "' is broken: " .. tostring(t) end
  if type(t) ~= "table" then return nil, "calendar '" .. name .. "' must return a table" end
  return t, path, b and true or false
end

local function edit(list, key, spec)
  local names = {}
  for _, e in ipairs(list) do names[entry_name(e)] = true end
  if spec.remove and spec.remove[key] ~= nil then
    local r = spec.remove[key]
    if type(r) ~= "table" then return nil, "remove." .. key .. ": must be a list of names" end
    local gone = {}
    for i, n in ipairs(r) do
      if type(n) ~= "string" or not names[n] then return nil, "remove." .. key .. "[" .. i .. "]: no '" .. tostring(n) .. "' to remove" .. (type(n) == "string" and Suggest.hint(n, names) or "") end
      gone[n] = true
    end
    local out = {}
    for _, e in ipairs(list) do
      if not gone[entry_name(e)] then out[#out + 1] = e end
    end
    list = out
  end
  if spec.add and spec.add[key] ~= nil then
    local a = spec.add[key]
    if type(a) ~= "table" then return nil, "add." .. key .. ": must be a list" end
    list = copy_list(list)
    for _, e in ipairs(a) do list[#list + 1] = e end
  end
  return list
end

-- The merged raw spec of `spec` and its base chain. `seen` holds paths in the chain; `n` is its length.
local function expand(spec, n, seen, game)
  if n > MAX_DEPTH then return nil, "base chain is longer than " .. MAX_DEPTH .. " calendars" end
  local ok, why = only(spec, FIELDS)
  if not ok then return nil, why end
  if spec.fields ~= nil and not game then return nil, "fields: only a calendar in game/calendars/ may have a hook" end
  local merged = {}
  if spec.base ~= nil then
    local b, path, bgame = load_named(spec.base)
    if not b then return nil, "base: " .. path end
    if seen[path] then return nil, "base chain loops back to '" .. spec.base .. "'" end
    seen[path] = true
    local m, msg = expand(b, n + 1, seen, bgame)
    if not m then return nil, "base '" .. spec.base .. "': " .. msg end
    for k, v in pairs(m) do merged[k] = v end
  end
  for k, v in pairs(spec) do
    if k ~= "base" and k ~= "add" and k ~= "remove" and k ~= "__index" then merged[k] = v end
  end
  for _, which in ipairs({ "add", "remove" }) do
    local t = spec[which]
    if t ~= nil then
      if type(t) ~= "table" then return nil, which .. ": must be a table of lists" end
      local ok2, why2 = only(t, LISTS, which)
      if not ok2 then return nil, why2 end
    end
  end
  for key in pairs(LISTS) do
    if (spec.add and spec.add[key] ~= nil) or (spec.remove and spec.remove[key] ~= nil) then
      local list = merged[key]
      if list == nil then list = {} end
      if type(list) ~= "table" then return nil, key .. ": must be a list" end
      local out, msg = edit(list, key, spec)
      if not out then return nil, msg end
      merged[key] = out
    end
  end
  return merged
end

-- ---- validation of the merged spec ---------------------------------------------------------

local function names_unique(list, label)
  local seen = {}
  for i, e in ipairs(list) do
    local n = entry_name(e)
    if seen[n] then return nil, label .. "[" .. i .. "]: '" .. n .. "' is listed twice" end
    seen[n] = true
  end
  return true
end

local function list_of(v, label, max, min)
  if v == nil then v = {} end
  if type(v) ~= "table" then return nil, label .. ": must be a list" end
  local n = #v
  for k in pairs(v) do
    if type(k) ~= "number" or k < 1 or k > n or k ~= math.floor(k) then return nil, label .. ": must be a list" end
  end
  if n > max then return nil, label .. ": at most " .. max .. " entries" end
  if n < (min or 0) then return nil, label .. ": needs at least " .. (min or 0) .. " entry" end
  return v
end

-- A list of `{ name, number }` pairs whose numbers are whole, in [lo, hi] and strictly ascending.
local function ascending(v, label, max, lo, hi, what)
  local l, why = list_of(v, label, max)
  if not l then return nil, why end
  local out, last = {}, nil
  for i, e in ipairs(l) do
    local at = label .. "[" .. i .. "]"
    if type(e) ~= "table" then return nil, at .. ": must be { name, " .. what .. " }" end
    local ok, w = only(e, { [1] = true, [2] = true }, at)
    if not ok then return nil, w end
    if not shown(e[1]) then return nil, at .. ": name must be 1 to " .. MAX_NAME .. " characters with no control characters" end
    if not int(e[2], lo, hi) then return nil, at .. ": " .. what .. " must be a whole number " .. lo .. " to " .. hi end
    if last and e[2] <= last then return nil, at .. ": " .. what .. " must be higher than the one before" end
    last = e[2]
    out[i] = { name = e[1], at = e[2] }
  end
  return out
end

local function leap_rule(v)
  if v == nil or v == false then return nil end
  if type(v) ~= "table" then return nil, "leap: must be { every = n, except = n, unless = n } or false" end
  local ok, why = only(v, { every = true, except = true, unless = true }, "leap")
  if not ok then return nil, why end
  if not int(v.every, 1, 100000) then return nil, "leap.every: must be a whole number 1 to 100000" end
  if v.except ~= nil and not int(v.except, 1, 100000) then return nil, "leap.except: must be a whole number 1 to 100000" end
  if v.unless ~= nil then
    if v.except == nil then return nil, "leap.unless: needs leap.except" end
    if not int(v.unless, 1, 100000) then return nil, "leap.unless: must be a whole number 1 to 100000" end
  end
  local m1 = v.every
  local m2 = v.except and lcm(m1, v.except) or nil
  local m3 = v.unless and lcm(m2, v.unless) or nil
  if (m3 or m2 or m1) > MAX_LCM then return nil, "leap: the least common multiple of the numbers is over " .. MAX_LCM end
  return { m1 = m1, m2 = m2, m3 = m3 }
end

local function compile(m)
  local cal = {}
  -- epoch
  local ey = m.epoch_year == nil and 1 or m.epoch_year
  if not int(ey, 0, 1000000000) then return nil, "epoch_year: must be a whole number 0 to 1000000000" end
  cal.epoch_year = ey
  -- day
  local d = m.day == nil and { 24, 60, 60 } or m.day
  if type(d) ~= "table" or #d ~= 3 then return nil, "day: must be { hours, minutes, seconds }" end
  local ok, why = only(d, { [1] = true, [2] = true, [3] = true }, "day")
  if not ok then return nil, why end
  for i, label in ipairs({ "hours", "minutes", "seconds" }) do
    if not int(d[i], 1, 1000) then return nil, "day." .. label .. ": must be a whole number 1 to 1000" end
  end
  if d[1] * d[2] * d[3] > MAX_DAY_SECONDS then return nil, "day: at most " .. MAX_DAY_SECONDS .. " seconds" end
  cal.hours, cal.minutes, cal.sec_per_min = d[1], d[2], d[3]
  cal.hour_secs, cal.day_secs = d[2] * d[3], d[1] * d[2] * d[3] -- (a field `seconds` would hide the method)
  -- week
  local week, w = list_of(m.week, "week", 32)
  if not week then return nil, w end
  cal.week = {}
  for i, n in ipairs(week) do
    if not shown(n) then return nil, "week[" .. i .. "]: name must be 1 to " .. MAX_NAME .. " characters with no control characters" end
    cal.week[i] = n
  end
  local ew = m.epoch_weekday == nil and 1 or m.epoch_weekday
  if not int(ew, 1, 1000000) then return nil, "epoch_weekday: must be a whole number 1 or more" end
  if #cal.week > 0 and ew > #cal.week then return nil, "epoch_weekday: must be 1 to " .. #cal.week .. " (the length of week)" end
  cal.epoch_weekday = ew
  -- leap rule
  local rule, lw = leap_rule(m.leap)
  if lw then return nil, lw end
  cal.rule = rule
  -- months
  local ms, mw = list_of(m.months, "months", 64, 1)
  if not ms then return nil, mw end
  cal.months, cal.len, cal.leap_len, cal.extra_days = {}, 0, 0, 0
  local any_leap = false
  for i, e in ipairs(ms) do
    local at = "months[" .. i .. "]"
    if type(e) ~= "table" then return nil, at .. ": must be { name, days } or { name, days, leap = n }" end
    local ok2, w2 = only(e, { [1] = true, [2] = true, leap = true }, at)
    if not ok2 then return nil, w2 end
    if not shown(e[1]) then return nil, at .. ": name must be 1 to " .. MAX_NAME .. " characters with no control characters" end
    if not int(e[2], 1, 1000) then return nil, at .. ": days must be a whole number 1 to 1000" end
    local leap = e.leap
    if leap ~= nil then
      if not int(leap, 1, 1000) then return nil, at .. ": leap must be a whole number 1 to 1000" end
      if not rule then return nil, at .. ": has leap but the calendar has no leap rule" end
      any_leap = true
    end
    cal.months[i] = { name = e[1], days = e[2], leap = leap or e[2] }
    cal.len = cal.len + e[2]
    cal.leap_len = cal.leap_len + (leap or e[2])
  end
  local uniq, uw = names_unique(ms, "months")
  if not uniq then return nil, uw end
  if cal.len > MAX_YEAR_DAYS or cal.leap_len > MAX_YEAR_DAYS then return nil, "months: a year has at most " .. MAX_YEAR_DAYS .. " days" end
  cal.extra_days = cal.leap_len - cal.len
  if cal.extra_days > cal.len then return nil, "months: the leap extra (" .. cal.extra_days .. " days) is more than an ordinary year" end
  cal.min_year = math.min(cal.len, cal.leap_len)
  cal.any_leap = any_leap and rule ~= nil
  -- eras, seasons, dayparts
  local eras, ew2 = ascending(m.eras, "eras", 16, 0, 1000000000, "year")
  if not eras then return nil, ew2 end
  cal.eras = eras
  local seasons, sw = ascending(m.seasons, "seasons", 16, 1, #cal.months, "month")
  if not seasons then return nil, sw end
  cal.seasons = seasons
  local dp, dw = ascending(m.dayparts, "dayparts", 16, 0, cal.hours - 1, "hour")
  if not dp then return nil, dw end
  cal.dayparts = dp
  -- moons
  local mn, mnw = list_of(m.moons, "moons", 8)
  if not mn then return nil, mnw end
  cal.moons = {}
  local seen = {}
  for i, e in ipairs(mn) do
    local at = "moons[" .. i .. "]"
    if type(e) ~= "table" then return nil, at .. ": must be { name, period, phases = {...} }" end
    local ok2, w2 = only(e, { [1] = true, [2] = true, phases = true, shift = true }, at)
    if not ok2 then return nil, w2 end
    if not name_ok(e[1]) or #e[1] > 24 then return nil, at .. ": name must match ^[a-z][a-z0-9_]{0,23}$" end
    if seen[e[1]] then return nil, at .. ": '" .. e[1] .. "' is listed twice" end
    seen[e[1]] = true
    if not int(e[2], 1, 1000000000) then return nil, at .. ": period must be a whole number of seconds 1 to 1000000000" end
    local ph, pw = list_of(e.phases, at .. ".phases", 16, 1)
    if not ph then return nil, pw end
    for j, p in ipairs(ph) do
      if not shown(p) then return nil, at .. ".phases[" .. j .. "]: name must be 1 to " .. MAX_NAME .. " characters with no control characters" end
    end
    local shift = e.shift == nil and 0 or e.shift
    if not int(shift, -1000000000, 1000000000) then return nil, at .. ": shift must be a whole number -1000000000 to 1000000000" end
    cal.moons[i] = { name = e[1], period = e[2], phases = copy_list(ph), shift = shift }
  end
  -- extra names and the hook
  local ex, exw = list_of(m.extra, "extra", 8)
  if not ex then return nil, exw end
  cal.extra = {}
  local exseen = {}
  for i, n in ipairs(ex) do
    if type(n) ~= "string" or #n > 24 or not n:match("^[a-z][a-z_]*$") then return nil, "extra[" .. i .. "]: must match ^[a-z][a-z_]{0,23}$" end
    if BUILTIN[n] then return nil, "extra[" .. i .. "]: '" .. n .. "' is a built-in field" end
    if exseen[n] then return nil, "extra[" .. i .. "]: '" .. n .. "' is listed twice" end
    exseen[n] = true
    cal.extra[i] = n
  end
  if m.fields ~= nil and type(m.fields) ~= "function" then return nil, "fields: must be a function" end
  cal.hook = m.fields
  return cal
end

-- ---- arithmetic -----------------------------------------------------------------------------

local Cal = {}
Cal.__index = Cal

-- Multiples of m in [0, y).
local function multiples(m, y) return math.floor((y + m - 1) / m) end

-- Leap years in [0, y).
local function leaps_before(rule, y)
  if not rule then return 0 end
  local n = multiples(rule.m1, y)
  if rule.m2 then n = n - multiples(rule.m2, y) end
  if rule.m3 then n = n + multiples(rule.m3, y) end
  return n
end

local function is_leap(rule, y)
  if not rule then return false end
  if y % rule.m1 ~= 0 then return false end
  if not rule.m2 or y % rule.m2 ~= 0 then return true end -- m2 is lcm(every, except): a multiple of both
  return rule.m3 ~= nil and y % rule.m3 == 0
end

-- Whole days from the start of the epoch year to the start of year y.
function Cal:year_start(y)
  local k = y - self.epoch_year
  if not self.any_leap then return k * self.len end
  return k * self.len + self.extra_days * (leaps_before(self.rule, y) - leaps_before(self.rule, self.epoch_year))
end

function Cal:month_days(y, m)
  local mo = self.months[m]
  return (self.any_leap and is_leap(self.rule, y)) and mo.leap or mo.days
end

function Cal:fields(s)
  if not int(s, 0, MAX_SEC) then return nil, "game seconds must be a whole number 0 to 2^52" end
  local days = math.floor(s / self.day_secs)
  local sod = s % self.day_secs
  -- largest year whose start is on or before `days`
  local lo, hi = self.epoch_year, self.epoch_year + math.floor(days / self.min_year)
  while lo < hi do
    local mid = math.floor((lo + hi + 1) / 2)
    if self:year_start(mid) <= days then lo = mid else hi = mid - 1 end
  end
  local y = lo
  local doy = days - self:year_start(y)
  local m = 1
  while doy >= self:month_days(y, m) do
    doy = doy - self:month_days(y, m)
    m = m + 1
  end
  local f = { year = y, month = m, month_name = self.months[m].name, day = doy + 1 }
  f.era, f.era_year = "", y
  for _, e in ipairs(self.eras) do
    if e.at <= y then f.era, f.era_year = e.name, y - e.at + 1 end
  end
  local nw = #self.week
  if nw > 0 then
    f.weekday = (self.epoch_weekday - 1 + days) % nw + 1
    f.weekday_name = self.week[f.weekday]
  else
    f.weekday, f.weekday_name = 0, ""
  end
  f.hour = math.floor(sod / self.hour_secs)
  f.minute = math.floor((sod % self.hour_secs) / self.sec_per_min)
  f.second = sod % self.sec_per_min
  f.daypart, f.season = "", ""
  local dps = self.dayparts
  if #dps > 0 then
    f.daypart = dps[#dps].name -- the list wraps: before the first, the last one
    for _, e in ipairs(dps) do
      if e.at <= f.hour then f.daypart = e.name end
    end
  end
  local ss = self.seasons
  if #ss > 0 then
    f.season = ss[#ss].name
    for _, e in ipairs(ss) do
      if e.at <= m then f.season = e.name end
    end
  end
  f.moon = {}
  for _, mo in ipairs(self.moons) do
    local n = #mo.phases
    f.moon[mo.name] = mo.phases[math.floor(((s - mo.shift) % mo.period) * n / mo.period) + 1]
  end
  return f
end

local function part(f, key, lo, hi, default)
  local v = f[key]
  if v == nil and default then v = default end
  if not int(v, lo, hi) then return nil, key .. ": must be a whole number " .. lo .. " to " .. hi end
  return v
end

function Cal:seconds(f)
  if type(f) ~= "table" then return nil, "expected a table of year, month, day, hour, minute, second" end
  local y, why = part(f, "year", self.epoch_year, 1e15)
  if not y then return nil, why end
  local m
  m, why = part(f, "month", 1, #self.months)
  if not m then return nil, why end
  local dim = self:month_days(y, m)
  local d
  d, why = part(f, "day", 1, dim)
  if not d then return nil, why end
  local h, mi, se
  h, why = part(f, "hour", 0, self.hours - 1, 0)
  if not h then return nil, why end
  mi, why = part(f, "minute", 0, self.minutes - 1, 0)
  if not mi then return nil, why end
  se, why = part(f, "second", 0, self.sec_per_min - 1, 0)
  if not se then return nil, why end
  local days = self:year_start(y) + (d - 1)
  for i = 1, m - 1 do days = days + self:month_days(y, i) end
  local s = days * self.day_secs + h * self.hour_secs + mi * self.sec_per_min + se
  if s > MAX_SEC then return nil, "that date is beyond what a clock can count" end
  return s
end

-- The optional `fields` hook of a game calendar: a table of name -> short string, only for names in
-- `extra`. A failure is logged and changes nothing (doc/lib/calendar.md, "The fields hook").
function Cal:extras(f)
  local out = {}
  if not self.hook then return out end
  local c = {}
  for k, v in pairs(f) do c[k] = v end
  c.moon = {}
  for k, v in pairs(f.moon or {}) do c.moon[k] = v end
  local ok, r = pcall(self.hook, c)
  if not ok or type(r) ~= "table" then
    note("calendar fields hook failed: " .. tostring(ok and "it did not return a table" or r))
    count("time_hook_failures", "fields")
    return out
  end
  local allowed = {}
  for _, n in ipairs(self.extra) do allowed[n] = true end
  local dropped = 0
  for k, v in pairs(r) do
    if allowed[k] and type(v) == "string" and #v <= 64 then out[k] = v else dropped = dropped + 1 end
  end
  if dropped > 0 then
    note("calendar fields hook: dropped " .. dropped .. " bad or unlisted fields")
    count("time_hook_failures", "dropped", dropped)
  end
  return out
end

-- ---- entry points ----------------------------------------------------------------------------

local function build(spec, label, opts, path)
  if type(spec) ~= "table" then return nil, label .. ": expected a table, got " .. type(spec) end
  local seen = {}
  if path then seen[path] = true end
  local m, why = expand(spec, 1, seen, opts and opts.game)
  if not m then return nil, label .. ": " .. why end
  local cal, msg = compile(m)
  if not cal then return nil, label .. ": " .. msg end
  return setmetatable(cal, Cal)
end

function Calendar.check(spec, label, opts)
  local ok, cal, why = pcall(build, spec, label or "calendar", opts)
  if not ok then return nil, tostring(cal) end
  return cal, why
end

-- load() is the one place a bad calendar file is logged and counted (one line per text, with the
-- file name); `check` is the silent validator.
local function failed(name, msg)
  note("calendar '" .. tostring(name) .. "' not loaded: " .. msg)
  count("time_config_errors", "calendar")
  return nil, msg
end

function Calendar.load(name)
  local t, path, game = load_named(name)
  if not t then return failed(name, "calendar: " .. path) end
  local ok, cal, why = pcall(build, t, "calendar '" .. name .. "'", { game = game }, path)
  if not ok then return failed(name, tostring(cal)) end
  if not cal then return failed(name, why) end
  return cal, why
end

return Calendar
