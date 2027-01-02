# Tactical combat PRD

Status: draft 16 · Owner: Andy · Last updated: 2026-12-31

Tags used below: **[decided]** is settled by the owner, a doc or the code.
**[assumption]** is a working guess that needs the owner's yes or no.

## Problem and goal

**Who it is for.** Two end users:

- **Players**, including players who use a screen reader.
- **Game authors**, the people who build a MUD on Lode.

**The problem today.** Wheal and Lode have no combat at all
(`contracts/object-model.md` lists it as future lib work). An author who wants
fights must write them from nothing. A fight with no sense of place has no
tactics: nobody can flank, take cover, kite, or protect a friend.

**The goal.** Let authors who want it offer fights where *where you stand
matters*, and where that is fun for every player, sighted or not:

- The archer at range has real choices, and does not wait while the tank
  brawls.
- The tank who closes with the enemy gets fast, exciting hand-to-hand.
- A blind player knows where everyone is, and gets the same chances.

**Success looks like** (targets are **[assumption]**, to be set by the owner):

- In the screen-reader beta, every tester can name, from the text alone,
  where each enemy and each piece of cover is, in a test fight.
- Over a test fight, a ranged character and a melee character take the same
  number of actions, give or take one.
- In the beta, most testers, sighted and not, say the fight felt fair, and
  that the ranged character was never left idle while others brawled.
  (Asked after each test fight.)
- In the beta, a screen-reader tester can say, after each round of a fast
  fight, what happened to them, and can hear any report again when they
  miss it.
- An author can turn the whole feature off, and a game that never opts in
  plays exactly as it does today.

## Scope

### In scope

- A small **battle map** for an encounter: terrain by medium (land, liquid,
  air, vacuum), cover, and who stands where. **[decided]**
- **Ranged attacks** that depend on distance, line of sight and cover.
  **[decided]**
- **Area of effect** attacks that depend on the map. **[decided]**
- **One encounter clock** with two speeds: slow while nobody is in melee, fast
  once anyone is. Every fighter acts at the same rate. **[decided]**
- **Text-first presentation**: a spoken-style description of the battlefield
  is the main view. The ASCII map is a second view of the same facts.
  **[decided]**
- **Groups and rows**: fighters belong to groups (built from a
  party, or a monster pack). A group is not a party: see R45. A group has a
  formation of rows (front, middle, back) that places it, and players see the
  group as rows. Feet stay the ground truth. Rows
  are a view onto them. **[decided]** (rows over feet) **[assumption]**
  (groups as the unit, the row names)
- **Opt-in** for authors, at several levels (see Rollout). **[decided]**
- **Ways to change the pace of a fight for one side**, for example an
  effect that slows an enemy's approach, so a fighter who is rushed has a
  real answer. Shipped as examples in the reference kit. **[assumption]**
- A **reference kit** of rules an author can use as it is, change or ignore.
  **[assumption]**

### Out of scope (for this PRD)

- Character stats, classes, skills, damage numbers, armour values, death and
  loot. Those are the game's rules, not this feature's. (`lib/conventions.md`
  says the shared `std` never owns them.) **[decided]**
- A world-sized map. The map covers one encounter. **[assumption]**
- Up and down layers (a flyer above a walker, a swimmer under a boat).
  **Planned for a later version [decided]**, see "Planned: layers" below.
  Version one is a flat map. **[decided]**
- A zone-only battlefield with no distances. Considered and not chosen:
  range, cover, line of sight and area of effect need feet. **[decided]**
- Effects of a row by itself, such as a bonus for the front row. Those are
  the game's rules. **[decided]**
- Free actions and reactions, such as a reaction when an ally is attacked.
  **Possible later [assumption]**, see R40.
- Mounted or vehicle combat, and siege weapons. **[assumption]**
- Anything that needs a graphical client.

### Priority

- **Must:** the text description, ranged attacks with cover and line of
  sight, the two-speed clock, and the opt-in switch.
- **Should:** area of effect, the ASCII map, a plain command set (look,
  where, move, attack) that works in a screen reader.
- **Could:** extra terrains, flying and swimming rules, a client map through
  GMCP.

## Requirements

Each line is one behaviour. R-numbers are used by the scenarios below.

**Battlefield**

- R1. An encounter has a battlefield with a known size, in feet.
- R2. Every position on it has a terrain of one medium: land, liquid, air or
  vacuum. Terrain can add cover or block sight.
- R3. Every fighter has a position. Players and non-player fighters are
  treated alike.
- R4. A fighter can move to another position, within the limit of its
  action.
- R37. Non-player fighters follow exactly the same rules as players: the
  same movement, line of sight, cover, range, area of effect and clock. No
  rule gives them an advantage a player does not have. **[decided]**
- R38. An author chooses how a non-player fighter behaves from a short list
  of ready-made behaviours (for example: charges the nearest, targets the
  weakest, stays at range, protects its leader), or writes their own.
  **[assumption]** (the list)
- R39. What a non-player fighter does is told to players in the same plain
  words as anyone else's moves, for example "The goblin archer moves behind
  the crate." **[decided]**
- R34. In version one every fighter is on one flat map, and the text
  never says "above" or "below". **[decided]**

**Seeing the battle**

- R5. Any fighter can ask where everything is and gets a plain-language
  answer: each visible fighter with its distance and direction, for example
  "Goblin archer: 30 feet north, 20 feet west."
- R6. The same answer lists cover and terrain within 30 feet **[assumption]**: "Half cover, 10 feet
  east. Water, 15 feet south."
- R7. Each round, the player is told what *changed*, not the whole scene
  again.
- R8. A player can ask for the full picture at any time.
- R9. A list of more than 5 fighters shows the nearest 5, with a count of
  the rest and a way to ask for them. **[assumption]**
- R10. A player can choose their direction words: compass (north, west) or
  relative to themselves (ahead, left).
- R11. Anything the ASCII map shows is also in the text, and anything in the
  text is available to a player who never sees the map.
- R12. Nothing is shown by colour or symbol alone.

**Attacking**

- R13. A ranged attack needs a target in range and in line of sight.
- R14. Cover between the attacker and the target lowers the chance to hit,
  by an amount the game decides, and the player is told the chance is
  lowered and by which cover.
- R15. A player is told, before committing, whether a target can be hit and
  what is in the way.
- R16. An area attack names a shape (burst, line or cone) and a point.
  Every fighter inside it is affected. Terrain can limit or change it.
- R17. A player can see who would be caught in an area attack before they
  commit to it.

**The clock**

- R18. An encounter has one clock. Every fighter gets one action each round.
- R40. In version one a fighter has no free actions or reactions. Anything
  a fighter does, including helping an ally, uses its one action for the
  round. **[decided]**
