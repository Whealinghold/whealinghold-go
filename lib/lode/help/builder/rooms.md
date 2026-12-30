# Building rooms

A room is a file that returns one `room { ... }` call:

```lua
-- game/domains/town/square.lua
return room {
  name  = "Town Square",
  desc  = "A cobbled square. A {{cyan}fountain{{/} bubbles in the middle.",
  exits = { north = "gate", east = "inn" },
  spawn = { { "game/domains/town/guard", max = 1 } },
  reset = 300,
  on_enter = function(self, who, from)
    who:tell("The fountain splashes.\n")
  end,
}
```

- `name` and `desc` are what `look` shows. `desc` may use colour markup.
- `exits` is explained in `help exits`.
- `spawn` lists the items and NPCs the room makes. `max` is how many may
  exist. They are put back after each reset. Spawn paths start at the lib
  root.
- `reset` is the number of seconds between resets (optional).
- `on_enter(self, who, from)` is optional code. Code goes only in the `on_*`
  fields.

Do not store things in the room's own fields at load time. The file is the
definition. After you edit it, run `update` on it and the change shows at once.

Floor items are saved. The room, its exits and its NPCs are rebuilt from the
file.
