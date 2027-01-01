# The encounter clock: saved pace and gone fighters

`lode/std/encounter.lua` is the clock of one fight (PRD
`prd/tactical-combat.md`, U3). This page holds the parts a game or a later
command needs to know: the player's pace setting and what happens to a fighter
whose player is gone. `daemons/encounters.lua` keeps the books of who is in
which fight.

## The pace setting

A player's pace is the shortest round they want (R28). It is a player
preference, so `lode/util/prefs.lua` saves it with the character
(`prefs.md`).

| Part | Value |
|---|---|
| Name | `pace` |
| Type | whole seconds, `int` |
| Range | 0 to 20. 20 is the PRD cap (R28). |
| Default | 0: no pace |
| Where it is defined | `Master:create` in `lode/master.lua` |

The default `pace(f)` hook of an encounter answers the saved pace of a player,
and `nil` for 0 and for any fighter that is not a player (R60). A game may
override `pace(f)`. It replaces the default, so its answer wins, and `nil`
means no pace. To keep the saved pace when the game has no answer, the hook
calls the default: `Enc.pace(self, f)`.

`Enc.set_pace(f, secs)` sets it. It answers `true` and a message, or `false`
and why. It refuses a fighter that is not a player, and anything that is not a
whole number from 0 to 20 (also a string such as `"8"`). `/pref pace 8` does the
same today, as for any preference. There is no command of its own yet: the PRD
leaves the command names open.

The game's `pace_cap()` (default 20) cuts a pace when the fight looks at its
paces (R60). The limit of the setting does not follow it (R84): the limit is
checked when a player sets a pace, with no fight in sight, and the setting
goes with the character from fight to fight. A game that wants a pace above 20
changes both, in its own code (R100):

```lua
Prefs.define("pace", { type = "int", min = 0, max = 60, default = 0,
  help = "The shortest round you want, in seconds." })
function Fight:pace_cap() return 60 end
```

A long pace is spoken badly and lets one player stall the others, so the
shipped number stays 20. The default message for a pace that is not a number
still says "from 0 to 20".

The pace message says "1 second" for a pace of one, and "N seconds" for any
other (a screen reader reads the grammar aloud).

A change takes effect with the next round (R62). The fight looks at the paces
again at the end of each round, so a change made during a round is told to
everyone, with no name, when that round ends, and the round after it has the
new length.

## The clock's numbers

`calm_rounds()` is the number of rounds without melee before a fast fight
slows. An answer under 1 counts as 1 (R97): the fight slows after the first
round with no melee, and a round with melee keeps it fast. Nobody hears the
fight quicken and slow again in every round. For a fight that never slows, set
the mode `"fast"` or answer with something that is not a number.

## Ending a fight

`finish(reason)` on a running fight tells everyone (`on_end`), counts the end
and frees the fighters. On a fight that is not running, one that was filled and
never started or one that ended, it only frees the fighters and says nothing
(R98). A join rule that fails in such a fight does the same, and `add` answers
`"ended"`.

A round that breaks outside the rules, for example on the apply time limit,
ends the fight with the reason `"error"` (R99): the fighters are freed, they
hear "The fight is over.", and the log has one line. A `call_out` of 0 seconds
stands behind each round for this (`broke`), and the round removes it when it
comes back. The clock does not try the next round, because a round that ran out
of time would do so again.

## Joining

`add(f)` answers `true`, or `false` and a reason: `"not a fighter"`,
`"already here"`, `"busy"` (in another fight) or `"ended"`. The last one is
for an `on_join` that raised: that ends a running fight, so `f` is not in it.

## A fighter whose player is gone

`present(f)` says whether the player is there. The default answers `false`
only when `f.linkdead == true`. The master sets it (see "When a player drops").
A game may override the hook.

At the turn of a gone fighter in each round:

1. It takes the default action. A choice it made before is not used.
2. It counts as a missed round. The first one is told to the others with
   `on_absent(f)`.
3. When the missed rounds reach `absent_rounds()` (default 3), the fighter is
   removed and the others are told with `on_dropped(f)`. A hook that answers
   something other than a number means the fighter never drops out.
4. A fighter that is `present` again before that is told to the others with
   `on_back(f)`, its count starts over, and it chooses and counts for the pace
   again.

While a fighter is gone its pace does not count toward the pace floor (R60).
A fighter that joins while gone acts from the next round like any newcomer,
holding position.

The three lines, in this order of events, are short, name nobody and say
nothing about time left (accessibility rule R65: no timers, no countdown):

- "A fighter has gone quiet."
- "A fighter is back."
- "A fighter has left the fight."

Each line is sent at once, as a message of its own, outside the round report
(R88, "The round report" below). A player's line is wrapped to their window, as
a report is (R71): a narrow client gets two short lines, never a cut one. A
game may override the hooks to say more. A destroyed fighter is not "gone": it
leaves at once, as in R82.

## Metrics

Sent with `metric_count`, `metric_gauge` and `metric_observe` inside `pcall`.
They show on `/metrics` as `wheal_lib_<name>` (`driver/operations.md`). Labels
come from fixed sets, never a player or fight name.

| Metric | Label | Why watch it |
|---|---|---|
| `encounter_hook_errors` | the hook, or `round` | A game hook raised. `pcall` hides it from the apply error count, and it ends the fight. `round` is a whole round that broke (R99), which also counts `encounter_ended` with `error`. |
| `encounter_started` | none | Fights begun. |
| `encounter_ended` | `error`, `empty`, `other` | Started minus ended that keeps growing means fights never finish. A game's own reasons count as `other`. |
| `encounter_rounds` | none | Histogram of rounds per fight. The top bucket filling means stuck fights. |
| `encounter_presence` | `absent`, `back`, `dropped`, `destroyed` | How often fighters go quiet, return, time out, or are destructed. `destroyed` has no hook and no log. |
| `encounter_join_refused` | none | A fighter added to a second fight (R55). A rising rate is a game bug. |
| `encounter_fighters` | none | Entries in the books, dead ones included. Dead entries go only when the next fighter joins, so a value that never falls back is a leak. |

