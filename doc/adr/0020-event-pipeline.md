# ADR 0020: The event pipeline

Status: proposed. Nothing is built. Owner: Andy.

Revised after the design review of ADRs 0015 to 0026. Shared rules are in
ADR 0027. Gear that acts on its wearer is in ADR 0028.

## Context

An author wants to change what a key event does without editing Lode. The
standing example: a player takes damage, and the author wants the amount to
depend on a world condition, such as rain or a festival.

Today an author has two tools, and neither fits:

- **Per-object hooks** (`lode/util/hooks.lua`): `ask` and `notify` call one
  named hook on one object, under `pcall`. They suit "may this item be worn?".
  They cannot hold a rule that is not tied to one object, such as "rain halves
  fire damage".
- **Overriding a method** such as `Enc:act`. This replaces the whole
  behaviour. Two rules cannot share it, and a game that overrides it loses the
  lib's default.

Each new system would also invent its own hooks. ADR 0018 already has
`filter`, `on_change` and `via`, and ADR 0019 asks for an `act` event. An
author should learn one way to hook in, not one for each system.

Facts we checked:

- `std` owns relationships and events. The game owns quantities
  (`doc/lib/conventions.md`). A pipeline is mechanism, so it can live in the
  lib. The amount of damage is a quantity, so it does not.
- The lib runs on gopher-lua, which is Lua 5.1 (ADR 0003). There is no `//`
  and no integer type. Examples use `math.floor`.
- ADR 0007: a builder file is one call that names what kind of thing it is.
  No `setmetatable`, no hand-built `return`.
- `Config.merge_by_id` merges a table by id, and `false` removes an entry
  (`doc/lib/layout.md`). Both are built.
- A code file under `game/` cannot replace a file in `lode/`
  (`doc/lib/layout.md`). An override must be data, or a hook file that this
  ADR allows by name.
- **The 1 s apply limit cannot be caught.** `pcall` catches errors only. A
  timeout aborts the whole apply (`doc/contracts/applies.md`). A slow hook
  therefore ends the command or the round that emitted the event. Nothing
  here may pretend otherwise.
- `just check-game` and `Lint.register` exist (`doc/lib/lint.md`), so a new
  system can add its own checks.
- There is no combat yet. Damage belongs to a later unit, so the pipeline
  comes first and damage adopts it.

Alternatives we weighed:

- **A Redux-style store** with pure reducers. Our state is in objects that the
  driver saves, so a second store would hold a copy. We keep only the idea of
  one place that writes, and of middleware that sees an action first.
- **Observers only** (a bus that tells listeners after the fact). It cannot
  change an outcome, so it cannot do the damage example. Calendar subscribers
  already work this way, and they stay. The `after` stage (below) gives a
  place for observers that belong to an event.
- **More override points on each class.** Simple, but each system differs, rules
  cannot share a hook, and an author cannot add a kind.

## Decision

One small daemon, `lode/daemons/events.lua`, owns a registry of **kinds** and
**hooks**. A system (or a game) **emits** an event of a kind. The event passes
through fixed **stages**. Hooks sit at stages. Lode ships its own rules as
named hooks, so an author overrides them by name, except the **core** rules
that keep an invariant (see "Core hooks and seals"). No driver change.
Nothing is saved: the registry is rebuilt from files at boot.

### Kinds are open

A kind is a name, such as `item_take` or `game_rainfall`. Lode does not hold
a closed list.

- **Naming.** A Lode kind is one noun and one verb, joined by an underscore:
  `living_damage`, `item_take`, `item_craft`. The hook folder uses the same
  string, and the metric uses the noun. The established one-word kinds of
  earlier ADRs take this form: `move` is `living_move`, `damage` is
  `living_damage`, `act` is `living_act` and `pickup` is `item_take`. A drop
  is not a kind: the room's `accept` decides it (see "What earns a kind").
