# ADR 0056: Virtual room servers

Status: Proposed. Nothing is built. Owner: Andy.

Amends ADR 0031 (rooms with no file, fog of war for regions). It is based on
the owner's LPC design for an outer world (`outerworld/server.c` in the
Whealinghold LPC lib).

## Context

A wilderness has thousands of rooms that differ only by their ground: a
forest, a road, a river. Writing a file for each is not possible, and a
room made by code has no id, so ADR 0031 could not map it. The owner's LPC
lib solved this with a **virtual server**: one object owns a path prefix
and builds each room from its coordinates, a grid file and a table of
symbols.

What the LPC server does (read from its source):

- A path is `<server>/XX/YY/X/Y`: a region, then a cell in it. A region is
  50 by 30 cells.
- Each region has a grid file (one character for each cell) and a JSON
  file that maps each character to a short name, a long description,
  colours, emotes, monsters and exits.
- A room gets the eight compass exits. At an edge the exit steps into the
  next region. It always makes the exit, even where no region exists, and
  a cell past the grid reads as open field. So the map can lead nowhere.
- A monster entry has a `chance`. At most one monster is made in a room.
  Each entry is capped at 10 percent, and all of them together at 10.
- An "exit" entry names an area by its display name and leads to that
  area's entry room, with a typed word such as `town`.
- The room cleans itself up when it is no longer needed.

Facts we checked in Lode:

- `World:room(path)` in `lib/lode/daemons/world.lua` is the one place that
  turns a room path into a room. `Living:go` and `World:place_for` (login)
  call it. It calls `get_object(path)`, so today every room is a program
  file and a blueprint.
- A room's floor is saved under `world/room/<path>`, and the path comes
  from `object_path(room)`, never from an argument (`World:save_room`,
  `World:restore_room`). `World:persistable` allows a path of at most 110
  bytes of `[a-z0-9_/-]`. `World:save_failed` finds the room with
  `find_object(path)`.
- `Player:save` writes `loc = object_path(here)`. `Room:area()` is
  `Area.of(object_path(self))`, the directory after `game/domains/`.
  `Room:create` calls `restore_room` at once.
- For a clone, `object_path` is the program's path and `object_name` adds
  `#serial` (`doc/contracts/object-model.md`). So a room made by
  `clone_object` cannot be told apart by its path today.
- `read_text(path)` reads a `.txt` file of at most 64 KiB from the lib
  (`doc/contracts/efuns.md`). A 64 by 64 grid is about 4 KiB.
- ADR 0031: a room id matches `^[a-z0-9_-]+(/[a-z0-9_-]+)*$`, at most 64
  bytes. The map rules I1 to I3 need one cell for each room, no shared
  cell, and direction exits one offset long. Mudlet has north as y plus
  one.
- ADR 0038: rooms are filled when they first load and when their area
  resets, and an area never resets while a player is in it.
- ADR 0020 "What earns a kind" and the closed list in ADR 0027 decide
  event kinds. ADR 0027 keeps the metrics budget.

## Decision

A **virtual room server** builds rooms from a path. It is lib only. No
driver change and no new efun.

### 1. Registration and paths

- **A server is an area.** It is the file `game/domains/<area>/server.lua`,
  one `room_server { }` call (ADR 0007). Its prefix is its own directory,
  `game/domains/<area>`, taken from `object_path` of the server, never from
  an argument, so a server cannot claim another area's rooms.
- **The world registers it.** When `World:room(path)` first sees a path
  under `game/domains/<area>/` and that area has a `server.lua`
  (`has_program`, cached), it loads the server and records the prefix.
  From then on it passes the rest of the path to `server:room(rest)`, and
  never calls `get_object` for a path under that prefix. No preload is
  needed: a player saved in the wilderness is put back after a reboot
  through the same resolver.
- **The path** is `game/domains/<area>/<rx>/<ry>/<x>/<y>`: the region, then
  the cell in it. Each number is a whole number in plain form: no leading
  zero, no plus sign, `-` only for a negative region. Any other form, such
  as `03`, is not a room, so one cell can never be two rooms. A local `x`
  or `y` outside the region size is not a room either.
- **A room is a pure function of its path and the data files.** The server
  keeps nothing that decides what a room is. Rebuilding a room gives the
  same room.
