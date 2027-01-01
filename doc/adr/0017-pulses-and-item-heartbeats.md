# ADR 0017: Pulses, regen and item heartbeats

Status: proposed. Nothing is built. Owner: Andy.

## Context

A game wants regen ticks: every N heartbeats, characters regain hp, ep, sp or
whatever the game calls its resources. The author sets N and decides what a
tick does. NPCs regen too, but a large world cannot tick every NPC on every
beat. Gear should be able to add regen to its wearer, and any object should
be able to receive a heartbeat.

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
- `lode/std/wearer.lua` finds worn items by scanning the carried items on
  every call and trusts nothing in the item's own `worn` field, because
  builder code can write it. It raises `on_wear` and `on_remove`, and
  containers raise `_enter` and `_leave` on a move.

## Decision

- **Named pulses, counted in heartbeats.** A Lode daemon,
  `lode/daemons/pulse.lua`, called from `Master:heartbeat`. A game declares
  pulses in `game/config/pulse.lua` over `lode/defaults/pulse.lua`:

      return { pulses = { regen = { every = 10, spread = 10 } } }

  `every` is a whole number of heartbeats, 1 or more, with an upper cap.
  `spread` is a whole number from 1 to `every`, and defaults to `every`.
  The default config has no pulses, so a game that does nothing is
  unchanged. A bad value logs a clear error and the pulse is left off.
- **Spread over any interval.** The daemon keeps one bucket for each of
  `spread` phases of the cycle. A subscriber goes in the bucket chosen by a
  stable hash of its id, and fires once every `every` heartbeats. Phases are
  evenly spaced across the cycle, so `every = 3` spreads over 3 beats,
  `every = 2` over 2, and `every = 1` has one bucket. Nothing assumes a wide
  range. `spread = 1` is the shared tick, where everyone fires on the same
  beat. A game switches between the two with one setting.
- **The hook carries lateness.** Each subscriber gets
  `on_pulse(name, ticks_due)`. `ticks_due` is the number of ticks since its
  last one: 1 when on time, more when it ran late or was caught up. The
  author awards `rate * ticks_due`, so no regen is lost. The default does
  nothing, so Lode never names a resource.
- **A work cap for each heartbeat.** The daemon processes at most a set
  number of subscribers per heartbeat (a setting). The rest carry to the next
  beat, oldest due first. Batches run as separate `call_out`s with a
  protected call, so a slow or failing hook cannot abort the rest, and a
  subscriber that fails three times in a row is dropped and logged. The
  daemon logs and counts when the worst lateness reaches a full cycle.
- **Who receives it.** Any live object may subscribe with
  `Pulse.subscribe(name, obj)` and leave with `Pulse.unsubscribe`. A
  destroyed object is dropped. Players subscribe on entering the world and
  leave on removal. An NPC subscribes only while it needs the pulse, for
  example when hurt, and leaves when done, because an NPC at full health is
  most NPCs. The game calls these from its own hooks.
- **Groups and caps.** A hook `pulse_group(obj)` names a group: `player`,
  `npc` or `item` by default. `limits = { npc = 500, item = 2000 }` caps how
  many of a group are subscribed to one pulse. Over the cap an object is
  simply not ticked.
- **Lazy catch-up.** An object keeps the beat of its last tick in its own
  field. `Pulse.catchup(obj)` gives it one `on_pulse(name, ticks_due)` for the
  ticks it missed. Std calls it when a player enters an NPC's room and when
  an NPC joins an encounter. The game may call it elsewhere. An NPC outside
  the cap, far from any player, then costs nothing and still heals when
  someone sees it.
- **Items receive pulses.** An item may declare `pulse = { "regen" }`. It is
  subscribed while a living carries or wears it, from the `_enter` and
  `on_wear` events, and unsubscribed when it leaves or is destroyed. An item
  on a floor is not ticked unless it declares `pulse_floor = true`. Items are
  their own group with their own cap. Subscriptions are not saved. A restore
  or a move into an inventory subscribes again.
- **Gear that adds regen, by pull.** An item may declare plain data such as
  `gives = { regen = { hp = 2, ep = 1 } }`. `living:contributions(name)`
  returns a list of `{ item, data }` for what the living wears, found through
  `wearing()` so a forged `worn` field gives nothing. With a flag it also
  covers carried items. Std never reads `data`. The game's `on_pulse` sums it.
  A cache may hold the list. It is cleared on wear, remove and move events and
  rebuilt every few ticks, so a forged change cannot stay hidden for long.
- **Push and pull both.** Pull is the default for "gear adds regen" and costs
  nothing per item per tick. Push, an item's own `on_pulse`, is for behaviour
  such as a cursed ring or a torch that burns down.
- **Regen is not in `std`.** The reference kit (PRD unit U6) may ship an
  example that sums contributions into hp, ep and sp with a cap. It is
  optional and not part of `std`.
- **One heartbeat consumer.** `Master:heartbeat` calls the pulse daemon. The
  timed-action ticks of ADR 0016 use the same dispatch. The demo "* tick N"
  broadcast goes away.
- **Accessibility.** Pulses are silent by default. Any message is one short
  sentence the game writes. No countdown appears in output or a prompt (PRD
  R69). A command may say when the next tick comes, in one sentence.
- **Operators.** Metrics for subscribers (by pulse and group), ticks run,
  worst lateness and objects dropped, with no per-object label.

## Consequences

- No driver change. Work is one daemon, a config file, a few `std` calls, the
  `contributions` function, a command, a guide in `doc/lib/` and a contract.
- Removing the demo broadcast changes what the chat law expects from a
  heartbeat (`ChatLaw`). Update the law with it.
- Needs a lexlegis law, `PulseLaw`, with a model of the buckets. Its actions
  cover every value of `every` and `spread` from 1 up, shared and spread
  ticks, subscribe, unsubscribe, destroying a subscriber, a config change at
  run time, a work cap that causes lateness, catch-up, group caps, items that
  move between inventories, worn items with a forged `worn` field, and a hook
  that raises. Test it by mutation, like `EncounterLaw`.
- The `contributions` call scans the carried items, so its cost grows with
  inventory size. Cache it and measure.

## Not decided here

- Whether the cap is a count (the current lean) or a share of the work
  budget, which adapts to load.
- Whether batches should run as separate `call_out`s or in one apply, and how
  to stop one slow hook using the apply limit. Measure first.
- What happens to buckets when the config changes at run time: the aim is no
  double and no missing tick, and the law must prove it.
- Offline catch-up for a player who was away. A game rule.
- Whether regen pauses in a fight. A game rule inside `on_pulse`.
- Whether the `gives` data is checked against a schema.
- The command and setting names.
- Priority among NPCs under a cap, for example nearest to a player first.
