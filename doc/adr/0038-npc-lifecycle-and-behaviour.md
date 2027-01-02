# ADR 0038: NPC spawn, reset and behaviour

Status: proposed. Nothing is built. Owner: Andy.

The rules and field lists are in `doc/lib/npc.md`. This ADR holds the
reasons. Its companion is ADR 0039 (loadout, loot points, drops, corpses).

## Context

Today a room may list `spawn = {{ "path", max = n }}` and a `reset` in
seconds. The builder guide says NPCs come back "at each reset". The
`reset_room` command and the NPC `on_tick` hook are not built, and `talk`
lines are said only when a player arrives. An NPC has no routine, no idle
lines and no way to pick a skill in a fight.

The owner decided:

- A builder says which NPC, how many and at what chance, in a room. A reset
  makes them.
- An area has a flag for how often it resets. An area reset resets its
  rooms. **An area never resets while a player is in any of its rooms.**
- Nothing respawns by itself. A builder who needs a monster back scripts it.
- Builders can give an NPC a simple script, idle lines and battle lines.
- The mud owner defines **behaviour packs**, which hold combat skills. A
  builder adds a pack with one line. An NPC knows when to use a skill and
  uses it.

Facts we checked:

- ADR 0014: an area is a directory with an optional `area.lua`. `std` stores
  its fields and never reads them. A `reset` field is the first one that
  `std` must read. It is a number of seconds, so it does not break the rule
  that `std` owns no game quantity.
- ADR 0017: pulses, groups and a cap for the `npc` group exist so that a big
  world does not tick every NPC. An NPC subscribes only while it needs to.
- ADR 0045 defines skills: the skill file, `use_skill` and `can_use_skill`.
  This ADR defines no skill. A pack names skill ids and says how the NPC
  prefers them.
- `encounter.md`: `Enc:choose(f, action)` is the raw way for an NPC to pick an
  action, and it asks no hook.
- ADR 0034 left open whether a walking NPC opens doors.

## Decision

### Spawn and reset

1. **One trigger.** A room is filled when its area resets and when it first
   loads. Nothing else spawns. This is the owner's rule, and it makes the
   world easy to reason about: what is in a room follows from its file and
   the last reset.
2. **`count` and `chance`.** `count` is how many should be there. `chance` is
   rolled for each missing slot. An entry that made a thing counts it while
   it lives, wherever it walked. So a reset tops up and never doubles.
   (`max` is kept as an old name.)
3. **The reset is lazy.** No timer runs. When a player walks into an area that
   is empty and due, the area resets first, then the player arrives. This
   costs nothing for an empty area and gives the player fresh rooms, and the
   room never changes under them. We chose it over a timer because a timer
   must check for players anyway, and then it wakes up to do nothing.
4. **The guard is in `Area.reset`.** Every caller goes through it, so
   "never with a player inside" cannot be skipped by a hook. A linkdead
   player counts, because the body is still in the room.
5. **The price.** In an area that is never empty, nothing refills. A busy
   starter town stays as it is. We accept this because it is the owner's
   rule, and a game that wants more writes a hook. We did not add an
   "unless" flag. We would have to guess what "safe" means.
6. **Corpses are cleared by a reset,** so they do not pile up in rooms that
   players leave.

### Behaviour

7. **A routine is a short list of commands.** It is not a script language.
   Each step is a command string. It runs through the normal parser, with an
   allow-list, so it can do nothing a player cannot. A builder writes what a
   player would type. This fits ADR 0007 ("close to boilerplate"). We chose
   it over a small state machine because it needs no new vocabulary.
8. **It runs only where a player is.** A routine or idle line runs only
   while a player is in the area, on the `npc` pulse that this ADR adds to the
   defaults of ADR 0017. A world of
   ten thousand NPCs costs nothing where nobody is. No catch-up is needed,
   because nobody saw the gap.
9. **Idle lines have a floor.** `idle_min_gap` stops a builder from making an
   NPC that talks every second. This is an accessibility rule more than a
   cost rule: a listener cannot skip a line. An idle line or routine step
   that says something goes through `Comm.say` (ADR 0053), so voices and
   deafness apply, and this floor still decides whether it may speak.
10. **Battle lines are flavour and cut first.** They go through the round
    report as low-priority events. They hold no fact.
