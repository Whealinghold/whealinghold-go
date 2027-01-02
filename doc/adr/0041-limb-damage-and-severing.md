# ADR 0041: Limb damage and severing

Status: proposed. Nothing is built. Owner: Andy.

This ADR is optional on top of ADR 0040. A game that turns it off, which is
the default, has one life number for each living and no limbs. A game that
turns it on gets limb meters for every living with a body, disabled limbs,
and, for monsters only, severing.

## Context

ADR 0040 gives a living a life meter and leaves `zone` on `living_attack` and
`living_damage` as an opaque word that Lode never reads. ADR 0012 gives every
living a body of slots, `{ id, kind }`, and a resolved body is runtime state.
The owner asked for limb damage that a mud owner can choose to use, and for
severing that works on monsters and never on players.

Facts we checked:

- A slot is a relationship (which part of whom), so `std` may own it
  (ADR 0012, `conventions.md`). A number of hit points on a slot is a
  quantity. It belongs in `Vitals`, not in `std` (ADR 0040).
- `Living:body()` answers the resolved body and `Living:refresh_body()` runs
  after `set_species`. A player's species is saved, and the body is rebuilt
  from it at login. An NPC is not saved at all. It is rebuilt at boot and at
  each reset.
- `Gear.exclude(id, fn)` (ADR 0028) skips any source for which a predicate
  answers true, and everything fitted in it. `Gear` never reads a limb.
- A `seal` in ADR 0020 is Lode code that only tightens data, and a game file
  cannot remove it. A hook is tunable by a game file.
- The `vitals` config of ADR 0040 allows a life meter to dip below its floor
  in a fight, and the sum below the floor is kept as `depth` (ADR 0040).
- `_vit`, the saved field of ADR 0040, holds at most 16 meters.
- The report kit takes about 5 words for an event (`report.md`).
- ADR 0039 makes a corpse carry `origin()` data, and lets drops be items or
  materials.

Alternatives we weighed:

- **Limbs as separate livings** (each with its own life and actions). It
  multiplies fighters, reports and turns. We did not take it.
- **Severing players too, with a regrow rule.** A saved body change needs a
  new saved field, a restore path and a rule for every way to come back.
  Excluding players removes all of it. It can be added later.
- **A hook that decides who may be severed.** A game file could then remove
  it. The owner's rule is firm, so it lives in the one write, `Limbs.lose`,
  which no override can skip.
- **Hit location as a table of percentages only** (no limb meter). It says
  where a blow landed but a limb can never be hurt or disabled. We did not
  take it, but it is what a game gets with this ADR off and a `zone` hook.

## Decision

### Opt in

- `game/config/limbs.lua` over `lode/defaults/limbs.lua`. With no `kinds`
  table nothing in this ADR runs: `zone` stays unset, no limb meter exists
  and no sentence mentions a limb. A game that never sets it sees no change
  (PRD R25).
- The settings are per **slot kind** (ADR 0012), merged by id, and `false`
  removes an entry of a lower layer. A kind that has no entry has no limb
  meter. The kinds are opaque words. Lode ships none. The fantasy kit ships
  `arm`, `leg`, `head` and `torso`, and the chip-and-module fixture of ADR
  0027 ships `module`.
- **One NPC may opt out:** `limbs = false` in its file (a construct, a boss, a
  ghost). A species may set `game.limbs = false` for the same.

```lua
-- game/config/limbs.lua
return {
  through = 25,            -- percent of a limb hit that also hurts life
  kinds = {
    arm   = { max = 12, weight = 3 },
    leg   = { max = 15, weight = 3 },
    head  = { max = 10, weight = 1, vital = true },
    torso = { max = 25, weight = 5, vital = true },
  },
  sever = { npc = true },  -- a player is never severed, in code
  aim = { penalty = 10 },  -- points off the chance; false forbids aiming
  -- aim = { penalty = 0, skill = "aimed_shots", needs = "effect:steady_aim" }
}
```

| Field | Meaning | Default |
|---|---|---|
| `through` | The percent of a hit on a limb that also goes to life. 0 to 100. | 25 |
| `max` | The limb's maximum. It is asked as `who:limb_max(slot)`, as for life. | required |
| `weight` | How likely an unaimed attack is to pick this slot. | 1 |
| `vital` | A limb at its floor drops life to its floor. | false |
| `aim` | Points off `chance` for an aimed attack at this kind. | the top `aim.penalty` |
| `sever` | Whether an NPC may be severed. A player never is. | `{ npc = true }` |

