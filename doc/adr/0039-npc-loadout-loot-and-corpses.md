# ADR 0039: NPC loadout, loot points, drops and corpses

Status: proposed. Nothing is built. Owner: Andy.

The rules and field lists are in `doc/lib/npc.md`. This ADR holds the
reasons. It depends on ADRs 0020, 0021, 0023 and 0035, and it is the
companion of ADR 0038.

## Context

ADR 0012 defers "NPC equipment loadouts". ADR 0021 says "a game's loot table
picks a level" and defines no table. ADR 0023 says "drops are the game's".
ADR 0025 defers looting a corpse. ADR 0035 lets an NPC file set `money`, as
a fixed amount. No ADR says what happens when an NPC dies, and `std` cannot
say when it does, because death is a rule of play (`conventions.md`).

The owner decided:

1. An NPC can carry items, and it wears and wields them when it is made.
2. A builder chooses: list items by hand, roll random equipment from a pool,
   or make the NPC naked. Equipment is game content, so `std` must not know
   what gear is.
3. The mud owner tunes the amount of currency an NPC carries.
4. An NPC can drop crafting materials (a tiger's pelt, tanned into leather
   by a recipe).
5. Not every monster leaves a corpse. A ghost does not. A corpse is a
   container on the floor, made with facts about its source (name, level,
   difficulty).
6. **Loot points.** A standard calculation scores a monster from its level,
   hit points, behaviour packs and special abilities. The mud owner can
   override it. A builder runs a command on an NPC file to see the score. The
   score limits the power of the items the monster may be made with, and of
   random equipment. This is a balance tool: the owner must be able to stop
   a builder from putting end-game gear on a newbie monster.
7. Random pools: yes.

## Decision

### Loadout, and the three ways

- `loadout` lists items by path, with an optional `chance`, or a `pool`. No
  `loadout` (or `false`) means naked. This gives the three ways the owner
  asked for and no fourth.
- The NPC wears what it is made with, through the wearing rule (ADR 0012,
  `slots.md`). With ADR 0048 built that rule is `equip`, so the living's and
  the item's `can_equip` run for an NPC as for a player, and a weapon is
  wielded into a `grip` slot. Without ADR 0048 a weapon is worn in a `grip`
  slot. An item that does not fit stays in the pack, and Lode counts it.
  We did not make it an error, because a species with a missing limb would
  turn a file error into a run-time crash for a player.
- `Npc.create(path, room)` does all of it, so a scripted spawn (ADR 0038) and
  a reset give the same NPC.

### Random equipment, and why it is shaped like this

`std` must not know what "a sword" is. So the random part is data in a
**pool** file that the game writes: entries of an item path, a weight, an
item level and an optional slot kind. The NPC daemon ships the roll and the
filter. It ships no pool. The fantasy kit may ship a sample.

- A pool entry states its `level` so that the roll can filter without
  cloning fifty items. The real item's level is read after cloning and is
  the one that counts. `check-game` checks that the two agree.
- The random source is one function, so tests seed it.
- An empty pool gives nothing and is counted. A typo in a pool id is a
  `check-game` error, not a crash in the game.

### Loot points and the limit

- **The score is a function of a definition,** not of a live NPC. A builder
  can score a file before it spawns, and `check-game` can score every file.
- **The default calculation** adds weighted level, hit points, behaviour pack
  points and the `power` of each pack skill (read from the skill file, ADR
  0045), and ability points. All weights are numbers in
  `game/config/lootpoints.lua`. To replace the whole calculation the mud
  owner writes one file, `game/loot/score.lua`. We chose a replaceable file
  with a weights table over a single formula string, because a game's
  numbers always end up needing an `if`.
- **Level and hit points come from one small file,** `Stats(def)`
  (`lode/loot/stats.lua`). The default reads the file's `level` and its life
  meter, the entry of `vitals` under the configured life id (`vitals.life`
  of ADR 0040, so `vitals = { hp = n }` with the fantasy kit), or `max_hp`
  in a game with no vitals, when they are numbers, and counts 0 when not.
  Only the NPC daemon reads them: `std` does not know what hit points are
  (`conventions.md`). A game that keeps them elsewhere writes
  `game/loot/stats.lua`. We say this plainly because it is a shortcut: a
  game with no `max_hp` field on its NPC files gets no credit for hit
  points until it overrides.