11. **Behaviour packs are files the mud owner writes,** merged by id like
    other overrides. A builder writes `behaviours = { "caster" }`.
12. **Skills are picked by tag and intent.** A pack lists the skills an NPC
    has. Their tags (`heal`, `damage`, `flee`) are in each skill's file (ADR
    0045), not in the pack. Each round the NPC asks `intents(f)` for a
    ranked list of tags. Lode takes the first intent that has a usable skill.
    The intents `attack` and `flee` also name the built-in actions of ADR
    0040, when no pack skill matches them. When no intent matches, the NPC
    attacks (ADR 0040, "An NPC's turn"), so an NPC with no pack still fights
    back. The choice is answered from the combat class's `default_action`.
    Lode holds the matching. The game holds the meaning: which intent fits
    which situation, and what a skill does. The default `intents` answers
    `{ "damage" }`. This follows `conventions.md`: `std` owns the
    relationship (a skill has tags, a pack has skills) and the game owns
    quantities (how hurt is too hurt).
13. **Lode defines no skill.** A pack names skill ids. ADR 0045's
    `use_skill(id, target)` runs one, and a game may override it. A pack id
    that names no skill is an error in `check-game`. A pack may set
    `retry`, how many rounds this NPC waits before it tries that skill
    again. It is a choice rule of the pack, not a cooldown of the skill
    (ADR 0045 owns cooldowns).
14. **Amendment (ADR 0050): an NPC uses the sight gate.** A routine or a
    fight asks `Vis.sees(npc, who)`, so an NPC whose sight range does not
    cover the room does not notice who is there. What it does about that is
    this ADR's.
15. **Amendment (ADR 0051): attention and routines.** An NPC may hold an
    attention state about a hidden character. At `searching` its routine
    pauses and resumes at the same step, and idle lines are silent from
    `curious`. `on_attention` is a list of commands under N10 and the same
    allow-list. Its speech shares `idle_min_gap` and `idle_room_max`.
16. **Amendment (ADR 0055): an NPC takes only what it wants.** An NPC may
    have `wants`, a list of items it accepts, for hand-in to quests. With
    none, or with no match, it refuses a give and nothing moves.

## Consequences

- **Lib only.** No driver change. No saved key. No efun.
- `Area` gains a reset time, a count of players inside and `reset()`. It is
  the first `std` code to read an area field, so ADR 0014's "never read"
  becomes "read only `reset`". ADR 0014 gets a line for that.
- A spawn entry gets identity (which entry made this thing). It is a field on
  the made thing (room id and entry number), not a table in the room, so a
  room that is destructed and loaded again still finds the NPCs it made. It
  is in memory only. A reset never counts a thing whose entry is gone from
  the file.
- The builder guide gains fields. The `reset` field of a room is replaced by
  the area's. A room that still sets it is an error in `check-game`, with a
  hint to move it.
- A burst: an area with hundreds of entries resets in one apply. The reset
  makes things in slices of 50 per apply (`call_out(0)`), as a cap on the
  eval cost, and the player arrives after the last slice. **Not verified:**
  the cost of a slice. Measure it before you fix the number.
- Tests: the guard (a player in a far room blocks the reset); a reset tops up
  and never doubles; a dead NPC returns only at a reset; a linkdead player
  blocks; chance 0 and 100; the allow-list refuses `shutdown`; idle gap
  floor; intent order and `retry`; an NPC with no pack attacks; a pack that
  names a missing skill.
  Mutation tests run through `scripts/capped` in a capped container.

## Not decided here

- **Skills that need a body part.** ADR 0041 adds `needs_slot` to a skill
  file (ADR 0045).
- **Doors and routines.** May a walking NPC open a door? The allow-list has
  `open`, so a routine can, but whether a locked door refuses an NPC without
  a key is ADR 0034's.
- **Wounds across resets.** A living NPC keeps its hurt. Whether a reset
  heals it is a game hook (`on_reset`), and Lode ships none.
- **Proactive refill of an empty area** by a timer.
- **Wandering NPCs that leave the area** and what they count as.
- **Groups of NPCs** that follow a leader or share a target.
- **Dialogue,** including model-backed dialogue (`lib/llm.md`).
