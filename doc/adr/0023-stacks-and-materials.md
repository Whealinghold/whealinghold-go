# ADR 0023: Stacks and materials

Status: proposed. Nothing is built. Owner: Andy.

## Context

Crafting and salvage (ADRs 0024 and 0025) need two things Lode does not
have: items that come in **stacks** (fifty arrows, twelve units of iron), and
**materials** with properties. The owner decided:

- A material property is a **number that maps to a named tier** for display.
  The number is for rules, the tier word is what a player reads and hears.
- Stacks of ammunition have no condition (ADR 0022).

Facts we checked:

- Items are objects. A persistent item keeps its place and its state hooks in
  a saved node (contract rule L18). An item can hold one number of the same
  thing only by being many objects today.
- `std` owns relationships and events. The game owns quantities
  (`doc/lib/conventions.md`). Which materials exist, and what a property
  means, are content. Lode must serve fantasy, science fiction and cyberpunk,
  so it ships no material and no property name.
- Grades (ADR 0021) and condition (ADR 0022) already use one pattern: ids in a
  config table, a number, bands that give a word, overrides by id with
  `Config.merge_by_id`, and optional starter kits under `lode/kits/`. This ADR
  reuses it.
- The lib runs on Lua 5.1. Numbers are doubles, so rules cut with
  `math.floor` to stay whole.
- Design sources agree that quality should come from material *properties*,
  not one flat tier, and that breaking items down should not feel like loss.
  Mortal Online takes output quality from the properties of its materials.

## Decision

### Stacks

- An item file may set `stack = { max = 99 }`. Such an item is a **stack**:
  one object with a `count` from 1 to `max`.
- Two stacks **merge** when they have the same class and the same merge key
  (see "Quality travels with the stack"). Merging fills the first stack up to
  `max`, and any rest stays as a second stack. `Stack.split(item, n)` makes a
  new stack of `n` from one.
- A stack is one line: "3 iron, fine". The count comes first and the name
  follows. The tier words come after, as for grades and condition, so a
  listener hears the count first.
- **A stack has no condition.** An item with both `stack` and `durability` is
  an error in `just check-game`.
- A stack may be **worn or used** only through game hooks. Lode never wears a
  stack. A game that wants ammunition uses `Stack.take(item, n)` to remove `n`
  and the game's own rule to fire them.
- A stack is saved as one node with its count `n` in the item node, and the
  merge key is saved with it. This needs an edit to rule L18 of the
  object-model contract and a check against `doc/driver/persistence.md`
  before code. A saved `n` outside 1 to `max` is cut to that range and logged.
- Stack calls: `Stack.merge(a, b)`, `Stack.split(item, n)`, `Stack.take(item,
  n)` and `Stack.count(who, class_or_material)`. A `count` of 0 destroys the
  stack. Moving a stack into a holder merges it into a matching stack there.

### Materials

A **material** is game data. One file each, in the style of `room { }`
(ADR 0007), `game/materials/<id>.lua`:

    -- game/materials/iron.lua
    return material {
      name       = "iron",
      properties = { hardness = 40, weight = 60 },
      stack      = { max = 99 },
    }

- The id is the file name (`^[a-z][a-z0-9_]{0,31}$`). A file that returns
  `false` removes a shipped material of that id.
- `properties` is a table of property id to a **whole number from 0 to 100**.
  Lode reads no property by name. A game chooses `hardness`, `purity`,
  `conductivity`, `mass`, whatever its genre needs. The number is the
  default for a fresh unit of that material.
- A material makes a stack class of its own. A unit of material in a pack is a
  stack whose class is `lode/std/material` with a `material` field, so no
  author writes a stack file for each material. A game may still give a
  material a file of its own, with its own `desc` and hooks.
- **Lode ships no material.** The optional kit (below) ships a small fantasy
  set as a sample.

### Tiers: numbers shown as words

A **property tier** maps a number to a word. `lode/defaults/materials.lua`
ships an empty table, and a game or the kit gives them, merged by id:

    tiers = {
      poor   = { name = "poor",   from = 0  },
      fair   = { name = "fair",   from = 25 },
      fine   = { name = "fine",   from = 50 },
      superb = { name = "superb", from = 75 },
    }

- The tier of a number is the tier with the highest `from` not above it.
- **One word for the whole material.** A stack shows one tier word, the tier
  of its **quality**: the mean of its properties, cut down. So "3 iron, fine".
  Examine gives each property: "Hardness: fine. Weight: superb." One short
  line each, in a steady order (sorted by property id).
