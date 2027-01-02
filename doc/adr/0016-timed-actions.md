# ADR 0016: Timed actions

Status: proposed. Nothing is built. Owner: Andy.

Revised after the design review of ADRs 0015 to 0026.

## Context

Spells, skills and crafts take time. An action has a duration counted in
ticks, and the actor is busy until it lands or something stops it. Words such
as spell, Fireball, stun and mana in this ADR are example words only. Lode
names none of them. The model we studied
(retroai, an LPC lib) does this with one mechanism for spells, skills and
powers: the caster holds `action_duration`, `next_action` and a target, a
heartbeat counts the duration down, and a few checks interrupt it. We want
the same shared mechanism in Lode, in `std`, so other games on Lode can use
it for spells, skills, crafting and anything else that takes time.

Facts from the code:

- The driver calls the master's `heartbeat(self)` apply every heartbeat. The
  interval is a Go constant, 2 seconds (`heartbeat` in
  `driver/cmd/wheal/main.go`, and "2s today" in `doc/contracts/applies.md`).
  It is not a setting yet.
  `/healthz` treats 3 missed heartbeats as a stuck loop.
- The encounter clock (`lode/std/encounter.lua`, PRD unit U3) already owns
  time during a fight. A round is its tick.
- `call_out` takes an object and a method name, not a function
  (`doc/contracts/efuns.md`). A timed effect cannot hold a closure.
- `doc/lib/conventions.md`: `std` owns relationships and events. The game
  owns quantities and rules. A casting time is time, not a game quantity.

## Decision

- **A timed action is a `std` concept.** A living has at most one. It records
  a kind (an opaque word, for example `spell` or `craft`), a name, a target,
  the ticks left, the ticks in all, and one opaque `data` value that std never
  reads. It lives on the living and is never saved. A logout interrupts it.
- **One owner of the clock.** A timed action is **not** subject to the pulse
  caps or the three-strike rule of ADR 0017. It has its own tick, and one
  clock owns it at a time:
  - Outside a fight, the std tick daemon ticks it from the master's
    `heartbeat` apply, once per heartbeat. `std` must work with no pulse
    daemon present.
  - In a fight (the registry from R55 says so), the encounter's resolve
    `call_out` ticks it once per round. The heartbeat does not tick it then.
    It ticks a busy fighter's action at that fighter's turn, in the clock's
    order, and an action that completes runs its effect there, before the
    settle (ADR 0040).
  - **A tick that crosses the switch.** When a fighter joins a fight, or the
    fight ends, the action keeps its ticks left. The next tick is given by the
    new owner. No tick is skipped and none is doubled, because the action
    records which owner ticked it last. A tick is worth one heartbeat (2
    seconds today) outside a fight and one round inside. The pace floor (PRD
    R60) changes how long a round takes, never how many ticks an action needs.
- **Counting.** Starting an action of N ticks uses that round's action.
  Its effect happens at the end of the Nth tick after the start. In between,
  the fighter is busy. An action of 0 ticks happens at once, as an ordinary
  action.
- **Starting.** The caller passes a spec: the kind, the name, the target, the
  ticks, the `data` value, the completion object and method, and optionally
  `when = "world"` (the field of ADR 0045). The timed action itself spends
  nothing. A caller may pay a cost before it starts the action (ADR 0045
  pays at the start), and then a refund, if any, is the caller's choice.
- **Interrupts.** Std raises these by itself, each with a built-in reason:
  the living moves to another place (`move`), starts another timed action
  (`action`), runs a command that declares `busy = true` (`command`), is
  destroyed (`destroyed`), **goes linkdead** (`linkdead`), or joins a fight
  while its action says `when = "world"` (`fight`). An action without that
  field keeps its ticks across the switch (above). Any other code can raise
  one: `interrupt(living, reason, source)`, where `reason` is an opaque word
  such as `stun` or `hit`. Two hooks give the game control:
  - `interrupts(living, reason, source)` says whether this interrupt
    works. The default is yes. A game can add a concentration roll here.
  - `on_interrupt(living, reason, source)` runs when it works.

  When an interrupt works, std first calls the action's own callback: if the
  completion object has `on_interrupt`, std calls
  `obj:on_interrupt(data, reason)`. The skills daemon of ADR 0045 passes its
  `ctx` as `data` and forwards the call to the skill's
  `on_interrupt(ctx, reason)`. Then std calls the living's `on_interrupt`.
- **What counts as "an ordinary action".** The default is dull. Only movement,
  starting another timed action and a command that declares `busy = true`
  interrupt. `look`, `say`, `score`, `help` and `report` never do. A hook,
  `interrupts_on_command(living, cmd)`, lets a game change that for one
  command. In a fight, choosing `attack` or `flee` interrupts (ADR 0040),
  and so does a choice that starts another timed action. Any other choice
  leaves the action running.