### Limb meters

- A limb meter belongs to one **slot** of one living. Its name is
  `limb:<slot id>`, for example `limb:arm_l`. It is made the first time the
  slot is hit, with the settings of the slot's kind. A living nobody hurts
  costs nothing. A world of NPCs costs what the fights cost.
- It uses `Vitals` (ADR 0040): the same floor, bands, clamp, speech and write.
  It is one more meter, so ADR 0040's rules for maximum, band words and the
  summed round hold for it, and a limb's sum may also go below its floor in a
  fight.
- **Bands** come from a config list, `limbs.bands`, with a neutral default:
  sound, hurt, maimed and disabled. Each is **one word**, so a limb sentence
  fits the report kit. `check-game` flags a limb band of more than one word.
- **Saved.** A player's hurt limbs go in `_vit`. The cap rises from 16 to 48,
  and only a limb below its maximum is written. The contract and
  `doc/driver/persistence.md` change first, as for `_cond` (ADR 0022). An NPC
  is not saved.
- **Regen.** A hurt limb is on the pulse `regen` (ADR 0017) only while it is
  hurt, and leaves when it is whole. A kind may set its own `regen`. Healing a
  limb is `living_heal` with a `zone`.

### Targeting a limb

A player can aim at one limb. This is a first-class feature, so it is built
for a listener: one grammar, one vocabulary, and a way to ask what can be hit.

- **`zone`** on `living_attack` and `living_damage` is read by Lode, but only
  when `limbs.kinds` is set. With limbs off, an aimed attack is refused with
  "You cannot aim here." and the player is never told a word they cannot use.
- **Grammar.** `attack <target> [at] <zone>` and the same tail for a skill:
  `/choose attack goblin 2 at left arm`. The target is matched first (ADR
  0040, steady names). Lode tries each split of the words, longest target
  first, and takes the first where the front names a fighter and the rest is
  empty or names one of that fighter's zones. So a fighter called "Goblin 2"
  and a zone called "left arm" never confuse each other. `at` is optional.
- **Names.** A zone is named with the words `wear` and `equipment` already use
  for a slot (`slotname` in `std/wearer.lua`: the kind, with a number when
  there are several, as "arm 1", "head"). A species may add
  `names = { arm_l = "left arm", arm_r = "right arm" }` so that players say
  left and right. The same words are used everywhere: the command, `/zones`,
  `look`, `/injuries` and the reports. This needs a small change to the
  species format (`doc/lib/species.md`), and a species with no `names` keeps
  the default.
- **A bare kind** such as `arm` is accepted when the target has one of them.
  With several it is refused with the list: "Goblin 1 has arm 1 and arm 2."
  A list over six names gives six and "and 3 more".
- **A zone the target does not have, or has lost,** is refused with the
  sentence of ADR 0040 ("Goblin 1 has no left arm."). The earlier choice
  stays (PRD R68). A **disabled** limb can still be aimed at. Only a missing
  one cannot. Limbs are lost in the settle (ADR 0040, "The round"), never
  between a choice and its action, so a valid choice is valid when it runs.
- **The answer to a choice** names the zone: "You will hit Goblin 1's head
  this round." An unaimed choice says "You will hit Goblin 1 this round."
- **Discovery: `/zones <target>`** (the name is open with PRD question 18)
  lists the target's zones in body order, one short line each: "Head.
  Arm 1, hurt. Arm 2." It shows only what the listener has been told: a band
  appears once the limb has been said to be hurt, and "disabled" or "missing"
  once said. `look` shows the same list for a fighter in the room. A fighter
  that is not in a fight is listed the same way.
  What has been told is kept in memory for each listener and target for the
  session, and is not saved. A fresh login starts from what `look` shows.
