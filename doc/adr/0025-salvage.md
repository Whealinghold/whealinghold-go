# ADR 0025: Salvage

Status: proposed. Nothing is built. Owner: Andy.

## Context

Players pick up items they do not want. The owner wants those items to become
**materials** (ADR 0023) that feed **crafting** (ADR 0024). The owner decided
that **salvage always loses something**.

Facts we checked:

- Design sources offer three ways to take an item apart: a separate recipe
  that uncrafts it, a craft recipe run backwards, and cutting an item up with
  no recipe at all. Items that need a stronger tool can be flagged as not
  salvageable.
- Salvage is a **faucet** (it adds materials to the world). New World's
  designers say so in public. Crafting failures, repair and yield loss are the
  **sinks** that keep it in balance.
- Breaking items down should feel like progress. Some games destroy the item
  at once, with no preview. That is a poor fit for a screen reader: the
  listener cannot look again.
- ADR 0022 says a broken item counts for zero stats and can be repaired.
  ADR 0023 gives an item `made_of` and a recorded `made`. ADR 0020 gives
  events with stages. ADR 0016 gives timed actions.

Lode must serve any genre, so it names no material, skill or tool. It ships
the mechanism and one dull default rule.

## Decision

### What can be salvaged

- An item with `made_of` (or a recorded `made`, ADR 0023) can be salvaged.
  An item with neither cannot, and the reply says so in one sentence.
- An item may set `salvage = false` (it cannot, for a quest item or a
  cursed one) or `salvage = { ... }` to override the default rule (below).
- A game may add a **salvage recipe** for one item class in
  `game/recipes/`: `salvage = true` on a recipe with `makes` the materials
  and `needs` the item. This is the "uncraft" route. It replaces the default
  rule for that class.
- A **stack** can be salvaged a unit at a time: `salvage 5 arrows`. A stack of
  a material is already a material and is refused.
- Salvage is **never** applied to an item that is worn or held, or to
  anything the character does not carry. The character must take it off first.

### The default rule: always a loss

For each material `m` with `n` units in the item's composition:

    units = floor(n * rate)

- `rate` is a number below 1, default **0.5**, from the config
  `salvage.rate`. **Lode clamps it to 0.95 at most.** A config above that is
  cut and a lint warning names it. So the player always gets back less than
  went in, even when a hook raises the rate. (A game that wants full value may
  set a recipe of its own. That is its choice, as ADR 0022 lets a game choose
  free repair.)
- The cut is `math.floor`. A loss of a fraction is a loss. An item made of
  one unit of a material returns nothing of it at the default.
- **Minimum.** A salvage of an item with at least 1 unit of material returns
  at least one thing, or the salvage fails, as below.
- The returned materials have the numbers the item was made with (`made`),
  reduced by `salvage.quality_loss` (default 10 points, whole numbers, floor
  at 0). So salvaged iron is a little worse than the iron it came from.

### Events

`item_salvage` goes through the pipeline of ADR 0020. The `data` holds the
item, the salvager, the `yield` (a list of material, count and numbers) and
`chance`. Stages:

- `base`: Lode sets the yield from the default rule or the salvage recipe.
- `modify`: the game and the world. Typical hooks: the salvager's skill adds
  to the rate; a tool tag raises the rate or is required; the **condition** of
  the item (ADR 0022) lowers it (a `Broken` item yields less; a `Pristine`
  one yields more); the **grade** (ADR 0021) shifts the quality of the
  returned materials; a material flagged `rare` is returned with a chance.
- `cap`: Lode applies the clamp on `rate` and on the count.
- `apply`: Lode's own write. It destroys the item, creates the stacks in the
  salvager's inventory (merging, ADR 0023) and drops what does not fit at
  their feet. It is the only place that changes state.

A hook cannot raise the rate above the clamp, because `cap` runs after
`modify`. This is the mechanism that makes "always loses something" a rule
and not a habit.

### Failure

- `chance` is 1 by default, so salvage works every time. A hook may lower it.
- On failure the item is **destroyed** and a `fail_yield` (default: one
  quarter of the normal yield, and at least nothing) is returned. A game can
  set it to nothing. A failed attempt is a sink.
- `salvage.tool` in the config names a tool tag that is required, or leave it
  empty for none. Lode ships none.

