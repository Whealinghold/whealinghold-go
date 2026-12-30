# Exits and paths

An exit is a path, never an object:

```lua
exits = {
  north = "gate",
  down  = { to = "cellar" },
  out   = "/game/domains/start/road",
}
```

- A plain name is a room file next to this one: `gate` means
  `game/domains/town/gate.lua`.
- A leading `/` starts at the lib root.
- `{ to = "cellar" }` is the long form of the same thing.
- The target loads when someone uses the exit. A typo gives the player "You
  can't go there." and gives you a line in the log with the file and the exit.

The directions are north, south, east, west, up, down, northeast, northwest,
southeast, southwest, in and out.

A room does not hold other rooms. It holds paths.
