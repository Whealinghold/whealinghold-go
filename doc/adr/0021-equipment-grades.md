# ADR 0021: Equipment grades

Status: proposed. Nothing is built. Owner: Andy.

Revised after the design review of ADRs 0015 to 0026.

## Context

Players judge a piece of gear quickly: is it poor, good, or a prize? Another
MUD does this with eleven named grades, one for each band of ten item levels
(level 1, 10, 20 and so on to 100). Each grade has a colour. We take the
shape, not the names.

Decided with the owner:

- The levels are **item levels**, not character levels.
- There are **eleven grades**, one for each band of item level. The eleven
  belong to the fantasy kit. Lode ships none.
- The grade shows in **every item line**, as a word.

This ADR depends on ADR 0027 (kits, the item line and `label()`) and on
ADR 0020 (events). It does not wait for ADR 0015: gear numbers feed a
game's own rules, and they are not Lode stats.

Facts we checked:

- Items today have `name`, `desc`, `ids`, `weight`, `persist`, `covers` and
  `game` (`lode/std/schema.lua`). They have no `level`. An NPC has a `level`
  field, and it is a separate thing.
- Wearing is built (`doc/lib/slots.md`, ADR 0012): `covers`, the slots and the
  hooks `can_wear` and `on_wear`. A grade does not change that.
- `std` owns relationships and events. The game owns quantities
  (`doc/lib/conventions.md`). What a grade is worth (damage, armour, price) is
  a quantity, so Lode cannot decide it.
- `Config.get` overlays the game's config on Lode's defaults, and replaces a
  top-level key as a whole. `Config.merge_by_id` merges a table by id, and
  `false` removes an entry (`doc/lib/layout.md`). A table of grades keyed by
  id fits it. The kit layer (defaults, then kits, then the game) does **not**
  exist today. ADR 0027 documents it and it is not built. This ADR depends on
  it.
- Colour is a second view of what the text says, never the only one
  (`doc/lib/conventions.md`). Colours are roles in the theme
  (`doc/lib/theme.md`), and a player's own choices win.
- ADR 0020 (proposed) has an event pipeline. Equipping can be one of its kinds.
- A **level** is a number that Lode stores and shows as a band. ADR 0027
  ("Quantities that Lode holds are mechanism") allows this: Lode never
  compares it to a stat, never spends it and never decides what it does.

## Decision

Grades are game data. Lode ships the mechanism: a small module that answers
"what grade is this item?", and one rule for how a grade is written in text.
A grade is a name and a band of levels. It carries no numbers.

**Lode ships no grade names.** Names such as "Fabled" or "Mythic" are fantasy
words, and the same lib must serve fantasy, science-fiction and cyberpunk
games (`doc/lib/conventions.md`: `std` owns mechanism, the game owns content).
The eleven names below are part of the fantasy kit,
`lode/kits/fantasy/config/grades.lua` (ADR 0027). A game names the kit in
`game/config/kits.lua`, writes its own grades in `game/config/grades.lua`, or
does both and overrides by id. A game that does neither has no grades, so no
item line has a grade word and nothing changes for it.

### The table

`lode/defaults/grades.lua` ships an empty table: `return { grades = {} }`.
The fantasy kit ships these eleven, keyed by id. The kit's scale is item
levels 1 to 100:

    return {
      max = 100,
      grades = {
        crude    = { name = "Crude",    from = 1   },
        plain    = { name = "Plain",    from = 10  },
        sound    = { name = "Sound",    from = 20  },
        fine     = { name = "Fine",     from = 30  },
        keen     = { name = "Keen",     from = 40  },
        choice   = { name = "Choice",   from = 50  },
        noble    = { name = "Noble",    from = 60  },
        peerless = { name = "Peerless", from = 70  },
        storied  = { name = "Storied",  from = 80  },
        fabled   = { name = "Fabled",   from = 90  },
        mythic   = { name = "Mythic",   from = 100 },
      },
    }

