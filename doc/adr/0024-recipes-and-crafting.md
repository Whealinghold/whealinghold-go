# ADR 0024: Recipes and crafting

Status: proposed. Nothing is built. Owner: Andy.

## Context

A game wants players to make items from materials (ADR 0023). The owner's
decisions so far:

- Material properties are numbers that map to named tiers for display.
- Crafting and salvage are linked: salvaged materials feed crafting, and
  salvage always loses something (ADR 0025).
- Sockets and sets are part of the item model (ADR 0026).

What design sources agree on:

- A recipe names its inputs, its tools and stations, its skill and its
  difficulty. The Tales of Zalanthas crafting write-up lists exactly these.
- Quality should come from the properties of the inputs, and skill adds to it.
- A crafting attempt that fails should still cost something, or crafting
  becomes free money. Item and material sinks keep an economy stable.

Facts we checked:

- ADR 0016 gives timed actions: a start, ticks, interrupts and a completion.
  ADR 0019 already uses that pattern for rites: pay on completion, so an
  interrupted rite costs nothing.
- ADR 0020 gives an event pipeline: open kinds, fixed stages, named hooks, one
  `apply` that writes.
- ADR 0021 (grades), ADR 0022 (condition and repair) and ADR 0023 (stacks and
  materials) give the item side.
- There are no skills yet (ADR 0015 is proposed). ADR 0019 and ADR 0022 each
  solve this the same way: Lode ships the call a skill will make, and staff,
  or any game code, may call it until skills exist.
- Lode must serve any genre. It ships no recipe, no skill name and no
  formula. A starter kit may ship sample recipes.

## Decision

### A recipe is a file

One file for each recipe, `game/recipes/<id>.lua`, in the style of `room { }`
(ADR 0007), with checked fields and did-you-mean errors:

    return recipe {
      name  = "iron sword",
      makes = "items/iron_sword",          -- an item class
      needs = {
        { material = "iron", count = 3 },
        { material = "leather", count = 1 },
        { property = "hardness", min = 30, count = 2, as = "blade" },
      },
      tool    = "anvil",                    -- a tool tag, optional
      skill   = "smithing",                 -- a skill id, optional
      level   = 3,                          -- difficulty, a whole number
      ticks   = 4,                          -- a timed action (ADR 0016)
      game    = { ... },                    -- opaque data, as for areas
    }

- The id is the file name. A file that returns `false` removes a shipped
  recipe.
- `needs` is a list of **inputs**. An input is one of:
  - `material` and `count`: that material, so many units.
  - `property`, `min`, `count`: any material whose property is at least `min`.
    This lets a recipe say "anything hard enough", so new materials work with
    old recipes without a change.
  - `item` and `count`: an item class (a whetstone, a finished part).
  - A list `any = { ... }` of inputs of which one is enough.
- `as` names an input so a hook can find it (`ev.data.used.blade`).
- `makes` is an item class, or a table of `{ item, count }` for several
  results, or a stack of a material (a smelter makes iron from ore).
- `tool` and `station` are **tags**. An item or room with that tag in reach
  counts. Lode ships no tags. The game names them (`anvil`, `terminal`,
  `bench`).
- `skill`, `level` and `ticks` are optional. With no `skill` anyone may make
  it, as a category with `skill = false` in ADR 0022.
- Recipes are data, so a game adds, changes or removes one by id, and the kit
  is optional.

### Learning and knowing

- A recipe may set `learn = true`. Then a character must **know** it:
  `Craft.teach(who, recipe)` and `Craft.knows(who, recipe)`. Known recipes are
  saved in `craft/<character>`, one small document.
- Until a skills system exists, a game or staff calls `Craft.teach`. A skill
  will call it too. Any game code may. A recipe with `learn` unset is known to
  all who meet `skill` and `level`.
- Who may craft is `can_craft(who, recipe)`, a hook with a dull default that
  checks `knows`, the skill through the method `who:skill_level(id)` if it
  exists, the tool and the inputs.

### Making an item

`Craft.make(who, recipe, opts)` is the one call. It answers a timed action
(ADR 0016) that the game starts. The steps:

1. **Check.** The character has the inputs, in reach of the tool or station,
   and `can_craft` says yes. If not, one plain sentence names the first thing
   missing: "You need 2 more iron."
2. **Reserve, not consume.** The inputs are chosen and reserved at the start.
   They are **consumed at completion**, so an interrupted craft costs nothing
   (the rule of ADR 0019).
