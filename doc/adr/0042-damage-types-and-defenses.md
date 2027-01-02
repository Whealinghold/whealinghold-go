# ADR 0042: Damage types and defenses

Status: proposed. Nothing is built. Owner: Andy.

This ADR builds on ADR 0040 (`living_damage`) and ADR 0028 (grants). It is
about the words and the order: what a kind of damage is, what protects against
it, and in what order the two meet. It fixes no genre. A fantasy game gets
fire, cold and poison. A cyberpunk game gets electric and blast. Both use the
same files.

## Context

ADR 0040 gives `living_damage` a `type` that Lode never reads, and says "the
fantasy kit ships `living_damage.resist`". ADR 0020 and ADR 0028 use
`type == "fire"` and a worn `ember_ward` as examples of a hook. No ADR says
what a type is, where its name comes from, how a defense is written on gear or
a monster, or in which order a shield, a weather rule and a resistance apply.
Without that each game writes the same hooks again, and two authors' hooks
interact by accident.

Facts we checked:

- `Effects.value(who, id)` sums the grants of every active source: worn gear,
  fitted things, set bonuses, timed statuses and the species' natural sources
  (ADR 0028). It is computed on demand, so a drop, a break or a status that
  ends changes it with no repair step. An effect id matches
  `^[a-z][a-z0-9_]{0,31}$`.
- A hook sorts by stage, then `order` (default 50), then name (ADR 0020). A
  carried hook can act only for one role of an event (ADR 0028).
- A `seal` only tightens (ADR 0020). ADR 0040's seal keeps `amount` a whole
  number of 0 or more.
- Lode defaults are tunable hooks unless marked `core`. A game can replace or
  remove one by name.
- `std` owns no quantity. A grant's number is data on an item, a status or a
  species, and Lode only sums it (ADR 0027).
- A fighter's sentence has about 5 words (`report.md`). A verb is free, a
  clause is not.
- ADR 0041 adds `zone` to `living_damage`. Armour covers slots (ADR 0012,
  `covers`).

Alternatives we weighed:

- **Types as a closed list in Lode.** It fixes a genre. We did not take it.
- **A resist number on every living and item, as fields.** A second place for
  the same facts, with its own save and its own gear rules. Grants already do
  this. We did not take it.
- **One formula in core.** Games differ: a percent cut, a flat armour value, a
  stopping power, a roll under a target. We ship one default chain of small
  hooks and let a game swap any link.
