# ADR 0032: Quests and the quest helper

Status: proposed. Nothing is built. Owner: Andy.

## Context

We want quests in two roles. The first is **onboarding**: a new player is
given quests, and a helper tells them the exact command to type, step by
step. The second is **epic quests** later in the game: branches, optional
steps and parallel goals, with no helper. One system must serve both.

Facts we checked:

- A quest is policy and content, not mechanism. It goes in a lib daemon on the
  game loop, as maps do (ADR 0031). The driver is not involved. `std` holds no
  rules of play (`doc/lib/conventions.md`), so rewards are hooks, not quest
  code.
- **Nothing it stands on is built.** The event pipeline (ADR 0020), `chardoc`
  and `Characters` (ADR 0027), the needs grammar (ADR 0029) and room ids and
  `Map` (ADR 0031) are all proposed. `lode/util/hooks.lua` (`ask`, `notify`)
  exists today.
- ADR 0029 owns one grammar, the **needs text**, with terms that systems
  register (`Needs.resolver`). Its terms are measures, `effect:`, `status:`
  and `tag:`. A quest needs to ask "is the player in this room", "is that
  quest done", "is that quest step open now", "has the player run this
  command" and "has the player set this preference". It can do that with
  five more terms and no second grammar.
- **Onboarding steps are mostly of that kind** ("type `look`", "turn on
  `/brief`"). If only a hook could finish them, an author would need Lua for a
  tutorial. So the terms below are part of this ADR.
- ADR 0031 gives stable room ids, twelve directions, named links and a layout.
  It lists "a text route helper" under "Not decided". This ADR decides it.
  ADR 0031's fog rule covers what a **map message** may hold.
- **Quests may point at places the player has not seen.** That is how a quest
  encourages exploration. So the helper may route through unknown rooms, and
  the fog rule of ADR 0031 does not stop it. It must not reveal more than the
  quest intends.
- **Scope.** Repeatable quests and party quests are in. Timed quests (timers,
  deadlines, daily resets) are out, and this ADR adds no clock of any kind.
- **Reputation is a separate system** (ADR 0018). A quest should be able to
  change standing, for several measures and factions at once, from its own
  data. An act there is already a list of effects, so no new model is needed.
  The link below is optional and neither daemon imports the other.
- **Parties are not built** (ADR 0033 proposes them). The party quest below
  reads the party through one seam, `Quests.party_of`, whose default is
  `Party.of` of ADR 0033. A member may stay in town while others fight, so
  `shared` credit has a range (`party_share`).
- Players may hold several quests but follow one at a time, so the helper
  needs a notion of which quest it speaks for.
- A helper for a screen-reader player must be short, steady in its wording and
  never timed (`AGENTS.md`, "Accessibility is a core concern").
- A saved key is lower-case words joined by `/`, at most 128 bytes, and a value
  is at most 1 MiB (`doc/driver/persistence.md`). The lib may have 64 metric
  names (ADR 0027, metrics budget).

## Decision

Three parts, each usable without the next: the **quest daemon** (core), the
**route** in the map daemon, and the **helper** (optional). The daemon needs
no map. The map knows nothing of quests. The helper needs both.

    quests.lua (no map) <--- questguide.lua ---> map.lua (no quests)

A game with no maps uses quests as they are. A game with no helper drops one
module, and no quest file changes. A fourth optional module links quests to
reputation (part 7) in the same way.

### 1. Quest files

One file for each quest, `game/quests/<id>.lua` (Lode may ship examples under
`lode/examples/`), with a `quest { }` call in the style of `room { }`
(ADR 0007):

    quest {
      id = "welcome",
      name = "Your first steps",
      auto = true,
      steps = {
        { id = "square", text = "Walk to the square.",
          done = "at:town/square",
          guide = { to = "town/square", level = "exact" } },
        { id = "look", text = "Look around.", done = "did:look",
          guide = { command = "look" } },
        { id = "brief", text = "Turn on brief mode.", after = { "look" },
          done = "pref:brief=on", guide = { command = "/brief on" } },
        { id = "quay", text = "Find the quay.", after = { "brief" },
          done = "at:port/quay",
          guide = { to = "port/quay", level = "compass" } },
      },
    }

- `id` matches `^[a-z][a-z0-9_]{0,31}$` and is unique. `name` is at most 60
  characters. An unknown field is an error with a did-you-mean hint. A field
  is known if this ADR names it or a system registered it with
  `Quests.field` (part 7).
- `needs` is an optional needs text: who may be offered the quest.
- `auto = true` offers and accepts the quest, and tracks it, for any character
  who has it neither active nor done and who passes `needs`. The daemon checks
  at each login, so a new character gets it at first entry and an existing
  character gets a quest added later. A character who abandons an `auto` quest
  is not offered it again (the id is kept in `declined`). Use it for
  onboarding. `start_quests` in `game/config/quests.lua` over
  `lode/defaults/quests.lua` is the same list for a game that prefers config.
- `repeatable = true`: the quest may be done again after it is done. Without
  it a done quest is never offered again. There is no cooldown and no limit,
  because a timer is out of scope. See "Repeating" in part 2.
- `party = { min = 2, max = 5 }`: a **party quest**. It is offered to a whole
  party and needs `min` to `max` members at the offer. `max` may not pass
  `party_max`, the party size setting of ADR 0033. See "Party quests" in
  part 2.
- A **step** has:
  - `id` (same pattern, unique in the quest) and `text`: one sentence, at most
    120 characters. `text` is the journal line, in the author's voice.
  - `done`: a needs text that says the step is finished. Without it, only
    `Quests.complete(who, quest, step)` finishes the step. An NPC or a hook
    calls that for anything a state cannot say ("you said hello").
  - `after`: a list of step ids that must be done first. A step with no
    `after` is active from the start.
  - `excludes`: a list of step ids that close when this step is done. This is
    a branch. A closed step is never active and never needed.
  - `optional = true`: the quest can finish without it.
  - `shared = true`: in a party quest, when one member finishes this step,
    the other members get it too. See "Party quests" in part 2.
  - `count`: an integer from 2 to 1000. The step is done when its progress
    reaches `count`. A hook adds to it with `Quests.progress(who, quest,
    step, n)` ("kill 5 rats": the kill hook calls it once for each rat). No
    `done` term counts, so a `count` step has none. The journal says "3 of 5"
    with `Text.of`. Without `count` a step is done or not.
  - `guide`: see part 4.
- `finish`: a list of step ids. The quest is done when **any one** of them is
  done. Without it the quest is done when every non-optional, non-closed step
  is done. Two endings of one quest are two `finish` steps.
- A step is **active** when its `after` steps are done, it is not done or
  closed, and the quest is accepted.
- **Five new terms** register through `Needs.resolver` and amend ADR 0029.
  The quest daemon owns `at:`, `quest:`, `quest_active:` and `did:`. The
  prefs system owns
  `pref:`. A term whose resolver is missing is a load error, as in ADR 0029.

  | Term | True when |
  |------|-----------|
  | `at:<room id>` | the character is in that room (the ADR 0031 id) |
  | `quest:<id>[/<step>]` | the quest (or that step) is done |
  | `quest_active:<id>[/<step>]` | the quest (or that step) is active |
  | `did:<command>` | the character has run that command at least once |
  | `pref:<name>=<value>` | the character's preference has that value |

  A room exit may then say `needs = "quest:welcome"`. An NPC that takes a
  hand-in only while its step is open says
  `needs = "quest_active:pelts/deliver"` (ADR 0055). `quest_active:` reads
  the current run, so it is false again once the step or quest is done.
- **`did:`** uses the command's own name, after aliases are resolved, so
  `did:look` is true for `l` too. The name matches `^[a-z][a-z0-9_-]{0,31}$`,
  and a slash command is written without its slash. An unknown command is a
  load error with a did-you-mean hint. The daemon records a run from
  `Command:invoke`, which runs for every command of every role
  (`doc/lib/commands.md`). It is **not** the `audit` log line: that is skipped
  for the lowest role, so a player's `look` never reaches it. `Command:invoke`
  gains one call, `Quests.ran(who, name)`, that does nothing when no quest is
  loaded. The daemon keeps a run **only for commands that some loaded quest
  names in a `did:` term**, so the set is small and the cap of 64 names in the
  quest document is never met by play. A run is remembered when no quest is
  active, so a player who typed `look` before the quest still passes. It is
  never forgotten, and it goes with the document when the character is
  deleted. A `did:` name that a quest adds later starts empty: earlier runs
  were not kept. A game that needs them sets `Quests.backfill = { "look" }`
  in a hook file, which credits every character at their next login.
- **`pref:`** reads the preference with the same call as `/pref`
  (`lode/util/prefs.lua`, `doc/lib/prefs.md`, checked when this is built). It
  only reads. A **write** is the trigger: `Prefs.set` (the one write, ending
  `/pref`, `/brief` and the others) calls `Quests.check(who)` after it
  succeeds, so a step ends when the player types the command, not at the next
  move.
  The value is compared as text, and a flag is `on` or `off`. An unknown
  preference or a value the schema does not allow is a load error with a
  did-you-mean hint. The part after `=` matches `^[a-z0-9_]{1,32}$`, and the
  parser of ADR 0029 must take `=` inside a `pref:` term.
- A step that needs an item has no term here. The lib has no item id today
  (see "Not decided"). A hook that sees the pickup calls `Quests.complete`.
  **Amendment (ADR 0055):** a hand-in to an NPC is data on the NPC, `wants`
  with `quest` and `step`. Lode then calls `Quests.progress` or
  `Quests.complete` after the give. The daemon moves no item.

### 2. State, accepting and tracking

- **One document for each character,** through `chardoc` (ADR 0027), key
  `quest/<name>`:
  `{ version = 1, active = { [id] = { steps = { [step] = true | n }, at = n } },
  done = { "id", ... }, times = { [id] = n }, tracked = "id",
  did = { name = true },
  declined = { "id" } }`. A step value
  is `true`, or the progress of a `count` step. At most **20 active** quests
  (`max_active`, a setting) and 2000 done ids, so it stays under 1 MiB. The
  family is `Characters.register("quest/")`, so deleting a character deletes
  it. The prefix is added to `PROTECTED` in `master.lua`.
- **Never lose progress.** A saved quest id or step id that no file defines
  any more is kept and hidden. The daemon logs once. A document with a newer
  `version` is never overwritten (ADR 0027).
- **Accepting.** `Quests.offer(who, id)` is called by an NPC, a hook or the
  `auto` rule. It checks `needs` and the cap, and tells the player in one
  sentence. For a quest with a guide, the sentence also says "Type quest next
  for help.", since the helper speaks only when asked after that. The player
  types `quest accept`. A player may accept many quests.
- **Tracking.** A player tracks **one** quest. `quest track <number>` sets it.
  Accepting the first quest, and any `auto` quest, tracks it. Finishing the
  tracked quest tracks the next active `auto` quest in the order accepted, so
  an onboarding chain keeps its helper. With none left, and after an abandon,
  nothing is tracked until the player chooses.
  The tracked id must be an active quest (a law checks it).
- **The journal** is the command `quest`. It lists the tracked quest first,
  marked "(tracking)", then the others in the order accepted, each with a
  number that the other commands take. For each quest it gives the **active**
  steps, in quest order, and the finished count. Optional steps say
  "(optional)". Future steps and closed branches are **not shown**, so an
  epic quest keeps its surprises. Commands: `quest`, `quest <number>`,
  `quest accept`, `quest track <number>`, `quest abandon <number>`,
  `quest next` and `quest rescue` (part 4). The words come from `texts`
  (ADR 0027).
- **Abandoning** removes the quest from `active`, and its step state with it.
  It is never a way to lose a done quest.
- **Repeating.** A `repeatable` quest that is done stays in `done` and adds 1
  to `times[id]`. `Quests.offer` and `quest accept` may start it again as
  long as it is not active. The new run starts with no step state and no
  progress. `quest:<id>` is true from the first finish on, and it does not
  flip back while a later run is active. `quest:<id>/<step>` reads the current
  run. Three rules keep it honest:
  - `auto` never offers a repeatable quest twice. It asks only for a quest
    that is neither active nor done.
  - A `did:` term stays true, and `at:` and `pref:` read the present state, so
    a second run may finish such a step at once. Lint warns for a `did:` term
    in a repeatable quest (part 5). Use a hook and `Quests.complete` instead.
  - `quest_finish` carries `times`, so a reward subscriber may give less on
    a later run. The daemon gives no reward (part 3).
- **Party quests.** A quest with `party` is offered to a party and is done by
  each member on their own document. There is no shared document, so delete,
  cap and "never lose progress" work as for any quest.
  - `Quests.offer_party(who, id)` is called by an NPC or a hook, for the
    party of `who`. It checks the size against `min` and `max`, and then
    offers the quest to each member, one sentence to each. A member who fails
    `needs`, has the cap reached or has the quest already is skipped, and the
    caller hears who, by name. Each member types `quest accept` for
    themselves. Offering a party quest to one player alone is refused.
  - `shared = true` on a step **credits the step to the party.** When a
    member finishes it, by a `done` term, `Quests.complete` or
    `Quests.progress`, every other member who has the quest active, has the
    step active and is in range gets the same credit. A `count` step gets the
    same `n`. `party_share` (a setting, default `"room"`) sets the range:
    `"room"` is members in the same room as the member who did it, and
    `"party"` is every member. A step with no `shared` is done by each member
    for themselves. So a kill is `shared`, and walking to a room is not.
  - A credit is written by the daemon's one write and sent as the notice
    `quest_step` with `data.via = "shared"`. It is never credited
    onward, so there is no loop. Each member hears one
    sentence (`texts`): "Done for the party: <text>".
  - Credit is never taken back. A member who leaves the party keeps it. A
    member who joins, or accepts, later starts where their own document is:
    there is no back credit.
  - Each member finishes on their own document, so a reward subscriber runs
    once for each member (`quest_finish` has `who`). A game that wants a
    leader bonus reads the party in the subscriber.
  - `Quests.party_of(who)` answers a list of members (with `who` in it) or
    `nil`. The default is `Party.of(who)` and its `members()` (ADR 0033).
    A game may replace it in a hook file. With no party support the default
    answers `nil`, a party quest can never be offered, and lint warns.

### 3. Progress is written in one place

Only the daemon writes quest state, in one write function. It is the
only code that may change the `quest/` document, and it keeps the rules
that must hold: progress never goes backwards, a shared credit is never
credited onward, and `times` counts each finish once. After the write it
sends a notice (`Events.notify`, ADR 0020): `quest_step` or
`quest_finish`, with `data = { who, quest, step, via, times }` (`via` is
`"own"` or `"shared"`, `times` is the count of finishes including this
one, and `step` is absent on a finish). They are notices, not event kinds:
the step's rule is its `needs` text, and the reward is a reaction (ADR
0020, "What earns a kind"). This gives a game what it needs without
changing Lode:

