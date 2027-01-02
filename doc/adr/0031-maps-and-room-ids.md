# ADR 0031: Maps, room ids and the web client

Status: proposed. Nothing is built. Owner: Andy.

Amended by ADR 0032 (`Map.route`, which closes the "text route helper" item
under "Not decided"). The amendment is marked below.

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
  the script is written: `setExitStub`, `setExit`, `getRoomIDbyHash` and
  `getRoomsByPosition`. Not documented: what Mudlet does when two rooms share
  one coordinate. The layout never sends two rooms at one position, so this
  does not matter to us.
- The roadmap lists WebSockets and a browser client as planned
  (`doc/roadmap.md`, "Structured API and web client"). Neither exists.

The driver does mechanism and security. The lib does policy and content. A map
is content: what a player knows and what a room offers are rules of play. So
mapping is a lib daemon on the game loop, not a goroutine and not a driver
feature. Only the WebSocket transport (part 5) touches the driver.

## Decision

### 1. Exits are directions, and named exits are links

**A closed set of directions.** The keys of `exits` are exactly these twelve:

| Key in a room file | GMCP code | Offset (x, y, z) |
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
up no space, as in Mudlet. The table lives in one place,
`lode/util/dirs.lua`, with the opposite of each direction and the short
typed aliases (`n`, `ne`, `u`, `d`). Nothing else spells a direction.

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
  direction.
- The exits line lists directions in one fixed order (the table above, top
  to bottom), then links: "Exits: north (library) and east. Also: ferry."
  The words come from `texts`. The order never changes, so a listener learns
  it. Reader mode reads the same sentence (`doc/lib/conventions.md`).
- On the map, a link is a **special exit**. It is sent to the client and
  drawn as an edge or a list entry, and it never decides where a room sits.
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
- **Rooms with no file** (made by code, instances, a generated maze) have no
  id, are never learned, and send no map data. The player still gets the
  text. A game that wants them mapped gives each one a unique id itself.
- `Room:id()` returns it. The driver is not involved.

### 3. Position: one layout for each area, computed by the lib

The server computes positions, so the web client and Mudlet get the same
picture, a lint can check it, and no client guesses.

- **Explicit positions win.** A room may set `pos = { x, y, z }` (integers,
  -10000 to 10000). It pins the room.
- **Otherwise by walk.** `lode/util/layout.lua` gives `Layout.area(dir)`:
  starting at the area's **anchor**, it walks the direction exits that stay
  in the same area, adds each direction's offset, and loads each room it
  reaches. The anchor is the optional `anchor = "<id>"` field of `area.lua`
  (ADR 0014), or else the room with the lowest id. The walk visits rooms in
  order (direction order in the table, then id), so the result never depends
  on who looked first. It stops at 5000 rooms, which is an error.
- A room that is not reached by the walk and has no `pos` has no position.
  It is not drawn, and `check-game` warns.
- **A conflict is an error in `check-game`:** two rooms at one position, or
  a room reached two ways at two positions (north then east does not equal
  east then north). At run time the room that came later in the walk gets no
  position, and the daemon logs once for the pair. `in`, `out` and links have
  no offset. An exit that leaves the area sets no position, so one area never
  moves another.
- A one-way exit is fine. A direction exit whose opposite does not return is
  a warning.
- The layout is cached for each area and dropped when a room of it is
  updated. It reads exits and `pos`, never a player.
- The area sent to clients is the directory name (`Area:name()`), as a
  string. Mudlet makes its own numeric area from it.

### 4. The map daemon and fog of war

`lode/daemons/map.lua` runs on the game loop. It has no goroutine and needs
no efun that does not exist. Its jobs:

- **Known set.** Each character has a document through `chardoc` (ADR 0027),
  key `map/<name>`, value `{ version = 1, rooms = { "town/square", ... } }`.
  At most 20000 ids, so it stays well under 1 MiB. Past the cap the oldest
  ids in the current area are kept, and the daemon logs once. The family is
  registered with `Characters.register("map/")`, so deleting a character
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
  - It is a breadth-first search over the room graph (exits, links, and
    exits between areas), in a fixed order: directions in the table order of
    `lode/util/dirs.lua`, then links by key, then room id. So the same state
    always gives the same route.
  - `command` is built from `dirs.lua` and the link key, the source the
    parser uses, so it cannot drift from what the game accepts.
  - `opts.through` is `"any"` (default) or `"known"`: the rooms the route may
    cross. `opts.passable = who` skips an exit that `Needs.check` refuses
    now (read only). `opts.limit` caps the rooms loaded (default 2000). A
    search that hits the cap answers `nil, "far"`. A room with no id is not
    on the graph, so it is neither a step nor a goal.
  - The graph of an area is cached with the layout, and dropped when a room
    of it is updated. If a measure shows the search is too slow in Lua, it is
    the one piece that may move to Go as a pure function of an edge list
    (`AGENTS.md`, "Go or Lua").
  - It adds no message, no metric value and no saved state.
