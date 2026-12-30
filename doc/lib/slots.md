# Slots and worn items

Status: built (`lode/std/wearer.lua`, the `covers` and `game` item fields,
the verbs).
Decision: `adr/0012-species-and-worn-gear.md`.
Builder help: `lib/lode/help/builder/slots.md`. Species: `species.md`.

A body is a list of slots, each with a kind (`head`, `foot`, ...). An item
says which slots and layers it covers. `std` does the bookkeeping. The game
decides what wearing means.

## Vocabulary

Config files `lode/defaults/slots.lua` and `game/config/slots.lua` (a game key
replaces the whole value, so a game that adds a kind gives the full list):

| Key | Shipped value |
|---|---|
| `kinds` | head, face, eye, ear, horn, neck, torso, back, shoulder, waist, wing, tail, arm, wrist, hand, finger, leg, foot, grip |
| `layers` | `under`, `base`, `outer`, from the skin outwards |
| `default_layer` | `base` |
| `default_species` | none |

Kinds and layers are opaque strings. An unknown one in `covers` or a species
is an error with a suggestion.

A kind is a short lower-case word: it matches `^[a-z][a-z0-9_]{0,23}$` and does
not end in a digit. Slot ids are the kind and a number (`foot1`, `foot2`), so
this keeps ids unique and saveable. A bad kind in the config is an error that
names it, and every `covers` and species parse fails until it is fixed.

## The `covers` grammar

`covers` is a list of strings, `kind[@layer][*N|*all][?]`.

| Part | Meaning |
|---|---|
| `kind` | Required. A known kind. |
| `@layer` | A known layer. Default: `default_layer`. |
| `*N` | N slots, a whole number from 1 to 16. Default 1. |
| `*all` | Every slot of that kind the body has, at least one. Excludes `*N`. |
| `?` | Optional: skipped if the body has no slot of that kind. If it has one, the part is required like any other. |

Rules: at most 8 parts, at least one part without `?`, no repeated kind and
layer pair. `covers` goes through the existing `strings` shape check plus one
new prelude check, `covers`. The class keeps the raw strings and the wearing
code parses them when needed.

## Wearing

- `wear(item)`: the item must be carried and have `covers`. For each required
  part take the first free (slot, layer) in body order. All or nothing. Then
  `can_wear(item, slots)`, then the item's `worn` list is set, then `on_wear`.
  Hooks get copies of the slot list: editing it changes nothing.
- `unwear(item)`: `can_remove(item)` first. The default refuses while a higher
  layer covers any of the item's slots. Then clear `worn` and call
  `on_remove`. All slots free at once.
- A worn item cannot be released (dropped or given): "Take it off first."
- Hooks have dull defaults and run through `lode/util/hooks.lua`: a raising
  or slow `can_*` hook refuses, a failing `on_*` hook is logged. Nothing is
  left half worn.
- Worn state is only meaningful while the item is in the wearer's own
  inventory. Every move clears it. The wearing code trusts nothing in `worn`:
  unknown slot ids and a (slot, layer) claimed twice are ignored and logged.
- If the species changes, items whose slots no longer exist are unworn and
  stay in the pack.

Failure messages name the blocker, for example "Your torso is already covered
by your breastplate." and "You have no arms to wear that on." Names reach
players through `escape()`.

## Saved form

Contract: `contracts/object-model.md`, rule L18. A persistent item's node is
`{p, u, s, c, w}`. `w` is a list of at most 512 slot id strings, written only
when the holder is a living thing. A worn list that cannot be saved (too long,
or a bad id) is dropped and logged once with the object name. On rebuild a bad
`w` is ignored and the item is still restored. The `player/<name>` record
gains `species`. Items without `persist = true` are gone at logout, worn or
not.

## Code

- `lode/std/wearer.lua`: the trait `Living` uses (`traits.md`). Methods:
  `wearing()` (list of `{item, slots, cover}`, `cover` being `{id, layer}`
  pairs), `plan(item)` (slot ids, or `nil, reason`), `wear(item)`,
  `unwear(item)`, `release(what, to)` (refuses a worn item) and
  `refresh_body()` (called by `set_species`). `equipment()` lists what is
  worn as sentences, slots and layers in words. Each returns `true, text` or
  `false, reason`. `worn` keeps ids in the order of the covers parts, and an
  id repeats when two layers of one slot are covered.
- `lode/cmds/cmd.lua`: the verbs `wear <item>`, `remove <item>` and
  `equipment` (alone; `equipment now` is chat). They act on your own pack.
- `item { }` takes `covers` (checked by the prelude with `parse_covers`) and
  `game` (plain data, never read by `std`).
- Hooks on the wearer: `can_wear`, `can_remove`, `on_wear`, `on_remove`. The
  default `can_remove` is the layer check. A hook that raises or answers
  anything but `true` or a string refuses (`can_*`) or is logged (`on_*`).
  A hook that never returns ends the whole apply, and `worn` is not yet set.
- `Object:move` clears `worn` on every move, so a builder's own `on_moved`
  cannot leave it set.
- `lode/util/hooks.lua`: `ask` and `notify`, shared with `Object:move`.
- A forged or stale `worn` is cleared and logged when it is next scanned.
- Tests: `driver/internal/vm/luart/slots_test.go`.

## Not here

Armour values, "does it fit a centaur", sizes and resistances are game rules,
reached through the hooks and the opaque `game` table on the item. Choosing
slots by hand is deferred (ADR 0012, O1).