- A **reward** is a subscriber of `quest_finish` or `quest_step`, a file
  under `game/notices/<name>/`, that gives items, experience or
  reputation. The daemon gives none. It holds no quantity, as
  `doc/lib/conventions.md` requires.
- A game may refuse a step ("not while the shop is closed") with a config
  function, `can_step(who, quest, step)` in `game/config/quests.lua`,
  merged by layer (ADR 0027). The daemon calls it before its write. A
  refusal leaves the step active and is logged, not spoken.
- **When `done` is read.** The daemon registers `after` hooks on a fixed list
  of kinds (`watch`, default `living_move`, `item_take`, `item_give` and
  `item_equip`), and a subscriber of the notice `gear_change` (ADR 0028),
  which an unequip sends. A drop is not watched: it is the room's `accept`
  method (ADR 0047), and a step it finishes is found at the next check. A
  game that needs it at once calls `Quests.check(who)` from that method.
  On each one it checks the
  **active steps of that character** and no
  others. It also checks when the player types `quest`, when `Quests.ran`
  records a command, and when `Prefs.set` succeeds (part 1). The check needs
  no event kind for these: the two calls go straight to `Quests.check(who)`.
  Without them, a `did:` or `pref:` step would wait for the next move. The cost
  is bounded: at most
  20 quests, a needs text of at most 6 terms. `Needs.check` only reads state.
