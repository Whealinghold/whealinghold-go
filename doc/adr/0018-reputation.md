# ADR 0018: Reputation

Status: proposed. Nothing is built. Owner: Andy.

## Context

A game wants to track how the world sees a character, on several named
measures at once, and in some cases per place. One public example is the
Rogue MUD reputation page: six measures (how known, how traceable, how
trusted, how feared, how watched, how hardened), a separate standing in each
city, effects that are modest, and titles that stay once earned. We take the
shape, not the numbers: that page gives none.

The first question is whether this is a driver feature. It is not, for the same
reason as stats (ADR 0015). The driver does mechanism and security. The lib does
policy and content. What a measure is called, how fast it moves and what it
changes are content.

Facts we checked in the docs:

- `save_object`, `restore_object` and `list_objects` already save lib data,
  guarded by the master's `valid_save`, `valid_restore` and `valid_list`
  (`doc/driver/persistence.md`). A key family is one more entry in the
  `PROTECTED` table in `lode/master.lua`.
- A saved value is one table, at most 1 MiB. The store queue holds 1024 jobs.
  When it is full, `save_object` raises an error. The driver does not retry.
- `doc/lib/conventions.md`: `std` owns relationships and events. The game owns
  quantities. A measure is a quantity, so it cannot live in `std`.
- ADR 0015 proposes a stats daemon with memory counters and batched flushes.
  It allows only `add` and `max`, because those merge in any order.
  Reputation goes down as well as up, so it cannot use that rule.
- ADR 0017 (proposed) adds named pulses. Nothing ticks for every character
  today.

- Areas are flat today: one directory is one area, and nested areas or
  regions are left open (ADR 0014). A town's heat that also warms its region
  needs a tree, so this ADR asks for one small addition to areas.

We have not measured how often reputation would change in real play, and we
have not tested how close the queue gets under load.

## Decision

- **A lib daemon, no driver change.** `lode/daemons/reputation.lua`, like
  `bugs.lua`. No new efun. Lode ships the mechanism, sensible defaults and an
  optional starter kit (see "Configuring it"), and no measure a game did not
  ask for.
- **The game defines the measures.** `game/config/reputation.lua` over
  `lode/defaults/reputation.lua` (settings and default texts, no measures).
  Each measure has an id (`a-z`, `0-9`,
  `_`, at most 32 characters), a spoken name, a short form, a `min`, a `max`,
  a `start`, a `scope` (`"global"`, `"place"` or `"faction"`), a `bubble`
  factor, named bands, and optionally a `decay`, a `rate` and `hidden = true`.
  Lode never reads a measure's meaning.
  Example, with names a game might pick:

      return { measures = {
        heat = { name = "Heat", short = "he", min = 0, max = 100, start = 0,
                 scope = "place", bubble = 0.5,
                 rate = { per = 60, max = 20 },
                 bands = { none = 0, low = 10, high = 50, extreme = 90 },
                 decay = { every = 3600, by = 1, toward = 0 } },
      } }

  The short form is explicit, so two measures may start with the same letter.
- **A place is an area, and areas nest.** A `place` measure keeps one value
  for each area. Areas gain one optional field, `parent`: the id of another
  area, so a town can name its region. The id of an area is its directory
  name. This is a small change to ADR 0014 (see Consequences). The tree has
  at most 8 levels and no cycles. A `parent` that is unknown, or that makes
  a cycle, is logged once and the area is treated as a root, as a broken
  `area.lua` already is. Lode never reads what a level means: town, region
  and kingdom are the game's words. A `place` measure needs a real area. An
  act in the default area (outside `game/domains/`) is refused.
- **Factions are a second tree.** A measure with `scope = "faction"` keeps
  one value for each faction. The game lists factions in the same file:
  `factions = { thieves = { name = "Thieves' Guild", parent = "underworld" } }`.
  A faction's `parent` follows the same rules as an area's: at most 8 levels,
  no cycles, a broken one becomes a root, and the same bubbling. Faction ids
  and area ids are separate, so one name may be both. A game uses a faction
  for a guild, a temple or a court, and an NPC that belongs to one asks
  `band(who, measure, { faction = id })`. Lode never reads what a faction is.
