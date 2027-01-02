# ADR 0043: Damage over time

Status: proposed. Nothing is built. Owner: Andy.

A poison, a burn or a bleed is applied, hurts on each tick, and wears off. It
is a timed status (ADR 0028) that does damage (ADR 0040) of a type (ADR 0042).
Most of the parts exist. This ADR fixes the gaps: what a tick is, how a fight
and the world count it, who gets the credit, and what a listener hears.

## Context

ADR 0028 gives a status a `duration` in seconds, `grants`, `hooks`, tick hooks
on the `gear` pulse, stacking, dispel by tag, and an end notice. It says a tick
writes a stat only through the game's `on_gear_tick`, that a fight needs a
`gear_round` (left open), and that "durations in rounds" are not decided.
ADR 0040 makes a negative change to a meter a `living_damage`, but gives it no
type, attacker or credit. ADR 0042 gives damage types and defenses.

Facts we checked:

- A tick is one heartbeat (2 seconds today) outside a fight and one round in
  a fight, and the pace floor changes how long a tick takes, never how many
  ticks an action needs (PRD R74, R79; ADR 0016).
- The pace is a player setting for access. It must never change how much a
  poison hurts (PRD R30 says no one gets more actions whatever the pace).
- ADR 0040's settle runs after the last action of a round and before the
  report. Downs and deaths are checked there, so a tick that is part of the
  settle counts with the actions.
- ADR 0028: a status has at most 32 per living, `every` is a count of beats,
  an expiry cannot be cancelled by a hook, a player's statuses are saved with
  an end time, and offline time counts. An NPC's are not saved.
- ADR 0020: a timeout cannot be caught. It aborts the whole round.
- ADR 0040: `Status.clear(who, "death")` runs on a death. A downed or dead
  living takes no more ticks.
- `Status.apply(who, id, opts)` takes `opts.by` as a name for the log.

Alternatives we weighed:

- **Duration in seconds only.** A slow pace then means fewer ticks, so a
  player who needs a slow round would take less poison and give less. Pace
  must not decide outcomes. We did not take it.
- **A timer for each status.** ADR 0028 forbids it (256 call_outs on one
  object) and uses one heap. We keep that.
- **A separate DoT system with its own list.** The status list already has
  stacking, dispel, saving, speech and a limit. We did not take it.
- **Ticks as a free action in the round** that resolve before the others. The
  order would then decide who lives. They settle together instead.

## Decision

### A DoT is a status with a `dot` field

A status file (ADR 0028) may carry `dot`. It is the short form of a tick hook
that does damage, so an author writes data and not a hook:

```lua
-- game/status/poisoned.lua
return status {
  name     = "poisoned",
  ticks    = 8,                      -- counted in ticks, see below
  tags     = { "poison" },
  stacking = "stack",
  max_stacks = 5,
  dot = { type = "poison", amount = 3, every = 2 },
}
```

| Field | Meaning | Default |
|---|---|---|
| `type` | A damage type (ADR 0042). It meets the victim's defenses. | required |
| `amount` | Damage for each tick, for each stack. A whole number of 0 or more. | required |
| `every` | A tick of damage for each `every` ticks. | 1 |
| `zone` | A slot id (ADR 0041) to hurt, with limbs on. | none |
| `spare` | If true, a tick never takes life below the floor plus 1, after the defenses. It is the `spare` field of ADR 0040, the one way to make damage non-lethal. | false |

- **`hot`** is the mirror for healing: `hot = { amount = 2, every = 1 }` emits
  `living_heal`. It is the same machinery and never hurts.
- A status with both `dot` and `hooks` runs both. A game that wants a tick
  that does more than damage writes a tick hook (ADR 0028) as before.
- **`amount` may be set at application:** `Status.apply(who, "poisoned",
  { by = attacker, amount = 5, ticks = 6 })`. The number is **taken at that
  moment and kept** (a snapshot), after a seal: a whole number from 0 to
  `dot.max_amount` (default 1000). A strong caster's poison hurts more, and a
  later change to the caster does not change it.
- **The victim's defenses are read at each tick,** not at application
  (ADR 0042). A poison resistance put on mid-poison counts at once. The
  attacker's `amp_` grants are read at each tick **if the attacker is still
  live**, and not at all if not.

### The clock: a duration in ticks

