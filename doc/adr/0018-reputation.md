# ADR 0018: Reputation

Status: proposed. Nothing is built. Owner: Andy.

Amended by ADR 0032 (an inline effect list for `Rep.act`, and a lint call for
it). The amendment is marked below.

Revised after the design review of ADRs 0015 to 0026. Split into two phases
after the review of the proposed ADRs: phase 1 ships alone, and phase 2 adds
to it (see "Decision: the phases").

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

## Decision: the phases

The first draft was large for a first version. It is built in two phases.

- **Phase 1** is what the simplest game needs: measures, standing for each
  node (`global`, `place` or `faction`), bands, the author API (acts and
  calls), the two event kinds with their seals, decay, hidden measures, the
  saved document and deletion.
- **Phase 2** adds: bubbling up nested areas and factions (with the `parent`
  fields and `chain`), titles, the rate window, quarantine and eviction, and
  the staff command. Phase 1 depends on none of them.
- **Phase 1 ships alone.** Phase 2 adds to it and changes no saved field:
  it adds the fields `t` (titles) and `q` (quarantine) and keeps `version = 1`.
  Phase 1 code writes back any top-level field it does not know, so a
  phase 2 document read by phase 1 code loses nothing. The one migration:
  phase 2 moves unknown ids that phase 1 kept in place (below) into `q` at
  the next save.

## Decision: phase 1

- **A lib daemon, no driver change.** `lode/daemons/reputation.lua`, like
  `bugs.lua`. It ships the mechanism and neutral defaults and **no measure**.
  The game defines measures in `game/config/reputation.lua` over
  `lode/defaults/reputation.lua`, merged by id. A genre sample lives in
  `lode/kits/fantasy/` (ADR 0027) and is opt-in.
- **A measure is data.** Fields: an id (`a-z`, `0-9`, `_`, at most 32), `name`,
  `short`, `min`, `max`, `start`, `order`, `scope` (`"global"`, `"place"` or
  `"faction"`), `bands`, and optionally `decay` and `hidden = true`. Phase 2
  adds `bubble` and `rate`. Defaults: `name` is the id with a capital,
  `short` the first two letters (a clash is a lint error), `min` 0, `max`
  100, `start` `min`, `scope` `"global"`.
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
- **Whole numbers.** Values are whole numbers. A game that wants a finer
  scale picks a larger `max`.
- **Signed `add`, clamped.** `add(who, measure, n, opts)` adds a positive or
  negative whole number and keeps the result between `min` and `max`.
  `set(who, measure, n, opts)` puts an exact value (a pardon).
  `reset(who, keep_titles)` returns every value to its start. `set` and
  `reset` skip `max_step` (and, in phase 2, bubbling and the rate window).
  The clamp to `min` and `max` holds for every change. Each `set` and
  `reset` writes a `log` line with the caller, the character, the measure,
  the old and new value, the `via` and the reason. `opts.via` names who
  set it: `"set"` by default (staff and pardons), or the calling system's
  word, such as `"leave"` for ADR 0019. Only a `set` with `via = "set"`
  counts as `set` in the metric.
- **A place is an area.** A `place` measure keeps one value for each area. A
  `place` measure needs a real area (see "Calls" for what happens in the
  default area). Areas that nest are phase 2.
- **Factions.** `factions = { id = { name, order } }` in the same config. A
  `faction` measure keeps one value for each faction. Area ids and faction
  ids are separate. A faction's `parent` is phase 2.

### Changes are events

Every change goes through ADR 0020. There is no hook system here.

- `Rep.act(who, act, opts)` emits **`living_act`** with
  `data = { who, act, tags, scale, effects }`. `effects` is the act's list, and
  `apply` applies each effect. A game or ADR 0019 tenets add or change
  effects with a **`modify` hook** on `living_act` (for example, a protected
  newcomer: scale 0). This is the old `filter`.
