# ADR 0022: Item condition and repair

Status: proposed. Nothing is built. Owner: Andy.

Revised after the design review of ADRs 0015 to 0026.

## Context

Gear should wear out and be mended. The owner decided:

- Condition changes **only on events**. Nothing wears out with time.
- An item at **0 condition is broken**. A broken item counts for **zero
  stats**, and it **can be repaired**.
- **Repair is a skill.** There are separate skills for **armor, jewelry and
  weapons** in the **fantasy kit only**. Lode ships no category, so a
  science-fiction or cyberpunk game can name its own. A category may set
  `skill = false`.
- **Stacks have no condition.**

Facts we checked:

- Items are class data from a builder file. A persistent item keeps its place,
  its state hook data and, if worn, its slots (contract rule L18,
  `doc/contracts/object-model.md`). Condition is different: it is state of one
  copy, so it must be saved. Two copies of one sword can differ.
- `std` owns relationships and events. The game owns quantities
  (`doc/lib/conventions.md`). ADR 0027 allows a few numbers that Lode holds as
  mechanism: **durability** and **condition** are two of them. Lode stores
  them, saves them and shows their band. It never compares one to a stat. A
  wear rate, a repair amount and a stat are game quantities.
- ADR 0020 (proposed, revised) gives an event pipeline with open kinds, the
  stages `base`, `modify`, `cap`, `seal`, `apply` and `after`, core hooks and
  seals that a game cannot remove. ADR 0027 gives kits, the word **band**, and
  the one item line `[count ]name[ (band)]` built by `label(item)`. ADR 0028
  says which items are gear sources.
- A saved item node is `{p, u, s, c, w}`. `s` is the item's `save_state()`
  data, which an item author may define in the item schema. There is a cap of
  4 KiB per item state (object-model rule 7).
- Rule 8 of the object model: only items with `persist = true` that were not
  spawned are saved. A spawned item, for example loot, is lost at logout.
- The std wearing code (`wearer.lua`, "Refuse while a higher layer covers")
  refuses to remove an item while a higher layer covers any of its slots.
