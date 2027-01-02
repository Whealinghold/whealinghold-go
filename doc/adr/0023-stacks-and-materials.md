# ADR 0023: Stacks and materials

Status: proposed. Nothing is built. Owner: Andy.

Revised after the design review of ADRs 0015 to 0026.

## Context

Crafting and salvage (ADRs 0024 and 0025) need two things Lode does not
have: items that come in **stacks** (fifty arrows, twelve units of iron), and
**materials** with properties. The owner decided:

- A material property is a **number that maps to a named band** for display.
  The number is for rules. The band word is what a player reads and hears.
- Stacks of ammunition have no condition (ADR 0022).

Facts we checked:

- Items are objects. A persistent item keeps its place and its plain state in
  a saved node. Children `c` are already saved for any persistent container,
  and `s` (4 KiB) carries plain state. We read `daemons/world.lua` and
  `doc/driver/persistence.md`: a count, the numbers and a `made` table fit in
  `s`, so **rule L18 needs no edit** for this ADR.
- `Object:move` (`std/object.lua`) calls `on_moved` after the move, and
  `Living:take` (`living.lua`) then uses the moved object. A merge that
  destroys the object inside `move` would make that caller raise. So a merge
  cannot live inside `move`.
- `take` and `drop` match one word only. There is no quantity grammar.
  ADR 0047 adds `give` and ADR 0048 adds `put`.
- `World:rebuild` calls `move_object` directly, so it never merges.
- `std` owns relationships and events. The game owns quantities
  (`doc/lib/conventions.md`). Which materials exist, and what a property
  means, are content. Lode must serve fantasy, science fiction and cyberpunk,
  so it ships no material and no property name.
- Grades (ADR 0021) and condition (ADR 0022) already use one pattern: ids in a
  config table, a number, bands that give a word, and overrides by id with
  `Config.merge_by_id`. ADR 0027 adds kits as one layer. This ADR reuses both.
- The lib runs on Lua 5.1. Numbers are doubles, so rules cut with
  `math.floor` to stay whole.
- Design sources agree that quality should come from material *properties*,
  not one flat tier. Mortal Online takes output quality from the properties of
  its materials.

## Decision

### Stacks

- An item file may set `stack = { max = 99 }`. Such an item is a **stack**:
  one object with a `count` from 1 to `max`.
- Two stacks **merge** when they have the same class, the same material,
  **exactly equal property numbers** (see "Quality travels with the stack")
  and **equal saved state**. Saved state is everything the stack saves in
  `s` apart from its count and numbers: Lode's reserved keys and the
  author's own `save_state()` data. If any of it differs, the merge is
  refused. So `portions_left` of a started consumable (ADR 0049), `lit`
  (ADR 0050) and the `origin` of a stamped drop (ADR 0055) keep stacks
  apart by this one rule, and a later key needs no change here.
  Merging fills the first stack up to `max`. Any rest stays as a second stack.
  `Stack.split(item, n)` makes a new stack of `n` from one.
- A stack is one line, built by `label(item)` (ADR 0027): "3 iron (fine)".
  The count comes first, and the band word of its quality comes last, so a
  listener hears the count first.
- **A stack has no condition.** Condition is per object (ADR 0022). An item
  with both `stack` and `durability` is an error in `just check-game`.
- **A stack is not a source** of effects (ADR 0028). When ADR 0028 is
  built, this ADR registers `Gear.exclude("stack", Stack.is)` at load, so
  `Gear` never reads a `stack` field. Lode never wears a stack. A game
  that wants ammunition uses `Stack.take(item, n)` to remove `n` and its
  own rule to fire them.
- **Saving.** A stack is one node. The count, the material id and its numbers
  go in the node's `s`. The merge key is computed, not saved. A material has
  at most 8 properties, so `s` stays far below 4 KiB.
- **Which stacks persist.** Object-model rule 8 holds: only a class with
  `persist = true` is saved. `lode/std/material` sets `persist = true`, so a
  unit of material in a pack survives a logout. A game's own stack file
  chooses for itself, as any item does. A spawned stack is not saved.
- **Loading.**
  - A saved count above `max` (the game lowered `max`) is **split into extra
    stacks** in the same holder. No unit is deleted. Extra stacks that do not
    fit under the 200-item cap follow rule 4 (below).
  - A saved count below 1, or not a whole number, is cut to 1 and logged.
  - A stack whose material id no longer exists follows **rule 4** of the
    object-model contract: the node goes to `lost` and the daemon logs it.
    `lost` keeps only 50, so a game that removes a material should migrate
    first.
