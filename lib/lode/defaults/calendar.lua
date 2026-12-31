-- SHIPPED calendar defaults. Do not edit: an upgrade replaces this file. Put your changes in
-- game/config/calendar.lua. Every key is optional. After an edit run update("game/config/calendar")
-- (or restart). A game key replaces the whole value, so give the whole `levels` list, not a patch.
-- Formats: {name} inserts a field, {name:0N} pads a number with zeros, {{ and }} are braces.
-- See doc/lib/calendar.md.
return {
  -- From most to least exact. A missing or "" format means nothing to show at that level.
  levels = {
    { name = "exact",
      time = "It is {hour:02}:{minute:02}:{second:02}.",
      date = "It is {weekday_name}, {day} {month_name} {year}." },
    { name = "minute",
      time = "It is {hour:02}:{minute:02}.",
      date = "It is {weekday_name}, {day} {month_name} {year}." },
    { name = "hour",
      time = "It is past {hour:02}:00.",
      date = "It is {month_name} {year}." },
    { name = "daypart",
      time = "It is {daypart}.",
      date = "It is {season}, year {year}." },
    { name = "season", time = "", date = "It is {season}." },
    { name = "none", time = "", date = "" },
  },
  events = true, -- false turns boundary events off
  text = {
    off = "You do not keep track of the time.",
    no_time = "You cannot tell the time.",
    no_date = "You cannot tell the date.",
  },
}