- **The world knows the path.** A virtual room is a clone of a room class
  (`lode/std/vroom` by default, or the `room` field of `room_server`), so
  its `object_path` is the class. The world keeps its own table from room
  to path, filled when the server builds a room. `World:path_of(room)`
  returns that path, or `object_path(room)` for a file room. Every place
  that uses a room's path as its name changes to it: `Player:save` (`loc`)
  and `Room:area()`. A virtual room has no floor key (below). The world
  reads its own table, never a field of the room, so a builder cannot make
  a room claim another room's key.
- **Floors do not save.** Items on the floor of a virtual room are
  destroyed when the room is dropped from the cache, and a reset of the
  region destroys them too. A virtual room's `create` does not restore, and
  `World:save_room` returns at once for it, so no `world/room/` key is ever
  written for a wilderness cell. A corpse is an item on the floor, so it
  goes the same way. Wealth a player wants to keep goes in a house, a bank
  or a pack, which are rooms and stores with their own rules.
- **Telling the player.** The first `drop` in a virtual room in a session
  adds one sentence, from `texts`: "It will be gone when nobody is
  here." A game may turn it off. This keeps the loss honest for a player who
  cannot see the room (a listener hears it once, in the drop reply).
- **Other files under the prefix.** The prefix is wholly the server's. A
  room file under it is an error in `check-game`, and the world never loads
  one. Data files (below) are not rooms.

### 2. Data

    game/domains/wild/
      area.lua              the area (ADR 0014): name, clock, reset
      server.lua            room_server { size = { 50, 30 } }
      symbols.lua           symbols for every region
      regions/3/4/grid.txt  one region: one character for each cell
      regions/3/4/symbols.lua   optional, merged over symbols.lua

- **The grid** is plain text read with `read_text`. Each row is one line
  of the region's width, and there are as many rows as its height. Row 1 is
  the north edge. A space is not a symbol.
- **The symbols** are Lua data in the declarative style: one `symbols { }`
  call that maps each character to an entry. A region's file is merged by
  symbol over the server's (`Config.merge_by_id`), and `false` removes one.

      symbols {
        ["."] = { name = "Open grassland", near = "grassland",
                  desc = "Grass moves in the wind as far as you see." },
        ["f"] = { name = "Forest", desc = "Old trees stand close.",
                  role = "wild_forest", tags = { "trees" },
                  ambient = { chance = 20,
                    { sense = "sound", text = "An owl calls." } },
                  spawns = { { "game/domains/wild/npc/wolf",
                               chance = 5 } } },
        ["T"] = { name = "Town gate", desc = "A road runs into town.",
                  links = { town = { area = "town" } } },
        ["~"] = { name = "Deep water", impassable = true },
      }

  Fields of an entry:

  - `name`: the room title, a short phrase. Required.
  - `desc`: the description, trusted markup as for a room file. Required
    unless `impassable`.
  - `near`: how the "around you" sentence names this ground (below).
    Default: `name` with its first letter lower case.
  - `role`: a Theme role (`doc/lib/theme.md`) that paints the title and
    the symbol on a drawn map. Never a raw colour. The game adds the role
    to its theme.
  - `tags`: room tags (ADR 0027).
  - `ambient`: room lines, each with a `sense` (ADR 0052), and a `chance`
    in percent (default 20). On arrival one line may be said, once, to the
    arriving player with its sense, so a deaf player gets no sound line. No
    timer repeats it, and brief mode skips it: it is flavour and holds no
    fact.
  - `spawns`: NPCs, each a path and a `chance` (ADR 0038). See part 5.
  - `links`: free-form exits (ADR 0031) keyed by the word the player types.
    The target is `{ area = "<name>" }`, that area's `anchor` room, or a
    room path `{ to = "..." }`. They take the fields of a link (`needs`,
    `deny`, ADR 0029).
  - `impassable`: nobody can enter this cell (below).

- **A bad data file never breaks a running game.** A region whose grid or
  symbols fail to load is not built, and the daemon logs once. An edit to a
  region's files that fails its checks is refused and the old data stays,
  as for a hook file with a problem (ADR 0020).

### 3. Exits and edges