- Each effect emits **`reputation_change`** with
  `data = { who, measure, node, amount, via, bands }`. `via` says where the
  change came from: `"direct"` (an act or `add`), `"set"`, `"reset"` and
  `"decay"` from this ADR, or a word that another system passes, such as
  `"echo"` and `"leave"` from ADR 0019. Bubbling (phase 2) is not a `via`: it
  happens inside the one `apply`, so no separate event exists for it. Hooks
  by stage:

  | Stage | What runs here |
  |---|---|
  | `base` | Lode: resolve the node, scale the amount |
  | `modify` | game rules: a refusal, an amount change. Each change adds a reason with `ev:say` |
  | `cap` | tunable limits |
  | `seal` | `max_step` (at most 25 by default), the clamp to `min` and `max`, and in phase 2 the rate window check |
  | `apply` | the write in one step, and in phase 2 bubbling and the rate window record |
  | `after` | `on_band`, counters, and in phase 2 `on_title`. They observe and may `ev:emit` |

- `max_step` and the clamp are in the **seal**, so no game file can lift
  them. `set`, `reset` and `decay` skip `max_step`. The clamp holds for
  every `via`.
- **Every hook change needs a reason** (`ev:say`), as ADR 0020 requires.
- **`on_band` and `on_change`** are `after` hooks, files under
  `game/hooks/reputation_change/`. Lode's default `after` hook tells the player
  a band change. A decay change is silent. A hidden measure is never spoken.
- **Bands crossed in one act are ONE spoken sentence.** The `apply` of
  `living_act` collects the band changes of all its effects, and the emitter
  joins them into one line within the report's word budget, in measure order.
  The rest go to the log. One act never speaks several lines. A measure
  may name a `phrase` function that turns its band change into the
  sentence and may ask for it to go first. ADR 0019 uses it for wrath.
- **A hook may change standing** only from an `after` hook, by calling `Rep`
  or with `ev:emit`. The pipeline queues either one as a follow-up and limits
  the depth (ADR 0020, "Who may write, by stage"). The `apply` of
  `living_act` runs each `reputation_change` nested, so it can collect the
  band changes in order (ADR 0020, "When order matters, nest in `apply`").
  A follow-up whose line must join the act's line passes a `done` callback
  (ADR 0020, "Results of a follow-up"). This ADR has no queue of its own,
  and no `pcall` wrapper and no error metric of its own.

### Decay

- Decay is **lazy**. `decay = { every = 3600, by = 1, toward = 0 }`, where
  `toward` is a number, `"max"` or `"min"` (ADR 0019 needs the last two for a
  pool that refills). The value is computed from the seconds since `at`.
- **Time is wall-clock seconds, and offline time counts.** This is decided. A
  setting `decay_offline = false` turns it off.
- **A read does not write.** `Rep.get`, `Rep.band` and the other reads
  answer the decayed value and do not mark the document dirty (ADR 0027
  `chardoc`).
- **Decay is written at two moments:** when the document is loaded (login,
  or `Chardoc.edit` for an away character) and just before a change to that
  measure. There the daemon emits one `reputation_change` with
  `via = "decay"` and the decayed amount, and its `apply` writes the value
  and `at`. So a band, or a wrath in ADR 0019, that decay crossed is found
  then, and the `after` hooks see it like any other change. A crossing that
  happens while nobody loads or changes the document waits for the next of
  those moments. **Decision for the owner:** decay crossings are found at
  load or at the next change, not at the moment they happen.
- **Decay is silent.** The default band sentence skips `via = "decay"`. The
  one exception is ADR 0019's wrath, which says one line when it is found.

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
- `Rep.get`, `Rep.band`, `Rep.at_least`, `Rep.describe`, `Rep.measures`,
  `Rep.bands`. Phase 2 adds `Rep.chain` and `Rep.titles`.
- `Rep.check(who, text)` and `Rep.compile(text)`: the measure terms of the
  `needs` grammar of ADR 0029.
