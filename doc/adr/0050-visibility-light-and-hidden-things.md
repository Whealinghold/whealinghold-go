# ADR 0050: Visibility, light and hidden things

Status: proposed. Nothing is built. Owner: Andy.

A room has a light level, a number from -100 to 100. A species sees a range of
that scale. A thing, such as an exit or an item, may be hidden until a
character notices it. One gate, `Vis.sees`, answers "can this viewer perceive
this?" for every list and every name a player can type. Lode supplies the
numbers, the gate, one find method and one notice. The game supplies what makes
a character notice more, and every rule of stealth.

Words such as vampire, torch and darkvision are example words only. Lode
names none of them (ADR 0027, vocabulary).

## Context

Facts we checked:

- `Room:describe` shows a room to any viewer, and `see_room()` shows it to a
  player (`doc/lib/conventions.md`). Nothing filters what a viewer may see.
- ADRs 0029, 0031 and 0034 each leave hidden exits open. ADR 0031 has one
  rule: a hidden exit is never sent in `Room.Info`, in `exits` or in `stubs`,
  and a message never holds a room the character does not know (the fog
  rule).
- ADR 0012 gives a species a body, tags and an opaque `game` table, composed
  from a `base`. ADR 0028 makes an item a source of effects only when it is
  worn or held, so a torch on the floor is not a source.
- ADR 0047 set the pattern for a number on an object, a percent or whole
  modifier that the caller removes, a dull default that a game overrides
  (`Living:capacity`), and a band list in config merged by id.
- ADR 0027 allows a few numbers as mechanism: Lode stores them, saves them,
  shows their band, and never compares one to a stat. It also has the
  `chardoc` helper for one saved document for each character.
- ADR 0013 has clocks and calendars, so a game may make a room's light follow
  the time of day. It needs no new hook for that (see Light).

What an author needs:

- A number on a room and on a light source, and a range on a species, with
  nothing else to write.
- Different peoples who see differently: one sees in the dark and is dazzled
  by the day, another is the reverse.
- Words for each band that the author can replace.
- A hidden door, a hidden item and a way to find it, in one field.
- A seam for stealth that a later ADR fills.

What a screen-reader player needs:

- Speech cannot be glanced at twice. The player is told once when what they
  can see changes, and is never left with nothing. Every outcome still gives
  an exits line.
- A hidden thing must not be told apart from a thing that is not there.
- No timer text. A torch that burns low is not announced until the band
  changes.

Alternatives we weighed:

- **A vision bonus that adds to the light** (an earlier draft). It cannot say
  that one people is dazzled by light that another finds normal. A range per
  species can, and a darkvision spell is a change to the range.
- **Light as a flag** (lit or dark). It has no middle, no magical dark and no
  reason for a torch to matter by how much.
- **A check inside `Object:move` or `describe`.** It would hide things from
  scripts and wizards. Perception belongs in the listing and naming paths.
- **Random perception rolls in Lode.** They are hard to test and hard to say
  aloud. Lode compares two whole numbers. A game that wants dice writes it in
  a hook.

## Decision

Light, sight range and concealment are whole numbers. One module,
`lode/util/vis.lua`, holds the rules. The gate is `Vis.sees`. No driver
change.

### Light

- Light is a whole number from -100 to 100. 0 is the default.
- **`Room:light()`** returns the room's own light. The default reads
  `self.light` (0 if unset). A game class overrides it, for example to follow
  a clock (ADR 0013). `Room:light()` must be pure and quick.
- **A source.** An item may set `light = n`, a whole number from -100 to
  100 (negative is a darkness source), and `lit`, which is a saved boolean,
  default `true`. A source counts when it is in the room, or carried by a
  living in the room, and not inside a closed holder (ADR 0048,
  `can_see_in`). An item with `light` and `lit = false` counts for nothing.
  Putting a flame out is a game rule. It sets `lit` with `Vis.set_lit(item,
  bool)`, which also runs `Vis.touch` (below). Lode has no fuel.
