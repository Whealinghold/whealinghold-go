# ADR 0021: Equipment grades

Status: proposed. Nothing is built. Owner: Andy.

## Context

Players judge a piece of gear quickly: is it poor, good, or a prize? Another
MUD does this with eleven named grades, one for each band of ten item levels
(level 1, 10, 20 and so on to 100). Each grade has a colour. We take the
shape, not the names.

Decided with the owner:

- The levels are **item levels**, not character levels.
- There are **eleven grades**.
- The grade shows in **every item line**, as a word.

Facts we checked:

- Items today have `name`, `desc`, `ids`, `weight`, `persist`, `covers` and
  `game` (`lode/std/schema.lua`). They have no `level`. An NPC has a `level`
  field, and it is a separate thing.
- Wearing is built (`doc/lib/slots.md`, ADR 0012): `covers`, the slots and the
  hooks `can_wear` and `on_wear`. A grade does not change that.
- `std` owns relationships and events. The game owns quantities
  (`doc/lib/conventions.md`). What a grade is worth (damage, armour, price) is
  a quantity, so Lode cannot decide it.
- `Config.get` replaces a top-level key as a whole. `Config.merge_by_id`
  merges a table by id, and `false` removes an entry (`doc/lib/layout.md`). A
  table of grades keyed by id fits it.
- Colour is a second view of what the text says, never the only one
  (`doc/lib/conventions.md`). Colours are roles in the theme
  (`doc/lib/theme.md`), and a player's own choices win.
- ADR 0020 (proposed) has an event pipeline. Equipping can be one of its kinds.

## Decision

Grades are game data. Lode ships the mechanism: a small module that answers
"what grade is this item?", and one rule for how a grade is written in text.
A grade is a name and a band of levels. It carries no numbers.

**Lode ships no grade names.** Names such as "Fabled" or "Mythic" are fantasy
words, and the same lib must serve fantasy, science-fiction and cyberpunk
games (`doc/lib/conventions.md`: `std` owns mechanism, the game owns content).
The eleven names below are an optional **starter kit**,
`lode/kits/fantasy/grades.lua`. A game names the kit with `kit = "fantasy"` in
`game/config/grades.lua`, writes its own grades, or does both and overrides by
id. A game that does neither has no grades, so no item line has a grade word
and nothing changes for it.

### The table

`lode/defaults/grades.lua` ships an empty table: `return { kit = false,
grades = {} }`. The fantasy kit ships these eleven, keyed by id:

    return {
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
- `colour` is optional. A grade with no `colour` is unpainted. The shipped
  colours are roles named `grade_<id>` in the theme, so a player may change
  them with `/colour`. The colour words are chosen when this is built.
- The names are plain words that sort clearly in speech and start with
  different sounds. They are data, so a game may rename any of them. A
  cyberpunk game might write `stock`, `street`, `custom`, `military`,
  `prototype`, and a science-fiction game `surplus`, `standard`, `refit` and so
  on. The bands and the rules are the same for all.

A game sets `kit`, or writes grades, in `game/config/grades.lua`.
`Config.get("grades", { by_id = { "grades" } })` merges by id, over the kit if
one is named: a game may rename one grade, move a band, add a twelfth, or
remove one with `false`. It does not restate the table.

### Which grade an item has

- An item file may set `level` (a whole number from 1 to 1000). Items get
  the field in the schema, checked like other numbers. The scale is the
  game's: bands are only `from` numbers, so a game with five tiers writes five
  bands at 1 to 5, and a game with no levels sets `grade` by hand.
- An item file may set `grade` (a grade id) to override the band, for a
  unique item.
- The grade is: the item's `grade` if it has one, else the band of its `level`,
  else **none**. With no grades configured, it is always none. The band of a
  level is the grade with the highest `from` that is not above it. A level below
  every `from` takes the lowest grade. A level above the last band takes the
  last grade.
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

- `Item:short()` stays as it is: the bare name. A new `Item:label()` returns
  the name with its grade word. The lists and messages that name an item use
  `label()`: inventory, room contents, examine, the worn list, and the
  messages of pick up, drop, wear and remove. A line about an item with no
  grade is the same as today.
- The default puts the word after a leading article (`a`, `an`, `the`,
  `some`) and before the rest of the name, and `a` becomes `an` where the
  grade word needs it. One helper in `lode/util/text.lua` does it, so no
  author writes it. The place of the word is data: `texts.line = "{article}
  {grade} {name}"` in the grades config. A game, or a language with the
  adjective after the noun, changes the template and nothing else.
- The grade is a word, in a steady place. A listener hears it first in the
  noun phrase, and a braille display reads it without a symbol. Colour and a
  glyph are extra, and reader mode removes the glyph.
- The grade word is escaped like any name, so a game cannot put markup in it
  by accident.

### What a grade does not do

- It carries no stats, no price, no weight, no requirement. A game reads
  `Grades.of(item)` and decides. A game that wants "Mythic gear needs level 90"
  does it in `can_wear`, or in a hook on the `equip` event of ADR 0020.
- It does not decide drops. A game's loot table picks a level and the grade
  follows.
- It is not saved. `level` and `grade` come from the item file, as `covers`
  does. A persistent item keeps its class fields.

### Tooling

`Grades.lint()` is registered with `Lint.register("grades", fn)`, so `just
check-game` reports: an item with a `level` or a `grade` in a game that has no
grades; an unknown `kit` name; a game grade with no `name`; a `from` that is not
a whole number of 1 or more; two grades with the same `from`; an item whose
`grade` is not a known id; an item whose `level` is not a whole number from 1 to
1000; and a grade that no shipped item uses, as information only.

## Consequences

- No driver change. The work is `lode/defaults/grades.lua` (empty),
  `lode/kits/fantasy/grades.lua` (the eleven), `lode/util/grades.lua`, two
  fields in the item schema, `Item:label()`, the article helper in `text.lua`,
  the theme roles, a lint, a guide in `doc/lib/` and a builder help topic.
- Every place that names an item must use `label()`. That is a sweep of the
  lib (13 uses of `short()` today). A law or a test checks that no list line
  omits the grade word of a graded item.
- A game that sets no `level` and names no kit sees no change at all.
- Renaming a shipped grade id later breaks games that name it in `grade`, so
  the ids are part of the contract (`doc/contracts/`).
- Needs a lexlegis law with a model: the band of every level from 0 to 1100,
  an explicit `grade`, no grade, a merged table (rename, add, remove, move a
  band), a bad table keeping the last good one, and the article rule for each
  article and for words that start with a vowel. It is checked with mutation
  tests like `EncounterLaw`, run through `scripts/capped`.
- The `grade_<id>` roles add eleven entries to the theme. A preset may paint
  them or leave them plain.

## Not decided here

- **What equipment is worth.** Stats, armour, damage, durability, repair and
  set bonuses are quantities. They wait for player stats (ADR 0015), and a
  game may add its own before then.
- **Item levels that change.** An item that levels up in play would need its
  level saved. That is a different field and not part of this ADR.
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
