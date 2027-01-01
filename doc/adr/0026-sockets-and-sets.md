# ADR 0026: Sockets and sets

Status: proposed. Nothing is built. Owner: Andy.

## Context

The owner decided that **sockets and sets must be supported**. Both are
common in RPGs:

- A **socket** is a slot in an item that holds another item: a gem or a rune in
  fantasy, a chip or a module in science fiction, a cyberware mod in
  cyberpunk. Some games let a player put one in and take it out.
- A **set** is a group of items. Wearing several of them gives a bonus that
  the pieces do not give alone.
- Some games also let a player **enchant** or **reroll** an item. That is
  outside this ADR.

Facts we checked:

- ADR 0012 gives items **covers, slots and layers**. A socket is not a body
  slot. It is a place on an item, so it is a separate thing.
- ADR 0020 gives the event pipeline. Stats and bonuses go through it, so a
  socket or a set bonus is a **hook**, not a new rule in `std`.
- ADR 0021 gives grades and ADR 0022 gives condition. A broken item counts
  for zero stats (ADR 0022). That must also hold for its sockets and for a set.
- ADR 0023 gives stacks. A socketed thing is one item, never a stack of many.
- ADR 0025 (salvage) must return socketed items whole.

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
- A thing that goes in a socket is an item with `socket = "<kind>"` (or a
  list of kinds, if one item fits several). Its file may also set
  `socket_grade` and a `game` table. Lode reads no other field.
- The items in the sockets are **contained by the item** and saved in its
  node, as the item's contents are saved (contract rule L18).
- A socketed item is **one inventory line**, with the count of filled sockets
  after the name: "a long sword, grade fine, 1 of 2 sockets filled".
- `Socket.insert(item, thing)` and `Socket.remove(item, index)` are the
  calls. Each goes through an event:
  - `socket_insert` and `socket_remove`, with the stages of ADR 0020.
    `modify` hooks may refuse (a wrong grade, a locked socket, a missing
    tool) and may add a cost (a fee, the loss of the inserted thing).
  - `apply` writes the change.
- **Removing** is free by default: the thing comes back whole. A game may
  make it costly or destructive in a `modify` hook. That is its choice. The
  default is the friendly one, because a player who cannot undo a mistake
  cannot learn, and the inventory is not always visible.
- A socketed item keeps its sockets through **repair** (ADR 0022), and a
  **stack** has none (it is not one item).

### What a socketed thing does

Lode does not decide what a fitted thing does. A socketed thing **adds to the
pipeline** through the same hooks as any item (ADR 0020). The item's own
`hooks` run, and so do the hooks of each socketed thing, in socket order.

- The hooks of a socketed thing run **only while the carrier item is
  worn**, in the same way the carrier's own hooks do. They are part of the
  carrier, not of the living. So the rule "a broken item counts for zero
  stats" (ADR 0022) covers the socketed thing too. It does not need its own.
- The same rule applies to a set bonus (below).
- A `sockets` entry that is locked (a `locked = true` flag on the item's
  entry) cannot take or give a thing. The game sets it.

### Sets

A **set** is one file, `game/sets/<id>.lua`, in the style of `room { }`
(ADR 0007):

    return set {
      name   = "the smith's regalia",
      pieces = { "items/smith_apron", "items/smith_gloves",
                 "items/smith_hammer" },
      bonuses = {
        [2] = { hooks = "sets/smith_2" },
        [3] = { hooks = "sets/smith_3" },
      },
    }

- The id is the file name. A file that returns `false` removes a shipped set.
- `pieces` is a list of item classes. An item may set `set = "<id>"` in its
  own file instead, so an author can declare a set from the item side. The
  two ways are merged by id.
- A set **counts** as active when a living **wears or holds** at least `k`
  different pieces of it. A `bonuses` entry at `k` applies when the count is
  `k` or more. (A piece counts once, whatever number of copies are worn.)
- A piece that is **broken** (ADR 0022) counts as not worn for the set.
  A broken item gives nothing, and it does not complete a set.
- A bonus is a hook file, as for any item. Lode reads no bonus field, so a
  bonus is anything a hook can do: a stat, a resist, a new word, a new
  event. The hooks run through the pipeline at their stage.