- **Directions.** The server uses the directions of the direction table
  (`lode/util/dirs.lua`, ADR 0031) whose offset has `z` = 0 and is not
  `false`, in table order. With Lode's table these are the eight compass
  directions. Up, down, in and out are not made.
- **Across an edge.** A step past the region's edge goes into the next
  region, at the matching cell, as in the LPC server.
- **No region, no exit.** A step into a region that has no grid file makes
  no exit. We do not default to an endless field: the map stays clear, and
  everything drawn can be walked.
- **Impassable cells.** A cell whose symbol is `impassable` is never a
  room (`server:room` answers nil), and no exit leads into it. A player
  saved in a cell that later became impassable is put in the start room,
  as for any room that is gone (`World:place_for`).
- **Links** of a symbol are added to each room of that symbol. They are
  free-form exits, so they place nothing on the map (ADR 0031, I4).
- **Other grid shapes.** A kit with other flat directions (six hex
  directions) may ship its own server class. What a server needs from the
  table is only this: each direction's offset, with no two the same, and
  the opposite. The cell maths below does not change.
- `check-game` checks exits to virtual rooms by asking the server, not
  `has_program`.

### 4. Ids and cells

- **Id:** `<area>/<rx>/<ry>/<x>/<y>`, for example `wild/3/4/10/7`. It matches
  ADR 0031's pattern and fits its 64 bytes for an area name of up to 32
  characters and numbers of up to 5 digits. The area name is reserved as an
  id prefix (ADR 0031, part 2).
- **Map area:** each region is its own map area, `<area>/<rx>/<ry>`.
- **Cell:** with a region size of `w` by `h`,
  `x = rx * w + lx` and `y = -(ry * h + ly)`, `z = 0`, where `lx` and `ly`
  count from 0 at the region's north-west corner. **The sign flips**: a
  grid row grows to the south, and ADR 0031 (Mudlet) has north as y plus
  one. The coordinates are unique across the whole server, so regions line
  up if a later test allows exits across map areas to be drawn.
- **The map rules hold by construction.** I1: each room has exactly one
  cell, from its path. I2: the path form is plain and unique, and the cell
  is a one-to-one function of it, so no two rooms share a cell. I3: a
  direction exit inside a region goes to the cell at the offset, because
  the exit is built from that offset. An exit across a region edge leaves
  the map area, so it sets no position (ADR 0031). I4: links are free-form.
  I5 does not arise: every room has a cell from its path.
- **Room.Info** carries the id as `num`, the region as `area`, and `x`,
  `y`, `z` as ADR 0031 says. An exit across a region edge is a `far`
  entry.

### 5. Spawns and resets

- **One spawn at most** for each room, rolled when the room is built. The
  entries are rolled in order. Each `chance` is capped, and so are all of
  them together, by `spawn_cap` in the server's config (default 10
  percent, as in the LPC server). A made NPC is `spawned` (not saved).
- **Resets are per region.** The region is the unit of ADR 0038's reset,
  with its guard: a region never resets while a player is in it. The
  `reset` time is the area's. The server keeps, in memory, a bitmap of the
  cells of each region that have rolled since its last reset. A room
  rebuilt before the next reset does not roll again. So leaving and coming
  back does not make new monsters, and "nothing respawns by itself"
  holds.

### 6. Cache and clean-up

- A built room is cached by path. A room is **dropped** when no player is
  in it (a linkdead body counts as a player) and no living that is not a
  spawned NPC is in it. Its spawned NPCs and everything on its floor are
  destroyed with it (see "Floors do not save"). The room is built fresh
  when it is needed again.
