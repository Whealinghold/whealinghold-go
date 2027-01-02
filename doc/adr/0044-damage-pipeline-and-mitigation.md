# ADR 0044: The damage pipeline, mitigation and effects

Status: proposed. Nothing is built. Owner: Andy.

The owner's rule: **all damage is hookable**, and an author can write their
own rules for mitigation and for other effects of a hit. This ADR closes the
places where ADRs 0040 to 0043 let a number change without a hook seeing it,
and adds the few tools an author needs to write a shield, a parry, a thorns
effect or a bodyguard without editing Lode.

## Context

ADR 0020 gives hooks at stages. ADR 0040 makes a hit a `living_damage` event.
ADR 0042 ships the defense hooks as tunable defaults. An author can already add,
replace and remove a hook by name. A review of 0040 to 0043 found these gaps:

- **Direct writes.** ADR 0040 says the only writers of life are the events,
  but `Vitals.change` is public. A trap, a fall or a game's own code can lower
  life with no event, so no hook sees it.
- **The limb share.** ADR 0041 writes the life share (`through`) of a limb hit
  inside one `apply`. A hook cannot see or change it, and the defense hooks of
  ADR 0042 would count it twice if it were an event.
- **Other meters.** Damage to a meter that is not life (stun, a shield, sanity)
  has no event at all, so a game writes it by hand.
- **Writes that belong to the hit.** A shield that soaks 10 points and loses
  10 points, or a hit split between two meters, must change a meter and the
  amount together. A `modify` hook is pure (ADR 0020), so it cannot. A
  follow-up event (`ev:emit`) runs after the parent, so it is not atomic and
  cannot lower the parent's amount.
- **Results.** An `after` hook for thorns, lifesteal or a counter needs to know
  what was dealt, absorbed and mitigated. It sees only the final `data`.
- **Finding out why.** ADR 0020 has a trace switch. A builder needs to see the
  amount after each hook to answer "why was it 6 and not 12?".

Facts we checked:

- A `base`, `modify` and `cap` hook is pure: it changes `ev.data` and nothing
  else, because a preview runs them (ADR 0020). A hook may `ev:emit` a
  follow-up, which runs after the parent's `after` stage.
- A `seal` only tightens and a game cannot remove it. ADR 0040's seal keeps an
  amount a whole number of 0 or more and finite.
- `Vitals` clamps a write to the meter's bounds at once, or at the settle
  for a hooked meter in a fight (ADR 0040).
- A hook that raises is restored and counted, and a hook that times out three
  times is disabled (ADR 0020).
- A nested event in `apply` runs at once and counts one level of depth, with a
  limit of 16 (ADR 0020).

Alternatives we weighed:

- **A second rule engine for mitigation** (a table of rules with conditions).
  It would be one more language beside hooks. We did not take it. Hooks stay
  the one way, and a small helper library makes common ones short.
- **Let `modify` hooks write.** A preview would then change the game. We did not
  take it.
- **A method only, with no hooks.** One override per class does not combine
  with another author's rule, skips a worn item's carried hook, cannot be
  previewed, and needs Lua classes from a builder. We keep the pipeline and
  add the method as the door and the class-level override.
- **Make every meter write an event.** A cost (`Vitals.spend`) is not damage,
  and a regen tick would speak and cost. We hook damage and healing, and leave
  costs alone.

## Decision

### One door for damage

- **Damage to a hooked meter goes through `living_damage`, and healing through
  `living_heal`.** A meter is **hooked** by config (`hooked = true`). Life is
  hooked and cannot be changed. Any other meter may be.
- **`Vitals.change(who, id, delta)` refuses a hooked meter** with an error that
  says to use `receive_damage` or `receive_heal`. The event daemon passes a
  token only to the `apply` of the Lode kinds that write a meter
  (`living_damage`, `living_heal` and `living_down`, ADR 0040; a revive is
  a `living_heal`), and the write that `apply` makes carries it. No other code
  has one, and no other kind's `apply`, a `game_` kind included. `Vitals.spend`
  (a cost) is for unhooked meters and refuses a hooked one for the same
  reason. A game that pays a cost in life ("blood magic") calls
  `who:receive_damage` with `source = "cost"`, so hooks see it.
- **Staff are the one exception.** `Vitals.admin_set` writes any meter, logs who
  and why, and is not callable from a game hook. A test tool and `/set` use it.
