# ADR 0026: Sockets and sets

Status: proposed. Nothing is built. Owner: Andy.

Revised after the design review of ADRs 0015 to 0026.

## Context

The owner decided that **sockets and sets must be supported**. Both are
common in RPGs:

- A **socket** is a slot in an item that holds another item: a gem or a rune in
  fantasy, a chip or a module in science fiction, a cyberware mod in
  cyberpunk. Lode calls what goes in a **fitted thing**. Some games let a
  player put one in and take it out.
- A **set** is a group of items. Wearing several of them gives a bonus that
  the pieces do not give alone.
- Some games also let a player **enchant** or **reroll** an item. That is
  outside this ADR.

Facts we checked:

- ADR 0012 gives items **covers, slots and layers**. A socket is not a body
  slot. It is a place on an item, so it is a separate thing.
- ADR 0028 gives **sources**: a worn item, a fitted thing and a set bonus are
  all sources, with the same three fields (`grants`, `hooks`, and ticks
  through carried `gear_tick` subscribers). `Gear.sources(who)` lists them
  on demand. So this ADR needs no hook mechanism of its own.
- ADR 0022: a broken item counts for zero stats, and it is not a source. That
  also holds for its fitted things and for a set.
- ADR 0023: a stack is not one item. ADR 0025 (salvage) returns fitted things
  whole.
- ADR 0027 gives the item line. Nothing about sockets or sets goes on the line.
- Children of a persistent container are already saved in its `c`
  (`daemons/world.lua`, `doc/driver/persistence.md`). The item cap is 200 and
  counts nested items.
- A child whose class no longer exists makes `World:rebuild` raise for that
  child. The parent is wiped and its node goes to `lost` (rule 4 of the
  object-model contract). `lost` keeps only 50.

Lode serves any genre, so it names no socket kind and no set. Fantasy has
gems and runes. Science fiction has modules and chips. Cyberpunk has
cyberware mods. All are the same mechanism.

## Decision

### Sockets

An item file may set `sockets`, a list of **socket kinds**, one entry per
socket:

    sockets = { "chip", "chip", "module" }      -- cyberpunk
    sockets = { "gem", "gem", "rune" }         -- fantasy

- A **socket kind** is an opaque word. It matches `^[a-z][a-z0-9_]{0,31}$`.
  Lode ships none. The game names them.
- A fitted thing is an item with `socket = "<kind>"` (or a list of kinds, if
  one item fits several). It may be of any form, usually a plain item (ADR
  0048 puts these fields on every item). Lode reads no other field of it,
  except `grants` and `hooks` (ADR 0028) and a `game` table.
- **Fitted things are saved** in the parent item's `c`, as its contents are
  saved. A fitted thing must set `persist = true`, or `just check-game`
  reports an error. They **count toward the 200-item cap**.
- **Which socket holds which thing.** The item saves `_sockets` in its `s`:
  a list with one entry for each socket, the `u` (the saved uid of the
  object-model contract) of the fitted thing, or `false` when the socket is
  empty. At load, each `u` is matched to a child in `c`. A `u` with no
  child empties that socket and is logged once. `Socket.remove(item,
  index)` reads this list.
- **A plain move never fills a socket.** `Socket.insert` moves the thing
  with a flag that the item's `accept` reads, and writes `_sockets`. A
  plain `move` or `put` into an item that is not a holder is refused. An
  item that is also a holder (ADR 0048) takes a plain `put` into its
  contents, never into a socket. Fitted things are not contents: `look in`
  does not list them, they do not count against `max_items`, and `get from`
  cannot take them.
- Inserting from a **stack** splits one unit first (ADR 0023), and the unit
  goes in.
- The item line shows nothing of sockets (ADR 0027). **Examine** gives one
  short sentence: "2 of 3 sockets filled."
