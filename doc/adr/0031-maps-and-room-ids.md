# ADR 0031: Maps, room ids and the web client

Status: proposed. Nothing is built. Owner: Andy.

Amended by ADR 0032 (`Map.route`, which closes the "text route helper" item
under "Not decided"). The amendment is marked below.

Revised after the owner's review: the direction table is config, the map
rules I1 to I5 are checked when a room loads, and rooms with no file get
ids and cells from a virtual room server (ADR 0056).

## Context

We want a map in two kinds of client: Mudlet (its mapper), and a web client
we write. Both need the same facts: which rooms a player knows, where each
sits, and how they join. Three things in Lode get in the way today:

- **Exit names are free text.** A room may name an exit `library`. A map
  cannot place a room from a word. It can place one from a direction.
- **A room has no stable id.** An exit holds a file path, and a path changes
  when an author moves a file. A saved map (on the server or in Mudlet) would
  then lose the room.
- **Nothing tracks what a player has seen.** Fog of war needs a saved list,
  per character.

Facts we checked:

- `Room:describe` in `lib/lode/std/room.lua` lists every key of `self.exits`
  as an exit. Any string is accepted. `doc/lib/objects.md` uses `north`,
  `down` and `out`. The `exits` type in `lode/std/prelude.lua` keeps only
  direction to path, and ADR 0029 changes it to accept `{ to, needs, deny }`.
- Rooms load lazily: "the target loads when someone uses the exit"
  (`doc/lib/objects.md`). An area is a directory, with an optional
  `area.lua` (ADR 0014, `doc/lib/areas.md`).
- `doc/contracts/gmcp.md` already lists `Room.Info` with `num`, `name`,
  `area`, `exits` and optional `x`, `y`, `z`. Only the `/map` demo in
  `lode/master.lua` sends it. The contract asks the lib to keep a message
  under 4096 bytes. The driver does **not** enforce that on send (the 4096
  cut is for client messages only), so the daemon must enforce it. A value
  that cannot be encoded raises an error in `gmcp()`. A Lua table cannot hold
  a `nil`, so JSON `null` cannot appear inside an object we build.
- A connection's `out` channel holds 64 messages. When `Send` finds it full,
  `game.GMCP` drops the client (`driver/internal/loop/loop.go`), and the lib
  cannot see how full the channel is. A burst of map messages can therefore
  disconnect a player.
- **Nothing of ADRs 0020, 0027 and 0029 is built.** `lib/` has no event
  pipeline, no `chardoc`, no `Characters` registry and no `living_move`. The
  ADR list marks them proposed. Only `lode/util/hooks.lua` (`ask`, `notify`)
  exists. Part 4 depends on them (see "Dependencies").
- **Little to migrate.** The only rooms in `lib/` are the two examples,
  `lode/examples/start/lane.lua` and `square.lua`. Both use `north` and
  `south`, and neither has an `id`. `lib/game/` holds only `master.lua`.
- A saved key is lower-case words joined by `/`, at most 128 bytes, and a
  value is at most 1 MiB (`doc/driver/persistence.md`). ADR 0027 gives one
  helper for per-character documents (`lode/util/chardoc.lua`) and one
  registry that deletes them with the character.
- Mudlet (from its manual, `wiki.mudlet.org/w/Manual:Mapper`): a room is
  drawn only with an integer id, an integer area id and integer `x, y, z`
  inside that area. The standard exits are `n ne e se s sw w nw up down in
  out`. "Special exits" are keyed by a command and have no place on the grid
  (`addSpecialExit(from, to, command)`). A string can stand for a big id:
  `setRoomIDbyHash(roomID, hash)` needs the room to exist first (`addRoom`),
  and `getRoomIDbyHash(hash)` gives -1 for no match. Exit stubs are
  `setExitStub(roomID, direction, enabled)` and the map draws stubs for `up`,
  `down`, `in` and `out` too. Its generic mapper guesses rooms from text. The
  manual names no GMCP package that it reads, and it has no JSON format a
  server can send, so a package script of ours must do the work. Read
  verbatim: `addSpecialExit`, `setRoomIDbyHash`, `setRoomCoordinates`, the
  direction table and the legend. Read only as a summary, so check them when
  the script is written: `setExitStub`, `setExit`, `getRoomIDbyHash`,
  `getRoomsByPosition`, `setRoomChar` and `addCustomLine` (a line drawn for
  one exit of a room, to a room id or to a list of points). Not documented:
  what Mudlet does when two rooms share one coordinate, and how it draws a
  standard exit whose target is in another area. The rules of part 3 never
  depend on either (see "Why the map cannot break").
