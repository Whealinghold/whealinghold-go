# ADR 0051: Stealth, cover and attention

Status: proposed. Nothing is built. Owner: Andy.

Stealth is not a skill roll. A character hides in a named piece of cover. An
NPC that can be fooled keeps one attention state for each thing it watches:
`unaware`, `curious`, `searching` or `spotted`. A player hears each change in
one short sentence, and can ask for the state at any time. A rogue plays the
guards, not a number: `case` a room, pick a cover spot, make a noise to pull
a guard away, cross the open ground. Lode supplies the state, the gate and
the methods. The game supplies every number, every rogue verb and every
reaction.

Words such as guard, rogue, crates and shadow are example words only. Lode
names none of them (ADR 0027, vocabulary).

## Context

Facts we checked:

- ADR 0050 gives light, sight ranges, `conceal` on a living, `Living:notice()`
  with `Notice.mod`, `Vis.conceal(who, id, n)` and `Vis.unconceal`, the gate
  `Vis.sees`, a `search_bonus` and `Vis.find`. It says an NPC uses
  the same gate. It leaves every rule of stealth to a later ADR.
- ADR 0038 gives an NPC a routine (a list of commands through the normal
  parser and an allow-list `npc_commands`), idle lines, a speech floor
  (`idle_min_gap`) and a room budget (`idle_room_max`). A routine runs only
  while a player is in the area, on the `npc` pulse, one step to a beat, and
  not while the NPC is in an encounter. An NPC with no routine and no idle
  lines does not subscribe to the pulse.
- ADR 0017: an object subscribes to a pulse only while it needs one. A group
  cap may leave an object unticked, and `Pulse.catchup` gives it the ticks it
  missed when a player enters its room.
- ADR 0028: a status stores `ends` and is computed from the clock. The timer
  only tidies up, so a late timer is never wrong.
- ADR 0040: Lode ships no aggression. An NPC that starts a fight is a game
  hook or routine calling `Combat.start`.
- ADR 0045: a skill is one data file with phases. A rogue verb is a skill.
- ADR 0027: a few bounded numbers are allowed as mechanism. Lode stores them
  and shows their band. It never compares one to a stat.
- Speech cannot be glanced at twice (`AGENTS.md`). A stealth game that asks
  a listener to act within a few seconds shuts blind players out.

What an author needs:

- A cover spot in a room, in one line of data, with how well it hides.
- An NPC that reacts in steps, with nothing new to learn: the reaction is a
  list of commands, as a routine is.
- Rogue verbs that are skills, built from a few calls.

What a screen-reader player needs:

- One sentence when a guard's state changes, and none when it does not.
- To be able to ask, at any time, "can they see me?" and get a plain answer.
- No success that depends on acting inside a time window.
- A hidden player and an absent one sound the same to everyone else
  (ADR 0050).

Alternatives we weighed:

- **One `sneak` skill with a roll.** It is a toggle. It asks the player
  nothing, it hides the outcome until it is too late, and it is hard to say
  aloud. We keep the idea that a game may add dice in a gain rule.
- **A noise meter on the player.** A player meter is one more number to
  watch, and it makes each NPC the same. The state belongs to the watcher.
- **Rising by waiting.** A guard that grows suspicious each beat that you
  stand still makes a listener race the clock. Rises here come from events,
  never from time alone. The `step` point fires on the routine's beat, but a
  subject the NPC cannot see rises only by `near`, which stops at
  `near_cap`, so standing still is safe however long it lasts.
- **Detection by a random roll each beat.** Hard to test and impossible to
  plan. Here the same cover gives the same answer until something changes.

## Decision

One module, `lode/util/stealth.lua`, holds the rules. It has no timer of its
own. No driver change. No saved key. No efun.

### Cover

A room may list cover spots. A spot is a place to hide in the room:

    cover = {
      crates = { name = "the crates", conceal = 40, holds = 2 },
      rafters = { name = "the rafters", conceal = 70 },
    }

- `conceal` is a whole number from 1 to 100. While in the spot the
  character has it as the `cover` modifier of ADR 0050 (`Vis.conceal`), so
  it adds to the character's own `conceal`. `holds` is a whole number from
  1, default 1, of characters that fit.