- **The door is a method on the living: `target:receive_damage(spec)` and
  `target:receive_heal(spec)`.** `spec = { amount, type, source, attacker,
  zone, meter, spare }` with `type` default `hit` and `meter` default the
  life meter. `spare` is the one non-lethal field (ADR 0040).
  The default emits the event and answers it, so game code (a trap, a fall, a
  spell) gets every hook, and the result (`ev.result`). **Every Lode path
  calls the method, never the daemon:** attacks, ticks, regen, the default
  `on_gear_tick` of ADR 0040, the limb share below, a follow-up such as
  thorns. A follow-up of `ev:emit` for these two kinds is run by the daemon
  **through the target's method**, so it is not a side door. So an override
  (next section) sees all damage and all healing.
  `Combat.damage(target, spec)` and `Combat.heal` stay as one-line wrappers.
- **The life share of a limb hit is its own event.** ADR 0041's `through`
  emits a nested `living_damage` on life with `through = true` and the same
  attacker, type and source. A hook sees it and may change or cancel it. The
  defense hooks of ADR 0042 **skip `through` events**, because the limb hit
  already met the defenses. A game that wants them to count sets a config
  value and the hooks stop skipping.
- **Damage to another meter** is `t:receive_damage({ meter = "stun", ... })`.
  The defenses of ADR 0042 apply by type as for life, and a game may turn
  that off for one meter in `vitals` (`defenses = false`).

### The method on the living

`Living` (`lode/std/living.lua`) defines both methods with a **dull default**,
as `can_wear` and `can_join` are defined (`conventions.md`): they hand the
spec to a **door** that Lode installs, and with none installed they answer a
refusal with a code and no
sentence (Lode words it). `std` names no Lode path and knows no number.
The combat daemon
installs itself when it loads, with `Living.set_door(fn)`.

    -- the default, in std
    function Living:receive_damage(spec)
      local door = Living.door
      if not door then return refused(spec, "no_door") end
      return door("damage", self, spec)
    end

A mud owner overrides it for a whole class, as any method (ADR 0003):

    local Base = inherit("lode/std/npc")
    local Golem = setmetatable({}, { __index = Base })

    function Golem:receive_damage(spec)
      if spec.type == "poison" then
        return Combat.refuse(spec, "Golems shrug off poison.")
      end
      spec.amount = math.floor(spec.amount / 2)   -- class rule: half damage
      return Base.receive_damage(self, spec)      -- the hooks still run
    end

- **Use it for a rule of a whole class:** every golem, every player, every
  creature of a species. Use a hook (ADR 0020) for a rule that combines with
  others, belongs to an item or a status, or must show in a preview.
- **The answer is the event** (with `ev.result`), so a caller needs no other
  path. An override that refuses answers `Combat.refuse(spec, why)`: an
  event-shaped table with `cancelled = why` and `result.dealt = 0`. The caller
  speaks `why` as for any cancelled event.
- **An override may not escape the hooks.** The guard above still holds: an
  override cannot write a hooked meter. It can call the parent, call
  `Combat.refuse`, change `spec` first, or act after the parent returns (read
  `ev.result`). It can never deal damage that the hooks do not see. An override
  that never calls the parent can only refuse.
- **It runs for every source,** so a DoT tick, a limb's life share and a
  reflected blow reach it. `spec.dot`, `spec.through` and `spec.reflected`
  tell it which. A rule that should ignore them checks those flags.
- **Overrides compose only by calling the parent.** A subclass of a subclass
  reaches every level in order. Two unrelated authors cannot both override one
  class, and that is what hooks are for.
- **Not in a preview.** `Events.preview` runs hooks and never a method, because
  a method may write. A rule that a player must hear before they commit
  ("this target is immune") is a hook. The method is for what happens.
- **Reload.** `update(path)` replaces the code and keeps the objects, so an
  override can be changed live (`conventions.md`). A per-object override (a
  function set on one instance) works too, is not saved, and is for tests.
- **`receive_heal` is the mirror** and follows the same rules: it takes
  `spec = { amount, source, healer, zone, meter }`, emits `living_heal`, and
  answers the event. A class that cannot be healed, or heals at half rate,
  overrides it the same way.
- **Lint** (`check-game`): a file that defines `receive_damage` or
  `receive_heal` and never names the parent call or `Combat.refuse`. It is a
  scan of the source, so it may miss some, and a runtime refusal (life cannot
  be written) is the real guard.

### The event

`living_damage` data, as hooks see it:

| Field | Meaning |
|---|---|
| `target`, `attacker` | The living hurt, and who hurt it (may be `nil`). |
| `amount` | The number now. Hooks change it. |
| `original` | The number at emit. A hook must not change it. |
| `type`, `source`, `zone`, `meter` | As ADR 0040 to 0042. |
| `dot`, `through`, `redirected`, `reflected`, `aimed`, `spare` | Flags set by the emitter. |
| `nullified` | Set by ADR 0042's immunity and percent hooks. The soak hook skips the event. |
| `writes` | A list of `{ meter, delta, why }` for `apply` (see below). |

Stages, with what a hook may do (ADR 0020 rules hold):

| Stage | What | May |
|---|---|---|
| `base` | Nothing in Lode (ADR 0040) | cancel (Lode only) |
| `modify` | The world and the game: mitigation, conversion, redirect, immunity | change `data`, `say`, `cancel`, `write`, `emit` |
| `cap` | Limits | change `data` |
| `seal` | Validity: a whole finite `amount` of 0 or more, at most `combat.max_damage`; every `writes` entry on a declared meter | tighten only |
| `apply` | The one write: the `writes`, then life | the emitter only |
| `after` | Observe and react | read `ev.result`, call other systems, `emit` |

- **Any `modify` or `cap` hook may be global or carried** (ADR 0028), for the
  role `target` or `attacker`. A hook on a worn item acts only for its wearer.
- **Every Lode default is a tunable hook** (ADR 0042), except the seal. An
  author can replace or remove any of them by name, or write a model with none.
  The seal stays, because it keeps what is saved valid. It says nothing about
  how much damage is right.
- **`ev:write(meter, delta, why)`** adds a write to `data.writes`. It is
  pure: it records, and `apply` makes it. The write is atomic with the hit,
  and is made before life. `delta` is floored to a whole number. `apply`
  sends each write through `Vitals`, which clamps it (at the settle in a
  fight). At most 8 writes are kept, and a write
  to an undeclared meter is dropped and counted. A write to the hooked life
  meter is not allowed: change `amount` instead.
- **`ev:absorb(meter, cap)`** is the common case. It reads the meter (a read is
  pure) **less the writes already recorded for it**, so two shields never
  spend the same points. It takes the smaller of `amount`, that value and
  `cap`, floored to a whole number, lowers `amount` by it, and records a write
  of the same number off the meter. A shield is one line. It adds a reason
  and answers the number absorbed.
- **`data.writes` and the trace are copied deeply** before each hook, for a
  preview and for the restore after a raise. ADR 0020 copies one level, and
  these two fields are tables inside it, so the daemon copies them itself.