- R41. A fighter can flee by moving away. There is no special flee
  command. A fighter who ends a round out of reach of every opponent (R44) is
  out of melee. **[decided]**
- R42. How far a fighter moves in one action is set by the game's rules and
  can differ between fighters. A chaser who moves as far as the fleeing
  fighter keeps up. Escape therefore depends on speed, terrain, obstacles,
  line of sight and slowing effects, not on the round length. **[decided]**
- R43. The round length never changes how far anyone can move in one
  action. **[decided]**
- R44. A fighter is **in melee** when it is within its reach of an
  opponent. The default reach is 5 feet. **[decided]** (5 feet as the
  default) **[assumption]** (reach as a number per fighter, see R56)
- R19. While no one is in melee, a round lasts about 6 seconds, to leave
  time to think. **[assumption]**
- R20. When any fighter is in melee, whoever it involves (players or
  non-player fighters, on any side), rounds last about 2 seconds for the
  whole encounter, and everyone is told. The change takes effect at the next
  round. **[decided]** (the switch and its trigger) **[assumption]** (the
  length)
- R21. When no one has been in melee for 3 rounds, rounds return to about 6
  seconds, and everyone is told. **[decided]** (it returns) **[assumption]**
  (3 rounds)
- R22. A player can choose their action at any time during a round. It
  happens at the end of that round.
- R23. A player who chooses nothing repeats a safe default (hold position).
- R24. Two separate encounters never affect each other's speed.
- R28. A player can set a **pace**, as a player setting: the shortest
  round, in seconds, they want to play. The pace is for the whole fight, not
  only for that player (R60). **[decided]** (the setting and its reach)
  **[assumption]** (a limit of 20 seconds on it)
- R29. A round always lasts its full length (R19, R20, R60). Everyone's
  action happens at its end, so a fighter who is ready early waits. A
  fighter who has chosen nothing holds position (R23). **[decided]**
- R30. No fighter gets more actions than another, whatever its player's
  pace: one action per round (R18). **[decided]**
- R31. Everyone in the encounter is told, in a short message, when the
  fight's pace changes and what the shortest round is now. Nobody is named,
  and no reason is given. **[decided]** (told, and no name) **[assumption]**
  (the wording)
- R32. An author can set the clock for an encounter to one of three modes:
  two-speed (the default, R19 to R21), always slow, or always fast. In
  always slow and always fast, melee never changes the round length.
  **[decided]**
- R33. The fight's pace (R60) applies in every mode. **[decided]**
- R60. The fight's **pace floor** is the longest pace set by any player
  fighting in it. A round lasts as long as the clock says (R19 to R21, R32)
  or the pace floor, whichever is longer. Non-player fighters set no pace.
  A player who is disconnected, or has left, no longer counts. **[decided]**
- R61. When the pace floor makes the slow and the fast round the same
  length, the fight is not told that it quickens or slows, because nothing
  changes. **[assumption]**
- R62. A change to the pace floor, because a player joins, leaves or sets a
  new pace, takes effect at the next round (see R20). **[assumption]**
- R80. A game rule may end the fight from inside a round, from any hook
  (an action, the end of the round, a melee check, a pace change). A round
  that finds its fight ended stops at once: nobody else acts, no later hook
  runs, and no timer is set for it. **[assumption]**
- R81. A rule may start the fight again from its end hook. The new fight
  keeps its fighters and begins at round 0 with the pace floor looked at
  again, one timer, and no choice carried over from before. A fight that
  ends and is not started again holds nobody, has no timer and lets its
  fighters go (R55). **[assumption]**
- R82. A fighter removed or destroyed during a round does not act after
  that in the round. A fighter added during a round acts from the next
  round (R22). **[assumption]**
- R83. A choice (R22) belongs to a fighter in the fight. It is dropped when
  the fighter leaves or is destroyed, when the round is over, and when the
  fight starts or ends. **[assumption]**

- R84. The **pace** setting (R28) is called `pace`. It is a whole number of
  seconds from 0 to 20. 0 means no pace, and it is the default. Anything
  else is refused with a short reason: a fraction, a string, a number out of
  range. Only players have a pace, and the game's cap (R60) can cut it
  further. The limit of 20 is one setting for the whole game. It does not
  follow the game's cap: the cap cuts a pace for one fight, and the limit is
  checked when a player sets it, with no fight in sight. A game that wants a
  longer pace changes both, and a number that is spoken badly stays the
  game's choice (R100). **[assumption]**
- R85. A pace that a game's own rule gives is taken as it is when it is a
  number of 1 second or more. Anything else (nothing, a string, a truth
  value, a table, a number under 1) is no pace, and a string that holds a
  number is not read as a number. **[assumption]**
- R86. A fighter whose player is **gone** (disconnected, or away from the
  game) is not removed at once. Only a game's answer of "not present" makes
  a fighter gone. In each round it is gone, the fighter ignores any choice it
  made before and takes the default action (R23). It is still in the fight,
  so it can be hit and is still asked about melee (R44). It does not count
  toward the pace floor (R60). **[assumption]**
- R87. A gone fighter drops out of the fight at the end of its turn in the
  third missed round in a row. The number 3 is the game's to change. When
  the fighter returns before that, the count starts again, and its pace
  counts again from the next round (R62). A fighter who joins while gone acts
  from the next round, and holds position (R82). **[assumption]**