- **Forgetting.** A daemon call may remove rooms from the server's set. The
  client keeps its copy, because Mudlet cannot forget. Docs say so.
- **Metrics.** One name, `map_events{event}`, with at most 8 values (`info`,
  `sync`, `learn`, `conflict`, `over_cap`, `bad_request`, `paced`, `error`).
  No room id or area name as a label (ADR 0027, metrics budget).

### The wire (`contracts/gmcp.md` changes first)

`Room.Info` keeps its name and every field it has. The ids become strings, a
case the contract already allows ("a number or string id"), and the rule "send
ids as numbers" gets one exception for room ids. Fields:

    {"num": "town/square", "name": "The square", "area": "town",
     "x": 0, "y": 0, "z": 0,
     "exits": {"n": "town/gate", "e": "town/inn"},
     "stubs": ["s", "out"],
     "links": {"ferry": "port/quay"},
     "labels": {"n": "library"}}

- `exits` holds only rooms the character knows. `stubs` lists directions with
  an exit to an unknown room. `links` holds only known targets. A link to an
  unknown room is in the text and not on the map. `labels` is optional.
- `x`, `y`, `z` are sent only when the room has a position.
- The message stays under 4096 bytes: at most 12 exits, 16 links, short
  names. A `name` is cut at 80 characters. If it would not fit, links are cut
  first and the daemon counts `over_cap`.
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
  to at most 3500 bytes.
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
- it creates the area from `area`, sets the name and coordinates, and sets
  each `exits` entry. `stubs` become exit stubs. `links` become special
  exits, with the link key as the command;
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
2. **Rooms:** `lode/util/dirs.lua`, the `exits` and `links` types, `id` with
   its registry, `pos`, `was`, the exits line, `check-game` rules, and a
   message that suggests an `id` for each room that lacks one. The two
   example rooms get an `id` in the same change.
3. **The map:** `layout.lua`, `daemons/map.lua`, the known set, the move
   hook, `Room.Info`, the sync and its pacing, the metric (see
   "Dependencies"). `Map.route` (ADR 0032) follows `layout.lua` and needs
   nothing else of this part.
4. **Mudlet:** the package and its build recipe, with a test that feeds
   recorded messages to the script.
5. **Web:** the WebSocket listener, the `web` profile, then the PRD and the
   browser client.

Steps 1 to 4 give a working Mudlet map. Step 5 does not change 1 to 4.
Step 5 is a driver change, and the rest is lib.

## Consequences

- **Breaking for authors.** A room that names an exit `library` in `exits`
  fails to load and must move it to `links` or give a direction a `label`. A
  room with no `id` fails to load. This is the intent. The load error says
  what to write. Only two example rooms change, in step 2.
- **ADR 0029** gains `label` and `links`. It is still the only place that
  defines the `needs` grammar.
- **Loading.** The layout loads every room reachable in an area at its first
  use. That is class data, not clones. An area of 5000 rooms is the cap, and
  the daemon does the walk once for each area until a room is updated.
- **Laws.** Needs a lexlegis law with a model of rooms, exits, links, areas
  and characters over: the layout is the same for any walk order, a conflict
  is reported and never hides a room, no message holds an unknown room (the
  fog invariant, over random walks, `learn` and `learn_area` calls), every
  message encodes under 4096 bytes, at most 4 map messages go out in a tick,
  a reused `id` is refused, a `was` id maps to the new id, and a deleted
  character's map is deleted. Run through `scripts/capped` (`AGENTS.md`).
- **Tests.** A test for each lint rule, for the `Room.Info` shape against the
  contract, for the Mudlet script against recorded messages, and for the
  WebSocket reader and writer with the flood limit and the Origin check.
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
- **Instanced rooms and mazes** on the map (a code-made room has no id).