- **`Vis.light(room)`** is `Room:light()` plus the `light` of every counting
  source, clamped to -100..100. It visits at most `vis.walk_cap` objects
  (default 200). Past that it stops and uses what it has, and the cap is
  counted in a metric.
- The light of a room is **shared**. A lit torch lights the room for every
  viewer in it, including one it blinds.
- Light is worked out when asked and is not saved. The lit state is saved
  with the item (it is part of the item's own state).

### Bands

A band is the name of a stretch of light. `game/config/vis.lua` over Lode's
defaults, each kit, then the game, merged by id (ADR 0027):

    bands = {
      { id = "beyond_dark",   from = -100, name = "unnaturally dark" },
      { id = "pitch",         from = -50,  name = "pitch black" },
      { id = "dark",          from = -25,  name = "dark" },
      { id = "dim",           from = 0,    name = "dim" },  -- the default
      { id = "lit",           from = 25,   name = "well lit" },
      { id = "bright",        from = 50,   name = "brightly lit" },
      { id = "beyond_bright", from = 76,   name = "unnaturally bright" },
    }

- `from` is the low end of the band. A band runs up to the next `from`. The
  first must be -100. A band id is not an outcome name: the band `dark` and
  the outcome `dark` are separate things.
- `name` is what is spoken. The `id` is never shown. An author may rename
  any band, move an edge, add or drop bands, and give a band its own `say`
  (below). The fantasy kit renames the two `beyond_` bands.
- A band is only a name. It changes no rule. What a viewer can see is the
  range below. The default light, 0, is in the band `dim`, and the default
  range gives full detail there, so "dim" is only a word. A game that wants a
  plain room to read as "well lit" moves the edges.

### Sight

- **`Living:sight()`** returns two whole numbers, `from` and `to`, each in
  -100..100, with `from <= to`. The default reads the species' `sight` field
  (ADR 0012): `sight = { from = -100, to = 0 }` is a people who see in the
  dark and are dazzled by the day, and `sight = { from = -50, to = 50 }` is
  a people who see what most people see. A species without `sight` uses
  `vis.sight` from the config (default -50 to 50). A game class may override
  `sight()` to read its own stats.
- **Modifiers.** `Sight.mod(who, id, { from = -40 })` adds to the ends of
  the range, and `Sight.unmod(who, id)` removes it. The fields are `from`
  and `to` (each a whole number, positive or negative), or `blind = true`.
  Modifiers on one living add. The result is clamped to -100..100 and kept
  as `from <= to`. A `blind` modifier makes the outcome `blind` (below)
  whatever the light.
- **Amendment (ADR 0052):** a `blind` grant (ADR 0028) counts as a `blind`
  modifier, so a status can blind with no caller to remove it.
- A modifier has **no timer**. The caller removes it, as with ADR 0047's
  weight modifiers: the end of a skill effect (ADR 0045) or of a status
  (ADR 0028). Modifiers on a player belong to the status that set them and
  are not saved on their own. An NPC's are not saved.
- **`Vis.touch(who)`** works out the living's outcome again and, if it
  changed, says the one sentence (below) and sends the notice
  `sense_change`. It is the **one owner** of `sense_change`: nothing else
  sends it (ADR 0052
  adds hearing to the same call). It runs:
  - on a call to `Sight.mod`, `Sight.unmod` or `Vis.set_lit`;
  - for each living in the room, when an item with `light` enters or
    leaves the room, or enters or leaves a holder there (`Room:_enter`
    and `_leave`, and the holder's);
  - from `Gear.changed` (ADR 0028), so a status or a worn item that
    starts or ends a grant is covered;
  - for a room whose `Room:light()` follows a clock, from the game's
    clock subscriber (`Vis.touch_room(room)` touches each living in it).
    A game that does not call it is still right at the next `look` or
    move, which works the outcome out again.
  So the outcome is right before the next command.

### The outcome and the detail

`Vis.outcome(who, room)` returns an outcome and a detail. Let `L` be
`Vis.light(room)`, and `from` and `to` be `who:sight()`.

| Outcome | When | Detail |
|---------|------|--------|
| `blind` | a `blind` modifier | exits only |
| `dark` | `L < from` | exits only |
| `dazzled` | `L > to` | exits only |
| `seen` | `from <= L <= to` | `partial` or `full` |

- **`edge`** is one setting (default 25) for both ends. A `seen` outcome
  is `partial` if `L` is less than `edge` above `from` or less than `edge`
  below `to`. If the range is narrower than `2 * edge` it is always
  `partial`. Otherwise it is `full`.
- **Exits only** shows the outcome's sentence and the room's exits line.
  It shows the exits that the viewer can see (below). It shows no room
  description, no item and no living.
- **Partial** shows the room title, the exits and every item and living that
  the viewer can see, by their item lines (ADR 0027). It withholds the long
  description, the fine text of `examine`, and `read`. The sentence is the
  band name: "It is dim."
- **Full** is what `Room:describe` does today.
- A game with no `game/config/vis.lua` sees no change. The default light is
  0, the default range is -50 to 50 and 0 is deep inside it.

### What the player hears

- Sentences are in `texts.vis` and are data. Lode's defaults:
  - `dark`: "It is too dark to see."
  - `dazzled`: "It is too bright to see."
  - `blind`: "You cannot see."
- A band may carry a `say` that replaces the outcome's sentence for that
  band. A room may set `dark_desc` for the `dark` outcome in that room.
- **One sentence when the outcome changes,** not when the number changes.
  A character who moves from light 10 to 30 hears nothing. A character who
  goes from -40 to -60 with a -50 floor hears "It grows too dark to see."
  The changes that get a sentence are `seen` to `dark`, `seen` to `dazzled`,
  to or from `blind`, and back to `seen`. A change between `partial` and
  `full` is quiet. An NPC hears nothing.
- **One sentence, not two.** When the change comes from a status that has
  its own start or stop text (ADR 0052, "You are blinded for 3 rounds."),
  that text is the one sentence and the outcome's sentence is not sent.
- `look` with an outcome other than `seen` gives the sentence and the exits
  line. Reader mode says the same. No output relies on being redrawn.
- Darkness and brightness block no command by a rule of their own. A name is
  matched only against what the viewer can see (below), so in the dark
  `get sword` says "You don't see that here." Commands on what the viewer
  carries, and movement by an exit the viewer can see, still work. A game adds
  a `can_*` hook if it wants more.

### Hidden things

A thing may be hidden until someone notices it. It applies to an exit, an
item and (as the seam for stealth) a living.

- **`conceal`** is a whole number from 0 to 100 on an exit, an item or a
  living. 0 is the default and means not hidden. A door can be a secret
  door (ADR 0034): an exit with `door` and `conceal`.
- **`Living:notice()`** returns a whole number from 0 to 100. The default
  reads the species' `notice` field (default `vis.notice`, which is 0). A
  game class overrides it to read a skill. `Notice.mod(who, id, n)` adds
  to it and `Notice.unmod(who, id)` removes it, as for sight.
- **`search`** is a command. It notices everything in the room whose
  `conceal` is at most `notice() + vis.search_bonus` (default 25). It takes
  one action and uses no timer. It is the same number on each try, so a
  second `search` finds nothing more. A game that wants a roll adds a find
  rule (see "Finding and the notice").
  - **Its word is data** (ADR 0027, words come from `texts`): the verb is
    `texts.verbs.search` in `game/config/vis.lua`. A game renames it, or
    sets it to `false` to ship no verb and write its own command. This
    needs the change to `doc/lib/commands.md` and `Cmd` named in
    Consequences.
  - **With an outcome other than `seen`,** `search` can find hidden exits
    only, and no item and no living, because the gate hides them.
  - **When it finds nothing,** the sentence is `texts.vis.nothing` ("You find
    nothing."). It is the same whether the room holds a hidden thing out of
    reach or none at all. It never says "nothing more".
- **A passive find.** On entering a room, and when a hidden thing is moved
  into it, the viewer notices what has `conceal <= notice()`, with no
  command.
  - The gate also lets such a thing through without the found set (gate step
    2), so it stays seen while `notice()` is high. The found set is what keeps
    it seen after `notice()` drops. This is on purpose.
- **Found is remembered.** A hidden thing that a character has noticed
  stays noticed for that character.
  - For an **exit**, it is saved in the character's `vis` document
    (`chardoc`, ADR 0027), as the room id and the direction (ADR 0031).
    The document keeps at most 512 entries, and the oldest go first.
  - For an **item** or a **living**, it is kept in memory until the
    character leaves the game. Objects have no stable id across a restart
    (see "Not decided here").
  - **A living that hides again is not found any more.** A call to
    `Vis.conceal` on a living (a new hide, ADR 0051) clears every found
    entry about that living, for every viewer. So a re-hide gets a fresh
    test, and the found set never outlasts the hide it was about.
- **The sentence.** "You find a narrow door to the north." or "You find a
  small key." It is one short sentence from `texts.vis.found`.
- **Not told apart from absent.** A name that matches only a thing the
  viewer does not see gets the same refusal as a name that matches nothing:
  "You don't see that here." A hidden exit is also not listed, and
  `go north` says what a wall says. The game's own wall sentence is used.

### The gate

**`Vis.sees(viewer, thing)`** returns true or false, and is the one place
that decides. In order:

1. An outcome other than `seen` sees no item and no living. Exits are still
   seen, and step 2 applies to them.
2. A thing with `conceal` above 0 is seen only if the viewer has found it,
   or `conceal <= notice()`.
3. `viewer:can_see(thing)` may refuse. It is a policy function with a dull
   default of `true`, for a game's own rules such as a fog or an illusion.

It is used by:

- `Room:describe` and the exits line (and `Room.Info`, ADR 0031);
- the item and living lists of a room, and of a holder (ADR 0048);
- room lines about an actor ("Bo arrives.", "Bo takes a sword."):
  `Room:tell_room` asks the gate for each listener (ADR 0052), so a line
  never names a living the listener does not see;
- name matching in `take`, `drop`, `examine`, `look`, `give`, and every
  command that finds something by word. It is the same matching function for
  all, so there is no command that leaks. The match **skips** a thing the
  viewer does not see and goes on to the next one, so a hidden sword does
  not hide a seen sword of the same name. (Today `find_in` returns the
  first match, `lode/std/living.lua`. ADR 0060's `Target.find` replaces it:
  it is the one central function, and it calls this gate first.);
- one exception, **in a fight:** a fighter may name an opponent it is
  already fighting even when it does not see it (ADR 0040's steady
  names). The attack then has `sees = false` (ADR 0052). A fight line
  about an actor the listener does not see uses the "Someone" form of
  `Room:tell_room` (ADR 0052);
- `Map.route` (ADR 0031), which never routes through an exit the walker does
  not see;
- `who` and `tell` are **not** filtered. Presence on the server is not the
  same as being in the room.

A viewer's own inventory is not filtered. A character can always hold,
list and use what they carry, in the dark.

An NPC uses the same gate. A routine or a fight asks `Vis.sees(npc, who)`,
so a guard whose range does not cover the room does not notice who walks
in. What a guard does about it is ADR 0038's.

### Stealth: the seam

Stealth is not decided here. This ADR gives the seam:

- A **living** has `conceal` like any thing. `Vis.conceal(who, id, n)`
  and `Vis.unconceal(who, id)` set and remove a modifier, which adds to the
  living's own `conceal`. The gate reads it. `Vis.conceal` clears the found
  entries about that living (above). A game can already hide a
  character with it, and can end it when the character attacks.
- Lode ships no way to break it, no sounds, no opposed roll and no
  "you are spotted" rule. Those are ADR 0051's: cover spots, a watcher's
  attention state and `case`. It uses this seam and adds no second gate.
- `Vis.find` (below) is the one place a detection is decided.

### Finding and the notice

This ADR adds no event kind (ADR 0020, "What earns a kind", and the list
in ADR 0027). A find is decided by the one viewer, so it is a method. A
change of outcome is only heard by others, so it is a notice.

| Name | What it is | Data | When |
|------|------------|------|------|
| `Vis.find(who, thing, how)` | the one write of the found set | `how` is `passive` or `search` | when a hidden thing would be found |
| `sense_change` | a notice (`Events.notify`) | `who`, `sense` (`sight`), `from`, `to` (outcomes), `room`, `light` | by `Vis.touch` only, when a viewer's outcome changes (ADR 0052 adds `hearing`) |

- `Vis.find` asks the method `who:can_find(thing, how)`. The default
  checks `conceal` against `notice`, then calls each config function in
  `vis.find_rules` (merged by layer, ADR 0027). A rule may refuse with a
  sentence (a trap, a fog) or add a roll. A game class may override the
  method. `Vis.find` is the one write that adds to the found set. Nothing
  else adds to it. The one other change is the clearing by `Vis.conceal`
  (Hidden things). After the write it sends the notice `vis_find` with
  `who`, `thing` and `how`, for a quest or a counter.
- A subscriber of `sense_change` is for a game: fear of the dark, a
  fumble, a quest step. Lode ships no penalty. The outcome is in memory
  and is worked out again at login.

### Configuration

`game/config/vis.lua` over Lode's defaults, each kit, then the game:

    return {
      edge = 25,
      sight = { from = -50, to = 50 },   -- for a species with none
      notice = 0,                        -- for a species with none
      search_bonus = 25,
      walk_cap = 200,
      bands = { ... },                   -- see Bands
      texts = {
        dark = "It is too dark to see.",
        dazzled = "It is too bright to see.",
        blind = "You cannot see.",
        found = "You find {thing}.",
        nothing = "You find nothing.",
        verbs = { search = "search" },   -- false ships no verb
      },
    }

### Persistence

- The item's `light`, `conceal` and the exit's `conceal` come from the file.
  `lit` is saved with the item's state, in a reserved key (`_lit`), and only
  when it differs from the file.
- The character's found exits are in `vis/<name>` (`chardoc`). It is one
  document for each character, protected like the others (ADR 0027).
- The outcome, the band and modifiers on an NPC are not saved.

### Tooling and lint

`Lint.register("vis", fn)` reports:

- a `light`, `conceal`, `from`, `to` or `notice` that is not whole or is
  out of its range;
- a species with `from > to`, or with a range narrower than 20 (a warning);
- a `bands` list that does not start at -100, is not ascending, or has a
  duplicate id;
- a species whose range covers none of the light that the game's areas have
  (a warning, a scan of the room files, so it can miss some);
- an exit or item with `conceal` that no `search` or `notice` can reach
  (above `notice + search_bonus` for every species, a warning);
- a hidden exit that is the only way between two rooms of an area (a
  warning: a player may be shut out);
- a hidden exit with a `needs` text that cannot be met (ADR 0029);
- `conceal` on an item that a shop sells, a loadout gives or a recipe makes
  (an error: nobody could buy or find it);
- a `Sight.mod`, `Notice.mod` or `Vis.conceal` id that no code removes (a
  warning, a scan of the source, so it can miss some);
- `lit = false` on an item with no `light`.

### Metrics

One name, `vis{event}` (ADR 0027), with a fixed `event` label: `dark`,
`dazzled`, `blind`, `found_passive`, `found_search` and `walk_cap`. Six
values (ADR 0052 adds `deaf`). No room, item or band id is a label.

## Consequences

- No driver change. The work is `lode/util/vis.lua` (pure: `light`,
  `outcome`, `sees`, modifiers and bands), `Room:light`, `Living:sight` and
  `notice`, the `light`, `lit` and `conceal` fields and the `sight` and
  `notice` species fields in the schema, the gate in the listing and the
  naming paths, the `search` command, `Vis.find`, the config list
  `find_rules`, the notices `sense_change` and `vis_find`, the `vis`
  document, the
  lint, a guide `doc/lib/vis.md`, and a builder help topic.
- **Contracts change first** (`AGENTS.md`). The fields and calls are in
  `doc/lib/vis.md` (proposed). They move into `doc/contracts/object-model.md`
  (the item and exit fields), `doc/lib/species.md` (`sight`, `notice`),
  `doc/lib/objects.md` and `lib/lode/help/builder/` when they are built.
- **Other ADRs are amended.** ADR 0029: a hidden exit is an exit with
  `conceal`, and the open item points here. ADR 0031: the fog rule holds
  and a found hidden exit is a known exit. ADR 0034: a secret door is a
  door with `conceal`. ADR 0027: the vocabulary, the quantity list, the
  metric name and the build order. ADR 0012: the two species fields. ADR
  0038: an NPC uses the gate. ADR 0040: in a fight, a fighter may name an
  opponent it does not see (The gate).
- **Shipped verbs take their word from `texts`.** `doc/lib/commands.md`
  says a game file with a shipped verb is skipped, and `Cmd.add` raises for
  one, so a shipped `search` could not be renamed or removed. This ADR
  needs the rule of ADR 0027 there first: a shipped command whose word
  comes from a system's `texts` is registered under that word, or not at
  all when the word is `false`, and a game file may then take the freed
  verb. ADRs 0051 and 0053 need the same.
- **Soft dependencies.** Light, sight and the gate need nothing. The
  notices need ADR 0020. A timed light needs ADR 0013 and ADR 0017 only if a
  game builds it. A saved found set needs `chardoc` (ADR 0027). A closed holder
  hides a lit source only when ADR 0048 is built. A law runs with each
  absent.
- A game that writes its own listing and does not call `Vis.sees` has turned
  hiding off for that listing. The guide says so.
- Needs a lexlegis law with a model of rooms, sources, livings with ranges
  and a few hidden things: `Vis.light` with sums, negative sources, the
  clamp, a closed holder and the walk cap; each outcome at each edge of a
  range, including an empty overlap; the detail at `edge` and for a range
  narrower than `2 * edge`; a modifier that widens and one that narrows;
  `blind`; one `sense_change` for each change of outcome and none inside
  one, from a torch carried in or out, `Vis.set_lit` and a modifier;
  one sentence, not two, for a status that blinds; a re-hide that clears
  the found entries about a living; a name that skips a hidden thing and
  matches a seen one of the same name; `sees` for a hidden exit, item and
  living, found and not found;
  passive find and `search`, and the same result from a second `search`;
  a name that matches only a hidden thing refused as it is for no thing;
  a hidden exit in neither `exits` nor `stubs`, and in `exits` once found;
  a found exit that survives save and load; a find rule that refuses and
  an override of `can_find`; a `can_see` that refuses; and a viewer with a range
  that covers none of the rooms. It runs with no kit, with the fantasy kit and
  with the cyber test kit. It is checked with mutation tests through
  `scripts/capped` (`AGENTS.md`).
- Accessibility: the sentence comes once, when the outcome changes. Every
  outcome still says the exits. A hidden thing and an absent one sound the
  same. A found thing is one short sentence. No timer, no colour, and no
  output depends on being redrawn.

## Not decided here

- **Stealth and detection.** ADR 0051 (cover, attention, casing). This ADR
  gives the seam (`conceal` on a living and `Vis.find`).
- **Stable ids for items.** A found hidden item is forgotten at logout,
  because clones have none. A blueprint path plus a room id may work for
  fixed scenery.
- **Partial light for items.** A dark room where a lit torch lights only the
  carrier. Light is shared today.
- **Fuel and burn-down.** A timed light is a game rule over `lit`, a pulse
  (ADR 0017) and the `light` field.
- **Colour and the night sky.** Light is one number. Outdoor weather and the
  time of day are a game's `Room:light()`.
- **Sound and smell.** ADR 0052 does hearing (`deaf`, `can_hear`, a sense on
  room lines). Smell is not decided. The gate takes a viewer and a thing, and
  a further sense may follow.
- **Different range for each sense of one thing,** and a per-species `edge`.
  One `edge` is enough for now.
- **A rule that a seen thing is recognised** (a disguise). `can_see`
  can refuse, and that is all Lode gives.
- **The map for a dark room.** The map (ADR 0031) shows what the character
  knows. A dark room is known once visited, and is not redrawn.
