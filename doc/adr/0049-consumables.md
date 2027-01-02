# ADR 0049: Consumables

Status: proposed. Nothing is built. Owner: Andy.

A consumable is an item that a character uses up, a portion at a time:
bread, a flask of something, a pill, an injector. It is one item form. What it
does is a list of the same effect steps that skills use (ADR 0045), so Lode
adds no second effect system. Hunger, thirst and spoilage are the game's.

Words such as bread, potion and hunger are example words only. Lode names
none of them (ADR 0027, vocabulary).

## Context

Facts we checked:

- ADR 0048 gives item forms chosen by `form`, and the `Holder` trait. Its
  "Not decided here" lists consumable as a later form.
- ADR 0045 defines a skill as data with five phases and a list of effect
  steps (`{ "heal", amount = 5 }`). Lode ships five verbs (`damage`, `heal`,
  `status`, `dispel`, `say`), and a game adds more in
  `game/skills/effects/`. `Skills.use(caster, id, args)` runs a registered
  skill. Its phase 3 asks `who:knows_skill(id)`, which is false for a player
  unless the game says otherwise, and `who:can_pay(cost)`. So a skill cannot
  be run for an item as it stands. It emits `skill_start` and sends the
  notice `skill_finish`.
- ADR 0028 has statuses that wear off, and lists "only one food effect" as a
  rule left to a `modify` hook on `status_apply`. ADR 0043 has `hot`
  (healing over time).
- ADR 0016: a timed action takes ticks and can be interrupted. In a fight a
  skill use is the fighter's one action for the round.
- ADR 0023: stacks merge on equal class, material and property numbers,
  `Stack.split`, `Stack.place`. ADR 0047: `Object:weight()` is overridable,
  and `opts.force` skips soft limits.
- ADR 0040: meters (hit points and others) are mechanism, and which ones a
  game has is the game's. No ADR has hunger or thirst, and none should put
  one in `std` (`doc/lib/conventions.md`: `std` holds no quantity whose
  meaning a game defines).
- ADR 0046: a vendor prices an item by its `value`.
- ADR 0007: a builder file is data, with a function only where data cannot
  say it.

What an author needs:

- Bread, a healing draught and a combat stimulant in a few lines of data.
- A portion count, so a loaf lasts for several bites.
- An effect that is not health: fill a hunger meter, give a status, anything
  a skill can do, with no new code in Lode.
- The same words for a game that says "eat" and one that says "inject".

What a screen-reader player needs:

- One sentence for each use, with the portions left said in it.
- A refusal that names the right word ("You cannot eat that. Try drink.").

Alternatives we weighed:

- **A skill file for each item.** It duplicates name, tags and verbs, and
  every loaf would need two files.
- **A function on each item** (`on_use`). It is code where data would do
  (ADR 0007), and a rule for all food, such as "not while full", would need an
  edit to each item.
- **A new effect list for items.** Two effect systems drift apart. One set of
  verbs means a verb written for a spell works in a potion.
- **Hunger and thirst in `std`.** A survival game wants them. A courtly
  drama does not. A meter is a quantity, so the game defines it.

## Decision

`form = "consumable"` is a child of `Item` (ADR 0048). Using one runs an
inline skill for the item, takes one portion, and writes once. No driver
change.

### The tree

    Object
      Item
        Equippable ...
        Consumable            form = "consumable"

    Trait: Holder             may also be on a consumable (a lunch in a tin)

`lode/std/consumable.lua` has the flag `is_consumable`. The trait `Holder`
(ADR 0048) goes with it if a holder field is set, and the two do not
interact: the contents are not portions.

### Fields

    return item {
      form     = "consumable",
      name     = "loaf of bread",
      ids      = { "bread", "loaf" },
      desc     = "A round brown loaf.",
      weight   = 30,
      value    = 4,
      portions = 3,                       -- default 1
      consume  = "eat",                   -- a word id, default "use"
      effects  = {
        { "heal", amount = 4 },
        { "feed", meter = "hunger", amount = 40 },   -- a verb the game adds
      },
      leaves   = "game/items/crumbs",     -- optional
      tags     = { "food" },
    }