- **The points map to a cap by bands.** A cap is an item level (ADR 0021). A
  band list is data, so the owner shapes the curve. With no bands nothing is
  limited, and a game that does not use loot points sees no change.
- **The cap limits every item an NPC is made with:** manual items, pool rolls
  and drops. A builder cannot set points or a cap in an NPC file. The owner
  may grant an exception by path in the owner's config file.
- **The default is to refuse,** not to warn. The owner's goal is to stop a
  mistake reaching players. A builder who wants a stronger item asks the
  owner or raises the NPC's score honestly (a higher level or a pack). The
  owner can set `warn` while a game is being tuned.
- **Unleveled items are refused** by default (`unleveled = "refuse"`),
  because the cap cannot check them, and a gap in the check is a gap in the
  balance. A game that does not grade its items sets `"allow"` or leaves
  `bands` empty. We took the safe default and made the loose one one line.
- **A refusal is reported where builders look.** A refused item must not
  vanish in a log file that no builder reads. Builders already look at
  `/bugs`, and the bug system already files automatic reports from the lib,
  with a fingerprint, a count and rate limits (`contracts/bugs.md`). So
  Lode files a **note** about the NPC's file there, with one sentence that
  names the item, its level, the cap and the points. We chose this over a new
  log, a new command or a message to the area owner, because the place and
  the habit already exist, and a repeat on every reset becomes one line with
  a count. Notes have their own limits, so a busy builder file cannot push
  real errors out. The same note covers a pool with no match, an item that
  would not wear, and a value that was clamped.
- **The command:** `/lootpoints <file>` for wizards. It says the score, the
  cap, where the points came from and which entries are too strong, in
  sentences. Builders tune a monster until it passes.

### Drops and materials

- `drops` lists entries of a material (with a count or a range), an item or a
  pool, each with its own `chance`. A material drop uses `Stack.new` from
  ADR 0023, so a pelt is a stack, a recipe (ADR 0024) can tan it, and salvage
  (ADR 0025) can take it apart. **No new crafting rule is needed.**
- A material file may carry a `level`, so the same cap covers a dragon scale
  and a rat's tail. This is a one-field change to ADR 0023.
- **Carried and worn things drop by default** (`worn_drop = 100`). We first
  leaned to "worn gear does not drop". The loot cap changes that: the owner
  now controls what an NPC can wear, so a drop is safe, and a player expects
  to take a guard's spear. The owner can lower it. An entry can set its own.
- Money drops as a money item with reason `loot` (ADR 0035), so the audit and
  the sink rules already cover it.
- An item never both drops and is destroyed. The move happens before the
  NPC is destroyed, in the single write of `Npc.die`.

### Money

`money` takes a fixed amount or a range. One owner setting,
`npc_money_scale`, multiplies all of them. The owner tunes the economy with a
single number, and a builder cannot see or change it. We did not add a
per-currency or per-area scale. The scale can grow that later.

### Death and corpses

- **Lode's NPC daemon does not decide when an NPC dies.** Combat does: the
  default `on_die` of ADR 0040 calls `Npc.die(npc, { killer })` from
  `living_die`, and a game's own combat may call it too. The NPC daemon
  (`lode/daemons/npc.lua`) owns what the body and its items become, not
  `std`: loot is a rule of play (`conventions.md`), so it is kept out of
  `std`. The only `std` part is the `corpse` container.