- **`ev.result`** is filled by `apply` for `after` hooks and for the caller:
  `{ dealt, absorbed, mitigated, before, after, overkill, down }`.
  `dealt` is the amount the event takes from its **own** meter (life for a
  hit on life, the limb for a hit on a limb), `mitigated` is
  `original - amount` before writes, `absorbed` is the sum of writes. In a
  fight `dealt` is the raw amount after the hooks, and `before`, `after`,
  `down` and `overkill` are the view and are provisional (ADR 0040, "What an
  event answers in a fight"). Outside a fight they are exact. A thorns or
  lifesteal hook reads `dealt` and emits a follow-up. It is filled only when
  the event ran in full. A call
  made from an `after` hook is queued (ADR 0020) and answers no result.
- **A cancelled event deals nothing,** and the reason is spoken ("You cannot be
  hurt here."). A follow-up of a cancelled event is dropped (ADR 0020).

### Mitigation is what the author says it is

An author writes a mitigation as a hook file (ADR 0020), and may leave the
shipped ones in, take them out, or put their own between them at any order:

    -- game/hooks/living_damage/parry.lua
    hook {
      scope = "carried", as = "target", stage = "modify", order = 58,
      run = function(ev)
        if ev.data.type == "slash" and ev:chance(20) then
          ev:cancel("You parry.")
        end
      end,
    }

    -- game/hooks/living_damage/mana_shield.lua
    hook {
      stage = "modify", order = 68,
      run = function(ev)
        if Status.has(ev.data.target, "mana_shield") then
          ev:absorb("mana", 20)
        end
      end,
    }

    -- game/hooks/living_damage/thorns.lua
    hook {
      scope = "carried", as = "target", stage = "after",
      run = function(ev)
        local d = ev.data
        if ev.result.dealt > 0 and d.attacker and not d.dot
            and not d.through and not d.reflected then
          ev:emit("living_damage", { target = ev.data.attacker, amount = 2,
            type = "thorn", source = "thorns", reflected = true })
        end
      end,
    }

- **Reflection** is a follow-up (`ev:emit`). A follow-up runs after the parent,
  so it sees the result. The depth limit of ADR 0020 (16) stops a ring of
  thorns.
  (`thorn` in the example is a type the game declares, ADR 0042.)
  `reflected = true` is a flag for an author's own rules, and Lode does nothing
  with it, except that its speech is quiet (ADR 0040).
- **Redirect** (a bodyguard, a pet that takes a blow) is a `modify` hook that
  lowers `amount` and emits a follow-up on the other living with
  `redirected = true`. It does not chain: the seal refuses a follow-up with
  `redirected = true` that is itself redirected again, and counts it.
- **Conversion, a split between meters, a rule that a number cannot go under
  1, and a mitigation by a roll against a skill** are hooks in the same way.
  Lode ships none of these. The fantasy kit may ship samples.
- **Order.** Stage, then `order`, then the source's place in `Gear.sources`
  for a carried hook, then the name (ADR 0020, 0028). ADR 0042 fixes the
  shipped orders (60 to 66). An author puts a rule before a default at a lower
  order and after one at a higher order. 20 to 49 is the game's conversion,
  50 is the world, 60 to 66 are the defenses, 68 is for absorbing layers, and
  70 and above see the final number. These are conventions for authors and are
  listed in the guide. They are not enforced.
- **The helper library** `lode/util/mitigate.lua` has the common moves, each
  setting `data` and adding one short reason: `Mitigate.percent(ev, n)`,
  `.flat(ev, n)`, `.cap(ev, n)`, `.negate(ev, why)`, `.convert(ev, type)`,
  `.absorb(ev, meter, cap)`, `.split(ev, meter, pct)`. A hook that uses them
  is short and never forgets the reason. The library holds no genre word.
- **Every change needs a reason,** as ADR 0020 says. A hook that lowers `amount`
  with no `say` is warned by `check-game`. In combat each reason is its own
  short event of 5 words or fewer, at most two for an event (ADR 0040), so an
  author's reason is short.
- **Quiet events.** A `living_damage` or `living_heal` is `quiet` when it is
  a `through` share, an extra entry of one attack (ADR 0042), a reflected
  follow-up whose target is not a player, or has `data.dot` or
  `source = "regen"` and its target is not in a fight. A reflected hit on a
  player is spoken, in the short form of its source ("Thorns hurt you.").
  Quiet means its own
  line is not spoken. Its parent's sentence covers a `through` share. A band
  change of life is still told (ADR 0040).

### Seeing why

- **`data.original` and the trace.** The daemon records, for each hook that
  changed `amount` or a write, `{ hook, before, after }`. It keeps the list for
  the event only, at most 32 entries. It is free: the daemon already copies
  `data` before each hook (ADR 0020).
- **A builder command `damage trace on|off`** writes the list to the builder's
  own output for each hit that they cause or take, in hook order. "Why was it 6
  and not 12?" is answered with the hook names and the numbers.
  `damage hooks` lists the hooks of `living_damage` in order, with where each
  was declared, whether it is carried, and the defaults that a game replaced
  or removed (ADR 0020's builder command covers every kind).
- **A player** hears the reasons in the report, and with `combat_numbers` on
  the amount. The numbers of a trace are for builders and staff only, and are
  never sent to a player.

### Other effects of a hit

An effect of a hit (a status, a knockback, a drain, a proc, an interrupt) is
an `after` hook on `living_damage` (or on `living_attack` for a hit that does
no damage). It reads `ev.result`, and calls the other system: `Status.apply`,
`Action.interrupt`, `receive_heal`, `Rep.act`. This is ADR 0020's rule, and the
shipped interrupt and armour wear of ADR 0040 are the same kind of hook. An
effect that must change the amount is a `modify` hook instead, because an
`after` hook cannot change the result.

### What is not a door

- **A cost is not damage.** `Vitals.spend` for an unhooked meter stays a plain
  write, and speaks nothing.
- **Regen is a heal** (ADR 0040) and is `quiet`.
- **A refusal is not a hook.** The seal and the bounds of `Vitals` cannot be
  replaced.

## Consequences

- **No driver change.** The work is `Living:receive_damage` and
  `receive_heal` in `std`, `Combat.emit`, `Combat.refuse`, `Combat.damage` and
  `Combat.heal` (wrappers), the
  `hooked` flag and the token in `Vitals`, `ev:write`, `ev:absorb`,
  `ev.result`, `data.original`, the trace, `Living.set_door`,
  `lode/util/mitigate.lua`, the `damage trace` and `damage hooks` commands,
  a seal entry for `writes`, the `through` event, a lint, a guide in
  `doc/lib/` and a help topic for builders.
- **Amends:** ADR 0040 (one door: `Vitals.change` refuses hooked meters, and
  `receive_damage` is the public door), ADR 0041 (`through` is a nested event
  and the limb and life writes are two events), ADR 0042 (the defense hooks
  skip `through`, and `meter` may opt out), ADR 0043 (a tick already emits
  `living_damage`, and it now calls `receive_damage`), ADR 0020 (the hook API
  gains `ev:write`, `ev:absorb` and `ev.result`, and `data.original`), ADR
  0028 (the default `on_gear_tick` calls `receive_damage` and
  `receive_heal`), and
  ADR 0027 (a metric name, the build order, the order conventions). Each gets
  a line that points here.
- **Build order.** With ADR 0040, which it completes. It needs nothing else.
- **Metrics:** one name, `damage{event}` (ADR 0027), with 8 values: `write`,
  `absorbed`, `through`, `cancelled`, `redirected`, `direct_refused`,
  `hook_changed` and `capped`. No hook, type or meter is a label. ADR 0027
  keeps the running count of names.
- **Lint** (`check-game`): a hook that lowers `amount` with no reason; an
  `ev:write` to a meter that is not declared; a `hooked` meter that a game file
  writes with `Vitals.change` (a scan, so it may miss some); a hook at a
  reserved order that is not a default and has no `relies_on`; a `redirect`
  hook that emits without `redirected`; a trace of a hook that raises.
- **Tests:** a lexlegis law with a model of randomly generated lives, hits,
  ticks, heals and hooks:
  - **Every change of a hooked meter has an event.** The sum of an event
    log's `dealt` and heals equals the net change of the meter before the
    clamp, and the meter is that net clamped at each commit. A
    direct `Vitals.change` on life raises.
  - With all shipped hooks removed, every result is still a whole number from
    0 to the seal's limit, and every meter is within its bounds after each
    commit.
  - `absorb` never takes more than the meter holds, `amount` or `cap`, two
    absorbs on one meter never take more than it holds, and `amount` plus the
    absorbed equals the amount before it (whole numbers).
  - A preview equals the applied result for `amount` and `writes`, with no
    roll, and writes nothing. It ignores the round's sums, so it is equal
    when no other write lies between the preview and the apply.
  - A hook that calls `Events.run` at `modify` raises and the event is
    restored. Other writes at `modify` are a lint warning (ADR 0020).
  - A follow-up sees `ev.result`. A cancelled event has none and no follow-up.
  - A redirect does not chain and a reflect stops at the depth limit.
  - `through` is not mitigated twice with the shipped hooks, and is when the
    config says so.
  - Replacing a shipped hook by name changes the number, and removing it
    removes its effect.
  - **An override of `receive_damage` sees every source** (an attack, a tick,
    `through`, a reflect, a trap) and every heal reaches `receive_heal`. An
    override that never calls the parent deals no damage and changes no
    meter. One that calls the parent gets the same event and `ev.result` as
    a class with no override. A subclass reaches each parent in order.
  - A game with no combat daemon gets the refusal, and `std` is unchanged.
  - The trace sums: `original` minus the recorded steps equals the amount
    before writes.
  - A hook that times out three times is disabled (the driver-level test of
    ADR 0020).
  Mutation tests run through `scripts/capped` in a capped container.
- **Accessibility:** every change has a reason of a few words, one line for an
  event, a reflected hit on a player is spoken ("Thorns hurt you.") and one
  between others is quiet, the trace never reaches a player, and the numbers
  stay behind `combat_numbers`.
- **Cost:** the `data` copy before each hook already exists. The trace adds a
  small list. `ev:absorb` reads one meter. The 64 hook limit for a kind
  (ADR 0020) bounds the chain, and the strike rule bounds a slow hook.

## Not decided here

- **Hooks for a room or an area** ("fire is doubled here"). Today a global hook
  reads the target's location. A `hooks` list on a room is a later change that
  uses ADR 0028's carried hooks.
- **An author's own rider kinds,** beyond meter writes. An `after` hook or a
  follow-up covers them, and atomic ones wait for a need.
- **Hooking `Vitals.spend`** (a cost) so a game can see it. A cost is not
  damage today.
- **Undo.** A hit is not reversible. A "reverse the last hit" rule is a heal.
- **The cap of 32 steps and 8 writes.** They are guesses to measure.
- **A player-facing "why".** Today a player hears the reasons. A command that
  explains the last hit in full is an accessibility idea to test with readers.
