# Rooms, items and NPCs: a builder's guide

Status: the contract is `contracts/object-model.md`. Built: rooms, exits, items, simple NPCs,
saving and rebuild of floors and belongings, the prelude with readable errors, and the commands
`look`, `go`, `get`, `drop` and `i`. Your areas go in `lib/game/domains/<area>/` (see `layout.md`). An area may have an `area.lua` that says what it is (see
`areas.md`). The example area is `lib/lode/examples/start/`. Not built yet: the
`reset_room` admin command, a
`state size` cap of 4 KiB (the 1 MiB save limit still applies), and ambient NPC chatter (`talk`
lines are said when a player arrives; `on_tick` is accepted but nothing calls it yet, so a file
that sets it gets a warning when it loads).
Spawn paths (`spawn = {{ "path", max = n }}`) start at the lib root; exit paths are relative to the file.

You describe things. A file returns one call that says what kind of thing it is. You do not
set up classes, call `setmetatable`, or `load_object` the standard classes.

## A room

```lua
-- game/domains/town/square.lua
return room {
  name  = "Town Square",
  desc  = "A cobbled square. A {cyan}fountain{/} bubbles in the middle.",
  exits = {
    north = "gate",              -- game/domains/town/gate.lua, next to this file
    east  = "inn",
    down  = { to = "cellar" },
    out   = "/game/domains/start/road", -- a leading / starts at the lib root
  },
  spawn = {
    { "game/domains/town/guard", max = 1 },   -- one guard, put back after a reset
  },
  reset = 300,                          -- seconds between resets (optional)
  on_enter = function(self, who, from)  -- optional code
    who:tell("The fountain splashes.\n")
  end,
}
```

- Exits are paths, never objects. The target loads when someone uses the exit. A typo gives the
  player "You can't go there." and gives you a line in the log with the file and the exit.
- Floor items are saved. The room, its exits and its NPCs are rebuilt from this file.
- Do not store things in the room's own fields at load time. The file holds the definition.
  Editing it and running `update` shows the change at once.

## How a room is shown

`Room:describe(viewer, opts)` is the one function that turns a room into text, and
`player:see_room(full)` shows it to a player. `look` and login always show the full room: the
title, the description, the exits and what lies here. Reader mode gets the same facts as
sentences ("You are in Old Lane.", "Exits: north and south."). It never adds blank lines.

Brief mode is a per-character setting, off by default: `/brief on`, `/brief off`, and `/brief`
for the status. It is saved in the `player/<name>` record, so it survives logout and does not
depend on reader mode. When it is on, a successful move shows only the room title and the exits line (no
description or occupants). The player types `look` for the full room. A failed move shows
only the reason. Login shows the full room. Call `who:see_room()` after a teleport, and it
respects the setting. A reader who has never chosen is told about `/brief` once, at the first login (saved as `tipped`).

## An item

```lua
-- game/domains/town/items/brass_key.lua
return item {
  name    = "brass key",
  ids     = { "key", "brass key" },
  desc    = "A small brass key, worn smooth.",
  weight  = 1,
  persist = true,      -- keeps its place on the floor or in a pack across a reboot
}
```

An item without `persist = true` is gone when the player who carries it logs out, or when the
server restarts with it on the floor. Items that a room spawns are never saved. They come back
at the next reset.

An item with changing state says how to save it:

```lua
return item {
  name = "lantern", ids = { "lantern", "lamp" }, desc = "A brass lantern.",
  persist = true,
  save_state = function(self) return { oil = self.oil } end,
  load_state = function(self, s) self.oil = s.oil end,
}
```

Only plain data (numbers, strings, booleans, tables of them) fits in the saved state. Never an
object. The driver refuses it and the error names the field.

## An NPC

```lua
-- game/domains/town/guard.lua
return npc {
  name  = "town guard",
  ids   = { "guard", "town guard" },
  desc  = "A bored guard, leaning on a spear.",
  level = 3,
  talk  = { "Move along.", "Mind the fountain." },
  on_greet = function(self, who) who:tell("The guard nods at you.\n") end,
}
```

NPCs are not saved. They are made again from the file at each reset.

An NPC takes a body with `species = "centaur"` (a name) or an inline table
such as `species = { base = "humanoid", add = { "wing*2" } }`. See
`species.md`. An item that can be worn has `covers = { "head" }` and may carry
your own data in `game = { ... }`. See `slots.md`. Both are built.

## What goes wrong, and what you see

Errors name the file and the field:

```
game/domains/town/square.lua: room.exits.north: expected a room path or { to = ... }, got number
game/domains/town/square.lua: room: unknown field 'exit' (did you mean 'exits'?)
game/domains/town/square.lua: room.on_entr: unknown field (did you mean 'on_enter'?)
game/domains/town/square.lua:1: attempt to call a non-function object (did you mean 'room'?)
game/domains/town/guard.lua: warning: npc.on_tick: nothing calls this hook yet, so it never runs.
```

- The last two lines are a misspelt constructor (`romm {`) and a warning. A
  warning is not an error: the file loads. It says a field or hook is accepted
  but nothing in the lib uses it (the list is `unused` in `lode/std/schema.lua`).
  `just check-game` collects them.
- Code goes only in the `on_*` hook fields. A function in `desc` or `exits` is an error.
- An error inside a hook is logged as `game/domains/town/square.lua:7: ... (in on_enter of
  game/domains/town/square)`. Players never see it.
- If you break a file that is already loaded, `update` keeps the old version and shows the
  error. A new room that fails to load is reported once and retried after 30 seconds.

## Rules to know

- Room file names use `a-z`, `0-9`, `_`, `-` and `/`, at most 110 bytes. Other names still
  work but the room's floor will not be saved.
- A destructed object cannot be used again. If your hook keeps a reference to an object across
  calls, check it with `objectp(x)` first.
- A room does not hold other rooms. It holds paths.
- To make a room start from scratch after a big edit, ask an admin to `reset_room` it. Players
  inside are moved out first.
- Timers: use `call_out(self, "method", seconds)`. They stop by themselves when the object is
  destroyed.
- Your file's globals are your own: `_G.x = 1` changes only your file, and `string`, `table` and
  `math` are your copies. You cannot cancel timers that lib code set (`remove_call_out` only
  cancels calls your own file scheduled).
- A player's save name cannot be changed from a hook; fields such as `who.char_name` are not
  used for it.
- Chat that starts with a command word (`i think so`, `get lost`) is a command. A line that
  starts with `'` is always chat: `'get lost` says "get lost".
- Logging out destroys what a player carries, bags and their contents too, after saving
  the items that persist. When a room is destructed its saved floor is written and then removed;
  the next load rebuilds it.
- You cannot save to the database, list keys, or clone the standard player, accounts, login or
  bug objects. The standard lib does saving for you.

## For lib authors

The standard classes and what they provide are listed under LIB decisions in
`contracts/object-model.md`. Write a new kind of thing by adding a constructor to
`lode/std/prelude.lua` and a schema to `lode/std/schema.lua`, not by asking builders to do class setup.
