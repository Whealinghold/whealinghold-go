# Reader test

Play a fight as a screen-reader player, and find text that breaks the rules.

```lua
local Kit = load_object("lode/util/fight_test_kit")
local r = Kit.run{ fight = "game/fights/duel", fighters = 2, rounds = 3,
               script = { [1] = { "shoot", "hide" } }, width = 40 }
assert(r.ok, r.text)
```

The kit plays the rounds by hand, with no timers. Each fighter hears the fight
in reader mode at the width you give. Every problem is one line: the round,
the fighter, the rule and the message.

- Use `self:event{...}` for fight text. The report is one message, in a steady
  order, inside the word budget.
- A `f:tell("You hit.")` in `act` is your own text. It fails rule R63.
- A timer or countdown fails R69. A line wider than `width` fails R71. A
  `{visual}` part with no `{reader}` part fails R12.

The kit checks text only. It says nothing about a map. Try
`lode/examples/fights/duel` (passes) and `own_text` (fails).

See `doc/lib/report.md`.
