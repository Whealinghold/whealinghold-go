-- SHIPPED clock defaults. Do not edit: an upgrade replaces this file. Put your changes in
-- game/config/clocks.lua. Every key is optional, and a key you set replaces the whole value, so
-- give the whole `clocks` list. After an edit run update("game/config/clocks") and then
-- Time:reload() (or restart). A clock may set: calendar (default "standard"), rate (game seconds
-- per real second, 0.001 to 10000, default 1), origin (game second at unix time 0 for a clock
-- with no saved anchor, default 0), offset (seconds added to the game time, default 0) and
-- accuracy_max (a level name from game/config/calendar.lua, default the most exact level).
-- A clock named "main" always exists. See doc/lib/calendar.md.
return {
  default = "main",                       -- the clock used where no area or world names another
  clocks = { main = { calendar = "standard" } },
  worlds = {},                            -- world name -> clock name
}
