-- /time, /time set|pause|resume (doc/lib/calendar.md, "Staff commands"). Showing the clocks needs
-- build, changing one needs time.set. Both are checked here, and the Time daemon checks its own
-- state and logs each accepted change with the name. The file is in players/ because a game with
-- its own role names has no wizards/ folder; the permission is the guard. The player verb `time`
-- is a different command: this one is typed with a slash (the file name is only a spare verb).
local Command = inherit("lode/cmds/command")
local Suggest = load_object("lode/util/suggest")
local Time = setmetatable({}, { __index = Command })
Time.slash = true
Time.needs_room = false
Time.aliases = { "/time" }

local USAGE = "Usage: /time, /time set <clock> <year>-<month>-<day> [<hh>:<mm>[:<ss>]], "
  .. "/time pause <clock>, /time resume <clock>\n"

local function say(who, s) who:show(s .. "\n") end

local function overview(who, time)
  local st = time:status()
  local head = "Clocks: " .. st.state .. (st.unsaved and ", unsaved" or "")
  if st.hold then head = head .. " (writes held: " .. escape(tostring(st.hold)) .. ")" end
  local out = { head, "Events: " .. (st.events and "on" or "off") .. ", " .. st.subscribers .. " subscribers" }
  for _, c in ipairs(st.clocks) do
    local f = time:fields(c.name)
    local now = f and (f.year .. "-" .. f.month_name .. "-" .. f.day .. string.format(" %02d:%02d:%02d", f.hour, f.minute, f.second))
      or "(cannot tell)"
    out[#out + 1] = string.format("  %s: calendar %s, rate %s, %s, ceiling %s, now %s", escape(c.name),
      escape(tostring(c.calendar)), tostring(c.rate), c.paused and "paused" or "running",
      escape(tostring(c.accuracy_max or "none")), escape(now))
  end
  if st.last_error then out[#out + 1] = "Last config error: " .. escape(tostring(st.last_error):sub(1, 200)) end
  say(who, table.concat(out, "\n"))
end

-- "<year>-<month>-<day>[ <hh>:<mm>[:<ss>]]" to the fields of a calendar, or nil and a message.
local function parse(cal, text)
  local y, m, d, tm = text:match("^(%d+)-([^-%s]+)-(%d+)%s*(.-)$")
  if not y or #y > 16 or #d > 16 then return nil, "Give the date as <year>-<month>-<day>, then an optional <hh>:<mm>[:<ss>]." end
  local f = { year = tonumber(y), day = tonumber(d) }
  local names = {}
  for i, mo in ipairs(cal.months) do names[mo.name:lower():gsub(" ", "_")] = i end
  f.month = m:match("^%d+$") and #m <= 16 and tonumber(m) or names[m:lower()]
  if not f.month then return nil, "There is no month '" .. escape(m:sub(1, 40)) .. "'." .. Suggest.hint(m:lower(), names) end
  if tm ~= "" then
    local h, mi, s = tm:match("^(%d+):(%d+):(%d+)$")
    if not h then h, mi = tm:match("^(%d+):(%d+)$") end
    if not h or #h > 9 or #mi > 9 or (s and #s > 9) then return nil, "Give the time as <hh>:<mm> or <hh>:<mm>:<ss>." end
    f.hour, f.minute, f.second = tonumber(h), tonumber(mi), s and tonumber(s)
  end
  local secs, why = cal:seconds(f)
  if not secs then return nil, "That date is not valid on this calendar: " .. escape(tostring(why)) end
  return secs
end

function Time:run(who, rest, ctx)
  local time = ctx.master.time
  if not time then return say(who, "The clocks are not running.") end
  local accounts = ctx.master.accounts
  local function may(perm) return accounts and accounts:can(accounts:cfg(), who.role, perm) end
  local sub, args = rest:match("^(%S*)%s*(.-)$")
  sub = sub:lower()
  if not may("build") then return say(who, "You may not do that.") end
  if sub == "" then return overview(who, time) end
  if sub ~= "set" and sub ~= "pause" and sub ~= "resume" then return who:show(USAGE) end
  if not may("time.set") then
    pcall(metric_count, "time_changes", 1, "denied")
    log("time: " .. who:name() .. " refused /time " .. sub .. ": no time.set")
    return say(who, "You may not do that.")
  end
  local name, text = args:match("^(%S+)%s*(.-)$")
  if not name then return who:show(USAGE) end
  local ok, why
  if sub == "set" then
    local c = time:clock(name)
    if text == "" then return who:show(USAGE) end
    if c then
      local secs, bad = parse(c.cal, text)
      if not secs then
        pcall(metric_count, "time_changes", 1, "refused")
        return say(who, bad)
      end
      ok, why = time:set(name, secs, who:name(), text)
    else
      ok, why = time:set(name, 0, who:name()) -- the daemon refuses an unknown clock, with a hint
    end
  else
    ok, why = time[sub](time, name, who:name())
  end
  if not ok then return say(who, why) end
  say(who, "Done: " .. sub .. " " .. escape(name:sub(1, 40)) .. ".")
end

return Time