- **The 200-item cap counts nested items.** A stack counts as one item, at any
  depth.
- **Split makes a new `u`.** A crash between two saves can duplicate a count.
  We accept that, as for any moved item, and say so here.

### Stack calls and where merging happens

- `Stack.new(material, count, properties)` creates a stack. It rounds every
  property down to a multiple of `step` (below). A count above `max` is
  returned as more stacks. Gathering, craft and salvage all use it.
- `Stack.place(stack, dest)` moves a stack into a holder `dest` and merges it
  into a matching stack there, if there is one. It **returns the survivor**:
  the stack that now holds the units. The caller must use the return value,
  because the argument may be destroyed.
- `Stack.merge(a, b)`, `Stack.split(item, n)`, `Stack.take(item, n)` and
  `Stack.count(who, class_or_material)`. A `count` of 0 destroys the stack.
- **`Object:move` is unchanged.** It never merges. The callers merge:
  `Living:take` (pick up), the craft and salvage `apply` steps, gathering
  code, and `World:rebuild`. Each calls `Stack.place` instead of `move` for a
  stack, and uses the survivor after. `World:rebuild` uses it so a stack
  restored beside an equal one merges on load.
- **Quantity grammar.** `get 3 iron` and `drop 3 iron` take `n` units: the
  command splits `n` off the stack first and moves the new stack. `get iron`
  takes the whole stack. A count above what is there gets one sentence: "There
  are only 2." `give` (ADR 0047) and `put` (ADR 0048) use the same split.

### Materials

A **material** is game data. One file each, in the style of `room { }`
(ADR 0007), `game/materials/<id>.lua`:

    -- game/materials/iron.lua
    return material {
      name       = "iron",
      properties = { hardness = 40, mass = 60 },
      quality    = "hardness",
      stack      = { max = 99 },
    }

- The id is the file name (`^[a-z][a-z0-9_]{0,31}$`). A file that returns
  `false` removes a shipped material of that id.
- `properties` is a table of property id to a **whole number from 0 to 100**,
  at most 8 of them. Lode reads no property by name. A game chooses
  `hardness`, `purity`, `conductivity`, whatever its genre needs. The number is
  the default for a fresh unit. The example says `mass`, not `weight`, because
  an item already has a `weight` field.
- `quality` names **the one property that stands for the material** on the
  line. It is required when a material has more than one property. The line
  shows the band of that property. It is not a mean: a heavy material is not
  a better one.
- A material makes a stack class of its own. A unit of material in a pack is a
  stack whose class is `lode/std/material` with a `material` field, so no
  author writes a stack file for each material. A game may still give a
  material a file of its own, with its own `desc` and hooks.
- **Lode ships no material.** The optional kit (below) ships a small fantasy
  set as a sample.

### Bands: numbers shown as words

A **band** maps a number to a word (ADR 0027 vocabulary). `from` is a number
from 0 to 100. `lode/defaults/materials.lua` ships an empty `bands` table. A
kit or a game fills it, merged by id:

    bands = {
      low      = { name = "poor",   from = 0  },
      middling = { name = "fair",   from = 25 },
      high     = { name = "fine",   from = 50 },
      peak     = { name = "superb", from = 75 },
    }

- The band of a number is the band with the highest `from` not above it.
- **Bands are for display only.** No rule reads a band. Rules read numbers.
- The line shows **one word**: the band of the material's `quality` property.
  So "3 iron (fine)". Examine gives each property: "Hardness: fine. Mass:
  superb." One short sentence, in a steady order (sorted by property id).
- The number is shown only when a player asks for it (`examine` with the
  exact figure, as for condition): "Hardness 62 of 100."
- **No bands is an error.** When any material exists and the bands table is
  empty, `just check-game` reports an error. A stack with no band word would
  hide its quality from a listener.

### Quality travels with the stack

The numbers matter, so a stack keeps its own. Gathering, salvage and crafting
may produce iron of different numbers.

- A stack's **merge key** is its class, its material, **the exact number of
  every property** and its saved state (above). Two stacks merge only when
  all numbers are equal.
- **Lode never averages.** A merge joins equal things, so nothing drifts and
  no number is invented.
- To keep stacks few, every craft, salvage and gather output is **rounded down
  to a multiple of `step`**. `step` is a config value, `materials.step`,
  default 5. So outputs fall on 0, 5, 10, and two batches often match. A game
  that wants finer batches sets `step = 1` and accepts more stacks. A material
  default that is not a multiple of `step` is a lint warning.

