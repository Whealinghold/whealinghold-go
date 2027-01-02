# NPCs: the contract

Status: proposed. Nothing in this file is built. Decisions: ADR 0038 (spawn,
reset and behaviour), ADR 0039 (loadout, loot points, drops and corpses),
ADR 0051 (attention, for stealth) and ADR 0055 (`wants`, for hand-in).
ADR 0045 owns skills (a pack only names them), and ADR 0040 the NPC's turn
in a fight.
This file holds the rules and the field lists. The ADRs hold the reasons.
When they differ, change this file first, then the code.

Today's builder guide is `objects.md`. It describes what is built. Move text
from here to there only when it is built.

The rule of `conventions.md` holds: `std` owns relationships and events, and
the game owns quantities and rules of play. So the loot rules, the score and
`Npc.create` and `Npc.die` are in a Lode daemon (`lode/daemons/npc.lua`), not
in `std`. `std` gets only the `corpse` container, which keeps a plain `origin`
table and never reads inside it. Where a rule below needs a number that a
game defines (hit points, a skill's power), the daemon asks a replaceable
file or a hook, and the default is described beside the rule.

## 1. The files

### 1.1 A room's `spawn` list

```lua
spawn = {
  { "game/domains/town/guard", count = 2, chance = 60 },
  { "game/domains/town/dog" },                -- count 1, chance 100
  { "game/domains/town/items/lamp" },         -- an item works the same
},
```

- `count` is the number of the thing that should be here after a reset. It
  is a whole number from 1 to 20. Default 1.
- `chance` is a percent from 0 to 100, rolled once for each missing slot
  (rule N3). Default 100.
- `max` is the old name of `count`. It is read as `count`. `check-game`
  notes it.
- A path starts at the lib root. It must name an `npc` or an `item` file.

### 1.2 An area's `reset`

```lua
-- game/domains/town/area.lua
return area { name = "Town of Ash", reset = 600 }   -- seconds
```

`reset` is a whole number of seconds from 30 up, or `"never"`. Default: the
`area_reset` setting in `lode/defaults/npc.lua` (suggested 900). `"never"`
means the rooms fill when they first load and are not reset after that.

### 1.3 An NPC's fields

Added by ADRs 0038, 0039 and 0051. The fields that exist today (`name`, `ids`,
`desc`, `level`, `talk`, `species`, `on_greet`) do not change.

| Field | Shape | Rule |
|---|---|---|
| `routine` | list of steps | N10 |
| `idle` | list of lines | N11 |
| `battle` | list of lines | N12 |
| `behaviours` | list of pack ids | N13 |
| `on_attention` | band id to list of steps | N19 |
| `casing` | `false`, or a sentence | N19 |
| `abilities` | list of ability ids | N31 |
| `loadout` | list, or `false` | N20 |
| `money` | `{ coin = 500 }` or `{ coin = { 20, 80 } }` | N23 |
| `drops` | list of drop entries | N34 |
| `wants` | list of hand-in entries | N39 |
| `corpse` | `false`, or `{ name, desc }` | N36 |
| `vitals` | meter id to max, `{ life = 30 }` | ADR 0040 |
| `limbs` | `false` to opt out of limbs | ADR 0041 |
| `sever_drops` | slot kind to item path | ADR 0041 |
| `defense`, `offense` | type to `{ resist, soak, ... }` | ADR 0042 |
| `grants` | effect id to number | ADRs 0028, 0042 |

An unknown field is an error with a did-you-mean hint, as for `room { }`.
The last five rows are read by the ADRs named, and only when they are built.
`vitals` is keyed by the configured life id (`life` by default, `hp` with
the fantasy kit).

## 2. Spawn and reset

- **N1. A reset fills. It does not rebuild.** A reset walks each room of the
  area and each `spawn` entry of the room.
- **N2. When a room is filled.** When its area resets, and once when the room
  is first loaded (boot, `update`, a first visit). Nothing else fills a room.
  There is no respawn timer for one NPC. A builder who wants a monster back
  writes that in a hook (N6).
- **N3. Filling one entry.** `have` is the number of live things that this
  entry made, wherever they are now. `missing = count - have`. For each
  missing slot roll `chance`. Each success makes one thing in the room. A
  wandering NPC that is still alive still counts, so a reset never doubles
  it. The entry is kept on the thing itself (room id and entry number), so it
  survives a reload of the room. A thing that lives is left alone: its hurt,
  its items and its place stay.
- **N4. When an area resets.** The check is lazy, with no timer. A player
  arrives in a room of an area by a move, a login, a teleport or a recall.
  A move is allowed first. The area has no player
  in any of its loaded rooms. The last reset is older than `reset`. Then the
  area resets, and only after that does the player arrive and see the room.
  So the room never changes under a player's feet because of a reset.
- **N5. Never with a player inside.** An area with a player in any of its
  loaded rooms is never reset. A linkdead player counts. The guard sits in
  `Area.reset` itself, which refuses and counts `occupied`, so no caller can
  skip it. The admin command `reset_room` resets one room, not an area, and
  moves players out first. It is the one deliberate exception, and it is an
  admin act.
- **N6. Scripted spawns.** A hook calls `Npc.create(path, room)`. It does
  everything a reset does for one thing: loadout, money and wearing (N21).
  A hook may call it when it likes.
- **N7. On a reset,** a corpse in the area is destroyed with what it holds.
  The area has no player, so no one loses it. Items that are saved on the
  floor stay.
- **N8. One consequence.** In an area that is never empty, nothing is
  refilled. That is the rule, not a bug. A game that wants more writes a
  hook (N6).

## 3. Behaviour

### 3.1 Routines

```lua
routine = { loop = true,
  "north", { wait = 20 }, "say Evening.", "south", { wait = 60 } },
```

- **N10.** A step is a command string, or `{ wait = seconds }` (1 to 600).
  At most 32 steps. `loop = true` starts again at the end. Without it the
  routine runs once.
  - A step runs as the NPC's own command, through the same parser as a
    player. It may only use a verb in `npc_commands` (`lode/defaults/npc.lua`,
    a short list: the directions, `say`, `emote`, `open`, `close`, `get`,
    `drop`, `wear`, `wield`). A game adds verbs. A builder cannot.
  - A step that fails is skipped, counted, and the routine goes on.
  - It runs on the pulse named `npc` (`lode/defaults/pulse.lua`, ADR 0017),
    one step for each beat of it. A `wait` is rounded up to whole beats. It
    runs only while the NPC's area has a player in it, and only when the NPC
    is not in an encounter. The group cap of ADR 0017 applies. An NPC with no
    routine and no idle lines does not subscribe.

### 3.2 Idle lines

```lua
idle = { every = { 20, 60 },
  "scratches its ear.", "yawns.", { do = "say Hmm." } },
```

- **N11.** A string is an emote: the NPC's name, a space, the text. A table
  `{ do = "..." }` is a command under N10. `every` is a range in seconds
  (default `{ 30, 90 }`). The NPC says one line when the range has passed,
  a player is in the room, and it is not fighting.
  - `every` is never shorter than `idle_min_gap` (default 15). A builder
    cannot make an NPC spam a room.
  - **One floor for all speech.** A routine step that speaks (`say`, `emote`
    and any verb a game marks as speech) and an idle line share it: one NPC
    never speaks twice within `idle_min_gap`. A step inside the gap is
    skipped and counted, like a failed step (N10).
  - **A room budget.** All NPCs in a room together say at most
    `idle_room_max` lines (default 2) in any `idle_min_gap` seconds. The rest
    are skipped. A listener cannot follow five NPCs at once.
  - Player names never go into a line. The text is escaped.
  - A `say`, in an idle line or a routine step, goes through `Comm.say`
    (ADR 0053), so the species voice and a listener's deafness apply. The
    floor and the room budget above still decide whether it may speak.

### 3.3 Battle lines

```lua
battle = { chance = 30, "snarls.", "lunges at you." },
```

- **N12.** Each round, with `chance` percent, at most one line is said, as a
  round-report event (`report.md`) with `prio` 1, the lowest, so it is cut
  first. A battle line is flavour. It never holds a fact a listener needs
  (no damage, no target, no result). Those come from the game's own events.

### 3.4 Attention and stealth

ADR 0051. An NPC may watch a hidden character. The rules of stealth are in
ADR 0051. This section holds only where they meet NPC behaviour.

- **N18. Attention changes a routine, and nothing else about it.**
  - An NPC holds a number from 0 to 100 for each subject it watches (a
    character, or a cover spot in its room), at most `stealth.track_cap`
    (default 8). The band of the highest number is its **state**:
    `unaware`, `curious`, `searching` or `spotted`. The number is computed
    from the second of its last change and `stealth.decay`. No pulse lowers
    it.
  - From `curious`, idle lines (N11) are silent.
  - At `searching` or above, the routine (N10) **pauses**: no step runs and
    no `wait` counts. When the state falls below `searching` it resumes at
    the step where it paused.
  - An NPC in an encounter gains no new attention and its routine does not
    run, as before.
  - An NPC with no number above 0 does not subscribe to the `npc` pulse
    for this. One with a number subscribes until the last reaches 0. If the
    group cap leaves it unticked, `Pulse.catchup` says the "relaxes" sentence
    when a player enters its room.
  - Attention is in memory. A reset clears it (no reset runs with a player
    inside, N5), and a dead NPC's is gone with it.
  - A `deaf` NPC ignores noise, and a `blind` one gets no `seen` or `near`
    cause (ADR 0052).
  - Lode ships no aggression. What an NPC does is N19.
- **N19. The reaction is a list of commands.**
  ```lua
  on_attention = {
    curious   = { "emote looks around." },
    searching = { "say Who's there?" },
    spotted   = { "say Guards!", "north" },
  },
  casing = "The guard walks the hall and waits by the door.",
  ```
  - A key is a band id (`curious`, `searching`, `spotted`). A step is a
    command string under N10: same parser, same `npc_commands` allow-list.
    **No verb is added for an NPC.** A game that wants a fight adds a verb to
    its list, or calls `Combat.start` from a hook.
  - The steps run once per change of state, on the `npc` pulse, one to a
    beat. A new change of state abandons the rest. A step that fails is
    skipped and counted (N10).
  - Every step that speaks shares the floor and the room budget of N11. A
    step inside the gap is skipped and counted.
  - A behaviour pack (N13) may set `on_attention`. The NPC's own key wins.
  - `on_attention` may be a function `(npc, subject, from, to)` in place of
    the table. It is then the NPC's own method for the reaction, called with
    `Hooks.notify`. The default method runs the table's steps. How much a
    cause raises the number is the NPC's method `attention_amount` (ADR
    0051, "Methods, not events"). Attention has no event kind.
  - `casing` is read only by the player's `case` command. `false` hides the
    NPC's routine from `case`. A string replaces the sentence `case` builds
    from `routine` (its directions and `wait` values, rounded to a word). It
    is one sentence. Without it `case` reads `routine` as data and runs
    nothing.