| Field | Meaning | Default |
|-------|---------|---------|
| `portions` | Whole number, 1 to 1000. How many uses a full item has. | 1 |
| `consume` | The word id that names the action: `use`, `eat`, `drink`, or a game's. Its word is in `texts`. | `use` |
| `effects` | A list of ADR 0045 effect steps. Run for each target, in order. | none |
| `target` | A target mode (ADR 0045). | `self` |
| `ticks` | Rounds in a fight, heartbeats outside (ADR 0016). `0` is at once. | 0 |
| `when` | `fight`, `world` or `any` (ADR 0045). | `any` |
| `needs` | A requirement text (ADR 0029). Used only if that ADR is built. | none |
| `leaves` | An item path placed in the pack when the last portion is gone. | nothing |

`tags` and `game` are as on any item. A `tags` word is also the skill tag of
the inline skill, so a rule that halts `spell` skills never touches bread,
and a rule for tag `food` can touch all of it.

A quantity in `effects` is a number or a `function(ctx)`, as in ADR 0045, and
the function also gets `ctx.item` and `ctx.portions_left`.

### Item hooks

| Hook | Kind | Arguments | Runs | Default |
|------|------|-----------|------|---------|
| `can_consume` | ask | `who` | before anything is spent | `true` |
| `on_consume` | notify | `who`, `left` | after the portion is taken | nothing |

An ask hook is pure and returns `true` or a short sentence. A notify hook may
write and cannot undo. `left` is the number of portions that remain.

### Using one

`Living:consume(item)` is the one path. The `consume` command calls it. An NPC
pack or a quest calls it too. In order:

1. **Find it.** The item is in the character's reach, without the floor
   (ADR 0047, `Living:reaches`): in the pack, or in an open holder that is.
   A consumable on the floor is not reachable: "You are not carrying that."
   A game that wants eating from the floor writes a command that moves it
   first. A **word mismatch** is refused with the right word: "You cannot eat
   that. Try drink." Every consume word is an alias of one command, so
   `eat` and `drink` and `use` are all typed the same way.
2. **Ask.** `needs`, then the item's `can_consume`. Then the checks of the
   inline skill (below): `when`, the target mode. A refusal is one sentence
   and nothing is spent.
3. **Run the inline skill.** `Skills.use_spec(who, spec, args)` (ADR 0045,
   amended) with a spec made from the item: `id` is `item:<path>`, `name` is
   the item's name, the `tags`, `target`, `when`, `ticks` and `effects` are the
   item's, `cost` is empty and `source` is the item. With `source` set, phase
   3 skips `knows_skill` and `can_pay`. It still emits `skill_start`, so a
   rule for every skill still sees it. `ctx.source` tells a rule that the use
   came from an item.
4. **Take the portion** in phase 4, when the timed action starts, as a cost
   is paid (ADR 0045). `Consumable:take_portion` (below) does the write. The
   item is not destroyed yet, so `ctx.item` stays valid for the effects and
   for `on_consume`. If the use is then interrupted (ADR 0016), the portion
   stays taken and the interrupt sentence is said. A game may refund it in
   the skill's `on_interrupt`.
5. **Effects** run in phase 5, each step through its verb, so damage, heal and
   status go through the pipeline, shields and all. Their sentences join the
   event's one line (ADR 0020).
6. **Say it.** One sentence. See "What the player hears".

In a fight the use is the fighter's one action for the round, as any skill use
is (ADR 0016, ADR 0045).

### Taking the portion is a method

Taking a portion is not an event kind (ADR 0020, "What earns a kind"). The
use already runs through `skill_start` (step 3), so every rule from outside
the item sees it there, and an item rule is its own `can_consume`.

- **Rules go on `skill_start`.** A game rule such as "you are too full" is a
  `skill_start` hook that matches the item's tag (`food`) and reads the
  game's own meter. It may cancel with a sentence before anything is
  spent. Lode has no hunger to read. An allergy is the same. A feast that
  makes food stronger changes the effect through the game's verb or a
  `function(ctx)` quantity.
- **`Consumable:take_portion(who)`** is the method phase 4 calls. A game
  may override it, for example to take two portions from a big eater.
