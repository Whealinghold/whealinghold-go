# ADR 0022: Item condition and repair

Status: proposed. Nothing is built. Owner: Andy.

## Context

Gear should wear out and be mended. The owner decided:

- Condition changes **only on events**. Nothing wears out with time.
- An item at **0 condition is broken**. A broken item counts for **zero
  stats**, and it **can be repaired**.
- **Repair is a skill.** There are separate skills for **armor, jewelry and
  weapons** in the fantasy starter kit. Lode itself names no category, so a
  science-fiction or cyberpunk game can name its own. The skills themselves
  come later.
- **Stacks of ammunition have no condition.**

Facts we checked:

- Items are class data from a builder file. A persistent item keeps its place,
  its state hook data and, if worn, its slots (contract rule L18,
  `doc/contracts/object-model.md`). Condition is different: it is state of one
  copy, so it must be saved. Two copies of one sword can differ.
- `std` owns relationships and events. The game owns quantities
  (`doc/lib/conventions.md`). A wear rate, a repair amount and a stat are
  quantities. The word "stats" means game numbers that Lode does not hold.
- ADR 0020 (proposed) gives an event pipeline with open kinds and named hooks.
  ADR 0021 (proposed) gives the grade word in an item line, through
  `Item:label()`.
- ADR 0015 (player stats) is proposed and there are no skills yet. ADR 0019
  has the same gap for clergy ranks and solves it with a call that a skill will
  make later, with staff granting by hand until then. Repair does the same.
- The object-model contract and `doc/driver/persistence.md` must be changed
  before code, so this ADR lists the change and does not make it.

## Decision

An item may have **durability** (how much it can take) and a saved
**condition** (how much is left). A small module, `lode/util/condition.lua`,
owns the rules. Lode ships mechanism and default words. The game supplies the
numbers and the events.

### Which items have it

- An item file may set `durability`, a whole number from 1 to 100000. Items get
  the field in the schema.
- **No `durability` means no condition.** The item is never damaged, never
  shows a condition word and cannot be repaired.
- **A stack has no condition.** When stacks exist, an item that is a stack
  (ammunition, potions) cannot set `durability`. `just check-game` refuses the
  pair with a plain sentence. (There are no stacks in Lode yet, so the field
  that marks one is named when they are built.)
- A new copy starts at full condition. `condition` is a whole number from 0 to
  `durability`, and it is saved only when it is below full.

### Condition changes by events only

There is no timer, no pulse and no drip with time. Only two calls change
condition, and each one emits an event (ADR 0020):

- `Condition.wear(item, amount, why)` emits kind `item_wear`.
- `Condition.repair(item, amount, by, why)` emits kind `item_repair`.

Lode emits neither by itself. A game calls them: when a blow lands, when a
fire burns, when a smith works. The default stages apply: `base` for Lode's own
rules, `modify` for the game and the world, `cap` for limits, and `apply`, which
is the one write. Examples a game may hook at `modify`: "a festival blessing
halves wear", "a smith in town repairs half as much as a master".

- `data` has `item`, `amount` (a whole number of 1 or more), `why`, and for a
  repair `by` and `skill`.
- Lode's own `apply` writes the new condition and **clamps it** to 0 and
  `durability`. No hook can push a saved number out of range, so no hook needs
  protection.
- The result is always a whole number. Amounts are cut with `math.floor`.

### Bands, and what a player reads

Condition reads as a word. `lode/defaults/condition.lua` ships the bands,
keyed by id, each with a `from` percent of durability:

    bands = {
      whole    = { name = "Whole",    from = 100 },
      scuffed  = { name = "Scuffed",  from = 75  },
      worn     = { name = "Worn",     from = 50  },
      battered = { name = "Battered", from = 25  },
      ruined   = { name = "Ruined",   from = 1   },
      broken   = { name = "Broken",   from = 0   },
    }

- The band of an item is the one with the highest `from` not above its
  percent. `broken` is exactly condition 0.
- A game overrides it in `game/config/condition.lua` with
  `Config.merge_by_id`: rename, retune, add or remove a band.
- **In the item line, only below full.** `Item:label()` (ADR 0021) adds the
  band word after the name: "a Keen sword, battered", "a Mythic crown, broken".
  A `Whole` item says nothing, so most lines stay short. The word is in the
  same place every time, and it is text, so colour is not needed.
- **Examine gives the figure:** "Battered, 12 of 40." One short line.
- **A change is told once for each band, not each hit.** When a blow moves an
  item to a new band, its holder hears one sentence: "Your Keen sword is
  battered." When it breaks: "Your Keen sword is broken." When it is repaired
  to a better band: "Your Keen sword is mended." A blow inside a band is
  silent, so a fight does not flood a screen reader. A game may override the
  hooks `on_band` and `on_broken`.

### Broken

- A broken item **stays where it is**. If it is worn, it stays worn. It still
  has its grade and its name.