- **Who may aim, and at what cost, is the mud owner's.** Lode ships defaults
  and no opinion. Each is one setting, and each can be replaced by a hook:
  - **Turn it off.** `aim = false` in `game/config/limbs.lua` forbids aiming
    for everyone. Limbs still exist: unaimed hits still pick a zone, and a
    game may use `zone` hooks for its own rules. Leaving `limbs.kinds` unset
    turns off limbs altogether.
  - **Require a skill.** `aim = { skill = "aimed_shots" }` allows aiming only
    for a fighter whose `who:skill_level("aimed_shots")` is above 0 (the one
    skill seam, ADR 0027). A game with no skills system, or a fighter with no
    such method, has no skill, so nobody can aim. `check-game` warns when
    `aim.skill` is set and the game defines no `skill_level`. `aim.needs` takes
    a needs text (ADR 0029, for example `effect:steady_aim`) for a status, an
    effect or a tag. The two may be combined, and both must pass. A refusal is
    one sentence: "You cannot aim yet." The words are `texts`.
  - **The general rule** is a hook, `can_aim(attacker, target, zone)`, default
    true. It runs after the two settings above. A game writes any rule: a
    class, a stance, a weapon, a range, a kind of zone. Its refusal sentence is
    the reason.
  - **Penalties to hit.** The shipped default is a tunable `modify` hook,
    `living_attack.aim_penalty`, at order 40, which takes `aim.penalty` points
    (default 10) off `chance` when the attack is aimed. A kind may set its own
    (`head = { aim = 30 }`). An owner sets `penalty = 0` for none, or replaces
    or removes the hook by name, or adds a hook of their own at `modify`. The
    hook sees `data.aimed`, `data.zone` and `data.skill`, so a penalty that
    shrinks with skill is four lines. A skill may set its own `aim` number,
    which replaces the config number for that skill. The default is one
    opinion, not a rule: it is there so that aiming costs something until the
    owner says otherwise.
- **Preview.** `Events.preview("living_attack", ...)` runs for the zone too.
  A refusal (a shield covers the arm, the head is out of reach) is spoken at
  choice time as its reason. The chance is spoken only with `combat_numbers`
  on (ADR 0040).
- **A skill** gets the zone as `opts.zone`, already parsed, before it sees the
  rest of the words. A skill sets `zones = false` to say it cannot be aimed.
  A heal can be aimed at a limb too: `heal 1 at arm 2` calls `living_heal`
  with a `zone`, and the same grammar and refusals hold.
- **An unaimed attack** asks the hook `zone(attacker, target)`. The default
  picks one slot of the target by `weight`, with `Combat.random()`. It picks
  among slots that are not missing. A game replaces the hook for its own
  rules (a stance, a called shot).
- **An NPC aims** through the same hook, so a monster that goes for the legs
  is a `zone` hook in a behaviour pack (ADR 0038) and needs nothing else. It
  pays the same penalty as a player (PRD R37).
- **Preview and `modify` hooks work for each zone.** Cover, reach and a
  helmet are `modify` hooks on `living_attack` and `living_damage`, so "The
  shield blocks the arm." is a reason like any other (ADR 0020).

### Where the damage goes

`living_damage` with a `zone` hurts **two** meters. The main event has
`meter = "limb:<slot id>"` and the `zone`, and a limb meter is **hooked**
(ADR 0044) as life is. The limb gets the whole amount, and life gets
`amount * through / 100`, rounded down, as a nested `living_damage` with
`through = true` (ADR 0044), run from the main event's `apply` after the
limb write, so a hook sees both. Outside a fight it comes before the
settle of one event (ADR 0040), which then checks the limb and life in
that order. The nested event has no
`zone`, so it is not split again, and it inherits `spare` (ADR 0043). The
seal of ADR 0040 keeps both whole numbers of 0 or more. A game that wants
another rule changes `through` (0 means limb only, 100 means the limb takes
the hit and life takes the same), or writes a `modify` hook that changes
`amount`. Armour for a slot is a `modify` hook on that event. Lode ships no
formula.

With a `zone`, worn armour counts only if it covers the slot (ADR 0042).

A hit with no `zone`, and any hit when `limbs.kinds` is unset, is a plain
ADR 0040 hit on life. A tick has no zone unless its status sets `dot.zone`
(ADR 0043).

### Limb down