- **One write keeps the count.** Every path ends in `Consumable:set_left(n)`,
  the only code that changes `portions_left`. It refuses if the item is no
  longer in `who`'s reach (ADR 0047), and it keeps `n` between 0 and
  `portions - 1`: a use always takes at least one portion and never leaves
  fewer than none. An override that skips its parent cannot get past it,
  because there is no other way to write the count. The leftover (below)
  waits until the use ends.
- **Observers** (stats, reputation, a quest step) subscribe to the
  `skill_finish` notice or watch the `after` stage of `skill_start`, as for
  any skill (ADR 0045).

### Stacks, partly used items and leftovers

- A **stack** (ADR 0023) holds full units only. Using one splits a single
  unit off (`Stack.split`), and that unit takes the portion. If `portions` was
  1, the unit is destroyed. Otherwise the unit stays as a **single item with
  `portions_left = portions - 1`**, placed back in the pack. A started unit
  never merges with full ones: `portions_left` is in the merge key.
- A persistent partial item saves `portions_left` under the reserved key
  `_portions`, and writes it only when it is below `portions`. A loaded value
  outside 1 to `portions` is cut to that range and logged once.
- **Weight.** `Consumable:weight()` takes the parent's value (which is
  times `count` for a stack, ADR 0047) and, for a started unit, scales it:
  `ceil(parent * left / portions)`. So the last bite weighs less, and a stack
  of full units weighs what it did. It is the base of a weight, and a
  modifier still applies.
- **Worth.** A vendor pays for what is left. The base step of `shop_quote`
  (ADR 0046) multiplies the value by `item:worth_fraction()`. The default
  returns 1, and a started consumable returns `left / portions`. A stack holds
  full units only, so it returns 1. ADR 0046 is amended.
- **The leftover.** When the last portion is taken, the item is destroyed
  **after the effects have run** (or after an interrupt), so `ctx.item` and
  `on_consume` still see it. Then `leaves`, if set, is created and placed in
  the same holder with `force`
  (ADR 0047), so a full pack cannot refuse an empty bottle. `leaves` of a
  consumable never names a consumable that leaves the first one again. The
  lint checks the chain.

### Words and commands

One command, `consume`. Its aliases are the words in `texts.consume`, for
example:

    texts = { consume = { use = "use", eat = "eat", drink = "drink" } }

Lode's neutral default is `use` alone. The fantasy kit adds `eat` and
`drink`. A cyberpunk game adds `inject` and keeps `use`. A word must be a
short lower-case word and must not be a direction or another command. A
count (`eat 3 bread`) is not read: one use is one action.

### What the player hears

- A use, with portions: "You eat the bread. 2 portions left."
- The last portion: "You eat the last of the bread."
- A single-portion item: "You drink the draught."
- An effect adds its own sentence, if it has one (`ctx:say`), inside the
  report's word budget (`doc/lib/report.md`): "You eat the bread. You feel
  better. 2 portions left." The portion count is always last.
- Refusals are one sentence and name the reason: "You cannot eat that. Try
  drink." "You are not carrying that." "You are too full." (a game's hook).
- `examine` says "It has 2 of 3 portions left." with `Text.pair`, spoken "2 of
  3". Portions are **not** in the item line (ADR 0027), so the line stays
  stable.
- No timer text, no colour, and no effect is heard twice.

### Configuration

`game/config/consumables.lua` over Lode's defaults, each kit, then the game:

    return {
      texts = {
        consume = { use = "use" },
        left    = "{n} portions left",      -- "1 portion left" is plural-aware
        last    = "the last of",
      },
    }

### Persistence

- The form and fields come from the item's file. Only `_portions` is saved,
  and only on a persistent partial item.
- Nothing else is new. Used portions are state on the item, and statuses that
  an effect applied are saved by ADR 0028's own rules.

### Tooling and lint

`Lint.register("consumables", fn)` reports:

- a `consume` id that is not in `texts.consume`, or a word that is a
  direction or another command;
- a `portions` that is not whole or is outside 1 to 1000;
- an `effects` step whose verb does not exist, or whose fields the verb's own
  `check` rejects (ADR 0045), and a `target` or `when` that does not exist;
- `ticks` below 0, and `needs` in a game where ADR 0029 is not built;
- a `leaves` that names no item, or a chain of `leaves` that loops;
- a `leaves` item that weighs more than the consumable (a warning);
- a consumable with `fixed` (nobody can use it), or with no `effects` and no
  `on_consume` hook (a warning: nothing happens);