- **Signed `add`, clamped.** `add(who, measure, n, opts)` adds a positive or
  negative whole number and keeps the result between `min` and `max`. `get`
  and `band` read. One call may move a measure by at most `max_step` (a
  setting), so a bug or an exploit cannot swing it across the whole range.
  An exact value has its own call (see "Pardon and reset").
- **Bubbling up, at a reduced effect.** A `place` or `faction` measure with
  a `bubble` factor above 0 passes part of each change to the parent, then to
  its parent, up to the root. The node where it happened gets `n`. Each step
  up passes on the amount it got times the factor of the node it leaves
  (the measure's `bubble`, or a per-area one, see below), cut toward zero to
  a whole number. With a factor of 0.5 the parent gets `n * 0.5` and its
  parent `n * 0.25`. A small act does not reach the region, and a very small
  factor stops after a few levels. The factor is from 0 to 1. With 0 (the
  default) nothing bubbles. Rules:
  - Each area keeps its own number. A bubbled amount is added to the
    ancestor's stored value and clamped there, so a read is one lookup and
    no tree walk.
  - Bubbling goes up only. Heat in a region does not warm the towns in it.
    A game that wants the effective standing in a town asks `chain(who,
    measure, opts)`, which answers the values from the town up to the root,
    and combines them by its own rule.
  - `max_step` applies to `n` as given. Each area is clamped and decays on
    its own.
  - One call changes at most 9 values (the area and 8 ancestors), all in one
    step with no other change between them.
- **Pardon and reset.** `set(who, measure, n, opts)` puts a measure
  at an exact value, for a paid fine or a served sentence. The value is
  clamped to `min` and `max`. It is not cut by `max_step`, does not bubble
  and is not rate limited, so a pardon in a town leaves the region as it is.
  The game calls `set` again for the region if it wants that, and `chain`
  lists the areas. `reset(who, keep_titles)` returns every measure, place and
  faction to its start, for a rebirth or a wipe. It keeps earned titles
  unless `keep_titles` is `false`. Each `set` and `reset` writes a `slog`
  line with the calling file, the character, the measure, the old and new
  value and the reason.
- **Per-area tuning.** Some places are harsher than others. The config may
  say, for one area and one measure:
  `areas = { frontier = { heat = { gain = 0.25, bubble = 0 } } }`. `gain` (0
  or more, default 1) multiplies a change that happens in that area, before
  the cut to a whole number and before bubbling. It does not apply to an
  amount that bubbled in from below. `bubble` replaces the measure's factor
  for the step out of that area. A lawless frontier can record little heat
  or keep it at home. The tuning lives in the reputation config, not in
  `area.lua`, so the areas ADR needs no more fields. A faction may be tuned
  the same way under `factions`.
- **A rate limit against farming.** A measure may set
  `rate = { per = 60, max = 20 }`: in any `per` seconds, a character's
  changes to that measure at one node add up to at most `max`, counting up
  and down alike. A change that would pass the limit is cut to what is left.
  The rest is dropped, never queued. It is checked after `gain` and before
  bubbling, so farming one spot does not pay more at the region. It is kept
  in memory and not saved, so a restart gives a fresh allowance. At most 64
  windows are kept for each character. `set` and `reset` are not limited.
  Without `rate` there is no limit.
- **Hidden measures.** `hidden = true` keeps a measure out of the player's
  command and out of the default `on_band` sentence. It still works in `get`,
  `band` and `chain`, so game rules can use it, and staff see it. A hidden
  measure must not be the only way a player learns something they need in
  order to act. Hidden is for flavour and risk. Facts that matter stay in
  text (`doc/lib/conventions.md`, accessibility checklist).
- **Staff tools.** A staff command, in the folder of the role that may use it
  (`doc/lib/commands.md`), shows a character's measures (hidden ones too),
  sets a measure and resets a character. The names are open. It works on a
  character who is not online: the daemon loads the document, applies the
  change and flushes at once. It keeps the document in memory for 60 seconds
  (a setting) in case that player logs in, so a login and an edit cannot
  race. The command framework's audit line records who ran it.
- **Bands are the public face.** `band(who, measure, opts)` answers the name
  of the highest band whose number is at or below the value. The hook
  `on_band(who, measure, band, node, direction, via)` runs for each node
  whose band changed, with `via` set to `"direct"` for the node of the act
  and `"bubbled"` for an ancestor (more values under "Author API"). The
  default tells the player one short sentence, for a direct change only, so
  one act never speaks several lines. The game may say more for a bubbled
  change, or nothing. Prices, the watch, quests and every other effect are
  game code that asks `band` or `get`. Lode has no effects.
- **Titles are data over bands.** The game lists them in the same file:
  `titles = { renowned = { measure = "renown", band = "extreme" } }`. A title
  may add `place = "<area id>"` or `faction = "<id>"` to need that node.
  Without it, the band at any node counts, a region included. The daemon
  awards each title once when the band is reached, stores the id, and never
  removes it when the value falls. A title is shown through the game's title
  command.
- **One saved document for each character.** Key `reputation/<character>`,
  not part of `player/<name>` (the same reasons as stats: its own flush, its
  own access rule, no inventory rewrite). The owner is the character, not the
  account (ADR 0006).

      { v = 1, m = { heat = 12 }, p = { ["port-town"] = { heat = 40 } },
        f = { thieves = { respect = 30 } }, t = { "renowned" },
        at = 1780000000 }

  A value that equals its `start` is left out. At most 64 places and 64
  factions are kept, dropping the one that changed longest ago, so the
  document stays small. `at` is the time of the last decay, in seconds.
- **Only the daemon touches `reputation/`.** Add the prefix to `PROTECTED` in
  `lode/master.lua`, owned by `lode/daemons/reputation.lua`. Builder code reads
  copies through the daemon and cannot write, so a standing cannot be forged.
- **Memory first, flushed in batches, in order.**
  - A character's document is read when they enter the world. Changes are
    made in memory, and a changed character goes in a dirty set.
  - A timer flushes the dirty set (default 10 seconds, a setting). It also
    flushes at logout and in the `shutdown` apply.
  - Changes that arrive before the read finishes are held in a list and
    replayed in order when it arrives. Clamping does not commute, so they
    are replayed, never merged.
  - If `save_object` raises (a full queue) or the driver calls `save_failed`,
    the character stays dirty and is retried at the next tick, as `bugs.lua`
    does.
  - The dirty set and flush logic is shared with the stats daemon. Whichever
    is built first writes it as a small helper in `lode/util/`, and the other
    uses it.
- **Decay is lazy.** Nothing ticks for every character. The daemon applies
  decay when a document is loaded and when a measure is read or changed, from
  the seconds since `at`: the value moves toward `toward` by `by` for each
  `every` seconds, and never past it. Time is wall-clock seconds, so decay
  does not depend on a world's calendar and counts the time a player is
  offline (a game setting, `decay_offline`, turns that off). A later change
  may use pulses (ADR 0017) for anything that must act while nobody looks.
- **Output is plain and short.** The command (name open) says one sentence
  for each measure that is not hidden, in the order of the file, with the
  band word and no bar
  or colour: "Heat: low." `Text.pair` gives the number on request. A game
  setting `show = "band"` or `"number"` says which one the command uses by
  default. A band change is one sentence. Nothing in it is a timer or a
  countdown (`doc/lib/conventions.md`, accessibility checklist).

## Configuring it

The goal is rich behaviour in Lode that a game switches on, tunes or replaces,
with as little to write as possible. There are four steps, and each is
optional. Nothing is loaded or paid for until a game takes the first or the
second.

1. **Switch on the starter kit.** `kit = "starter"` in
   `game/config/reputation.lua`. The kit is a small, genre-neutral set of
   measures, bands, titles and texts in `lode/kits/starter/`.
2. **Override by id.** Change one value of one measure or act and leave the
   rest as shipped.
3. **Write your own** measures, acts and titles from the short form below.
4. **Add hooks, or subclass** a class from `game/std/` for anything the data
   cannot say.

### Overrides merge by id

`Config.get` replaces a whole top-level key (`doc/lib/layout.md`), which would
force a game to copy every measure to change one. So the reputation daemon
merges the tables that are keyed by id itself: `measures`, `acts`, `factions`,
`titles` and `areas`. A helper in `lode/util/config.lua` does it, so other
daemons can use it (faith does).

- An id only in the game's table is added. An id in both is merged **one level
  down**: each field the game gives replaces the shipped field, and the rest
  stay. A table inside an entry (`bands`, `decay`, `rate`, an act's list)
  replaces the shipped one as a whole, so what it says is exactly what it
  says. The rule is the same as `Config.get`, one level further in.
- An id set to `false` removes a shipped entry: `heat = false`.
- Other keys keep the `Config.get` rule, except `hooks` and `texts`, which
  merge by name, so a game may replace one hook or one sentence.
- A kit is the lowest layer. The order is: Lode defaults, then the kit, then
  the game.

### Defaults: the short form

A measure needs only what differs from these defaults, so
`heat = { scope = "place", bubble = 0.5 }` is a whole measure:

| Field | Default |
|---|---|
| `name` | the id with a capital: `heat` gives "Heat" |
| `short` | the first two letters of the id (a clash is a lint error that asks for a `short`) |
| `min`, `max`, `start` | 0, 100, `min` |
| `scope`, `bubble` | `"global"`, 0 |
| `bands` | `none` 0, `low` 10, `medium` 40, `high` 70, `extreme` 90 |
| `decay`, `rate`, `hidden` | none, none, false |

Settings have defaults too: `max_step` 25, flush every 10 seconds, decay
counts offline time, `show = "band"`, and a 60 second staff cache. An act
needs only its list: `theft = { { "heat", 5 } }`. An effect with no `place`
uses the area of the actor, and a title needs a `measure` and a `band`. The
numbers are proposals to tune against real play.

    -- a complete, working config
    return {
      kit = "starter",
      measures = { heat = { bubble = 0.3 } },   -- tune the kit's measure
      acts = { theft = { { "heat", 5 }, { "renown", -1 } } },
    }

### The starter kit

An optional reference kit, as the combat PRD plans for its own rules: use it
as it is, change it by id, or ignore it. It ships three global or place
measures, the three titles that go with their top bands, and the default
texts, and it ships no act, because an act is a game's rule. The owner
reviews its contents before it is built. A game with no `kit` key gets none
of it. Lode stays genre-neutral: the kit is data a game opts into, as species
bases are (ADR 0012).

### Texts are data

Every sentence Lode says lives in `texts`, in `lode/defaults/reputation.lua`,
with placeholders (`{measure}`, `{band}`, `{place}`, `{amount}`). A game
replaces one by key. A measure may carry its own `texts`, and a band its `say`
(see "Author API"), which win over the game's. Changing the wording of a
game, or translating it, needs no code.

### Hooks may sit on the measure

A hook in the config file is the game-wide one. The same hook placed inside a
measure wins for that measure. So an author who wants `on_band` to do
something only for Heat writes it inside Heat, and the rest keep the default.

## Author API

The aim: an author changes standing in one line, reads it in one line, tunes
it in one file and reacts to it with a hook. Rules for every call:

- **Declarative first.** What an act is worth, what a band says and what a
  band means for the game are data in `game/config/reputation.lua`. Code
  names an act (`Rep.act(who, "theft")`), so a designer changes a number in
  one place. `Rep` is `lode/util/rep.lua`, a thin module over the daemon, as
  `Prefs` is over its store.
- **The last argument is `opts`, and every field has a default.**
  `place` is an area id and defaults to the area of `who`. `faction` is a
  faction id and has no default. `reason` is free text for the log. `scale`
  multiplies the amounts of an act (a witness, a crowd). A measure of scope
  `place` with no area to use is an error, not a silent change.
- **`who` is a player object or a character name.** A name reaches a
  character who is offline: their document loads first, so the call answers
  at once with `held = true` and the change lands, in order, when it
  arrives. `Rep.ready(who, fn)` runs `fn` when the document is there, as
  `Prefs.store` does.
- **A wrong name fails at the call and says how to fix it.** An unknown
  measure, act, faction or band raises an error with a did-you-mean hint, as
  `room { }` does for a field. A bad config file logs once, names the entry,
  and ignores that entry. A check (`Rep.lint()`) returns every problem in
  the config, so a test can fail the build on one.
- **Every call answers something useful**, never a bare `nil`.

### Acts: the one-line way to change standing

The config names acts. Each act is a list of effects: a measure, an amount,
and optionally a faction or a place. `faction = "@"` takes the faction from
the call, so one act serves any guild.

    acts = {
      theft  = { { "heat", 5 }, { "renown", -1 },
                 { "respect", 3, faction = "thieves" },
                 { "respect", -2, faction = "city_watch" } },
      rescue = { { "renown", 3 }, { "honour", 2 },
                 { "respect", 3, faction = "@" } },
    }

An act may list opposing effects, so helping one side and angering its rival
is data, with no link between the two sides in Lode.

### Calls

Change (each answers `{ changes = { ... }, cut = { ... }, held = bool }`,
one entry in `changes` for each node that moved, with `from`, `to`, `applied`
and `via`; `cut` says `"rate"`, `"step"`, `"clamp"` or `"filter"` when an
amount was reduced):

- `Rep.act(who, act, opts)`: apply a named act.
- `Rep.add(who, measure, n, opts)`: one measure, when no act fits.
- `Rep.set(who, measure, n, opts)` and `Rep.reset(who, keep_titles)`.
- `Rep.preview(who, act_or_measure, ...)`: the same answer, applied to
  nothing. Authors use it to tune, and the staff command prints it.

Read:

- `Rep.get(who, measure, opts)`: the number.
- `Rep.band(who, measure, opts)`: the band name.
- `Rep.at_least(who, measure, band, opts)`: a yes or no by band order.
- `Rep.check(who, condition)`: see "Conditions" below.
- `Rep.data(who, measure, opts)`: a copy of the `game` table of the current
  band (see "Bands carry data").
- `Rep.chain(who, measure, opts)`: the values from the node up to the root,
  each with its node.
- `Rep.effective(who, measure, rule, opts)`: the chain combined by `"own"`
  (default), `"max"`, `"min"`, `"sum"` (clamped) or a function the game
  gives. The combination is the game's rule, so no one is the default.
- `Rep.describe(who, measure, opts)`: the spoken sentence, "Heat: low.", for
  a prompt field, an NPC line or a command.
- `Rep.titles(who)`, `Rep.measures()` and `Rep.bands(measure)`.

### Bands carry data

A band is a number (its lower bound), or a table with `at`, `say` and `game`:

    bands = { none = 0, low = 10,
              high = { at = 50, say = { up = "The watch knows your face.",
                                        down = "The watch loses interest." },
                       game = { price = 1.2, guards = 2 } } }

`say` is the default sentence for a change in that direction. It is short,
plain text for the player (a screen reader speaks it), with no timer.
Without `say` the default is "Your Heat is now high." `game` is opaque plain
data for the game, with the same limits as an area's (depth 4, 64 entries),
and Lode never reads it. A shop asks `Rep.data(player, "heat").price` and
never needs to know the band names.

### Conditions

`Rep.check(who, "heat < high and honour >= good")` answers a yes or no, and a
reason text for the player when it is no. The grammar is small: a measure, one
of `<  <=  ==  !=  >=  >`, a band name or a number, and optionally `@ node`
(`"respect >= 20 @ thieves"`). Terms join with `and`. A band name compares by
its order. `Rep.compile(text)` checks and caches a condition when the file
loads, so a typo in a door's rule is found at once, not when a player reaches
it. Exits carry rules (next section). Shops, quests and talk are game code that
calls `Rep.check` or `Rep.data`.

### Gating an exit

An exit may be a table in place of a path string:

    exits = {
      south = "game/domains/port/quay",
      north = { to = "game/domains/keep/gate", needs = "heat < high",
                deny = "The guards bar the gate." },
    }

`needs` is a condition as above and `deny` is the sentence the player hears
when it fails. Without `deny` the player hears "You can't go that way." The
pieces that exist today make this small:

- `Living:go` resolves the exit and calls `move`. It gains one step: when the
  exit has `needs`, it asks `here:can_pass(self, exit)` first.
- `Room:can_pass` has a dull default: true when the exit has no `needs`.
  With a `needs` it asks the reputation daemon, as `Room` already asks
  `lode/daemons/world` and `Area` asks the clocks daemon. `std` never reads a
  quantity. It passes a string to the daemon and hears yes or no.
- The builder layer's `exits` type accepts both forms and checks `needs` with
  `Rep.compile` when the room loads, with a did-you-mean error for a measure
  or band that does not exist.
- A rule that fails to compile, or names a measure that is gone, denies the
  exit and is logged once with the room and the exit. It fails closed, so a
  typo cannot let the wrong player through. The first test of a domain finds
  it at once.
- **Only exits are gated.** A teleport, `recall` and a staff move go through
  `move` and are not asked, so a rule can never trap a player or lock out
  staff. A game that wants a rule on a room itself overrides `can_pass`, or
  `accept`, in its own `game/std/` class.
- The exit stays in the "Exits:" line. Every reader hears the same facts, and
  the `deny` sentence explains why it is shut.
- An NPC reacts with the hook it has today, `on_greet(who)`, and reads
  `Rep.band` there.

### Hooks

Hooks are functions in the config file, under `hooks`. Each has a dull
default, so an author writes only the ones that matter.

    hooks = {
      filter    = function(who, measure, n, node, reason) ... end,
      on_change = function(who, measure, node, old, new, via, reason) ... end,
      on_band   = function(who, measure, band, node, direction, via) ... end,
      on_title  = function(who, title) ... end,
      on_limited = function(who, measure, node) ... end,
    }

- `filter` is the only one that runs before a change. It answers the amount
  to apply, or `0` to refuse. Default: the amount as given. Use it for a
  protected character, a newbie, a staff member or a rule such as "no heat
  in a safe room".
- `on_change` runs after every change to a node. Default: nothing.
- `on_band` runs when a node's band changes. Default: tell the player the
  band's `say` text, for `via = "direct"` on a measure that is not hidden.
- `on_title` runs when a title is awarded. Default: one sentence.
- `on_limited` runs when the rate limit cut an amount. Default: nothing.
- `via` is `"direct"` (the node of the act), `"bubbled"`, `"decay"`, `"set"`
  or `"reset"`. Decay is silent by default, because it is applied when a
  character loads or when a value is read, not at a time the player can
  expect.
- A node is a table, `{ kind = "area", id = "port-town" }`, `{ kind =
  "faction", id = "thieves" }` or `{ kind = "global" }`.
- **Hooks live in the config file**, so a game needs no subclass of a shipped
  daemon (a code file under `game/` cannot replace one in `lode/`). The
  overlay copies each top-level key as written (`lode/util/config.lua`), so
  a function in `hooks` arrives intact. It replaces the whole `hooks` table,
  so the daemon looks up each hook by name and uses its own default for any
  that is missing. A game file that cannot be read stops the boot, as for
  every config file. After an edit, `update("game/config/reputation")`
  reloads it: the daemon lints the new config and, if it has a problem, keeps
  the old one and logs why. A bad entry in a readable file is logged once and
  that entry is ignored.
- **Hooks are safe to write.** A hook runs under `pcall`. An error is logged
  once for that hook and counted (`reputation_hook_errors`, label `hook`),
  and the change stands. A slow hook is cut by the apply time limit like any
  other code.
- **A hook may change standing.** A change made inside a hook is queued and
  runs after the current change ends, at most 4 deep. Past that it is
  dropped and counted, so `on_band` of one measure moving another cannot loop.

### An example

A thief-and-watch game, in full:

    -- game/config/reputation.lua
    return {
      measures = {
        heat    = { name = "Heat", short = "he", scope = "place", bubble = 0.5,
                    min = 0, max = 100, start = 0,
                    rate = { per = 60, max = 20 },
                    bands = { none = 0, low = 10, high = 50 },
                    decay = { every = 3600, by = 1, toward = 0 } },
        respect = { name = "Respect", short = "re", scope = "faction",
                    min = -100, max = 100, start = 0,
                    bands = { hated = -100, wary = -30, neutral = -5,
                              friend = 30, trusted = 70 } },
      },
      factions = { underworld = { name = "The Underworld" },
                   thieves = { name = "Thieves' Guild", parent = "underworld" },
                   city_watch = { name = "City Watch" } },
      acts = { theft = { { "heat", 5 },
                         { "respect", 3, faction = "thieves" },
                         { "respect", -2, faction = "city_watch" } } },
      titles = { notorious = { measure = "heat", band = "high" } },
    }

    -- in a pickpocket command
    Rep.act(player, "theft", { reason = "pickpocket" })

    -- in the guard's greeting
    if not Rep.check(player, "heat < high") then guard:say("Halt.") end

    -- in a shop
    local price = base * (Rep.data(player, "heat").price or 1)

### The staff side

`Rep.preview` answers "what would this do", and the staff command prints it
as short sentences: "In Port Town, Heat 12 to 17. In Coast, Heat 3 to 5." The
staff command also lists a character's measures and their sources, so a
builder can see why a shop is dear. Its names are open.

## Consequences

- No driver change. The work is one daemon, one `PROTECTED` entry, a command,
  a guide in `doc/lib/` with the example above, a builder help topic
  (`lib/lode/help/builder/reputation.md`, added to the builder index) and a
  contract for the saved document.
- Areas change (an amendment to ADR 0014, made when this is built): the
  optional `parent` field in `area.lua`, and the calls `Area:id()`,
  `Area:parent()` (an area or `nil`) and `Area:ancestors()` (nearest first,
  at most 8). Lookups are cached per directory like the file itself. A game
  with no `parent` in any file has flat areas, and nothing else changes.
- `std` changes, small and neutral (an amendment to ADR 0007 and
  `doc/lib/objects.md`, made when this is built): the exit table form with
  `needs` and `deny`, `Living:go` asking `here:can_pass`, and the default
  `Room:can_pass`. A game that does not use reputation has no `needs` in any
  exit and nothing changes for it.
- ADR 0019 (religion) asks for four small additions here, made when it is
  built: `Rep.spend`, `decay.toward` of `"max"` or `"min"`, `tags` on an act,
  and an `act` event that lib daemons can subscribe to.
- Small changes to shared Lode code, made when this is built:
  `lode/util/config.lua` gains the merge-by-id helper, and `lode/kits/` is a
  new folder for optional starter data (`doc/lib/layout.md` lists it). A kit
  is data only and is read only when a game names it.
- The document has a `v` field. Lode still has no migration runner for its
  saved data (`doc/roadmap.md`), so the reader must accept older versions.
- A measure that a game removes from its config leaves a value in old
  documents. The daemon drops unknown ids when it loads and saves.
- Needs a lexlegis law with a model of measures over add, clamp, decay,
  restore with held changes, bubbling through a tree (including cut-off to
  zero, clamping at each level, a broken `parent` and a change of `parent`
  between calls), per-area `gain` and `bubble`, factions, `set`, `reset`,
  rate windows, hidden measures, acts, conditions, hooks (an error, a
  refusal, a change made inside a hook), a staff edit of an offline character,
  flush, a failed save, a full queue, logout, shutdown and titles, checked
  with mutation tests like `EncounterLaw`. Laws and mutation runs go through
  the capped runner (`AGENTS.md`).
- Reputation is personal data of a character. Deleting a character deletes its
  `reputation/` key. No standing leaves the server.
- Metrics use fixed labels only (the measure id, never a character or place):
  `reputation_changes`, `reputation_rate_limited`, `reputation_sets`,
  `reputation_flush_failures` and a gauge of the dirty set size.

## Not decided here

- **Who holds a standing.** A standing belongs to a character and is saved
  with it. An NPC or a faction holding standing towards another faction (a
  war between two guilds), and a standing shared by one account, are not
  covered. The measure and the tree would serve them. Only the saved document
  and the `who` argument would change.
- **Fractions.** Measures are whole numbers. A game that wants a finer scale
  picks a larger `max`. Fractions are left open under "Whole numbers".
- **Command names** (`/rep`, `/title`) and how they sit with the other
  commands and aliases.
- **Whole numbers at each level.** Cutting toward zero means ten acts of 1
  never reach a region, but one act of 10 does. Keeping fractions would fix
  that and make the saved numbers and the law's model harder to check.
- **Moving an area in the tree.** Values already bubbled stay where they
  are. Nothing is recomputed when a `parent` or a `bubble` factor changes.
- **Effective standing in a place.** Whether a town's prices should read the
  region's value too is a game rule (see `chain`). Lode may ship a helper
  later.
- **A downward flow** (region to town), and a place outside any area.
- **Rules on things other than exits.** Doors with locks, containers and
  items (beyond the `can_wear` that exists) are not gated here. `Rep.check`
  serves them in game code, and a later ADR can add fields.
- **A hidden exit.** A barred exit still shows in the exits line. A game that
  wants it gone needs a separate rule for what a player can see.
- **Write rate and flush interval.** Measure changes per player per minute in
  real play before fixing the interval and the `max_step` default.
- **Abuse beyond the rate limit.** Several characters feeding each other,
  and farming spread over many areas, are not stopped.
- **Offline decay.** Whether it should count wall-clock or world time.
- **An NPC's own opinion,** apart from its faction, and reputation that the
  members of a guild share.
- **Account totals**, leaderboards, and a way to give or share reputation
  between characters.
- **Several servers.** Memory values are only right with one game loop in one
  process.
