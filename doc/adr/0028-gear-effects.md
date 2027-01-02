# ADR 0028: Gear effects and timed statuses

Status: proposed. Nothing is built. Owner: Andy.

Revised to add timed statuses: effects that a player or an NPC gains for a
while and loses by themselves. They reuse the source, grant and hook
machinery of gear, so one rule covers both.

## Context

Gear must do things to the person who wears it. The owner named two cases:

- **On a tick.** A ring that heals a little each pulse, or a module that
  drains a little each pulse.
- **Passively.** A pair of boots that let the wearer fly, a cloak that hides
  them, a chip that lets them jack in. The effect is simply true while the
  item is worn.
- **For a while.** A potion that speeds the drinker for ten minutes, a poison
  that hurts each pulse until it wears off, a hack that blinds a drone. The
  target can be a player or an NPC, and nothing is worn. The first draft had
  no answer and said so ("Effects that expire", under "Not decided").

The event pipeline (ADR 0020) has only **global** hooks: a file under
`game/hooks/<kind>/` runs for every event of that kind. The design review
found that sockets and sets (ADR 0026) and the gear contributions of ADR 0017
all need hooks that run **only for the wearer of one item**, and that nothing
defined them.

Facts we checked:

- Worn state is derived from what a living wears (`wearer.lua` `wearing()`).
  `Object:move` clears `worn` without a message. A **stored** list of active
  effects can go stale when an item is dropped, destroyed or changed by a
  species change. An effect list that is **computed on demand** cannot.
- ADR 0017 already gives a pulse: a shared tick that systems subscribe to,
  with caps and a lateness rule. ADR 0016 gives timed actions.
- ADR 0022: a broken item counts for zero stats. It must also count for zero
  effects. ADR 0023: a stack is not one item and gives no effect.
- The game owns quantities (`doc/lib/conventions.md`). Lode cannot know what
  "regen" or "flying" means. It can carry the names and run the hooks.
- The 1 s apply limit cannot be caught (ADR 0020). A tick that runs for many
  livings at once must not put them all in one call.

Lode must serve any genre, so it names no effect and no stat. Fantasy has
`flying` and `regen`. Cyberpunk has `cloaked` and `overclocked`. They are the
same mechanism.

## Decision

### Sources: what counts as a worn thing

`Gear.sources(who)` answers the list of things that are **active** on a
living. The name is historical: a source is anything that carries `grants`
and `hooks`, gear or not. The list is computed **on demand** from what the
living wears and from the statuses on it, and is never stored. So it is
always true, and nothing needs undoing.

A source is, in this order:

1. the living's **natural** sources, if its species or class defines any (a
   natural ability), first of all;
2. each **timed status** on the living, oldest first and then by id (see
   "Timed statuses");
3. each **worn** item, in slot order and then by item id;
4. each **fitted thing** in a socket of a worn item, after its carrier
   (ADR 0026);
5. each **active set bonus**, after the items, in set id order (ADR 0026).

An item is a source only when it is **equipped**: worn, or held in a `grip`
slot (ADR 0048, `doc/lib/slots.md`). A pack item is not. A status is a
source until its end time. The result is memoized for the length of one
event or tick, so a hundred lookups cost one.

**Other systems exclude sources. This ADR names none of them.**
`Gear.exclude(id, fn)` registers a predicate, once, at load. A source for
which any predicate answers true is skipped, and so is everything fitted into
it. ADR 0022 registers "is broken" and ADR 0023 registers "is a stack". With
neither built, nothing is excluded, and this ADR needs neither. The
dependency runs one way: they call `Gear`, and `Gear` never reads a
`durability` or a `stack` field.

### Three ways a source acts

An item, a fitted thing, a set bonus, a status or a species entry may set
three fields. All three are data. Lode reads no others.

    grants = { flying = true, haste = 2 }
    hooks  = { "living_damage.ember_ward", "gear_tick.small_regen" }