- **Defense as a skill check only** (the game's `modify` hook decides all). It
  works, but then no listener can learn a monster's defenses and no author can
  list them. We want data a lint can read.

## Decision

### A damage type is data

`game/config/damage.lua` over `lode/defaults/damage.lua`, merged by id (a kit
may add a layer, ADR 0027). `false` removes a type of a lower layer.

```lua
-- fantasy kit: lode/kits/fantasy/config/damage.lua
return {
  types = {
    physical = { name = "physical" },
    slash    = { parent = "physical", name = "slashing", verb = "cuts" },
    blunt    = { parent = "physical", name = "blunt", verb = "bashes" },
    magic    = { name = "magic" },
    fire     = { parent = "magic", name = "fire",   verb = "burns" },
    cold     = { parent = "magic", name = "cold",   verb = "chills" },
    poison   = { name = "poison", verb = "sickens" },
  },
}
```

```lua
-- cyberpunk fixture: tests/kits/cyber/config/damage.lua
return {
  types = {
    kinetic  = { name = "kinetic", verb = "hits" },
    blast    = { parent = "kinetic", name = "blast", verb = "blasts" },
    electric = { name = "electric", verb = "shocks" },
    emp      = { parent = "electric", name = "emp", verb = "fries" },
  },
}
```

| Field | Meaning | Default |
|---|---|---|
| `parent` | A wider type. A defense against the parent also works against this type. Chains may be up to 4 long. | none |
| `name` | The word a player reads. It is the id if missing. | the id |
| `verb` | The verb in the hit sentence: "Goblin 1 burns you." | `hits` |
| `order` | Where it sorts in lists. | the id |

- **An id** matches `^[a-z][a-z0-9_]{0,23}$`. The limit keeps `resist_<id>`
  inside the 32 characters of an effect id.
- **Lode ships one type,** `hit`, the type of the dull unarmed blow of ADR
  0040. Every other type is a kit's or a game's.
- **Types are opaque to `std`.** No genre word appears in Lode code. A type
  that nothing declares still works as a plain word with no parent, and
  `check-game` warns (a typo looks the same).
- **The verb carries the type to a listener** with no extra words, so a player
  who hears "burns" knows it was fire. This is the accessible part of the
  design: a reader should not have to ask.
- **Conversion** is a game rule. A hook that turns fire into cold changes
  `ev.data.type` at `modify` before the defenses run (see "The order").

### Defenses are grants

A defense is a number a source grants, as in ADR 0028. Lode reads six prefixes.
The rest of the id is a damage type.

| Grant | Side | Meaning |
|---|---|---|
| `immune_<type>` | defender | No damage of the type. Any value above 0 counts. |
| `resist_<type>` | defender | Percent points off the damage. |
| `vuln_<type>` | defender | Percent points added to the damage. |
| `soak_<type>` | defender | A flat amount taken off the damage. |
| `amp_<type>` | attacker | Percent points added to the damage it deals. |
| `pierce_<type>` | attacker | Percent points taken off the defender's `resist` for that type. It never touches `vuln` or `soak`. |

- They come from wherever a grant can: worn gear, a fitted socket, a set bonus,
  a timed status (a "stoneskin" spell is a status), and a species' or NPC's
  natural sources. No new place is needed, and a status that gives a
  resistance for ten minutes already works.
- **Short form for authors.** A builder does not write `resist_fire`. An item,
  status, species or NPC file may write:

      defense = { fire = { resist = 50 }, physical = { soak = 2 },
                  poison = { immune = true } }
      offense = { fire = { amp = 20, pierce = 10 } }

  The builder layer turns it into grants at load. It is checked: a type that
  nothing declares is an error in `check-game` with a did-you-mean. The two
  forms may be mixed, and the short form is the documented one.
- **A chain counts.** For the type `fire` with parent `magic`, a grant
  `resist_magic` also applies. `Defense.value(who, prefix, type)` sums the
  grants for the type and each of its ancestors. An `immune_` grant on any
  link is enough.
- **Worn items count by zone.** When the event has a `zone` (ADR 0041) and
  `defense.by_zone` is true (the default when limbs are on), a worn item's
  defense counts only if the item covers that slot (ADR 0012 `covers`). Every
  other source always counts: a status, the species, a set bonus. With no
  `zone`, every worn item counts, so a game with no limbs has plain armour.
  This is what makes a helmet protect the head and nothing else.
- **Bands for speech.** `defense.bands` names ranges of `resist` by percent:
  none, slight, good, strong, and "immune" at 100 or above. The words are
  `texts`, so a game renames them.

### The order

Lode ships four tunable `modify` hooks on `living_damage`. They are ordinary
hooks (ADR 0020), so a game replaces or removes one by name, or puts its own
between them.

| Order | Hook | Does |
|---|---|---|
| 20 to 49 | (the game) | Conversion, a skill's bonus, a weapon's damage change. |
| 50 | (the game) | Weather, terrain, a festival. `rain_dampens_fire` stays here. |
| 60 | `living_damage.amplify` | Adds the attacker's `amp_` percent. |
| 62 | `living_damage.immunity` | Sets the amount to 0 if the target is immune. |
| 64 | `living_damage.percent` | Takes `resist` less `pierce` off (never below 0), and adds `vuln`. |
| 66 | `living_damage.soak` | Subtracts `soak`. It skips an amount that is already 0. |
| 70 and above | (the game) | Anything that must see the final number. |

- **One number is carried and rounded once.** The hooks work on the amount as a
  number and the seal of ADR 0040 applies `math.floor` at the end. A small hit
  is not ground to nothing by three roundings.
- **Percent is one net step.** `net = max(resist - pierce, 0) - vuln`, with
  all three at least 0, so `pierce` only cancels `resist` and is never a
  `vuln`. The amount is multiplied by `(100 - net) / 100`. The net is clamped
  to `[-max_vuln, 100]`, with `max_vuln` in config (default 200, so at most
  three times the damage). A net of 100 or more gives 0, as an immunity does,
  and that 0 is **final**: the hook sets `ev.data.nullified = true`.
- **Flat soak comes last,** after the percent, and never below `defense.floor`
  (default 0). It skips an amount that is already 0 from an immunity or a net
  of 100 (`nullified`), so `floor` never turns a nullified hit into a hit. A
  game that wants at least 1 damage from any hit that is not nullified sets
  `floor = 1`.
- **Immunity is checked on the type's chain** and beats every number.
- **A `through` event is skipped** by these hooks (ADR 0044), because the limb
  hit already met the defenses. A config value makes them count it.
- **A game may rearrange.** Removing `living_damage.percent` and keeping
  `soak` gives flat armour only, which suits a stopping-power game. Keeping
  `percent` alone gives a resistance game. A game with its own model writes
  its own hooks. Nothing here is a seal, because a game might want no defenses
  at all. The one seal is ADR 0040's: a whole number of 0 or more, and finite.
- **Preview** runs these hooks, so `Events.preview` tells a player a target
  is immune before they commit (`Combat.preview`, ADR 0040, PRD R15).

### What a player hears

- The hit sentence uses the type's verb: "Goblin 1 burns you." "You chill
  Goblin 1." It is the same length as before.
- **The defense is said only when it matters,** as a reason, which combat
  sends as its own short event after the hit (ADR 0040). Each is 5 words or
  fewer:
  - immune: "Fire has no effect." (no damage at all)
  - vulnerable, when `vuln` made the hit bigger: "Fire hurts more."
  - soaked to nothing: "Armor stops it." The words are `texts.defense`.
  A partial resist is silent. A listener would otherwise hear it on every
  blow. The amount shows only with `combat_numbers` on (ADR 0040).
- **`/defenses`** (the name is open, PRD question 18) tells you your own, in a
  fixed order by `order` then id, one short line for each: "Fire, strong
  resistance. Cold, vulnerable." and for `soak` "Physical, soaks 2." A type
  with nothing is not listed. The bands come from `defense.bands`. A prompt
  never carries it.
- **What you learn about a monster is what it shows.** Lode does not list a
  monster's defenses. A reader learns them from the reasons above, exactly as
  a sighted player does. A lore or identify skill is a game hook on `look`.
- **Hooks that change a number must say why** (ADR 0020). The four Lode
  hooks do, within the budget of a line.

### Speaking a multi-type hit

`attacker:attack_damage(target, opts)` (ADR 0040) may answer several entries,
for example a blade that cuts and burns. Each is its own `living_damage`, so
each meets the defenses by its own type. The combat class says **one
sentence**, with the verb of the first entry. The other entries are quiet
(ADR 0044), and `/report` lists them. A joined sentence would pass the word
limit of the report kit, so none is built. One attack is one line.

### Limbs

With ADR 0041 on, `zone` selects which armour counts (see above). Nothing else
changes. A damage type has no say in which limb is hit.

## Consequences

- **No driver change.** The lib work is `lode/util/defense.lua` (`Defense`),
  the `damage` config and its defaults, the `defense` and `offense` short
  forms in the builder layer (items, statuses, species, NPC files), four
  default hooks in `lode/hooks/living_damage/`, `/defenses`, `texts.damage`
  and `texts.defense`, a lint, a guide in `doc/lib/`, and a builder help
  topic.
- **The builder layer** gains one field on items, statuses, species and NPC
  files, and it compiles to `grants`. The schema and prelude change as
  `objects.md` says new kinds are added. NPC files also gain `grants`, which
  ADR 0028 allows for a natural source.
- **Amends:** ADR 0040 (`type` is now read, the kit no longer ships
  `living_damage.resist`, and the four Lode hooks replace it), ADR 0028
  (six grant prefixes have a meaning), ADR 0020 (its `living_damage.resist`
  example is now `living_damage.percent`), ADR 0041 (`zone` chooses which
  armour counts), ADR 0039 (a monster's defenses are data on its file, and
  the default loot score ignores them), and ADR 0027 (one metric name, the
  build order, the vocabulary word "type"). Each gets a line that points here.
- **Build order.** After ADR 0040 and ADR 0028. It needs nothing else. It
  works with no limbs and with them.
- **Metrics:** one name, `defense{event}` (ADR 0027), with 8 values: `immune`,
  `resisted`, `soaked`, `vulnerable`, `amped`, `pierced`, `unknown_type` and
  `capped`. No type is a label. ADR 0027 keeps the running count of names.
- **Lint** (`check-game`): a `defense` or `offense` entry of an undeclared
  type; a grant with a defense prefix and an undeclared type (`resist_frie`);
  a `parent` that is missing or loops, or a chain past 4; a `resist` over 100
  with no `immune`; a `soak` that is not a whole number of 0 or more; a type
  with no `verb` in a game that sets verbs for others; a hook at an order
  between 60 and 66 that is not one of the defaults (it may be right, and
  then it says so in `relies_on`); a hit type in a weapon file that nothing
  declares.
- **Tests:** a lexlegis law with a model over types, chains, sources and the
  order, run with the fantasy kit and with the cyberpunk fixture (a fantasy
  word in the code fails it): no defense gives the amount unchanged; an
  immunity always gives 0, whatever else, and `floor = 1` does not change it;
  the percent step never gives more than `(1 + max_vuln / 100)` times the
  amount it was given (`amp_` and a conversion before it may raise that
  amount); every result is a whole number of 0 or more; a defense on a
  parent counts for a child and not the reverse;
  grants of two sources sum; a status's resistance ends with the status; a
  worn item counts only for a zone it covers and always with no zone; a
  removed hook drops that step; replacing `percent` by name; preview equals
  the applied amount with no roll; `pierce` cancels `resist`, never goes
  below 0, and with no `resist` does nothing; a conversion hook at order 30
  is seen by the defenses; a type with no declaration. Mutation tests run
  through `scripts/capped` in a capped container.
- **Accessibility:** the verb names the type at no cost in words, a defense is
  said only when it changes the result, `/defenses` reads in a fixed order,
  the numbers stay off the report unless asked, and a listener learns a
  monster's defenses the way a sighted player does, by what happens.
- **Cost:** one sum over sources for each defense lookup, done once for each
  hook and not for each source. The chain is at most 4 long. `Gear.sources` is
  already memoized for an event (ADR 0028).

## Not decided here

- **Absorption.** A type that heals its target ("fire heals a fire elemental")
  is a `modify` hook that turns the amount into a `living_heal`. Lode ships
  none.
- **A damage roll against a saving throw,** half damage on a pass, and the
  like. They are game hooks that change `amount`.
- **Damage over time by type.** Decided in ADR 0043. A DoT emits
  `living_damage` with a `type` and `dot = true`, and meets the defenses.
- **Learning a monster's defenses** by a skill or a bestiary. A game hook on
  `look` or a command.
- **Loot points for defenses.** The default score ignores them. A game that
  wants them writes `game/loot/score.lua` (ADR 0039).
- **Damage to items by type** (acid on armour). ADR 0022's `Condition.wear`
  called from an `after` hook.
- **Several parents** (a type that is both fire and magic). One parent only,
  today. A second is a tag a game hook can read.
- **The exact numbers.** `max_vuln`, `floor`, the band names and the word
  limit of the report kit are guesses to test with real players and listeners
  (PRD question 16).
