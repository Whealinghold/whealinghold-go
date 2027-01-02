# ADR 0025: Salvage

Status: proposed. Nothing is built. Owner: Andy.

Revised after the design review of ADRs 0015 to 0026.

## Context

Players pick up items they do not want. The owner wants those items to become
**materials** (ADR 0023) that feed **crafting** (ADR 0024). The owner decided
that **salvage always loses something**.

Facts we checked:

- Design sources offer three ways to take an item apart: a separate recipe
  that uncrafts it, a craft recipe run backwards, and cutting an item up with
  no recipe at all. This ADR keeps the last one.
- Salvage is a **faucet** (it adds materials to the world). New World's
  designers say so in public. Crafting failures, repair and yield loss are the
  **sinks** that keep it in balance.
- Breaking items down should feel like progress. Some games destroy the item
  at once, with no preview. That is a poor fit for a screen reader: the
  listener cannot look again.
- ADR 0020 gives events with stages, a **seal** that only Lode code owns, and
  `Events.preview`. ADR 0022 says a broken item counts for zero stats and can
  be repaired. ADR 0023 gives an item `made_of` and a recorded `made`.
  ADR 0016 gives timed actions. ADR 0027 gives `texts` and tags.

Lode must serve any genre, so it names no material, skill or tool. It ships
the mechanism and one dull default rule.

## Decision

### What can be salvaged

- An item with `made_of` (or a recorded `made`, ADR 0023) can be salvaged.
  An item with neither cannot, and the reply says so in one sentence.
- An item may set `salvage = false` (it cannot, for a quest item or a cursed
  one). That is the only per-item switch.
- A **stack** is salvaged as **one pool** (see the yield below).
  `salvage 5 arrows` splits 5 off first (ADR 0023), then salvages that stack.
  A stack of a material is already a material and is refused.
- **Where the item must be.** In the salvager's reach, with the floor:
  `Living:reaches(item, { floor = true })` (ADR 0047). So it is carried (in
  the pack, or in an open holder that is), or lies on the floor of the
  salvager's room. It is **never equipped**. The character must take it off
  first. `Salvage.run(who, item)` follows the same rule and refuses any
  other item. A game that wants more
  (looting a corpse for parts) emits its own `game_` event.

### The default rule: always a loss

The yield is computed on the **total units pooled**, for each material `m`.
Let `n` be the total units of `m` in the item (for a stack, the units of one
item times the count):

    units = floor(n * rate)

- **Never per unit.** A stack of 10 arrows, each made of 1 iron, is 10 units
  pooled: floor(10 x 0.5) = 5 iron. One arrow alone is 1 unit: floor(1 x 0.5)
  = 0.
- `rate` is a number below 1, default **0.5**, from the config
  `salvage.rate`. A hook may adjust `data.rate`. **The seal (below) tightens
  the result after**, so the player always gets back less than went in.
- The cut is `math.floor`. A loss of a fraction is a loss. **There is no
  minimum.** An item with 1 unit of a material returns nothing of it. The
  preview says "nothing" when the whole yield is empty.
- Each returned material has the numbers of its own entry in `made` (ADR
  0023: one entry for each material, with its count and properties), or
  the material's default numbers for an item that has only `made_of`. They
  are reduced by `salvage.quality_loss` (default 10 points, whole numbers,
  floor at 0), and then rounded down to a multiple of `step` (ADR 0023). So
  salvaged iron is a little worse than the iron it came from. The crafted
  `quality` of the item (ADR 0024) is not read.

### Events and the seal

`item_salvage` goes through the pipeline of ADR 0020. The `data` holds the
item, the salvager, the `rate`, the `yield` (a list of material, count and
numbers), `skill` and `chance`. `skill` is `who:skill_level(id)` for the
optional config `salvage.skill`, or 0 when the game does not define that
method (ADR 0045). It is never a gate. A game that requires the skill
cancels at `modify` when `who:knows_skill(id)` is false. Stages:

- `base`: Lode sets the rate and the yield from the default rule.
- `modify`: the game and the world. Typical hooks: the salvager's skill adds
  to the rate; a tool tag raises the rate or is required; the **condition** of
  the item (ADR 0022) lowers it (a worn-out item yields less, a whole one
  yields the normal amount); the **grade** (ADR 0021) shifts the quality of
  the returned materials; a material flagged rare is returned with a chance
  (`ev:chance(p)`). These hooks stay. They cannot lift the result past the
  seal.
- `cap`: the game's own limits.
- `seal`: **Lode code, not a hook**, and a game cannot remove it. It only
  tightens:
  - the yield list is **restricted to the item's composition**. A material the
    item is not made of is removed. A hook cannot add an extra material;
  - for each material returned, `units <= floor(n * 0.95)`;
  - every returned number is at most the number of that material's `made`
    entry (or its default) minus `quality_loss`, and is clamped to 0 to 100.
- `apply`: Lode's own write. It rolls once against `data.chance`, with the
  random source of `ev:chance` (ADR 0020), and records the outcome in
  `ev.result.ok` (ADR 0044) for `after` hooks and the metric. On success it
  destroys the item, creates the stacks with
  `Stack.new` and `Stack.place` (ADR 0023) in the salvager's pack, and drops
  what does not fit at their feet. **Fitted things come back whole** (ADR
  0026): each one is moved out of the item to the salvager. `apply` is the
  only place that changes state.

A hook cannot raise the yield above the seal, because `seal` runs after
`modify` and `cap`. This is the mechanism that makes "always loses something"
a rule and not a habit. A game that wants full value does not use this kind.
It emits a `game_` event with its own `apply`, a visible choice (ADR 0020).

### Failure

- `chance` is 1 by default, so salvage works every time. A hook may lower
  it. `apply` rolls it (above).