- **Saying so.** When a step is done the player hears one sentence: "Done:
  <text>" (`texts`). If the quest is tracked and the next step has a guide, the
  helper line (part 4) follows at once. A step that is done in the same check
  that made it active ("you already stand there") is told the same way, so it
  is never skipped silently. A quest that finishes says "Quest done: <name>."
- Progress never goes backwards. A step that is done stays done, even if its
  state no longer holds (the player drops the lamp).
- **Interim, before ADR 0020 and `chardoc` exist:** use `hooks.lua` (`notify`)
  and the saved-object path with a `quest/` key, as ADR 0031 does for the map.
  The document, the key and the files do not change. The two calls in
  `Command:invoke` and `Prefs.set` are needed in both cases.

### 4. The helper (optional)

A step may carry a `guide`. A step with none is never spoken by the helper.
A guide is one of three forms:

| Form | Example | The helper says |
|------|---------|-----------------|
| `command` | `{ command = "take lamp" }` | "Type: take lamp." |
| `to` (a room id) and `level` | `{ to = "town/square", level = "exact" }` | "Type: north." |
| `hint` | `{ hint = "Ask the smith." }` | the hint, as written |

`command` and `hint` are authored and need no map. `to` needs the map daemon.
A guide also takes `reveal` (see below) and `rescue` (a room id).

