# ADR 0020: The event pipeline

Status: proposed. Nothing is built. Owner: Andy.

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
- A code file under `game/` cannot replace a file in `lode/`. An override must
  be data or a registered function.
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
  already work this way, and they stay.
- **More override points on each class.** Simple, but each system differs, rules
  cannot share a hook, and an author cannot add a kind.

## Decision

One small daemon, `lode/daemons/events.lua`, owns a registry of **kinds** and
**hooks**. A system (or a game) **emits** an event of a kind. The event passes
through fixed **stages**. Hooks sit at stages. Lode ships its own rules as
named hooks, so an author overrides them by name. No driver change. Nothing is
saved: the registry is rebuilt from files at boot.

### Kinds are open

A kind is a name, such as `damage`, `move` or `game.rainfall`. Lode does not
hold a closed list.

- Lode kinds are plain words. Game kinds start with `game.`. A game that
  declares a kind without the prefix gets an error from `just check-game`, so a
  later Lode kind never collides with an author's.
- A game **declares** a kind with `game/events/<name>.lua`, a single
  `event_kind { }` call. The file name is the kind's name after `game.`. The
  call gives the stages, if they differ from the default, and one line for
  each field of `data`.
- Declaring is optional. An event of an undeclared kind runs with the default
  stages. `check-game` warns about it, because a typo in a kind name looks the
  same.
- A game emits its own kinds from its own code. It needs no change in Lode.

### Emitting

    local ev = Events.run("damage", { amount = 12, type = "fire",
                                      target = p }, apply)

`Events.run(kind, data, apply)` copies `data` (one level deep), runs the
stages and returns the event. `apply` is a function the **emitter** passes in.
It receives the final `data`. Lode never guesses what a change to state means,
so each emitter supplies its own write.

The returned event tells the emitter what happened:
`ev.cancelled` (a sentence or `nil`), `ev.reasons` (a list of sentences) and
`ev.data` (the final values). An emitter in Lode must pass the reasons on to
the player. That is a rule for Lode code and the law checks it: a change that a
hook made is never silent.

### The event and what a hook may do

A hook gets the event. It may:

- change fields in `ev.data`;
- call `ev:say("The rain halves fire damage.")` to add a reason;
- call `ev:cancel("You cannot be hurt here.")` to stop the event;
- call `ev:emit(kind, data, apply)` to queue a follow-up event.

A hook cannot write state directly. Only `apply` does. A hook may read any
state. Because `data` is copied once, a hook that changes a field does not
change the emitter's own table. A table inside `data` is shared (a shortcut:
copy deeper if a kind needs it).

### Stages

The default stages, in order:

| Stage    | Runs                                     | Typical use               |
|----------|------------------------------------------|---------------------------|
| `base`   | first, for what the event means          | Lode's own rules          |
| `modify` | next, for the world and the game         | rain, events, buffs       |
| `cap`    | after all changes                        | limits, a floor of 1      |
| `apply`  | last, once, unless cancelled             | the one write of state    |

A kind may declare other stages, but the list is fixed for a kind. Inside a
stage, hooks run by `order` (a number, default 50) and then by name, so the
order never depends on how files load. The sorted list for a kind is built
when hooks change, not for each event.

`apply` is the one write, after every hook had its say. That is the part of
Redux worth keeping: a log of changes and one place that writes.

A **cancelled** event skips every later stage, including `apply`. A hook with
`always = true` still runs, so a game can log the event. It sees
`ev.cancelled`.

### Hooks have names, and a file is one hook

A hook is one file, `game/hooks/<kind>/<name>.lua`, with a `hook { }` call, in
the style of `room { }` (ADR 0007):

    -- game/hooks/damage/rain_dampens_fire.lua
    hook {
      stage = "modify",
      order = 60,
      run = function(ev)
        if ev.data.type == "fire" and weather() == "rain" then
          ev.data.amount = math.floor(ev.data.amount / 2)
          ev:say("The rain halves fire damage.")
        end
      end,
    }

The hook's name is the kind and the file name: `damage.rain_dampens_fire`. Its
fields are `stage`, `order` (optional), `always` (optional), `needs`
(optional, a sentence naming what the hook relies on) and `run`. `stage` must
be one of the kind's stages. The same checked fields and did-you-mean errors
apply as for the other builder files.

Lode's defaults are hooks too, in `lode/hooks/<kind>/<name>.lua`, for example
`damage.resist`. A default has no special power. It is registered first.

### How an author overrides

From small to large:

1. **Tune a value.** A default reads a setting from the kind's config
   (`game/config/damage.lua`), merged by id (`Config.merge_by_id`).
2. **Add a hook** at `modify`. The lib's defaults stay.
3. **Replace by name.** A game file with the same path as a default, such as
   `game/hooks/damage/resist.lua`, takes its place. It keeps the kind, and may
   choose its own stage and order. The game file wins over the lib file.