- On failure the item is **destroyed** and **nothing** is returned. A failed
  attempt is a sink. There is no `fail_yield`.
- `salvage.tool` in the config names a tag (ADR 0027) that is required, carried
  or in the same room, or leave it empty for none. Lode ships none.

### Time and speech

- Salvage is a **timed action** (ADR 0016) of `salvage.ticks` ticks (default
  1). It is interrupted like any action and costs nothing if interrupted. The
  tick is silent. The item is destroyed only at completion, after a **re-check**
  by the same reach rule (the pattern of ADR 0019). If it is
  gone, the salvage is cancelled at no cost, with one sentence.
- `salvage <item>` gives a **preview first**. The preview is built with
  `Events.preview` (ADR 0020), so it shows what the hooks would give, with
  the chance if it is below 1 ("You might get ..."). It is **one sentence**:
  "Salvaging the sword would give 1 iron and 1 leather." Then a **yes or no
  question** (`Modal`, `doc/lib/modal.md`). The player does not retype the
  name. No countdown.
- The preview adds one more sentence of warning when the item has fitted
  things in it, is a set piece, or is valuable (a high grade, or a tag the
  game sets): "It has 1 fitted thing in it. It comes back whole." For a set
  piece: "It is one of the set, 2 of 3." The game's `texts` (ADR 0027) name
  the fitted things, so a cyberpunk game says "chip".
- On completion: "You salvage the sword: 1 iron, 1 leather." One sentence. An
  empty yield says "You salvage the sword. You get nothing."
- A character who has nothing to salvage gets the reply "You carry nothing to
  salvage." and a hint to see `recipes`.
- The command word and the messages come from `texts` (ADR 0027). The neutral
  default is `salvage`. A game may say `scrap`.

### Economy

- The default rule is a **loss in quantity** (the floor and the rate) and a
  **loss in quality** (10 points). Crafting from salvage then gives an item
  a little worse than one made from fresh materials. This makes salvage a
  cheap, lower route, not a way to multiply.
- **A worked check: no loop.** The craft lint (ADR 0024) requires that a
  recipe's result is made of no more units of a material than the recipe
  consumes. Say a recipe turns 10 iron into 10 arrows, and one arrow is made
  of 1 iron. Salvage pools the 10 arrows: floor(10 x 0.5) = 5 back, and the
  seal caps it at floor(10 x 0.95) = 9. So 10 in gives at most 9 out, never
  more. An arrow salvaged alone gives floor(1 x 0.5) = 0. A nail made from 1
  iron is the same: a lone nail returns nothing. The old rule of "at least
  one thing" would have paid 1 iron for each nail, so that loop is gone.
- Metrics use one name, `salvage{event}` (ADR 0027), with a fixed `event`
  label: `done`, `failed`, `refused` and `interrupted`. No item, material or
  recipe id is a label.

### Tooling

`Salvage.lint()` is registered with `Lint.register("salvage", fn)`. It
reports: `salvage.rate` that is not a number or is at or above 1;
`quality_loss` that is negative or not a whole number; a `salvage.tool` tag
that no item or room has; an item with `salvage = false` that also has a
`made_of`, as a note; and a game that has `made_of` items but no materials.

The cross-reference with `Craft.lint` (ADR 0024) is **optional and runs
late**, after both have loaded, so there is no hard cycle.

### The optional kit

`lode/kits/fantasy/` may ship sample data for salvage: a tool tag, a hook that
lets a smithing skill raise the rate, and the words in `texts`. A game that
writes its own (a scrapper's terminal in a science-fiction game) ignores it.

## Consequences

- No driver change. The work is `lode/util/salvage.lua`, the `item_salvage`
  event kind and its seal, a timed-action hookup, the `salvage` command, a
  lint, a guide in `doc/lib/` and a builder help topic.
- ADRs 0016, 0020, 0023, 0024 and 0027 are built first, or together. ADR 0022
  is optional: condition hooks on salvage are a game's, and work only when it
  is built. ADR 0026 decides what happens to fitted things. ADR 0047 gives
  the reach rule.
- A game that sets no `made_of` sees no change: nothing can be salvaged.
- Needs a lexlegis law with a model: the rate and the floor over many counts,
  the pooled stack, one unit giving nothing, the seal at 0.95, a hook that
  tries to exceed it or adds an extra material, the quality loss at 0 and the
  rounding to `step`, failure returning nothing, an interrupt at each tick, a
  re-check at completion, a full pack, a worn item refused, fitted things
  returned whole, and an unknown material. Checked with mutation tests
  through `scripts/capped`.
- Accessibility: the preview first, one sentence, a steady order, no timer,
  and a yes or no answer.

## Not decided here

- **Severed parts.** A corpse's `origin()` may list `missing` slot kinds
  and carry a `sever_drops` part (ADR 0041, ADR 0039). Butchery may read
  them. Lode adds no rule.

- **The salvage-recipe route,** an uncraft recipe for one item class, and a
  per-item `salvage = { ... }` override. Both are cut for the first version.
- **`fail_yield`** (a partial return on failure) and a bulk form,
  `salvage all`.
- **Tool and station rules,** such as "only at a scrapper's bench". The tool
  tag is the mechanism. Which tags exist is the game's.
- **Salvaging other people's items,** looting a corpse for parts. A game
  emits its own `game_` event. A corpse keeps its source in `origin()`
  (ADR 0039).
- **Rare and random drops** from salvage, such as a chance of a component.
  A `modify` hook can do it. Lode ships no table.
- **Selling salvage to a merchant,** and a lint that compares prices with
  salvage worth. Both are the game's.
- **Recycling a material into another.** A recipe (ADR 0024) can do it.
