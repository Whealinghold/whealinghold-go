# ADR 0024: Recipes and crafting

Status: proposed. Nothing is built. Owner: Andy.

Revised after the design review of ADRs 0015 to 0026.

## Context

A game wants players to make items from materials (ADR 0023). The owner's
decisions so far:

- Material properties are numbers that map to named bands for display.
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
  The tick is silent (ADR 0016 revised). ADR 0019 uses the same pattern for
  rites: pay on completion, so an interrupted rite costs nothing.
- ADR 0020 gives an event pipeline: open kinds, fixed stages (`base`,
  `modify`, `cap`, `seal`, `apply`, `after`), named hooks, a seal that Lode
  code owns, `Events.preview` and one `apply` that writes.
- ADR 0027 gives kits, `tags` on items and rooms, `texts`, `chardoc` and
  `Characters`. ADRs 0021, 0022 and 0023 give the item side.
- ADR 0045 owns skills. Knowing a skill is `who:knows_skill(id)`. How good
  a character is, is `who:skill_level(id)`, and a missing method is level 0
  and does not block use.
- Lode must serve any genre. It ships no recipe, no skill name and no
  formula. A kit may ship sample recipes.

## Decision

### A recipe is a file

One file for each recipe, `game/recipes/<id>.lua`, in the style of `room { }`
(ADR 0007), with checked fields and did-you-mean errors:

    return recipe {
      name       = "iron sword",
      makes      = "items/iron_sword",      -- an item class
      inputs     = {
        { material = "iron", count = 3 },
        { material = "leather", count = 1 },
        { item = "items/whetstone", count = 1 },
      },
      tool       = "anvil",                 -- a tag, optional
      skill      = "smithing",              -- a skill id, optional
      difficulty = 3,                       -- a whole number
      ticks      = 4,                       -- a timed action (ADR 0016)
      game       = { ... },                 -- opaque data, as for areas
    }

- The id is the file name. A file that returns `false` removes a shipped
  recipe.
- `inputs` is a list of **inputs**, the things the recipe uses up. (It is not
  called `needs`: that word means a requirement text only, ADR 0029. A recipe
  has no such text in the first version. A game adds a requirement with a
  `modify` hook on `item_craft`, below.) An input is one of:
  - `material` and `count`: that material, so many units.
  - `item` and `count`: an item class (a whetstone, a finished part).
- `makes` is one item class, or `{ material = "iron" }` for a stack of a
  material (a smelter makes iron from ore). A recipe makes one result. An
  optional `count` sets how many units of a material it makes.
- **Tool and station** are one field, `tool`: a **tag** (ADR 0027). A thing
  with that tag that the crafter **carries**, or that is in the **same
  room** (an item or the room itself), counts. Lode ships no tag. The game
  names them (`anvil`, `terminal`, `bench`).
- `skill`, `difficulty` and `ticks` are optional. With no `skill` anyone may
  make it. `difficulty` replaces the old `level`, so it does not clash with an
  item level (ADR 0027). It is data for the game's hooks. Lode never
  compares it to a skill level.
- Recipes are data, so a game adds, changes or removes one by id, and the kit
  is optional.

### Learning and knowing

- A recipe may set `learn = true`. Then a character must **know** it:
  `Craft.teach(who, recipe)` and `Craft.knows(who, recipe)`. **The game or
  staff calls `Craft.teach`**, for example from a trainer or a quest. Lode
  never teaches by itself.
- **One rule for skill.** Knowing the recipe's `skill` is the only skill
  gate: `who:knows_skill(skill)` (ADR 0045). A recipe with `learn` unset is
  known to all who know its `skill`, or to all if it has none. The skill
  **level** is never a gate. It goes into `data.skill` of the event, where a
  `modify` hook reads it (see "Quality").
- `Craft.can(who, recipe)` answers yes, or no and one sentence. It checks,
  in order: `knows` (if `learn`), `knows_skill`, the tool, the inputs. Then
  it runs `Events.preview("item_craft", ...)`, so a game rule that cancels
  at `modify` refuses here too, before any time is spent. There is no
  separate `can_craft` hook: a game rule is a `modify` hook on
  `item_craft`.
