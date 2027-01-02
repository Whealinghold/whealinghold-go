# ADR 0018: Reputation

Status: proposed. Nothing is built. Owner: Andy.

Amended by ADR 0032 (an inline effect list for `Rep.act`, and a lint call for
it). The amendment is marked below.

Revised after the design review of ADRs 0015 to 0026.

## Context

A game wants to track how the world sees a character, on several named
measures at once, and in some cases per place or faction. One public example
is the Rogue MUD reputation page: six measures, a separate standing in each
city, modest effects, and titles that stay once earned. We take the shape, not
the numbers: that page gives none.

This is not a driver feature, for the reason given for stats (ADR 0015). The
driver does mechanism and security. The lib does policy and content. What a
measure is called, how fast it moves and what it changes are content.

Rules that now govern this ADR:

- **ADR 0020** (event pipeline): every change goes through an event with
  stages. Hooks are files. Core hooks and seals cannot be removed.
- **ADR 0027** (kits and shared rules): kits, the `chardoc` helper, deletion
  of character documents, the word "band", the metric budget and `texts`.
- **ADR 0030**: the driver deletes keys for real.
- **ADR 0029** (gated exits): the `needs` grammar and exit gating. They were
  in this ADR and moved out.

Facts we checked:

- `save_object`, `restore_object` and `list_objects` guard keys with the
  master's `valid_*` applies (`doc/driver/persistence.md`). A saved value is
  one table of at most 1 MiB.
- `Config.merge_by_id` and `Config.get(name, { by_id = ... })` are built
  (`lib/lode/util/config.lua`). Merging by id needs no new helper.
- Merging by id gives a plain table. Iterating it with `pairs` loses the file
  order, so an order that a listener hears needs an explicit field.
- Areas are flat today (ADR 0014). A town's heat that also warms its region
  needs a tree.
- `log` is the lib efun for a log line. `slog` is the Go logger, not for lib
  code.
- We have not measured how often reputation would change in real play.

## Decision

- **A lib daemon, no driver change.** `lode/daemons/reputation.lua`, like
  `bugs.lua`. It ships the mechanism and neutral defaults and **no measure**.
  The game defines measures in `game/config/reputation.lua` over
  `lode/defaults/reputation.lua`, merged by id. A genre sample lives in
  `lode/kits/fantasy/` (ADR 0027) and is opt-in.
- **A measure is data.** Fields: an id (`a-z`, `0-9`, `_`, at most 32), `name`,
  `short`, `min`, `max`, `start`, `order`, `scope` (`"global"`, `"place"` or
  `"faction"`), `bubble`, `bands`, and optionally `decay`, `rate` and
  `hidden = true`. Defaults: `name` is the id with a capital, `short` the
  first two letters (a clash is a lint error), `min` 0, `max` 100, `start`
  `min`, `scope` `"global"`, `bubble` 0.
- **Bands** (ADR 0027 vocabulary). A band is a number (its `from`) or a table
  with `from` and `name`. The Lode default is neutral: `none` 0, `low` 10,
  `medium` 40, `high` 70, `extreme` 90. `band(who, measure, opts)` answers the
  band with the highest `from` at or below the value.
- **Steady order.** `measures`, and the factions and ranks of ADR 0019, carry
  an `order` number. Every list that a player hears is sorted by `order` and
  then by id, never by `pairs`.
- **Examples are examples.** A "Thieves' Guild", a "City Watch" or a measure
  called `heat` are sample data in `lode/kits/fantasy/` and in the help, and
  never a Lode default. A chip-and-module fixture kit in the tests runs the
  same laws with no fantasy word (ADR 0027).
- **Whole numbers at each level.** Values are whole numbers. An amount that
  bubbles is cut toward zero. So ten acts of 1 never reach a region, and one
  act of 10 does. A game that wants a finer scale picks a larger `max`.
- **Signed `add`, clamped.** `add(who, measure, n, opts)` adds a positive or
  negative whole number and keeps the result between `min` and `max`.
  `set(who, measure, n, opts)` puts an exact value (a pardon). It does not
  bubble and is not limited. `reset(who, keep_titles)` returns every value to
  its start. Each `set` and `reset` writes a `log` line with the caller, the
  character, the measure, the old and new value and the reason.
- **A place is an area, and areas nest.** A `place` measure keeps one value
  for each area. **Amend ADR 0014** (in its own file, when this is built) with
  the optional `parent` field and `Area:id`, `Area:parent` and
  `Area:ancestors`. This ADR does not restate it. A `place` measure needs a
  real area (see "Calls" for what happens in the default area).
