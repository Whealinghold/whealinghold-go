# ADR 0028: Gear effects

Status: proposed. Nothing is built. Owner: Andy.

## Context

Gear must do things to the person who wears it. The owner named two cases:

- **On a tick.** A ring that heals a little each pulse, or a module that
  drains a little each pulse.
- **Passively.** A pair of boots that let the wearer fly, a cloak that hides
  them, a chip that lets them jack in. The effect is simply true while the
  item is worn.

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
living. It is computed from what the living wears, **on demand**, and never
stored. So it is always true, and nothing needs undoing.

A source is, in this order:

1. each **worn** item, in slot order and then by item id;
2. each **fitted thing** in a socket of a worn item, after its carrier
   (ADR 0026);
3. each **active set bonus**, after the items, in set id order (ADR 0026);
4. the living's **own** sources, if its species or class defines any (a
   natural ability), first of all.

An item is a source only when it is **worn in a worn slot or held in a hand
slot**. A pack item is not. A **broken** item is not (ADR 0022), and neither
is anything fitted into it. A **stack** is never one (ADR 0023). The result
is memoized for the length of one event or tick, so a hundred lookups cost one.

### Three ways a source acts

An item, a fitted thing, a set bonus or a species entry may set three fields.
All three are data. Lode reads no others.

    grants = { flying = true, haste = 2 }
    hooks  = { "living_damage.ember_ward", "gear_tick.small_regen" }

- **`grants`: passive effects.** A table of effect id to `true` or a number.
  An effect id is an opaque word that matches `^[a-z][a-z0-9_]{0,31}$`.
  Lode ships none.
  - `Effects.has(who, "flying")` is true if any source grants it.
  - `Effects.value(who, "haste")` sums the numbers of every source that
    grants it, and is 0 if none does. A `true` counts as 1.
  - A game reads these wherever it likes: a movement rule, a combat rule, an
    exit that needs `effect:flying` (ADR 0029). Lode does not decide what
    `flying` means.
- **`hooks`: event hooks for the wearer.** A list of hook names. Each names a
  hook file that is **carried**, see below. It runs in events that concern the
  wearer, and only while the source is active.
- **Tick hooks** are carried hooks of the kind `gear_tick` (below). They are
  how gear does something on a tick.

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

A tick hook is a carried hook on the kind `gear_tick`:

    -- game/hooks/gear_tick/small_regen.lua
    hook {
      scope = "carried",
      stage = "modify",
      every = 3,
      run = function(ev)
        ev:change("hp", 2)
      end,
    }

- **`every`** is a number of pulses (ADR 0017). Default 1. A hook runs when
  its `every` is due.
- **The event.** The pulse daemon emits `gear_tick` once for each living with
  a due tick hook, with `data = { who = <living>, pulses = <n>, changes = {} }`.
  The kind is declared `subjects = { "who" }` and `quiet = true`.
- **`ev:change(stat, amount)`** appends `{ stat = ..., amount = ..., source
  = ev.source }` to `ev.data.changes`. Lode does not know what `hp` is. A hook
  may also change or drop entries, so a "no healing here" rule is a `modify`
  hook that clears the list.
- **Seal.** Lode's seal on `gear_tick` cuts `changes` to at most 16 entries
  and drops any entry whose amount is not a finite number. It cannot know
  what is too much healing, so that limit is the game's (a `cap` hook).
- **Apply.** The daemon calls `who:on_gear_tick(changes)` if the living's
  class defines it. The **game's** method writes the stats. With no method,
  nothing is written. Lode never invents a stat.
- **Quiet.** The tick is silent. Its reasons go to the log and the trace, not
  to the player. A player does not hear "you regenerate" each pulse. A game
  that wants a message sends its own, from a timed action or an `after` hook
  with a limit.
- **Subscription.** A living is subscribed to the pulse for `gear_tick` only
  while at least one active source lists a tick hook. `Gear.sources` is the
  test, so a drop, a break or a death ends it. A subscription checked at
  dispatch time also drops a destroyed object without relying on `_leave`.
- **No catch-up.** A missed tick (a late beat) is skipped. Gear acts while it
  is worn, and regeneration that was owed to a past beat is not paid later.
  This differs from the catch-up of a pulse that a game asks for.
- **Cost.** Work per beat is capped by ADR 0017's caps, and one event per
  living is one call. A beat that has more due livings than the cap carries
  the rest to the next beat. The cursor is written before each living, so a
  timeout on one living does not lose the rest (ADR 0017).
- **In a fight.** A fight has its own clock (the round). A later kind,
  `gear_round`, runs the same way once for each round. The hook names the
  kind it wants. `gear_tick` does not run a second time inside a round.

### When the set of active sources changes

A wear, a remove, a break, a repair, a fit or an unfit can change the
sources. The emitters of those events (ADRs 0022 and 0026) call
`Gear.changed(who)` in their `after` stage. It emits `gear_change`, with
`data = { who, gained = {...}, lost = {...} }`. The two lists are the effect
ids that became true and that stopped. It is an `after` event: a hook may
speak once, in one sentence, ("You rise into the air.") and may
`ev:emit` a follow-up. Lode says nothing by itself.

If a game hooks nothing, a player gets only what the item's own `on_wear`
says. `examine` lists an item's effects, one short line for each `grants`
entry, from `texts.effects[<id>]` in the gear config. An id with no text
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

- No driver change. The work is `lode/util/gear.lua` (`Gear.sources`,
  `Effects`), the `scope`, `as` and `every` hook fields, `subjects` and
  `quiet` on `event_kind`, the `grants` and `hooks` item fields, the
  `gear_tick` and `gear_change` kinds, the pulse hookup, a lint, a guide in
  `doc/lib/` and a builder help topic.
- **ADR 0017** drops its own `contributions` and `gives` pull. Gear acts
  through this ADR. The pulse keeps its caps, lateness and strikes.
- **ADR 0022** says a broken item is not a source. **ADR 0026** makes fitted
  things and set bonuses sources with the same three fields.
- A game with no `grants` and no `hooks` on any item sees no change.
- Nothing is saved. Every effect is derived from what is worn, so a restore
  needs no repair step, and a login recomputes it for free.
- Needs a lexlegis law with a model: source order across items, fitted things
  and sets; a broken item and a stack giving nothing; `Effects.has` and
  `Effects.value` after a wear, a remove, a drop, a destroy and a species
  change; a carried hook running only for its wearer and role; the order
  with global hooks; the tick with `every`, a late beat, a destroyed wearer
  and a full beat; the seal on `changes`; `gear_change` gained and lost; and
  the limits. Checked with mutation tests through `scripts/capped`.
- Metrics: `gear{event}` with a fixed `event` label: `tick`, `tick_dropped`,
  `change` and `hook_disabled`. No effect id is a label (ADR 0027).
- Accessibility: a tick never speaks. A change speaks once at most. Effect
  text is one short line each on examine, in a steady order (sorted by id).

## Not decided here

- **Effects that expire** (a buff for ten minutes). A timed action (ADR 0016)
  or a game event can add and remove a grant on the living itself. Lode has
  no buff list yet.
- **Effects that stack or conflict.** Sums are the default. A rule such as "the
  strongest wins" is a game hook that reads `Effects.value`.
- **Conditions on a grant** ("only at night"). A carried hook can check the
  world, and a game can wrap `Effects.has`. Lode adds nothing.
- **`gear_round`.** It waits for combat.
- **Curses.** An item that cannot be removed is `can_remove` (ADR 0012 hooks),
  and a cursed effect is a grant. Nothing new is needed, and nothing is shipped.