**Levels of `to`:**

- `exact`: the next command to type, and nothing more. "Type: north."
- `compass`: where the goal lies, as a compass word, using the layout of
  ADR 0031: "Your goal is to the south-east." It is used only when both rooms
  have a position in one area. Otherwise the helper falls back to the step's
  `text`. It never says how to get there. This is for exploration.

Onboarding uses `exact` and `command`. Later quests use `compass` and `hint`,
or no guide.

**What it may reveal.** The helper routes through any room, known or not,
because a quest may send a player to a place they have not seen. It says only
what the step allows:

- It names the **command**, a direction, a link key or a label (ADR 0031),
  and never the name or id of the next room.
- It names the goal room only when the character already knows it, or the
  guide sets `reveal = true`. Otherwise it says "your goal".
- The map itself still obeys ADR 0031: a message never holds an unknown room.
  The helper does not learn rooms for the player. A quest that wants a room on
  the map calls `Map.learn` (ADR 0031) in an `after` hook.

**Recomputed every time.** The helper keeps no route. Each time it speaks it
reads the state of the character (room, effects, quest) and works out the next
command, so a player who wanders off, is sent elsewhere or dies gets a correct
answer. It speaks for the **tracked** quest only, for its first active
guided step in quest order:

- when the quest is accepted or tracked, when the tracked step changes, and
  when the player types `quest next`;