- A set has one **count line**: "the smith's regalia, 2 of 3." It appears
  on the item line of each piece (one short phrase, not a list of bonuses)
  and in full on examine, where each bonus is a line: "Two pieces: ...
  Three pieces: ...". Inactive bonuses are said as such: "Three pieces: not
  active." A screen reader hears the count first.
- A set bonus is **recomputed by an event**, not each round: `set_change`,
  emitted when a piece is worn or removed, breaks, is repaired, or is
  socketed in a way that changes it. It goes through the pipeline. A hook at
  `modify` can refuse or alter it. `apply` is Lode's: it records the
  active bonuses on the living, in memory only, and never saves them.
  On login they are recomputed from what is worn. This keeps the saved data
  small and the bonus always true.
- A set may have a **grade** floor (`min_grade`) so that a bonus needs items
  of a grade or better. Lode reads it as a `modify` default.

### Sockets and sets together

- A fitted thing (gem, chip, module) **does not** count as a set piece
  unless its file sets `set` too. Then it counts as a piece of the set
  while its carrier is worn. This is allowed and is the game's choice, and a
  lint notes it.
- A set piece that is also salvaged (ADR 0025) gives a **warning** in the
  preview (ADR 0025), since it may end a set bonus.

### Economy and safety

- **No loop.** A socketed thing is not destroyed by removal by default. A
  game that makes removal destroy it adds a sink. A game that lets a player
  insert the same thing twice is a bug: one item is in one place, and
  `Socket.insert` moves it, so it cannot be in two sockets.
- Metrics, fixed labels only: `socket_insert`, `socket_remove`,
  `socket_refused` and `set_change`. No item, kind or set id is a label.
- The check on `saved` state: a socketed item whose inserted class no
  longer exists is **repaired on load** by returning the thing to the owner's
  inventory, and it is logged once. It is never destroyed silently.

### Tooling

`Socket.lint()` and `Set.lint()` are registered with `Lint.register`. They
report: a `sockets` kind that no item fits; an item with `socket` for a kind
that no item has a socket for; a set with a piece that does not exist; a set
with a bonus at `k` greater than its pieces; a set whose two pieces are the
same class; a set bonus with no hook file; an item with both `stack` and
`sockets` (ADR 0023); and a fitted thing that names a set.

### The optional kit

`lode/kits/fantasy/` ships sample socket kinds (`gem`, `rune`) and one sample
set, so an author can read a working one. A game opts in with `kit =
"fantasy"`. A cyberpunk game writes `chip` and `mod`, a science-fiction game
`module`, and Lode does not care. Lode's own code, help text and messages say
"fitted" and "socket", never "gem": the word comes from the game's `texts`.

## Consequences

- No driver change. The work is `lode/std/socket.lua`, `lode/util/sets.lua`,
  the `set { }` constructor, the `sockets`, `socket` and `set` item fields,
  the `socket_*` and `set_change` event kinds, the saved contents of a
  socketed item, the commands `socket`, `unsocket` and `sets`, a lint, a guide
  in `doc/lib/` and a builder help topic.
- **The object-model contract changes first** (rule L18: the contents of a
  socketed item, and the repair on load when a class is gone).
- ADRs 0020, 0021, 0022 and 0023 are built first, or together.
- A game that writes no `sockets` and no set sees no change.
- Needs a lexlegis law with a model: insert and remove over many socket
  counts and kinds, a wrong kind, a locked socket, a full item, a thing in
  two places, a set count with copies, a broken piece, a piece removed
  during a fight, a login recompute, and a saved item whose class is gone.
  Checked with mutation tests through `scripts/capped`.
- Accessibility: the count first, one short phrase on the line, detail on
  examine, and the same order each time.

## Not decided here

- **Enchanting and rerolling** an item (ADR 0021 names grades; affixes are
  not modelled). It needs its own ADR.
- **Upgrading a fitted thing** (combine three of a kind to make a better
  one, cut a gem, flash a chip). A recipe (ADR 0024) can do it with `item`
  inputs.
- **Set bonuses across a party.** A bonus that depends on who else is
  present is the game's. A hook can read the room.
- **Socket limits by level,** and sockets that a player adds to an item.
  A hook may add to `sockets` of an instance. Lode ships no rule.
- **Where a piece counts** when it is held and not worn (a shield in a hand
  against a shield on a back). A set counts worn and held pieces, and a
  game may narrow that in a hook.