- The check runs `linger` seconds (default 60, in the server's config)
  after a living leaves the room, so a player who steps back does not
  rebuild it.
- **Cap:** `cache` in the server's config (default 2000 rooms). At the cap
  the room dropped first is the one left longest ago that may be dropped.
  If none may be dropped, the new room is still built, because a move
  never fails for a cache, and the daemon logs once. The live-object cap
  (`doc/contracts/object-model.md`) stays the hard bound.

### 7. Fog of war

Each region has a bitmap of seen cells in the character's map document
(ADR 0031, part 4, "Known set"), not a list of ids. A walk across a
wilderness does not use up the 20000-id cap. The full sync of a region is
built from the grid and the bitmap, without loading rooms.

### 8. Accessibility

Repeated ground sounds the same, room after room, to a screen-reader
player. Five rules:

- **"Around you."** Every virtual room says one short sentence built from
  the `near` names of its neighbours, in the fixed order of the direction
  table. Directions with the same ground are merged, and ground the same
  as here is left out: "Forest to the north and east; a road to the
  south." When every neighbour is the same ground as here, it says
  "Forest all around." At most three groups are named. More fold into one
  last group from `texts` ("and mixed ground"). A missing region is not
  named, and the exits line says where the player can go. The words come
  from `texts`.
- **Brief mode keeps it.** Moving in brief mode gives the title, the
  "around you" sentence and the exits line. It is what tells a listener
  that they moved.
- **Coordinates on request, never required.** The `coords` command (a
  verb in `texts`) says "Region 3, 4. Cell 10, 7." No rule of play needs
  them.
- **No drawn map is the only carrier of meaning.** A text map of the
  region is not part of this ADR. A game that adds one wraps it in
  `{visual}` with a `{reader}` twin, the "around you" sentence.
- The rest of the checklist in `doc/lib/conventions.md` holds: text goes
  through `Room:describe`, the title has a spoken twin, colour comes only
  from a role and is never the only signal, and no line is timed.

### 9. Events and metrics

- **No event kind.** Nothing here meets a reason of ADR 0020 "What earns a
  kind": no outside rule changes a build, and a room is a pure function of
  its path. Entering a virtual room is `living_move`, as for any room.
  A game that wants to change a room overrides the server's methods, or
  its room class, by inheritance.
- **No metric name.** The budget of ADR 0027 is close to full, and a
  server's faults (a bad region, the cache at its cap) are rare and logged
  once. A builder command shows the cache size and the loaded regions.

### 10. Lint

`check-game` checks each server:

- each grid has the right number of rows, each of the right length;
- a character in a grid that no symbol names;
- a symbol with no `name`, or no `desc` when it is not `impassable`;
- a link to an unknown area, or to an area with no `anchor`;
- a link word that is a direction or a command (ADR 0031);
- a spawn path that does not load;
- a `role` that the theme does not have;
- a room file under the server's prefix;
- a region size over 64 by 64 (the fog bitmap's cap, ADR 0031).

## Consequences

- **Lib only.** The world daemon gains the server table, `path_of` and the
  dispatch in `room`. `Player:save` and `Room:area()` move to `path_of`. A
  file room's path is unchanged, so no saved key moves.
- New: `room_server { }` and `symbols { }` in the prelude and schema,
  `lode/std/vroom`, the "around you" sentence, the `coords` verb, a builder
  help topic and a guide in `doc/lib/`.
- **No saved keys.** A virtual room never writes a floor key, so a wide
  wilderness where players drop litter cannot grow the store, and ADR 0030
  is not needed for it. The cost is that a dropped item is gone when the
  room drops, and the drop sentence says so.
- **Editing a region** moves rooms under players. A cell that changes its
  symbol changes on the next build. A cached room keeps its old text until
  it is dropped or the builder resets the region.
- **Tests.** The path form (plain numbers only, out of range, impassable);
  the cell maths and the sign flip; exits across an edge and to a missing
  region; a player saved in the wilderness comes back after a restart; a
  floor item is destroyed with its room and no floor key is written; the
  drop sentence once in a session; the cache cap; spawn
  caps and one roll for each reset; a server cannot claim another prefix;
  `path_of` reads the world's table, not the room; the "around you"
  sentence for merged, all-same and over-three cases; each lint rule.
- **Law.** The ADR 0031 map law gains a model of a server: over random
  grids and walks, every built room has one cell, no two share one, and
  every direction exit is one offset long. Run through `scripts/capped`.

## Not decided here

- **Saved changes to a cell,** such as a dug hole or a cut
  tree.
- **Weather for each region.**
- **Generated regions** with no grid file (from noise). The server shape
  allows it: `room(rest)` would read a function, not a file.
- **Corner cutting.** A diagonal step between two impassable cells is
  allowed today.
- **Wandering NPCs** that walk out of their region, and what they count as
  for its reset (ADR 0038 leaves the same open for areas).
- **A text map of the region** for sighted players.