- **Linkdead.** A linkdead character stays alive for `linkdead_seconds` and
  stays in the fight as `f.linkdead` (`doc/lib/encounter.md`). Its timed
  action is interrupted at once, with reason `linkdead`. In a fight this is
  tied to `Enc:present` and `on_absent`: the same moment the fighter stops
  being present. A character that returns does not get the action back.
- **Hooks with dull defaults.** `can_start`, `on_start`, `on_tick`, `on_done`,
  `interrupts`, `on_interrupt`, `interrupts_on_command`. Each is a method on
  the living, called through `lode/util/hooks.lua`: `can_start`, `on_done`,
  `interrupts` and `interrupts_on_command` with `ask` (true allows, false and
  a sentence refuses), and `on_start`, `on_tick` and `on_interrupt` with
  `notify`. A missing method allows, as `hooks.lua` does. They are not event
  kinds of ADR 0020. Costs, success chances and effects are the game's, in
  the completion call.
- **Speech is short and silent between.** The default `on_start` and the end
  (done or interrupted, with the reason) each say one short sentence. The
  default `on_tick` is **silent**, so nothing speaks a count each tick (PRD
  R69, `doc/lib/conventions.md`). A command, for example `/left`, answers
  "how far along" in one sentence on request. A game may turn on a per-tick
  line. It is off by default.
- **Completion is a call, not a closure.** The action names an object and a
  method, like `call_out`. When the ticks run out, std checks that the actor
  and the target are still live, then calls `obj:method(actor, target, data)`.
  A spell or skill is a shared program and holds no per-cast state.
- **Completion re-checks its inputs.** A craft, a salvage or a rite (ADRs
  0019, 0024 and 0025) may have lost an input during the wait. `on_done` can
  cancel at no cost: nothing is spent or changed, and the actor is told in
  one sentence. The game's method must check, and std calls `on_done` first.
- **Effects with a duration are statuses** (ADR 0028). A buff that wears off
  is data with an end time on the living, not a closure in an event daemon and
  not an object of its own. A timed action may apply one on completion.
- **Spells and skills as objects are ADR 0045.** This ADR is only the timed
  action under them.

## Consequences

- One trait on `Living`, one tick daemon, two small calls in the encounter
  (tick each round, and an `interrupt` when a fighter chooses `attack` or
  `flee`).
- The encounter already treats a chosen action as the fighter's one action.
  A busy fighter's default action becomes "continue". R22, R23 and R68 in the
  PRD must say so.
- **PRD R77 must change.** It says the fighter is told at each tick
  ("Fireball: 2 of 4."). This ADR says start and end only, and progress on a
  query, because of R69. Amend R77 in the PRD (not done here). R73 to R79 need
  a read for the "not subject to pulse caps" and linkdead rules.
- Needs a lexlegis law with a model of one living over start, tick,
  interrupt (each built-in kind and a raised one), a refused interrupt, a
  restart, a fight joined and left mid-action (no tick lost or doubled), the
  linkdead case, the destruction of the actor and of the target, a completion
  that cancels for a lost input, and a world with no pulse daemon. Checked
  with mutation tests through `scripts/capped`.
- Metrics: one name, `timed_action{event}`. The `event` values are `start`,
  `done`, `interrupted`, `refused`, `cancelled` and `dropped`. No action name
  or kind is a label (ADR 0027).
- Accessibility: start and end are one short sentence each. Ticks are
  silent. Each line fits the round report budget (PRD R65).

## Not decided here

- **The heartbeat interval.** The 2 seconds has no recorded reason. It was
  set in the commit that added the heartbeat (`b246d0e`), and no doc or ADR
  explains it. It probably follows the classic LPC `heart_beat` of about 2
  seconds, but that is a guess. Things that depend on it:
  - `/healthz` says the loop is stuck after 3 missed heartbeats (6 seconds).
  - A 4 tick action outside a fight takes 8 seconds at 2 seconds and 4 at 1.
  - The PRD fast round (about 2 seconds) is one heartbeat and the slow round
    (about 6 seconds) is three. That is a coincidence of two guesses, not a
    design. The round lengths are PRD assumptions.

  A shorter interval means more master `heartbeat` calls and tick work, and a
  faster pace that is harder for a screen-reader player to follow. Our
  lean is to keep 2 seconds as the default and make it a setting
  (`-heartbeat`). That is a small driver change, and the `/healthz`
  threshold must follow it. A game that wants 1 second can then choose it.
  Nothing has been measured.
- **Whether damage interrupts by default.** No. ADR 0040 ships the
  interrupt as a fantasy kit hook, and the game's `interrupts` decides.
- **Ticks of a timed action in a fight.** A timed action counts the same
  ticks as a counted status: a heartbeat outside a fight and a round inside
  it (ADR 0043 reuses this rule, and changes nothing here).
- **Queued actions**, so a second cast waits instead of interrupting.
- **Resources:** mana, cooldowns and components. They are game rules.
- **The tick daemon's cost** with many actors. Measure first.