- `Npc.die` is a method, not an event kind (ADR 0020, "What earns a
  kind"). It rolls the drops, then calls each config function in the list
  `loot.drop_rules` (merged by layer, ADR 0027), so a game event can halve
  loot. Then it applies the loot cap itself, so no rule can skip the cap,
  and writes once. After the write it sends the notice `npc_die`
  (`Events.notify`) with the NPC, the killer and the final drops, for
  observers.
- **A corpse is the default, and `corpse = false` removes it.** The builder
  says it on the file (a ghost). The kit can make it follow a tag, so a
  species that is `incorporeal` needs no flag on each file.
- **A corpse is a container item on the floor,** not saved, with `origin()`
  data: name, path, species, level, loot points, cap, the killer's name and
  the time. Anything that wants to butcher, skin or salvage a body reads it.
  Lode adds no such rule. It only keeps the fact.
- It decays after a set time, and a room holds a set number of them. Both are
  owner settings. Contents go with it. Money destroyed this way is a sink,
  counted by ADR 0035's rules.
- No corpse: the drops land on the floor, with one sentence that names them.

## Consequences

- **Lib only.** No driver change. No saved key. Nothing joins `PROTECTED`.
- **`contracts/bugs.md` gains `Bugs.note` and a `note` kind.** It is a small
  addition to a built daemon. Change the contract first, then `bugs.lua`.
- Amends: ADR 0012 (a loadout is now defined here), ADR 0021 (the loot cap
  uses item levels, and `level` is needed on gear for it to bite), ADR 0023
  (a material may carry `level`), ADR 0025 (the corpse's `origin()` is the
  hook for looting a corpse for parts), ADR 0035 (money ranges, the scale and
  reason `loot`). Each gets a line that points here. **Amendment (ADR
  0055):** a drop entry may set `origin = true`, and the drop is then stamped
  with the NPC's path and tags, so a quest can ask for "the head of the
  pirate king" or "a tail from any animal".
- **The cap depends on ADR 0021.** A game without item levels sets
  `enforce = "off"` or has no bands, and the rest still works.
- A new `std` file class, `corpse`, which is a plain container holding an
  opaque `origin` table that the daemon fills and `std` never reads. A new
  `pool` and a new `behaviour` constructor in the prelude and the schema, as
  `objects.md` says new kinds are added. They store data and read none of it.
  `lode/daemons/npc.lua` holds `Npc.create`, `Npc.die`, the roll and the
  loot check, and `lode/loot/` holds the score and the stats file.
- Tests: a naked NPC; an item that will not wear stays in the pack; a pool
  with no match; a cap that refuses a manual item, a pool item and a drop; an
  unleveled item; the replaceable score and stats file; `exceptions`; a
  range with a scale of 0 and of 2; the order of `Npc.die` (a drop rule
  halves drops, the corpse holds the halved list, the cap still holds, and
  the `npc_die` notice sees the result); no corpse drops to the floor;
  decay destroys contents; the corpse cap removes the oldest; an item is
  never both dropped and destroyed; `/lootpoints` on a passing and a failing
  file. Mutation tests run through `scripts/capped` in a capped container.
- **Accessibility:** corpse and drop sentences are one short sentence, with a
  cap of five named things. The command uses sentences. Chance is not
  announced.

## Not decided here

- **Routing a note to the area's owner** (`area.owner` is a label only).
  Today every wizard with `bug.manage` sees it.
- **Who may loot a corpse and when** (the killer first, a party share, a
  timer). `can_take` and `can_loot` are hooks. ADR 0033 has the party.
- **Player death and player corpses.** A game rule.
- **Drop quality from the NPC's level.** A hook at `modify` can set it.
  Lode ships none.
- **A per-area or per-currency money scale.**
- **Loot points for players,** or for an item. Also for defenses: a monster's
  resistances are data on its file (ADR 0042), and the default score ignores
  them. A game that wants them writes `game/loot/score.lua`.
- **Wiring the encounter to `Npc.die`.** Decided in ADR 0040: the default
  `on_die` of an NPC calls `Npc.die`, from the event `living_die`. Its
  `Stats(def)` reads the life meter (the `vitals` entry of the configured
  life id).
- **Severed parts.** ADR 0041 adds `sever_drops` and a `missing` list in
  `origin()`, for games that use limbs.
- **Rare "unique" drops** and a drop ledger that says how many of an item
  exist. Unique gear is the owner's `exceptions` today.