4. **Remove.** `hook { off = true }` in that file removes the default.
5. **Replace the emitter.** A system that is wholly the game's may emit its
   own event and its own `apply`. It is not a way to bypass a lib kind.

If a game removes or replaces a default that other code needs, then
`check-game` warns and names what depends on it (`needs` in the default).

A name cannot clash inside one layer, because a path is unique.

### Extending later

An author who wants events `a`, `b` and `c` that Lode does not have:

1. Declares them in `game/events/`, optionally.
2. Emits them: `Events.run("game.a", data, apply)`.
3. Hooks them in `game/hooks/game.a/`, the same as any lib kind.

No Lode file changes. A lib action that emits no event yet, such as a shop
sale, cannot be hooked from outside. Lode emits an event at every place where
a key state change happens. Until it does, an author may wrap a command and
emit first. Adding an emit in Lode is a small change and does not break games.

### Safety and limits

- **Hooks run under `pcall`.** An error is logged once for that hook and
  counted. The hook is skipped and the event goes on. A broken author hook
  never ends a fight or stops a move.
- **Follow-ups are queued.** They run after the current event ends, `apply`
  included, at most 4 deep, as in ADR 0018. A hook that calls `Events.run`
  directly counts as one level deeper. Deeper calls are dropped and counted.
- **Limits:** by default at most 64 hooks for a kind, and at most 32 reasons
  in one event. Both are settings in `game/config/events.lua`. The extra
  reasons are counted and dropped.
- **Synchronous.** The whole pipeline runs in one call. There is no timer. A
  hook cannot wait. An effect that comes later is a new event that the game
  emits later, for example from a timed action (ADR 0016), so delays and
  damage over time still work.
- **Time.** A slow hook is cut by the apply time limit like any code. Hooks
  have the power of all game code. The pipeline is not a sandbox.
- **Reload.** `update("game/hooks/damage/resist")` reloads one hook. A file with
  a problem keeps the old hook and logs why.

### Accessibility

A player hears the result, not the steps. Each hook that changes an outcome
adds a short reason, as a plain sentence. The round report kit
(`doc/lib/report.md`) takes the reasons as one event sentence within the word
budget. A reason follows the text rules of `doc/lib/conventions.md`: short,
active, no timer. `check-game` warns about a hook that writes to `ev.data` and
never calls `say` (found by a scan of the source, so it may miss some).

### Relation to what exists

- **`lode/util/hooks.lua`** stays. It answers "may this object do this?". The
  pipeline answers "what happens, with many rules?". It does not replace
  `ask` and `notify`.
- **ADR 0018** `filter` becomes a `modify` hook on the `reputation` kind, and
  `on_change` a `notify` after `apply`. That ADR may adopt this when it is
  built. ADR 0019's `act` event is a kind here.
- **The encounter clock** keeps its hooks. `Enc:act` may emit one event for
  each action when combat arrives.
- **Calendar subscribers** (`doc/lib/calendar.md`) stay. They announce time.
  They do not change an outcome.

### Tooling

- `Lint.register("events", fn)` warns about: a hook on a kind that nothing
  declares or emits; a game kind without the `game.` prefix; a stage that the
  kind does not have; a removed default that others need; a hook that changes
  `data` with no reason. A typo such as `dammage` is found at once.
- A builder command lists the kinds, and the hooks of a kind in order, with
  where each was declared. An author can see why damage was 6 and not 12.
- A `trace` switch for one kind logs each hook that ran and what it changed,
  for builders only.

## Consequences

- No driver change. The work is one daemon, the `hook { }` and
  `event_kind { }` constructors in the prelude and schema, a `lode/hooks/`
  folder for defaults, a lint, a guide in `doc/lib/` and a builder help topic.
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
  cancel and `always`, follow-ups at each depth, a hook that raises, replace
  and remove by path, an undeclared kind, the copy of `data`, and the limits.
  It is checked with mutation tests as for `EncounterLaw`, run through
  `scripts/capped`.
- Metrics use fixed labels only: `events_emitted`, `events_cancelled`,
  `events_hook_errors` and `events_dropped`, with label `kind` for a Lode kind
  and `game` for every game kind, so an author cannot grow the label set.

## Not decided here

- **Which events ship first.** Damage waits for combat. The first kinds are
  probably `move`, `pickup` and `drop`, because they exist today.
- **Whether every state change goes through it.** We lean towards a chosen set
  of key behaviours, so the cost stays low and the list is short.
- **May a hook cancel?** The draft says yes. Cancelling is strong and easy to
  misuse. We may allow it only at chosen stages.
- **A hook folder for a game kind.** `game/hooks/game.a/` has a dot in the
  name. We may use `game/hooks/game/a/` instead.
- **Replay and logging.** Events are data, so they could be logged and
  replayed in tests. We have not decided to keep them.
- **Hook order across several contributors** to one game.
- **Whole numbers.** A hook that halves 7 gets 3 with `math.floor`. Whether a
  kind carries whole numbers only is left to that kind.