ADR 0028 counts a status in seconds. A DoT needs a count that a slow pace
cannot change. A status file gives **`ticks` or `duration`**, never both:

- `duration` is seconds (ADR 0028, unchanged). It suits a buff.
- `ticks` is a whole number from 1 to `status.max_ticks` (default 1000). The
  status lasts that many **ticks of the clock its living is on**, and ends when
  the count reaches 0.
- **The clock follows the living.** Outside a fight a tick is a heartbeat. In
  a fight it is a round. The registry of fights says which (ADR 0016 does the
  same for a timed action). When a living joins or leaves a fight the count
  is kept, and the next tick comes from the new clock. The status records
  which clock ticked it last, so no tick is lost or doubled.
- **A status does not tick in the tick in which it was applied.** The first
  tick is the next one. So an application in the middle of a round, before or
  after the victim acts, gives the same result.
- **Offline, a counted status waits.** It does not tick and does not run down
  while its player is away, so no one dies by logging out or is cured by it.
  A seconds status keeps the rule of ADR 0028 (offline time counts). A
  character who is gone in a fight is still in it and still ticks.
- **What is saved.** A player's status entry gains `ticks_left` in place of
  `ends`: `{ id, ticks_left, stacks, by, amount }`. The contract and
  `doc/driver/persistence.md` change first, as for ADR 0028.

### Where the tick runs

- **Outside a fight,** the existing `gear` pulse (ADR 0017, 0028) gives the
  tick. A living is subscribed only while it has a status that ticks. The caps
  and the "no catch-up" rule of ADR 0028 hold: a late beat is skipped, and a
  counted status does not lose a tick to it, because a late beat only delays.
- **In a fight,** the combat class calls `Status.round(f)` for each fighter,
  in join order, as the **first step of the settle** (ADR 0040), before the
  commit. `Status.round` does two things: it ticks every counted status, and
  it runs the carried subscribers of the `gear_tick` notice for **every**
  source of the living, worn gear included, once, then `Gear.tick_write`,
  the one write of ADR 0028 (at most 16 changes, finite amounts only). So
  ADR 0028's `small_regen` still works in a fight. The pulse skips a living that
  is in a fight, so nothing ticks twice. The kind `gear_round` of ADR 0028 is
  not needed: a tick subscriber runs as `gear_tick` in both places, with
  `tick.in_fight` telling which. ADR 0028's "not decided"
  line is closed.
- **Order in the settle.** Fighters in join order, then each fighter's sources
  oldest first (the order of `Gear.sources`). Tick writes are summed with the
  round's other writes and clamped once (ADR 0040), so the net change does
  not depend on the order. A hook that reads life sees join order, which is
  the same every time.
- **A counted status is active while `ticks_left` is above 0.** `Gear.sources`
  uses that test in place of the end time of ADR 0028, so a counted status
  that cannot tick (its living is down, or away) still gives its grants, and
  one that has run down gives nothing.

### The tick

A tick is not an event kind (ADR 0020, "What earns a kind", and the list
in ADR 0027). The write it makes is a `living_damage` or a `living_heal`,
which are kinds, so every outside rule already reaches it there. For one
tick of one status, `Status.round` does this:

1. **The amount.** `dot.amount` (or the snapshot) times `stacks`, in a
   table `t = { who, status, amount, type, attacker, zone, ticks_left,
   stacks, finish = false }`.
2. **The status's own rule.** If the status file gives a function `tick`,
   it is called with `t`. It may change `t.amount` (a poison that weakens)
   or set `t.finish = true` to end the status early. A rule a kit ships
   for every tick is a config function in `status.tick_rules`, merged by
   layer (ADR 0027), called after it.
3. **The write.** It calls `who:receive_damage` (or `receive_heal`, ADR
   0044), so an override and every hook see it, with `type`, `source =
   <status id>`, `attacker`, `zone`, `dot = true`, and `spare` from
   `dot.spare`. The seal of `living_damage` or `living_heal` makes the
   amount a whole number of 0 or more. A saving throw is a `modify` hook
   on `living_damage` that reads `ev.data.dot`.
4. **The notice.** It sends the notice `status_tick` (`Events.notify`,
   ADR 0020) with `t` and the result, for counters and observers. It has
   no stages and no reasons, so it is silent.