- The roadmap lists WebSockets and a browser client as planned
  (`doc/roadmap.md`, "Structured API and web client"). Neither exists.

The driver does mechanism and security. The lib does policy and content. A map
is content: what a player knows and what a room offers are rules of play. So
mapping is a lib daemon on the game loop, not a goroutine and not a driver
feature. Only the WebSocket transport (part 5) touches the driver.

## Decision

### 1. Exits are directions, and named exits are links

**A closed set of directions, from config.** The keys of `exits` are
exactly the directions of the game's direction table. Lode's default table
is these twelve:

| Key in a room file | Mudlet code | Offset (x, y, z) |
|---|---|---|
| `north` | `n` | 0, +1, 0 |
| `northeast` | `ne` | +1, +1, 0 |
| `east` | `e` | +1, 0, 0 |
| `southeast` | `se` | +1, -1, 0 |
| `south` | `s` | 0, -1, 0 |
| `southwest` | `sw` | -1, -1, 0 |
| `west` | `w` | -1, 0, 0 |
| `northwest` | `nw` | -1, +1, 0 |
| `up` | `up` | 0, 0, +1 |
| `down` | `down` | 0, 0, -1 |
| `in` | `in` | none |
| `out` | `out` | none |

The codes are Mudlet's. The offsets are Mudlet's own (`n` is y plus one, `e`
is x plus one, `up` is z plus one). `in` and `out` are real exits that take
up no space.

**The table is config, merged by layer.** `lode/util/dirs.lua` reads it
through `Config.get("dirs", { by_id = { "dirs" } })`: Lode's default (the
twelve above), then each kit, then `game/config/dirs.lua` (ADR 0027). A
layer may add a direction, change one, or remove one with `false`. Each
entry is keyed by its word and has:

- `aliases`: short typed words, such as `n` or `u`;
- `offset`: `{ x, y, z }`, each part -1, 0 or 1 and not all 0, or `false`
  for a direction that takes up no space (as `in` and `out`);
- `opposite`: the key of the direction back;
- `mudlet`: optional, the Mudlet code, only for one of Mudlet's twelve.

    -- game/config/dirs.lua: a ship game
    return { dirs = {
      north = false, south = false, east = false, west = false,
      fore = { aliases = { "f" }, offset = { 0, 1, 0 },
               opposite = "aft" },
      aft  = { aliases = { "a" }, offset = { 0, -1, 0 },
               opposite = "fore" },
      -- port, starboard, dorsal, ventral ...
    } }

A kit may ship such a set (fore, aft, port, starboard, dorsal and ventral)
or six hex directions. These are **load errors** at boot and in
`check-game`, which name the layer and the entry:

- two directions with the same offset;
- an `opposite` that names no direction, or whose offset is not the
  negation of this one's (`false` pairs with `false`);
- a key that does not match `^[a-z][a-z0-9_]{0,31}$`, a key or alias that
  is also a command, or one alias used twice;
- more than 16 directions, so a `Room.Info` message stays small.

The exits line lists directions in the order of the merged table: Lode's
entries in the order above, then each layer's new entries in the order of
their file. Only `lode/util/dirs.lua` spells a direction: the parser, the
exits line, the layout, `Map.route` and the wire all read the table from
it, so no other file holds a direction word.

**Any other key in `exits` is a load error** with a did-you-mean hint and a
note to use `links`.

**Links.** A link is a named exit that has no place in space: a ferry, a
portal, a door spoken of by name.

    exits = {
      north = { to = "game/domains/town/gate", label = "library" },
      east  = "game/domains/town/inn",
    },
    links = {
      ferry = "game/domains/port/quay",
      portal = { to = "game/domains/sky/ledge", needs = "effect:flying" },
    },