- A spot may itself be concealed (`conceal_spot = n`), and is then known only
  when found (ADR 0050, `search`).
- The room line names the visible spots: "Cover: the crates." It is part of
  `Room:describe`, after the exits line, and in reader mode it is one
  sentence. A spot that the viewer has not found is not listed.
- **Darkness is not a spot.** A viewer whose sight does not cover the room's
  light sees no living at all (ADR 0050, gate step 1). So a dark room hides
  everyone from that viewer with no cover. A lit torch takes it away. Lode
  adds nothing for this.

### A room with no cover

A builder may forget cover, or a room may have none on purpose (a bare cell,
an open plain). Lode says so plainly and helps in two ways. It never guesses
unless the owner turns a fallback on.

- **Plain answer.** In a room with no spot, `hide` says
  `texts.no_cover` ("There is nowhere to hide here."), and `case` says the
  same in place of its cover sentence. Nothing else changes: darkness and
  `search` do not need cover.
- **An area default.** `area.lua` (ADR 0014) may set `cover`, a list of spots
  in the same shape. A room gets the area's spots, and its own `cover` list is
  merged by id over them. A spot set to `false` removes that one, and
  `cover = false` on a room removes them all, so a bare cell says so in one
  word. A builder writes "a market has stalls and a crowd" once, for the
  area.
- **An opt-in fallback.** `stealth.fallback` in config is `false` by default.
  It may be a spot, `{ name = "the shadows", conceal = 20, light_max = 10 }`.
  A room whose merged list is empty, and that does not say `cover = false`,
  then has that one spot while `Vis.light(room)` is at most `light_max`. It is
  worked out when asked. It is the same for every viewer, so it follows the
  gate and stays testable. A room with `cover = false` never gets it.
- **Lint warns, and never errors** (see Tooling and lint): a room where
  forgetting is likely, and a spot that is too good.

### Hiding

- **`hide <spot>`** puts the character in a spot, if the gate allows. It
  calls `Stealth.hide(who, spot)`, which runs
  `Vis.conceal(who, "cover", spot.conceal)` and remembers the spot in
  memory. It takes one action. With one spot and no word, `hide` uses it.
- **Refused** when the spot is full. `Stealth.hide` tests that itself,
  because it is a count, so no override can skip it. It then asks the
  method `who:can_hide(spot)`. The default calls each config function in
  `stealth.hide_rules` (merged by layer, ADR 0027), and the first that
  answers a sentence refuses. Lode ships two, which a game may replace or
  remove by name:
  - `not_in_fight`: not while the character is in a fight;
  - `watched`: not while an NPC in the room, not in an
    encounter, that can see the character (`Vis.sees`) is `searching` or
    `spotted` about it: "They are watching for you." An NPC's number about
    a character is kept after its cover breaks, and decays as usual
    (Attention), so a character who was just spotted cannot hide again at
    once.
  A game adds its own rule for a case such as "not while carrying a lit
  light", or overrides `can_hide`.
- **Leaving cover.** `hide` with another spot is a **crossing** (below). Any
  move out of the room, any attack and any command that a game marks `noisy`
  ends the hide. `unhide` ends it by choice. Each clears the `cover`
  modifier and gives one sentence ("You step out."). A login is never hidden.
  An attack ends the hide in the `apply` of `living_attack` (ADR 0040):
  `from_hiding` and the target's attention state are read before the event
  and passed in `data`, and `sees` and `seen` are worked out in `base`
  (ADR 0052), so all of them describe the moment before the hide ends.
- **Words are data** (ADR 0027): `hide`, `unhide`, `stealth` and `case` are
  `texts.verbs.<name>` in `game/config/stealth.lua`. A game renames one, or
  sets it to `false` to ship no verb and write its own command. This needs
  the `Cmd` change named in ADR 0050's Consequences.
- **Others do not hear a hidden character move.** No "X hides" line is sent
  to anyone else. It would tell a listener that X is there (ADR 0050).
- A hidden character is not saved. The modifier and the spot are in memory.