- **`spare`** is read by the seal of `living_damage` (ADR 0040), which cuts
  the amount so that life stays above the floor. It runs after the defenses,
  so `amp_` or a vulnerability cannot take the last point.
- **`Status.round` owns the count** (`every` skips some ticks). After the
  write, or the skip, it lowers `ticks_left`. At 0, or if `finish` was set,
  it calls `Status.finish(who, id, "expired")`. No rule can stop the count,
  because the rules only see `t`.
- **It is one write for one tick of one status,** so ADR 0042's defenses, ADR
  0041's armour by zone and every game hook on `living_damage` apply with no
  new code. A hook that should skip DoT (a rule that armour does not soak
  poison) checks `ev.data.dot`.
- **`every`** is applied by `Status.round` before the write: a status with
  `every = 2` makes a write at each second tick and none between.
  `ticks_left` still counts every tick, so `ticks = 8, every = 2` gives four
  writes.
- **The end.** `Status.finish` (ADR 0028) is a method that removes the
  status and then sends the `status_end` notice. The `status.keep_rules`
  config functions may keep a status on other removals, but an expiry
  cannot be stopped. A cure calls `Status.dispel` with tags, as before.
  `Status.clear(who, "death")` ends all of them.
- **A downed or dead living takes no tick.** `Status.round` skips the tick
  for a living that was down at the start of the settle (`Combat.is_down`) or
  with `who.dead`, and a counted status on it does not run down.

### Credit and death

- `attacker` is the applier, taken from `opts.by`, **if it is live**. The
  status keeps the object in memory, and a name in a player's saved entry. A
  name is looked up among online players at each tick, and gives no attacker
  if none is found.
- A tick that takes life to the floor emits the same `living_down` and
  `living_die` as any damage (ADR 0040). `killer` is the applier if live
  (ADR 0040 says the same). If not, it is `nil` and `cause` is the status
  id. Credit follows ADR 0040's contributors, so a DoT's damage counts for
  its applier.
- In a fight the fall is settled with the others, after every tick. Outside a
  fight it is checked at once.
- A status applied by a fighter who then dies keeps ticking and credits no one.

### What a listener hears

- **Outside a fight a tick says nothing.** The `status_tick` notice never
  speaks, and the `living_damage` or `living_heal` a tick makes is `quiet`
  when `data.dot` is set and the living is not in a fight (ADR 0044, ADR 0020
  `quiet`). The start and the end are one sentence each from
  `texts.status[<id>]`. A band change of life is still said once (ADR 0040), so
  a player hears when they are in real danger. The prompt shows their life.
- **In a fight a tick on the listener is one short sentence,** said once for
  each status and round: "Poison sickens you." It is built from the type's
  name and verb (ADR 0042), or `texts.status[<id>].tick` if the game gives
  one. Priority 7. A tick on someone else is priority 2 and is cut first. A
  fall by a tick is priority 9 as for any fall.
- **Stacks are not counted aloud.** "Poison sickens you." is the same at one
  stack and at five. The exact amount shows with `combat_numbers`.
- **A list is on request only.** The status command (ADR 0028) gives the
  coarse word for a counted status: "just begun", "about half gone", "almost
  gone". It never counts down. This is a coarse word on request, the same
  accepted exception as `/left` (ADR 0016), and never part of a round.
- **A hidden status with a `dot` is a lint error.** A player must not be hurt
  by a source they are never told about.

### Limits and cost

- At most 8 `dot` or `hot` statuses on one living (`status.max_dots`),
  inside the 32 of ADR 0028. An application past it is refused and counted.
- One settle does at most fighters times 8 tick writes. The 1 second apply
  limit cannot be caught (ADR 0020), so a fight of many fighters with many
  DoTs could time out the round, and a timeout ends the fight with "error"
  (PRD R99). The tick hook's strike rule disables a hook that keeps timing
  out. The ceiling must be measured before it is fixed.
- The heap of ADR 0028 stays for seconds statuses. A counted status is not in
  it: the tick itself lowers the count, so no entry can be stale.

## Consequences

- **No driver change.** The work is `lode/util/status.lua` and
  `lode/daemons/status.lua` (the `dot` and `hot` fields, `ticks`,
  `Status.round`, the clock switch), the `tick` function of a status, the
  config list `status.tick_rules`, the `status_tick` notice, the settle call in
  the combat class, the schema and prelude for `dot`, `hot` and `ticks`, one
  field in the saved status entry, a lint, a guide in `doc/lib/` and a help
  topic.