### Composition: what an item is made of

An item file may list `made_of`, whole units of each material:

    made_of = { iron = 3, leather = 1 }

- This is the default for an item found in the world, at each material's
  default numbers. A **crafted** item also records what was used in its
  state (`made`, saved in `s`), so salvage (ADR 0025) can return it.
- **The shape of `made`.** One entry for each material input, in recipe
  order: `{ material = "iron", count = 3, properties = { hardness = 55,
  mass = 60 } }`. The properties are the numbers of the units used: the
  mean over the units taken for that input, cut with `math.floor`, then
  rounded down to `step`. This is a record of a craft, not a merge, so the
  rule "Lode never averages" (below) is not broken. It is never one table
  for the whole item. The crafted item's own quality is a separate saved
  number, `quality` (ADR 0024), computed from `made`.
- `made_of` ids must be known materials. An unknown id is an error in
  `just check-game` with a did-you-mean hint.
- An item with no `made_of` has no composition and cannot be salvaged into
  materials.
- Composition is data for rules. The Lode code that reads it is the craft and
  salvage modules.

### Events

- **No event kind in v1.** A merge or a split is not a decision a game should
  veto, so nothing is refusable.
- No event for gathering. Gathering is the game's. It creates stacks with
  `Stack.new(material, count, properties)`.

### The optional kit

`lode/kits/fantasy/materials/` ships a sample of materials, and
`lode/kits/fantasy/config/materials.lua` ships the four bands above. A game
names the kit once in `game/config/kits.lua` (ADR 0027). A science-fiction or
cyberpunk game writes its own materials (`polymer`, `circuitry`, `alloy`) and
bands, and Lode does not care.

### Tooling

`Materials.lint()` is registered with `Lint.register("materials", fn)`. It
reports:

- **errors:** a property outside 0 to 100 or not a whole number; a band with
  no `name`; two bands with the same `from`; no band at `from = 0`; materials
  that exist with no bands; a `quality` that names no property; a material
  with more than one property and no `quality`; an item `made_of` a material
  that does not exist; a stack and `durability` together; a material with no
  `properties`; more than 8 properties;
- **warnings:** a default property that is not a multiple of `step`.

An unknown kit is reported by the kit layer (ADR 0027).

## Consequences

- No driver change. The work is `lode/std/stack.lua`, `lode/std/material.lua`,
  `lode/util/materials.lua`, the `material { }` constructor, the `stack`,
  `made_of` and `made` item fields, the `Gear.exclude` registration,
  `Stack.place` in `Living:take` and
  `World:rebuild`, the quantity grammar, a lint, a guide in `doc/lib/` and a
  builder help topic.
- **The object-model contract and persistence doc need no change.** The count,
  the numbers and `made` are plain state in `s`, and children are already
  saved in `c`.
- Every place that names an item uses `label()` (ADR 0027): pick up, drop,
  inventory, examine and the messages.
- A game with no `stack` and no `made_of` sees no change.
- Needs a lexlegis law with a model: merge and split over many counts and
  property numbers, merge only on exactly equal numbers and equal saved
  state, the rounding to
  `step`, the cut at `max`, `Stack.place` returning the survivor, a count at
  0, a saved count over `max` that splits, an unknown material going to
  `lost`, the quantity grammar, and the band of every number from 0 to 100.
  Checked with mutation tests through `scripts/capped`.
- Metrics use one name, `stack{event}`, with a fixed `event` label of `merge`,
  `split` and `destroyed` (ADR 0027). No material id is a label.
- Accessibility: the count first, one band word in a steady place, numbers
  only on request.

## Not decided here

- **Averaging on merge.** Lode never averages. A rule that blends batches is a
  game's choice.
- **Per-property band words,** such as `mass` reading "light" and "heavy".
- **Exact batches.** Some games want every gathered lot kept apart. `step = 1`
  gets close. A flag to force it is not decided.
- **Weight and capacity.** ADR 0047 gives item weight, a capacity gate and
  the rule for a part of a stack that does not fit.
- **Gathering.** Mining and harvesting are the game's. NPC drops are ADR
  0039, and a material file may carry an optional `level` there.
- **A material that is itself made of others,** such as an alloy. A recipe
  (ADR 0024) can make one, so this is not needed in the data.
- **Refusable merge and split events.**
