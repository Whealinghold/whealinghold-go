# ADR 0040: Combat, damage and death

Status: proposed. Nothing is built. Owner: Andy.

This ADR joins the parts that earlier ADRs left open: who hurts whom, how a
number of life goes down, and what happens at zero. The clock and the report
are built (`doc/lib/encounter.md`, `doc/lib/report.md`). The battle map, rows
and reach are the PRD (`doc/prd/tactical-combat.md`) and are not decided here.

## Context

Many ADRs stop at the same edge and say "combat decides":

- ADR 0020 names `living_damage` and says "damage waits for combat".
- ADR 0039 says "wiring the encounter to `Npc.die` is combat's decision".
- ADR 0033 needs a hook `is_down(party, who)` and leaves its meaning open.
- ADR 0019 says "the kind that a death emits waits for combat".
- ADR 0028 says a tick writes stats only if the game defines `on_gear_tick`,
  and that a game calls `Status.clear(who, "death")`.
- ADR 0016 and PRD question 20 leave open whether a hit interrupts a cast.
- ADR 0015 (counters), 0018 (reputation) and 0032 (kill steps) all wait for
  a kill event.

Facts we checked:

- The encounter clock is built. `Enc:act(f, action)` is empty, `in_melee` is a
  stub that answers `false`, and a round runs turn, report, `on_round`,
  melee scan. A hook that raises ends the fight with "error" (PRD R99).
- `doc/lib/conventions.md`: `std` owns relationships and events. It must not
  own quantities such as hit points or damage, or rules such as death. ADR
  0027 already allows a few numbers as mechanism (an item's level,
  durability and condition, a stack's count, a wallet's balance): Lode stores,
  saves and shows them, and never decides what they do.
- The pipeline (ADR 0020) can change any outcome by hooks, and a preview can
  say what would happen. Carried hooks (ADR 0028) let gear act on a hit.
- The report kit refuses an event sentence of more than 5 words with the
  shipped settings (`report.md`, "The word budget"). A fight that raises ends.
  So combat text must fit, and a long name must never end a fight.
- A player who drops in a fight stays in it as "gone" and can be hit
  (PRD R86, R102). `world.start` is the room where new characters appear.
- `recall` is a demo command. It is not a respawn.
- Systems call `who:skill_level(id)` (ADR 0027). ADR 0045 defines skills,
  with `Skills.use` for a player and `use_skill(id, target)` as the NPC
  entry.

Alternatives we weighed:

- **Lode holds no numbers at all.** The game writes hit points, clamping,
  saving, band words and the death flow. Every game repeats that work, and
  each repeats the accessibility work too. The owner's goal says the
  accessible way must be the easy way, so we did not take this.
- **A full combat system in `std`** (stats, formulas, a death penalty). It
  breaks `conventions.md` and fixes one genre. We did not take this.
- **Real-time combat with no round.** The report, the pace and the reader kit
  all stand on the clock. Dropping it would drop them. We did not take this.
- **Sequential damage, where the first to act can kill before the other
  acts.** The order then decides who lives, and a listener cannot see the
  order. We chose a round in which everyone acts and deaths settle at the
  end (see "The round").

## Decision

### What Lode owns

| Owner | Holds |
|---|---|
| Lode core | The flow: five event kinds, the combat fight, the meters (a bounded number with a name), the down and death steps, credit, and dull defaults |
| The fantasy kit | Names and sample rules: the meter `hp`, band words, damage type names (ADR 0042), regen numbers |
| The game | Every number that means something: damage, armour, chance, levels, what death costs, experience |

Lode knows no damage formula. It asks the game through hooks and a small
number of methods, and it works with dull defaults when the game gives none,
so a fresh checkout has a fight that can be played and tested.

The code is `lode/daemons/combat.lua` (`Combat`), `lode/util/vitals.lua`
(`Vitals`) and `lode/encounters/combat.lua` (the fight class). None of it is
in `std`. A game that never calls `Combat.start` sees no change (PRD R25).

### Vitals: named meters

A **meter** is a named number on a living, between a floor and a maximum. It
is mechanism in the sense of ADR 0027: Lode stores it, saves it, clamps it and
shows its band. It never compares it to a stat and never spends it by itself.

- **Config.** `game/config/vitals.lua` over `lode/defaults/vitals.lua`, merged
  by id. `life = "life"` names the meter whose floor means down. Each meter has
  `max` (default), `floor` (default 0), `start` (`"max"` or a number), `bands`
  (named ranges by percent, each with a `from`, as ADR 0022) and an optional
  `regen = { every = 5, amount = 1, in_fight = false }`. Lode ships one meter,
  `life`. The word "hp" is a kit word. A game may define more (`stun`, `mana`).