- **Known recipes** are one small document per character, `craft/<character>`,
  kept by `chardoc` (ADR 0027):
  - The family registers with `Characters.register("craft/")`, and the prefix
    has a `PROTECTED` entry in `lib/lode/master.lua`, so a builder file cannot
    save it.
  - The list is cut at a size limit (1000 recipe ids, and the document stays
    well below 1 MiB).
  - An entry for a recipe that no longer exists is **ignored and kept**. It is
    never shown and never counted. If the game brings the recipe back, the
    character knows it again.
  - When the character is deleted, `Characters.forget` stops saves and then
    calls `delete_object` for the document (ADR 0030). The document is
    **deleted**. There is no marker.

### Making an item

`Craft.make(who, recipe, opts)` is the one call. **The `craft` command calls
it**, and `Craft.make` starts the timed action (ADR 0016). A game or an NPC
may call it too. The steps:

1. **Check at start.** `Craft.can` says yes. An input counts only when it
   is in the crafter's reach (ADR 0047, `Living:reaches`, carried only).
   If one is missing, one sentence names **all** missing inputs: "You need
   2 more iron and 1 leather." Nothing is taken.
2. **Choose the inputs.** The lowest-quality stacks are used first, so good
   material is kept. An item input may not be **equipped** (the reach rule
   leaves it out).
3. **Time.** The action takes `ticks`. Interrupts are as in ADR 0016. The tick
   is silent. **Nothing is reserved or taken at the start.**
4. **Re-check at completion.** The inputs are checked again, by the same
   reach rule. If one is
   missing now (the player dropped it, or another action used it), the craft
   is **cancelled at no cost**, with one sentence: "You no longer have the
   iron."
5. **Completion** emits the event `item_craft` through the pipeline
   (ADR 0020). Its `data` holds the recipe, the crafter, the used inputs,
   `made`, `quality`, `skill` (the level, or 0) and the `chance` of success
   (default 1). Stages:
   - `base`: Lode computes `made` and `quality` (below).
   - `modify`: the game and the world: skill, station, time of day, a
     festival, a rule that a broken tool cannot be used. A hook may change
     `quality`, the numbers in `made`, or `chance`, and may cancel with one
     sentence. A tunable default, `item_craft.no_fight`, cancels during a
     fight: "You cannot craft while fighting." A game removes it by name.
   - `cap`: limits.
   - `seal`: Lode code that keeps the invariants (below). A game cannot remove
     it.
   - `apply`: Lode's own write. It rolls once against `data.chance`, with
     the random source of `ev:chance` (ADR 0020), and records the outcome
     in `ev.result.ok` (ADR 0044) for `after` hooks and the metric. On
     success it **consumes the inputs**, creates the item (or
     `Stack.place`s a material stack) and saves `made` and `quality` on it.
     On failure it consumes the **inputs in full** and creates nothing,
     unless a hook set `data.refund`. A failed craft is a real cost, so
     crafting is not free.
6. **Tool wear (only when ADR 0022 is built).** A tool or station item with
   `durability` takes one call of `Condition.wear` (ADR 0022) for each
   craft. The amount is the game's.

**The seal** clamps `quality` and every number in `made` to 0 to 100 and
rounds each down to a multiple of `step` (ADR 0023). No hook can raise a
number past the range.

### Quality