- `Socket.insert(item, thing)` and `Socket.remove(item, index)` are
  **methods of the socket trait** (`lode/std/socket.lua`), which every item
  with `sockets` uses. They are not event kinds (ADR 0020, "What earns a
  kind"): the item decides for itself. A class may override them.
  - **Rules are config functions.** `socket.insert_rules` and
    `socket.remove_rules` in `game/config/socket.lua` are tables of
    functions keyed by id, merged by layer with `Config.merge_by_id` and run
    in id order, so a kit's rule and the game's both run. Each gets the
    item, the thing (or the index) and the actor. It returns `nil` to
    allow, or a sentence to refuse (a missing tool), and may name a cost (a
    fee, the loss of the inserted thing) that the method then takes. A
    refusal is one sentence.
  - **One write keeps the sockets sound.** Both methods end in
    `Socket.set(item, index, thing)`, the only code that changes
    `_sockets`. It refuses a wrong kind, an index past the item's sockets,
    a full socket on insert, and a thing that is already fitted, then moves
    the thing and writes once. An override that skips its parent cannot
    fill a socket twice or past the count, because there is no other way to
    write `_sockets`.
  - After the write, `Socket.set` calls `Gear.changed(who)` for the wearer,
    because a fit or an unfit can change the sources (ADR 0028). It sends
    the `gear_change` notice.
- **Removing** is free by default: the thing comes back whole. A game may
  make it costly or destructive with a remove rule. That is its choice. The
  default is the friendly one, because a player who cannot undo a mistake
  cannot learn, and the inventory is not always visible.
- A socketed item keeps its sockets through **repair** (ADR 0022).
- The commands are `fit` and `unfit`, as words from `texts` (ADR 0027). A
  cyberpunk game may say `install`. They ask which with `Menu.pick`.

### What a fitted thing does

A fitted thing is a **source** (ADR 0028), after its carrier. Its `grants`
and `hooks` work like those of any worn item. So:

- They act **only while the carrier is a source**: equipped (worn, or held
  in a `grip` slot, ADR 0048), and not excluded, for example **not broken**
  (ADR 0022). A broken carrier makes its fitted
  things inactive. That needs no rule of its own here.
- A fitted thing that lists a tick hook gives the wearer a tick (ADR 0028).
- Lode holds no hook text here. The mechanism is ADR 0028.

### Sets

A **set** is one file, `game/sets/<id>.lua`, in the style of `room { }`
(ADR 0007):

    return set {
      name   = "the smith's regalia",
      pieces = { "items/smith_apron", "items/smith_gloves",
                 "items/smith_hammer" },
      bonuses = {
        [2] = { grants = { forge_touch = true } },
        [3] = { hooks = { "living_damage.smith_ward" },
                grants = { heat_proof = true } },
      },
    }

- The id is the file name. A file that returns `false` removes a shipped set.
- **Sets are declared in set files only.** `pieces` is a list of item
  classes. An item does not name a set.
- A **bonus** is a source (ADR 0028) with the same fields, `grants` and
  `hooks`. Lode reads nothing else. A bonus can do anything that a grant or a
  carried hook can do.
- **The count is computed on demand.** For a living, it is the number of
  different pieces of the set in `Gear.sources(who)` (ADR 0028), memoized for
  one event. It is **not stored** and there is **no `set_change` event**. A
  bonus at `k` applies when the count is `k` or more. The gain or loss of an
  effect is reported by `gear_change` (ADR 0028).
- "Wears or holds" means the piece is **equipped**: worn, or in a `grip`
  slot. A piece in a pack does not count.
- **A piece counts once**, whatever number of copies are worn.
- **A broken piece does not count** (ADR 0022), because it is not a source.
- A fitted thing counts as a piece if its class is listed in `pieces` and its
  carrier is a source. A lint notes it.
- **Examine** gives one short sentence: "The set: 2 of 3." Each bonus that the
  set has is one line in examine: "Two pieces: active." "Three pieces: not
  active." The effect text of each grant comes from `texts.effects`
  (ADR 0028). The item line says nothing of the set (ADR 0027).

### Economy and safety

- **No loop.** A fitted thing is not destroyed by removal by default. A game
  that makes removal destroy it adds a sink. One item is in one place, and
  `Socket.insert` moves it, so it cannot be in two sockets.
- **Salvage** returns fitted things whole (ADR 0025). The preview says so in
  one sentence.
- **A saved item whose fitted class is gone** follows **rule 4** of the
  object-model contract. `World:rebuild` raises for the child, the parent is
  wiped, and the parent's node is put in `lost`. The loss is logged once. It
  is not returned to the owner, because the parent cannot be restored. `lost`
  keeps only 50, so a game that removes a fitted class must migrate first.
- Metrics use one name, `socket{event}` (ADR 0027), with a fixed `event`
  label: `insert`, `remove` and `refused`. No item, kind or set id is a label.

### Tooling

`Socket.lint()` and `Set.lint()` are registered with `Lint.register`. They
report: a `sockets` kind that no item fits; an item with `socket` for a kind
that no item has a socket for; a fitted thing with no `persist = true`; a set
with a piece that does not exist; a set with a bonus at `k` greater than its
pieces; a set whose two pieces are the same class; a set bonus with no
`grants` and no `hooks`; a `hooks` name that does not exist; an item with both
`stack` and `sockets` (ADR 0023); and a fitted thing that is also a set piece,
as a note.

### The optional kit

`lode/kits/fantasy/` ships sample socket kinds (`gem`, `rune`) and one sample
set, so an author can read a working one. A game names the kit once in
`game/config/kits.lua` (ADR 0027). A cyberpunk game writes `chip` and `mod`,
a science-fiction game `module`, and Lode does not care. Lode's own code, help
text and messages say "fitted thing" and "socket", never "gem": the words come
from the game's `texts`. The test fixture kit (ADR 0027) uses chips and
modules.

## Consequences

- No driver change. The work is `lode/std/socket.lua`, `lode/util/sets.lua`,
  the `set { }` constructor, the `sockets` and `socket` item fields, the
  `insert` and `remove` methods with their rule tables, the `Socket.set`
  write, the commands `fit`,
  `unfit` and `sets`, a lint, a guide in `doc/lib/` and a builder help topic.
- **No change to rule L18.** Fitted things are children in `c`, which is
  already saved. We checked `world.lua` and `persistence.md`. The
  contract's table of reserved state keys gains `s._sockets`, as for
  `_cond` (ADR 0022).
- ADR 0028 is built first, or together. This ADR adds no event kind. Condition
  (0022) and stacks (0023) reach this ADR only through what they register with
  `Gear.exclude` (ADR 0028), so neither must exist.
- A game that writes no `sockets` and no set sees no change.
- Needs a lexlegis law with a model: insert and remove over many socket
  counts and kinds, a wrong kind, a full item, a plain move refused, a kit
  rule and a game rule that both run, an override that cannot overfill, the
  `_sockets` list saved and restored (and a `u` with no child), a holder
  with sockets whose contents list skips fitted things, an insert
  from a stack, a thing in two places, a set count with copies, a broken piece,
  a broken carrier, a piece removed during a fight, a login recompute, and a
  saved item whose fitted class is gone (the parent goes to `lost`). Checked
  with mutation tests through `scripts/capped`.
- Accessibility: one short sentence each on examine, nothing on the line, and
  the same order each time.

## Not decided here

- **Enchanting and rerolling** an item (ADR 0021 names grades; affixes are
  not modelled). It needs its own ADR.
- **Upgrading a fitted thing** (combine three of a kind to make a better
  one, flash a chip). A recipe (ADR 0024) can do it with `item` inputs.
- **Declaring a set from the item side,** `locked` sockets, `socket_grade`
  and `min_grade` for a set bonus. All are cut for the first version.
- **Set bonuses across a party.** A bonus that depends on who else is
  present is the game's. A hook can read the room.
- **Socket limits by level,** and sockets that a player adds to an item.
  `sockets` is class data and is not saved, so adding one to one copy would
  need a saved count for each copy. Lode ships no field and no rule.
- **A fitted thing that names a set** by its own file. Sets are set files
  only.
