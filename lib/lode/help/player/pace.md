# /pace

Your pace is the shortest round you want in a fight, in whole seconds. A round
never ends sooner than the longest pace of anyone in the fight. It has no
effect outside a fight.

- `/pace`: say your pace. In a fight it also says how short the rounds are.
- `/pace 8`: ask for rounds of at least 8 seconds. You can use 0 to 20.
- `/pace off`: no pace. `/pace 0` does the same.

A new pace takes effect from the next round. Everyone in the fight hears when
the shortest round changes, but not who changed it. It is saved with your
character, and `/pref pace` is another way to change it.

See `doc/lib/encounter.md`.