- **`made` keeps each material apart** (the shape is ADR 0023's). For each
  material input, `base` records one entry with its count and the mean of
  each property over the units used, cut with `math.floor`. So one unit of
  iron with hardness 62 and one with hardness 50 are recorded as 2 iron of
  floor((62 + 50) / 2) = 56 hardness, and the seal rounds it to 55.
- **`quality` is one number** computed from `made`: the mean, weighted by
  count, of each entry's number for its material's `quality` property (ADR
  0023), cut with `math.floor`. A recipe with no material input has a
  `quality` of `nil`. Both are saved in the result's `s`, clamped and
  rounded by the seal.
- `Craft.quality(item)` returns two things: the item's saved `quality`, and
  the **band word** of it (ADR 0023 bands), or `nil` for an item that was
  not crafted. The word is shown on `examine` only, never on the item line
  (ADR 0027): "Made well: fine."
- **Skill level is a bonus, not a gate.** Knowing the skill is the gate
  (above). A `modify` hook reads `data.skill` and adds to `quality` or the
  chance. Lode ships no formula, so a game chooses whether skill raises
  quality, lowers waste or both.
- **The grade is not affected.** Grade is class data (ADR 0021). A crafted
  sword of poor quality is still the same grade. Quality is its own number.

### Speaking it

- `recipes` lists the recipes a character may make, one line each, in name
  order, each marked **ready** or **missing**: "Iron sword, ready." "Iron
  sword, missing 2 iron." Long lists page as other lists do.
- `craft <recipe>` gives **one sentence** first. It is built with
  `Events.preview` (ADR 0020), so it shows what the hooks would do: "Iron
  sword needs 3 iron and 1 leather. You have them. It takes a short time."
  If the chance is below 1, it says so: "You might fail." Then a **yes or no
  question** (`Modal` or `Menu.pick`, `doc/lib/modal.md`). The player does not
  retype the name (`doc/lib/conventions.md`). There is no timer and no
  countdown.
- On completion: "You make an iron sword." One sentence.
- An interrupted craft says so in one sentence and costs nothing.
- The command words and messages come from the system's `texts` config
  (ADR 0027), with neutral defaults `craft` and `recipes`.

### The search cost

`recipes` and `Craft.can` look at every recipe, and a recipe may need many
things. To keep it cheap:

- Lode keeps an index from material id to the recipes that use it. A player
  with no stack of a material is never checked against its recipes.
- The result of a check is cached for each player, and it is dropped when the
  player's inventory or room changes.
- The hooks on `item_craft` have the budget of every kind (ADR 0020).

### Economy

- Crafting is a **sink** for materials and, with failure, a hard sink. Salvage
  (ADR 0025) is a faucet, and it always loses something. Crafted goods wear
  (ADR 0022), so the demand for materials does not end.
- Metrics use one name, `craft{event}` (ADR 0027), with a fixed `event` label:
  `started`, `done`, `failed` and `interrupted`. No recipe id is a label.

### The optional kit

`lode/kits/fantasy/recipes/` ships a few sample recipes that use the fantasy
materials of ADR 0023. A game names the kit once in `game/config/kits.lua`
(ADR 0027). The kit is sample data.

### Tooling

`Craft.lint()` is registered with `Lint.register("craft", fn)`. It reports:

- a recipe whose `makes` item does not exist;
- an input with an unknown material or item;
- a `tool` tag that no item or room has;
- a `skill` that the game does not define, when skills exist;
- **a loop that creates value.** For each recipe, and for each material, the
  result's `made_of` times its count must not exceed the units of that
  material that the recipe consumes. The lint names the recipe. This is a real
  check of the arithmetic, not a promise.

ADR 0025's salvage lint may also read recipes. That link is optional and runs
late, so the two lints never need each other at load.

## Consequences

- No driver change. The work is `lode/util/craft.lua` with a small daemon
  for the known-recipes document, the `recipe { }` constructor, the
  `item_craft` event kind and its seal, the timed-action hookup, the commands
  `craft` and `recipes`, a lint, a guide in `doc/lib/` and a builder help
  topic.
- The known-recipes document `craft/<character>` is a new key family. It needs
  a `PROTECTED` entry in `lib/lode/master.lua` and a
  `Characters.register("craft/")` call. `doc/driver/persistence.md` lists the
  key before the code. Deletion is ADR 0030.
- ADRs 0016, 0020, 0023, 0027 and 0030 must be built first, or together.
  ADR 0022 is **optional**: tool wear happens only when condition is built,
  and condition never calls crafting.
  ADR 0045 is needed only for a recipe with a `skill`. Without it, such a
  recipe is an error in the lint, as a `skill` the game does not define.
  ADR 0047 gives the reach rule.
- A game that writes no recipe sees no change.
- Needs a lexlegis law with a model: inputs by material and item, the
  lowest-quality-first choice, a worn item input refused, check at start and
  re-check at completion, an interrupt at each tick, a missing input at
  completion, failure and its roll, `made` per material and `quality`
  weighted by count, the seal clamp and rounding, a tool in the room and in
  the pack, a recipe that is not known, a skill that is not known, a skill
  level of 0 that does not block, a `modify` cancel seen at start through
  the preview, the loop lint, a fight, and a dead entry in the
  known-recipes document. Checked with mutation tests through
  `scripts/capped`.
- Accessibility: the preview is one sentence, steady in order, with no timer,
  and the player answers yes or no.

## Not decided here

- **`any` input groups and `as` names,** and inputs by property ("anything
  hard enough"). They are cut for the first version.
- **Several results** from one recipe.
- **`exact` batches and `property_tiers`.**
- **Experimenting and discovery.** Some games let players try combinations to
  find recipes. It needs a rule for what a failed experiment reveals.
- **Crafting by others,** such as an NPC smith who makes an item for coin.
  A game calls `Craft.make` with the NPC as the crafter, and the coin is the
  game's.
- **Batch crafting,** making ten of something with one command.
- **Recipe sharing and selling,** and whether a taught recipe can be lost.