- A link key matches `^[a-z][a-z0-9_]{0,31}$`. The player types it as a
  command, and `Living:go` tries links after directions and before the
  command lookup fails. A link key that equals a direction is a load error,
  and one that equals a command is a lint error.
- A link takes the same fields as an exit (`to`, `needs`, `deny`, ADR 0029,
  and `door`, ADR 0034). `self.links` maps a link key to its resolved path,
  as `self.exits` does for a direction. A link's rule and door go in the same
  tables as an exit's, keyed by the link key: `self.exit_rules` (ADR 0029)
  and `self.exit_doors` (ADR 0034). The two kinds of key never clash.
- **`label`** on a direction exit is a spoken name, at most 32 characters
  from the same pattern. It is shown with the direction, and the player may
  type it instead of the direction when it is unambiguous in that room.
  `north (library)` is better to hear than `north`, and the map still has a
  direction. It stays the way to name an exit that has a place in space: a
  named exit that should be drawn is a direction with a `label`, not a link.
- The exits line lists directions in one fixed order (the merged table, top
  to bottom), then links: "Exits: north (library) and east. Also: ferry."
  The words come from `texts`. The order never changes, so a listener learns
  it. Reader mode reads the same sentence (`doc/lib/conventions.md`).
- **Free-form exits** are links and directions whose offset is `false`
  (`in`, `out`). On the map each is a **special exit** (rule I4). It never
  decides where a room sits.
- This amends ADR 0029 (`exits` also takes `label`, and `links` takes the
  same fields as an exit) and `doc/lib/objects.md`. Both change first.

### 2. Room ids

- **A room file must set `id`.** It is a string that matches
  `^[a-z0-9_-]+(/[a-z0-9_-]+)*$`, at most 64 bytes. The convention is
  `<area directory>/<name>`, for example `town/square`. A different prefix is
  a lint warning.
- **Unique across the game.** The loader keeps a registry of ids. A second
  file with a used id fails to load, and the error names both files. Loading
  the same file again (`update`) is not a clash.
- **A missing or bad `id` is a load error** in `check-game` and at boot. The
  message suggests a value built from the path, so a first game costs one
  line in each room. This is the same fail-early rule as an unknown field.
- **The id is a contract.** It names the room in saved maps, so it does not
  change when a file moves. An author who must change one writes
  `was = { "old/id" }` on the room. The map daemon reads a saved id through
  this list and writes the new one. A `was` id that is also a live id is an
  error. Mudlet keeps its own copy, see "Not decided".
- **A path is not an id.** It would leak file layout and change on a move. A
  hash of it would also change on a move, and would add a collision to
  handle. The id is chosen by the author and is readable in a log.
- **Rooms with no file** come from a virtual room server (ADR 0056), such
  as a wilderness. The server gives each room an id and a cell by
  construction, so the rules below hold for it with no author work. A
  server reserves its name as an id prefix: a room file whose id starts
  with `<server>/` is a load error. A room made some other way by code (an
  instance clone) has no id, is never learned and sends no map data. The
  player still gets the text.
- `Room:id()` returns it. The driver is not involved.

### 3. Position: one layout for each area, computed by the lib

The server computes positions, so the web client and Mudlet get the same
picture, a lint can check it, and no client guesses.

- **Explicit positions win.** A room may set `pos = { x, y, z }` (integers,
  -10000 to 10000). It pins the room.
- **Otherwise by walk.** `lode/util/layout.lua` gives `Layout.area(dir)`.
  It starts at the area's **anchor** and at every room of the area with a
  `pos`. It follows every exit that stays in the area, so it finds rooms
  that only a free-form exit reaches, and it places a room only through a
  direction exit with an offset: the target's cell is the room's cell plus
  the offset. The anchor is the optional `anchor = "<id>"` field of
  `area.lua` (ADR 0014), or else the room with the lowest id. It sits at its
  `pos`, or at 0, 0, 0. The walk visits rooms in order (direction order in
  the table, then links by key, then id), so the result never depends on
  who looked first. It stops at 5000 rooms, which is an error.
- An exit that leaves the area sets no position, so one area never moves
  another.