- `opts`: `place` (default: the area of `who`), `faction`, `reason`, `scale`,
  `tags` (a list of opaque words, added to the act's own), and `via` for
  `Rep.set`.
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
  events run **inside the edit, after the document has loaded** (ADR 0020,
  "An event about something not loaded"): hooks read the loaded document,
  `apply` writes into it, and the edit then saves it. `Rep.ready(who, fn)`
  runs `fn` when it is there.
- **A wrong id fails at the call** with a did-you-mean hint.
- **A `place` measure in the default area** (outside `game/domains/`) has no
  real area to hold it. `Rep.act` does not raise for it: it returns `false`
  and a reason and logs once, and commands use that `false`. `Rep.add` raises
  for it, so a caller that wants a hard error calls `Rep.add`.
- `Rep.lint()` returns every config problem, so a test can fail the build.

### Hidden measures

- `hidden = true` keeps a measure out of the player's command and out of every
  spoken sentence. It still works in `get` and `band`, and staff see it. A
  hidden measure must not be the only way a player learns a fact they need in
  order to act (`doc/lib/conventions.md`).

### The saved document

One document for each character, key `reputation/<character>`, by `chardoc`
(ADR 0027). It registers with `Characters.register("reputation/")`, so the
deletion of a character deletes it (see "Consequences"). The owner is the
character, not the account (ADR 0006).

**Key protection.** `reputation/` is a `PROTECTED` entry in
`lib/lode/master.lua` with a list of owner files, written there by hand and
never changed at run time: `lode/daemons/reputation.lua`,
`lode/util/chardoc.lua` and `lode/daemons/characters.lua`. The list form is
the one ADR 0015 proposes, and `doc/contracts/master-object.md` changes
first. `Characters.register` adds nothing to `PROTECTED`.

    { version = 1, m = { renown = 12 }, p = { ["port-town"] = { heat = 40 } },
      f = { thieves = { respect = 30 } }, at = 1780000000 }

- A value equal to its `start` is left out. `at` is the time of the last
  decay.
- **Unknown ids are kept, not dropped.** A measure, place or faction that the
  config does not know stays where it is, is written back unchanged and is
  not read. A typo or a disabled kit must not erase standing. It returns
  when the id does. Phase 2 moves such entries into `q`, with a limit.
- **A limit on nodes.** At most 64 places and 64 factions are kept. A change
  that would add one more is refused, and the daemon logs it once for the
  character. Phase 2 replaces the refusal with eviction.
- **A newer `version` is never overwritten**, and a failed read never
  flushes. Both are `chardoc` rules (ADR 0027). Older versions are read
  and upgraded on the next save.
- A document flushes in slices and at logout and shutdown, by `chardoc`.
  Changes before the read finishes are held and replayed in order, never
  merged, because clamping does not commute.

### Output

- The player's command (name open, set by `texts`) says one sentence for each
  visible measure, in `order`, with the band's name and no bar or colour:
  "Heat: low." `Text.pair` gives the number on request. `show = "band"` or
  `"number"` is the default.
- A band change is one sentence. No timer or countdown. Every sentence is a
  key in `texts`, with placeholders (`{measure}`, `{band}`, `{place}`), so the
  wording or a translation needs no code.

## Decision: phase 2

Each part below adds to phase 1 and can be built alone.

### Nested areas, faction trees and bubbling

- **Areas nest.** **Amend ADR 0014** (in its own file, when this is built)
  with the optional `parent` field and `Area:id`, `Area:parent` and
  `Area:ancestors`. This ADR does not restate it.
- **Factions are a second tree.** A faction may name a `parent`. The same
  limits as areas: at most 8 levels, no cycles, a broken `parent` becomes a
  root and is logged once.
- **Bubbling, at a reduced effect.** A measure with `bubble` above 0 (default
  0) passes part of each change to the parent, then its parent. Each step
  passes the amount it got times the factor, cut toward zero. So ten acts of
  1 never reach a region, and one act of 10 does. Bubbling goes up only. Each
  node keeps its own number and is clamped on its own, so a read is one
  lookup. One change touches at most 9 nodes, in the one write of `apply`.
  `Rep.chain(who, measure, opts)` answers the values from the node to the
  root. How to combine them is the game's rule. Lode adds no helper for it.
  `set` and `reset` do not bubble.

### Rate limit and abuse

- A measure may set `rate = { per = 60, max = 20 }`: in any `per` seconds,
  changes to that measure **at one node** add up to at most `max`, up and down
  alike. The rest is cut to what is left and dropped. It is checked before
  bubbling, so farming one spot does not pay more at the region.
- **The check and the record are split,** because a seal is pure and a
  preview runs it. The **seal** reads the window and cuts the amount to what
  is left. The `apply` of `reputation_change` records the amount it wrote in
  the window. `set`, `reset` and `decay` skip both.
- **Windows are in memory and are not saved.** A logout keeps no window, so a
  relog gives a fresh allowance. We accept this: a relog costs a player time,
  and the `max_step` seal still bounds each call. A restart does the same.
- **There is no total across nodes** for one measure. Farming spread over many
  areas is not stopped. We accept it for now (see "Not decided"). At most 64
  windows are kept for each character.

### Titles

- **Titles** are data over bands: `titles = { renowned = { measure = "renown",
  band = "extreme" } }`. An `after` hook on `reputation_change` (`on_title`)
  awards a title once when the band is reached, stores its id in `t` through
  this daemon's own API, which ADR 0020 allows, and never removes it. A
  title has no place or faction qualifier. `Rep.titles` answers them.

### Quarantine and eviction

- **Quarantine.** An unknown measure, place, faction or title goes in `q`,
  is written back unchanged and is not read. It returns when the id does.
  `q` holds at most 64 entries. Past that, the daemon logs and keeps the
  newest.
- **Eviction.** When a new node would pass the limit of 64 places or 64
  factions, the daemon evicts the node **nearest to its start value** (the
  least to lose), ties by id, and logs it once for the character. No
  per-node stamp is needed.

### Staff tools

- A staff command, in the folder of the role that may use it, shows a
  character's measures (hidden too), sets a measure (`Rep.set`, `via =
  "set"`) and resets a character. It works on an offline character through
  `Chardoc.edit` (ADR 0027), in the same way as any change: the document is
  loaded, the events run inside the edit (hooks read the loaded document,
  `apply` writes it), it is saved, and a login of that name waits until it
  is done. The audit line of the command framework records who ran it.
  `Events.preview` gives the staff command a "what would this do" answer.

## Consequences

- No driver change. Phase 1 is one daemon, `Rep`, the `living_act` and
  `reputation_change` kinds with their seals, a guide
  `doc/lib/reputation.md`, a builder help topic and a contract for the saved
  document. Phase 2 adds the ADR 0014 amendment and a staff command.
- **Written at build time, not here:** the guide holds "Configuring it" (how
  to switch on the kit, override by id and write measures), the table of
  defaults, a worked example and a staff-side section. They were in the first
  draft and belong in `doc/lib/reputation.md`.
- **Amend ADR 0014** for `parent` (phase 2). Exit gating and the `needs`
  grammar are in ADR 0029. ADR 0019 needs `Rep.spend`, `decay.toward` of
  `"max"` or `"min"`, and `tags` on an act. All three are in phase 1.
- **Dropped as not needed yet:** per-area `gain` and `bubble` tuning,
  `Rep.effective`, `Rep.preview` (use `Events.preview`), title qualifiers and
  `Rep.data` with game tables on bands.
- **Deleting a character.** The driver deletes the key (ADR 0030).
  `Characters.forget(name)` stops saves, then deletes every registered family,
  including `reputation/` (ADR 0027). A reused name finds no document.
  Reputation is personal data, and no standing leaves the server.
- The document has a `version` field, and Lode has no migration runner
  (`doc/roadmap.md`), so the reader accepts older versions.
- Needs a lexlegis law with a model. Phase 1: measures over add, clamp,
  decay (read does not write, a decay crossing found at load and at the next
  change), restore with held changes, factions, `set` (with its `via`),
  `reset`, `spend`, hidden measures, acts, `modify` and `after` hooks on both
  kinds, coalesced band sentences, unknown ids kept, the node limit, a newer
  version, an edit of an offline character through `Chardoc.edit` and a
  login that races it, a failed save and shutdown. Phase 2 adds bubbling
  through a tree (cut to zero, clamping at each level, a broken or changed
  `parent`), rate windows (check in the seal, record in `apply`, preview
  writes nothing), titles, quarantine and eviction. The law runs with no
  kit, the fantasy kit and the chip-and-module fixture. Mutation tests as
  for `EncounterLaw`, through `scripts/capped`.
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