### 3.5 Behaviour packs

A pack is a file. The mud owner owns the folder. Lode ships none. The kit
may ship a sample.

```lua
-- game/behaviours/caster.lua
return behaviour {
  name   = "Caster",
  points = 12,                              -- N31
  skills = {                                -- skill ids (ADR 0045)
    firebolt = {},
    mend     = { retry = 3 },               -- N14
    blink    = { retry = 5 },
  },
  idle   = { "murmurs a few words." },      -- optional, joins the NPC's
  battle = { "chants." },                   -- optional
}
```

- **N13.** `behaviours = { "caster" }` on the NPC adds a pack. Packs merge by
  id across Lode, the kit and the game (`Config.merge_by_id`), and a file that
  returns `false` removes one. An unknown id is an error in `check-game`.
- A pack's `idle` and `battle` lines are added to the NPC's own.
- **N14. Skills, and who owns what.** A pack lists skill ids and the NPC's
  choice preferences, nothing else. A skill's `tags`, `power` and any
  cooldown live in its skill file (ADR 0045). A pack entry may set `retry`,
  a whole number of rounds (default 0): after this NPC picks the skill, it
  does not pick it again for that many rounds. `retry` is a choice rule of
  the pack for one NPC. It is not a cooldown, and it stops nobody else from
  using the skill.
