# ADR 0016: Timed actions

Status: proposed. Nothing is built. Owner: Andy.

## Context

Spells and skills take time. A spell has a casting time counted in ticks, and
the caster is busy until it lands or something stops it. The model we studied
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
  a kind (an opaque word such as `spell` or `skill`), a name, a target, the
  ticks left, the ticks in all, and one opaque `data` value that std never
  reads. It lives on the living and is never saved. A logout interrupts it.
- **A tick is one round in a fight and one driver heartbeat outside.**
  Whoever owns the clock calls the tick. If a fighter is in an encounter
  (the registry from R55 says so), the encounter ticks the action once each
  round. Otherwise a small std daemon ticks it from the master's `heartbeat`
  apply. A fighter who joins a fight mid-cast keeps the ticks left. They are
  counted in rounds from then, and in heartbeats again when the fight ends.
- **Counting.** Starting an action of N ticks uses that round's action.
  Its effect happens at the end of the Nth round after the start. In the
  rounds between, the fighter is busy. An action of 0 ticks happens at once,
  as an ordinary action. The pace floor (PRD R60) changes how long a tick
  takes, never how many ticks an action needs.
- **Interrupts are flexible.** Std raises these by itself: the living moves
  to another place, the living starts another timed action, or chooses an
  ordinary action instead, or disconnects or is destroyed. Any other code can
  raise one too: `interrupt(living, reason, source)`, where `reason` is an
  opaque word such as `stun` or `hit`. Combat rules use this for their own
  interrupts. Two hooks give the game control:
  - `interrupts(living, reason, source)` says whether this interrupt
    works. The default is yes. A game can add a concentration roll here.
  - `on_interrupt(living, reason, source)` runs when it works.
- **Hooks with dull defaults.** `can_start`, `on_start`, `on_tick` (says
  "Fireball: 2 of 4." through `Text.pair`), `on_done`, `interrupts`,
  `on_interrupt`. Costs, success chances and effects are the game's, in the
  completion call.
- **Completion is a call, not a closure.** The action names an object and a
  method, like `call_out`. When the ticks run out, std checks that the caster
  and the target are still live, then calls `obj:method(caster, target, data)`.
  A spell or skill is a shared program, the way retroai does it, and holds no
  per-cast state.
- **Effects with a duration are objects.** A buff that wears off is a small
  object that `call_out`s itself, not a closure in an event daemon.
- **Spells and skills as objects is the next decision.** This ADR is only the
  timed action under them. The declarative `spell { }` form is a separate
  ADR.

## Consequences

- One trait on `Living`, one tick daemon, two small calls in the encounter
  (tick each round, and an `interrupt` when a fighter chooses something else).
- The encounter already treats a chosen action as the fighter's one action.
  A busy fighter's default action becomes "continue". R22, R23 and R68 in the
  PRD must say so (see PRD R73 to R79).
- Needs a lexlegis law with a model of one living over start, tick,
  interrupt (each built-in kind and a raised one), a refused interrupt, a
  restart, a fight joined and left mid-cast, destruction of the caster and of
  the target, checked with mutation tests.
- Accessibility: every start, tick and end is one short sentence, and each
  fits the round report budget (PRD R65).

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
- **Whether damage interrupts by default.** Left to the game's rules.
- **Queued actions**, so a second cast waits instead of interrupting.
- **Resources:** mana, cooldowns and components. They are game rules.
- **The tick daemon's cost** with many casters, and whether it should run
  from `call_out` instead of the master's heartbeat. Measure first.