- **Factions are a second tree.** `factions = { id = { name, parent, order } }`
  in the same config. A `faction` measure keeps one value for each faction.
  The same limits as areas: at most 8 levels, no cycles, a broken `parent`
  becomes a root and is logged once. Area ids and faction ids are separate.
- **Bubbling, at a reduced effect.** A measure with `bubble` above 0 passes
  part of each change to the parent, then its parent. Each step passes the
  amount it got times the factor, cut toward zero. Bubbling goes up only. Each
  node keeps its own number and is clamped on its own, so a read is one
  lookup. One change touches at most 9 nodes, in one write. `chain(who,
  measure, opts)` answers the values from the node to the root. How to
  combine them is the game's rule. Lode adds no helper for it.

### Changes are events

Every change goes through ADR 0020. There is no hook system here.

- `Rep.act(who, act, opts)` emits **`living_act`** with
  `data = { who, act, tags, scale, effects }`. `effects` is the act's list, and
  `apply` applies each effect. A game or ADR 0019 tenets add or change
  effects with a **`modify` hook** on `living_act` (for example, a protected
  newcomer: scale 0). This is the old `filter`.
- Each effect emits **`reputation_change`** with
  `data = { who, measure, node, amount, via, bands }`. `via` is `"direct"`,
  `"bubbled"`, `"set"` or `"reset"`. Hooks by stage:

  | Stage | What runs here |
  |---|---|
  | `base` | Lode: resolve the node, scale the amount |
  | `modify` | game rules: a refusal, an amount change. Each change adds a reason with `ev:say` |
  | `cap` | tunable limits, and the rate window (core hook) |
  | `seal` | `max_step` (at most 25 by default) and the clamp to `min` and `max` |
  | `apply` | the write, with bubbling, in one step |
  | `after` | `on_band`, `on_title`, counters. They observe and may `ev:emit` |

- `max_step` and the clamp are in the **seal**, so no game file can lift them.
  The rate window is a **core hook**. `set` and `reset` skip both.
- **Every hook change needs a reason** (`ev:say`), as ADR 0020 requires.
- **`on_band`, `on_title` and `on_change`** are `after` hooks, files under
  `game/hooks/reputation_change/`. Lode's default `after` hook tells the player
  a band change. A decay change is silent. A hidden measure is never spoken.
- **Bands crossed in one act are ONE spoken sentence.** The `apply` of
  `living_act` collects the band changes of all its effects, and the emitter
  joins them into one line within the report's word budget, in measure order.
  The rest go to the log. One act never speaks several lines.
- **A hook may change standing** only from an `after` hook, by calling `Rep`
  or with `ev:emit`. The pipeline queues either one as a follow-up and limits
  the depth (ADR 0020, "Who may write, by stage"). The `apply` of
  `living_act` runs each `reputation_change` nested, so it can collect the
  band changes. An `after` hook that awards a title writes through this
  daemon's own API, which ADR 0020 allows. This ADR has no queue of its own,
  and no `pcall` wrapper and no error metric of its own.

### Rate limit and abuse

- A measure may set `rate = { per = 60, max = 20 }`: in any `per` seconds,
  changes to that measure **at one node** add up to at most `max`, up and down
  alike. The rest is cut to what is left and dropped. It is checked before
  bubbling, so farming one spot does not pay more at the region.
- **Windows are in memory and are not saved.** A logout keeps no window, so a
  relog gives a fresh allowance. We accept this: a relog costs a player time,
  and the `max_step` seal still bounds each call. A restart does the same.
- **There is no total across nodes** for one measure. Farming spread over many
  areas is not stopped. We accept it for now (see "Not decided"). At most 64
  windows are kept for each character.

### Decay

- Decay is **lazy**. `decay = { every = 3600, by = 1, toward = 0 }`, where
  `toward` is a number, `"max"` or `"min"` (ADR 0019 needs the last two for a
  pool that refills). The value moves when a document is loaded and when a
  measure is read or changed, from the seconds since `at`.
- **Time is wall-clock seconds, and offline time counts.** This is decided. A
  setting `decay_offline = false` turns it off.
- **A read does not write.** Decay computed on read does not mark the document
  dirty (ADR 0027 `chardoc`). It is saved with the next real change.
- **Decay is silent**, except for wrath in ADR 0019: a wrath that decay
  caused is told **at login only**, as one line.

### Acts, calls and conditions

