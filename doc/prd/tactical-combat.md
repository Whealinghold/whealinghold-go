# Tactical combat PRD

Status: draft 11 · Owner: Andy · Last updated: 2026-12-31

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
  command. A fighter who ends a round more than 5 feet from every opponent is
  out of melee (R44). **[decided]**
- R42. How far a fighter moves in one action is set by the game's rules and
  can differ between fighters. A chaser who moves as far as the fleeing
  fighter keeps up. Escape therefore depends on speed, terrain, obstacles,
  line of sight and slowing effects, not on the round length. **[decided]**
- R43. The round length never changes how far anyone can move in one
  action. **[decided]**
- R44. A fighter is **in melee** when it is within 5 feet of an opponent.
  **[decided]** Whether a weapon or a creature can have a longer reach is
  open (see Open questions).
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
- R28. A player can set a slower pace for themselves, as a player setting.
  The round then waits for that player to act, up to a limit of about 10
  seconds. **[decided]** (the setting and the wait) **[assumption]** (the
  limit)
- R29. A round always lasts its full length (R19, R20). Everyone's action
  happens at its end, so a fighter who is ready early waits. A round waiting
  on a slow-pace player (R28) is extended until that player acts or the limit
  is reached, and a player who has not acted by then holds position (R23).
  **[decided]**
- R30. A player who is waited for does not get more actions than anyone
  else: one action per round (R18). **[decided]**
- R31. Other players are told, in a short message, when a round is waiting
  on someone, but not who or why. **[assumption]**
- R32. An author can set the clock for an encounter to one of three modes:
  two-speed (the default, R19 to R21), always slow, or always fast. In
  always slow and always fast, melee never changes the round length.
  **[decided]**
- R33. A player's own pace setting (R28) applies in every mode.
  **[decided]**

**Opting in**

- R25. A game with no battle map behaves exactly as it does today.
- R26. An author can switch the feature on for a whole game, for one area or
  for one encounter.
- R27. An author can use the shipped rules, replace any of them, or supply
  only a battlefield and write the rest.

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
  speed switches, how often a round waits on a slow-pace player, and how
  often a fight ends by error, as counts over time.

### Rollout and release safety

- Off by default. A game that does nothing is unchanged. **[decided]**
- Ships as an optional part of Lode, so a game can leave it out.
  **[decided]**
- Needs a short beta with screen-reader players before it is called done,
  as the roadmap already asks of accessibility work.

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
  after a few rounds. **[assumption]**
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
- Round reports are short in fast rounds. Detail waits behind a command.
- Direction style, map on or off, report length and round pace (R28) are
  player settings.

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
| U1 Battlefield and text view | See where everyone is, in words | R1-R3, R5-R12, R34-R36 | none | Medium: wording must hold up for readers |
| U2 Moving and ranged attacks | Position, range, line of sight, cover | R4, R13-R15, R41-R43 | U1 | Medium: fairness of cover |
| U3 Two-speed clock | Slow rounds that quicken in melee | R18-R24, R28-R33, R40, R44 | U1 | **High:** the central new idea; may feel unfair or hectic |
| U4 Area of effect | Bursts, lines, cones that respect terrain | R16-R17 | U1, U2 | Medium |
| U5 ASCII map | A drawn view of the same facts | R11 | U1 | Low |
| U6 Reference rules kit | Ready-made rules and monster behaviours authors can use | R25-R27, R37-R39 | U2, U3 | Medium: must stay genre-neutral |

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
| S18 | U3 | R28, R29, R30 | law | Given one player with a slower pace and an encounter in fast rounds, then rounds last until that player acts or the limit passes, and every fighter still acts once per round. |
| S19 | U3 | R31 | unit | Given a round waiting on a slow-pace player, then others see that the round is waiting, and not the player's name. |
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
| S34 | U3 | R33 | unit | Given an encounter set to always slow, then a player's own slower pace still applies. |
| S35 | U1 | R35 | unit | Given the direction words players use in version one, then a list of them is kept, and a test fails if a later version removes or renames one. |
| S36 | U3 | R44 | unit | Given two opponents 5 feet apart, then both are in melee and the next round is short. Given them 6 feet apart, then neither is in melee. |
| S37 | U3 | R29 | unit | Given every fighter has chosen an action 2 seconds into a 6 second round, then the round still ends at 6 seconds and all actions happen then. |
| S38 | U1-U3 | R5, R18-R21, R22, R44 | e2e | Given an archer 30 feet away and a tank, when the tank closes to melee and later the fight ends, then the archer and the tank act once per round throughout, both are told the fight quickens and later slows, and a reader-mode player gets every report as text. |
| S15 | U3 | R22 | unit | Given a player joins mid-fight, then they get the opening summary and act from the next round. |
| S16 | U6 | R26, R27 | unit | Given a game that turns the feature on for one area only, then fights elsewhere are unchanged, and an author can replace one rule without touching the rest. |
| S17 | U3 | R18 | integration | Given a game rule that fails during a fight, then the fight ends, every fighter is told and none is stuck. |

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
   behaviours ship, and how monsters behave at the slower pace of a player
   who set one (R28). (U6)
5. ~~Free actions.~~ **Decided:** none in version one (R40). Players help
   allies by choosing an action that costs their turn, for example covering
   an ally. Which helping actions ship is for the kit. (U3, U6)
6. ~~Fleeing.~~ **Decided:** by moving away (R41). Escape is possible
   but not guaranteed (R42). Still open: whether a fighter who leaves a
   chaser's reach is attacked on the way out, which would be a free action
   (R40 says no). (Edge cases)
7. ~~Pace for readers.~~ **Decided:** each player can set a slower pace,
   and the encounter waits for them up to a limit (R28 to R30). Still open:
   the limit itself, whether it can be longer for a fight with only
   friendly players, and what the other players feel when a round keeps
   waiting (a fast fight that stalls is a cost to them). (U3)
8. **Reach.** Melee is 5 feet (R44). Should some weapons or creatures
   have a longer reach (a spear, a giant), and does that make them in melee
   from further away? (U3, U6)
9. **Targets.** What are the right round lengths and map sizes? (the
   assumptions above)
