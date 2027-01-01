# Lib layout: Lode and your game

`lib/` has two halves. **`lib/lode/`** is shipped and is replaced as a whole when you upgrade.
**`lib/game/`** is yours and an upgrade never touches it. The decision is in
`doc/adr/0011-lode-and-game-split.md`.

```
lib/
  lode/                shipped. Never edit.
    master.lua         the base master: the driver contract, login, commands
    version.lua        the Lode version
    std/               inheritables: object, room, item, npc, living, player, traits, persistent,
                       and the builder layer (prelude, schema, void)
    daemons/           services: accounts, login, settings, bugs, mail, llm, world, time
    cmds/              command.lua (ancestor), cmd.lua (finds them), one file per command
                       in players/, moderators/ ... , and prompt.lua
    util/              text, json, config, texts, help
    help/              help topics: player/ and builder/ (markdown)
    screens/           welcome and goodbye screens (text files)
    defaults/          shipped settings: accounts, box, bugs, calendar, clocks, mail, world
    examples/start/    a demo area (the default start room, until you set your own)
  game/                yours.
    master.lua         inherits lode/master
    config/            overrides for lode/defaults (same file name)
    std/               your classes, which inherit lode/std/...
    cmds/              your commands, in <role>s/ folders (commands.md)
    help/, screens/    your help topics (markdown) and screens (text); they replace Lode's by name
    domains/           your areas, one directory each (optional area.lua in each, see areas.md)
    calendars/         your calendars (calendar.md)
  stubs/               editor stubs for the efuns
```

Start the driver with `-master game/master` (the default) and `-lib-dir lib`.

## How a game extends Lode

| You want to | Do this |
|---|---|
| Change a setting | Create `game/config/<name>.lua` returning only the keys you change. It is laid over `lode/defaults/<name>.lua`, key by key, so a key you set replaces the whole shipped value (give the full list, not a patch). A file that is there but broken stops the boot (`clocks` and `calendar` are the exception: they log and use the shipped file). After an edit run `update("game/config/<name>")` or restart. |
| Set where players start | `game/config/world.lua`: `return { start = "game/domains/town/square" }`. |
| Add a slash command | In `Game:create()` on your master: `self:command("/shout", function(master, player, args) ... end)`. |
| Add a command | A file `game/cmds/players/wave.lua` that inherits `lode/cmds/command` (`commands.md`). The folder sets the role. |
| Add a quick verb | `load_object("lode/cmds/cmd").add("wave", function(player, rest) ... end)`. |
| Change help or a screen | Put `game/help/player/<topic>.md` or `game/screens/welcome.txt` in place. It wins over the Lode file of the same name (`texts.md`). |
| Add a room, item or NPC | A file under `game/domains/<area>/` in the `room { ... }` style (`objects.md`). |
| Say what an area is (its world, owner, clock) | `game/domains/<area>/area.lua` (`areas.md`). |
| Change the calendar, add a world's clock | `game/calendars/<name>.lua`, `game/config/clocks.lua`, `game/config/calendar.lua` (`calendar.md`). |
| Change behaviour of a class | A file in `game/std/` that inherits the Lode class (`inherit("lode/std/room")`) and overrides what it needs. Call the parent for the rest. |
| Hook the master | Define the method on `Game` and call `Base.method(self, ...)` when you still want the shipped one. |

### Big settings: merge by id

Some settings are a table of entries keyed by id, such as a list of measures
or gods. A daemon that reads one asks `Config.get(name, { by_id = { "key" } })`
(`lode/util/config.lua`). Then your file changes one entry and leaves the
rest as shipped:

```lua
-- game/config/<name>.lua
return { things = {
  axe = { weight = 6 },     -- changes one field of the shipped "axe"
  saw = false,              -- removes the shipped "saw"
  awl = { weight = 1 },     -- adds a new entry
} }
```

- An id only in your file is added.
- An id in both is merged one level down: each field you give replaces the
  shipped field, and the other fields stay. A table inside an entry replaces
  the shipped table as a whole.
- An id set to `false` removes the shipped entry.
- Every other key in the file keeps the rule above: your value replaces the
  shipped one.
- A key named in `by_id` that is not a table is an error that names the key.

`Config.merge_by_id(base, over)` does the same for any two tables. It does
not change its arguments. `Config.get` with no second argument is unchanged.

A *code* file under `game/` never replaces a file under `lode/` (help and
screens are text and do replace by name, see `texts.md`), and you cannot add a
verb or slash command with the name of a shipped one. That is deliberate: it
keeps an upgrade from changing what your game does without anyone noticing.

## What you must not do

- Do not edit anything under `lib/lode/`. The next upgrade would overwrite it.
- Do not clone or save the protected programs yourself (`lode/std/player`, `lode/daemons/...`) or
  use the key families Lode owns (`player/`, `account/`, `identity/`, `name/`, `audit/`, `bug/`,
  `world/`, `state/` and `time/`). The master refuses it. Use your own key prefix, such as `game/`.

## Upgrading

1. Replace `lib/lode/` with the new release. Do not touch `lib/game/`.
2. Read the release notes for anything under "breaking".
3. Start the server. If `game/master.lua` sets `requires_lode`, the boot fails with a message
   when the new Lode is older than you need, or has a different major number.

`requires_lode = "0.1"` means: major number 0, and minor 1 or more. While Lode is below 1.0 a
minor release may change a public function, so read the notes.

## Not done yet

- A list of which `lode` functions are public and which are internal.
- A migration runner for changes to the data Lode saves.