- **`grants`: passive effects.** A table of effect id to `true` or a number.
  An effect id is an opaque word that matches `^[a-z][a-z0-9_]{0,31}$`.
  Lode ships none. **Amendment (ADR 0052):** Lode reads two, `blind` and
  `deaf`. ADR 0047 reads a third, `weight_pct`, a number that makes the
  living's load lighter or heavier.
  - `Effects.has(who, "flying")` is true if any source grants it.
  - `Effects.value(who, "haste")` sums the numbers of every source that
    grants it, and is 0 if none does. A `true` counts as 1.
  - A game reads these wherever it likes: a movement rule, a combat rule, an
    exit that needs `effect:flying` (ADR 0029). Lode does not decide what
    `flying` means.
- **`hooks`: event hooks for the wearer.** A list of hook names. Each names a
  hook file that is **carried**, see below. It runs in events that concern the
  wearer, or in the `gear_tick` notice, and only while the source is active.
- **Tick hooks** are carried subscribers of the notice `gear_tick` (below).
  They are how gear does something on a tick.

Limits, as settings in `game/config/gear.lua`: at most 16 `grants` and 8
`hooks` on one source, and at most 32 sources on one living. A lint checks
the file limits. The runtime cuts anything beyond them and logs once.

### Carried hooks

A **carried hook** is a hook file (ADR 0020) that sets `scope = "carried"`:

    -- game/hooks/living_damage/ember_ward.lua
    hook {
      scope = "carried",
      as    = "target",
      stage = "modify",
      order = 55,
      run = function(ev)
        if ev.data.type == "fire" then
          ev.data.amount = math.floor(ev.data.amount / 2)
          ev:say("Your " .. ev.source:name() .. " turns aside some of the fire.")
        end
      end,
    }

- **It never runs by itself.** It runs only for a living whose active source
  lists its name in `hooks`. A global hook cannot be named by an item, and a
  carried hook cannot run globally. A mix-up is an error in `check-game`.
- **`as` names the role.** A kind declares which fields of its `data` are
  **subjects**, living things that gear may act on:
  `event_kind { subjects = { "target", "attacker" } }`. A carried hook names
  the role it serves with `as`. It runs when the wearer is that subject. The
  default is the first subject. A kind with no `subjects` cannot have carried
  hooks, and `check-game` says so.
- **What it gets.** `ev` as for any hook, plus `ev.source` (the item, fitted
  thing, set or species entry that carries it) and `ev.holder` (the living).
- **Where it sorts.** Stage, then `order`, then the source's place in
  `Gear.sources`, then the hook name. A global hook and a carried hook at the
  same stage and order run global first. The result never depends on load
  order.
- **Same rules as any hook.** It may not name `seal` or `apply`. It cannot
  undo a seal or a core hook (ADR 0020). It is counted in the strikes of its
  file: a carried hook that times out three times is disabled for every
  wearer until it is reloaded.

### Ticks: gear that acts over time

A tick is not an event kind. Nothing outside the source needs to change a
tick before it is written: a "no healing here" rule belongs on the heal or
the damage that the tick becomes (ADR 0040), which are kinds. So the tick is
a notice (ADR 0020), `gear_tick`, and a tick hook is a **carried
subscriber** of it, a file under `notices/gear_tick/`:

    -- game/notices/gear_tick/small_regen.lua
    hook {
      scope = "carried",
      every = 3,
      run = function(tick)
        tick:change("hp", 2)
      end,
    }

- **`every`** is a number of beats of the pulse named `gear` (ADR 0017).
  Default 1. A subscriber runs when its `every` is due.
  `lode/defaults/pulse.lua` declares `gear = { every = 1, spread = 1 }`, so
  `every = 3` is three heartbeats. A game may retune it in
  `game/config/pulse.lua`, and may not remove it while any tick subscriber
  exists (a `check-game` error). It costs nothing while nothing subscribes
  to it. Status tick subscribers use the same pulse.
- **The notice.** The pulse daemon sends
  `Events.notify("gear_tick", { who = <living>, pulses = <n> })` once for
  each living with a due tick subscriber. A carried subscriber runs only for
  a source of that living that lists it, with `tick.source`, `tick.who` and
  `tick.pulses`. A global subscriber may observe every tick and cannot write
  a change.
- **`tick:change(stat, amount)`** appends `{ stat = ..., amount = ...,
  source = tick.source }` to the living's list of changes for this beat.
  Lode does not know what `hp` is.