- **N15. Intent.** Each round, for an NPC with a pack, Lode asks
  `npc:intents(f)`, where `f` is the fighter. The answer is a list of tag
  strings, most wanted first, for example `{ "heal", "flee", "damage" }`. The
  default answers `{ "damage" }`. The fantasy kit replaces it with a rule
  that reads `Vitals.band` of the life meter (ADR 0040) and the foes in the
  fight. The rule is the kit's: Lode's matching reads no meter.
- **N16. Choosing.** It runs from the combat class's `default_action(f)`
  (ADR 0040, "An NPC's turn"), at the NPC's turn. For each intent in order,
  Lode looks for skills in the NPC's packs whose tags (in the skill file)
  include it, that are not waiting on `retry`, and for which
  `npc:can_use_skill(id, target)` answers true (ADR 0045: phases 2 and 3 as
  a probe). The target is `target(f)` of ADR 0040. The first intent with a
  match wins. Among matches the highest `power` wins, then a roll. An
  intent `attack` or `flee` with no matching skill takes the built-in
  action of that name. When no intent matches, the NPC attacks `target(f)`.
  An NPC with no pack attacks `target(f)` too.
- **N17. Using it.** The chosen skill's action calls
  `npc:use_skill(id, target)`. ADR 0045 defines it (it calls `Skills.use`),
  and a game may override it. A pack id that names no skill is an error in
  `check-game`.