- R88. The others are told in one short line each time: when a fighter first
  goes quiet ("A fighter has gone quiet."), when it is back ("A fighter is
  back.") and when it drops out ("A fighter has left the fight."). The lines
  name nobody, carry no time or count (R65, R69), and go to the others, not
  to the fighter. Each line is sent at once as its own message, outside the
  round report, and the word budget never cuts it. **[decided]**
- R89. When a fighter is removed or destroyed by a rule during its own turn,
  for example from the hook that asks for its action or from the hook that
  tells it is back, its turn ends at once: its action does not happen, and
  it is not dropped a second time (R82). **[assumption]**
- R90. A choice of "no action" is the only way to choose nothing (R23). A
  choice that is false is an action like any other, and the game's default
  action (R23) may answer with false, which is an action, or with nothing,
  which is passed on as nothing. **[assumption]**
- R91. A number the game gives for the clock must make sense. A round lasts
  at least 1 second, whatever the game says, and a part of a second counts
  as the next whole second. A length that is not a number ends the fight as
  a failing rule does (S17). A cap that is not a number is noticed only when a
  pace has to be cut to it, and then ends the fight the same way. A cap of 0
  or less gives no floor. The number of quiet rounds before a fast fight
  slows counts as 1 when the game gives less than 1 (R97). **[assumption]**
- R92. A mode other than the three of R32 (or no mode set on purpose) runs
  as always slow and never changes speed. Only a mode never set at all
  defaults to two-speed (S22). **[assumption]**
- R93. What a rule is given is part of the contract. When a round ends, its
  number is the one that just ended. When a fighter joins, it is the fighter.
  When the fight ends it is the reason: "empty" when nobody is left, "error"
  when a rule failed, the caller's own word when the game ended it, and
  nothing when the game gave none. **[assumption]**
- R94. Adding a fighter answers with a reason when it is refused: "not a
  fighter", "already here" or "busy" (R55). When the fighter's join rule
  ends the fight, the answer is a refusal with the reason "ended", because
  the fighter is not in the fight. **[assumption]**
- R95. When the pace floor changes, the message is "Rounds now last at least
  N seconds." ("1 second" when N is 1), and the floor is already the new one
  when the game is told (R31, R61). **[assumption]**
- R96. A rule of the game that fails leaves one line in the log that names
  the rule and the encounter, so an author can find it (S17). **[assumption]**
- R97. The number of rounds without melee before a fast fight slows is at
  least 1. A game that gives 0, a fraction under 1 or a negative number gets
  1: the fight slows after the first round with no melee, and a round with
  melee keeps it fast. It never flips every round, so nobody hears "The
  fight quickens." and "The fight slows." again and again. A game that wants
  a fight that never slows uses the mode "fast" (R32) or answers with
  something that is not a number (S84). **[assumption]**
- R98. Ending a fight that is not running frees the fighters it holds, and
  says nothing: there is no "The fight is over.", no reason is counted and the
  fight is not marked as ended. No fight began, or it ended before, so there
  is nothing to tell a listener. A join rule that fails while the fight is
  not running does the same, and the answer of add is "ended" (R94). No timer
  ends a fight by itself (R65), so this is the way out for a fight that was
  filled and never started (S85). **[assumption]**
- R99. A round that itself breaks, for example on the apply time limit or on
  an error outside the rules that the clock guards, ends the fight with the
  reason "error" (R93). The fighters are freed, they hear "The fight is
  over." once, and the log has one line that names the encounter (R96). The
  clock does not try the next round: a round that ran out of time would run
  out of time again and stall the game. It never stops with the fighters
  locked in (S86). **[assumption]**
- R100. A game that wants a pace above 20 defines the `pace` setting again
  with a larger limit and answers the same number from its cap (R84). The
  limit and the cap of the shipped defaults agree (S87). **[assumption]**
- R101. A player reads and sets the pace with the slash command `/pace`
  (names: Q18). `/pace` says the player's pace and, in a fight, the
  shortest round of that fight. `/pace 8` sets it, `/pace off` (or `none`
  or 0) clears it. A number out of range, a fraction or anything else is
  refused with one line that shows the forms, and nothing is stored (R84).
  In a fight, setting it also says that it takes effect from the next round
  (R62). The words name nobody and carry no countdown (R65). **[assumption]**
- R102. A player whose connection drops (or who quits) while in a fight
  keeps the character, marked gone (R86). It stays in the fight, and a new
  login of that name takes the same character back, with no second object
  (S89). It is let go when its fight no longer holds it, or after
  `linkdead_seconds` (default 120, 0 for never kept). A character not in a
  fight is not kept. A take-over by a second connection never keeps the old
  object. **[assumption]**

**Opting in**

- R25. A game with no battle map behaves exactly as it does today.
- R26. An author can switch the feature on for a whole game, for one area or
  for one encounter.
- R27. An author can use the shipped rules, replace any of them, or supply
  only a battlefield and write the rest.

**Groups and rows**

- R45. A **group** is a set of fighters with a leader, and it exists only
  inside one encounter. A **party** (ADR 0033) is a lasting relationship that
  exists with or without a fight. They are different things:
  - A group is built from the party members who join the encounter. A member
    who stays in town is in the party and in no group. A member who joins the
    fight later joins the party's group.
  - The group leader is the party leader if they joined. If not, it is the
    joined member who has been in the party longest. If the party leader
    joins the fight later, or the party's lead passes to a member in the
    fight, the group leader becomes that member at the end of the round, and
    the group hears one line. If the lead passes to a member outside the
    fight, the group leader stays. The party leader is never changed by a
    fight.
  - A monster pack is a group with no party. A fighter with no group is a
    group of one.
  - When the fight ends the group ends, and the party does not. Leaving a
    fight is not leaving the party, and leaving the party during a fight
    removes the member from the group (see Edge cases). **[assumption]**
- R46. A group has a **formation**: an ordered list of rows. The default
  rows are front, middle and back. A game may rename them or add more. Std
  treats the names as plain words. For a group built from a party, each
  member starts in their default combat position (R103). A pack sets its
  own. **[assumption]**
- R103. A player's **default combat position** is a preference, saved for
  the character whatever party they are in, or none. It is set with
  `/pref position <row>`, not the in-fight `row` command of R52. Its values
  are the game's row names (R46), so a game that renames rows renames them
  here too. It is unset by default. An unset preference, or one that names a
  row the game no longer has, places the member in the row the group's
  formation gives them, and a player is never refused a fight over it. The
  encounter feature registers and reads the preference. The party (ADR
  0033) stores no position. **[assumption]**
- R47. Feet are the ground truth. A fighter's position is always a place
  on the battlefield, in feet. A row never moves anyone. **[decided]**
- R48. The formation is what the group intends. It places the group when
  the encounter begins, and when a player asks for it (R52). After that,
  positions change only by moves (R4). **[assumption]**
- R49. The row shown for a fighter is worked out from its position each
  time it is shown. It is never stored. If a fighter steps out of its row,
  the view shows the row it is in, not the one it was meant for.
  **[decided]**
- R50. Every fighter is in exactly one row of its group. A row is a band
  of distance from the group's front line, and a fighter belongs to the
  nearest band. **[assumption]** (the rule) The band sizes are open (see
  Open questions).
- R51. A group faces its nearest hostile group, unless its leader sets a
  facing. The front line is the side of the group that faces. **[assumption]**
- R52. A player can choose a row to move to (`row middle`), step one row
  forward or back, or return to their formation row. Each is a move and
  uses the fighter's one action (R40). **[assumption]**
- R53. The game decides which groups are hostile to which. A group is
  never hostile to itself. An encounter can hold three or more groups.
  Two groups can be hostile to a third and neutral to each other.
  **[assumption]**
- R54. The text view shows each group as rows, and marks every fighter as
  ally, enemy or neutral, as seen by the one who asks. **[assumption]**
- R55. A fighter is in at most one encounter at a time. An attempt to add
  it to a second is refused, and the player is told. This follows from R18
  and R40. **[decided]**
- R56. Each fighter has a **reach**, in feet, set by the game from the
  fighter and its weapon. The default is 5 feet. A fighter with a long
  weapon, such as a polearm, can be in melee (R44) from the middle row.
  **[assumption]**
- R57. The text says when a fighter **flanks** a target: the fighter and
  an ally stand on opposite sides of it, for example "You flank Goblin 1
  with Bran." Whether flanking matters is the game's rule. **[assumption]**
- R58. A fighter cannot move through another fighter, so bodies block
  movement. In a corridor a tank holds the line. In the open, enemies can
  walk around. Anything stronger, such as limiting the movement of a
  fighter next to an enemy, is a rule in the reference kit and uses no
  reaction (R40). **[assumption]**
- R59. Whether a body blocks an attack, or gives cover to an ally behind
  it, is the game's rule. The text says what is in the way (R15).
  **[assumption]**

**Reports and choices**

Speech takes time and cannot be glanced at twice. These rules keep a round
report something a listener can take in and act on.

- R63. Each round report is sent as one message, in one piece. It starts
  with a short fixed line that names the round ("Round 5."). Chat, room text
  and other output arrive before it or after it, never inside it. A round
  with no events still has a report: "Round 5. No actions." **[decided]**
- R64. The order of a report is fixed. First what happened to the listener
  (what hit them, what changed for them, whether their own action worked).
  Then the other fighters, group by group, front row to back row, nearest
  first, with ties in a steady order. **[assumption]**
- R65. A report has a **word budget** that follows the round length: the
  shorter the round, the shorter the report. In the reference kit the budget
  is about 3 words for each second of the round, and never under 12 words.
  A player's report-length setting (see Accessibility) scales the words for
  each second, never the floor of 12. The header ("Round 5.") and the tail
  of R66 count toward the budget. Events about the listener are cut last.
  **[decided]** (the numbers: they are a guess to test with real
  listeners, including fast-speech users)
- R66. When a report is cut to its budget, it ends by saying how many events
  were left out and how to hear them ("2 more events. Say report."). The
  `report` command gives the full detail of the latest round. The words
  "Say report." are sent only when the game turns them on, because the
  command is not built yet (U3). **[assumption]**
  **Built:** the commands are `/report` and `/last` (Q18), and the shipped
  tail says "Type /report." (`lode/defaults/report.lua`).
- R67. A player can hear reports again. `last` repeats the latest report in
  full. `last 3` repeats the latest three, oldest first, up to 10. The
  reports are kept for each player while the fight lasts and until their
  next fight begins. This does not wait for channel history (the roadmap's
  `/last`); the two may share code later. **[assumption]**
  **Built:** `/last` repeats the reports as they were sent (cut, with the
  hint); `/report` gives the full latest one. If the channel history later
  wants `/last`, it takes a word of its own (Q17, Q18).
- R68. Every choice is answered with one short line that says what will
  happen ("You will shoot Goblin 1 this round."). A player can change the
  choice until the round ends, and the answer says it changed. A choice that
  cannot be made says why, and the earlier choice stays. **[assumption]**
  **Built:** `/choose <action>` (Q18), `Enc:answer_choice`, and the hooks
  `check_choice` and `choice_line` (`doc/lib/encounter.md`, "Choosing").
- R69. Output and prompts carry nothing that changes by the second: no
  countdown, no timer text. A player can ask how long is left in the round
  and gets one sentence. **[assumption]**
  **Built:** `/left` (Q18), `Enc:time_left`, right to about a second
  (`doc/lib/encounter.md`, "Asking how long is left").
- R70. Players have two views of the scene. A short summary lists each group
  by rows, with counts and the nearest enemy. The full list (R5, R8) gives
  every fighter with feet and direction. A report never repeats either one.
  **[assumption]**
- R71. Every message wraps to the width the client reports (as the lib's
  `Text.wrap_for` does), and each fact is on a short line of its own when the
  width is under 60 columns, so a braille display reads it. **[assumption]**
- R72. The reference kit helps authors keep their own fights accessible:
  **[assumption]**
  - A **report builder** that does R63 to R66 and R71. An author adds events
    with a priority and one short sentence. The builder orders, budgets,
    wraps and escapes them, and adds the `{visual}` and `{reader}` tags.
  - A **reader test kit**. An author plays a scripted fight in reader mode
    and the kit checks R11, R12, R63 to R66 and the word budget.
  - A game that replaces a rule (R27) and prints its own text without the
    builder fails the reader test and is told why.
  **Built:** `lode/util/fight_test_kit.lua` (`doc/lib/report.md`, "Reader
  test"). R11 and R12 are checked only for text the kit sees.

**Timed actions**

Casting a spell or using a skill can take several ticks. See ADR 0016.

- R73. A **timed action** is something a fighter does over a number of
  ticks, such as casting a spell or using a skill. A fighter has at most one
  at a time. **[assumption]**
- R74. A tick is one round in a fight. Outside a fight it is one driver
  heartbeat tick (2 seconds today). **[decided]**
- R75. Starting a timed action of N ticks uses the fighter's action for the
  current round. The effect happens at the end of the Nth round after it.
  In the rounds between, the fighter is busy and their action is to
  continue (R18, R23, R40). An action of 0 ticks happens at once, as a normal
  action. **[assumption]**
- R76. A timed action ends early when it is interrupted. These interrupt it
  by default: the fighter moves to another place, the fighter starts another
  timed action or chooses an ordinary action instead, and the fighter leaves
  or is removed. **[decided]** The game can add its own interrupts, such as a
  stun or a hit, and can decide whether a given interrupt works, for example
  with a concentration roll. **[decided]** (that it is flexible)
- R77. The fighter and the others who see it are told, in one short line
  each, when a timed action starts, how far it has got at each tick
  ("Fireball: 2 of 4."), and when it ends or is interrupted, and why.
  **[assumption]**
- R78. A fighter who joins a fight while a timed action runs keeps it, and
  its ticks left count in rounds from then. When the fight ends they count
  in heartbeat ticks again. **[assumption]**
- R79. The pace floor (R60) changes how long a tick takes, never how many
  ticks an action needs. **[assumption]**

## Planned: layers

Not built in version one, but version one must not make them hard to add.
What the user should get when they arrive:

- Fighters can be above or below each other, for example a flyer over a
  knight or a swimmer under a boat.
- The text says it plainly: "Wyvern: 30 feet north, 20 feet west, 25 feet
  above you."
- Range, line of sight, cover and area of effect all take height into
  account.
- A game that stays flat keeps working with no change. **[decided]**

Rules for version one so this stays possible:

- R35. The words and the settings for directions are chosen so that "up" and
  "down" can be added without renaming anything players already use.
  **[decided]**
- R36. Authors' map definitions written for version one still work, with no
  edits, when layers arrive. **[decided]**

## Non-functional requirements

### Performance, security, reliability, scale

- Round timing must feel steady. A short round should not drift or stall
  when other encounters run. Target round lengths: **[assumption]** long
  about 6 seconds, short about 2 seconds.
- At least 20 encounters can run at once without any round running late.
  **[assumption]**
- A battlefield stays small, like a room or a clearing, not a region.
  **[assumption]** up to about 100 feet each way.
- Player input is untrusted. A player can never choose a position or a
  target they should not reach.
- If a fight breaks (an error in a game's rules), the fight ends safely and
  the fighters are not lost or stuck.

### Privacy and compliance

N/A. This feature stores nothing about a person beyond what the game
already stores for a character.

### Observability

- The operator can see how many encounters are running, how often the
  speed switches, how often a pace floor lengthens a round, and how
  often a fight ends by error, as counts over time.

### Rollout and release safety

- Off by default. A game that does nothing is unchanged. **[decided]**
- Ships as an optional part of Lode, so a game can leave it out.
  **[decided]**
- Needs a short beta with screen-reader players before it is called done,
  as the roadmap already asks of accessibility work.
- Needs an early session with screen-reader players on the clock prototype,
  as soon as it has a text view and before U1 to U7 are built. The clock is
  the riskiest idea, and the cheapest place to learn. **[assumption]**

## UX and design

The user is mid-fight and usually short of time. Clarity beats detail.

### Flows

1. **Start.** An encounter begins. Each player gets a short opening
   summary: who and where. Then the slow rounds start.
2. **Slow rounds.** Players choose a move or an attack. The round ends,
   results are told in a short report of what changed.
3. **Engagement.** A fighter enters melee. All fighters are told
   "The fight quickens." Rounds shorten.
4. **Fast rounds.** The same choices, faster. Reports stay short.
5. **Disengage.** Melee stops for a few rounds. All fighters are told
   "The fight slows." Rounds lengthen.
6. **End.** Everyone is told how it ended and where they stand.

### Edge cases

- Joining a fight in progress: the newcomer gets the opening summary and
  acts from the next round.
- Leaving or disconnecting: the fighter holds position, then drops out
  after 3 rounds (R86, R87). The character is kept for that (R102).
  **[assumption]**
- A member who leaves the party in a fight keeps their position and becomes
  a group of one. A member who only leaves the fight leaves the group, and
  stays in the party. **[assumption]**
- A player who types while a report is being sent still gets the report in
  one piece, and the answer to what they typed comes after it. **[assumption]**
- A target moves out of range or sight before the action resolves: the
  player is told it failed and why.
- Two actions conflict (two fighters want one spot): one result, told
  clearly. The rule for who wins is the game's.
- Empty and first use: a player who has never fought on a map can ask for
  help and gets a short guide.

### Accessibility

- The text description is the main view and is tested first.
- Every message passes the lib's accessibility checklist: `{visual}`
  decoration has a spoken twin, numbers read as "of", no output redrawn in
  place, no blank-line padding.
- Round reports are short in fast rounds. Detail waits behind `report`
  (R66), and a missed report can be heard again with `last` (R67).
- Direction style, map on or off, report length and round pace (R28) are
  player settings.
- The group view reads row by row, front to back, and says ally, enemy or
  neutral in words. The `row` commands (R52) need no map.

### Responsive and multi-device

Plain text works on any telnet client, narrow or wide. The ASCII map wraps
to the client's width, and is off for readers by default. **[assumption]**

### Consistency with what exists

Reuses the prompt, player settings, colour themes, boxes and reader mode.
Nothing new is planned for them.

## Stakeholders and acceptance

- **Owner:** Andy.
- **Sign-off:** Andy for product. Screen-reader beta players for
  accessibility. **[assumption]**

Acceptance for the whole feature: every scenario below passes, and the beta
players can run a full fight without sighted help.

## Phases and units

| Unit | What the user gets | Covers | Depends on | Risk |
|---|---|---|---|---|
| U1 Battlefield and text view | See where everyone is, in words | R1-R3, R5-R12, R34-R36, R70 | none | Medium: wording must hold up for readers |
| U2 Moving and ranged attacks | Position, range, line of sight, cover | R4, R13-R15, R41-R43, R58, R59 | U1 | Medium: fairness of cover |
| U3 Two-speed clock | Slow rounds that quicken in melee | R18-R24, R28-R33, R40, R44, R55, R56, R60-R62, R67-R69, R80-R102 | U1, U8 | **High:** the central new idea; may feel unfair or hectic |
| U4 Area of effect | Bursts, lines, cones that respect terrain | R16-R17 | U1, U2 | Medium |
| U5 ASCII map | A drawn view of the same facts | R11 | U1 | Low |
| U6 Reference rules kit | Ready-made rules and monster behaviours authors can use | R25-R27, R37-R39, R53 | U2, U3, U7 | Medium: must stay genre-neutral |
| U7 Groups and rows | See your group as rows, and place it by row | R45-R52, R54, R57, R103 | U1 | Medium: facing with three or more groups |
| U8 Reports and reader kit | Short, steady round reports, and tools that keep authors' reports accessible | R63-R66, R71, R72 | U1 | Medium: the word budget numbers need real listeners |
| U9 Timed actions | Casting and skills that take ticks, and can be interrupted | R73-R79 | U3, U8 | Medium: interrupt rules and the R18 interaction |

Each unit is accepted when its scenarios pass. U3 is the one to prototype
and play early.

## Testing and key scenarios

Levels: **unit** (one piece, in Lua tests), **integration** (a few real
pieces together, such as a fight with a failing rule), **law** (random
sequences, lexlegis), **e2e** (a full session through the driver).

| # | Unit | Covers | Level | Scenario |
|---|---|---|---|---|
| S1 | U1 | R5 | unit | Given an archer at (0,0) and a goblin 30 feet north and 20 feet west, when the archer asks where, then the answer says "30 feet north, 20 feet west". |
| S2 | U1 | R5, R11 | law | Given any battlefield, the text names every fighter in sight exactly once, and the ASCII map shows the same fighters. |
| S3 | U1 | R9 | unit | Given 12 enemies, when a player asks where, then only the nearest few are listed with a count of the rest. |
| S4 | U2 | R13, R15 | unit | Given a wall between archer and target, when the archer checks the shot, then it says the target cannot be hit and names the wall. |
| S5 | U2 | R14 | unit | Given half cover on the target's side, when the archer attacks, then the cover is reported and the attack is harder. |
| S6 | U3 | R19, R20 | law | Given no one in melee, rounds are long. When any one fighter, on any side, enters melee, the next round is short for everyone. |
| S7 | U3 | R18 | law | Given an archer and a tank in one encounter, over any run they act the same number of times. |
| S8 | U3 | R21 | unit | Given melee ended, when a few rounds pass, then rounds lengthen and all are told. |
| S9 | U3 | R24 | unit | Given two encounters, when one quickens, then the other keeps its speed. |
| S10 | U4 | R17 | unit | Given a burst over three fighters, when it is previewed, then all three are named before the player commits. |
| S11 | U4 | R16 | unit | Given a burst next to a wall that blocks it, then fighters behind the wall are not affected. |
| S12 | U1-U3 | R11, R12 | e2e | Given a reader-mode player, when they play a full fight, then every fact on the map is also in the text and no line depends on colour. |
| S13 | all | R25 | unit | Given a game that never turns the feature on, then play and output are unchanged. |
| S14 | U3 | R23 | unit | Given a fighter who chooses nothing, then they hold position each round and are never stuck. |
| S18 | U3 | R28, R29, R30, R60 | law | Given players with different paces in one encounter, then every round lasts at least the longest pace, and every fighter, whatever its player's pace, still acts once per round. |
| S19 | U3 | R31 | unit | Given a player with a slower pace joins a fight, then everyone is told the new shortest round, and not who set it. |
| S20 | U3 | R32 | unit | Given an encounter set to always slow, when a fighter enters melee, then rounds stay long and no one is told the fight quickens. |
| S21 | U3 | R32 | unit | Given an encounter set to always fast, when no one is in melee, then rounds stay short. |
| S22 | U3 | R32 | unit | Given an encounter with no clock setting, then it behaves as two-speed. |
| S23 | U1 | R34 | unit | Given a version one map, when a player asks where, then no line mentions above or below. |
| S24 | U1 | R36 | unit | Given a map definition saved in version one, then it loads and plays the same in a version that has layers. (Runs when layers exist.) |
| S25 | U6 | R37 | law | Given any battlefield, every move or attack a non-player fighter makes is one a player could also make from that position. |
| S26 | U6 | R38, R39 | unit | Given a goblin set to stay at range, when a player closes in, then it moves away and the players are told in words. |
| S27 | U3 | R40 | law | Given any fight, no fighter takes more than one action in a round, whatever happens to its allies. |
| S28 | U2 | R41, R42 | unit | Given a fighter and a chaser who move the same distance, when the fighter runs, then the chaser stays in reach each round unless terrain, an obstacle or a slowing effect stops it. |
| S29 | U3 | R43 | law | Given the same fight at long and at short rounds, every fighter can move the same distance per action. |
| S30 | U1 | R1, R2, R3 | unit | Given a battlefield 60 feet wide with land, water and a wall, when it is set up, then every position has one terrain and every fighter, player or not, has a position. |
| S31 | U1 | R6, R8 | unit | Given cover 10 feet east and water 40 feet south, when a player asks where, then cover is listed, water is not (beyond 30 feet), and the full-picture command lists both. |
| S32 | U1 | R7 | unit | Given a round in which only one goblin moved, then the report names that move and nothing else. |
| S33 | U1 | R10 | unit | Given the same scene, then a player on compass words hears "north, west" and a player on relative words hears "ahead, left". |
| S34 | U3 | R33, R60 | unit | Given an encounter set to always slow, and a player with a pace longer than the slow round, then rounds last that pace. |
| S35 | U1 | R35 | unit | Given the direction words players use in version one, then a list of them is kept, and a test fails if a later version removes or renames one. |
| S36 | U3 | R44 | unit | Given two opponents 5 feet apart, then both are in melee and the next round is short. Given them 6 feet apart, then neither is in melee. |
| S37 | U3 | R29 | unit | Given every fighter has chosen an action 2 seconds into a 6 second round, then the round still ends at 6 seconds and all actions happen then. |
| S38 | U1-U3 | R5, R18-R21, R22, R44 | e2e | Given an archer 30 feet away and a tank, when the tank closes to melee and later the fight ends, then the archer and the tank act once per round throughout, both are told the fight quickens and later slows, and a reader-mode player gets every report as text. |
| S15 | U3 | R22 | unit | Given a player joins mid-fight, then they get the opening summary and act from the next round. |
| S16 | U6 | R26, R27 | unit | Given a game that turns the feature on for one area only, then fights elsewhere are unchanged, and an author can replace one rule without touching the rest. |
| S17 | U3 | R18 | integration | Given a game rule that fails during a fight, then the fight ends, every fighter is told and none is stuck. |
| S39 | U7 | R47, R49 | unit | Given a group placed by formation, when the middle-row spearman steps forward 10 feet, then the view puts them in the front row and the formation still says middle. |
| S40 | U7 | R49, R50 | law | Given any battlefield and groups, every fighter is shown in exactly one row of its group, and the row follows from position alone. |
| S41 | U7 | R48 | unit | Given a formation, when the encounter begins, then each member stands in their row. After a later move, the formation is not applied again until a player asks (R52). |
| S42 | U7 | R51 | unit | Given two hostile groups, then each faces the other. Given a leader who sets a facing, then the rows follow it. |
| S43 | U7 | R53, R54 | unit | Given groups A, B and C, where A and B are each hostile to C and neutral to each other, then a member of A sees B marked neutral and C marked enemy. |
| S44 | U7 | R52, R40 | unit | Given a fighter in the back row, when they ask to step forward, then they move one row and it uses their action for the round. |
| S45 | U7 | R57 | unit | Given a fighter and an ally on opposite sides of a goblin, then the fighter is told they flank it. On the same side, they are not. |
| S46 | U3 | R44, R56 | unit | Given a spearman with reach 10 at 10 feet from a goblin, then the spearman is in melee and the next round is short. Given a swordsman at 10 feet, then no one is in melee. |
| S47 | U3 | R55 | law | Given any run of adds, no fighter is ever in two encounters, and a refused add is told to the player. |
| S49 | U3 | R60 | law | Given players with paces 4, 8 and none in one encounter, then in every mode and at every speed a round lasts at least 8 seconds. When the player with 8 leaves, the next round is no longer held to 8. |
| S50 | U3 | R61 | unit | Given a pace floor of 8 and a clock of 6 and 2 seconds, when a fighter enters melee, then rounds stay 8 seconds and no one is told the fight quickens. |
| S51 | U3 | R62 | unit | Given a fight in progress, when a player with a longer pace joins, then the current round ends on time, everyone is told, and the next round uses the new floor. |
| S48 | U2 | R58 | unit | Given a tank across a 10 foot corridor, then an enemy cannot move past. Given open ground, then the enemy can move around. |
| S52 | U8 | R63 | unit | Given a chat line arrives while a round report is being sent, then the report reaches the player whole, and the chat line comes before it or after it. |
| S53 | U8 | R64 | unit | Given a goblin hit the listener and another goblin moved, then the line after "Round 5." is about the hit, and the other fighters follow in row order. |
| S54 | U8 | R65, R66 | law | Given any events and any round length, the report never goes over its word budget, every event left out is counted, and events about the listener are cut last. |
| S55 | U8 | R65 | unit | Given a 2 second round and a 6 second round, then the second report may be longer, and neither is under 12 words. |
| S56 | U3 | R67 | unit | Given three reports, then `last` repeats the newest, `last 3` repeats all three oldest first, and `last 50` gives 10 at most. |
| S57 | U3 | R68 | unit | Given a player chooses, then changes their choice, then makes a choice that cannot be made, then each answer is one line, and the last valid choice still stands. |
| S58 | U3 | R69 | unit | Given a fight with prompts on, then the prompt is the same in the middle of a round as at its start, and no output carries a countdown. |
| S59 | U1 | R70 | unit | Given a scene with two groups, then the summary lists rows and counts, `where` lists every fighter with feet, and a round report repeats neither. |
| S60 | U8 | R71 | law | Given any client width from 20 to 120 columns, then no line is longer than the width and every fact is still there. |
| S61 | U8 | R72 | integration | Given a game that replaces a rule and prints its own text without the report builder, when the reader test runs, then it fails and says which message broke which rule. |
| S62 | U8 | R72 | unit | Given an event with no sentence, or one far over the budget, then the builder refuses it with a clear error. |
| S63 | U9 | R73, R75 | unit | Given a spell of 3 ticks started in round 4, then the fighter is busy in rounds 5 to 7, and the effect happens at the end of round 7. |
| S64 | U9 | R75 | unit | Given an action of 0 ticks, then it happens at once as a normal action. |
| S65 | U9 | R76 | law | Given any run of starts, ticks and interrupts (a move, another action, a disconnect, a raised stun, a refused interrupt), a fighter never has two timed actions, and an interrupted one never takes effect. |
| S66 | U9 | R76 | unit | Given a game rule that says a hit interrupts only on a failed roll, then a passed roll leaves the action running and a failed one ends it, and both are told. |
| S67 | U9 | R74, R78 | unit | Given a fighter casting out of a fight who joins one, then the ticks left carry over and count in rounds. When the fight ends, they count in heartbeats. |
| S68 | U9 | R77 | unit | Given a 4 tick action, then the fighter hears the start, "2 of 4" at the middle, and the end, each in one short line. |
| S69 | U9 | R79 | unit | Given a pace floor of 8 seconds, then a 4 tick action still takes 4 rounds. |
| S70 | U9 | R76 | unit | Given the target is destroyed before the end, then the action ends and the caster is told why. |
| S71 | U3 | R84 | unit | Given a pace of 8, 0 and 20, then each is taken. Given 21, -1, 7.5 or the text '8', then each is refused with a reason and nothing is stored. Given an NPC, then it is refused. |
| S72 | U3 | R85 | law | Given a game rule that answers nothing, a string, a truth value, a table, or 0.5 for a fighter's pace, then the fighter sets no pace. |
| S73 | U3 | R86, R87 | law | Given a fighter that goes gone, then it takes the default action each round whatever it chose, and drops out at the end of its third missed round. Given it returns in time, then the count starts again. |
| S74 | U3 | R86, R60 | law | Given a gone fighter with the longest pace, then the floor falls to the next longest, and returns when the fighter does, from the next round. |
| S75 | U3 | R88 | unit | Given a fighter that goes gone, returns, and goes gone again until it drops out, then the others hear the three lines in that order, each once per event, with no name and no number. |
| S76 | U3 | R89 | law | Given a rule that removes the fighter from the hook that asks for its action, then its action does not happen and it is not dropped twice. |
| S77 | U3 | R90 | unit | Given a fighter that chooses false, then the action is false and the default is not asked. Given a default action that answers false, then the action is false. |
| S78 | U3 | R91 | law | Given a round length of 0, -3, 1.5, or a string, then rounds last 1 second, 1 second, 2 seconds, and the fight ends for the string. Given a cap of 0, then there is no floor. |
| S79 | U3 | R92 | law | Given a mode that is not slow, fast or two-speed, then the fight starts slow and never changes speed. |
| S80 | U3 | R93 | unit | Given a fight that ends because nobody is left, because a rule failed, because the game ended it with a word, and because the game gave no word, then the end rule gets "empty", "error", the word, and nothing. |
| S81 | U3 | R94, R55 | unit | Given a fighter already in another fight, then add answers "already here"; given a join rule that ends the fight, then add answers "ended". |
| S82 | U3 | R95 | unit | Given a floor of 1 second, then the message says "1 second"; given 8, then "8 seconds". |
| S83 | U3 | R96 | unit | Given any rule that fails, then the log has one line that names the rule and the encounter. |
| S84 | U3 | R97 | law | Given a game that answers 0, 0.5 or -3 for the quiet rounds, then a fast fight with melee never slows, nobody hears the fight slow and quicken again, and with no melee it slows after one round. |
| S85 | U3 | R98 | unit | Given a fight that was filled and never started, when it is ended, then its fighters are free for another fight, nobody is told, and nothing is counted. |
| S86 | U3 | R99 | unit | Given a round that breaks outside the rules, or runs out of time, then the fight ends with "error", the fighters are free, hear "The fight is over." once, and the log names the encounter. A round that does not break leaves no timer behind. |
| S87 | U3 | R84, R100 | unit | Given the shipped defaults, then the game's cap and the setting's limit are both 20. Given a game that raises both to 60, then a pace of 45 is taken and held. With the default cap it is cut to 20. |
| S88 | U3 | R101 | unit | Given a player with and without a pace, in and out of a fight, then `/pace` reads it, `/pace 8`, `/pace 20`, `/pace 0` and `/pace off` set it, and `21`, `-1`, `7.5` and `abc` are refused with the usage line and store nothing. A pace of 1 says "1 second". The fight's minimum is shown only in a fight and names nobody. |
| S89 | U3 | R102 | law | Given any run of connect, drop, reconnect, second login, quit, fight start and end and time passing, then a character name has at most one object, and at most one connection. A kept character is always in a fight and younger than the limit, or is let go at the next heartbeat. After a return it is present in its fight. |
| S90 | U8 | R63 | unit | Given a round in which nothing happens, then every fighter is sent the report "Round 5. No actions." |
| S91 | U8 | R88, R65 | unit | Given a fighter goes quiet in a round with a full report, then the others hear the presence line at once as its own message, and the report never holds or cuts it. |
| S92 | U7 | R45, R103 | unit | Given a party of Ann (leader, position back), Bo (position front) and Cy (unset), when Bo and Cy start a fight, then Bo stands in front, Cy stands in the formation's row, and Bo leads the group. When Ann joins, then Ann stands in back and leads the group from the end of the round. |

## Open questions

Each one needs the owner's call. They are listed in the order I would ask.

1. ~~Who triggers the speed-up?~~ **Decided:** any melee, by anyone.
   Melee units that rush a caster are realistic and part of the fun. A
   caster's answers are to slow the enemy or to fight as part of a party.
   Not yet decided: whether a lone fighter running away can end the fast
   clock (it can, after 3 quiet rounds, by R21). (U3)
2. ~~Per-encounter setting.~~ **Decided:** authors choose two-speed
   (default), always slow or always fast (R32). (U3)
3. ~~Height.~~ **Decided:** flat in version one, layers planned (R34 to
   R36). Still open: how layers should be described for a player who
   cannot see the map, and how a flyer attacks a ground target. Both wait
   for the layers version. (U1, U4)
4. ~~Non-player fighters.~~ **Decided:** same rules and clock as players,
   no cheating (R37). Authors pick a behaviour (R38). Still open: which
   behaviours ship. (U6)
5. ~~Free actions.~~ **Decided:** none in version one (R40). Players help
   allies by choosing an action that costs their turn, for example covering
   an ally. Which helping actions ship is for the kit. (U3, U6)
6. ~~Fleeing.~~ **Decided:** by moving away (R41). Escape is possible
   but not guaranteed (R42). Still open: whether a fighter who leaves a
   chaser's reach is attacked on the way out, which would be a free action
   (R40 says no). (Edge cases)
7. ~~Pace for readers.~~ **Decided:** the whole fight takes the slowest
   pace any player in it has set (R28, R60), so no player is the reason
   others wait. Still open: the cap on a pace (20 seconds is a guess) and
   what stops a player from setting a long pace to stall a fight against
   other players, whether a fight with only friendly players may allow a
   longer cap, and whether a pace changed in a fight applies at once or at
   the next round (R62 says next). (U3)
8. ~~Reach.~~ **Proposed:** reach is a number per fighter, 5 feet by
   default (R44, R56), so a spear in the middle row is in melee. Still
   open: what happens when reaches differ. The spearman is in melee with a
   goblin 10 feet away, and the goblin is not in melee with the spearman.
   Can the goblin close in with no cost? (U3, U6)
9. **Targets.** What are the right round lengths and map sizes? (the
   assumptions above)
10. **Facing.** Which way does a group face when several hostile groups
    surround it, or none is near? R51 is a first guess. (U7)
11. **Row bands.** How deep is a row, how far apart are rows, and can a
    game set them per map? Defaults for front, middle and back. (U7)
12. **Default hostility.** What is the shipped default when a game says
    nothing, and can hostility change in a fight, for example an ally who
    turns? (U6, U7)
13. **Fights that meet.** When two fights end up on one battlefield, are
    they one encounter? Which clock speed and round does the merged fight
    take? (U3)
14. **Holding the line.** Do bodies that block movement (R58) make a tank
    useful enough, or does the kit add an engagement rule that limits
    movement next to an enemy? (U6)
15. **Who sets the formation.** Only the leader, or each member for their
    own row? What happens when the leader leaves or a group splits? (U7)
16. **Word budget.** Are 3 words per second and a floor of 12 words right?
    Fast-speech users take in more, new listeners less. Test with real
    listeners and set the numbers from that. (U8)
    **Decided for now:** the numbers are data (`doc/lib/report.md`), the
    floor of 12 is fixed, and the report-length setting scales only the
    rate. They still need real listeners.
17. **Shared history.** Should combat reports and the roadmap's channel
    history share one replay buffer, and what is kept across a logout? (U3)
18. **Command names.** Are `report`, `last`, `row` and `where` the right
    words, and how do they sit with the lib's other commands and aliases?
    (U3, U7, U8)
    **Partly decided:** the pace is `/pace`, a slash command with no alias (R101).
    A plain `pace` would be taken for chat. `report` and `last` are slash
    commands too, `/report` and `/last`, for the same reason: a chat line may
    start with either word. `row` and `where` stay open.
19. **Spoken cues.** Should a short cue mark the start of each round, for
    listeners who want one, as a player setting? (U8)
    **Open, not built:** "Round N." already opens every report (R63).
20. **Damage and interrupts.** Does a hit interrupt a cast by default, or only
    when the game says so? Is there a shipped concentration rule? (U9)
21. **Busy and choosing.** While a fighter is busy, can they still choose
    to move or attack at the cost of the cast (R76), and is that one
    confirmation line enough (R68)? (U9, U3)
22. **Faster heartbeat.** Outside fights the tick is 2 seconds and not a
    setting. Do games need a setting for it? (U9)
23. ~~calm_rounds of 0.~~ With 0, a fast fight slows in every round and
    quickens again in the next round that has melee, so it flips every round.
    Should 0 be refused, or mean "never slows"? (U3)
    **Decided:** neither. A number under 1 counts as 1 (R97). It needs no
    new error, and it hides no second way to say "always fast". A flip in
    every round is the worst case for a listener, who hears two lines each
    round.
24. ~~A fight that never started, or that breaks mid-round.~~ Should ending
    an unstarted fight free its fighters? What should happen when a round itself
    fails, for example on the apply time limit, so that the clock does not
    stop with the fighters locked in? (U3)
    **Decided:** yes to both. Ending a fight that is not running frees its
    fighters and says nothing (R98). A round that breaks ends the fight with
    "error" (R99): ending is better than trying again, because a round that
    ran out of time would do so every round. No timer is added (R65).
25. ~~Real disconnects.~~ Presence (R86 to R88) is built and tested.
    **Decided and built (R102):** a disconnect in a fight keeps the character
    and marks it gone. A take-over still makes a new object that is not in
    the old object's fight; that stays open.
26. ~~Large paces.~~ A game that raises the cap above 20 must also change
    the pace setting's own limit (R84), and a very large number is spoken badly.
    Should the limit follow the cap? (U3, U8)
    **Decided:** no. The limit stays 20 and the cap only cuts it (R84). A
    game that wants more changes both (R100). The limit is stored once for a
    player across fights, and a long pace is also a way to stall other
    players (question 7, still open).