- `name` is the word a player reads and hears. `from` is the lowest item
  level in the band. The grades sort by `from`, so the table needs no order.
  The ids are internal and are never shown. In ADR 0027 terms each grade is a
  **band** of item level. The id `fine` here is a grade id. It does not clash
  with the material band `fine` of ADR 0023, because a player reads the
  `name` and each id lives in its own table.
- `max` is the top item level of the scale. A game on another scale sets its
  own `max` and its own bands. The fantasy kit is a 1 to 100 scale, and Lode
  ships no scale of its own.
- `colour` is optional. A grade with no `colour` is unpainted. Lode's theme
  gets one generic role, `grade`. A kit may register roles of its own, such
  as `grade_keen`, with `Theme.role`, so a player may change them with
  `/colour`. **Not verified:** that the theme accepts roles that a kit
  registers. The colour words are chosen when this is built.
- The names are plain words that sort clearly in speech and start with
  different sounds. They are data, so a game may rename any of them. A
  cyberpunk game might write `stock`, `street`, `custom`, `military`,
  `prototype`, and a science-fiction game `surplus`, `standard`, `refit` and so
  on. The bands and the rules are the same for all.

With the kit layer of ADR 0027,
`Config.get("grades", { by_id = { "grades" } })` merges by id: defaults, then
the kits, then the game (each later layer wins). A game may rename one grade,
move a band, add a twelfth, or remove one with `false`. It does not restate
the table.

### Which grade an item has

- An item file may set `level`, a whole number. Items get the field in the
  schema, checked like other numbers. The level must lie within the scale of
  the bands: from the lowest `from` up to `max`. The scale is the game's:
  bands are only `from` numbers, so a game with five tiers writes five bands
  at 1 to 5 with `max = 5`, and a game with no levels sets `grade` by hand.
  The fantasy kit is a 1 to 100 scale. A level of 0, or a level above `max`,
  has no band. It is a lint error, and at run time it gives **no grade**.
  Lode does not clamp it.
- An item file may set `grade` (a grade id) to override the band, for a
  unique item.
- The grade is: the item's `grade` if it has one, else the band of its `level`,
  else **none**. With no grades configured, it is always none. The band of a
  level is the grade with the highest `from` that is not above it. A level
  outside the scale (below the lowest `from`, or above `max`) has no band and
  so no grade.
- An item with no `level` and no `grade`, or any item in a game with no
  grades, has **no grade**, and its line has no
  grade word. A pebble or a key is not "Crude".

### The module

`lode/util/grades.lua`, small and read-only:

- `Grades.of(item)` returns the grade id and its row, or `nil`.
- `Grades.list()` returns the rows, lowest first.
- `Grades.compare(a, b)` returns -1, 0 or 1 for two ids, so a game can say
  "at least Fine".
- `Grades.word(item)` returns the grade name or `""`.
- `Grades.lint()` for `just check-game` (see below).

It reads the config when it is first used and again after
`update("game/config/grades")`. A bad config stops nothing: the module keeps
the last good table and logs why.

### The grade in every item line

An item line says the grade as one word in front of the name:
"a Keen sword", "the Fabled crown". An item named "an axe" of Sound
grade reads "a Sound axe", and one of Fine grade reads "a Fine axe".

- `Item:short()` stays as it is: the bare name. The one function `label(item)`
  of ADR 0027 builds every item line, in the template `[count ]name[ (band)]`.
  The grade is part of the name: an adjective before the noun, as in the
  examples above. It is not a suffix, and this ADR adds no other text to the
  line. The lists and messages that name an item use `label()`: inventory,
  room contents, examine, the worn list, and the messages of pick up, drop,
  wear and remove. A line about an item with no grade is the same as today.
- The default puts the word after a leading article (`a`, `an`, `the`,
  `some`) and before the rest of the name, and `a` becomes `an` where the
  grade word needs it. One helper in `lode/util/text.lua` does it, so no
  author writes it, and a test covers each article and vowel case. The place
  of the word is part of the one template of ADR 0027 (`texts.line`), so a
  game, or a language with the adjective after the noun, changes the template
  and nothing else.
