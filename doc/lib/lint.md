# The game check: `just check-game`

Status: built. Help for builders: `help check`.

One command checks your whole game and lists every problem it finds. It
changes nothing. Run it after you edit files, and before you start the
server.

```
$ just check-game
game/domains/town/gate.lua: room.exit: unknown field (did you mean 'exits'?)
game/config/accounts.lua: 'max_charcters' is not a setting here (did you mean 'max_characters'?).
2 problems found in 9 files (game/domains).
```

The exit code is 1 when there is a problem, and 0 when there is none. Each
problem is one short sentence that starts with a file name.

## What it checks

It loads each file the way the server would, so an error the server would
log is a problem here.

| Where | What it looks for |
|---|---|
| `game/domains/` (or `lode/examples/` while `game/domains/` is empty) | Every room, item, NPC and area file loads. An exit or a `spawn` that points at a file that is not there. A warning for a field the lib accepts and never uses (`on_tick` on an NPC). |
| `game/species/` | Every species file loads. |
| `game/config/` | The file loads and returns a table. Lode has settings of that name. A key that looks like a misspelt shipped key. |
| `game/config/world.lua` | The start room has a file. |
| `game/cmds/<role>s/` | Every command loads and is a command. It has a `run`. Its verb and aliases are not taken by a Lode command or by another of yours. |
| Registered linters | Whatever other systems add (below). |

A file that fails to load gives one problem with its line number when Lua
has one. The check goes on with the next file.

## Other systems add their own checks

A system registers a linter once, for example in its `create()`:

```lua
local Lint = load_object("lode/util/lint")
Lint.register("reputation", function(add, ctx)
  add("game/config/reputation.lua", "the measure 'heat' has no bands.")
end)
```

- `add(file, sentence)` records one problem. Write the sentence as you would
  say it to a builder: short, with the name of the thing that is wrong.
- `ctx.root` is the folder of areas that is being checked.
- A name is a lower case word. Registering a name again replaces the linter,
  so a reload does not run it twice.
- A linter that raises an error is reported as `check <name>: the check
  stopped: ...`. It does not stop the other checks.
- `Lint.names()` lists the registered names.

ADR 0018 and 0019 plan `Rep.lint` and `Faith.lint` on this registry.

## How it runs

`just check-game` starts the driver in operator mode (`wheal operator check`,
see `contracts/applies.md`): no listener, no players. It uses a throwaway
database, so it never touches your saved game. The answer goes to standard
output. Set `LIB_DIR` to check another lib folder.

The functions are in `lode/util/lint.lua`: `Lint.run()` returns
`{ problems = { { file, text } ... }, checked = n, root = folder }`, and
`Lint.format(result)` makes the text above. The `list_dirs` efun
(`contracts/efuns.md`) lets it find every area.

## Not built

- Checks that need the running world, such as an NPC nobody can reach.
- A staff command that runs the check inside a live game.
