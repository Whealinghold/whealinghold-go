# Errors and reloading

Errors name the file and the field:

```
game/domains/town/square.lua: room.exits.north: expected a room path ...
game/domains/town/square.lua: room: unknown field 'exit' (did you mean ...)
```

- Code goes only in the `on_*` hook fields. A function in `desc` or `exits`
  is an error.
- An error inside a hook is written to the log with the file and line. Players
  never see it.
- `update` reloads a file. If you break a file that is already loaded, `update`
  keeps the old version and shows the error.
- A new room that fails to load is reported once and tried again after 30
  seconds.
