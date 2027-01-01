# Encounters: pace and gone fighters

An encounter has one clock. Every fighter acts once at the end of each round.
A player may ask for a longer round, called a pace. Lode keeps it for you.

## A player's pace

The pace is a setting named `pace`: whole seconds from 0 to 20, and 0 means no
pace. `/pref pace 8` or `/pace 8` sets it (`help pace`). The fight takes the
longest pace anyone in it set. A change shows in the next round, and everyone
is told the new shortest round, with no name.

Your game may answer for a fighter itself:

```lua
local Enc = inherit("lode/std/encounter")
local Fight = setmetatable({}, { __index = Enc })
function Fight:pace(f) return f.game.slow and 10 or Enc.pace(self, f) end
```

Your `pace` replaces the one in Lode. To keep the saved pace when you have no
answer, call `Enc.pace(self, f)` as above. An answer of `nil` means no pace.

To allow a pace above 20, define the setting again with a larger `max` and
answer the same number from `pace_cap()`. The cap alone only cuts a pace.

## The clock

`calm_rounds()` under 1 counts as 1. For a fight that never slows, use the mode
`"fast"`. `finish()` on a fight that was never started lets its fighters go and
says nothing. A round that breaks ends the fight, and the fighters hear that
it is over.

## Round reports

At the end of each round every fighter gets one report. You do not write it.
Call `self:event` from `act` for each thing that happened:

```lua
function Fight:act(f, action)
  self:event{ fmt = "%s hits you.", args = { f:name() },
              about = victim, prio = 8 }
end
```

`fmt` is one short sentence you wrote. Put player text in `args`, never in
`fmt`: the kit escapes it. `about` is the fighter (or list of fighters) it
happened to. They hear it first, and it is cut last. `prio` (1 to 9, default 5)
and `group`, `row` and `near` set the order of the rest. Nothing happened? The
report says "Round 5. No actions."

The kit keeps the report within a word budget: about 3 words for each second of
the round, never under 12. It cuts the lowest events and says how many. A
player's `report_length` setting scales the rate, never the 12. The numbers are
in `game/config/report.lua`. An event with no words, a newline, a timer or
countdown ("5 seconds left"), or more than five words is refused with an error.
A cut report ends "Type /report." (the `hint` setting), so an event must fit
beside it. Players hear their reports again with `/last`, and the whole newest
one with `/report`; the default `report(n)` keeps them. If you override
`report(n)`, call `Enc.keep(f, sent, full)` with what `Report:send` answers.

In a test, `Report.check(text, secs, who, width)` lists what is wrong with a
report. `help reader-test` plays a whole fight and checks it. See
`doc/lib/report.md`.

## Player choices

`/choose <action>` gives your fight `answer_choice(f, action)`, which checks,
stores and says one short line. You own two hooks. `check_choice(f, action)`
answers `true`, or `false` and a reason, which is the line the player hears
while the earlier choice stays. `choice_line(f, action)` words the answer; the
default is "You will <action> this round." A change adds "You change your
choice." before it. `act(f, action)` gets the text the player typed. A hook
that raises ends the fight. `Enc:choose` is the raw store, with no line, for
NPCs. See `doc/lib/encounter.md`, "Choosing".

## A fighter whose player is gone

If `present(f)` answers `false`, the fighter holds position: it takes the
default action, and its pace stops counting. After `absent_rounds()` rounds
(3 by default) it leaves the fight. A fighter that comes back first counts
again. The others hear one short line each time. Override `on_absent`,
`on_back` and `on_dropped` to change the words. Keep them short, and do not
count down. They are sent at once, outside the round report, and never cut.

Lode sets `linkdead` on a player who drops while in a fight, so the default
`present(f)` answers `false` for it. The player is kept in the room and the
fight until it logs in again, its fight ends, or `linkdead_seconds` (accounts
setting, 120 by default) pass. Keep that above three rounds at your longest
pace, or the time limit lets go of a fighter before `absent_rounds()` does.
Quitting in a fight is the same as dropping. `0` turns it off.

See `doc/lib/encounter.md`.