- **Game kinds start with `game_`.** A game that declares a kind without the
  prefix gets an error from `just check-game`. Lode promises never to ship a
  kind that starts with `game_`. The folder for hooks of the kind
  `game_rainfall` is `game/hooks/game_rainfall/`. It has no dot in it.
- A game **declares** a kind with `game/events/<name>.lua`, a single
  `event_kind { }` call. The file name is the kind's name. The call gives the
  stages, if they differ from the default, and one line for each field of
  `data`.
- Declaring is optional. An event of an undeclared kind runs with the default
  stages. `check-game` warns about it, because a typo in a kind name looks the
  same.
- A game emits its own kinds from its own code. It needs no change in Lode.

### What earns a kind

A kind costs a stage list, a seal, a preview path, a guide entry and a line
in the metric. Most state changes do not need one. Lode ships a kind only
when at least one of these is true:

1. **An outside rule changes the result.** A rule that lives in neither
   the actor nor the target (the weather, a worn item, a status, an area's
   law) must change the outcome. Inheritance cannot reach it, because it
   is not in the class chain.
2. **Rules from several layers stack.** Lode, a kit and the game each add
   a rule to the same change, and all of them must run. A subclass chain
   holds one override, so the kit and the game would compete.
3. **A preview is needed.** A command must say what would happen before it
   happens (a price, a salvage yield, "can this NPC use this skill").
4. **An invariant must hold** that an override could skip by not calling
   its parent (a balance, the no-profit rule, a consent).

Everything else uses one of two lighter tools:

- **A method or a per-object hook** when one object decides for itself:
  a room or container accepting an item, a lock opening, an NPC reacting
  to a suspect, a limb being lost. A game overrides it by inheritance or
  by the `ask` and `notify` hooks of `lode/util/hooks.lua`. A rule that a
  kit ships for such a method is a config function, merged by layer
  (ADR 0027), which the method calls.
- **A notice** when others only need to hear that it happened:
  `Events.notify(name, data)`. A notice has no stages, no seal, no preview,
  no `apply` and no reasons. Its subscribers are files in
  `<layer>/notices/<name>/<sub>.lua`, in the same layers as hooks, called
  in name order under `pcall`, each with the rights of an `after` hook. A
  subscriber may set `scope = "carried"` and `every` (ADR 0028), so a worn
  item subscribes only while it is a source, as a hook may. A
  notice made inside an event is queued like a follow-up and runs before
  the outermost `Events.run` returns. It is counted in one metric value,
  `notice`. `Events.notify` returns nothing and takes no `done`: a notice
  cannot be refused and reports nothing back. A subscriber that speaks
  sends its own line. It is how the built calendar subscribers already
  work.

ADR 0027 keeps the closed list of Lode kinds. A new Lode kind must say
which of the four reasons it meets. A game may declare any `game_` kind it
likes, because games are not bound by the list.

Adding a kind later does not break a game: a method or a notice can be
promoted to a kind when a real rule needs it, and the old method stays as
the kind's default hook.

### Emitting

    local ev = Events.run("living_damage", { amount = 12, type = "fire",
                                             target = p }, apply)

`Events.run(kind, data, apply)` copies `data` (one level deep), runs the
stages and returns the event. `apply` is a function the **emitter** passes in.
It receives the final `data`. Lode never guesses what a change to state means,
so each emitter supplies its own write. An emitter writes **once**, in the
style of `Object:move`, so that a fault leaves no half-written state.

The returned event tells the emitter what happened:
`ev.cancelled` (a sentence or `nil`), `ev.reasons` (a list of sentences),
`ev.failed` (true if `apply` raised) and `ev.data` (the final values). An
emitter in Lode must pass the reasons on to the player. That is a rule for
Lode code and the law checks it: a change that a hook made is never silent
(ticks are the one exception, see "Accessibility").