- It **counts for zero stats.** Lode holds no stats, so it gives the game two
  calls: `Condition.broken(item)` (true at condition 0) and
  `Condition.fraction(item)` (a number from 0 to 1, or 1 when the item has no
  condition). A game that sums gear reads `broken` and counts such an item as
  nothing. A game that wants partial loss multiplies by `fraction`. The default
  rule for this ADR is `broken` means zero.
- A broken item **can be repaired**. Nothing is destroyed, and it does not
  leave the game.

### Repair is a skill

Repair is done by a character with a skill. There are three skills: armor,
jewelry and weapons. An item says which one repairs it:

- An item with `durability` sets `repair`, a category id. **Lode names no
  category.** `lode/defaults/condition.lua` ships an empty `categories` table,
  because what a game repairs depends on its genre (ADR 0007, and
  `doc/lib/conventions.md`: `std` owns mechanism, the game owns content).
- A game gets categories in one of two ways, both merged by id with
  `Config.merge_by_id`: it writes its own in `game/config/condition.lua`, or it
  names a **starter kit**. The fantasy kit, `lode/kits/fantasy/`, is optional
  data that is read only when a game names it (the same folder ADR 0018 plans).
  It gives `armor`, `jewelry` and `weapons`. A cyberpunk game might write
  `implants` and `firmware`, and a science-fiction game `hulls` and `sensors`.
- A category may set `skill = false`. Then repair needs no skill, and the
  hook still decides who may repair, so a machine, a shop or any character can
  mend that category. A game with no skills at all uses this.
- The skill for a category is `repair_<category>`, so the fantasy kit gives
  `repair_armor`, `repair_jewelry` and `repair_weapons`.
- `Condition.repair(item, amount, by, why)` asks whether `by` may repair this
  item: `by` must have the skill `repair_<category>`. Until skills exist, the
  check is: a staff character may repair anything, as for `Faith.ordain`
  in ADR 0019. When a skills system arrives, it answers through a method
  `by:skill_level(id)`, which the module uses if it exists. A character with no
  skill gets one plain sentence: "You do not know how to mend that."
- How much a repair restores, what it costs and how long it takes are game
  rules. The skill level goes into `data.skill`, and a `modify` hook scales the
  amount. Lode ships no formula. Timed work fits the timed-action design
  of ADR 0016.
- An item with `durability` but no `repair` category cannot be repaired. It is
  a warning in `just check-game`. An item whose `repair` names no configured
  category is an error, and so is any `repair` in a game that has no
  categories at all.

### Saving

- Condition is saved in the item's node, only when below full. A restored item
  with no saved condition is at full.
- A saved condition above `durability`, or one that is not a whole number, is
  cut to the nearest valid value when the item loads, and it is logged once
  with the object name. It never stops the restore.
- If a game lowers an item's `durability`, a saved condition above it is cut.
  If it raises `durability`, the item is not topped up.
- The change needs an edit to rule L18 of the object-model contract and a
  check against `doc/driver/persistence.md` before any code.

### Tooling

`Condition.lint()` is registered with `Lint.register("condition", fn)`. It
reports: a `durability` that is not a whole number from 1 to 100000; a `repair`
category that is not configured; an item with `durability` and no `repair`;
an item that is a stack and has `durability`; a band with no `name`; two bands
with the same `from`; and no band at `from = 0`.

## Consequences

- No driver change. The work is `lode/util/condition.lua`,
  `lode/defaults/condition.lua`, two fields in the item schema (`durability`
  and `repair`), the suffix in `Item:label()`, a saved key in the item node,
  the two event kinds, a lint, a guide in
  `doc/lib/` and a builder help topic.
- The contract change (L18) and `doc/driver/persistence.md` come first.
- ADRs 0020 and 0021 must be built first, or together: this needs the pipeline
  and `label()`.
- A game that sets no `durability` sees no change at all.
- Renaming a shipped band id or category id later breaks games, so they are
  part of the contract (`doc/contracts/`).
- Needs a lexlegis law with a model: the band for every condition from 0 to
  `durability` at several durabilities, wear and repair with clamping, a band
  change told once, a hook that changes the amount, a hook that raises, save and
  restore (below full, full, out of range, a lowered and a raised
  `durability`), an item with no `durability`, and the repair check for staff,
  a skilled character and one with no skill. It is checked with mutation tests
  like `EncounterLaw`, run through `scripts/capped`.
- Metrics use fixed labels only: `item_wear_events`, `item_repair_events`,
  `item_broken` and `item_mended`, with no item or player in a label.
- Accessibility: one word in a steady place, told once for each band, figures
  only on request, no colour needed and no timer.

## Not decided here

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
- **Who is the repairer.** A smith NPC, a player with the skill, or a shop that
  charges coin. Each is a game rule that calls `Condition.repair`.
- **The skills system.** Repair assumes skills with ids and levels. Their
  shape belongs to ADR 0015 and a later ADR.
- **The field that marks a stack,** and partial stacks.
- **Selling or trading a broken item,** and whether it loses value.
- **A maximum that falls with repairs,** as some games do. Not in this design:
  repair always reaches the full `durability`.
- **What a broken item does for things other than stats,** such as light from a
  lamp or armour that still covers a slot. A game decides with `broken`.