- A game may list `tiers` for one property, for example a `weight` that reads
  "light" and "heavy", under `property_tiers = { weight = { ... } }`.
- The number is never shown unless a player asks for it (`examine` with the
  exact figure, as for condition): "Hardness 62 of 100."

### Quality travels with the stack

The number matters, so a stack keeps its own numbers. Gathering, salvage and
crafting may produce iron of different numbers.

- A stack's **merge key** is its class, its material and the **tier of each
  property**. Two stacks merge only when every property falls in the same tier.
- The numbers in a merged stack are the **count-weighted mean** of the parts,
  cut with `math.floor`. So a merge can move a stack's numbers a little, but
  never out of its tier. Nothing is lost for a player who reads words.
- This keeps stacks few and lines short. The cost is that the numbers of a
  stack are an average. A game that needs exact batches sets
  `exact = true` on a material, and then each batch is its own stack.

### Composition: what an item is made of

An item file may list `made_of`, whole units of each material:

    made_of = { iron = 3, leather = 1 }

- This is the default for an item found in the world, at each material's
  default numbers. A **crafted** item also records the actual numbers of the
  materials used in its instance state (`made`), so salvage (ADR 0025) can
  return what it was made of.
- `made_of` ids must be known materials. An unknown id is an error in
  `just check-game` with a did-you-mean hint.
- An item with no `made_of` has no composition and cannot be salvaged into
  materials.
- Composition is data for rules. The Lode code that reads it is the recipe and
  salvage modules.

### Events

Lode emits events through the pipeline of ADR 0020:

- `stack_merge` and `stack_split` (data: the items and counts). Hooks at
  `modify` may refuse a merge, for a game with batches.
- No event for gathering. Gathering is the game's. It creates stacks with
  `Stack.new(material, count, properties)`.

### The optional kit

`lode/kits/fantasy/materials.lua` ships a sample of materials and the four
tiers above. A game names it with `kit = "fantasy"` in
`game/config/materials.lua`. A science-fiction or cyberpunk game writes its own
(`polymer`, `circuitry`, `alloy`) and Lode does not care.

### Tooling

`Materials.lint()` is registered with `Lint.register("materials", fn)`. It
reports: a property outside 0 to 100 or not a whole number; a tier with no
`name`; two tiers with the same `from`; no tier at `from = 0`; an item
`made_of` a material that does not exist; a stack and `durability` together; a
material with no `properties`; and an unknown `kit`.

## Consequences

- No driver change. The work is `lode/std/stack.lua`, `lode/std/material.lua`,
  `lode/util/materials.lua`, the `material { }` constructor, the `stack`,
  `made_of` and `made` item fields, the saved count, a lint, a guide in
  `doc/lib/` and a builder help topic.
- **The object-model contract and persistence doc change first** (rule L18:
  the count and the merge key in the item node).
- Every place that names or moves an item must know stacks: pick up, drop,
  give, inventory, examine, and the messages. This is a sweep like the one
  ADR 0021 asks for with `label()`.
- A game with no `stack` and no `made_of` sees no change.
- Needs a lexlegis law with a model: merge and split over many counts and
  tiers, the count-weighted mean, the cut at `max`, a merge that is refused,
  a count at 0, a saved count out of range, an unknown material, and the tier
  of every number from 0 to 100. Checked with mutation tests through
  `scripts/capped`.
- Metrics use fixed labels only: `stack_merges`, `stack_splits` and
  `stack_destroyed`. No material id is a label.
- Accessibility: the count first, one tier word in a steady place, numbers
  only on request.

## Not decided here

- **Exact batches.** Some games want every gathered lot kept apart (a
  resource with its own stats, as in Star Wars Galaxies). `exact = true`
  allows it, and it costs inventory clutter. Whether a game should default to
  it is left to the game.
- **Weight and capacity.** A pack that fills up is a rule Lode does not have
  yet. Stacks make it matter, and it needs its own ADR.
- **Gathering.** Mining, harvesting and drops are the game's.
- **A material that is itself made of others,** such as an alloy. A recipe
  (ADR 0024) can make one, so this is not needed in the data.
- **Whole numbers.** A mean that is cut down always loses a fraction. Over
  many merges the numbers of a stack can drift downward by a point. We have
  not decided whether to keep fractions.
