# Round reports: the reader kit

`lode/util/report.lua` builds the report of one fight round (PRD
`prd/tactical-combat.md`, U8: R63 to R66, R71, R72). An author adds events.
The kit orders them, cuts them to a word budget, wraps them for the client and
sends them in one piece. It is the accessible way to write fight text, and the
easy way: there is nothing else to remember.

Read `driver/output.md` and the checklist in `conventions.md` first. The
design starts from the spoken text. A listener cannot glance back at a
report, and it takes time to hear, so it is short and it keeps a steady order.

## Use

In a game's `act`, call `self:event{...}` once for each thing that happened.
The clock sends one report to each fighter at the end of the round, before
`on_round`:

```lua
function Fight:act(f, action)
  self:event{ fmt = "%s hits you.", args = { f:name() },
              about = victim, prio = 8, group = "enemy", row = 1, near = 2 }
end
```

| Field | Meaning | Default |
|---|---|---|
| `fmt` | One short sentence. A `string.format` pattern, trusted lib text. | required |
| `args` | Values for `fmt`. A string is passed through `escape()`, a number is kept. | none |
| `about` | A fighter, or a list of fighters, this event happened to. The listener hears such an event first, and it is cut last (R64, R65). | none |
| `prio` | 1 to 9. A higher number is cut later. | 5 |
| `group`, `row`, `near` | The steady order of the other fighters: by group, then row (front first), then nearest first (R64). | `""`, 0, 0 |

Player text goes in `args`, never in `fmt`: a player name such as `{reader}`
cannot then change the tags. The sentence may use `Text.pair` for a number
with a maximum.

A round in which nothing happened still has a report: "Round 5. No actions."
(R63).

To use the builder alone, as a test or a game with its own clock does:

```lua
local Report = load_object("lode/util/report")
local r = Report.new{ round = 5, secs = 6 }
r:add{ fmt = "You miss." }
r:send(player)   -- one tell, wrapped to the client's width
```

`r:text(listener, { reader = true, width = 40 })` gives the text without
sending it. A game that sends a report in two calls lets chat slip in between
them (R63): always use `send`.

## The word budget (R65)

    budget = max(floor_words, ceil(words_per_second * scale * seconds))

`seconds` is the length of the round that ended. The numbers are data, in
`lode/defaults/report.lua`, and a game changes them in
`game/config/report.lua` (a key you set replaces the whole value):

| Key | Shipped | Meaning |
|---|---|---|
| `words_per_second` | 3 | The rate. A guess: the PRD asks for real listeners (Q16). |
| `floor_words` | 12 | No report has a smaller budget. Never scaled. A game may raise it, not lower it under 12 (R65). |
| `scale` | short 0.5, normal 1, long 2 | What the player's `report_length` multiplies the rate by. |
| `hint` | `""` | Words added to the tail ("Say report."). Off until the `report` command exists. |

The player's setting is the preference `report_length` (`short`, `normal` or
`long`, default `normal`; `prefs.md`). It scales only the rate, so a report is
never under the floor. A fighter that is not a player gets `normal`.

Words are counted on the spoken form: tags are removed, the `{visual}` half is
dropped and the `{reader}` half is kept for a reader. The header "Round N."
and the tail "N more events." count toward the budget.

An event sentence longer than `floor_words - 5` words (less the words of
`hint`) cannot ever be shown
whole, and `add` refuses it (S62).

## Order and cuts (R64, R65, R66)

Events about the listener come first, in the order they were added. The others
follow by group, row, `near`, then the order added, so ties never move.

When everything fits, nothing is cut. When it does not, the kit keeps events
best first: the listener's, then the higher `prio`, then report order. It
stops at the first event that does not fit, so a short event never jumps ahead
of a longer one that matters more. The kept events print in report order, and
the tail says how many were left out: "2 more events." ("1 more event.").

A report holds at most 200 events. The rest are counted as left out.

## Wrapping (R71)

`send` reads the client's width and reader mode. With a width under 60, the
header, each event and the tail are one line each, so a braille display reads
one fact a line. Otherwise the header is a line of its own and the events
follow as a paragraph. Every line is wrapped to the width (a word longer than
the width keeps a line to itself). A width of 0 means the client sent none, so
the text is a paragraph and is not wrapped. The notice lines of the clock
(`encounter.md`) are wrapped the same way, one line at a time.

## Errors (S62)

`add` raises an error that names the rule when the sentence is not a string,
has no words, has a newline, says a timer or a countdown ("5 seconds left",
"in 3 seconds", "remaining"), or is too long. A countdown is refused because a
listener cannot use one (R65, R69).

## Testing your game

`Report.check(text, secs, who, width)` returns a list of problems for a report
text: over the budget, a first line that is not "Round N.", countdown text, a
`{visual}` with no `{reader}`, a line wider than `width`. Call it on what your
fighters were sent, in your own tests. The repo's tests call it on every
report the clock sends.

## What presence lines do

The lines for a fighter that went quiet, came back or left (R88) are not part
of the report. Each is sent at once as its own message, and the budget never
cuts it. A game with many fighters dropping out in one round sends one line for
each.

## Not built

- The `report`, `last` and `row` commands (U3, R66, R67). The report is not
  kept yet, so "Say report." is off (`hint`).
- The reader test of S61 (a game that prints its own fight text without the
  builder must fail, and say which message broke which rule). It needs a
  scripted fight an author can run and a way to capture what `act` sends.
  `Report.check` is the part that works today.
- The cue at the start of a round (Q19).

The tests are `report_test.go` and `ReportLaw` (`driver/laws.md`), and the
clock's own in `encounter_test.go`. `just mutate-encounter` also runs the
mutants of this kit.