### Time and speech

- Salvage is a **timed action** (ADR 0016) of `salvage.ticks` ticks (default
  1). It is interrupted like any action and costs nothing if interrupted. The
  item is destroyed only at completion (the rule of ADR 0019).
- `salvage <item>` gives a **preview first** and waits: "Salvaging a sword
  would give 1 iron and 1 leather. Say salvage sword yes to do it." The
  preview uses the same event, run without the `apply` stage, so it shows
  what the hooks would give, with the chance if it is below 1 ("You might get
  ..."). One short sentence. No countdown.
- The preview warns on a valuable item: a high grade, a set piece, an item
  with sockets in use (ADR 0026), or anything a game tags `valuable`: "This
  sword has 1 fitted thing in it. Salvaging destroys the sword. The fitted
  thing is returned." (Socketed things always come back whole, see
  ADR 0026. The game's `texts` name them, so a cyberpunk game says "chip".)
- A bulk form, `salvage all <kind>`, asks once for the whole list and names
  the count and the total. It never skips the preview. It is the game's to
  turn on with `salvage.bulk = true`, default off.
- On completion: "You salvage the sword: 1 iron, 1 leather." One sentence.
- A character who has nothing to salvage gets the reply "You carry nothing to
  salvage." and a hint to see `recipes`.

### Economy

- The default rule is a **loss in quantity** (the floor and the rate) and a
  **loss in quality** (10 points). Crafting from salvage then gives an item
  a little worse than one made from fresh materials. This makes salvage a
  cheap, lower route, not a way to multiply.
- **No loop.** `Craft.lint` (ADR 0024) reports a recipe whose inputs would
  return more materials from salvage than it consumed. With the clamp this
  cannot happen unless a game's own salvage recipe breaks the rule. The lint
  names the recipe.
- Metrics, fixed labels only: `salvage_done`, `salvage_failed`,
  `salvage_refused` and `salvage_interrupted`. No item, material or recipe id
  is a label.
- **Value.** A merchant's price for an item (a game's own rule) should be set
  against its salvage value. This ADR says nothing of prices. The lint for
  `made_of` warns when a game sets a price below the salvage worth, if it
  defines `value` on a material.

### Tooling

`Salvage.lint()` is registered with `Lint.register("salvage", fn)`. It
reports: `salvage.rate` above the clamp or not a number; `quality_loss` that
is negative or not a whole number; a salvage recipe that returns a material
that does not exist; an item with `salvage = false` and a salvage recipe; a
tool tag that no item has; and a game that has salvage recipes but no
materials.

### The optional kit

`lode/kits/fantasy/salvage.lua` ships sample data: a tool tag, a hook that
lets the smithing skill raise the rate, and the words "You salvage ..." in
a template. A game that writes its own (a scrapper's terminal in a
science-fiction game) ignores it.

## Consequences

- No driver change. The work is `lode/util/salvage.lua`, the `item_salvage`
  event kind, a timed-action hookup, the `salvage` command, a lint, a guide
  in `doc/lib/` and a builder help topic.
- ADRs 0016, 0020, 0022 (for condition hooks), 0023 and 0024 are built
  first, or together. ADR 0026 decides what happens to sockets.
- A game that sets no `made_of` sees no change: nothing can be salvaged.
- Needs a lexlegis law with a model: the rate and the floor over many counts,
  the clamp at 0.95, a hook that tries to exceed it, the quality loss at 0,
  failure with and without `fail_yield`, an interrupt at each tick, a full
  inventory, a stack, a worn item and an unknown material. Checked with
  mutation tests through `scripts/capped`.
- Accessibility: the preview first, one sentence, a steady order, no timer.

## Not decided here

- **Tool and station rules,** such as "only at a scrapper's bench". The tool
  tag is the mechanism. Which tags exist is the game's.
- **Salvaging other people's items,** looting a corpse for parts. A game may
  call `Salvage.run(who, item)` on any item it can reach.
- **Rare and random drops** from salvage, such as a chance of a component.
  A `modify` hook can do it. Lode ships no table.
- **Selling salvage to a merchant,** which is the game's.
- **Recycling a material into another.** A recipe (ADR 0024) can do it.
