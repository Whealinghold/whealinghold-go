# Areas

Status: built. Decision: `adr/0014-areas.md`.
Builder help: `lib/lode/help/builder/areas.md`. First user: the calendar
(`calendar.md`).

An area is the group of rooms in one directory under `game/domains/`. One
optional file, `area.lua`, says what the area is. It plays the part of the
LPC area header with `query_world()` and `query_coder()`.

## The file

```lua
-- game/domains/town/area.lua
return area {
  name  = "Town of Ash",    -- shown to staff, and to players where wanted
  world = "outer_world",    -- opaque: the world, plane or region
  owner = "marlow",         -- opaque: who looks after the area
  clock = nil,              -- optional: this area keeps its own clock
  game  = { danger = 2 },   -- opaque plain data for the game lib
}
```

| Field | Rule |
|---|---|
| `name` | Text, 1 to 40 bytes, no control characters. Default: the directory name. |
| `world` | `^[a-z][a-z0-9_]{0,31}$`. Default: none (`nil`). |
| `owner` | `^[a-z][a-z0-9_]{0,31}$`. Default: none. A label only. |
| `clock` | A clock name, same pattern as `world`. Checked against the clock registry (`calendar.md`). Default: none. |
| `game` | Plain data: strings, numbers, booleans and tables of them. Depth at most 4, at most 64 entries. Never objects or functions. Default: `{}`. |

An unknown field is an error with a did-you-mean hint
(`area: unknown field 'wrld' (did you mean 'world'?)`), as for `room { }`.
`std` stores `world` and `owner` and never reads them. They are genre-neutral
strings, and the game gives them meaning. `owner` gives no rights. Who may
build where stays with the role system.

## Finding the area of a room

- The area of a room is the first directory after `game/domains/` in the
  room's path. `game/domains/town/items/key` is in area `town`.
- A room outside `game/domains/` (for example `lode/examples/start/`), or a
  file directly in `game/domains/`, is in the default area. Its `name()` is
  `""` and its `world()` is `nil`.
- The directory name must match `^[a-z][a-z0-9_]{0,31}$`. A directory with
  any other name is an area with defaults, and no file is read from it. If
  such a directory holds an `area.lua`, that is logged once and counted
  (`time_config_errors{area}`), so the mistake is not silent.
- The file `game/domains/<dir>/area.lua` is loaded the first time any room of
  `<dir>` asks and is then cached for the directory.
- **A directory with no `area.lua` is still an area.** It has the defaults
  above: `name` is the directory name, no `world`, no `owner`, no `clock`.
- **A broken file** (a syntax error, a raise or a bad field) is logged once,
  naming the file, and the area gets the defaults. A room never fails because
  of its area file. The log remembers up to 64 different texts and then goes
  quiet, so a bad name on a busy path cannot flood it.
- An `update("game/domains/<dir>/area")` makes the next lookup read the file
  again. Rooms do not keep the area, so every room sees the new one. The
  log-once memory is by text and is not cleared: the same error after a fix
  is not logged a second time.
- The file is builder code under the normal load rules. The master gives it
  no special rights.

## The API

| Call | Returns |
|---|---|
| `Room:area()` | The area object of the room (never `nil`). |
| `Living:area()` | The area of its environment, or the default area `""` in the void. |
| `Area:name()` | The name. |
| `Area:world()` | The world string, or `nil`. |
| `Area:owner()` | The owner string, or `nil`. |
| `Area:clock()` | The clock name the area declares, or `nil`. It is not the resolved clock. See `calendar.md`, "Which clock a room uses". |
| `Area:game()` | A deep copy of `game`. Changing it changes nothing. |

The constructor keeps the checked fields under `_name`, `_world`, `_owner`,
`_clock` and `_game`, because the method names are also the field names. Read
them with the methods. `Room:clock()` and `Living:clock()` return a clock name
by the order in `calendar.md`. A `clock` field on `room { }` is stored as
`_clock` for the same reason. A clock name that is not in the registry when
the file loads is an error with a did-you-mean hint (the Time daemon must have
started, which it has before any room loads). Metrics: `time_area_loads`,
`time_fallbacks` and `time_config_errors{area}` (`calendar.md`).

A game that wants real functions subclasses the area from `game/std/` and
inherits `lode/std/area`, as for other classes (`traits.md`).

## Not here

Weather, room naming and build rights derived from the area. Each is a
separate decision. The file is the extension point.

See `help areas` and `doc/adr/0014-areas.md`.