### 3.6 Receiving items

ADR 0055. An NPC does not take what it is given unless its data says so.

- **N39. `wants`.**
  ```lua
  wants = {
    { match = { item = "game/items/bear_pelt" }, count = 2,
      needs = "quest_active:pelts/deliver", quest = "pelts", step = "deliver" },
    { match = { tag = "tail", from_tag = "animal" }, count = 3,
      quest = "tails", step = "deliver" },
  },
  ```
  - `match` fields (all must hold): `item`, `tag`, `material`, `from` (the
    NPC path in the item's origin), `from_tag` (a tag in the origin) and
    `level_min`. `item = "..."` alone is a short form. An item with no origin
    never matches `from` or `from_tag`.
  - `count` (default 1) is units. `consume` (default `true`) destroys the
    item, and `false` keeps it in the NPC. `needs` is a needs text (ADR
    0029). `quest` and `step` call `Quests.progress` or `Quests.complete`
    after the give. `say` is one sentence.
  - With no entry that matches and whose `needs` hold, the NPC's
    `can_receive` is false: "<name> doesn't want that." Nothing moves.
  - A give of more than is needed moves only what is needed.
  - Progress is in the quest journal, not on the NPC, so a reset loses
    nothing. A `consume = false` item is cleared by a reset.

## 4. Loadout

- **N20. The field.**
  ```lua
  loadout = {
    "game/items/spear",                          -- always
    { "game/items/cap", chance = 50 },           -- half the time
    { pool = "town_armour", chance = 80 },       -- a random pick (N22)
    { pool = "town_weapons", slot = "grip" },    -- one that fits a free grip
  },
  ```
  No `loadout`, or `loadout = false`, makes a naked NPC: it is made with no
  items. There is no third mode.
- **N21. What creation does,** in this order, for every NPC made by a reset
  or by `Npc.create`:
  1. Clone each loadout item (rolling `chance` and pools), after the limit
     of N32.
  2. Give the money (N23).
  3. Wear each cloned item that has `covers`, in loadout order, through the
     normal wearing rule (`slots.md`), so `can_wear` and `on_wear` run. With
     ADR 0048 built this is `equip`, so the living's and the item's
     `can_equip` run as for a player and a weapon is wielded into a `grip`
     slot. Without it a
     weapon is worn in a `grip` slot.
  4. Call `npc:on_loaded()` (default does nothing).
  An item that will not fit stays in the NPC's pack. Lode counts it
  (`npc{wear_failed}`). It does not raise.
- Loadout items are not saved, even when the item file says `persist = true`
  while they are on the NPC. They go when the NPC goes, unless they drop (N34).
- **N22. Pools.** A pool is a file, `game/pools/<id>.lua`, merged by id:
  ```lua
  return pool {
    entries = {
      { item = "game/items/rusty_sword", weight = 10, level = 5,
        slot = "grip" },
      { item = "game/items/long_sword", weight = 4, level = 24,
        slot = "grip" },
    },
  }
  ```
  - `weight` is a whole number from 1 up. `level` is the item level
    (ADR 0021). `slot` is a `covers` kind, and it is optional.
  - A roll keeps the entries that are within the cap (N32) and that match
    `slot` when one is asked for. Then it picks by weight. A pool with no
    match gives nothing. Lode counts it (`npc{pool_empty}`). It does not raise.
  - Lode trusts the entry's `level` only to choose. It reads the item's real
    level after cloning. If the real level is above the cap, Lode destroys
    the item and rolls again, at most 5 times.
  - `check-game` checks that each entry's `level` and `slot` match its item.
- **N23. Money.** `money = { coin = 500 }` is a fixed amount. `money = { coin
  = { 20, 80 } }` is a range, rolled once at creation. Every amount is then
  multiplied by `npc_money_scale` (`lode/defaults/npc.lua`, default 1.0, at
  least 0) and rounded down. The owner tunes the economy with that one
  number. It applies to each NPC and is never shown to a player. The
  currency ids are those of ADR 0035.

## 5. Loot points and the limit

### 5.1 The score

- **N30. The score is a function of a definition,** not of a live NPC. It
  reads the NPC's file, so a builder can run it on a file (N33).
  `LootPoints.score(def)` returns a whole number of points and a list of
  parts (a text and a number each) for the command to say.
- **N31. The default calculation** is in `lode/loot/score.lua`. It reads
  `Stats(def)` from `lode/loot/stats.lua`, which returns `{ level, hp }`. It
  is:

  ```
  points = level * weights.level
         + floor(max_hp / weights.hp_per_point)
         + sum over packs: pack.points + sum(skill.power) * weights.skill
           (skill.power from each skill file, ADR 0045)
         + sum over abilities: abilities[id]
  ```

  - `level` and `max_hp` come from `Stats(def)`. The default reads the
    file's `level` and its life meter (the `vitals` entry of the configured
    life id, ADR 0040, so `vitals = { hp = n }` with the fantasy kit, or
    `max_hp` in a game with no vitals) when they are numbers, else 0. `std`
    reads neither: only this daemon does. A game that keeps them elsewhere
    writes
    `game/loot/stats.lua`, which shadows the default as a whole and returns
    `function(def) return { level = n, hp = n } end`.
  - `abilities = { "flies", "poison_bite" }` is a list of ids on the NPC.
    `lootpoints.abilities` gives each id its points. An unknown id gets
    `default_ability` and `check-game` warns.
  - Every weight is a number in `game/config/lootpoints.lua` over
    `lode/defaults/lootpoints.lua`. A mud owner tunes them there.
  - **To replace the whole calculation,** a game writes
    `game/loot/score.lua`. It shadows the shipped file as a whole and returns
    `function(def, cfg) return points, parts end`. Nothing else changes.
  - A builder cannot set the points or the level cap in an NPC file. A field
    that tries is an error.
