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

The game's `pace_cap()` still cuts a pace when the fight looks at its paces
(R60). A game that raises the cap above 20 must define `pace` again with a
larger `max`.

The pace message says "1 second" for a pace of one, and "N seconds" for any
other (a screen reader reads the grammar aloud).

A change takes effect with the next round (R62). The fight looks at the paces
again at the end of each round, so a change made during a round is told to
everyone, with no name, when that round ends, and the round after it has the
new length.

## Joining

`add(f)` answers `true`, or `false` and a reason: `"not a fighter"`,
`"already here"`, `"busy"` (in another fight) or `"ended"`. The last one is
for an `on_join` that raised: that ends a running fight, so `f` is not in it.

## A fighter whose player is gone

`present(f)` says whether the player is there. The default answers `false`
only when `f.linkdead == true`. Nothing sets that field yet (see "Not built").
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

A game may override the hooks to say more. A destroyed fighter is not "gone":
it leaves at once, as in R82.

## Metrics

Sent with `metric_count`, `metric_gauge` and `metric_observe` inside `pcall`.
They show on `/metrics` as `wheal_lib_<name>` (`driver/operations.md`). Labels
come from fixed sets, never a player or fight name.

| Metric | Label | Why watch it |
|---|---|---|
| `encounter_hook_errors` | the hook | A game hook raised. `pcall` hides it from the apply error count, and it ends the fight. |
| `encounter_started` | none | Fights begun. |
| `encounter_ended` | `error`, `empty`, `other` | Started minus ended that keeps growing means fights never finish. A game's own reasons count as `other`. |
| `encounter_rounds` | none | Histogram of rounds per fight. The top bucket filling means stuck fights. |
| `encounter_presence` | `absent`, `back`, `dropped`, `destroyed` | How often fighters go quiet, return, time out, or are destructed. `destroyed` has no hook and no log. |
| `encounter_join_refused` | none | A fighter added to a second fight (R55). A rising rate is a game bug. |
| `encounter_fighters` | none | Entries in the books, dead ones included. Dead entries go only when the next fighter joins, so a value that never falls back is a leak. |

## Not built

- **Link dead state.** Today `Master:disconnect` destroys the player, so a
  player who drops leaves the fight at the next round (R82). Nothing sets
  `linkdead`. A login that keeps the object, binds a new connection to it on
  reconnect and sets and clears the field belongs to the accounts work.
- **A command** to read or set the pace in a fight. The PRD leaves names open.
- **The report words** (U8). The three lines above are plain `tell` calls.

The tests are `EncounterLaw` (`driver/laws.md`) and `encounter_test.go`.
