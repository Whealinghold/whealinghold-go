-- SHIPPED player-preference defaults. Do not edit: an upgrade replaces this file. Put your
-- changes in game/config/prefs.lua. Every key is optional; a player's own choice (/pref) wins
-- over these. After an edit run update("game/config/prefs") (or restart). See doc/lib/prefs.md.
return {
  brief = false,          -- travel shows only the room title and exits
  prompt = true,          -- send a prompt line after each command
  time = "local",         -- time and date read: local, home or off (doc/lib/calendar.md)
  prompt_format = ">",    -- up to 40 printable ASCII characters; {name}, {room}, {role} fill in
}