- There are no skills yet. ADR 0015 (player stats) has none. ADR 0027 ("Not
  decided here") says each ADR that needs a skill calls `who:skill_level(id)`
  if the game defines that method, and treats a missing method as no skill.
- The object-model contract and `doc/driver/persistence.md` must be changed
  before code, so this ADR lists the change and does not make it.

## Decision

### What this ADR needs, and what it does not

**Needs:** the event pipeline of ADR 0020 (kinds, a seal, a core hook) and
wave 0 of ADR 0027 (`label()`, tags). Nothing else must exist. Every other
link below is a registration, or a check that is skipped when the other
system is missing. Condition calls nothing in them by name, and a law runs
condition with each one absent.

| Other system | When it is built | When it is not |
|---|---|---|
| Gear (0028) | condition registers `Gear.exclude` for a broken item and calls `Gear.changed` after a change | neither call is made. Nothing else is lost |
| Stacks (0023) | the lint refuses `stack` with `durability` | the rule does not run. Condition reads no `stack` field |
| Crafting (0024) | a game may wear a tool with `Condition.wear` | nothing. Crafting calls condition, never the reverse |
| Grades (0021) | the grade word is in the same item line | the line has only the band |
| Encounter report | a band change joins the round's event line | it goes straight to the holder |
| Skills | repair asks `who:skill_level(id)` | a category with `skill = false` needs none |
| A kit | finer bands and categories | three neutral bands and no categories |

An item may have **durability** (how much it can take) and a saved
**condition** (how much is left). A small module, `lode/util/condition.lua`,
owns the rules. Lode ships mechanism and neutral default words. The game
supplies the numbers and the events.

### Which items have it

- An item file may set `durability`, a whole number from 1 to 100000. Items get
  the field in the schema.
- **No `durability` means no condition.** The item is never damaged, never
  shows a condition word and cannot be repaired.
- **A stack has no condition** (ADR 0023). Condition itself never reads a
  `stack` field. When stacks are built, `just check-game` refuses an item with
  both `stack` and `durability`, with a plain sentence.
- A new copy starts at full condition. `condition` is a whole number from 0 to
  `durability`.
- **Condition is per object.** Two single items with different condition never
  merge, and a stack has none, so the question of a merged stack's condition
  does not arise.

### Condition changes by events only

There is no timer, no pulse and no drip with time. Only three calls change
condition, and each one emits an event (ADR 0020). The kinds are `noun_verb`:

- `Condition.wear(item, amount, why)` emits kind `item_wear`.
- `Condition.repair(item, amount, by, why)` emits kind `item_repair`.
- When a wear brings condition to 0, the same call also emits `item_break`
  as a follow-up (`ev:emit`), so a game can hook the moment it breaks.

Lode emits none of them by itself. A game calls them: when a blow lands, when
a fire burns, when a craftsperson works. The default stages apply: `base` for
Lode's own rules, `modify` for the game and the world, `cap` for limits, `seal`
for the invariant, `apply`, which is the one write, and `after` to observe.
Examples a game may hook at `modify`: "a festival blessing halves wear", "a
town workshop repairs half as much as a master".

- `data` has `item`, `amount` (a whole number of 1 or more), `why`, and for a
  repair `by` and `skill`.
- **The clamp is a seal, not a hook.** Lode's `seal` on `item_wear` and
  `item_repair` (ADR 0020) keeps the new condition between 0 and `durability`.
  It only tightens, and a game cannot remove or replace it. No hook can push a
  saved number out of range.
- **"A broken item gives nothing" is a core hook.** It is a Lode default with
  `core = true`. A game file cannot remove or replace it, and `check-game`
  reports an attempt as an error. It is policy, not an invariant of the
  numbers, so it is a hook and not a seal. See "Broken".
- The result is always a whole number. Amounts are cut with `math.floor`.
- A seal adds no reason, and the clamp is exempt from the rule that no change
  is silent (ADR 0020: a seal that tightens a value adds no reason).
- **After the write,** when ADR 0028 is built, the `after` stage of
  `item_wear`, `item_repair` and `item_break` calls `Gear.changed(who)` for
  the holder, because a break or a repair can change which items are
  sources. With no `Gear`, the call is skipped.

### Bands, and what a player reads

Condition reads as a **band**: a named range of the percent of durability
(ADR 0027). `lode/defaults/condition.lua` ships three neutral bands, keyed by
id, each with a `from` percent. The ids are internal. A player reads the
`name`:

    bands = {
      intact  = { name = "intact",  from = 50 },
      damaged = { name = "damaged", from = 1  },
      broken  = { name = "broken",  from = 0  },
    }

- The band of an item is the one with the highest `from` not above its
  percent. `broken` is exactly condition 0. The top band (the one with the
  highest `from`) is the "full" band for the item line.
- The fantasy kit (`lode/kits/fantasy/config/condition.lua`) ships finer
  bands and its own words: whole (100), scuffed (75), battered (25), ruined
  (1) and broken (0). The id `worn` is not used, and the ids are internal, so
  two words may never clash with an engine word.
- A game overrides the bands in `game/config/condition.lua` with
  `Config.merge_by_id`: rename, retune, add or remove a band. The layer order
  is defaults, kits, game (ADR 0027, a dependency and not yet built).
- **In the item line, only below the top band.** Condition registers its part
  with `Label.part("band", ...)`, and `label()` (ADR 0027) puts the band name
  in parentheses after the name: "a Keen sword (battered)", "a
  Mythic crown (broken)". A parenthesis keeps a spoken list intact, and a
  comma would not ("a sword, battered, a shield" is three things or five?).
  An item in the top band says nothing, so most lines stay short. The word is
  in the same place every time, and it is text, so colour is not needed. The
  names above are the fantasy kit's. In Lode's own defaults the words are
  "(damaged)" and "(broken)".
- **`label()` replaces the private `name()` helpers** in `wearer.lua` (line
  18) and `living.lua` (line 88). They call `short()` today and so would omit
  the band. This is part of the sweep of ADR 0021.
- **Examine gives the figure,** as one short line built with `Text.pair` (or
  `Text.of(12, 40)`, which reads "12 of 40" aloud): "Battered, 12 of 40."
  Reader mode says it without symbols.
- **A band change is told once for each band, not each hit,** and it is told
  through the event, not by a direct message. It is an `after` hook of
  `item_wear` and `item_repair` that checks whether the band changed:
  - When an encounter runs, the hook passes the sentence to the encounter's
    event line, so it counts in the round report's word budget and the round
    is not flooded (`doc/lib/report.md`).
  - With no encounter, it goes straight to the holder.
  - With no holder (the item is on the floor), nothing is said.
  - The sentence is short and active: "Your Keen sword is battered." "Your
    Keen sword is broken." "Your Keen sword is mended." Reasons are cut to the
    report budget and escaped like any game text.
  - A blow inside a band is silent. A game may override the hooks by name.
  - Seal clamps are silent by the ADR 0020 rule.

### Broken

- A broken item **stays where it is**. If it is worn, it stays worn. It still
  has its grade and its name.
- **A broken item can be worn.** Wearing it is allowed and it gives nothing.
  Nothing forces it off.
- **A broken outer layer still blocks removal of inner layers.** The std
  layer rule does not look at condition, so a broken cloak over a shirt still
  has to come off first. This is on purpose: the body has not changed.
- It **counts for zero stats.** Lode holds no stats, so it gives the game two
  calls: `Condition.broken(item)` (true at condition 0) and
  `Condition.fraction(item)` (a number from 0 to 1, or 1 when the item has no
  condition). A game that sums gear reads `broken` and counts such an item as
  nothing. A game that wants partial loss multiplies by `fraction`. The default
  rule is that `broken` means zero.
- **A broken item is not a gear source.** When ADR 0028 is built, condition
  registers `Gear.exclude("broken", Condition.broken)` at load. The item then
  grants no effect, runs no carried hook, and nothing fitted into it is
  active. The rule is this ADR's. ADR 0028 knows only the registry, and reads
  no `durability` field.
- A broken item **can be repaired**. Nothing is destroyed, and it does not
  leave the game. A repair that lifts it above 0 makes it a source again
  (`Gear.changed`, above).

### Repair is a skill

Repair is done by a character with a skill. An item says which one repairs it:

- An item with `durability` sets `repair`, a category id. **Lode names no
  category.** `lode/defaults/condition.lua` ships an empty `categories` table,
  because what a game repairs depends on its genre (ADR 0007, and
  `doc/lib/conventions.md`: `std` owns mechanism, the game owns content).
  Lode's examples use no genre word.
- A game gets categories in one of two ways, both merged by id with
  `Config.merge_by_id`: it writes its own in `game/config/condition.lua`, or it
  names the **fantasy kit** in `game/config/kits.lua` (ADR 0027). The fantasy
  kit gives `armor`, `jewelry` and `weapons`, and only the fantasy kit does.
  A cyberpunk game might write `implants` and `firmware`, and a
  science-fiction game `hulls` and `sensors`.
- A category may set `skill = false`. Then repair needs no skill, and the
  hooks still decide who may repair, so a machine, a shop or any character can
  mend that category. A game with no skills at all uses this.
- The skill for a category is `repair_<category>`, so the fantasy kit gives
  `repair_armor`, `repair_jewelry` and `repair_weapons`.
- **How the skill is asked.** `Condition.repair` asks `by:skill_level(id)` if
  the game defines that method on the character. No such method means **no
  skill** (ADR 0027 "Not decided here"). A character with no skill gets one
  plain sentence: "You do not know how to mend that." Lode has no skills of
  its own, so a game with no skills system sets `skill = false`. A staff
  character may repair anything, as for `Patron.ordain` in ADR 0019.
- How much a repair restores, what it costs and how long it takes are game
  rules. The skill level goes into `data.skill`, and a `modify` hook scales the
  amount. Lode ships no formula. Timed work fits the timed-action design
  of ADR 0016.
- An item with `durability` but no `repair` category cannot be repaired. It is
  a warning in `just check-game`. An item whose `repair` names no configured
  category is an error, and so is any `repair` in a game that has no
  categories at all.

### Saving

- **Where.** Condition is saved in the item's node under the state key `s`,
  in a reserved key `s._cond`. The node shape `{p, u, s, c, w}` does not
  change, and no new node key is added. An author's own `save_state()` data
  stays in `s`. Lode merges `_cond` in when it packs the node and takes it out
  before it calls `load_state`, so the author's hook never sees it and cannot
  overwrite it. A key that begins with `_` is reserved: an author's
  `save_state` that returns one is an error in `check-game`.
- **Save the wear taken, not what is left.** `_cond` is the deficit:
  `durability - condition`, a whole number of 0 or more. It is written only
  when above 0. At load, condition is `durability - deficit`, cut to 0 if the
  deficit is too large. So:
  - If a game **raises** `durability`, the same wear is kept and the item has
    more left. It is not topped up to full and not cut.
  - If a game **lowers** it, the deficit can exceed it, and condition is
    clamped to 0 (broken).
  - If `durability` is **removed** from the item file, the saved value is
    ignored and the item has no condition. It is logged once with the object
    name and the value is dropped at the next save.
- **Bad values.** A `_cond` that is not a whole number of 0 or more is treated
  as 0 (no wear), and is logged once with the object name. It never stops the
  restore.
- **Bands are safe.** A band is computed from the percent when it is read, and
  is never saved. Renaming a band or moving a `from` cannot leave a saved item
  in a band that no longer exists.
- **The 4 KiB cap** (object-model rule 7) counts `_cond`. It is one small
  number, so it adds a few bytes, and an author whose own state is near the cap
  is the one who hits it. The pack logs the same error as for any oversized
  state.
- **Which items save it.** Only persistent items are saved (object-model
  rule 8). A spawned item, or one without `persist = true`, never persists, so
  a **looted item's condition is lost** at logout unless the item sets
  `persist = true`. Authors are told this in the builder topic. A crafted item
  (ADR 0024) must persist if its condition matters.
- **What was checked.** The node shape `{p, u, s, c, w}` and the rules 7 and 8
  in `doc/contracts/object-model.md`. Because `_cond` rides inside `s`, no new
  node key is added and no edit to rule L18 is needed for it. L18 is about the
  worn key `w` and species. The contract's table of node keys still gets one
  line that reserves `s._cond`, and `doc/driver/persistence.md` is checked
  before code. Old documents load unchanged, and older code drops `_cond` on
  its next save (the item returns to full).

### Tooling

`Condition.lint()` is registered with `Lint.register("condition", fn)`. It
reports: a `durability` that is not a whole number from 1 to 100000; a `repair`
category that is not configured; an item with `durability` and no `repair`;
(when stacks are built) an item that is a stack and has `durability`; a band
with no `name`; two bands with the same `from`; no band at `from = 0`; a
`save_state` that returns a key beginning with `_`; and a `persist = false`
item with `durability`, as information only (its condition will not survive a
logout).

## Consequences

- No driver change. The work is `lode/util/condition.lua`,
  `lode/defaults/condition.lua`, `lode/kits/fantasy/config/condition.lua`,
  two fields in the item schema (`durability` and `repair`), the band in
  `label()`, the reserved key in the item node, the three event kinds, the
  seal and the core hook, a lint, a guide in `doc/lib/` and a builder help
  topic.
- The contract note (`s._cond`) and `doc/driver/persistence.md` come first.
- Only ADR 0020 (the pipeline, seals and core hooks) and wave 0 of ADR 0027
  (`label()`, tags) must be built first. The kit layer, stacks (0023) and gear
  (0028) are **not** needed. Condition is one of the smallest item systems, and
  a survival game may take it alone.
- A game that sets no `durability` sees no change at all.
- Renaming a shipped band id or category id later breaks games, so they are
  part of the contract (`doc/contracts/`).
- Needs a lexlegis law with a model: the band for every condition from 0 to
  `durability` at several durabilities, wear and repair with clamping, a band
  change told once (through the encounter line, straight to a holder, and not
  at all with no holder), a hook that changes the amount, a hook that raises,
  an item with no `durability`, and the repair check for staff, a skilled
  character and one with no skill method. **Decoupling:** the same law runs
  with no `Gear`, with no stacks and with no kit, and it checks that the
  exclusion is registered when `Gear` exists and absent when it does not.
  **A law for the seal:** no hook
  order or content can leave condition below 0 or above `durability`, and the
  core hook cannot be removed by a game file. **Save and restore:** below
  full, full, a bad value, `durability` raised after wear (the same wear is
  kept), `durability` lowered (clamped to broken) and `durability` removed
  (ignored); an author `save_state` that is not clobbered; and a spawned item
  that does not persist. Checked with mutation tests like `EncounterLaw`, run
  through `scripts/capped`.
- Metrics: one name, `condition{event}` (ADR 0027), with a fixed `event` label
  of `wear`, `repair`, `break` and `band`. No item, player or category is a
  label.
- Accessibility: one word in a steady place, in parentheses so a list stays
  clear, told once for each band through the round report, figures only on
  request, no colour needed and no timer.

## Not decided here

- **Wear on a hit.** Armour and weapon wear from combat is a kit `after`
  hook on `living_damage` that calls `Condition.wear` (ADR 0040). Lode ships
  none by default.

- **One number for the whole item.** An item has one condition. A suit with
  separate plates, or a cyber-limb with several systems, would need parts that
  each have a condition. That is an extension, and the events and bands would
  serve it.
- **Things that are not items.** Ships, buildings and vehicles have a
  condition in some games. They could use the same module, and this ADR does
  not make them.
- **The numbers.** Wear per blow, durability per grade, repair amounts and
  costs are game rules. The grades of ADR 0021 may suggest a default durability
  later, and we have not decided that.
- **Who is the repairer.** A craftsperson NPC, a player with the skill, or a
  shop that charges coin. Each is a game rule that calls `Condition.repair`.
- **The skills system.** Repair calls `who:skill_level(id)` if the game
  defines it. The shape of skills themselves is not decided (ADR 0027).
- **Selling or trading a broken item,** and whether it loses value.
- **A maximum that falls with repairs,** as some games do. Not in this design:
  repair always reaches the full `durability`.
- **What a broken item does for things other than stats,** such as light from a
  lamp or armour that still covers a slot. A game decides with `broken`. Its
  effects are off by the core hook, and a game that wants more must use its
  own kind.