An act is data: a list of effects, each a measure, an amount and optionally a
`faction` or `place`. `faction = "@"` takes the faction from the call. An act
may carry `tags` (opaque words). An act may list opposing effects, so helping
one side and angering its rival is data. Example (a sample, not a default):

    acts = { theft = { { "heat", 5 }, { "respect", -2, faction = "watch" } } }

Calls. Each change answers `{ changes, cut, held }`, and every call answers
something useful, never a bare `nil`:

- `Rep.act`, `Rep.add`, `Rep.set`, `Rep.reset`.
- `Rep.spend(who, measure, n, opts)`: take `n` only if there is enough, and
  answer yes or no. It needs a **loaded document** and refuses otherwise
  (ADR 0019 needs it for grace).
- `Rep.get`, `Rep.band`, `Rep.at_least`, `Rep.chain`, `Rep.describe`,
  `Rep.titles`, `Rep.measures`, `Rep.bands`.
- `Rep.check(who, text)` and `Rep.compile(text)`: the measure terms of the
  `needs` grammar of ADR 0029.
- `opts`: `place` (default: the area of `who`), `faction`, `reason`, `scale`,
  `tags` (a list of opaque words, added to the act's own).
- **Amendment (ADR 0032): an inline act.** `Rep.act(who, act, opts)` takes
  `act` as an act name or as a list of effects in the same form as a named
  act: `{ { "heat", 5 }, { "respect", -4, faction = "watch" } }`. The effects
  may name several measures and factions, and an amount may be negative.
  `faction = "@"` takes `opts.faction`. An inline list is treated as an act
  with no name: `living_act` carries `act = nil`, the list as `effects`, and
  the `tags` and `reason` of `opts`. Every seal, `modify` hook, rate window and
  band sentence applies as for a named act. It exists so a quest, or any data
  file, can carry an effect list beside its own fields and need no entry in
  the reputation config.
- **Amendment (ADR 0032): `Rep.effects_lint(list) -> problems`.** It checks a
  list without applying it: an unknown measure, faction, node or band, a bad
  amount, and a `faction = "@"` that needs a call (a warning for a static
  list). Each problem has a did-you-mean hint. A data file's field check calls
  it at load. `Rep.lint()` is unchanged.
- **`who`** is a player or a character name. A name reaches an offline
  character through `Chardoc.edit` (ADR 0027), the one path for editing an
  away character: the call answers `held = true`, and the change lands in
  order, one edit at a time, with a login waiting behind the queue. The
  event runs as usual. Its `apply` is the edit's pure function.
  `Rep.ready(who, fn)` runs `fn` when it is there.
- **A wrong id fails at the call** with a did-you-mean hint. **`Rep.act` in
  the default area** (outside `game/domains/`) for a `place` measure is a hard
  error in a command path. So `Rep.act` does not raise for it. It returns
  `false` and a reason and logs once. A caller that wants a hard error uses
  `pcall` around `Rep.add`, which does raise. Commands use the `false`.
- `Rep.lint()` returns every config problem, so a test can fail the build.

### Hidden measures and titles

- `hidden = true` keeps a measure out of the player's command and out of every
  spoken sentence. It still works in `get`, `band` and `chain`, and staff see
  it. A hidden measure must not be the only way a player learns a fact they
  need in order to act (`doc/lib/conventions.md`).
- **Titles** are data over bands: `titles = { renowned = { measure = "renown",
  band = "extreme" } }`. An `after` hook awards a title once when the band is
  reached, stores its id and never removes it. A title has no place or faction
  qualifier.

### The saved document

One document for each character, key `reputation/<character>`, by `chardoc`
(ADR 0027). It registers with `Characters.register("reputation/")`. That adds
the prefix to `PROTECTED`, and the deletion of a character deletes it (see
"Consequences"). The owner is the character, not the account (ADR 0006).

    { v = 1, m = { renown = 12 }, p = { ["port-town"] = { heat = 40 } },
      f = { thieves = { respect = 30 } }, t = { "renowned" },
      q = { ... }, at = 1780000000 }

- A value equal to its `start` is left out. `at` is the time of the last
  decay.
- **Unknown ids are quarantined, not dropped.** A measure, place, faction or
  title that the config does not know goes in `q`, is written back unchanged
  and is not read. A typo or a disabled kit must not erase standing. It
  returns when the id does. `q` holds at most 64 entries. Past that, the
  daemon logs and keeps the newest.
- **Eviction.** At most 64 places and 64 factions are kept. When a new node
  would pass the limit, the daemon evicts the node **nearest to its start
  value** (the least to lose), ties by id, and logs it once for the
  character. No per-node stamp is needed.
- **A newer `v` is never overwritten**, and a failed read never flushes. Both
  are `chardoc` rules (ADR 0027). Older versions are read and upgraded on the
  next save.
- A document flushes in slices and at logout and shutdown, by `chardoc`.
  Changes before the read finishes are held and replayed in order, never
  merged, because clamping does not commute.
- **Staff tools.** A staff command, in the folder of the role that may use it,
  shows a character's measures (hidden too), sets a measure and resets a
  character. It works on an offline character through `Chardoc.edit`
  (ADR 0027): the document is read, the change applies and is saved at once,
  and a login of that name waits until it is done. The audit line of the
  command framework records who ran
  it. `Events.preview` gives the staff command a "what would this do" answer.

### Output

- The player's command (name open, set by `texts`) says one sentence for each
  visible measure, in `order`, with the band's name and no bar or colour:
  "Heat: low." `Text.pair` gives the number on request. `show = "band"` or
  `"number"` is the default.
- A band change is one sentence. No timer or countdown. Every sentence is a
  key in `texts`, with placeholders (`{measure}`, `{band}`, `{place}`), so the
  wording or a translation needs no code.

## Consequences

- No driver change. The work is one daemon, `Rep`, the `living_act` and
  `reputation_change` kinds with their seals and core hook, a staff command, a
  guide `doc/lib/reputation.md`, a builder help topic and a contract for the
  saved document.
- **Written at build time, not here:** the guide holds "Configuring it" (how
  to switch on the kit, override by id and write measures), the table of
  defaults, a worked example and a staff-side section. They were in the first
  draft and belong in `doc/lib/reputation.md`.
- **Amend ADR 0014** for `parent`. Exit gating and the `needs` grammar are in
  ADR 0029. ADR 0019 needs `Rep.spend`, `decay.toward` of `"max"` or `"min"`,
  and `tags` on an act. All three are in this ADR.
- **Dropped as not needed yet:** per-area `gain` and `bubble` tuning,
  `Rep.effective`, `Rep.preview` (use `Events.preview`), title qualifiers and
  `Rep.data` with game tables on bands.
- **Deleting a character.** The driver deletes the key (ADR 0030).
  `Characters.forget(name)` stops saves, then deletes every registered family,
  including `reputation/` (ADR 0027). A reused name finds no document.
  Reputation is personal data, and no standing leaves the server.
- The document has a `v` field, and Lode has no migration runner
  (`doc/roadmap.md`), so the reader accepts older versions.
- Needs a lexlegis law with a model of measures over add, clamp, decay (read
  does not write), restore with held changes, bubbling through a tree (cut to
  zero, clamping at each level, a broken or changed `parent`), factions, `set`,
  `reset`, `spend`, rate windows, hidden measures, acts, `modify` and `after`
  hooks on both kinds, coalesced band sentences, quarantine, eviction, a
  newer version, a staff edit of an offline character through
  `Chardoc.edit` and a login that races it, a failed save and
  shutdown, and titles. The law runs with no kit, the fantasy kit and the
  chip-and-module fixture. Mutation tests as for `EncounterLaw`, through
  `scripts/capped`.
- **Metrics:** one name, `reputation{event}`, with the fixed values `change`,
  `cut`, `set`, `reset`, `title`, `quarantined`, `evicted` and `flush_failed`.
  Never a measure, place or faction id (ADR 0027).
- Accessibility: one short sentence for one act, in a steady order, the same
  words everywhere, no timer, and hidden measures never spoken.

## Not decided here

- **Kills.** ADR 0040's `living_die` is the event a kill step or a
  reputation change hooks, in `after`. It carries `killer` and
  `contributors`. Lode adds no rule.

- **Who holds a standing.** An NPC or faction holding standing towards another
  faction, and a standing shared by an account.
- **Command names** and how they sit with the other commands.
- **Moving an area in the tree.** Values already bubbled stay where they are.
- **A downward flow** (region to town), and a place outside any area.
- **Rules on other things than exits.** See ADR 0029.
- **Write rate and flush interval.** Measure real play before fixing the
  `max_step` default and the flush slice.
- **A total limit across nodes** for one measure, and several characters
  feeding each other.
- **An NPC's own opinion,** account totals, leaderboards, and sharing standing
  between characters.
- **Several servers.** Memory values are only right with one game loop in one
  process.