- The grade is a word, in a steady place. A listener hears it first in the
  noun phrase, and a braille display reads it without a symbol. Colour and a
  glyph are extra, and reader mode removes the glyph.
- The grade word is escaped like any name, so a game cannot put markup in it
  by accident.

### What a grade does not do

- It carries no stats, no price, no weight, no requirement. A game reads
  `Grades.of(item)` and decides. A game that wants "Mythic gear needs level 90"
  does it in a `can_equip` hook (ADR 0048, which keeps ADR 0012's
  `can_wear` as an alias), or in a `modify` hook on `item_equip`, the
  wearing event of ADR 0028.
- It does not decide drops. A game's loot table picks a level and the grade
  follows. ADR 0039 caps that level by an NPC's loot points.
- It is not saved. `level` and `grade` come from the item file, as `covers`
  does. A persistent item keeps its class fields.
- **Crafted quality does not change it.** The grade is class data, from the
  item level. A crafted item (ADR 0024) has a made quality of its own, shown
  in its own place. No hook lifts a grade.

### Tooling

`Grades.lint()` is registered with `Lint.register("grades", fn)`, so `just
check-game` reports: an item with a `level` or a `grade` in a game that has no
grades; a game grade with no `name`; a `from` that is not a whole number of 1
or more; two grades with the same `from`; a `max` below the top `from`; an item
whose `grade` is not a known id; an item whose `level` is not a whole number
from the lowest `from` to `max`; a template that breaks the order of ADR 0027;
and a grade that no shipped item uses, as information only. An unknown kit
name is reported by the kit check of ADR 0027.

## Consequences

- No driver change. The work is `lode/defaults/grades.lua` (empty),
  `lode/kits/fantasy/config/grades.lua` (the eleven), `lode/util/grades.lua`,
  two fields in the item schema, the grade part of `label()` (ADR 0027), the
  article helper in `text.lua`, the theme roles, a lint, a guide in `doc/lib/`
  and a builder help topic.
- **ADR 0027 comes first.** The kit layer in `Config.get`, and `label()`, are
  built there. This ADR is wave 1 of its build order.
- Every place that names an item must use `label()`. That is a sweep of the
  lib (13 uses of `short()` today). A law or a test checks that no list line
  omits the grade word of a graded item.
- A game that sets no `level` and names no kit sees no change at all.
- Metrics: none. Grades add no counter.
- Renaming a shipped grade id later breaks games that name it in `grade`, so
  the ids are part of the contract (`doc/contracts/`).
- Needs a lexlegis law with a model: the band of every level from 0 to 1100
  (levels outside the scale give no grade), an explicit `grade`, no grade, a
  merged table (rename, add, remove, move a band), a bad table keeping the
  last good one, and the article rule for each article and for words that
  start with a vowel. It is checked with mutation tests like `EncounterLaw`,
  run through `scripts/capped`.
- The theme gets one generic `grade` role. The fantasy kit may add roles of
  its own, if the theme accepts them (not verified). A preset may paint them
  or leave them plain.

## Not decided here

- **What equipment is worth.** Stats, armour, damage and price are
  quantities of the game. They feed the game's own rules and do not wait for
  ADR 0015. Durability and repair are ADR 0022, and set bonuses are ADR 0026.
- **Item levels that change.** An item that levels up in play would need its
  level saved. That is a different field and not part of this ADR. It is not
  decided, and no other ADR claims that a hook can change a grade.
- **Other kits.** Whether Lode ships a science-fiction or cyberpunk kit, or
  only the fantasy one and lets games write the rest. The kit folder makes
  either easy.
- **The article rule for other languages.** The helper handles English
  articles only.
- **More than one axis.** The design has one scale of grades. A game that
  wants rarity and quality as two words needs a second named scale. That is
  an addition, and nothing here blocks it.
- **A grade for an NPC, or for a room.** NPCs have a `level` that means
  something else. We do not grade them.
- **Colour values and glyphs.** Chosen when it is built, checked against the
  theme presets and reader mode.
- **Whether a quest or event may grant a grade change** to one item. The
  `grade` field is fixed in the file today.