- **not after every move.** A player who wants a line in the prompt turns it
  on with a preference (off by default, `doc/lib/prefs.md`).
- One short sentence, at most 120 characters. No timer and no redraw.
- A guided step is never spoken once its `done` is true.

**The route.** The map daemon gains one call, `Map.route(who, from_id,
to_id, opts)`. It is specified once, in ADR 0031 part 4 (this answers a
"Not decided" item of ADR 0031): a breadth-first search in a fixed order,
`through`, `passable` (exit rules and doors), `limit`, and no hidden exit
the walker has not found. The helper asks with `through = "any"` and
`passable = who` first. Only when that finds nothing does it ask again
without `passable`, to learn what blocks the way.

**When there is no route.**

- If a route exists only through an exit the player cannot pass, the helper
  says what is missing in the words of ADR 0029 ("You need flight to go
  up.") or of ADR 0034 ("The gate is locked."). It does not plan a side
  task. The quest author adds a step for that.
- If there is no route at all, or the player stands in a room with no id, the
  helper says so in one sentence and, if the guide has `rescue`, offers
  `quest rescue`. That command moves the player to the rescue room (`via =
  "rescue"`, an event move that is not gated, ADR 0029). Onboarding guides
  should set it. It is never used silently.

**Mixed quests.** A branching epic quest may have guided steps. The helper
speaks for one step at a time, so `check-game` rejects a quest in which two
guided steps can be active together (neither is after the other, and neither
excludes the other). If it still happens at run time, for example through an
optional step, the helper takes the first in quest order and logs
it once.

### 5. Lint (`check-game`)

- A quest file that does not load, a duplicate id, an unknown field, a step
  id used twice, an `after`, `excludes` or `finish` that names no step, a
  cycle in `after`, and a `done` text that does not parse (did-you-mean).
- A `to` or `rescue` that is not a known room id (ADR 0031), a `to` in a game
  with no map daemon, a bad `level`, and `compass` on a goal with no position
  (warning).
- A `count` outside 2 to 1000, or a `count` step with a `done` term.
- A step `text` that is long or has no full stop (warning), and a step that
  can never become active (warning).
- For an `exact` guide, a warning if no route (ignoring needs) exists from
  the previous guided goal or the room the quest starts in. This catches an
  onboarding quest that cannot be followed.
- The two guided steps rule of part 4.
- A `did:` term in a `repeatable` quest (warning).
- A `rep` that does not pass the reputation check (unknown measure, faction,
  band or act: error with a hint), a `rep` with no reputation daemon (error),
  and `rep_repeats` on a quest that is not `repeatable` (warning).
- A `shared` step in a quest with no `party` (error). A `party` with `min`
  below 2, `max` below `min`, or `max` above the `party_max` setting of ADR
  0033 (error). The lint reads the setting, because the `max_size` hook is
  asked for each party during play and cannot be read at load. A party is
  never larger than its `max_size`, so the offer needs no second check. A
  `party` quest in a game with no party support (warning).

### 6. Accessibility

- The journal and the helper are text, in a fixed order and wording, and they
  carry every fact. Nothing depends on colour, a map or a timer.
- The helper gives one sentence and never a whole route. The player may ask
  again with `quest next`.
- `exact` gives a command the player can type as it is. A law checks that
  (part "Consequences").
- Onboarding quests should teach reader mode and `/brief on` as steps.
- Text is escaped and comes from `texts`. `text`, `hint` and `deny`-style
  strings are author text and go through the same path as a room description.

### 7. Reputation link (optional)

An author adds a `rep` field to a quest or a step. It says what the quest does
to standing, in the form ADR 0018 already uses for an act: a list of effects,
each a measure, an amount and optionally a `faction` or `place`. One list may
touch any number of measures and factions, and an effect may be negative.

    quest {
      id = "smuggler",
      name = "The smuggler's offer",
      steps = {
        { id = "help", text = "Hide the crates for the smugglers.",
          excludes = { "report" },
          rep = { { "heat", 5 }, { "respect", 3, faction = "smugglers" },
                  { "respect", -4, faction = "watch" } } },
        { id = "report", text = "Tell the watch about the crates.",
          excludes = { "help" },
          rep = { { "respect", 4, faction = "watch" },
                  { "respect", -6, faction = "smugglers" } } },
      },
      finish = { "help", "report" },
      rep = "quest_done",
    }

- `rep` is a list of effects, or the name of an act in the game's reputation
  config (ADR 0018). Use a name for a set that many quests share.
- On a **step**, it applies when that step is done. It is how two endings
  differ: the branch steps above give opposite effects. On the **quest**, it
  applies once at the finish, whichever ending. Both may be set.
- `rep_repeats` (quest): `"none"` (default) or `"full"`. On a repeat run
  (part 2) `"none"` applies no `rep`, so a repeatable quest cannot be farmed
  for standing. The rate windows of ADR 0018 still apply to `"full"`.
- **Quests hold no quantity.** The daemon never reads `rep`. It registers the
  two fields with `Quests.field("quest", "rep", check)` and
  `Quests.field("step", "rep", check)` (and `rep_repeats`). `check` is the
  validator of the system that owns the meaning, here reputation, so a typo
  in a measure, faction or band fails the quest file load with the hint of
  ADR 0018. A game with no reputation daemon that sets `rep` gets a load
  error, as for a term with no resolver (ADR 0029).
- **The bridge** is `lode/util/questrep.lua`, loaded only when both daemons
  exist. It registers the fields and one subscriber of the notices
  `quest_step` and `quest_finish` (ADR 0020). It reads `rep` for the step
  or quest in
  `data`, skips a repeat run when `rep_repeats` is `"none"`, and calls
  `Rep.act(who, act, { reason = "quest:<id>", tags = { "quest" } })`. Neither
  daemon imports the other, and a game may replace the bridge.
- **Every member** of a party gets the effects of a step or quest they finish,
  because each finish sends their own `quest_step` (part 2). A `modify` hook on
  `living_act` may scale it, for example by party size.
- **Amendment to ADR 0018, written.** `Rep.act` takes an inline effect list
  in place of an act name, and `Rep.effects_lint(list)` answers the problems
  of a list with the did-you-mean hint, for the field check. Both are in ADR
  0018, marked "Amendment".
- **Speaking.** The reputation band sentence of ADR 0018 follows the "Done"
  sentence of part 3. It is one sentence for all effects of one act (ADR 0018,
  coalesced band sentences), and a hidden measure is never named. The journal
  does not show `rep`: the effect is a consequence, not a promise. Whether a
  quest may show it in advance is in "Not decided".

### 8. Metrics

Reputation adds no metric here: its own counters (ADR 0018) count the change.
One name, `quest{event}`, with 8 values, the most ADR 0027 allows: `offer`,
`accept`, `step`, `finish`, `abandon`, `guide`, `rescue` and `share`. A repeat
counts as a `finish`, and a credit to a member as a `share`. A quest error
goes to the log and is not a value here. No quest, step or room id is
a label (ADR 0027, metrics budget). With `map_events` this is two more names
in the lib's budget of 64.

## Builder documentation

Authors will write quests from the docs, so the docs are part of the work and
not a last step (`AGENTS.md`, "Documentation"). There are two documents and
they do not repeat each other.

**In-game help, for builders:** `lib/lode/help/builder/quests.md`, added to
`lib/lode/help/builder/index.md`. It is short and shows how to do things. It
ends with "See `doc/lib/quests.md`". It holds:

- a first quest in ten lines, and what each field does;
- the recipe for each kind of step: go to a room, run a command, set a
  preference, finish a quest, and a step only a hook can finish
  (`Quests.complete`);
- how to add a guide, with one example of each level, and when to use which;
- how to give a quest: `auto`, `start_quests`, and `Quests.offer` from an NPC;
- how to make a quest repeatable, and what a second run does to each kind of
  step;
- how to tie a quest to reputation: a `rep` list on a step or quest, a named
  act, several measures and factions in one list, two endings that differ,
  and `rep_repeats`;
- how to make a party quest: `party`, `shared`, `Quests.offer_party`, and
  what a member who joins late sees;
- how to give a reward with a notice subscriber, in a few lines;
- how to check it: `just check-game`, and what each quest error means;
- the onboarding recipe: a chain of `exact` steps and a `rescue` room.

**Repo doc:** `doc/lib/quests.md` holds the detail and is the contract that
the code follows:

- every field of a quest and a step, with limits and the load errors;
- the five terms and what each one reads;
- the states of a step, `after`, `excludes` and `finish`, with a worked
  branching example and the rule for two guided steps;
- the saved document, the caps and what happens to an unknown id;
- the reputation link: `rep`, `rep_repeats`, `Quests.field`, the bridge, the
  `Rep.act` call it makes and what a hidden measure does;
- repeating (`times`, what resets, the `did:` trap) and the party rules
  (offer, `shared`, range, no back credit, `Quests.party_of`);
- the journal and every command, and the `texts` keys that rename them;
- the notices `quest_step` and `quest_finish`, their `data`, the
  subscribers a game may add, and `can_step`;
- `Map.route`, the helper's rules on what it may reveal, and the messages it
  can say;
- the metric and its values;
- a checklist for authors, in the style of the accessibility checklist in
  `doc/lib/conventions.md`: one sentence for each `text`, no colour, no timing,
  a guide for each onboarding step, a `rescue` for each `exact` chain.

**Also:**

- `doc/lib/first-hour.md` gains a step that uses the `welcome` quest, and its
  test plays it, so the tutorial cannot rot.
- `doc/contracts/` does not change, because no driver or efun contract does.
  The `quest_step` and `quest_finish` notices are listed with the other
  notices when ADR 0020 is built. They are not event kinds.
- Each example in the docs is a file that `just check-game` loads in a test,
  so an example never goes out of date.
- Lines are at most 80 characters (`doc/contributing.md`), and the new files
  are indexed in `doc/documentation_index.md` and `doc/README.md`.

## Dependencies and build order

1. **Contracts and docs first:** `doc/lib/quests.md` (the guide for authors,
   the detail of parts 1 to 4), a help topic for builders, ADR 0029 (the terms
   `at:`, `quest:`, `did:` and `pref:`), ADR 0031 (`Map.route`, and the
   closing of its "route helper" item), `doc/lib/commands.md` and
   `doc/lib/prefs.md` (the two calls), `doc/documentation_index.md`,
   `doc/README.md` and the roadmap. The builder documentation (next section)
   is written in this step, before the code, and is the contract for it.
2. **Quest core:** files, lint, `Quests.field` (the registry for fields that
   other systems own), state, journal, accept and track, the two
   notices, `can_step` and the metric, and the two calls: `Quests.ran` in
   `Command:invoke` and `Quests.check` in `Prefs.set`. Needs ADR 0020 and
   `chardoc`, or the interim.
   The reputation link (part 7) comes after ADR 0018 and the amendment to it:
   `lode/util/questrep.lua`, with no change to the quest core.
3. **Map parts 1 to 3 of ADR 0031** (ids, directions, layout), then
   `Map.route`. These need none of the other proposed ADRs.
4. **The helper:** `lode/util/questguide.lua`, `quest next`, `quest rescue`,
   the preference.
5. **Onboarding:** a `welcome` quest in `lode/examples/`, and
   `doc/lib/first-hour.md` updated to use it.

Steps 1 and 2 give a working quest system with a journal and no helper.

## Consequences

- **A new daemon and a new file kind.** A game with no quests pays nothing:
  no file, no saved document, no hook.
- **Amendments, written.** ADR 0029 gains five terms and a resolver form
  with `parse`. ADR 0031 gains `Map.route`. ADR 0018 gains an inline effect
  list for `Rep.act` and `Rep.effects_lint`. Each is marked "Amendment" in its
  own ADR, and they change before any code.
- **An onboarding quest is data only.** Walking, running a command and
  setting a preference all have a term, so a first-hour quest needs no Lua. A
  reward, an NPC offer and a step no state can show still need a small
  file in `game/notices/` or `game/hooks/`. No author edits Lode.
- **Onboarding depends on room ids.** Every room a guided step names needs an
  `id` (ADR 0031, part 2).
- **Loading.** A route loads the rooms it crosses (class data, not clones), up
  to the limit. Onboarding areas are small.
- **Laws** (lexlegis, run through `scripts/capped`). The model has rooms,
  exits, links, gates, characters and quests:
  - progress never goes backwards, a closed step never becomes active, and
    the tracked quest is always an active one;
  - **follow the helper:** from any start that has a passable route (ADR
    0031, `passable`), doing what an
    `exact` guide says each time reaches the goal in at most the length of the
    shortest route, and every command it names is accepted and moves the
    player along that route, through gates, one-way exits and links;
  - the helper never names the id or name of an unknown room unless
    `reveal` is set or the room is known;
  - every helper line is at most 120 characters, and only the tracked quest
    speaks;
  - the same state always gives the same line;
  - a saved step id that no file defines is kept;
  - `did:` is recorded only for commands a loaded quest names, is never
    forgotten, and stays within its cap;
  - `pref:`, `did:` and `quest_active:` read state and never write it;
  - a `did:` or `pref:` step is done by the command or the write itself, with
    no move between, and the player is told once;
  - progress of a `count` step never falls and never passes `count`;
  - an `auto` quest is offered once to each character who has not declined;
  - a repeat adds 1 to `times`, clears the step state, and never duplicates
    an id in `done`; `quest:<id>` never goes from true to false;
  - a `shared` credit reaches only a member who has the quest and the step
    active and is in range, is never credited onward, never takes anything
    back when a member leaves, and gives a later joiner nothing;
  - **reputation link:** with the bridge, finishing a step or quest applies
    its `rep` once for each member, every effect of one list lands or none
    (a held or cut effect is ADR 0018's rule, not the quest's), a repeat run
    with `rep_repeats = "none"` changes nothing, the daemon never reads `rep`,
    and with no bridge a quest finishes exactly as before;
  - a party quest is never offered to one player alone, or to a party outside
    `min` and `max`;
  - a deleted character's quest document is deleted.
- **Tests.** A test for each lint rule, for the journal text and order, for the
  `texts` words, and for each example in the builder docs.
- **Go or Lua.** All of this is Lua. `Map.route` is the only candidate for Go
  and only after it is measured.

## Not decided here

- **Kill steps.** A step that counts a kill hooks `living_die` in `after`
  (ADR 0040), which carries `killer` and `contributors`.

- **Resetting a quest by hand,** and a limit on repeats. Both are a hook
  today.
- **Guild or raid quests** with a shared document and a roster. A party quest
  is each member's own document, with credit shared.
- **Showing the reputation effect in advance** ("this will anger the watch")
  in the offer or the journal. It would have to respect hidden measures
  (ADR 0018) and keep the surprise of an epic quest.
- **A quest that needs standing** is already a `needs` text (ADR 0029). A
  quest that changes standing only on some endings is a `rep` on that step.
- **Back credit** for a member who joins a party quest late.
- **`or` and `not` in a needs text** (ADR 0029). A step that takes either of
  two things is a hook that calls `Quests.complete`.
- **A term for items** (`has:<id>`). It waits for an item id in Lode.
- **Failing a quest.** Timers, deadlines and daily resets are out of scope,
  not only undecided: this ADR adds no clock.
- **Quest givers and dialogue,** including any use of a model (`lib/llm.md`).
- **A GMCP package** for the journal (`Char.Quests`). It would need the same
  facts as text first.
- **A goal marker on the map** for the tracked step. It would have to obey the
  fog rule of ADR 0031.
- **Recommended level or rank** on a quest.
