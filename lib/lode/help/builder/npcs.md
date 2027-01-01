# Building NPCs

An NPC file returns one `npc { ... }` call:

```lua
-- game/domains/town/guard.lua
return npc {
  name  = "town guard",
  ids   = { "guard", "town guard" },
  desc  = "A bored guard, leaning on a spear.",
  level = 3,
  talk  = { "Move along.", "Mind the fountain." },
  on_greet = function(self, who)
    who:tell("The guard nods at you.\n")
  end,
}
```

- `talk` lines are said when a player arrives.
- `on_greet(self, who)` is optional code.
- NPCs are not saved. They are made again from the file at each reset.
- Put the file in a room's `spawn` list to place it.
- `species` gives an NPC a body and tags (`help species`).
- Ambient chatter and `on_tick` are not built yet. `on_tick` is accepted, but
  nothing calls it, so the file gets a warning when it loads.
