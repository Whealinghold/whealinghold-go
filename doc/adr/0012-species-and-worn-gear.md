# ADR 0012: Species, tags and worn gear in `std`

Amended by ADR 0050 (proposed): `sight` and `notice`, below. Amended by ADR
0053 (proposed): a species may set an optional `voice`, an opaque id composed
like `tags` and never read by `std`.

Status: built. Guides: `doc/lib/species.md` and
`doc/lib/slots.md`. Contract: `doc/contracts/object-model.md` (L18).

## Context

Builders need creatures with different bodies (a centaur, a robot) and items
that cover parts of a body. The old `monsters.doc` bundled body, flavour and
tags into order-dependent calls (`set_race`, `add_slot`, `add_physiology`).
Wheal must work for fantasy, science fiction and anything else, and
`conventions.md` says `std` owns relationships and events, not quantities or
rules of play.

## Decision

- **Species is a `std` concept. The body is a lib detail.** A builder picks a
  species by name, or writes an inline table (an anonymous species). The list
  of slots is derived from it. Players and NPCs share species.
- **Three parts, kept apart.** Body shape (slots) is the only part `std`
  understands. Flavour (stats, size, powers) is an opaque `game` table that
  `std` carries and never reads. Tags are opaque strings.
- **Tags are opaque.** `std` stores and asks (`has_tag`), and gives them no
  meaning. A game may list its tags in config to catch typos. Without a list
  any tag is allowed.
- **Slots are a relationship `std` may own.** "Which item covers which part of
  whom" is identity and containment, not a quantity. Armour values, fit and
  damage stay in the game, behind the hooks `can_wear`, `can_remove`,
  `on_wear` and `on_remove`.
- **State lives on the item.** Worn state is a list of slot ids on the item.
  It is saved in the item's node as `w`, so it follows the item and cannot
  disagree with the inventory. It is only meaningful while the item is in the
  wearer's own inventory, and every move clears it.
- **Layers.** An ordered list of layers (default `under`, `base`, `outer`).
  A slot holds one item per layer. A bare kind means the default layer.
- **First free slots, in body order.** Wearing is all or nothing and the
  failure names the blocker. Removal frees all slots at once. An inner layer
  cannot come off under an outer one.
- **Genre neutrality.** Kinds, layers and tags are opaque strings. The shipped
  vocabulary is generic anatomy. Genre content lives in `game/` or in example
  packs, never in `std` code. A test scans `std` and `util` for a banned-word
  list, and a non-fantasy fixture runs through the same tests as the fantasy
  one.
- **Amendment (ADR 0050): sight and notice.** A species may set `sight`
  (`{ from, to }`, whole numbers in -100..100) and `notice` (0 to 100). They
  are read by `Living:sight()` and `Living:notice()`, and `std` compares no
  quantity with a stat.
- **Player species is saved by name only.** The record `player/<name>` gains
  `species`. The resolved body is rebuilt from it at login.

## Consequences

- Two saved formats grow an optional key: the item node (`w`) and the player
  record (`species`). Old documents load unchanged.
- **Rollback is lossy, and we say so.** Code from before this change ignores
  `w` and `species`. The next save by that older code writes records without
  them. Worn state and the player's species are then lost for good: players
  find their gear in the pack, unworn, with no species. No item is lost.
- An unknown or broken species at run time gives the empty species (no body),
  is logged once, and never refuses a login. Worn items stay in the pack.
- `std` gains a small species resolver, a wearing trait on `Living`, and a
  `covers` grammar. The `level` field in the `npc` schema already breaks the
  "no quantities" rule. It is not fixed here and should be raised separately.

## Deferred

- O1: choosing slots by hand (`wear boots on foreleg_l`).
- O2: where a new character gets a species. There is no character creation
  hook yet. This is a product and accounts decision and needs its own ADR.
  Until then a player has the configured default species, which is empty.
- Losing a slot at run time, in memory only, for a monster (ADR 0041).
- Tags that change at run time (a curse). A game can override `has_tag`.
- Per-slot layer narrowing in a species.
- NPC equipment loadouts (now ADR 0039), and auto-removing a worn item on
  drop (it is refused instead).
