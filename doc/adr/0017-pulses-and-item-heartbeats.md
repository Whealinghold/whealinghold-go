# ADR 0017: Pulses, regen and item heartbeats

Status: proposed. Nothing is built. Owner: Andy.

Revised after the design review of ADRs 0015 to 0026. Gear effects are in
ADR 0028. Hooks and timeouts follow ADR 0020.

## Context

A game wants regen ticks: every N heartbeats, characters regain hp, ep, sp or
whatever the game calls its resources (example words only). The author sets
N and decides what a tick does. NPCs regen too, but a large world cannot tick
every NPC on every beat. Gear should be able to add regen to its wearer, and
any object should be able to receive a heartbeat.

Facts from the code and docs:

- The driver calls the master's `heartbeat(self)` apply every heartbeat, 2
  seconds today (ADR 0016). `Master:heartbeat` in `lode/master.lua` is still a
  demo: it counts and tells every client "* tick N". A screen reader would
  speak that on every beat.
- One apply has a wall-clock limit, 1 second by default
  (`doc/contracts/applies.md`). A tick over thousands of livings in one apply
  can time out.
- `call_out(obj, method, seconds, ...)` is the only timer. It takes an object
  and a method, not a function, and runs each call as its own apply.
- `doc/lib/conventions.md`: `std` owns relationships and events. The game
  owns quantities. hp, ep and sp are quantities, so regen cannot live in
  `std`.
- `_enter` and `on_wear` run only inside `Object:move`. `destruct` is done in
  Go and moves contents without `_enter` or `_leave`
  (`doc/contracts/efuns.md`, "destruct"). `player.lua` may also use
  `move_object` directly. So a subscription must never depend on those events
  alone.
- `pcall` cannot catch the 1 second apply limit (ADR 0020, "Timeouts").
- Limits on `call_out`: 256 pending calls on one object and 100000 in all.

## Decision

- **Named pulses, counted in heartbeats.** A Lode daemon,
  `lode/daemons/pulse.lua`, called from `Master:heartbeat`. A game declares
  pulses in `game/config/pulse.lua` over `lode/defaults/pulse.lua`:

      return { pulses = { regen = { every = 10, spread = 10 } } }

  `every` is a whole number of heartbeats, 1 or more, with an upper cap.
  `spread` is a whole number from 1 to `every`, and defaults to `every`.
  The default config has two pulses, both with `catchup = false` (below):
  `gear = { every = 1, spread = 1 }` for gear and status tick hooks
  (ADR 0028), and `npc = { every = 2, spread = 2 }` for NPC routines and
  idle lines (ADR 0038). Nothing subscribes until a worn
  item, a status or an NPC needs one, so a game that does nothing is
  unchanged. The `npc` pulse is not the `npc` group below: the group caps how
  many NPCs subscribe to any pulse. A bad value logs a clear error and the
  pulse is left off.
- **Spread over any interval.** The daemon keeps one bucket for each of
  `spread` phases of the cycle. Evenly spaced phases mean `every = 3` spreads
  over 3 beats and `every = 1` has one bucket. `spread = 1` is the shared
  tick. A game switches between the two with one setting.
  - **Which bucket.** A living goes in the bucket given by a string hash of
    its name, so a player keeps the same bucket across restarts. An item has
    no stable name: its `object_name` changes each run and Lua 5.1 has no bit
    operations. An item goes in the bucket of its number modulo `spread`, and
    may land elsewhere after a restart. That is fine, because nothing is saved
    and the only goal is an even spread.
- **The hook carries lateness.** Each subscriber gets
  `on_pulse(name, ticks_due)`. `ticks_due` is the number of ticks since its
  last one: 1 when on time, more when it ran late or was caught up. The
  author awards `rate * ticks_due`, so no regen is lost. The default does
  nothing, so Lode never names a resource.
- **Catch-up is a setting of each pulse.** `catchup = true` (the default)
  gives the lateness above. `catchup = false` skips late beats: the hook
  always gets `ticks_due = 1`, and `Pulse.catchup` does nothing for that
  pulse. The default `gear` and `npc` pulses set `catchup = false`, because
  gear pays nothing for a past beat (ADR 0028, ADR 0043) and an NPC routine
  needs no catch-up (ADR 0038).
- **A work cap and a cursor for each heartbeat.** The daemon processes at most
  a set number of subscribers per heartbeat (a setting). The rest carry to the
  next beat, oldest due first. A timeout cannot be caught, so the daemon
  follows ADR 0020:
  - **Batches.** A beat is split into batches of N subscribers, each in its
    own `call_out` (N is a setting). A hook that may be slow runs one
    subscriber to a `call_out`. The call_out limits above bound the batches.
  - **Cursor and in-flight record.** Before each subscriber call the daemon
    writes the cursor and an in-flight record (which subscriber is running).
    If the next batch finds a record still set, that call timed out, and the
    daemon resumes after it.
  - **Strikes.** A timeout and an error each count one strike. Three strikes
    drop the subscriber, and the daemon logs why. `pcall` handles errors, but
    it is not the guard against a timeout. The in-flight record and the
    strike count are the same machinery as the events daemon's (ADR 0020,
    "Timeouts"). Both daemons use one shared helper,
    `lode/util/strikes.lua`, and neither keeps its own copy.
  - The daemon logs and counts when the worst lateness reaches a full cycle.
