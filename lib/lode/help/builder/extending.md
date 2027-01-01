# Extending the game

Your files live in `game/`. Never edit `lode/`: an upgrade replaces it.

- **Change a setting:** create `game/config/<name>.lua` that returns only the
  keys you change. A key you set replaces the whole shipped value. A setting
  that is a table of entries by id may be changed one entry at a time, if
  its doc says so (`doc/lib/layout.md`, "Big settings").
- **Set where players start:** `game/config/world.lua` with
  `return { start = "game/domains/town/square" }`.
- **Add a slash command:** in `create()` on your master, call
  `self:command("/shout", function(master, player, args) end)`.
- **Add a command:** a file in `game/cmds/players/` (or another role's
  folder). `help commands`.
- **Add a quick verb:** `load_object("lode/cmds/cmd").add("wave", fn)`.
- **Change a class:** put a file in `game/std/` that inherits the Lode class,
  and override what you need.

You cannot add a verb or a slash command with the name of a shipped one.

See `doc/lib/layout.md`.