3. **Time.** The action takes `ticks`. Interrupts are as in ADR 0016.
4. **Completion** emits the event `craft` through the pipeline (ADR 0020).
   Its `data` holds the recipe, the crafter, the used inputs and their
   properties, and the **quality**. Stages:
   - `base`: Lode computes the quality (below) and the chance of success (by
     default 100%).
   - `modify`: the game and the world: skill, station, time of day, a festival,
     a rule that a broken tool cannot be used.
   - `cap`: limits.
   - `apply`: Lode's own write. It consumes the inputs, creates the item and
     records its composition (`made`, ADR 0023). On failure it consumes the
     **inputs in full** and creates nothing, unless a hook set
     `data.refund`. A failed craft is a real cost, so crafting is not free.
5. **Tool wear.** A tool or station with `durability` takes one `item_wear`
   event (ADR 0022) for each craft. The amount is the game's.

### Quality

- **The quality of the result comes from the inputs.** Lode's default is the
  **count-weighted mean of each property** of the inputs used, cut with
  `math.floor`. So iron with hardness 62 and iron with hardness 50 make a
  blade of about 57.
- The result records those numbers as its `made` state. A result item may list
  `properties` of its own that `made` overrides.
- **Skill is a bonus, not a gate to quality.** A `modify` hook adds to the
  numbers or the chance. Lode ships no formula, so a game chooses whether
  skill raises quality, lowers waste or both.
- The result's **grade** (ADR 0021) comes from its item `level`. A recipe may
  set `level` on the result, and a hook may lift it with quality, so craft
  quality can lead to a higher grade. Lode does not decide that.

### Speaking it

- `recipes` lists the recipes a character may make, one line each, in name
  order: "Iron sword: 3 iron, 1 leather." Long lists page as other lists do.
- `craft <recipe>` answers first with **a preview**: what it needs, whether
  they have it, and that it takes a short time: "Iron sword needs 3 iron and
  1 leather. You have them. It takes a short time. Say craft iron sword yes to
  start." The preview has no timer and no countdown, as the accessibility rule
  requires. On completion: "You make an iron sword, fine." One sentence.
- An interrupted craft says so in one sentence and costs nothing.
- Preview before action is also a rule of ADR 0025.

### Economy

- Crafting is a **sink** for materials and, with failure, a hard sink. Salvage
  (ADR 0025) is a faucet, and it always loses something. Crafted goods wear
  (ADR 0022), so the demand for materials does not end.
- Metrics use fixed labels only: `craft_started`, `craft_done`,
  `craft_failed` and `craft_interrupted`. No recipe id is a label, so an
  author cannot grow the label set.

### The optional kit

`lode/kits/fantasy/recipes/` ships a few sample recipes that use the fantasy
materials of ADR 0023. A game opts in with `kit = "fantasy"` in
`game/config/craft.lua`. The kit is sample data.

### Tooling

`Craft.lint()` is registered with `Lint.register("craft", fn)`. It reports: a
recipe whose `makes` item does not exist; an input with an unknown material; a
`property` input that no material can satisfy; a tool tag that no item or room
has; a `skill` that the game does not define, when skills exist; a recipe that
makes its own input, so a loop creates value; and a recipe whose inputs, if
salvaged, would return more than its inputs cost (the loss rule of ADR 0025
makes this impossible, so it is a check on the rule).

## Consequences

- No driver change. The work is `lode/util/craft.lua` with a small daemon
  for the known-recipes document, the `recipe { }`
  constructor, the `craft` event kind, the timed-action hookup, the commands
  `recipes` and `craft`, a lint, a guide in `doc/lib/` and a builder help topic.
- The known-recipes document `craft/<character>` is a new key family. The
  contract and `doc/driver/persistence.md` change first, as for
  `reputation/<character>`. Deleting a character deletes it.
- ADRs 0016, 0020, 0022 and 0023 must be built first, or together.
- A game that writes no recipe sees no change.
- Needs a lexlegis law with a model: the inputs by material, property and
  item, `any` groups, reserve and consume, an interrupt at each tick, failure,
  the quality mean, a tool that wears, a recipe that is not known, and an
  unknown input. Checked with mutation tests through `scripts/capped`.
- Accessibility: the preview is one sentence, steady in order, with no timer.

## Not decided here

- **Experimenting and discovery.** Some games let players try combinations to
  find recipes. It needs a rule for what a failed experiment reveals.
- **Crafting by others,** such as an NPC smith who makes an item for coin.
  A game calls `Craft.make` with the NPC as the crafter, and the coin is the
  game's.
- **Batch crafting,** making ten of something with one command.
- **Recipe sharing and selling,** and whether a taught recipe can be lost.
- **Where a skill's number comes from,** until skills exist.