- **Who receives it.** Any live object may subscribe with
  `Pulse.subscribe(name, obj)` and leave with `Pulse.unsubscribe`. **Dead
  objects are dropped at dispatch time**: the daemon checks that the object
  is live before each call. It does not rely on `_leave`. Players subscribe on
  entering the world and leave on removal. An NPC subscribes only while it
  needs the pulse, for example when hurt, and leaves when done. The game calls
  these from its own hooks.
- **Groups and caps.** A hook `pulse_group(obj)` names a group: `player`,
  `npc` or `item` by default. `limits = { npc = 500, item = 2000 }` caps how
  many of a group are subscribed to one pulse. Over the cap an object is
  simply not ticked.
- **Lazy catch-up.** An object keeps the beat of its last tick for each
  pulse it is subscribed to, in one field keyed by pulse name, because an
  object may be in several pulses. `Pulse.catchup(obj)` gives it one
  `on_pulse(name, ticks_due)` for each pulse with `catchup = true`, for the
  ticks it missed. Std calls it when a player enters an NPC's room and when
  an NPC joins an encounter, as a guarded call: when no pulse daemon is
  loaded, std skips it, because `std` works with no pulse daemon (ADR 0016).
  The game may call it elsewhere.
- **Items receive pulses.** An item may declare `pulse = { "regen" }`. Push is
  for behaviour such as a torch that burns down or a cursed ring (example
  words). It is subscribed while a living carries it. Whether an item is
  carried is decided by `Gear.sources` (ADR 0028), **not** by `_leave`, which
  `destruct` does not call. An item on a floor is not ticked unless it
  declares `pulse_floor = true`. Items are their own group with their own
  cap. Subscriptions are not saved. A restore must subscribe again, and a
  law tests it, including a player restored through `move_object`.
- **Gear that acts on its wearer is ADR 0028.** The `contributions` and
  `gives` pull of an earlier draft is gone. Gear ticks are one pulse
  subscriber that sends the notice `gear_tick` (`Events.notify`, ADR 0020)
  once for each living that has a due tick. It is not an event kind. The
  pulse keeps the caps, lateness and strikes for it.
- **Regen is not in `std`.** The reference kit (PRD unit U6) may ship an
  example. It is optional and not part of `std`.
- **Clocks.** `Master:heartbeat` does its own sweep first. Then the pulse
  daemon runs, **after** that sweep and wrapped so that a pulse error cannot
  skip it. Timed actions (ADR 0016) are **not** pulse subscribers. They have
  their own tick, with no caps and no strikes: the std tick daemon outside a
  fight and the encounter's resolve call in one. `std` works with no pulse
  daemon. The demo "* tick N" broadcast goes away.
- **Accessibility.** Pulses are silent by default. Any message is one short
  sentence the game writes. No countdown appears in output or a prompt (PRD
  R69). A command may say when the next tick comes, in one sentence.

## Consequences

- No driver change. Work is one daemon, a config file, a few `std` calls, a
  command, a guide in `doc/lib/` and a contract.
- Removing the demo broadcast breaks `linkdead_test.go`, which strips
  "* tick N" at about lines 237, 278 and 294. Update those. It does not break
  the chat law: `chat_test.go` at about line 227 produces its own line.
- Pulse dispatch must run after the sweep in `Master:heartbeat`, and in a
  wrapper, so a pulse error cannot skip the sweep.
- Needs a lexlegis law, `PulseLaw`, with a model of the buckets. Its actions
  cover every value of `every` and `spread` from 1 up, shared and spread
  ticks, subscribe, unsubscribe, destroying a subscriber, a config change at
  run time, a work cap that causes lateness, catch-up on and off for each
  pulse, an object in two pulses, no pulse daemon, group caps, items that
  move between inventories, a restore, a hook that raises, and the cursor
  after a timed-out call. A timeout cannot be tested in a law. It needs a
  driver-level test that a looping subscriber is counted as a strike and then
  dropped. Test it by mutation, through `scripts/capped`, like `EncounterLaw`.
- Metrics: one name, `pulse{event}`. The `event` values are `tick`,
  `late`, `error`, `timeout`, `dropped`, `capped` and `catchup`. No pulse
  name, group or object is a label (ADR 0027).

## Not decided here

- **Regen and ticks in a fight.** ADR 0040 adds the `regen` pulse, and ADR 0043
  runs a status tick once for each round in a fight.
- Whether the cap is a count (the current lean) or a share of the work
  budget, which adapts to load.
- The batch size N. Measure first.
- What happens to buckets when the config changes at run time: the aim is no
  double and no missing tick, and the law must prove it.
- Offline catch-up for a player who was away. A game rule.
- Whether regen pauses in a fight. A game rule inside `on_pulse`.
- The command and setting names.
- Priority among NPCs under a cap, for example nearest to a player first.