## The /pace command

`/pace` (`lode/cmds/players/pace.lua`, R101) is a short way into the `pace`
setting, as `/brief` is for `brief`. It has no alias: a plain `pace` would be
chat. The words:

| Typed | Said |
|---|---|
| `/pace` | "Your pace is 8 seconds." or "You have no pace." In a fight, also "In this fight, rounds last at least 8 seconds." or "In this fight, rounds have no minimum length." |
| `/pace 8` | "Pace set to 8 seconds." In a fight, also "It takes effect from the next round." |
| `/pace off`, `/pace none`, `/pace 0` | "Pace cleared." (and the same fight line) |
| anything else, or a number out of range | "Use /pace, /pace <seconds from 0 to 20> or /pace off." Nothing is stored. |

The setting goes through `Enc.set_pace`, so the player-only and range checks
are the same as for `/pref pace`. The fight's own minimum is a number that
everyone is told (R31), so reading it names nobody. The fight still tells all
of its fighters when the minimum changes, at the end of the round.

## When a player drops

`Master:disconnect` keeps the character, and does not destruct it, when all of
these are true (R102):

- `linkdead_seconds` (accounts setting) is above 0;
- the character's saved record has arrived (`placed`);
- it is in a fight (`of(p)` in `lode/daemons/encounters`);
- no other connection plays the same name (that is a take-over, and the old
  object is destructed as before).

Outside a fight nothing is held, so nobody leaves a ghost in a room. `/quit`
is a drop like any other, so leaving does not end a fight.

A kept character is saved, gets `linkdead = true` and `linkdead_since`, and
moves from `master.players` to `master.linkdead[name]`. Its session and
multiplay slot are freed, so the same name can log in. `Player:tell` and
`Player:show` do nothing for it. `present(f)` now answers `false`, and the
rounds hold it as in the section above.

On the next login of that name, `Master:enter` finds the object, gives it the
new connection (`id` and `role`), clears the two fields, says "Welcome back.
Your connection was lost." and shows the room. It is not cloned again and
nobody hears "joined". The fight sees it as `present` from the next round
(`on_back`).

The heartbeat lets a kept character go (saved, then destructed, with "* name
left") when the fight no longer holds it, for example after `on_dropped`, or
when `linkdead_seconds` have passed. Nothing is timed per player, so there is
no timer to cancel. A second login of a name never makes a second object: a
kept name is found first, and a live one is taken over.

Not fixed: a take-over in a fight still makes a new object that is not in the
fight, and destructs the old one (it leaves at once, R82).

Metrics: `linkdead` with the label `kept`, `resumed`, `reaped_fight` or
`reaped_time`. A `kept` count that runs well above the others means players
drop and never return before the fight ends.

## The round report

At the end of each round, after every fighter has acted and before
`on_round`, the clock calls `report(n)`. The default sends each fighter in the
fight one report, built by `lode/util/report.lua` from the events the game
gave with `self:event{...}` during the round (`report.md` has the fields, the
word budget, the order and the cuts). A round with no events sends "Round N.
No actions." (R63). The events are cleared when the fight starts and after each
report. A game may override `report(n)` to send its own, or to send nothing.

- The report uses the length of the round that just ended, which `arm` keeps in
  `self.secs`. A fight that quickens at the end of that round still reports
  with the old length. Reading it does not call the `length` hook again.
- A report is one `tell` for each fighter, so chat and other text arrive
  before it or after it, never inside it (R63).
- A bad event raises from `self:event` in the game's `act`. That is a rule that
  broke, so the fight ends with "error" as for any hook (R99). A `report` hook
  that raises does the same and counts `encounter_hook_errors` with `report`.
- The presence lines, and the others the clock tells (`on_end`, `on_speed`,
  `on_pace`), are not part of the report. Each is sent at once as its own
  message, and the word budget never cuts them (R88). A game in which many
  fighters drop out in one round sends one line for each. Every such line, and
  the refusal "You are already in a fight.", is wrapped to a player's window
  (R71) and sent whole to a fighter that is not a player.
- Not kept yet: the last reports for `last` (R67).

## Not built

- **R67: a last command.** `last` repeats the newest report, or up to 10. The
  reports are not kept, and the command names are open (question 18).
- **R68: a one-line answer to a choice,** changeable until the round ends.
  `Enc:choose` answers `true` or `false` and says nothing to the player.
- **R69: ask how long is left in the round.** No command says it.
- **A player command for `Enc:choose`** (R22). A game must call it from its
  own command.
- **Reach and `in_melee`.** `in_melee(f)` is a stub that answers `false`, and
  reach (R56) does not exist, so no fight quickens unless the game overrides
  the hook.
- **The `report`, `last` and `row` commands** and "Say report." in the tail of
  a cut report (`report.md`, "Not built").
- **The reader test kit** (S61, R72): a scripted fight an author can run, to
  prove that a game's own fight text keeps R11, R12 and the word budget.
  Only `Report.check` exists today (`report.md`, "Not built").
- **The cue at the start of a round** (question 19). "Round N." already opens
  each report, so a separate cue would only be a player setting.

The tests are `EncounterLaw` and `ReportLaw` (`driver/laws.md`),
`encounter_test.go`, `report_test.go` (the report and its hook in the clock)
and `linkdead_test.go` (which holds `TestPaceCommand`, for `/pace`).