- **Amends:** ADR 0028 (`ticks` as a second kind of duration, `dot` and `hot`,
  `gear_round` is not needed, a fight's tick is the round), ADR 0040 (the
  settle runs ticks first), ADR 0016 (no change to the rule, and it gets a
  line),
  ADR 0042 (a DoT is a `living_damage` with `dot = true`, and the hint in its
  "Not decided" is now decided), ADR 0027 (one metric name, the build order).
  Each gets a line that points here.
- **Build order.** After ADR 0028 and ADR 0040, and with ADR 0042 for types.
  It works with no limbs and no defenses.
- **Metrics:** one name, `dot{event}` (ADR 0027), with 6 values: `tick`,
  `hot`, `down` (a tick took life to the floor), `refused`, `capped` and
  `ended`. No status, type or
  attacker is a label. ADR 0027 keeps the running count of names.
- **Lint** (`check-game`): `ticks` and `duration` both set; `dot.type`
  undeclared; `amount` that is not a whole number of 0 or more; `every` that
  is not a positive whole number; a `dot` on a `hidden` status; a `dot.zone`
  that is not a slot of any species; a `stacking` of `extend` on a counted
  status (it adds ticks, and is allowed, but says so); `max_stacks` over 1
  with `ignore`.
- **Tests:** a lexlegis law with a model of one living over apply, ticks,
  fight joins and leaves, dispel and death:
  - **Total damage is `amount * stacks * ticks / every` whatever the pace,**
    the round length and the heartbeat, before defenses and cuts.
  - No tick in the tick of application, and the same result if it is applied
    before or after the victim's action.
  - A living that joins or leaves a fight mid-poison loses no tick and gets
    none twice.
  - `spare = true` never takes the last point, and a tick with no `spare`
    can.
  - A downed living takes no tick and its count does not run down.
  - Defenses apply by type at each tick, and a resistance put on mid-way
    counts.
  - A snapshot amount ignores later changes to the caster. `amp_` is read only
    while the caster is live.
  - `stack` scales by stacks, `refresh` restarts the count, `ignore` keeps it.
  - A player's counted status does not run down offline and is saved.
  - A dispel by tag stops ticks at once. `Status.clear(who, "death")` clears.
  - A `tick` function or a tick rule can end a DoT early, and nothing can
    stop the count or cancel the expiry.
  - The same net change at the settle in any order of fighters and statuses
    (a hook that reads life is fixed by join order).
  - `spare = true` holds with `amp_` and `vuln` in play, and worn gear's
    `gear_tick` subscribers run once for a round.
  - A hot never goes over the maximum.
  Mutation tests run through `scripts/capped` in a capped container. A test
  that a looping tick hook is counted and then disabled needs the driver-level
  test of ADR 0020.
- **Accessibility:** a tick is silent in the world, and a fight's tick is one
  short sentence. Stacks are never counted aloud, no sentence counts down, a
  pace never changes how much damage a DoT does, and no hidden source can
  hurt.

## Not decided here

- **Separate stacks for each applier.** Today one status instance holds all
  stacks, and the last applier gets the credit. A mode `per_source` that keeps
  one instance for each applier is a later change.
- **Damage that is a fraction of the victim's life** (a percent burn). A
  status's `tick` function can set `t.amount` from `Vitals.get`. Lode
  ships none.
- **DoT on other meters** (a drain of mana). A tick subscriber with
  `tick:change` does it (ADR 0028).
- **An area that hurts whoever stands in it** (a fire on the floor). That is a
  room or area rule that applies a status on entry and on each tick. Lode
  ships none.
- **Spreading** (a burn that catches), and **damage that extends on a repeat
  hit.** `stacking = "extend"` and a hook cover the simple cases.
- **The ceiling on DoT writes in one settle.** It needs a measurement (see
  "Limits and cost").
- **A status that ends when its source does** (a poison that ends if the
  poisoner dies). Today it keeps ticking.
- **Saving `by` as an object reference.** A player's saved entry keeps a name,
  so credit after a restart goes to no one unless the applier is online and
  found by name.
