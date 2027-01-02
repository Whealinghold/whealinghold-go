# Species and tags

Status: built (resolver, `Living` API, `npc.species`). Wearing is in `slots.md`.
Decision: `adr/0012-species-and-worn-gear.md`.
Builder help: `lib/lode/help/builder/species.md`. Wearing is in `slots.md`.

A species says what body a creature has and which tags it carries. A body is
a list of slots. The list is a lib detail: builders write species, not slots.

## Three parts, kept apart

1. **Body shape.** Counts of body parts by kind. The only part `std` reads.
2. **Flavour.** An opaque `game` table (size, powers). `std` carries it and
   never reads it.
3. **Tags.** Opaque strings. `std` stores them and answers `has_tag`.

## The format

A species is a table, from `species { ... }` in `game/species/<name>.lua` or
an inline table on an NPC. Lode's own files are plain tables.

| Field | Meaning |
|---|---|
| `base` | Name of a species to start from. Optional. |
| `body` | List of `"kind"` or `"kind*N"`. Used when there is no base, or to replace the base's body. |
| `add`, `remove` | Same entry form. Counts to add or take away. |
| `tags` | Tags to add. |
| `remove_tags` | Tags of the base to drop. |
| `voice` | Voice id (ADR 0053, proposed). Opaque to `std`, inherited from the base, and a new value replaces it. Optional. |
| `game` | Plain data: strings, numbers, booleans and tables of them. Depth at most 4, at most 64 entries. Never objects or functions. |

## Composition rules

- Count parts by kind. Start from the base's counts, apply `add`, then
  `remove`. A count below zero is an error.
- Then number the slots `kind1 .. kindN`, in a stable order: the base's kinds
  first, then new kinds in the order added.
- Tags are the base's tags, plus `tags`, minus `remove_tags`.
- A base chain is at most 4 deep. A cycle is an error.
- Caps: 64 slots, 16 tags of at most 24 characters (`^[a-z][a-z0-9_ -]*$`),
  at most 32 entries in a parts list, N from 1 to 16.
- An inline table is the same table with no name. Inline species on an NPC are
  never saved. NPCs are rebuilt from source.

## Where species live

- `lode/species/<name>.lua`: shipped. `humanoid`, `quadruped`, `serpentine`,
  `avian` and `insectoid`. Body shapes only: no stats, no tags.
- `game/species/<name>.lua`: the game's. A game species may not reuse a Lode
  name (ADR 0011: a game cannot shadow a Lode file).
- A name matches `^[a-z][a-z0-9_]{0,31}$` before it becomes a path.

## Worked examples

Centaur: a humanoid with four legs and no arms.

```lua
return species {
  base   = "humanoid",
  remove = { "leg*2", "foot*2", "arm*2" },
  add    = { "leg*4", "foot*4" },
  tags   = { "quadruped" },
  game   = { size = "large" },
}
```

Cyborg: two implant sockets and a tag. The kind `implant` is added to the
kind list in `game/config/slots.lua` (see `slots.md`).

```lua
return species { base = "humanoid", add = { "implant*2" },
                 tags = { "synthetic" } }
```

Inline monster on an NPC: a winged humanoid with no arms.

```lua
species = { base = "humanoid", add = { "wing*2", "tail" },
            remove = { "arm*2" } }
```

## Tags

`lode/defaults/tags.lua` ships `{ list = nil }`: any tag is allowed. A game
that sets `list` in `game/config/tags.lua` gets an error with a "did you
mean" hint for an unknown tag. Genre words such as "undead" or "synthetic"
belong to the game, never to `std`.

## Code

- `lode/util/species.lua`: `resolve(spec)` gives `{ body, tags, game }` or
  `nil, message`. `check(spec)` checks the shape only. Neither raises.
- `lode/species/*.lua`: plain tables, because the master gives files under
  its lib directories no constructors.
- `species { }` (game files) is `check` and returns the table. Bases are
  looked up at use, not at load.
- `npc.species` is resolved when the NPC file loads, so a typo is an error
  there. The "did you mean" hint knows the Lode names only: no efun lists
  `game/species/`.
- `Npc:create` calls `set_species` with the class field.

## The `Living` API

`set_species(spec)` takes a name or an inline table. `species_name()`,
`body()`, `has_tag(t)`, `tags()` and `species_game()` read the result. A
broken or missing species gives the empty species and one log line.
`body()` returns a list of `{ id, kind }`: read it, do not change it. With no
species set, a living gets `default_species` from `slots` config, else none.

## Players

Only the species name is saved, in `player/<name>` as `species`. It is read
again at login and re-validated. Where a new character first gets a species
is open (ADR 0012, O2): the game calls `player:set_species(name)`.

## Genre neutrality

No genre words in `std` code. Kinds, layers and tags are opaque strings. A
test scans `lib/lode/std/`, `lib/lode/util/` and the shipped slot and tag
defaults for a banned-word list. Every test also runs on a non-fantasy
fixture (the cyborg).