- a status in `effects` that no file defines;
- a tag used by a rule file that no item has (a warning).

### Metrics

No new name. A use is counted as ADR 0045 counts skill uses, and its
`skill_start` in `events{family}` (ADR 0020). Taking a portion is a method
and adds no series.

## Consequences

- No driver change. The work is `lode/std/consumable.lua`, `Living:consume`, the
  `consume` command and its `texts`, `take_portion` and the `set_left` write
  that keeps the count, `Consumable:weight` and `worth_fraction`, the schema
  entry for the form, the lint, a guide `doc/lib/consumables.md`, and a builder
  help topic.
- **ADR 0045 is amended:** `Skills.use_spec(caster, spec, args)` runs an
  inline spec. A spec with `source` skips `knows_skill` and `can_pay`, and
  `ctx.source` is set. Nothing else in the phases changes.
- **ADR 0046 is amended:** the base quote step multiplies by
  `item:worth_fraction()`.
- **ADR 0023 is amended:** `portions_left` joins the merge key, so a started
  unit never merges with a full one.
- ADR 0020 gains no kind: a use is a skill use, and the portion is a
  method. ADR 0027 gains a build-order row and the form's name in its
  vocabulary. ADR 0048's "Other forms" points here.
- **Soft dependencies.** It needs ADR 0048 and ADR 0045. It uses ADR 0023
  (stacks), ADR 0047 (weight), ADR 0046 (worth), ADR 0029 (`needs`) and ADR
  0028 (statuses) when they are built, and works without them. A law runs it
  with each absent.
- Needs a lexlegis law with a model of livings, items and a clock over: a use of
  a single-portion item and a multi-portion one; a stack that splits one unit
  off and a partial unit that never merges; the save and load of `_portions`,
  and a bad value; an effect and `on_consume` that read `ctx.item` on the last
  portion; weight of a stack and of a started unit; a word mismatch and the
  right-word sentence; `when`, `needs` and `can_consume` refusals that spend
  nothing; a `skill_start` cancel by tag; an override of `take_portion` that
  cannot push the count below 0 or leave it unchanged; an interrupt after the
  portion is taken; `leaves` with a full pack (forced) and with a loop; weight
  and worth scaling by portions left; an effect that a shield mitigates; the
  skill events seen by a rule with `ctx.source` set; an item tag that a "spells
  are silenced" rule does not match; and an NPC that consumes. It runs with no
  kit, with the fantasy kit and with the cyber test kit. It is checked with
  mutation tests through `scripts/capped` (`AGENTS.md`).
- Accessibility: one sentence for each use, the portions said last and in
  words, the same item line everywhere, a refusal that names the right word,
  and no timer or colour.

## Not decided here

- **Liquids.** A waterskin, a cup or a fountain holds an amount of a
  substance, and is drunk from, filled and emptied. It is a holder of a
  substance and needs its own ADR, after the `Holder` trait is built. This
  ADR covers a single sealed portion only.
- **Hunger, thirst and fatigue.** The game defines the meters (ADR 0040) and
  writes a verb such as `feed` in `game/skills/effects/`. A neutral `meter`
  verb may join Lode's five later. It is left to ADR 0045.
- **Spoilage.** A single consumable that goes bad may use condition (ADR
  0022) moved by a pulse (ADR 0017). A stack has no condition (ADR 0022),
  so that route does not apply to food that stacks. The game's.
- **Cooking.** A recipe (ADR 0024) can make a consumable. Scaling an effect by
  the quality of the inputs is a game hook on `effects`.
- **Using one on someone else.** `target = "ally"` works for an effect, but
  the command to feed or dose another character (`give`, `feed <who>`) is not
  written.
- **Eating from the floor or from a holder by name** (`eat bread from
  pack`).
- **Counted use** (`eat 3 bread`).
- **Exclusive effects** ("only one food effect at a time"). A `modify` hook
  on `status_apply` (ADR 0028), with a tag, does it.
- **Side effects of a kind** (drunkenness, addiction, overdose). They are
  statuses and meters, so they are the game's.