- A one-way exit is fine. A direction exit whose opposite does not return is
  a warning.
- The layout is cached for each area and dropped when a room of it is
  updated. It reads exits and `pos`, never a player.
- The area sent to clients is the directory name (`Area:name()`), as a
  string. Mudlet makes its own numeric area from it. A virtual region is
  its own map area, named `<server>/<rx>/<ry>` (ADR 0056).

#### The map rules

These rules hold for every room with an id. They are checked when a room
loads: the room's area is laid out (or taken from the cache) and the room
is checked against it. A break is a **load error**, not a lint warning:
the room does not load, the error names it, and `check-game` and boot
report the same error first.

- **I1. One cell.** Every room with an id has exactly one cell: an area,
  and `x, y, z` in it. The cell comes from the walk, from `pos`, or from a
  virtual room server's coordinates (ADR 0056).
- **I2. No shared cell.** No two rooms in one area have the same cell.
- **I3. One step.** A direction exit with an offset, to a room in the same
  area, goes exactly one offset away: the target's cell is the room's cell
  plus the offset. So north then east must equal east then north.
- **I4. Free-form exits place nothing.** Links, and directions whose offset
  is `false`, set no cell. They are sent to Mudlet as special exits
  (`addSpecialExit` with the command the player types) and draw no line.
  At most they put a marker on the room (`setRoomChar`). They are always in
  the exits line. The web client does the same.
- **I5. Free-form rooms still need a cell.** A room that only free-form
  exits reach still needs a cell under I1: from its own area's walk, or
  from `pos`. If it has none, the error names the room and suggests the
  nearest free cell of its area.

**A running game never breaks its map.** An `update` that would break a
rule is refused: the old room stays, and the reason is logged and told to
the builder. This is the rule for a hook file with a problem (ADR 0020).
So a map that held at boot holds until the next boot.

**An exit to another area.** A direction exit that leaves the area sets no
position. How Mudlet draws a standard exit to a room in another area is not
documented. Until a test shows it, such an exit is sent as a special exit,
with the direction word as its command, plus an exit stub in its
direction.

**A kit direction with no Mudlet code** (such as `fore` or a hex
direction) is sent as a special exit with its word as the command, plus a
custom line (`addCustomLine`, in its table form) to the target room. By I3
the target is in the next cell, so the line is always a neighbour segment
and crosses no other room. We chose this over drawing it as the Mudlet
code with the same offset, because Mudlet's speedwalk sends the command of
a special exit as it is, so the player's typed word reaches the game with
no second table in the client, and because the 26 possible offsets include
16 that no Mudlet code has. A direction with a `mudlet` code and an offset
is a standard exit. A `mudlet` code whose offset is not Mudlet's own for
that code is a load error.

#### Why the map cannot break

Three facts from Mudlet's manual (the Mapper and Mapper_Functions pages):

- **M1.** `setRoomCoordinates` puts a room at the given whole-number
  coordinates in its area.
- **M2.** `addSpecialExit` takes only two room ids and a command. A special
  exit has no computed picture on the grid.
- **M3.** Pathfinding (speedwalk) follows special exits.

From I1 to I5 and M1 to M3:

- Every room is drawn at its own cell (I1, M1), and no other room is drawn
  there (I2).
- Every line drawn between two rooms is a real exit of one step (I3), or a
  custom line for one step (the kit rule above).
- A free-form exit adds no geometry (I4, M2), so it cannot move a room or
  overlap one, and a room it reaches still has its own cell (I5).
- A route through free-form exits is still found (M3).

We do not rely on what the manual does not say. Two rooms on one cell
cannot happen (I2). Exits across areas are special exits until tested.
**A Mudlet test package** comes before part 4 (the map daemon) is built.
It checks, in a real Mudlet, how a standard exit to another area is drawn,
that `setRoomChar` shows a marker, that a custom line to a neighbour draws
as one segment, and how a custom line to a room on another level is drawn.
Its result is written here.

### 4. The map daemon and fog of war

`lode/daemons/map.lua` runs on the game loop. It has no goroutine and needs
no efun that does not exist. Its jobs:

- **Known set.** Each character has a document through `chardoc` (ADR 0027),
  key `map/<name>`, value `{ version = 1, rooms = { "town/square", ... },
  regions = { { area = "wild/3/4", seen = "<hex>" }, ... } }`. At most
  20000 ids. Past the cap the oldest ids in the current area are kept, and
  the daemon logs once.
  **A virtual region** (ADR 0056) is not kept as ids: its entry in
  `regions` is a bitmap of seen cells, in hex, one bit for each cell, so a
  walk across a wilderness never uses up the id cap. A region is at most
  64 by 64 cells (1024 hex characters), and a document holds at most 256
  regions, in the order first seen. Past that the first one is dropped and
  the daemon logs once. Ids (about 500 KiB at the cap, for ids of about 25
  bytes) and regions (about 260 KiB) stay under 1 MiB together. `Map.learn`
  and `Map.learn_area` take a virtual id or region and set its bits. The
  family is registered with `Characters.register("map/")`, so deleting a
  character
  deletes its map. The key prefix is added to `PROTECTED` in `master.lua`.
  Saves are batched by `chardoc`, never one for each step.
- **`Map.learn(who, id)`** adds a room. `std` does not call it. The daemon
  hooks the movement event of ADR 0020 (`living_move`, ADR 0029) at the
  `after` stage and learns the room a player has entered, when the move
  happened. A magic map, a guide NPC or a spell calls `Map.learn` too, for
  any room id, so a player may know a room they have not seen. A hook may
  learn a whole area with `Map.learn_area(who, dir)`.
- **What is sent on a move** is `Room.Info` for the new room, if the client
  asked for it (`gmcp()` returns false otherwise). The text of the room is
  always sent first, as now (`doc/contracts/gmcp.md`, "Plain-text fallback").
- **The fog rule, and the invariant:** a message never holds the id, name or
  position of a room the character does not know. An exit to an unknown room
  goes in `stubs` (below), not in `exits`. This includes a path, because a
  path would name a hidden place. A law checks it over random walks.
- **What a character can see.** A gated exit (ADR 0029) shows as an exit,
  as it does in text. A hidden exit (ADR 0050, `conceal`) is in neither `exits`
  nor `stubs` until the character has found it, and then it is a known exit.
- **Amendment (ADR 0032): `Map.route(who, from_id, to_id, opts)`.** It
  answers `steps | nil, reason`, where `steps` is a list of `{ command,
  to_id }`. It is a lib call, not a message, so the fog rule does not bar it
  from holding unknown ids. **A caller must apply the rule before it says
  anything to a player.** The helper of ADR 0032 does so.
  - It is a breadth-first search over the room graph (direction exits,
    free-form exits, and exits between areas), in a fixed order: directions
    in the table order of `lode/util/dirs.lua`, then links by key, then
    room id. So the same state always gives the same route. Free-form exits
    have no place on the map, but they are real ways to walk, so the route
    follows them.
  - `command` is built from `dirs.lua` and the link key, the source the
    parser uses, so it cannot drift from what the game accepts.
  - `opts.through` is `"any"` (default) or `"known"`: the rooms the route may
    cross. `opts.limit` caps the rooms loaded (default 2000). A search that
    hits the cap answers `nil, "far"`. A room with no id is not on the
    graph, so it is neither a step nor a goal.
  - **Hidden exits.** The route never uses an exit that `who` does not see
    (`Vis.sees`, ADR 0050): a hidden exit the walker has not found is not on
    their graph, whatever `through` says. So a route can never give away a
    secret door.
  - **`opts.passable = who`** skips an exit that `who` could not walk now
    (read only): one whose rule `Needs.check` refuses (ADR 0029), and one
    whose door (ADR 0034) the walk would not get through. A door is
    passable when it is open or broken, or when `door_auto` is on for `who`
    and the door is closed, or locked with a key that `who` carries and
    that fits. So every command of a passable route is accepted as typed.
  - The graph of an area is cached with the layout, and dropped when a room
    of it is updated. If a measure shows the search is too slow in Lua, it is
    the one piece that may move to Go as a pure function of an edge list
    (`AGENTS.md`, "Go or Lua").
  - It adds no message, no metric value and no saved state.
