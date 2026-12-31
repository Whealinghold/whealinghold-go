# Species and tags

A species says what body a creature has and which tags it carries. Players
and NPCs use the same species. You never write body slots by hand: you pick a
species, or you compose one.

## Pick a species

```lua
return npc {
  name    = "scout",
  ids     = { "scout" },
  desc    = "A scout, watching the road.",
  species = "centaur",
}
```

## Compose one on the spot

A table works like a species with no name. Start from a base, then add and
remove parts:

```lua
species = {
  base   = "humanoid",
  add    = { "wing*2", "tail" },
  remove = { "arm*2" },
}
```

## Define a species for your game

Put a file in `game/species/<name>.lua`. The name is lower case letters,
digits and `_`, up to 32 characters, starting with a letter.

```lua
-- game/species/centaur.lua
return species {
  base   = "humanoid",
  remove = { "leg*2", "foot*2" },
  add    = { "leg*4", "foot*4" },
  tags   = { "quadruped" },
  game   = { size = "large" },
}
```

| Field | Meaning |
|---|---|
| `base` | A species to start from (optional). |
| `body` | A full parts list, instead of or replacing the base's. |
| `add`, `remove` | Parts to add or take away: `"leg"` or `"leg*4"`. |
| `tags` | Tags to add. |
| `remove_tags` | Tags of the base to drop. |
| `game` | Your own plain data. Lode carries it and never reads it. |

## How parts add up

Parts are counted by kind. Lode starts from the base, adds, then removes. A
count that would go below zero is an error. Slots are then numbered:
`leg1`, `leg2`, and so on. A kind is a body part such as `head`, `arm` or
`foot`. See `help slots` for the list and for what a creature can wear.

## Bases Lode ships

`humanoid`, `quadruped`, `serpentine`, `avian` and `insectoid`. They give a
body shape and nothing else: no stats and no tags. Your game species can use
any of them as a `base`. A game species may not reuse the name of a Lode one.

## Tags

A tag is a word such as `undead` or `synthetic`. Lode gives tags no meaning.
Your own code decides what a tag does and asks with `who:has_tag("undead")`.
Tags and `game` data belong to the species, so every creature of that species
has them.

To catch typos, list your tags in `game/config/tags.lua`:

```lua
return { list = { "undead", "synthetic", "quadruped" } }
```

Without a list, any tag is accepted.

## Any genre

Nothing in Lode assumes fantasy. For a science fiction game, add the kinds
and layers you need in `game/config/slots.lua` (see `help slots`) and write
species such as this one:

```lua
-- game/species/cyborg.lua
return species {
  base = "humanoid",
  add  = { "implant*2" },
  tags = { "synthetic" },
}
```

## Players

A character's species name is saved with the character. How a new character
gets a species is up to your game: call `player:set_species("name")`. A player
with no species has no body parts and cannot wear anything.

## Limits and errors

- At most 64 body slots, 16 tags and a base chain 4 deep. A base that loops
  back to itself is an error.
- A typo in `species` is caught when the file loads, with a "did you mean"
  hint, as for other fields (`help errors`). The hint knows the Lode names
  only, not the species in your `game/species/`.
- If a saved species is gone, the creature gets no body and a log line is
  written. Nobody is locked out, and worn items stay in the pack.

See `doc/lib/species.md`.
