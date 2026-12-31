-- time and date: what the player's clock shows (doc/lib/calendar.md, "Player preferences and
-- verbs"). Only alone: "time flies" is chat. date.lua inherits this file and sets `which`.
local Command = inherit("lode/cmds/command")
local Time = setmetatable({}, { __index = Command })
Time.which = "time"

function Time:accepts(_, rest) return rest == "" end

function Time:run(who)
  local Timefmt, Prefs = load_object("lode/util/timefmt"), load_object("lode/util/prefs")
  local which = self.which
  local text = Timefmt.text()
  local function say(s, label)
    pcall(metric_count, "time_queries", 1, label)
    who:show(s .. "\n")
  end
  local mode = Prefs.get(who, "time")
  if mode == "off" then return say(escape(text.off), "off") end
  local view = find_object("lode/daemons/clocks")
  local clock = mode == "home" and view and view:default_name() or who:clock()
  local levels = Timefmt.levels()
  local level = Timefmt.effective(levels, Prefs.get(who, "accuracy"), view and view:accuracy_max(clock))
  local fmt = level[which]
  local want = fmt and fmt ~= ""
  local f = want and view and view:fields(clock, Timefmt.needs_extra(fmt))
  -- A level with nothing to say is "empty"; a clock that cannot answer is an "error" (a stale name).
  if want and not f then return say(escape(text["no_" .. which]), "error") end
  local line = f and Timefmt.render(fmt, f, f.extra) or ""
  if line == "" then return say(escape(text["no_" .. which]), "empty") end
  say(line, which)
end

return Time