- **Maximum is asked.** `who:vital_max(id)` is a method the game may define
  (level and build change it). The default is the config number plus
  `Effects.value(who, "max_" .. id)` (ADR 0028), so a worn item can raise it
  with `grants = { max_life = 5 }`. A lowered maximum clamps the value. A
  raised one does not heal.
- **API.** `Vitals.get(who, id)` answers the value and the maximum.
  `Vitals.band(who, id)` answers the band name. `Vitals.spend(who, id, n)`
  takes a cost, or answers `false` and a sentence if there is not enough. The
  only writers of life are the events below. A game that spends mana through
  `spend` needs no event. `Vitals.change(who, id, delta)` is the raw write.
  ADR 0044 closes the door: it refuses a hooked meter unless the event daemon
  calls it with its token, and game code calls `who:receive_damage` and
  `who:receive_heal`.
- **Clamps and the round.** Outside a fight a write clamps to `[floor, max]`
  at once. In a fight the writes to a hooked meter are **summed during the
  round with no clamp**, and the clamp is made once, at the settle (see "The
  round"). During the round a read (`Vitals.get`, a hook) sees the committed
  value plus the sum so far, cut to the bounds for display. The prompt shows
  the committed value. A sum does not depend on order, so the net change of a
  meter, and the set of fighters who fall, are the same in any order of the
  actions. That holds for any hook that does not read the meter. A hook that
  does read it (a shield that absorbs) sees the order the clock fixes, which
  is join order, so the result is still the same every time. Each write is a
  finite number (the seal of ADR 0044), so a sum is finite. At the settle the
  value becomes `clamp(committed + net)`, and how far the sum went below the
  floor is kept as `depth`.
- **What an event answers in a fight.** Nothing is committed when a write
  applies, so `ev.result` (ADR 0044) reads like this: `dealt` is the raw
  amount after the hooks, so a hook that reacts to a hit (thorns, lifesteal)
  is not starved by a target that is already low. `before` and `after` are the
  view (committed plus the sum, cut to the bounds). `down` and `overkill` are
  **provisional**: a later heal in the same round can undo them, and only
  `living_down` is real. Outside a fight the write clamps at once, and
  `dealt` is what was taken.
- **Who landed the blow.** For each meter the fight records the source of the
  first write, in the clock's order, that took the view to or under the
  floor. That source is the `killer` of the `living_down`. The round has no
  "final hit" in any other sense.
- **A fighter who leaves** (`flee`, a removal, a destroyed object, a fight
  that ends with an error) has its sums committed at once, with the limb pass
  and the down check, and then it is out. A write made between two settles
  waits for the next one.
- **NPCs.** An NPC file says `vitals = { life = 30 }` (max and start), keyed
  by the configured life id (`vitals = { hp = 30 }` with the fantasy kit).
  ADR 0039's `Stats(def)` reads the entry of that id. A wound stays until a
  heal or a reset (ADR 0038 leaves the reset to a game hook).
- **Saved.** A player's values are one reserved field of the player document,
  `_vit`, a table of id to number, at most 16 (and one flag, see "Down and
  death"). The contract and
  `doc/driver/persistence.md` change first, as for `_cond` (ADR 0022). Maxima
  are not saved: they are asked at login. An NPC is not saved.
- **Regen.** Each meter with `regen` is filled by the pulse `regen` (ADR
  0017, group `player` or `npc`), as a heal (`source = "regen"`), so hooks see
  it. It is quiet (ADR 0020) and never speaks. A gear tick that changes a meter
  goes the same way: the default `on_gear_tick` turns each change to a declared
  meter into `living_heal`, or `living_damage` when it is negative (both
  `quiet`, ADR 0044).

### Fights are encounters

All combat happens inside an encounter. The clock, the pace, the report, `/last`
and the reader kit stand on it, and a combat with no round would lose all of
them.

- `Combat.start(a, b, opts)` makes a fight from the class
  `lode/encounters/combat`, which inherits `lode/std/encounter` and changes
  only `act`, `settle`, `on_round`, `check_choice`, `choice_line` and
  `default_action`. `std`
  stays free of combat. `opts` may pick another class, so a game can subclass.
- **Sides.** Each fighter has a side. `hostile(a, b)` is true when the sides
  differ (PRD R53). Three or more sides work.
- **Starting.** The command `attack <target>` (the word comes from `texts`, and
  the name is open with PRD question 18) checks `can_attack`, then starts a
  fight or joins the target's fight on the opposite side. Lode ships no
  aggression: an NPC that starts a fight is the game's own hook or routine
  (ADR 0038) calling `Combat.start`.
- **Nobody is pulled in.** A party member is not added to a fight by a
  teammate. Each joins by their own `attack` or `assist <name>`. One fight at a
  time (PRD R55).
- **No player against player by default.** `can_attack` refuses it, with a
  sentence. A game turns it on in `game/config/combat.lua` with `pvp = true`
  and then writes its own rules for where and against whom.
- **Bystanders** in the room hear one line when a fight starts and one when it
  ends. They do not get round reports.
- **Walking out is refused** while in a fight: "You are in a fight. Flee." This
  is a tunable default hook on `living_move` (ADR 0020). The PRD battle map
  replaces it, because there fleeing is moving away (PRD R41).
- **Melee and speed.** `in_melee` stays as it is until the battle map is
  built, so every fight runs at the slow speed (PRD R19). This ADR does not
  touch it.

### The action and the attack

A fighter's one action is what `/choose` stores (`encounter.md`, "Choosing").
The combat class understands three words, passes skill verbs on, and
refuses the rest:

| Word | What happens |
|---|---|
| `hold` | Nothing. It is a player's default action (PRD R23). |
| `attack <target>` | `Combat.attack(f, target)` |
| `flee [direction]` | `Combat.flee`, see "Ending and fleeing" |
| a skill verb | `use`, `cast` or a skill's own `verb` (ADR 0045): the words go to the skills daemon as the command would send them. `check_choice` runs phases 1 to 3 as a probe (the same as `can_use_skill`, with `skill_start` as a preview), so a refusal is spoken at choice time. `act` runs `Skills.use`. A bare `cast` is refused with the usage line of phase 1. |
| anything else | `check_choice` refuses with "You cannot do that." |

A skill that takes ticks is a timed action (ADR 0016). While busy, the
fighter's action is to continue. A new choice interrupts it only as ADR 0016
says: `attack`, `flee`, or a choice that starts another timed action.

**An NPC's turn.** An NPC does not use `/choose`. The combat class's
`default_action(f)` answers `hold` for a player, and for an NPC runs the pack
choice of ADR 0038 (N15 and N16 of `doc/lib/npc.md`), which may answer a
skill, `attack` or `flee`. When no pack skill matches, or the NPC has no
pack, it answers `attack` at `target(f)`. `target(f)` is a hook of the
combat class with a dull default: the fighter who last hit it, then the
first standing hostile by join order. So a fresh checkout's monster fights
back. A threat table is the game's.

**Targets have steady names.** Fighters with the same name get a number by join
order: "Goblin 1", "Goblin 2". A number is never reused or changed in a fight,
so a listener's memory stays true. `attack goblin` takes the lowest number that
can be hit, and the answer says which: "You will hit Goblin 1 this round."
A fighter may name an opponent it is already fighting even when it does not
see it (ADR 0050). The attack then has `sees = false`.

**`Combat.attack(attacker, target, opts)`** emits `living_attack` with
`data = { attacker, target, source, chance }` (ADR 0041 adds `zone`,
`aimed` and `skill`, and ADR 0052 adds `sees` and `seen`, two booleans
from `Senses.sees`, set in `base` so a `modify` hook can read them, and ADR
0051 adds `from_hiding` and `target_attention`, read before the event; a
hide ends in `apply`). It declares
`subjects = { "attacker", "target" }`.

| Stage | What runs |
|---|---|
| `base` | Lode's refusals: target not there, the attacker is down or dead, `can_attack`. A refusal cancels with one sentence. |
| `modify` | The game and the world: cover, range, line of sight, flanking, skill. Hooks change `chance`. |
| `cap` | Limits by hooks. |
| `seal` | `chance` becomes a whole number from 0 to 100. |
| `apply` | One roll with `Combat.random()` (one function, so tests seed it). A hit calls `target:receive_damage(spec)` (ADR 0044) for each item that `attacker:attack_damage(target, opts)` answers. |
| `after` | Counters, reputation and the like read the result. |

`attack_damage` is the game's method. It answers a list of
`{ amount, type, source }`, so a two-weapon hit or a burst is two entries. The
dull default answers one entry from config, `combat.unarmed = { amount = 1,
type = "hit" }`. `combat.base_chance` is 100 by default.

`Combat.preview(attacker, target, opts)` says whether a target can be hit and
what is in the way (PRD R15), with no roll and no write. It runs
`Events.preview("living_attack", ...)`, and then a preview of `living_damage`
for the first entry of `attack_damage`, with the same zone, so an immunity or
a blocking shield is told at choice time. Both run hooks only (ADR 0020), so
a class override of `receive_damage` is not part of it (ADR 0044). The amount
is spoken only with `combat_numbers`. A `/choose` on a target that cannot be
hit is refused with that reason and the earlier choice stays (PRD R68).

### Damage and healing

`living_damage` has `data = { target, attacker, amount, type, source, zone,
meter }`
and `subjects = { "target", "attacker" }`. It is the kind ADR 0020 and ADR 0028
already use as their example, so `rain_dampens_fire` and a worn `ember_ward`
work as written there.

- `base`: nothing in Lode. `modify`: resistance, armour, weather, a shield. The
  ADR 0042 ships the defense hooks (`amplify`, `immunity`, `percent`, `soak`)
  as tunable defaults.
  `cap`: a game limit. `seal`: `amount` is a whole number of 0 or more
  (`math.floor`), and is not above `combat.max_damage` (default 100000). If
  `spare` is set, it is also cut so that life stays above the floor.
- **Non-lethal damage has one field.** `spare = true` on the damage (a spec
  field of `receive_damage`, or `dot.spare` of ADR 0043) is the only way to
  stop a hit taking life to the floor. What happens at the floor is the
  `living_down` fields below (`die = false`, `survive`). There is no third
  way.
- `type` and `zone` are opaque words. `zone` may name a slot (ADR 0012) for a
  game that has hit locations. ADR 0042 gives `type` its data, and ADR 0041
  reads `zone`. With neither built, Lode reads neither.
- `apply` is one write of life. The event daemon passes its token only to
  the `apply` of the Lode kinds that write a meter (`living_damage`,
  `living_heal` and `living_down`), and `Vitals.change`
  accepts a hooked meter only with that token (ADR 0044). The `apply` of any
  other kind, a `game_` kind included, has none. In a fight the write is
  summed, not clamped (see "Vitals").
- Outside a fight there is no settle, so `apply` also clamps and checks the
  floor at once, as the settle of one event (see "The round").
- `after`: observers only.

`living_heal` is the mirror: `{ target, healer, amount, source }`, a seal of a
whole number of 0 or more, and an apply that clamps at the maximum. Regen is a
heal.

Two defaults are off, by the dull-default rule (ADR 0027). A hit does not
interrupt a timed action (this answers PRD question 20 and ADR 0016's open
point). A hit does not wear armour (ADR 0022). The fantasy kit ships
`living_damage.interrupts`, which calls `interrupt(target, "hit", attacker)` and
so lets the game's `interrupts` hook roll for concentration, and
`living_damage.wear`, which calls `Condition.wear`. Both are `after` hooks.

### The round

Every fighter acts once in a round (PRD R18), and the result must not depend on
who came first. So:

1. **Actions resolve in turn** in the clock's order. Damage and heals are
   summed into each meter with no clamp (see "Vitals"), so a heal of 10 and a
   hit of 10 net out the same in either order. A busy fighter's turn is to
   continue: the clock ticks its timed action there (ADR 0016), and an action
   that completes runs its effect at that turn, so its writes are summed
   before the settle like any attack.
2. **Nobody falls during the actions.** A fighter whose sum is at or under the
   floor still acts this round, because the others acted at the same moment.
3. **The settle.** A new hook of the clock, `Enc:settle(n)`, runs after the
   last action and before the report. It has the steps below. **Each step runs
   for all fighters, in join order, before the next step starts**, so a tick
   that hurts fighter A from fighter B's gear lands before A's commit:
   1. **Ticks.** Every source that ticks acts once, statuses and worn gear
      alike (ADR 0043). Their writes are summed like the others.
   2. **Limb commit.** Each limb meter (ADR 0041) becomes
      `clamp(committed + net)`.
   3. **Limbs.** The method `limb_down` for each limb that crossed its
      floor in that commit, in body order (ADR 0041). A vital limb adds one
      `force_floor` write to life (ADR 0041): at the life commit it sets life to
      the floor (or floor plus 1 with `spare`), and `depth` is taken from the
      sum before that write.
   4. **The commit.** Every other hooked meter, life included, becomes
      `clamp(committed + net)`. The sums are cleared.
   5. **Downs.** A fighter whose life **crossed** the floor in this commit
      (it was above, and is now at or under) gets one `living_down`, with the
      `depth`. It is emitted once for a fighter in one settle, whatever caused
      it (an attack, a tick, a through hit, a vital limb). A fighter who is
      already down at the start of the settle gets none. The mark is what
      `Combat.is_down` reads. It clears when life is above the floor at a
      commit, and when `living_down` applies with `survive` set.
   Downs, deaths and limb losses are in the report.
4. **The report** is sent, then `on_round`. A fighter who fell, and an NPC
   that died, are still in the books until now, so a player hears their own
   fall in the report.
5. **`on_round`** removes the fallen, moves a player who must respawn, makes
   the body of each NPC that died (see "Down and death"), then ends the fight
   if it is over (see "Ending and fleeing").

`Enc:settle(n)` has a dull default (nothing). `doc/lib/encounter.md` changes
first. A fight that has no combat class never calls it.

Outside a fight there is no round. A write clamps at once, and a tick, a fall
or a trap checks the floor right away, in the `apply` of `living_damage`,
with the same once-only mark. It is a settle of one event: after its writes,
first the limb pass (the method `limb_down`, whose `Limbs.lose` makes a
vital limb's `force_floor` write), then the life check, then `living_down`
(whose `apply` runs `living_die`). Each is a nested call or event, so it
runs at once, in this order, with its own follow-ups, before the next step
(ADR 0020, "When order matters, nest in `apply`"). A `living_damage` that runs
while a settle of one event is open (a `through` share, a `force_floor` write)
writes and does not settle again: the open settle's life check covers it. So an
NPC is never destroyed before its own limb pass has run.

### Down and death

`living_down` means "life reached the floor". `living_die` means "the living
dies". The default chain is down then die in one step. They are two events so
a game can stop between them (unconsciousness, a last stand) without touching
Lode.

**`living_down`**: `data = { who, killer, depth, die = true, survive = nil }`,
`subjects = { "who" }`.

- `modify`: a hook may set `survive = n` (the living stays at `floor + n`) or
  `die = false` (the living stays at the floor). `depth` is how far below the
  floor the sum went, for a rule such as "a huge blow kills outright". Both
  are data, so a preview
  is still pure. A game hook that does the last stand in one line
  (`ev.data.survive = 1`) needs nothing else.
- `apply`: `survive` sets life; `die` runs `living_die` nested (a nested event
  in `apply` is allowed by ADR 0020); neither leaves life at the floor.
- A living at the floor who did not die is **down**: `Combat.is_down(who)` is
  true. It cannot attack, and `can_attack` refuses it as a target ("Goblin 1
  is down."), so a listener is not drowned in blows on a body. What a downed
  player can do and how they get up are the game's. A game applies a status in
  an `after` hook (ADR 0028).
- ADR 0033's `is_down(party, who)` now defaults to `Combat.is_down(who)` or
  `who.dead`.

**`living_die`**: `data = { who, killer, contributors, cause, respawn = true }`,
`subjects = { "who" }`. One event for players and NPCs, so counters and quests
hook one place.

- `apply` calls `who:on_die(data)`.
  - For an **NPC** the default is `Npc.die(npc, { killer })` (ADR 0039), which
    applies the drop rules and the loot cap, makes the corpse, destroys
    the NPC and sends the notice `npc_die`. This is the wiring
    ADR 0039 left open. In a fight `apply` only marks the NPC `dead`: it
    cannot act or be hit, and it stays in the books, so the round report can
    still name it. `Npc.die` runs in `on_round`, after the report. Outside a
    fight it runs at once.
  - For a **player** it sets `who.dead = true`, and the respawn follows.
- `after`: `Status.clear(who, "death")` (ADR 0028), and the hooks of counters,
  reputation and quests. A `living_act` for a kill is the game's (ADR 0018).
- **Default player death loses nothing.** The respawn is
  `Combat.revive(who, { where = <room>, life = <percent> })`, so its write
  of life is a `living_heal` and has the token. It moves the player
  to `world.start` (or `death.room` in `combat.lua`) and sets life to
  `death.restore` percent of the maximum (default 100). The fall is in the
  round report, in the short form "You fall." In a fight, `on_round` first
  removes the player from the fight, and only then revives them and sends
  "You wake in <room>." So the waking is not fight text: it is sent to a
  player who has left the fight, outside the report, and the word cap of
  the report does not bind it. A game that
  wants a cost writes a `modify` hook that changes the data, and an `after`
  hook that takes things. We chose a dull default over a harsh one because
  Lode does not know the game, and a harsh rule that surprises a new player
  is the worst failure.
- **Death that stays.** A hook sets `respawn = false`. The player stays dead,
  in place, and what a dead player may do is the game's (`can_act`).
  `Combat.revive(who, opts)` (`life` as a number or percent, `where`) is a
  method, not an event kind (ADR 0020, "What earns a kind"), so a revive
  skill, a shrine or a timer has one call. It clears `dead`, moves the
  living to `where`, and runs a `living_heal` with `source = "revive"` up
  to `life`. A hook that wants a rule for revives only (a shrine that
  heals more) reads `source` on `living_heal`. A game changes the rest by
  overriding `who:on_revive(opts)`, which `Combat.revive` calls first; an
  answer of false and a sentence refuses. If the hooks leave life at the
  floor, the living is down (`Combat.is_down`), not dead.
- **A character who is away.** A fighter who dropped in a fight can fall. It
  respawns and is saved at the respawn room. On the next login "Welcome back.
  Your connection was lost." is followed once by "You fell while you were
  away." This needs one saved flag on the character, `fell_away`, the second
  reserved field.
- **A death outside a fight** (a tick, a trap) runs the same events at once.

### Credit

The fight keeps, in memory only, the damage each fighter did to each target.
At a death, `contributors` is the list of `{ who, share }` with `share` a whole
percent, and `killer` is the source of the write that took it to the floor
(see "Vitals"). For a status tick it
is the applier if that is live, else `nil` (ADR 0043), and `cause` names the
source. A contributor who left the fight still
counts. Lode rewards nobody: experience, loot rights and party shares are
`after` hooks of the game (ADR 0039 leaves loot rights to hooks). A corpse's
`origin().killer` is the killer's name (ADR 0039).

### Ending and fleeing

- **The fight ends** in `on_round` when fewer than two hostile sides have a
  **standing** fighter (neither dead nor down, `Combat.standing(f)`), with
  the reason `"won"` (or the game's own word). The clock's `on_end` says
  "The fight is over." A game may say more from `after`.
- **`flee`** calls `Combat.flee(who, direction)`. It is a method, not an
  event kind (ADR 0020, "What earns a kind"). It asks
  `who:flee_chance(direction)`, whose default starts at 100 and calls each
  config function in `combat.flee_rules` (merged by layer, ADR 0027), so a
  kit or a game can add a rule, for example one for a heavy load. A game
  class may override the method. `Combat.flee` cuts the answer to a whole
  number from 0 to 100, so no override can pass the bounds, and rolls. With no
  direction the fighter takes a random exit it may pass by the same walking
  rules, doors and gates included (ADR 0029, 0034). On success the fighter
  leaves the fight, walks, and hears "You flee north." On failure: "You fail to
  flee." and the action is spent. Followers follow by the ADR 0033 rule. Pursuit
  is the game's.
- With the battle map, `flee` is only a move away (PRD R41) and this rule is
  not used.
- `flee` is offered in every fight, so a player can always try to leave.
  It is not a promise of success: a game rule may set the chance to 0, and
  a room may have no exit the fighter can pass. Then the flee fails with
  its sentence ("You fail to flee."), and whether that may happen is the
  game's choice.

### What the player hears

The rules of `conventions.md` and `report.md` hold. Combat adds these.

- **One event, one sentence of 5 words or fewer.** The report kit refuses a
  longer one, and a refusal ends the fight (`report.md`). Each event has a
  full, a short and a shortest form in `texts.combat`, and `Combat` asks the
  kit whether a sentence fits (`Report.fits(text)`, a small function the kit
  gains if it has none) and uses the first that does. The shortest forms
  always fit, so combat never raises. The shipped forms carry no article:
  "Goblin 1 hits you." "You hit Goblin 1." "Goblin 1 misses you."
  "Goblin 1 falls." "You fall."
- **Names keep their number.** A name is the fighter's name and its steady
  number ("Goblin archer 1"). A name too long for the sentence is replaced by
  `texts.combat.foe` and the fighter's **fight number**, its place in join
  order among all fighters: "Foe 3". Every fighter has one, it never changes
  in the fight, and `attack foe 3` always works. The number is never cut.
- **A reason is its own event.** A reason an author adds with `ev:say` is not
  joined to the main sentence (that would pass 5 words). It is sent as a
  second event of 5 words or fewer, right after the main one, one priority
  lower. At most two reasons are sent for an event. The rest go to the log. A
  reason that does not fit is logged and counted, never raised. This replaces
  the "one joined line" of ADR 0020 for combat events.
- **Numbers.** The report carries no damage numbers by default. Your own life is
  in the prompt as a field `{life}` ("Life 20 of 30", `Text.pair`), and the
  state of others is a band: "Goblin 1 is badly hurt." A band is told once for
  each change, never for each hit (as ADR 0022 does). A preference
  `combat_numbers` (off by default) adds the amount to hits you make and take,
  and the chance to the choice line, when the sentence still fits. The
  report builder is the place where this is decided, not the game.
- **Priority** (`report.md`): what happened to you is first and cut last. A
  fall is priority 9 for everyone. A band change 6, a hit between others 4, a
  miss 3, a line of flavour 1 (ADR 0038 battle lines).
- **Never cut.** The report kit cuts any event once the budget is full, and
  priority only orders the cuts. So a fall, and the loss or disabling of a
  limb (ADR 0041), are sent with `keep = true`, a flag the kit gains: a kept
  event is never cut, and the budget counts it first. A reason, a hit and a
  band change are never kept, so a round with many blows still fits.
- **Quiet events.** A regen heal, a tick outside a fight and a `through`
  share say nothing (ADR 0044). The sentence of their parent covers them.
- **No timers, no counts** in any line (PRD R65, R69).
- **The prompt** shows the committed value, so it is the same through the
  round and changes when the settle commits.

### Laws

- Outside a round every meter is within its bounds after every write, and
  after each settle life is within its bounds for every fighter.
- **Order:** with rolls fixed and no hook that reads the meter, any order of
  one round's actions gives the same net change for every meter and the same
  set of downs. With such a hook, the result is fixed by join order.
- A `living_down` is emitted once for a crossing and not again while the
  fighter stays down. Every one ends in a death, a survival, or a down state.
  No fighter is both dead and in a fight after `on_round`.
- A dead fighter never acts again. A downed fighter cannot attack.
- A fight with fewer than two hostile sides that have a standing fighter is
  over at the end of the round, and a downed fighter never keeps it going.
- A refused `/choose` keeps the earlier choice (PRD R68).
- No sentence is refused by the report for a name of any length, and no
  sentence has more than 5 words.
- A player's meters survive a save and load. An NPC's do not.
- A game with no `Combat.start` is unchanged (PRD R25).

## Consequences

- **No driver change.** The lib work is `Combat`, `Vitals`, the combat fight
  class, five event kinds (`living_attack`, `living_damage`, `living_heal`,
  `living_down`, `living_die`), the methods `Combat.flee` (with
  `flee_chance` and `combat.flee_rules`) and `Combat.revive` (with
  `on_revive`), the `vitals`
  and `combat` configs, `texts.combat`, the `{life}` prompt field (one per
  meter), the `combat_numbers` preference, `attack` and `flee` commands, two
  reserved player fields (`_vit` and the flag `fell_away`), `Report.fits`
  and the `keep` flag of the report kit (`doc/lib/report.md` changes
  first), the NPC turn and `target(f)`, a guide in `doc/lib/`, and help
  topics.
- **`conventions.md` also gets an exception** for `receive_damage` and
  `receive_heal`: two policy functions with a dull default that hand an opaque
  `spec` table to a door Lode installs. Std reads nothing in the table, holds
  no number and has no sentence (the refusal has a code, and Lode words it).
  Defaults such as `aim.penalty`, `through` and `combat.unarmed` are dull
  defaults a game overrides, not rules.
- **What `std` gains, for ADRs 0040 to 0044 together:** the hook
  `Enc:settle(n)` (dull default: nothing), the methods `Living:receive_damage`
  and `receive_heal` (dull default: a refusal, delegating to a util as `std`
  already does for species, ADR 0044), and `remove_slot` and `restore_slots`
  (ADR 0041). The contracts in `doc/lib/encounter.md` and `slots.md` change
  first.
- **`conventions.md` and ADR 0027** add "vitals: named bounded meters" to the
  list of quantities that Lode holds as mechanism. A meter is never compared to
  a stat. Lode still has no hit point, no damage formula and no death penalty.
- **The prelude** and schema get a `vitals = { }` field for NPC files.
- **Amends:** ADR 0039 (wiring is decided, and `Stats(def)` reads the life
  meter), ADR 0028 (the default `on_gear_tick`, and death clears statuses by
  default), ADR 0033 (`is_down` default), ADR 0019 (an avatar's death is
  `living_die`), ADR 0016 (a hit does not interrupt by default, and a
busy fighter's action is ticked and completes at its turn), ADR 0020
  (the first kinds that ship now include the five above), ADR 0027 (one
  metric name, the build order, the list of mechanism quantities), ADR 0015
  (counters hook `living_damage` and `living_die`), ADR 0018 and ADR 0032
  (reputation and kill steps are `after` hooks on `living_die`), ADR 0022
  (armour wear on a hit is a kit hook), and ADR 0025 (a corpse's `origin()`).
  Each gets a line that points here. The PRD's list of out-of-scope items
  (damage, death) stays true for numbers and rules. This ADR adds the flow only.
- **Build order.** After ADR 0020, with 0016 and 0028 for skills, statuses and
  regen. It needs no battle map. ADR 0039 and ADR 0038 can then be wired to
  a real fight. The battle map (PRD U1, U2, U7) comes after and replaces
  `in_melee`, the walk refusal and `flee`.
- **Metrics:** one name, `combat{event}` (ADR 0027), with 8 values: `attack`,
  `hit`, `miss`, `damage`, `heal`, `down`, `die` and `flee`. No meter, type,
  skill or fighter is a label. ADR 0027 keeps the running count of names.
- **Tests:** the laws above with lexlegis, with and without the fantasy kit and
  with the chip-and-module fixture of ADR 0027 (a cyberpunk game has no hp);
  the kit's `interrupts` hook and ADR 0042's defense hooks with a table of
  cases; preview against the real roll; sentences for names of 0, 1, 2 and 40
  words, never over 5 words; an NPC with no pack attacks and one with a
  pack and no usable skill attacks; a player who falls while gone;
  `respawn = false`
  and `revive`; a heal of 10 and a hit of 10 from 25 of 30 in both orders
  (both give 25); a downed fighter with a standing enemy (the fight ends, and
  no second `living_down`); an NPC that dies in a fight is in the report and
  gone after it; an NPC killed by a tick outside any fight; a flee with no
  open exit. Mutation tests run through `scripts/capped` in a capped
  container.
- **Accessibility:** short steady sentences with no article, your own numbers
  in a fixed place (the prompt) and the rest as bands, stable target numbers,
  a fall that is never cut, `flee` offered in every fight, no player against
  player unless the game says so, and no timers. The round has a fixed shape,
  so a listener learns it.
- **Lint** (`check-game`): an NPC with no `vitals` in a game that has combat;
  a `texts.combat` sentence too long for the report kit; a meter with `max`
  under its `floor`; a band list that does not start at 0; a `hook` on
  `living_down` that writes state in `modify`.

## Not decided here

- **Limbs and severing.** ADR 0041 reads `zone` and adds limb meters, for
  games that want them. Without it `zone` stays unread.
- **The battle map,** reach, rows, cover and line of sight (PRD). This ADR
  gives them the seams: `modify` hooks on `living_attack`, `in_melee`, and the
  `flee` rule that a map replaces.
- **Whether 5 words is right.** The forms above fit the cap, but they are
  short, and a long name becomes "Foe 3". Whether the floor of 12 words should
  rise needs real listeners (PRD question 16).
- **Player against player:** where, between whom, how a duel starts and what a
  loss costs. The default is refused.
- **What a death costs,** ghosts, corpse runs, resurrection, and a player
  corpse (ADR 0039 N37). Only the events and `Combat.revive` exist.
- **Initiative, surprise and ambush.** All act together in a round.
- **Threat for NPCs.** ADR 0038's `intents` pick what to do, and the dull
  `target(f)` of "An NPC's turn" picks whom. A threat table is the game's.
- **Pets, summons, charm and allies that join by themselves.**
- **Experience and levels.** Lode has none. `living_die` and `contributors` are
  the place to hang them.
- **Offline regen.** A character who logs out hurt is not healed for the time
  away. A game hook at login may do it.
- **Surrender.** Non-lethal damage is `spare` and `die = false` (see
  "Damage and healing"). A surrender rule is the game's.
- **Friendly fire and area effects** (PRD R16). Hostility is the side rule
  only. A room-wide target (ADR 0045's `room_enemies`, `room_allies`) needs
  no map. An area or a range by position needs the map.
- **Spectators** who want round reports.
- **Command names** (`attack`, `flee`, `assist`), which are open with PRD
  question 18.