- **One write.** When every carried subscriber of the living has run, the
  daemon calls `Gear.tick_write(who, changes)`, the only code that turns a
  tick into a write. It cuts `changes` to at most 16 entries and drops any
  entry whose amount is not a finite number, then calls
  `who:on_gear_tick(changes)` if the living's class defines it. The
  **game's** method writes the stats. With no method, nothing is written.
  Lode never invents a stat. It cannot know what is too much healing, so
  that limit is the game's (a `cap` hook on the heal, or its
  `on_gear_tick`).
- **Quiet.** The tick is silent. A notice has no reasons. A player does not
  hear "you regenerate" each pulse. A game that wants a message sends its
  own, from a timed action or a subscriber with a limit.
- **Subscription.** A living is subscribed to the pulse for `gear_tick` only
  while at least one active source lists a tick subscriber. `Gear.sources` is
  the test, so a drop, a break or a death ends it. A subscription checked at
  dispatch time also drops a destroyed object without relying on `_leave`.
- **No catch-up.** A missed tick (a late beat) is skipped. Gear acts while it
  is worn, and regeneration that was owed to a past beat is not paid later.
  This differs from the catch-up of a pulse that a game asks for.
- **Cost.** Work per beat is capped by ADR 0017's caps, and one notice per
  living is one call. A beat that has more due livings than the cap carries
  the rest to the next beat. The cursor is written before each living, so a
  timeout on one living does not lose the rest (ADR 0017).
- **In a fight.** A fight has its own clock (the round). `gear_tick` runs
  once for each round, in the tick step of the settle (ADR 0043), with
  `tick.in_fight` set. The pulse skips a living in a fight, so nothing
  ticks twice. There is no `gear_round` kind.

### Timed statuses

A **status** is a source that a living gains for a while and loses by itself.
It works the same on a player and on an NPC, because both are livings. A
status is **data**, one file, `game/status/<id>.lua`, in the style of
`room { }` (ADR 0007). The example is a sample, not a default:

    -- game/status/overheated.lua
    return status {
      name     = "overheated",
      duration = 120,                        -- seconds
      grants   = { slowed = true },
      hooks    = { "gear_tick.heat_damage" },
      tags     = { "heat" },
      stacking = "refresh",
    }

The id is the file name, as for a recipe. A file that returns `false` removes
a shipped status. Fields:

- `name` is the word a player reads. `duration` is a whole number of seconds,
  1 or more, at most `status.max_duration` (default 86400). A status may give
  `ticks` instead (ADR 0043), and `dot` or `hot` for damage or healing.
- `grants` and `hooks` are exactly the fields above, with the same limits.
  A tick hook works as for gear, and the subscription rule below holds.
- `tags` are opaque words (ADR 0027). A cure or a dispel names tags.
- `stacking` is `refresh` (default: a new application restarts the time),
  `extend` (adds the duration, up to the maximum), `stack` (adds one stack,
  up to `max_stacks`, and restarts the time) or `ignore` (keeps the old one).
  A grant with a number counts once for each stack in `Effects.value`. A
  `true` grant does not grow.
- `max_stacks` is a whole number from 1 to 99, default 1. `dispellable` and
  `hidden` are flags, default true and false.

Calls:

- `Status.apply(who, id, opts)` with `opts.duration`, `opts.by` (a name, for
  the log) and `opts.reason`. It answers `true`, or `false` and a sentence.
- `Status.remove(who, id, reason)`, `Status.dispel(who, { tags = { ... },
  max = n })` and `Status.clear(who, reason)`. A dispel skips a status that is
  not `dispellable`.
- `Status.has(who, id)`, `Status.list(who)` and `Status.left(who, id)`.
- `Effects.has` and `Effects.value` count the grants of every status with no
  other change. A game reads them as it reads gear.

**Time is computed, and the timer only tidies up.** A status stores `ends`, a
wall-clock second. It is active while `ends` is in the future, and
`Gear.sources` skips any status past it. A timer that runs late is never
wrong: it only delays the spoken line. One daemon, `lode/daemons/status.lua`,
keeps a min-heap ordered by `ends` and **one** self-arming `call_out` for the
earliest entry. There is no timer for each living, because `call_out` allows
256 pending calls on one object. A fire takes at most `status.batch` due
entries (default 50) and re-arms for the rest. An entry whose living is
destroyed is dropped at that moment, because `destruct` calls no `_leave`. An
entry whose `ends` has moved (a refresh) is stale and skipped.

