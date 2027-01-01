# Encounters: pace and gone fighters

An encounter has one clock. Every fighter acts once at the end of each round.
A player may ask for a longer round, called a pace. Lode keeps it for you.

## A player's pace

The pace is a setting named `pace`: whole seconds from 0 to 20, and 0 means no
pace. `/pref pace 8` sets it. The fight takes the longest pace anyone in it
set. A change shows in the next round, and everyone is told the new shortest
round, with no name.

Your game may answer for a fighter itself:

```lua
local Enc = inherit("lode/std/encounter")
local Fight = setmetatable({}, { __index = Enc })
function Fight:pace(f) return f.game.slow and 10 or Enc.pace(self, f) end
```

Your `pace` replaces the one in Lode. To keep the saved pace when you have no
answer, call `Enc.pace(self, f)` as above. An answer of `nil` means no pace.

## A fighter whose player is gone

If `present(f)` answers `false`, the fighter holds position: it takes the
default action, and its pace stops counting. After `absent_rounds()` rounds
(3 by default) it leaves the fight. A fighter that comes back first counts
again. The others hear one short line each time. Override `on_absent`,
`on_back` and `on_dropped` to change the words. Keep them short, and do not
count down.

See `doc/lib/encounter.md`.