- **N32. The limit.** `lootpoints.bands` is a list, for example:
  ```lua
  bands = { { from = 0, cap = 10 }, { from = 30, cap = 30 },
            { from = 80, cap = 60 }, { from = 200, cap = 100 } },
  ```
  The cap of an NPC is the `cap` of the band with the highest `from` that is
  not above its points. A cap is an item level (ADR 0021). With no `bands`
  there is no limit, and nothing changes for a game.
  - The cap limits **every item an NPC is made with**: each loadout item
    and pool entry, and each item, pool entry and material in `drops`.
  - `lootpoints.enforce` is `"refuse"` (default), `"warn"` or `"off"`.
    **refuse:** the thing is not made, and Lode counts it
    (`npc{refused}`, the reason goes to the log) and tells builders (N38).
    `check-game` reports it as an error. **warn:** it is made, and
    `check-game` warns. **off:** no check.
  - `lootpoints.unleveled` is `"refuse"` (default) or `"allow"`. It says
    what to do with an item or material that has no `level`, because the
    cap cannot be checked on it. Under `"refuse"` it is treated as over the
    cap.
  - `lootpoints.exceptions = { ["game/domains/keep/warlord"] = 70 }` gives
    one NPC file a cap of its own. It is a config file, so the role system
    decides who may edit it (`layout.md`). A builder can only ask the owner.