- **Forgetting.** A daemon call may remove rooms from the server's set. The
  client keeps its copy, because Mudlet cannot forget. Docs say so.
- **Metrics.** One name, `map_events{event}`, with at most 8 values (`info`,
  `sync`, `learn`, `conflict`, `over_cap`, `bad_request`, `paced`, `error`).
  `conflict` counts a load or an `update` refused by a map rule. No room id
  or area name as a label (ADR 0027, metrics budget).

### The wire (`contracts/gmcp.md` changes first)

`Room.Info` keeps its name and every field it has. The ids become strings, a
case the contract already allows ("a number or string id"), and the rule "send
ids as numbers" gets one exception for room ids. Fields:

    {"num": "town/square", "name": "The square", "area": "town",
     "x": 0, "y": 0, "z": 0,
     "exits": {"n": "town/gate", "e": "town/inn"},
     "far": [{"dir": "w", "cmd": "west", "to": "road/east_end"}],
     "stubs": ["s"],
     "links": {"ferry": "port/quay", "out": "town/street"},
     "labels": {"n": "library"}}

- `exits` holds direction exits with an offset to known rooms in the same
  area. The key is the `mudlet` code, or the direction word for a direction
  with no code (a kit direction, drawn with a custom line).
- `far` holds direction exits to known rooms in another area. Each gives
  the Mudlet code (when there is one) for the stub, and the word the player
  types as the special exit's command.
- `stubs` lists Mudlet codes of direction exits to an unknown room.
- `links` holds every free-form exit to a known room, keyed by the command:
  links, and directions whose offset is `false` (`out` above). A free-form
  exit to an unknown room is in the text and not on the map. `labels` is
  optional.
- `x`, `y`, `z` are sent only when the room has a position.
- The message stays under 4096 bytes: at most 16 direction exits (the cap
  of the table) across `exits`, `far` and `stubs`, 16 links, short names. A
  `name` is cut at 80 characters. If it would not fit, links are cut first
  and the daemon counts `over_cap`.
- These are additive fields. No existing field changes its shape, so the
  versioning rule of the contract holds.

**Full sync.** A new client has no map (a browser, or Mudlet on a new
machine). The lib package `Lode.Map.Rooms` carries it:

    {"area": "town", "seq": 3, "more": true, "rooms": [ <Room.Info>, ... ]}

- **Asked for by the client.** The client sends `Lode.Map.Request` with
  `{"area": "town"}` (handled in the master's `gmcp` apply, so it is hostile
  input: check types, ignore unknown fields, and answer only for an area the
  character knows). The lib never sends a sync on its own.
- **Only known rooms** of that area, in id order, in chunks that each encode
  to at most 3500 bytes. For a virtual region the server builds the entries
  from its grid and the seen bitmap, without loading rooms (ADR 0056).
- **Paced.** At most 4 map messages for each connection in one heartbeat.
  The rest waits for the next tick, so a sync can never fill the 64-message
  `out` channel and drop the player. One request for each character for each
  10 seconds, and one sync at a time.
- **Text for the same facts.** The room text, exits line and room names are
  already sent. The position and the full sync have no text meaning. A route
  helper in text is "Not decided".

### 5. Clients

**Mudlet.** A package in `clients/mudlet/` (script plus a build recipe that
makes the `.mpackage`). It listens for `Room.Info` and `Lode.Map.Rooms`:

- it maps the room id string to Mudlet's integer: `getRoomIDbyHash`, and for
  a new room `createRoomID`, `addRoom`, then `setRoomIDbyHash` (the room must
  exist before its hash is set);
- it creates the area from `area`, sets the name and coordinates
  (`setRoomCoordinates`), and sets each `exits` entry with a Mudlet code as
  a standard exit. An `exits` entry keyed by a word is a special exit with
  that word as its command, plus a custom line to the target. Each `far`
  entry is a special exit with `cmd` as its command, plus an exit stub in
  `dir`. `stubs` become exit stubs. `links` become special exits, with the
  key as the command, and a marker on the room (`setRoomChar`) when it has
  one. So speedwalk always sends a word the game accepts;