When a limb meter **crosses** its floor (it was above, and is now at or under)
at the limb commit of the settle (ADR 0040, "The round"), the combat class
calls the living's method `who:limb_down(slot, info)`, once. A limb that
stays at the floor gets no second call, and the mark clears when it is above
the floor again. Outside a fight it is called at once, from the `apply` of
`living_damage`, as the limb pass of the settle of one event (ADR 0040, "The
round").

A limb loss is not an event kind. One object decides it, so it is a method
(ADR 0020, "What earns a kind"). `info = { killer, type, depth }`.

- **The method.** The default `limb_down` asks each sever rule in the
  config list `limbs.sever_rules` (config functions merged by layer, ADR
  0027) whether to sever, and then calls `Limbs.lose(who, slot, { killer,
  sever })`. The fantasy kit ships the rule `cleave`: sever when the damage
  type is in a list and the limb fell past a depth, both numbers in config.
  A game removes or replaces it by name. A game or an NPC file may override
  the method. An override that returns without calling `Limbs.lose` holds
  the limb at the floor.
- **`Limbs.lose` is the one write,** and it holds **the rule of this ADR.**
  It sets `sever` to false if the living is a player, or `sever.npc` is
  false, or the kind or file says never (see "Severing"). It does this
  itself, so no override, rule or config can skip it: an override that
  does not call `Limbs.lose` writes nothing at all.
- **What it writes.** The slot is **disabled**, or **severed** if `sever`
  is still true. Then a vital limb lowers the living's life to its floor,
  in the same call, so it runs at once and before the life check. It is a
  `receive_damage` with `through = true`, `force_floor = true` and the limb
  as `source`, so the defense hooks of ADR 0042 do not run on it a second
  time. `force_floor` is applied at the life commit (at once outside a
  fight): it sets life to the floor (or floor plus 1 when `spare` is set, so
  a non-lethal bleed cannot kill by a vital limb), whatever the sum, and
  `depth` is taken from the sum before it. It emits no `living_down`
  itself: the life check of the same settle, or of the settle of one event
  outside a fight, emits it once (ADR 0040).
- **The notice.** After the write, `Limbs.lose` sends the notice
  `limb_down` (`Events.notify`, ADR 0020) with `who`, `slot`, `killer` and
  `severed`. It is for observers: a quest, a counter, a bleed status.

### A disabled limb

A disabled limb is a slot the living still has but cannot use. It is in the
body and in the meter, and it comes back by healing.

- **Its things stop counting.** Lode registers one predicate with
  `Gear.exclude("limb_disabled", fn)`: a source worn or held in a disabled
  slot gives nothing. `Gear` reads no limb, and with limbs off nothing is
  registered (the dependency runs one way, as ADR 0027 says).
- **A held item falls.** A weapon in a disabled grip slot drops to the floor.
  A worn item stays worn. It only stops counting.
- **The slot grants an effect.** A disabled slot grants `disabled_<kind>` (for
  example `disabled_arm`), with a count of slots in `Effects.value`. A game
  reads it as it reads any grant, for a movement rule or a penalty on a roll.
  The grant goes away at the next band above disabled.
- **Speech.** One sentence, told once: "Your arm is disabled." "Goblin 1's leg
  is disabled." It is never cut (priority 9 and `keep`, ADR 0040). A limb
  that comes
  back says "Your arm works again." Hits on a limb are not spoken
  for others, only its band change.

### Severing, for monsters only

**Who may be severed** is decided by one config value and nothing else:

- `sever = { npc = true }`. A game may set `npc = false`. **A player is
  never severed, and there is no config key for it.** `Limbs.lose` tests
  `is_player` itself, so no game file can turn it on. A `player` key is
  refused by `check-game` as unknown. If an owner ever wants player severing,
  that needs the restore path of "Not decided here", and a change to this ADR
  and to `Limbs.lose`.
- An NPC file or species with `limbs = false` is never severed (and has no
  limbs at all).
- A slot kind may add `sever = false` to say that kind is never severed (the
  torso, the head).

**What severing does.** When `Limbs.lose` writes with `sever` true:

1. The slot is removed from the living's body, **in memory only**. A new `std`
   call does it: `Living:remove_slot(id)`. It runs the normal `can_remove`
   hooks, drops anything worn or held in the slot to the floor, and calls
   `refresh_body` for the rest. It is one relationship change, so it fits
   `conventions.md`. Nothing is saved.
2. The limb meter is gone. An attack at that zone is refused: "Goblin has no
   left arm." The slot's grants and the disabled effect go with it.
3. The living grants `lost_<kind>`, counted for each missing slot, for a game
   to read. A living with no slot for a held thing cannot hold it.
4. **The severed part.** An NPC file may set `sever_drops = { arm =
   "game/items/severed_arm" }`. The part is cloned and put in the corpse
   (ADR 0039), or on the floor if there is none. The corpse's `origin()` gains
   a list `missing` of the slot kinds that were gone when it died. Butchery
   (ADR 0025) and a game's rules read it. Lode adds no rule for it.
5. The drop goes through the loot cap of `Npc.die` like any other (ADR 0039),
   so a valuable part has a loot cap, and a part with no `level` is refused as
   any unleveled drop is.

`set_species` makes a new body, so a severed slot comes back on a reset that
remakes the NPC. It does not come back on a heal. A game hook may call
`Living:restore_slots()` (a new `std` call, the same change in reverse).

**What it costs an NPC's behaviour.** A monster with no hand cannot wield. A
skill file (ADR 0045) names the slot kinds it needs in an optional
`needs_slot`, and the default `can_use` of phase 3 refuses when that kind is
gone or disabled, so `can_use_skill` answers false and a pack (ADR 0038)
does not pick it. Without `needs_slot` nothing changes. A routine that names a
verb the monster can no longer do is skipped and counted.

**Scores.** Loot points score the definition, not the live body (ADR 0039), so
severing never changes a score.

### What a listener hears

ADR 0040's rules hold: short steady sentences with no article, fixed priority,
no timers, no numbers unless `combat_numbers` is on.

| Event | Sentence | Priority |
|---|---|---|
| Hit on you, with a zone | "Goblin 1 hits your arm." | 8 |
| Your hit, with a zone | "You hit Goblin 1's head." | 8 |
| A limb is disabled | "Your arm is disabled." / "Goblin 1's leg is disabled." | 9 |
| A limb is severed | "Goblin 1's arm falls off." | 9 |
| A band change of a limb | "Goblin 1's arm is hurt." | 6 |

- **Every form is 5 words or fewer**, counting "Goblin 1's" as two. The side
  word ("left") is added only when the whole sentence still fits ("Goblin hits
  your left arm."), and is otherwise left out. The slot kind is always said,
  so a listener knows the kind, and `/injuries` says the side. A band word is
  one word. A name too long for the form becomes "Foe 3" (ADR 0040), and the
  number is kept. The "disabled" and "falls off" forms carry the fact and
  are sent with `keep` (ADR 0040), so the report never cuts them, and they
  have no shorter fallback that loses it. A hit has
  the fallbacks "Goblin 1 hits your arm." then "Goblin 1 hits you."
- **`/injuries`** is a plain command for a player. It lists every limb in body
  order, one short line each, with its band and "disabled" or "missing" by
  word: "Left arm, disabled. Right arm, sound." A target's state is told by
  `look`, in the same order, and only as bands. The words come from `texts`.
- **A prompt field** `{limbs}` reads "Limbs: 1 disabled" (it is empty when all
  are sound), so a fight's state is in a fixed place.
- No blow to an unseen limb is spoken for others. A reader never hears more
  than a sighted player sees.

### Tooling

- **Lint** (`check-game`): a `sever.player` key; a kind that is not a slot
  kind in any species; a `max` under the floor; a kind with `vital` and
  `sever` both true; a `sever_drops` kind with no limb entry; a `needs_slot`
  that names no kind; a `texts.limbs` sentence too long for the report kit.
- **`/zones <target>`** and `look` list a target's zones (see "Targeting a
  limb"). They show what the listener has been told, and nothing else.
- A builder command `limbs <living>` lists a living's meters, disabled slots
  and missing slots. It answers "why can this goblin not wield?".

## Consequences

- **No driver change.** The lib work is `lode/util/limbs.lua`, the `limbs`
  config, no event kind (the method `limb_down`, the write `Limbs.lose`,
  the notice `limb_down` and the config list `sever_rules`; ADR 0040's
  `living_attack` and `living_damage` now read `zone`), the `zone` hook,
  `Living:remove_slot` and `restore_slots`, a `Gear.exclude` registration, a
  `limbs` command and prompt field, `/injuries`, `/zones`, the aim grammar in
  the combat fight, an optional `names` map in the species format, a guide in
  `doc/lib/` and a help topic.
- **`std` gains two calls,** `remove_slot` and `restore_slots`, in the wearing
  trait (`lode/std/wearer.lua`). They change the resolved body in memory and
  nothing else. `doc/lib/slots.md` changes first.
- **Amends:** ADR 0012 (a body may lose a slot at run time, in memory only,
  and a species may name its slots),
  ADR 0040 (`zone` is read when limbs are on, the `_vit` cap rises to 48, and
  the settle has a limb commit and a `limb_down` pass),
  ADR 0028 (one more `Gear.exclude` predicate), ADR 0045 (`needs_slot` on a
  skill), ADR 0039 (`sever_drops`, and `missing` in `origin()`), and ADR
  0027 (one metric name, the build order). Each gets a line that points here.
- **Build order.** After ADR 0040, 0012 and 0028. It needs nothing else, and a
  game that leaves `limbs.kinds` unset pays nothing.
- **Metrics:** one name, `limb{event}` (ADR 0027), with 6 values: `hit`,
  `down`, `sever`, `refused` (`Limbs.lose` forced `sever` to false, or an
  aimed zone was not there), `restore` and `capped`. No slot, kind or species is
  a label. ADR 0027 keeps the running count of names.
- **Tests:** the grammar with a fighter named like a zone ("Arm 1" the
  goblin, "arm 1" the limb), with `at` and without, a bare kind with one and
  with several, a zone that is missing, disabled and never there, a split
  with no match, `aim = false` (aimed refused, unaimed still zoned), a
  required skill with and without `skill_level`, `aim.needs`, `can_aim`, the
  penalty for a kind, a penalty of 0, the hook replaced by name and removed,
  a skill
  with `zones = false`, a heal aimed at a limb, an NPC's `zone` hook paying the
  same penalty, `/zones` showing only what was told, and a species with no
  `names`; a law with a model of one living over hits, heals, downs, sever
  and restore, with and without limbs, and with the chip-and-module fixture;
  **a player is never severed by any hook, any order or any config a game
  file can write** (`Limbs.lose`, with a `player` key refused as unknown);
  `Limbs.lose` against a rule or an override that sets `sever`; a hit with no
  zone; an unaimed pick by weight with a seeded roll; `through` at 0, 25 and
  100; a held item that falls from a disabled hand; a worn item that stops
  counting and counts again on heal; `can_remove` refusing a drop;
  `remove_slot` of a slot that is not there; a severed slot that is attacked;
  a monster with no hand and a `needs_slot` skill; outside a fight, a hit on
  a vital limb runs `limb_down` before the life check, and the NPC's
  `limb_down` runs before its death; a corpse with `missing`;
  `sever_drops` over the loot cap; `limbs = false`; the save and load of hurt
  limbs; sentences for a name of 0, 1, 2 and 40 words. Mutation tests run
  through `scripts/capped` in a capped container.
- **Accessibility:** a limb is said once at each band change and never for each
  hit, the worst news (disabled, cut off) is never cut, `/injuries` reads in a
  fixed order, and a listener never hears more than a sighted player sees.
- **Cost:** about a dozen meters for a humanoid, made on demand. The saved
  document grows only for a player who is hurt.

## Not decided here

- **Severing players, and any restore for them.** A saved body change, a rule
  for regrowing, and a way to come back. There is no config value for it
  until then.
- **Regrowing a limb** on a monster in a fight, and a heal that restores one.
  `restore_slots` exists for a game hook, and Lode ships no rule.
- **Aiming for items,** for example disarming by aiming at a weapon. It is a
  game rule built on `zone` and `limb_down`.
- **Hit location from armour coverage.** Whether an unaimed blow avoids a
  covered slot is the game's `zone` hook. Lode picks by weight only.
- **Bleeding, infection and crippling over time.** They are statuses
  (ADR 0028) that a game applies from a subscriber of the notice
  `limb_down`.
- **Limbs that are not slots,** such as a tail the body does not list, or a
  second head. A species that lists a slot has a limb.
- **Prosthetics and replacement.** Wearing an item that covers a missing slot
  is refused today because no such slot exists.
- **The 5 word limit** of the report kit (ADR 0040) for a name with a limb:
  "Goblin archer hits your left arm" does not fit, so the fallback forms
  matter. It needs real listeners.
- **Limb damage for items, and for the doors of ADR 0034.** They have
  durability and condition (ADR 0022) already.