- **N33. The command.** `/lootpoints <npc file>` is a wizard command
  (`lode/cmds/wizards/lootpoints.lua`). It reads the definition (it makes no
  NPC) and says:
  ```
  town guard: 24 loot points. Loot level cap 20.
  Level 3 gives 9. Hit points give 5. The caster pack gives 10.
  Too strong: game/items/vorpal_sword is level 70. Cap is 20.
  ```
  One sentence for each fact, no table and no colour as the only signal. It
  lists every over-cap entry, and every unleveled one. With no bands it says
  "No loot limit is set." `check-game` runs the same code for every NPC file.

### 5.2 Telling builders

- **N38. A refusal is never silent.** When Lode refuses or drops a thing
  while it makes an NPC, it calls `Bugs.note(npc_file, message)`
  (`contracts/bugs.md`, "Notes from lib code"). This covers: an item, pool
  entry or drop over the cap; an unleveled item; an item that would not wear
  (`wear_failed`); a pool with no match; a verb outside `npc_commands`; and a
  `chance` or `count` that was clamped.
  - A wizard sees it in `/bugs` as a note about the NPC's file, with a count
    of how many resets hit it. It does not need a player to report it.
  - The message is one sentence with paths and numbers, for example "Refused
    game/items/vorpal_sword: item level 70, cap 20 (24 loot points)." It
    never holds player text.
  - The fingerprint holds the file, the item and the reason, so a reset that
    refuses the same item every time makes one note with a rising count.
  - Lode also writes the same sentence to the log, once for each file and
    item, and counts it (section 7). `/lootpoints <file>` shows the same
    findings without waiting for a reset.
  - A note is a fault in a game file. It is not shown to players and it
    never stops the NPC from being made without the refused thing.

## 6. Drops and corpses