- it asks for a sync when the current area has no rooms, and at most once;
- it never sends input to the game on its own. Speedwalking stays the
  player's choice.

**WebSocket transport (driver).** An optional listener, `-web-listen`, off by
default, behind the existing TLS settings.

- One WebSocket is one `Conn`. The reader goroutine turns a frame into the
  same events as a telnet line (`Input`, `GMCP`, `Resize`), and the writer
  turns `conn.out` into frames. No new goroutine kind, no new event type, and
  rules 1 to 4 of `architecture.md` hold. The flood bucket and the 4096-byte
  frame cut apply to every frame.
- Frames are JSON: `{"t":"input","d":"look"}`, `{"t":"text","d":"..."}`,
  `{"t":"gmcp","p":"Room.Info","d":{...}}`. Text is rendered by the driver
  for a profile named `web` (`doc/driver/output.md`), which gives no escape
  codes and keeps `{visual}` and `{reader}` as two marked spans.
- It checks the `Origin` header against a list the operator sets, because a
  WebSocket is not bound by the browser's same-origin rule. Login is the
  same text login as telnet (`contracts/accounts.md`), so no second login.
- The WebSocket library is chosen when this is built. It must be maintained
  and pass `govulncheck`. `go.mod` does not hold one today.

**Browser client.** Static files in `web/`, served by the same listener. No
build step. It is written text first:

- the game output is a log region that a screen reader announces in order,
  and it holds the room text exactly as telnet gets it;
- the map is a second view. It is not the only place a fact appears, it has
  an accessible name, and moving focus into it never moves the player;
- it draws only what `Room.Info` and `Lode.Map.Rooms` carry, so it cannot
  show a room the character does not know;
- colour is never the only signal. It follows `{visual}` and `{reader}` as
  the text does.

A PRD for its screens comes before the build, with the modern-web guidance
and a design review (`AGENTS.md`, "Accessibility is a core concern").

## Dependencies

Part 4 needs two things that are only proposed: a hook after a move (ADR
0020 with `living_move` from ADR 0029), and per-character documents with
deletion (`chardoc` and `Characters` from ADR 0027, `delete_object` from ADR
0030). Parts 1 to 3 (rooms, ids, layout) need none of them and can be built
first. For part 4 there are two ways, and the choice is made when it starts:

- **Wait** for those ADRs. The daemon is then built as written above.
- **Interim:** hook the move with `lode/util/hooks.lua` (`notify`), and save
  the known set through the existing saved-object path with a `map/` key,
  then move to the pipeline and `chardoc` when they land. The document, the
  key and the wire format do not change, so no client is affected.

Either way the fog invariant and the pacing rule are tested first.

## Build order

1. **This ADR, then the contracts:** `doc/contracts/gmcp.md` (`Room.Info`,
   `Lode.Map.*`), `doc/lib/objects.md` (`exits`, `links`, `id`, `pos`, `was`),
   `doc/lib/areas.md` (`anchor`), ADR 0029 (`label`), the help topic for
   builders, and the roadmap.
2. **Rooms:** `lode/defaults/dirs.lua` and `lode/util/dirs.lua` with its
   load errors, the `exits` and `links` types, `id` with its registry,
   `pos`, `was`, the exits line, `layout.lua` with the map rules I1 to I5
   at load and the refused `update`, `check-game` rules, and a message that
   suggests an `id` for each room that lacks one. The two example rooms get
   an `id` in the same change. The rules are part of loading a room, so
   they ship with it.
3. **The Mudlet test package** (see "Why the map cannot break"), run by
   hand in a real Mudlet. Its result is written in this ADR before step 4.
4. **The map:** `daemons/map.lua`, the known set with region bitmaps, the
   move hook, `Room.Info`, the sync and its pacing, the metric (see
   "Dependencies"). `Map.route` (ADR 0032) follows `layout.lua` and needs
   nothing else of this part.
5. **Mudlet:** the package and its build recipe, with a test that feeds
   recorded messages to the script.
6. **Web:** the WebSocket listener, the `web` profile, then the PRD and the
   browser client.