### Attention

An NPC keeps, for each **subject** it watches, a whole number from 0 to 100
and the second of its last change. A subject is a character (`who:<name>`) or
a cover spot in the same room (`spot:<id>`). At most `stealth.track_cap`
(default 8) subjects are kept for one NPC. The oldest and lowest go first.

Bands name stretches of the number, in `game/config/stealth.lua`, merged by id
like ADR 0050's bands:

    bands = {
      { id = "unaware",   from = 0,   say = nil },
      { id = "curious",   from = 25,  say = "{npc} glances your way." },
      { id = "searching", from = 60,  say = "{npc} starts to search." },
      { id = "spotted",   from = 100, say = "{npc} spots you." },
    }

- The four ids are the only ones Lode reads. An author renames the `say`
  text, moves an edge, or drops `curious`. The first band must be 0 and the
  last must be 100. `spotted` is always the top.
- **The state is computed.** The number stores `n` and `at`. The value now is
  `n` less `stealth.decay` points for each second past
  `stealth.decay_after` since `at`, at least 0. Nothing ticks to lower it, as
  a status never ticks to end (ADR 0028). The `npc` pulse only says the
  "loses interest" sentence when it passes (below), and a missed tick is made
  up by `Pulse.catchup` (ADR 0017).
- **A number outlives the cover.** The causes below test only a concealed
  subject, but a number already held about a character is kept when the
  character's cover breaks, and decays as above. That is what lets the
  `watched` refusal (Hiding) apply to a character in plain view.
- **Only an NPC that has something to watch holds a number.** An NPC with no
  entries does not subscribe to any pulse. It subscribes while it holds a
  number above 0, and leaves when the last one reaches 0.
- A `spot:` entry lets a noise draw a guard to a place, not to a person.
  That is what makes a distraction work.

### What raises it

Attention rises only at **event points**, never because time passed:

| Point | When |
|-------|------|
| `arrive` | the NPC or the subject enters the room |
| `step` | an NPC finishes a routine step in a room with a subject |
| `act` | a hidden character acts (a command marked `noisy`) |
| `cross` | a hidden character moves between two cover spots |
| `noise` | a game or skill calls `Stealth.noise(...)` |

At each point, for each NPC in the room that is not in an encounter and for
each concealed subject, Lode works out one **cause**:

1. The NPC can see the subject (`Vis.sees(npc, who)`, ADR 0050; a
   `searching` NPC has the `search_bonus` in its `notice()`, below): the
   cause is `seen`. By default **it raises the number to the `searching`
   edge, or to `spotted` if it is already at or above `searching`.** So a
   first sighting is a sentence and a chance to act. A second sighting is
   the end. This is the rule `escalate` in the config list
   `stealth.gain_rules` (see "One write"): it sets the amount and nothing
   else. A game that wants one sighting to be the end, or three, replaces
   it by name.
2. The NPC cannot see the subject, but the subject's `conceal` is within
   `stealth.near` (default 15) of the NPC's `notice()`: the cause is `near`.
   It raises the number by `stealth.gain.near`, and never past
   `stealth.near_cap` (default 40, above the `curious` edge and below the
   `searching` edge, so a near miss alone makes a guard curious and never
   more). A guard can glance. It cannot be worn down by a listener who stays
   still, because a rise needs an event point.
3. Otherwise nothing.

- A `cross` adds `stealth.gain.cross` (default 20) on top, to each NPC that
  is `curious` or above and can see the room. A `noisy` act adds
  `stealth.gain.act`. The amounts are config, not Lode's opinion.
- `Stealth.noise(room, amount, cause, opts)` raises every NPC in the room by
  `amount` (a `deaf` NPC, ADR 0052, is skipped; a `blind` one gets no `seen`
  or `near` cause, because the gate hides everything from it), about the
  subject `opts.who`, or about the spot `opts.spot`. It
  is the one call a game uses for "a coin rings on the floor".