- **N34. Drops.**
  ```lua
  drops = {
    { material = "pelt", count = { 1, 2 }, chance = 70 },
    { pool = "beast_parts", chance = 20 },
    { item = "game/items/tooth", chance = 5 },
  },
  ```
  - `count` is a whole number or a range. `chance` defaults to 100. Each
    entry is rolled by itself. A material is made with `Stack.new`
    (ADR 0023). A pool is rolled as in N22.
  - An entry may set `origin = true` (ADR 0055). The drop is then stamped
    with `origin = { path, tags }` (the NPC's path and its tags at death),
    and stacks with different origins do not merge. Without it nothing is
    stamped.
  - A material file may set `level` (an item level). The cap of N32 applies
    to it as it does to an item.
  - **Carried things** also drop. An item worn or carried drops when the NPC
    dies, at the percent in `worn_drop` (`lode/defaults/npc.lua`, default
    100). A loadout entry may set `drop = 0..100` for itself. Money drops as
    a money item (ADR 0035) with reason `loot`.
  - An item never both drops and is destroyed with the NPC. It is moved out
    before the NPC is destroyed.
- **N35. Dying.** The daemon gives `Npc.die(npc, { killer = who })`. It is
  a method, not an event kind (ADR 0020, "What earns a kind"). **The NPC
  daemon does not decide when an NPC dies.** Combat does: the default
  `on_die` of ADR 0040 calls `Npc.die` from `living_die`, and a game's own
  combat may call it too.
  - It rolls `drops`, then calls each config function in `loot.drop_rules`
    (merged by layer, ADR 0027) with `{ npc, killer, corpse, drops }`. A
    rule may change `drops`, so a game event can halve loot.
  - Then `Npc.die` applies the loot cap itself, so no rule can skip it.
  - One write: make the corpse (N36) or not, move every drop in, and
    destroy the NPC.
  - After the write it sends the notice `npc_die` (`Events.notify`) with
    `npc`, `killer` and the final `drops`, for observers.
- **N36. Corpses.**
  - **A corpse is the default.** `corpse = false` on an NPC file means none.
    A hook `npc:has_corpse()` reads that field. The kit may answer false for
    a tag such as `incorporeal`. A game may override it.
  - `corpse = { name = "...", desc = "..." }` names and describes it.
    Default name "corpse of <name>", ids `corpse` and `corpse of <name>`.
  - A corpse is a **container item** on the floor of the room where the NPC
    died (`lode/std/corpse`, a plain container). It is not saved. It holds the
    drops.
  - It carries plain data about its source, read with `corpse:origin()`
    (a copy): `name`, `path`, `species`, `level`, `points`, `cap`, `killer`
    (a name, never an object) and `died` (UTC seconds). Salvage and butchery
    (ADR 0025) read this. Lode adds no rule for it.
  - It decays after `corpse_life` seconds (default 300), with its contents.
    A room holds at most `corpse_cap` (default 10), and the oldest goes first.
    A timer (`call_out`) does this and stops when the corpse is destroyed.
  - A player cannot pick it up by default. `can_take` is a hook.
  - **No corpse:** the drops land on the floor. A ghost leaves items, not a
    body.
  - **Speech.** One sentence is sent to the room: "The corpse of a tiger
    lies here." or, with no corpse and drops, "The ghost leaves behind 2
    pelts and a ring." More than five things say "and 3 more things". The
    items use `label()` (ADR 0027). A corpse's contents are not listed until
    a player looks in it.
- **N37. Not here.** A player's death and corpse, and who may loot a corpse
  and when, are game rules. What a skill does is its skill file (ADR 0045).

## 7. Limits, metrics and lint

- **Metrics.** One name, `npc{event}` (ADR 0027), with 8 values: `spawn`
  (a thing made by a reset or `Npc.create`), `reset` (an area reset), `occupied`
  (a reset refused because a player is inside), `refused` (an item, pool
  entry or drop over the cap or unleveled), `wear_failed`, `pool_empty`, `die`
  and `note` (each `Bugs.note` call of N38). The reason, the `chance` outcome
  and whether a corpse was made go to the log. A path is never a label.
  Attention has its own name, `stealth{event}` (ADR 0051), not `npc`.
- **Saved data:** none. NPCs, corpses, pools, packs and the score are rebuilt
  from files and config. No key joins `PROTECTED`.
- **`check-game` checks:** `chance` outside 0 to 100; a range whose first
  number is above the second; a `count` outside 1 to 20; a routine over 32
  steps or a verb outside `npc_commands`; an unknown pack, pool, ability or
  material; a pool entry whose `level` or `slot` does not match its item; an
  item over the cap or without a level; a pack skill id that names no skill
  (ADR 0045); a pack skill entry with `tags`, `power` or `cooldown` (they
  belong in the skill file); a `retry` that is not a whole number of 0 or
  more; `max` in a spawn list; an `on_attention` key that
  is not a band id, or a step whose verb is not in `npc_commands`; a `casing`
  that is not `false` or one sentence; a routine with `casing = false` and no
  `on_attention` (a warning).

## 8. Accessibility

- Every line the NPC says is one short sentence, in the same order each
  time. A listener cannot re-read it.
- No NPC speech, routine or idle, is faster than `idle_min_gap`, and a room
  has a line budget. Battle lines are cut early and never carry a fact.
- The command and the corpse sentence use words, not tables or colour.
- A guard's change of state is told once, and a listener can ask for it
  (`stealth`, ADR 0051). Its steps obey the same floor and budget.
- Chance is never announced. A listener hears what happened.