Steps 1 to 5 give a working Mudlet map. Step 6 does not change 1 to 5.
Step 6 is a driver change, and the rest is lib. (Steps are not the parts
of the Decision: step 2 builds parts 1 to 3, step 4 builds part 4.)

## Consequences

- **Breaking for authors.** A room that names an exit `library` in `exits`
  fails to load and must move it to `links` or give a direction a `label`. A
  room with no `id` fails to load. This is the intent. The load error says
  what to write. Only two example rooms change, in step 2.
- **Strict maps.** A room that breaks I1 to I5 does not load, at boot or
  later, and an `update` that would break one is refused. A builder learns
  of a map problem from the load error, never from a broken map. The cost:
  a room that only a free-form exit reaches needs a `pos` or a direction
  link to a placed room.
- **Directions are data.** A game or kit changes them in config and no code
  changes. A game that removes `north` must fix every room that uses it:
  each is a load error that names the room.
- **ADR 0029** gains `label` and `links`. It is still the only place that
  defines the `needs` grammar.
- **Loading.** The layout loads every room of an area (class data, not
  clones) when the first room of that area loads, because the rules are
  checked then. An area of 5000 rooms is the cap, and the walk is done once
  for each area until a room is updated. A virtual region is not walked:
  its cells come from the server (ADR 0056).
- **Laws.** Needs a lexlegis law with a model of rooms, exits, links, areas,
  direction tables and characters over: the layout is the same for any walk
  order; every loaded room with an id has one cell (I1); no two rooms of an
  area share one (I2); every direction exit in an area is one offset long
  (I3); free-form exits never change a cell (I4); a room reached only by
  free-form exits loads only with a cell (I5); an `update` that breaks a
  rule is refused and the old room stays; a direction table with a shared
  offset or a bad opposite is refused; no message holds an unknown room
  (the fog invariant, over random walks, `learn` and `learn_area` calls,
  for ids and region bitmaps); every message encodes under 4096 bytes; at
  most 4 map messages go out in a tick; a reused `id` is refused; a `was`
  id maps to the new id; and a deleted character's map is deleted. Run
  through `scripts/capped` (`AGENTS.md`).
- **Tests.** A test for each lint rule and load error, for the `Room.Info`
  shape against the contract (with `far`, a kit direction and a free-form
  `out`), for the Mudlet script against recorded messages, the Mudlet test
  package's result, and for the WebSocket reader and writer with the flood
  limit and the Origin check.
- **Driver docs** for part 5: `driver/networking.md`, `driver/output.md`
  (the `web` profile) and `driver/operations.md` (the flag and metrics).
- **Accessibility.** The text of every fact is unchanged and sent first. The
  exits line has a steady order. A label is spoken. No timer, no redraw, no
  colour alone. The map adds only what a listener could not hear: position.

## Not decided here

- **A text route helper for any player** ("how do I get to the quay"). ADR
  0032 adds `Map.route` and a helper for quests only. A general command,
  limited to known rooms and the same fog rule, is still to design.
- **Renames in Mudlet.** A `was` id fixes the server's set. A Mudlet map
  keyed by the old id would need a message such as `Lode.Map.Renamed`. It
  waits until a game needs it.
- **Multi-word link commands** ("pull rope"), as Mudlet allows.
- **Hidden exits.** ADR 0050 defines them. The rule here is that a hidden
  exit is never sent before it is found.
- **Doors and locks** on the map (the doors themselves are ADR 0034, which
  puts their state in the exits line), and room colours or symbols by terrain.
- **Clients that are not Mudlet or the web client** (MUSHclient, Blightmud).
  They get the GMCP packages and text. Scripts for them are not planned.
- **Sharing a known set** between characters of one account.
- **Instanced rooms and mazes** on the map (a code-made room outside a
  virtual room server has no id).
- **Drawn standard exits across areas.** They are special exits with a stub
  until the Mudlet test package shows how Mudlet draws them. If it draws
  them well, `far` entries may become standard exits, with no change to
  ids or cells.
- **Directions whose offset has a z part and an x or y part** (such as a
  ramp word for "up and north"). Allowed by the table. How Mudlet draws a
  custom line to another level is checked by the test package, and until
  then such an exit draws no line.
