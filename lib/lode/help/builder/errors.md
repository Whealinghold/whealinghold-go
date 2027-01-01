# Errors and reloading

Errors name the file and the field:

```
game/domains/town/square.lua: room.exits.north: expected a room path ...
game/domains/town/square.lua: room: unknown field 'exit' (did you mean ...)
```

- A misspelt constructor gets a hint too: `romm {` says
  `(did you mean 'room'?)`.
- A field or hook that the lib accepts but never uses gives a warning when the
  file loads, for example "npc.on_tick: nothing calls this hook yet, so it
  never runs." It is written to the log once for each load, and
  `just check-game` lists it.
- Code goes only in the `on_*` hook fields. A function in `desc` or `exits`
  is an error.
- An error inside a hook is written to the log with the file and line. Players
  never see it.
- `update` reloads a file. If you break a file that is already loaded, `update`
  keeps the old version and shows the error.
- A new room that fails to load is reported once and tried again after 30
  seconds.