`Events.run` returns after the whole chain has run, follow-ups included.
This holds at every level: an event that runs at once (a top-level call, or
one nested in `apply`) runs its own follow-ups before it returns. So when a
nested call returns inside `apply`, everything it caused has happened, and
`apply` may read the result and go on.

**Preview.** `Events.preview(kind, data)` runs the stages up to and including
`seal`, and stops. It does not call `apply`, runs no `after` hooks, queues no
follow-ups and counts no metric. It returns the same event, so a command can
say what would happen ("Salvaging a sword would give ..."). A hook that uses
chance calls `ev:chance(p)`. In a preview it returns false and sets
`ev.uncertain`, so the command may say "You might get ...". A hook cannot
write state, so running it twice is safe.

### The event and what a hook may do

A hook gets the event. It may:

- change fields in `ev.data`;
- call `ev:say("The rain halves fire damage.")` to add a reason;
- call `ev:cancel("You cannot be hurt here.")` to stop the event, but **only
  at the `modify` stage** (Lode's own `base` hooks may cancel too);
- call `ev:emit(kind, data, apply, done)` to queue a follow-up event
  (`done` is optional, see "Results of a follow-up");
- call `ev:chance(p)` for a random outcome that a preview can recognise.

ADR 0044 adds to this API: `ev:write(meter, delta, why)` and
`ev:absorb(meter, cap)` (pure records that `apply` makes), `ev.result` for
`after` hooks, and `data.original`.

A hook may read any state. Because `data` is copied once, a hook that changes
a field does not change the emitter's own table. A table inside `data` is
shared (a shortcut: copy deeper if a kind needs it).

**Who may write, by stage.** This rule is the one every other ADR follows:

- **`base`, `modify` and `cap` hooks are pure.** They change `ev.data` and
  nothing else, because a preview runs them. A call to `Events.run` at these
  stages raises a clear error that names the hook. A call to any other API
  that writes is against the rule, and `check-game` warns when its scan finds
  one.
- **The event's own write is `apply`.** `apply` may call `Events.run` for an
  event that is part of the same change. That nested event runs at once, to
  the end, and counts one level of depth (see "Safety and limits"). Its
  spoken line comes back to the outer emitter, which joins it into the
  outer event's one line (ADR 0018 joins band changes this way).
- **`after` hooks may call another system's API**, such as `Stats.add`,
  `Rep.act`, `Map.learn`, `Gear.changed` or `Quests.check`, and that system
  writes its own state. They never change this event's `data` or result. An
  `Events.run` made while an `after` hook runs, directly or inside such an
  API, does not run at once: the daemon queues it as a follow-up, exactly as
  `ev:emit` does, and returns the event marked `queued = true`. An API that
  may be called from an `after` hook must not depend on that result at once.
  It takes a `done` callback instead (below).

**Results of a follow-up.** `Events.run(kind, data, apply, done)` and
`ev:emit(kind, data, apply, done)` take an optional `done(ev)`. When the
event runs at once, `done` is called just before `Events.run` returns. When
it is queued, `done` is called when the follow-up has run, with its own
follow-ups. `done` is called **exactly once**: a follow-up that is dropped
(its parent was cancelled, or the depth limit) calls it with
`ev.dropped = true` and `ev.cancelled` set to a log reason. `done` runs
under `pcall` and has the rights of an `after` hook. It always runs before
the outermost `Events.run` returns, so a caller that queued several
follow-ups can count the answers and speak once, when the last arrives.
A party leader hears "Bo and Cy could not follow" this way (ADR 0033).

**When order matters, nest in `apply`.** A follow-up runs after the whole
`after` stage of its parent. If a later step must see what an earlier event
did (the limb pass before the life check of ADR 0040, a band before a
title), the emitter runs those events from its own `apply`, where they run
at once and in order. An `after` hook is for reactions whose order against
each other does not matter.

**An event about something not loaded.** An event about an away character
(ADR 0027, `Chardoc.edit`) runs inside the edit, after the document has
loaded: hooks read the loaded document, `apply` writes into it, and the
edit then saves it. It never runs before the load with `apply` deferred,
because then `modify` and `after` hooks would see a value that `apply` has
not written. If the save fails, the helper keeps the document dirty and
retries (ADR 0027), so the `after` hooks that already ran are not undone.

A hook reads game state the way other game code does: by finding the game's
own daemon or object (`find_object`). It has no other access.

### Stages

The default stages, in order:

| Stage    | Runs                                      | Who may hook it      |
|----------|-------------------------------------------|----------------------|
| `base`   | first, for what the event means           | Lode's own rules     |
| `modify` | next, for the world and the game          | any hook             |
| `cap`    | after all changes, for limits             | any hook             |
| `seal`   | Lode's own code that keeps an invariant   | nobody (not a hook)  |
| `apply`  | once, unless cancelled, the one write     | the emitter only     |
| `after`  | last, to observe the result (read-only)   | any hook             |

- **Hooks may use `base`, `modify`, `cap` and `after`.** A hook that names
  `apply` or `seal` is an error in `check-game` and is ignored at boot.
- **`after` hooks are observers of this event.** They see the final
  `ev.data` and `ev.failed`, and they cannot change either. They may `emit`
  a follow-up and call other systems (see "Who may write, by stage"). An
  error in an `after` hook is logged and does not touch the result. This is
  where "the value crossed a band" or "a counter went up" belong. It replaces
  the `on_change` of ADR 0018.
- A kind may declare other stages between `base` and `apply`, but the list is
  fixed for a kind, and `seal`, `apply` and `after` stay last, in that order.
- Inside a stage, hooks run by `order` (a number, default 50) and then by
  name, so the order never depends on how files load. The sorted list for a
  kind is built when hooks change, not for each event.
- A **cancelled** event skips every later stage except `after`. A hook with
  `always = true` still runs and sees `ev.cancelled`, so a game can log the
  event.

### Hooks have names, and a file is one hook

A hook is one file, `game/hooks/<kind>/<name>.lua`, with a `hook { }` call, in
the style of `room { }` (ADR 0007):

    -- game/hooks/living_damage/rain_dampens_fire.lua
    hook {
      stage = "modify",
      order = 60,
      run = function(ev)
        local sky = find_object("game/daemons/weather")
        if ev.data.type == "fire" and sky:now() == "rain" then
          ev.data.amount = math.floor(ev.data.amount / 2)
          ev:say("The rain halves fire damage.")
        end
      end,
    }

The hook's name is the kind and the file name:
`living_damage.rain_dampens_fire`. Its fields are `stage`, `order`
(optional), `always` (optional), `scope` (optional, see ADR 0028), `relies_on`
(optional, a sentence naming what the hook relies on) and `run`. `stage` must
be one of the kind's stages a hook may use. The same checked fields and
did-you-mean errors apply as for the other builder files.

Lode's defaults are hooks too, in `lode/hooks/<kind>/<name>.lua`, for example
`living_damage.resist`. A default is registered first.

### Core hooks and seals

Some Lode rules keep an invariant that other rules depend on. Salvage must
return less than it took in (ADR 0025). Condition must stay inside 0 and the
maximum (ADR 0022). Such a rule must not be removable by a game file.

- **A seal is not a hook.** A kind may have a `seal` function in Lode code:
  `Events.seal(kind, function(ev) ... end)`. It runs after `cap`. It may only
  **tighten** `ev.data` (lower a number, remove an entry, cancel). It never
  raises a value. A game has no way to replace or remove it. Every invariant
  that a kind promises lives in its seal.
- **A seal checks the final data.** It runs after every hook, so it is the
  only place where a check cannot be undone. It may read state (a balance,
  an exit's rule, a consent) and cancel with one sentence, because a cancel
  is a tightening. A seal is pure like a `cap` hook, so a preview runs it.
  A check that a `modify` hook could defeat by changing a field afterwards
  (raising an amount, swapping the target) is never a `base` hook: it is a
  seal. Examples: the balance of ADR 0035, the fee of ADR 0036, the exit
  rule of ADR 0029 and the door of ADR 0034, and the receiver's consent of
  ADR 0055.
- **Fixed fields.** A kind may declare `fixed = { "who", "to" }` in its
  `event_kind { }` call (Lode kinds in Lode code). After `base` the daemon
  keeps a copy of those fields. Before the seal it compares them. If a hook
  changed one, the daemon puts the old value back, logs the hook once and
  gives it a strike, as for an error. So a hook may change how much, but
  never who, where or which item. Identity fields (the actor, the target,
  the receiver, the item, the destination) are fixed in every Lode kind
  unless its ADR says otherwise.
- **A core hook** is a Lode default with `core = true`. A game file with the
  same path, or `hook { off = true }`, does nothing for a core hook. The
  daemon logs once and keeps the core hook. `check-game` reports it as an
  error. A core hook is for a rule that is policy but must always run, such
  as ADR 0049's check that a consumed item is in reach. It **always runs,
  but a later hook may change what it set.** So a core hook never holds a
  guarantee on the final data. That belongs in the seal.
- **Everything else in `lode/hooks/` is a tunable default** and may be
  replaced or removed, as before.
- Each kind's guide lists which of its rules are seals, core hooks and
  tunable defaults, so an author knows what can change.
- A game that wants to break an invariant has one way: it does not use the
  Lode kind. It emits a `game_` kind with its own `apply`. That is a visible,
  deliberate choice.

### How an author overrides

From small to large:

1. **Tune a value.** A default reads a setting from the kind's config
   (`game/config/<system>.lua`), merged by id (`Config.merge_by_id`).
2. **Add a hook** at `modify`. The lib's defaults stay.
3. **Replace a tunable default by name.** A game file with the same path as a
   default, such as `game/hooks/living_damage/resist.lua`, takes its place. It
   keeps the kind, and may choose its own stage and order. The game file wins
   over the lib file.
4. **Remove a tunable default.** `hook { off = true }` in that file.
5. **Replace the emitter.** A system that is wholly the game's may emit its
   own `game_` event and its own `apply`. It is not a way to bypass a lib
   kind.

If a game removes or replaces a default that other code needs, then
`check-game` warns and names what depends on it (`relies_on` in the default).
The field is not called `needs`, which means only a requirement text (ADR
0029).

A name cannot clash inside one layer, because a path is unique. Kits (ADR
0027) add one layer between Lode and the game.

### Extending later

An author who wants events `a`, `b` and `c` that Lode does not have:

1. Declares them in `game/events/`, optionally.
2. Emits them: `Events.run("game_a", data, apply)`.
3. Hooks them in `game/hooks/game_a/`, the same as any lib kind.

No Lode file changes. A lib action that emits no event yet, such as a shop
sale, cannot be hooked from outside. Lode emits an event at every place where
a key state change happens. Until it does, an author may wrap a command and
emit first. Adding an emit in Lode is a small change and does not break games.

### Safety and limits

- **Errors.** A hook runs under `pcall`. An error is logged once for that hook
  and counted. The hook is skipped and the event goes on. Before each hook the
  daemon copies `ev.data` (one level). On an error it **restores the copy**,
  so a hook that changed a field and then raised leaves no trace.
- **Timeouts.** A timeout is not an error that code can catch. It aborts the
  apply that emitted the event: the command, the timer or the round. What
  that leaves: nothing is written, because `apply` runs after every hook, and
  the event is lost. The daemon keeps a small in-memory record, **in flight**,
  and writes the running hook's name into it before each call and clears it
  after. If the next event of that kind finds a name still in flight, that
  hook timed out. After **3 strikes** (errors or timeouts, counted together)
  the hook is **disabled** until it is reloaded, and the daemon logs why. A
  game can read the list of disabled hooks in the builder command. The
  strikes and the in-flight record live in one shared helper,
  `lode/util/strikes.lua`, which the pulse daemon (ADR 0017) reuses.
- **Budget.** At most 64 hooks for a kind and at most 32 reasons in one event,
  both settings in `game/config/events.lua`. The extra reasons are counted and
  dropped. A count limit does not bound time, so the strike rule above is the
  guard against a slow hook.
- **Follow-ups are queued.** `ev:emit`, and an `Events.run` made inside an
  `after` hook, queue a follow-up. It runs after the parent's `after` stage,
  in the order queued, before the parent's own `Events.run` returns.
  If the parent was cancelled, its follow-ups are dropped (and each `done`
  is told). Each follow-up has its own hook and reason limits.
- **Depth.** A nested event in `apply` and a follow-up each add one level.
  Notices count as a level too. The limit is 16 levels, a setting in
  `game/config/events.lua`. Real chains are long: `living_act`,
  `reputation_change`, the `patron_wrath` notice, a game's `status_apply`,
  then the `gear_change` notice is 5; a hit outside a fight (attack,
  damage, a `through` share, the vital limb's damage, down, die, the
  `npc_die` notice, a status end, the `gear_change` notice) is about 9.
  Each ADR that adds a chain recounts it against the limit. An event or
  notice past the limit is dropped and counted, and the daemon logs once
  for the chain, with every name in it, so a lost `gear_change` is never
  silent in the log.
- **`apply` errors.** If `apply` raises, the daemon logs it, sets `ev.failed`
  and runs the `after` stage. Emitters write once, so there is no half state
  to repair.
- **Synchronous.** The whole pipeline runs in one call. There is no timer. A
  hook cannot wait. An effect that comes later is a new event that the game
  emits later, for example from a timed action (ADR 0016), so delays and
  damage over time still work.
- **Reload.** `update("game/hooks/living_damage/resist")` reloads one hook and
  resets its strikes. A file with a problem keeps the old hook and logs why.

### Accessibility

A player hears the result, not the steps. Each hook that changes an outcome
adds a short reason, as a plain sentence. The round report kit
(`doc/lib/report.md`) takes the reasons as one event sentence within the word
budget. A reason follows the text rules of `doc/lib/conventions.md`: short,
active, no timer. An author's `ev:say` text is escaped like any game text.

Two rules keep the player's ear free:

- **One event, one spoken line.** The emitter joins the reasons into a single
  sentence of at most the report's word budget. The rest go to the log and to
  the trace.
- **Ticks and clamps are silent.** A kind may set `quiet = true`. Its reasons
  are logged and traced, never spoken. The gear tick of ADR 0028 is quiet, so
  a regeneration effect does not speak each pulse. A `seal` that tightens a
  value adds no reason, because the player did not ask for a sentence about a
  limit.

`check-game` warns about a hook that writes to `ev.data` and never calls
`say` (found by a scan of the source, so it may miss some).

### Relation to what exists

- **`lode/util/hooks.lua`** stays. It answers "may this object do this?". The
  pipeline answers "what happens, with many rules?". It does not replace
  `ask` and `notify`.
- **ADR 0018** `filter` becomes a `modify` hook on a `reputation_change` kind,
  its clamps become `cap` hooks or a seal, and `on_change` and `on_band`
  become `after` hooks. ADR 0018 drops its own hook system, queue and error
  metric. ADR 0019's `act` event is the kind `living_act`. A tenet is a
  `modify` hook on it.
- **ADR 0015** counts from `after` hooks, so a counter never changes an
  outcome.
- **The encounter clock** keeps its hooks. `Enc:act` may emit one event for
  each action when combat arrives.
- **Calendar subscribers** (`doc/lib/calendar.md`) stay. They announce time.
  They do not change an outcome.
- **Damage** (ADRs 0040 to 0044). The `living_damage.resist` example is now
  the default hooks of ADR 0042 (`living_damage.percent` and others). A
  follow-up of `living_damage` or `living_heal` is run through the target's
  `receive_damage` or `receive_heal` method (ADR 0044), not by the daemon
  alone.

### Tooling

- `Lint.register("events", fn)` warns about: a hook on a kind that nothing
  declares or emits; a game kind without the `game_` prefix; a stage that the
  kind does not have or that a hook may not use; a removed or replaced core
  hook; a removed default that others need; a hook that changes `data` with
  no reason. A typo such as `dammage` is found at once.
- A builder command lists the kinds, and the hooks of a kind in order, with
  where each was declared and whether it is a seal, core, or tunable. An
  author can see why damage was 6 and not 12. It also lists disabled hooks.
- A `trace` switch for one kind logs each hook that ran and what it changed,
  for builders only.

## Consequences

- No driver change. The work is one daemon, the `hook { }` and
  `event_kind { }` constructors in the prelude and schema, `Events.seal`, a
  `lode/hooks/` folder for defaults, a lint, a guide in `doc/lib/` and a
  builder help topic.
- Lode code that changes state, as combat, reputation and faith arrive, emits
  through the pipeline. The cost is one call for each event. A system that
  never emits pays nothing.
- Every lib default that an author may want to override has a stable name, its
  path. Renaming it later breaks games, so the names go in a contract
  (`doc/contracts/`), as efuns do.
- Hooks change outcomes without changing lib code, so two authors' files may
  interact in ways neither expects. `order` and the trace switch limit that.
  They do not remove it.
- Needs a lexlegis law with a model: stages in order, ties by order and name,
  cancel only at `modify`, `always`, follow-ups at each depth and when the
  parent is cancelled, a hook that raises (state restored), an `Events.run`
  in a `modify` hook (raises), in `apply` (runs nested, its follow-ups done
  before it returns) and in an `after` hook (queued), `done` called exactly
  once for a run, a queued, a dropped and a cancelled follow-up, the depth
  limit and its log line, replace and remove by path for a tunable default,
  the same for a core hook (ignored), a seal that tightens or cancels, a
  hook that changes a fixed field (restored and struck), an undeclared
  kind, the copy of `data`, preview with `ev:chance`, a notice (no stages,
  subscribers in name order, queued inside an event), and the limits. A
  timeout cannot be tested in a law. It needs a driver-level test that a hook
  which loops is counted as a strike and then disabled. Checked with mutation
  tests as for `EncounterLaw`, run through `scripts/capped`.
- Metrics use fixed labels only, and two names (`metric_count` takes one
  label):
  - `events{family}` counts each event emitted. The label is the kind's
    noun (`living`, `item`, `wallet`, `bank`, `shop`, `skill`, `comm`,
    `reputation`, `status`, `lockable`), plus `game` for every game kind
    and `notice` for every notice, so at most 12 values. An author cannot
    grow the label set, and a new Lode kind of a known noun adds no series.
    The kind itself goes to the log and the trace.
  - `events_outcome{event}` counts what went wrong, with no kind:
    `cancelled`, `failed`, `hook_error`, `hook_disabled` and `dropped`. The
    kind goes to the log.

  That is 2 names of the 64 the lib may have. ADR 0027 keeps the budget.

## Not decided here

- **Which events ship first.** The first kinds are probably `living_move`
  and `item_take`, because they exist today. ADR 0040 adds the combat kinds
  `living_attack`, `living_damage`, `living_heal`, `living_down` and
  `living_die`. Whether every state change goes through the pipeline is
  decided: it does not ("What earns a kind", and the list in ADR 0027).
- **Replay and logging.** Events are data, so they could be logged and
  replayed in tests. We have not decided to keep them.
- **Hook order across several contributors** to one game.
- **Whole numbers.** A hook that halves 7 gets 3 with `math.floor`. Whether a
  kind carries whole numbers only is left to that kind.
