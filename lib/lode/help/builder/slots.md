# Slots and worn items

An item that can be worn says which body parts it covers. Lode keeps track of
what is worn where. Your game decides what that means for play.

## Make a wearable item

```lua
-- game/domains/town/items/helm.lua
return item {
  name   = "iron helm",
  ids    = { "helm", "iron helm" },
  desc   = "A dented iron helm.",
  covers = { "head" },
  persist = true,
  game   = { armour = 2 },
}
```

`game` is your own plain data. Lode carries it and never reads it, so armour
values, weight classes and fit rules are yours.

## What `covers` accepts

Each entry names a part of the body. Add a layer, a count, or both.

| Entry | Meaning |
|---|---|
| `"head"` | One head slot, on the `base` layer. |
| `"torso@outer"` | One torso slot, on the `outer` layer (a cloak). |
| `"foot*2"` | Two foot slots (a pair of boots). |
| `"leg@base*4"` | Four leg slots (barding). |
| `"foot*all"` | Every foot slot the body has, at least one. |
| `"arm?"` | An arm slot, only if the body has arms. |
| `"arm*2?"` | Two arm slots, only if the body has arms. |

Full plate for any body:

```lua
covers = { "torso", "leg*2", "arm*2?" }
```

An item needs at least one part that is not marked with `?`. Write at most 8
entries. A count is 1 to 16.

## Parts and layers

Lode ships these kinds: `head`, `face`, `eye`, `ear`, `horn`, `neck`,
`torso`, `back`, `shoulder`, `waist`, `wing`, `tail`, `arm`, `wrist`, `hand`,
`finger`, `leg`, `foot` and `grip`. A species decides which a creature has
(`help species`). A centaur has four legs and no arms.

A slot holds one item on each layer. The layers are `under`, `base` and
`outer`, from the skin outwards. A bare kind means `base`. A cloak on `outer`
and a breastplate on `base` can share a torso.

To add your own kinds or layers, set them in `game/config/slots.lua`. Give the
whole list, because your value replaces Lode's:

```lua
return {
  kinds  = { "head", "torso", "arm", "hand", "leg", "foot", "implant" },
  layers = { "skin", "suit", "armour", "overlay" },
  default_layer = "suit",
}
```

A kind or layer that is not in the list is an error with a "did you mean"
hint, so a typo like `"hnad"` is caught when the file loads.

A kind is a short lower-case word: it matches `^[a-z][a-z0-9_]{0,23}$` and does
not end in a digit. Slot ids are the kind and a number (`foot1`, `foot2`), so
this keeps ids unique and saveable. A bad kind is an error that names it.

## What happens when a player wears something

- It is all or nothing. If any part cannot be filled, nothing is worn and the
  message says what is in the way.
- Lode takes the first free slots, in the order of the body.
- An outer layer must come off first. A player cannot take off a breastplate
  while a cloak covers the same slot.
- A worn item cannot be dropped. It must be taken off first.
- Players use `wear`, `remove` and `equipment`.

## Rules that are yours

Lode checks only whether the slots are there and free. Whether a plate fits a
centaur is your rule. Your game code can add checks and reactions on the
wearer: `can_wear(item, slots)`, `can_remove(item)`, `on_wear(item, slots)`
and `on_remove(item)`. A check that fails or raises refuses the action and
changes nothing.

## Saving

Worn state is saved for items that have `persist = true`, with the character
or the floor they sit on (`help saving`). An item without `persist` is gone
when the player logs out, as for any item. If the species changes or the
body no longer has the slot, the item stays in the pack, unworn.

See `doc/lib/slots.md`.
