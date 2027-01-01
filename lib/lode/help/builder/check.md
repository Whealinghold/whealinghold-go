# Check your game

`just check-game` loads every room, item, NPC and area in `game/domains/`,
every species, setting and command of your game, and lists each problem. It
changes nothing. It exits with 1 when it finds a problem.

```
game/domains/town/gate.lua: room.exit: unknown field (did you mean 'exits'?)
1 problem found in 9 files (game/domains).
```

It finds:

- a file that does not load, with the line number when Lua has one;
- an exit or a `spawn` that points at a file that is not there;
- a warning for a field the lib accepts and never uses (`on_tick` on an NPC);
- a setting file with no shipped setting of that name, or a key that looks
  misspelt;
- a start room with no file;
- a command with no `run`, or with a verb that Lode or another command of
  yours already has.

While `game/domains/` is empty, it checks the example game.

Another system can add its own checks with `Lint.register`. See
`doc/lib/lint.md`.