- **One write.** Every rise goes through `Stealth.gain` (see "Methods,
  not events"). A gain rule changes the amount. A game that wants dice
  writes one there.
- **`notice` is a number, not a roll.** `seen` is yes or no from two whole
  numbers. So the same cover gives the same answer, and `case` can tell the
  player the answer before they commit.

### What a state does

- **A note on what Lode does not do.** Lode ships no aggression and no chase
  (ADR 0040). It sets the state, says the sentence and runs the reaction the
  author wrote.
- **`curious`.** The NPC's idle lines are silent while it is curious or above
  (it is listening). Its routine goes on.
- **`searching`.** The NPC gets `Notice.mod(npc, "alert", search_bonus)`
  (ADR 0050), so its cover test is harder. It goes to the subject's last
  spot if the subject is a spot, and checks it. Its routine **pauses**.
- **`spotted`.** If the subject is a character, its cover is broken
  (`Stealth.break`, reason `spotted`), `Vis.unconceal` runs, and the
  character is told in one sentence. The NPC's routine pauses. The reaction
  runs.
- **Going back.** When the number falls below `searching`, the `alert`
  modifier is removed and the routine **resumes at the step where it
  paused**. When it reaches 0 the NPC says nothing, and the player hears one
  sentence ("The guard seems to relax."), once.

### The reaction is a list of commands

An NPC, or a behaviour pack (ADR 0038), may set `on_attention`:

    on_attention = {
      curious   = { "say Hm?" },
      searching = { "say Who's there?" },
      spotted   = { "say Guards!", "north" },
    }

- A step is a command string, as in a routine. It runs through the same
  parser and the same allow-list `npc_commands` (ADR 0038, N10). **No new
  verb is added for an NPC.** A game that wants a fight adds a verb to its
  allow-list, or a step hook that calls `Combat.start`.
- The steps run once per change, on the `npc` pulse, one to a beat, and are
  abandoned if the state changes again. They share the speech floor and the
  room budget of ADR 0038 with idle lines and routine speech. A step inside
  the gap is skipped and counted, as in that ADR.
- A step that fails is skipped and counted. No reaction means none. A pack
  gives a default reaction for many NPCs. The NPC's own entry wins.
- **`on_attention` may be a function** `(npc, subject, from, to)` in place
  of the table. It is then the NPC's own method for the reaction, called
  with `Hooks.notify` (`lode/util/hooks.lua`), so a class or a file can
  react in code. The default method runs the steps of the table.

### What the player hears

- **One sentence for each change of state,** from the band's `say`. It is
  sent only to a player whose subject the NPC is watching, and it is
  coalesced: two guards that grow curious on the same event are "The guard
  and the dog glance your way." A rise that skips a state (the `seen` cause)
  says the new state only.
- **A fall** is one sentence when the state drops below `searching` and one
  when it reaches `unaware`. A fall from `curious` to `unaware` is silent.
- No timer text. No sentence says how long anything will last.
- **Bystanders hear nothing** about attention. They would learn that someone
  is hidden.
- **`stealth`** is a command that answers now, in short sentences, one for
  each NPC in the room that holds a number about the character or can see
  the character: "You are hidden in the crates. The guard can't see you. The
  dog is curious." With nothing hidden it says "You are not hidden." The same
  answer in reader mode and on screen.

### Casing a room

- **`case`** is a command. It takes one action and uses no timer. It tells
  the player, as short sentences:
  1. The cover spots of the room that the character could notice or find
     (`conceal_spot <= notice() + search_bonus`), and how many each holds.
  2. Each hidden exit or item that a `search` would find (ADR 0050). It makes
     the same finds as a `search`, through `Vis.find` (ADR 0050).
  3. For each NPC, **one** sentence. It has the NPC's name, then what it does
     if it can be read from its data: for a routine, the directions it
     walks, in order, and how long it waits, rounded to a word ("about a
     minute"). It then says whether the NPC can see in the room's light
     (`Vis.outcome(npc, room)`, ADR 0050), as "it can't see well here".
  4. How the room's cover compares to each NPC's `notice()`: "The crates
     would hide you from the dog, not from the guard."
- The routine is read, not run. `case` reads `routine` as data: the direction
  steps and the `wait` values. A routine that the builder wants kept secret
  sets `casing = false`. A builder may set `casing = "text"` for the sentence.
  At most `stealth.case_max` (default 6) NPCs are described.
- Item 4 is the **one place the answer is given before the act.** It uses
  the same function as the gate, so it cannot disagree with it.
- A game may add to `case`: a thief's kit may add the weak point of a lock.
  `case` calls each config function in `stealth.case_lines` (merged by
  layer), and each may add a line.

### Crossing

Moving from one spot to another in a room is a **crossing**. By default,
for that one action the character is not concealed: `Stealth.cross(who,
spot)` runs the `cross` point with the cover removed, then puts the new
spot in place, so each guard that can see the character's open ground gets
its chance. A crossing is the risk of moving through a watched room. The
`case` sentence for an NPC that can see the open ground says so ("It can
see the floor."). `Stealth.cross` asks the method `who:crossing_open(from,
to)`, whose default answers the config function `stealth.cross_open`
(Lode's answers true). It removes the cover for the point only when the
answer is true. A game with covered walkways replaces the function or
overrides the method. The full-spot test of `Stealth.hide` holds for the
new spot.

### Rogue verbs are skills

Lode ships no rogue skill. The primitives are the calls below, and a skill
(ADR 0045) calls them from a function in its effects:

| Call | Does |
|------|------|
| `Stealth.noise(room, amount, cause, opts)` | raise attention about a person or a spot |
| `Stealth.lower(npc, subject, amount)` | calm one NPC (a lullaby, a bribe) |
| `Stealth.break(who, reason)` | end a hide, and say so (a write: call it from an `apply`, an `after` hook or a command, never from `base`, `modify` or `cap`) |
| `Stealth.state(npc, subject)` | the band id now, for a hook |

A fantasy kit may ship samples, in its own files and in its own words: a
`distract` that rings a noise at another spot, a `snuff` that calls
`Vis.set_lit(light, false)` (ADR 0050), a `backstab` that reads
`data.from_hiding` and the guard's state, a `vanish` that calls
`Stealth.break` on its own cost. They are samples. A game writes its own.

An attack from hiding sets `data.from_hiding = true` (and
`data.target_attention`, the state of the target's attention) on
`living_attack` (ADR 0040). Both are read before the event, while the
attacker is still hidden, and the hide ends in that event's `apply`
(Hiding). A `modify` hook can grant a bonus. Lode grants none.

### Methods, not events

Stealth adds no event kind. Each rule here is decided by one object (the
NPC that watches, the character that hides), so it is a method with config
functions (ADR 0020, "What earns a kind", and the list in ADR 0027).

| Call | Asks | Writes |
|------|------|--------|
| `Stealth.gain(npc, subject, cause, amount)` | `npc:attention_amount(subject, cause, amount)`; the default runs `stealth.gain_rules` (`escalate`) | the NPC's number |
| `Stealth.lower(npc, subject, amount)` | nothing | the NPC's number |
| `Stealth.hide(who, spot)` | the full-spot test, then `who:can_hide(spot)` (`not_in_fight`, `watched`) | `Vis.conceal` and the spot |
| `Stealth.cross(who, spot)` | the full-spot test, then `who:crossing_open(from, to)` (`cross_open`) | the spot, and the cover for the point |
| `Stealth.break(who, reason)` | nothing: it cannot be refused | `Vis.unconceal` and the spot |

- `Stealth.gain` and `Stealth.lower` are the one write of the number.
  Nothing else writes it. They clamp it to 0 to 100, so no rule or
  override can push it out. A gain rule may change the amount or answer 0
  (a drunk guard). A deaf guard is already skipped by `Stealth.noise`. A
  change of band then says the band's sentence and runs the reaction.
- `Stealth.hide`, `Stealth.cross` and `Stealth.break` are the one write of
  the hide. The full-spot test is in them, not in a rule, so no override
  skips it. A `break` cannot be refused, as an expiry cannot in ADR 0028.
- **The notice.** After each write of the hide, Lode sends the notice
  `stealth_change` (`Events.notify`, ADR 0020) with `who`, `change`
  (`hide`, `cross` or `break`), `reason` and `spot`. It is for a game: an
  XP point for a clean run, a penalty, a quest step. Lode ships no
  subscriber.

### Party

Each character has their own state. Nothing is shared. A party member is not
hidden because another is. ADR 0033 is not changed.

### Configuration

`game/config/stealth.lua` over Lode's defaults, each kit, then the game:

    return {
      bands = { ... },                    -- see Attention
      near = 15,
      near_cap = 40,
      decay = 1,                          -- points a second
      decay_after = 10,                   -- seconds of calm first
      gain = { near = 8, cross = 20, act = 10 },
      track_cap = 8,
      case_max = 6,
      fallback = false,                   -- or { name, conceal, light_max }
      texts = {
        hide = "You hide in {spot}.",
        unhide = "You step out.",
        refused = "They are watching for you.",
        no_cover = "There is nowhere to hide here.",
        calm = "{npc} seems to relax.",
        plain = "You are not hidden.",
        verbs = { hide = "hide", unhide = "unhide",
                  stealth = "stealth", case = "case" },  -- false: no verb
      },
    }

### Persistence

Nothing is saved. Cover, the spot and every attention number are in memory. A
reset clears the NPCs' tables: no reset runs with a player inside (ADR 0038),
so no player sees the loss. A logout ends a hide. A player restored after a
crash is not hidden.

### Tooling and lint

`Lint.register("stealth", fn)` reports:

- a `cover` with `conceal` not whole or out of 1 to 100, a `holds` below 1,
  or two spots with one id in a room;
- a `bands` list that does not start at 0, end at 100, is not ascending, or
  lacks one of the four ids (an error);
- `near_cap` at or above the `searching` edge, or at or below the `curious`
  edge (an error), and a `near` of 0;
- an `on_attention` key that is not a band id, or a step whose verb is not in
  `npc_commands` (an error, as for a routine);
- a cover spot that no species' `notice() + search_bonus` reaches and that is
  not concealed (a warning: nobody can hide there and be found, so check it
  is meant). The same check runs on an area default and on `fallback`;
- **a room that may have forgotten cover** (a warning, never an error): after
  the merge it has no spot, does not say `cover = false`, and either holds an
  NPC with `on_attention` or a routine, or is in an area where no room has
  any spot. A bare cell says `cover = false` and is not reported;
- a `fallback` whose `conceal` is not whole or is outside 1 to 100;
- a room that says `cover = false` in an area that has cover (a note, not a
  warning: it may be a cell in a castle);
- a `routine` with `casing = false` and no `on_attention` (a warning: a
  guard that never reacts);
- a `noisy` command id that does not exist.

### Metrics

One name, `stealth{event}` (ADR 0027), with a fixed `event` label: `hide`,
`break`, `curious`, `searching`, `spotted`, `case` and `track_cap`. Seven
values. No room, NPC, subject or spot id is a label.

## Consequences

- No driver change. The work is `lode/util/stealth.lua` (the gate test, the
  causes, the bands and the computed decay), the `hide`, `unhide`, `stealth`
  and `case` commands, `cover` in the room and area schema (ADR 0014 gains
  one line: `std` reads `cover` from an area, as it reads `reset`),
  `on_attention` and
  `casing` on an NPC and a pack, a `noisy` mark on a command, the methods
  and config lists of "Methods, not events", the notice `stealth_change`,
  the lint, a guide `doc/lib/stealth.md` and a builder help topic.
- **Compatible with routines.** ADR 0038's rules hold: a routine runs only
  with a player in the area, on the `npc` pulse, and not in an encounter. A
  routine is a list of commands through the same allow-list, and a reaction
  is the same. Attention adds two behaviours to a routine, pause at
  `searching` and resume at the same step, and silent idle lines while
  `curious`. Speech from a reaction shares the speech floor and the room
  budget of ADR 0038, so five guards never speak at once.
- **Compatible with the pulse.** An NPC subscribes only while it holds a
  number. The group cap of ADR 0017 may leave one unticked: the decay is
  computed, so a late tick changes nothing but when the sentence comes, and
  `Pulse.catchup` says it when a player enters the room.
- **Compatible with ADR 0050.** Hiding is `Vis.conceal`. Searching is
  `Notice.mod`. Every test of "can it see" is `Vis.sees`. No second gate.
  `case` reuses `search` and `Vis.find`.
- **Contracts change first** (`AGENTS.md`). `doc/lib/npc.md` holds the NPC
  side (N18, N19). Cover, attention and the rest are in `doc/lib/vis.md`
  (proposed). `cover` moves into `doc/lib/areas.md`,
  `doc/contracts/object-model.md`, `doc/lib/objects.md` and
  `lib/lode/help/builder/` when it is built.
- **Other ADRs are amended.** ADR 0038: attention and the routine (item 15).
  ADR 0014: an area may set `cover`. ADR 0050: the stealth seam points here.
  ADR 0027:
  the vocabulary (`cover`, `attention`), the quantity list, the metric name
  and the build order. ADR 0040: a fight from hiding (`data.from_hiding`
  and `data.target_attention` on `living_attack`, and the hide ends in its
  `apply`). `doc/lib/commands.md` and `Cmd`: shipped verbs take their word
  from `texts` (ADR 0050, Consequences).
- **Soft dependencies.** Cover, the bands and the gate need ADR 0050 only.
  The notice needs ADR 0020. The reactions need ADR 0038. A timed lure or a
  skill needs ADR 0045. A law runs with each absent.
- Needs a lexlegis law with a model of rooms with cover, NPCs with ranges and
  routines, and characters that hide: each cause at each edge of `notice`
  and `conceal`; `near_cap` that a long wait never passes; the same cover
  giving the same answer twice; `seen` going to `searching` first and to
  `spotted` second; the computed decay at and after `decay_after`; the
  `alert` modifier added and removed; a routine paused at `searching` and
  resumed at the same step; a reaction that respects the speech floor and
  the room budget; one sentence for each change and none for a change inside
  one band; coalescing of two NPCs; no sentence to a bystander; `hide`
  refused when full, when watched (also just after a cover broke), and in a
  fight, and allowed once each default is removed; a crossing that opens the
  character for exactly one point, and not at all with `cross_open` off;
  `escalate` replaced by a game rule; a gain rule and an override that
  cannot push the number past 100 or fill a full spot; an attack from
  hiding whose
  `from_hiding` and `seen` describe the moment before the hide ends;
 a spot that is full; `case` that agrees
  with the gate; a noise that pulls an NPC to a spot; the `track_cap`; and a
  reset that clears the tables; a room with no cover that says so and still
  lets `search` work; an area default merged with a room's own list, a spot
  removed by `false`, and `cover = false` that also blocks the fallback; and
  a fallback that appears only at or below `light_max`. It runs with no kit,
  with the fantasy kit
  and with the cyber test kit. It is checked with mutation tests through
  `scripts/capped` (`AGENTS.md`).
- Accessibility: one sentence for each change, coalesced. The player can ask
  the state at any time. A rise never comes from waiting, so no play depends
  on a time window. `case` gives the answer before the act. A hidden
  character and an absent one sound the same to others. No colour, no timer
  text and no output that depends on being redrawn.

## Not decided here

- **Party stealth.** One lookout who warns the others, or one state for the
  whole party. Each character has their own state for now (ADR 0033).
- **NPCs that hide.** An NPC may have `conceal` (ADR 0050), so an ambusher
  is possible. Its reveal and its rules for a player `notice()` are the
  game's.
- **Sound that crosses rooms.** `noise` is in one room. A guard that goes to
  look in the next room is a game step.
- **Tracking.** Following a hidden character by signs, and leaving a trail.
- **Pickpocketing and theft.** ADR 0035 has a capped theft core. Whether a
  theft reads the attention state is a game's, through `Stealth.state`
  and `Stealth.gain`.
- **Disguise.** Passing as a guard is a `can_see` rule (ADR 0050), not an
  attention state.
- **Faction memory.** A guard that remembers a face across days. Attention is
  in memory, and it resets with the area.
- **A `noisy` list.** Which commands are noisy is the game's. Lode marks
  none.