**Applying a status is an event; ending one is not** (ADR 0020, "What
earns a kind"). An outside rule (a resistance, an immunity, a worn charm)
must be able to change an application, so `status_apply` is a kind:

| Kind | Stages that matter |
|---|---|
| `status_apply` | `modify`: refuse or change it (a resistance, an immunity). `seal`: duration at most the maximum, stacks at most `max_stacks`. `apply`: one write. `after`: speak and `Gear.changed` |

It declares `subjects = { "who" }`, so a worn item can carry a hook that
halves a poison or refuses a sleep. A status a hook added follows the same
rules as any other.

An end is a method and a notice. `Status.remove`, `Status.dispel`,
`Status.clear` and the expiry all end in one write, `Status.finish(who, id,
reason)`, the only code that takes a status off a living. `reason` is
`expired`, `removed`, `dispelled` or `cleared`.

- **Keep rules.** For `removed` and `dispelled` only, `Status.finish` first
  calls the config functions of `status.keep_rules` (in
  `game/config/status.lua`, keyed by id, merged by layer with
  `Config.merge_by_id`, run in id order). Each is `function(who, id,
  reason)` and returns `nil` to allow, or a sentence to keep the status. A
  kit's rule and the game's rule both run.
- **An expiry or a clear cannot be stopped.** `Status.finish` calls no rule
  for them, so no override of `remove` or `dispel` and no rule can keep an
  ended status alive.
- **After the write** it speaks the end, calls `Gear.changed(who)` and
  sends `Events.notify("status_end", { who, id, reason })` for anyone who
  only needs to hear it.

**Players keep their statuses, NPCs do not.** A player's statuses are saved in
one reserved field of the player's own document: a list of `{ id, ends,
stacks, by }`, at most 32. The contract and `doc/driver/persistence.md` change
first, as for `_cond` in ADR 0022. Offline time counts, as for decay in
ADR 0018. At login a status that has ended is dropped without a word, and one
whose file is gone is dropped and logged once. A save happens at logout and by
command, so a crash can lose a status gained since the last save, or bring
back one that was removed. We accept this for effects that last minutes. An
NPC is rebuilt at boot and is not saved, so its statuses end at a restart or
when it is destroyed. A living has at most 32 statuses (a setting). Past
that, an application is refused and counted.

**Death, and a tick.** Lode does not decide what death does. A game calls
`Status.clear(who, "death")`. A status with a tick hook is a tick source like
any other: the living is subscribed to the pulse while one is active, the
cap of ADR 0017 applies (an NPC is in the `npc` group), a tick past `ends` is
skipped, and a missed tick is not paid back.

**Speech.** A start and an end are one short sentence each, from
`texts.status[<id>]` (`start`, `stop`, `name`). The start joins the one
spoken line of `status_apply` (ADR 0020). The end is said by
`Status.finish`. In a fight they go to the encounter's event line, as
the band change of ADR 0022 does. A status with no text is silent, and
`check-game` warns. A command (its word comes from `texts`) lists the
statuses, one line each, in the order above: "Overheated, about 2 minutes
left." The time is in coarse words, it is given on request only and never in
the prompt, and nothing counts down. A `hidden` status is never listed or
spoken, and staff see it. A cure item calls `Status.dispel`. **Amendment (ADR
0052):** a `start` text may hold `{duration}`, filled once from the time left
after the application, in the same coarse words ("3 rounds", "about a
minute"). It is said only at the start and never counted down.

**Lint.** `Status.lint()` is registered with `Lint.register("status", fn)`.
It reports: a `duration` that is not a whole number from 1 to the maximum; an
unknown `stacking`; `max_stacks` above 1 with a `stacking` that cannot use it;
a `hooks` name that does not exist or is global; a status with no `texts`
line; a `grants` id with no effect text; and a tag that nothing dispels, as
information only.

### When the set of active sources changes

A wear, a remove, a break, a repair, a fit, an unfit, or a status gained or
ended can change the sources.

**Wearing is an event; removing is a method.** The std wearing code (ADR
0012, `wearer.lua`) emits `item_equip` when a living puts an item on or
holds it, with `data = { who, item, slots }` and `subjects = { "who" }`.
`apply` is the existing wear write, and its seal keeps all slots or none.
A `modify` hook on `item_equip` is the place for a game rule such as "this
grade needs level 90" (ADR 0021). Taking an item off is `Living:unequip`
(ADR 0048): the living's and the item's `can_unequip`, the one write that
clears every slot, then `on_unequip`. The ask and notify hooks around both,
and their order, are ADR 0048's, with ADR 0012's `can_wear` kept as an
alias.

Every write that can change the sources calls `Gear.changed(who)`, if
`Gear` is built: the `after` stage of `item_equip` and `status_apply`, the
unequip write, `Status.finish`, the condition write of ADR 0022 and the
socket write of ADR 0026. A worn item that is destroyed or moved without a
remove also calls `Gear.changed(who)`: from its `remove()` for `destruct`
(object-model D6 runs it first), and from `set_species` for a species
change. So `Vis.touch` runs (ADR 0052), and a lost blindfold is heard.

`Gear.changed` sends the notice `gear_change` (`Events.notify`, ADR 0020),
with `data = { who, gained = {...}, lost = {...}, removed = <item> }`. The
two lists are the effect ids that became true and that stopped. **Unequip
always sends it,** because unequip is no longer a kind: the unequip write
sends `gear_change` with `removed` set, even when no effect changed and
even with no `Gear` built (then both lists are empty). A watcher such as a
quest step (ADR 0032) reads `item_equip` for a wear and this notice for a
removal. The notice changes nothing, so it is not a kind. A subscriber in
`<layer>/notices/gear_change/` may speak once, in one sentence ("You rise
into the air."), and may call another system. Sent inside an event, it is
queued like a follow-up (ADR 0020). Lode says nothing by itself.

If a game subscribes nothing, a player gets only what the item's own `on_wear`
says. `examine` lists an item's effects, one short line for each `grants`
entry, from `texts.effects[<id>]` in the gear config, an entry of the form
`{ name = "flight", line = "You can fly." }` like `texts.status` (ADR 0029
reads `name`). An id with no text
produces no line, and `check-game` warns.

### Genre and kits

Lode ships no effect id, no tick hook and no carried hook. The fantasy kit
(ADR 0027) may ship samples: `flying`, `regen`, and the hook files that read
them. A cyberpunk game writes `cloaked` and `overclocked` and its own hooks.
The tests run the same laws against the fantasy kit and the chip-and-module
fixture.

### Tooling

`Gear.lint()` is registered with `Lint.register("gear", fn)`. It reports:
an item that names a hook that does not exist; a hook that names an item
scope but is not `carried`; a carried hook that no source lists; a carried
hook on a kind with no `subjects`; a `hooks` name for a global hook; a `grants`
id with no `texts.effects` line; more `grants` or `hooks` than the limit; a
tick hook with `every` that is not a positive whole number; and a source that
lists a tick hook but is never worn.

A builder command `gear <living>` lists the living's active sources, the
effects they grant and the hooks they carry, in order. It is the answer to
"why can this player fly?".

## Consequences

- **Later ADRs build on this one.** ADR 0041 registers a `Gear.exclude`
  predicate for disabled limbs. ADR 0042 gives six grant prefixes a meaning
  (`immune_`, `resist_`, `vuln_`, `soak_`, `amp_`, `pierce_`). ADR 0040 and
  ADR 0044 make the default `on_gear_tick` call `receive_damage` and
  `receive_heal`. ADR 0043 adds `ticks`, `dot` and `hot` to a status.
- No driver change. The work is `lode/util/gear.lua` (`Gear.sources`,
  `Gear.exclude`, `Effects`), `lode/util/status.lua` and
  `lode/daemons/status.lua`, the `status { }` constructor, the `scope`, `as`
  and `every` hook fields, `subjects` and `quiet` on `event_kind`, the
  `grants` and `hooks` item fields, the `item_equip` and `status_apply`
  kinds, the `gear_tick`, `gear_change` and `status_end` notices, carried
  notice subscribers, `Gear.tick_write`, `Status.finish` and its keep
  rules, the
  `gear` pulse in `lode/defaults/pulse.lua`, the pulse hookup, one reserved
  field of the player document, two lints, a guide in `doc/lib/` and a
  builder help topic.
- **ADR 0017** drops its own `contributions` and `gives` pull. Gear acts
  through this ADR. The pulse keeps its caps, lateness and strikes.
- **ADR 0022** registers "is broken" with `Gear.exclude`, as a tunable
  default, and **ADR 0023** registers "is a stack". **ADR 0026** makes
  fitted things and set bonuses sources with the same three fields.
- **ADR 0016** no longer says that an effect with a duration is an object. It
  is a status. **ADR 0029** gets a `status:` term.
- A game with no `grants`, no `hooks` and no status file sees no change.
- Gear effects are not saved. Every one is derived from what is worn, so a
  restore needs no repair step, and a login recomputes it for free. The only
  saved part is a player's list of statuses, and it is data with an end time,
  not derived state.
- Needs a lexlegis law with a model: source order across items, fitted things
  and sets; a broken item and a stack giving nothing; `Effects.has` and
  `Effects.value` after a wear, a remove, a drop, a destroy and a species
  change; a carried hook running only for its wearer and role; the order
  with global hooks; the tick with `every`, a late beat, a destroyed wearer
  and a full beat; the cut on `changes` in `Gear.tick_write`; `gear_change`
  gained and lost; and
  the limits. **For statuses:** apply in each stacking mode, a refused apply,
  the seal on duration and stacks, expiry against a fake clock, a timer that
  runs late (nothing wrong is granted meanwhile), a refresh that moves the
  heap entry, more due entries than the batch, a dispel by tag and one that a
  keep rule stops, a kit rule and a game rule that both run, an expiry that
  no rule can stop, the `status_end` notice, death and destruction, the
  limit of 32, two statuses that grant one effect, a tick hook under a status,
  a player's save and load (ended dropped, offline time counted) and an NPC
  that is not saved. **Each law also runs with excluders absent** (no
  condition, no stacks). Checked with mutation tests through `scripts/capped`.
- Metrics: `gear{event}` with a fixed `event` label: `tick`, `tick_dropped`,
  `change` and `hook_disabled`. `status{event}` with `apply`, `refresh`,
  `stack`, `refused`, `end`, `dispel`, `dropped` and `capped`. No effect,
  status or tag id is a label (ADR 0027).
- Accessibility: a tick never speaks. A change speaks once at most. A status
  speaks at its start and its end, one sentence each, and never counts down.
  Effect text is one short line each on examine, in a steady order (sorted by
  id).

## Not decided here

- **Statuses with no end.** A status needs a duration today. One that lasts
  until removed would also serve as a flag (a quest stage, a mark), so it
  waits for the question of per-character flags.
- **Durations in rounds or turns.** ADR 0043 adds `ticks`, a count of the
  clock the living is on. Otherwise a status ends by wall-clock time only. A
  fight that wants "three rounds" or a turn-based game needs a named clock
  (`clock = "round"`). The field is left open for it, and ADR 0016 is where the
  clocks are defined.
- **Groups of exclusive statuses** ("only one food effect"). Use a `modify`
  hook on `status_apply` until the need is clear.
- **Effects that conflict.** Sums are the default. A rule such as "the
  strongest wins" is a game hook that reads `Effects.value`.
- **Conditions on a grant** ("only at night"). A carried hook can check the
  world, and a game can wrap `Effects.has`. Lode adds nothing.
- **`gear_round`.** Not needed. ADR 0043 runs a tick hook once for each round
  in a fight, as `gear_tick`, and adds `ticks`, `dot` and `hot` to a status.
  ADR 0040 makes the default `on_gear_tick` write meters, and death clear
  statuses.
- **Curses.** An item that cannot be removed is an item `can_unequip` hook
  that refuses (ADR 0048), and a cursed effect is a grant. Nothing new is
  needed, and nothing is shipped.
