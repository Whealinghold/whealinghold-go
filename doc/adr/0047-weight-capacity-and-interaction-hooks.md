# ADR 0047: Weight, capacity, fixed items and interaction hooks

Status: proposed. Nothing is built. Owner: Andy.

An item has a weight. A living may have a capacity. Some items cannot be
taken. Items and livings have named hooks for the things a player does to
them (take, drop, give, examine) that an author overrides. Lode supplies the
numbers, the gates and the events. The game supplies the formula for what a
character can carry and every penalty for carrying too much.

Words such as feather, strength and bag of holding are example words only.
Lode names none of them (ADR 0027, vocabulary).

## Context

Facts we checked:

- The item schema already accepts `weight` (a number) and nothing reads it.
  `doc/lib/objects.md` and the example key set it to 1.
- `Object:move` asks `dest:accept(what, from)` and then `from:release(what,
  dest)`, calls `move_object`, and then notifies `on_leave`, `on_enter` and
  `on_moved` (object-model contract, L2). `Living:accept` only caps
  persistent items (rule 7). One gate already covers take, give, loot,
  crafting and shop buys.
- `Living:take` refuses a living thing and nothing else. Its hooks are
  `on_get` and `on_drop`, called after the move, with the player only. The
  hook fields the prelude allows are a fixed list (contract, L12).
- `lode/util/hooks.lua` has `ask` (a `can_*` hook: `true` or a reason of at
  most 200 bytes) and `notify` (an `on_*` hook: failure is logged and changes
  nothing). The wearer uses both (`can_wear`, `on_wear`).
- ADR 0020 names `item_take` as a kind and says a drop is not one: the
  room's `accept` decides it. The per-object hooks of `lode/util/hooks.lua`
  stay. ADR 0039 and `doc/lib/npc.md`
  say a corpse is not taken by default, and that `can_take` is a hook. No
  such hook exists.
- ADR 0023 has stacks and says "a pack that fills up ... needs its own ADR".
  It uses `mass` for a material property because an item already has
  `weight`. ADR 0035 weighs money with `Money.weight` and gives coin weights
  of `0.02`. It leaves carry capacity to a game rule that reads it.
- ADR 0027 allows a few numbers as mechanism: Lode stores them, saves them,
  shows their band, and never compares one to a stat or spends it on its own.
- `doc/lib/conventions.md`: `std` owns relationships and events, plus policy
  functions with a dull default. The game owns quantities and rules of play.
- The lib runs on Lua 5.1. Numbers are doubles, exact as whole numbers to
  about 9e15.

What an author needs:

- A number on an item and a limit on a character, with nothing else to write.
- A spell or skill that makes a load lighter for a while, and an item that
  is always lighter inside (a bag of holding), without editing Lode.
- A statue, a fountain or a corpse that cannot be picked up, in one field.
- A hook named for what happened, on every object, that the author fills in.
- A rule that the game fully owns: how strong a character is, what being
  loaded does to speed.

What a screen-reader player needs:

- Weight said as a number and a comparison, once: "12 of 40".
- A refusal that says how much there is room for.
- Nothing that changes while they listen, and no timer.

Alternatives we weighed:

- **Capacity as a game rule only** (ADR 0035's position). Every game then
  writes the same `accept` override, and shops, loot and crafting each
  invent their own check. One gate in Lode, with a dull default of no limit,
  costs a game that does not want it nothing.
- **Fractions for weight.** ADR 0035 used `0.02`. Sums of doubles that are
  not whole drift, and a comparison at the edge of a limit then depends on
  the order of addition. Whole numbers in a small unit are exact.
- **A flag check in `Object:move`** for an item that cannot be taken. It
  would stop scripts, NPCs and wizards as well. The rule is about a player
  picking something up, so it belongs in the take path.
- **Weight changed by a skill as a new item class.** A grant on a source
  (ADR 0028) reaches every character and needs no class.
- **A saved modifier set by a call** (`Weight.mod(obj, id, pct)`). Nothing
  would remove it when the skill or status that set it ends, and it would
  survive a reboot. A grant is computed from the living's sources, so it
  ends when its source does.

## Decision

Weights are whole numbers. A capacity is a whole number. A modifier is a
percent. The one place that sums a load is `lode/util/weight.lua`. The gate
is `accept`. The take path checks `fixed`. No driver change.

### Weight

- An item's `weight` is a whole number of at least 0, in the game's own unit.
  Lode reads it as a number and never as grams or pounds. A `weight` that is
  not whole, is negative, or is above `weight.max_item` (default 1e6) is an
  error in `just check-game`, and is treated as 0 at load with one log line.
- **`Object:weight()`** returns the object's own weight and nothing inside
  it. The default reads `self.weight` (0 if unset) and, for a stack (ADR
  0023), multiplies by its `count`. `money_item` overrides it with
  `Money.weight` (ADR 0035). A class may override it. That is the rule for
  "this item is heavier at night", and it stays a game rule.
- **`Weight.of(obj)`** is `obj:weight()` plus `Weight.of` of everything the
  object holds, then the object's `weight_mods` (below), rounded **up**, so
  weight is never lost to rounding. It visits at most `weight.walk_cap`
  objects (default 500). Past that it stops, counts `walk_cap` and reports
  the sum as over any limit, so a huge pile cannot run out the time limit
  and cannot be carried.
- **`Weight.load(who)`** is `Weight.of` of what `who` carries, without the
  body of `who`, plus `Money.weight(who)` if money is built, then the
  living's `weight_pct` grant (below), rounded up. Worn items count unless
  `weight.counts_worn = false`.
- ADR 0035's coin weights are whole numbers too. Its `0.02` examples are
  replaced by whole numbers in a smaller unit (ADR 0035 is amended).

### Modifiers: how skills and spells change a weight

A **modifier** is a percent that is applied to a weight. Modifiers are
data, never state set by a call, so nothing has to remove them and nothing
is saved:

- **On an item: `weight_mods`,** class data in the item file. It changes
  that item and what is inside it. A bag of holding is
  `weight_mods = { holding = 25 }`. All entries multiply.
- **On a living: the grant `weight_pct`** (ADR 0028). A source that grants
  `weight_pct = -30` makes the load 30 percent lighter. `Effects.value`
  sums the grants of every source, and the load is scaled by
  `100 + that sum` percent. A lightening spell is a status with the grant,
  so it ends when the status ends, and a player's status is saved by ADR
  0028's rules. A worn charm that lightens the load is an item with the
  grant.
- A result is clamped to 0 up to `weight.mod_max` percent (default 1000).
  A percent of 0 makes the object weigh 0.
- **One item lighter for a while** (a feather charm on one sword) is per
  copy state, which Lode does not hold. A game that wants it saves its own
  state and overrides `Object:weight()`.
- **The band stays right.** A tunable default subscriber of the
  `gear_change` notice (ADR 0028), `lode/notices/gear_change/burden.lua`,
  calls `Weight.touch(who)`, because a change of sources can change
  `weight_pct`. With no `Gear`, there is no grant and no notice.

### Capacity

- **`Living:capacity()`** returns a whole number, or `nil` for no limit. The
  default returns `weight.capacity` from the config, and `nil` when that is
  not set. A game class overrides it to read its own stats. That is the
  dull default of `conventions.md`: Lode reads no stat.
- A container item may set `holds = n`: a whole number, the most weight that
  it holds, counting what is inside it. Nothing is the default.
- **The gate.** `Weight.fits(dest, what, from)` checks `holds` of `dest` and
  of each container above it, and the capacity of the first living above.
  If `from` is already inside that same living, its check is skipped, because
  nothing new entered. It returns `true`, or `false` and a spoken reason.
  Lode's `accept` for a living and for a container call it. A game's own
  `accept` should call it too, or it turns the rule off.
- **Force.** `Object:move(dest, opts)` takes `opts` and passes it to `accept`
  and `release` as the last argument. `opts.force = true` makes Lode's capacity
  and `holds` checks allow, and ADR 0048 adds a closed container and
  `max_items`. It never skips the driver's own refusals (a loop, too deep, a
  dying place). It is for moves that must not fail because a
  limit shrank: loading saved items, an NPC's loadout at spawn (ADR 0039),
  loot falling to the floor, and a staff move. A shop buy, a give and a take
  do not force.
- **Over the limit is legal.** A limit that falls (a spell ends, strength is
  drained) never drops an item. The character is over capacity. Nothing more
  can enter until they are under it. Moving an item out is never checked.
- **Refusal.** One sentence with both numbers: "You cannot carry that. It
  weighs 8 and you have room for 5." A container says: "It will not hold
  that." An over-limit character gets room 0.
- **Stacks.** A take of part of a stack is checked for the part. A part that
  does not fit is refused, never trimmed, and the sentence says how many fit:
  "You can only carry 2 more." A game that wants trimming writes a hook.

### Burden

Burden is the load as a percent of capacity, shown as a named band. It exists
only for a living with a capacity.

- Bands are data in `game/config/weight.lua`, merged by id (ADR 0027):

      bands = {
        { id = "light",    from = 0,   name = "lightly loaded" },
        { id = "burdened", from = 75,  name = "burdened" },
        { id = "full",     from = 100, name = "fully loaded" },
      }

  `from` is the low end of the band, in percent of capacity. Lode's default
  has these three. A kit or a game replaces them. The band `name` is what
  is spoken, and the `id` is never shown.
- **`living_burden`** is a notice (`Events.notify`, ADR 0020), not a kind:
  nothing changes the band, others only hear it. It is sent when the band
  of a living changes. Data: `who`, `from`, `to` (band ids), `load`,
  `capacity`. A game subscribes in `game/notices/living_burden/` for speed,
  stamina or fatigue. Lode writes the new band in memory. The band is not
  saved and is worked out again at login. Lode ships no penalty.
- `Weight.touch(obj)` finds the living above `obj` and recomputes its band.
  `Object:move` calls it for the old and the new environment after the
  notifications. A game calls it after it changes a capacity. With no
  capacity it returns at once, so a game with no limit pays one check for
  each move.
- A player hears one sentence when the band rises: "You are burdened." It is
  from `texts.carry`. A band that falls is quiet unless `texts` gives it
  words. An NPC hears nothing.

### Fixed items

- An item may set `fixed = true`, or `fixed = "It is bolted to the floor."`.
  Either makes the item refuse the take path. The default sentence is
  `texts.carry.fixed`, "You cannot take that."
- It is checked by `Living:take` and by any command that picks something up
  (ADR 0023's `get 3 iron` uses the same path). It is **not** checked by
  `Object:move`. A script, an NPC, a quest reward and a wizard can still
  move a fixed item.
- A fixed item already in a pack (a script put it there) can be dropped.
  Whether a fixed item shows in the room's item list is not changed here.
- The corpse of ADR 0039 is `fixed` with its own sentence. The hook
  `can_take` that `doc/lib/npc.md` mentions is the one below.

### Reach

`Living:reaches(item, opts)` is the one rule for "an item that this living
can use where it is". It answers true when the item is in the living's
pack, or inside a holder (ADR 0048) that is, at any depth, and every holder
on the way is open (it has no `lock`, or its lock is open). An equipped
item itself is never in reach. The contents of a worn holder are. With
`opts.floor = true`, an item that lies on the floor of the living's room,
not inside anything, is in reach too. Crafting inputs (ADR 0024) and
consumables (ADR 0049) use it without `floor`, and salvage (ADR 0025) with
it. Without ADR 0048 there are no holders, so it means "in the pack".

### Interaction hooks

Every item and every living has these methods, except `on_examine`, which
every object has. A room does not inherit `can_take` or the rest. Each has a
dull default, so an author overrides only what they need. They are also
fields in an `item { }` or
`npc { }` call.

| Hook | Kind | Arguments | Called by | Default |
|------|------|-----------|-----------|---------|
| `can_take` | ask | `who` | `Living:take`, before the move | `true` |
| `can_drop` | ask | `who` | `Living:drop`, before the move | `true` |
| `can_give` | ask | `who`, `to` | `Living:give`, before the move | `true` |
| `can_receive` | ask | `item`, `from`, `count` | `Living:give`, on the receiver (ADR 0055) | a player `true`, an NPC `false` |
| `on_take` | notify | `who`, `from`, `count` | after a successful take | nothing |
| `on_drop` | notify | `who`, `to`, `count` | after a successful drop | nothing |
| `on_give` | notify | `who`, `to`, `count` | after a successful give | nothing |
| `on_examine` | notify | `who` | when `who` looks at it | nothing |

- **Ask hooks are pure.** They return `true`, or a short sentence that is the
  reason. They write nothing. The reason is escaped and at most 200 bytes
  (`Hooks.ask`). An error, or any other return, refuses with "You can't do
  that."
- **Notify hooks may write.** They run after the move and cannot undo it.
  A failure is logged (`Hooks.notify`).
- `count` is the size of the stack that moved (1 for a single item).
- **`on_get` stays** as an alias for `on_take`, so existing items work. If an
  item has both, `on_take` runs, and the lint warns.
- **Where they run.** The three `Living` methods (`take`, `drop`, and the
  new `give`) are the only path. A loot, a shop or a quest that moves an
  item and wants the hooks calls them, or calls `Hooks` on the same names.
- **The order in `take`, once.** The first refusal stops with one spoken
  sentence and changes nothing:
  1. find the item, and refuse a living one;
  2. `fixed`, then the item's `can_take`;
  3. the event `item_take` (below): `modify` holds game rules and may
     cancel, and `apply` is the move, whose `accept` checks capacity;
  4. the item's `on_take`, after `apply` and before the `after` stage;
  5. a save of the destination, if persistent.

  `give` follows the same steps with its own hooks, and adds the receiver's
  checks of ADR 0055 (`can_receive` and consent, kept by the `item_give`
  seal, ADR 0020). `drop` has no event (ADR 0020, "What earns a kind"):
  after the item's `can_drop`, step 3 is the move itself, and the room's
  `accept` decides, so a rule such as "nothing is dropped in the shrine" is
  the room's. The item's `on_drop` follows. A drop step of a quest (ADR
  0032) is checked from there: Lode's room calls `Quests.check` after a
  drop it accepted, when quests are built. Each check runs in one step
  only: the event's `base` stage has no shipped hook for `fixed` or the
  `can_*` hooks.
- **Two layers** (ADR 0020). These are per-object hooks: they answer "may
  this item do this, and what does it do?". A rule that is not tied to one
  object ("nothing is taken in a sanctuary") is a `modify` hook on the
  pipeline kinds below. A drop lands in one room, so its rule is that
  room's `accept`. ADR 0048 uses the same shape for equip.
- **The pipeline kinds** `item_take` and `item_give` wrap step 3 of `take`
  and `give`. Data: `who`, `item`, `from` or `to`, `count`,
  `reasons`. A game with no hooks pays one event for each take.
- `give <item> to <who>` is a command. It uses `Living:give`, which checks
  that the other living is in the same room. The receiver's capacity is
  checked by `accept`, with no force. **Amendment (ADR 0055):** the receiver
  is asked first (`can_receive`), an NPC takes only what its `wants` lists,
  and a give to a player is an offer that the player accepts. `item_give`
  data gains `via`, `receiver` and `consent`. The consent is kept by the
  `item_give` seal, and `receiver`, `item` and `consent` are fixed fields
  (ADR 0020).

### Commands and what the player hears

- `inventory` says what you carry, as now. With a capacity it adds one
  sentence: "Load 12 of 40." (`Text.pair`, spoken "12 of 40", ADR 0027).
- `examine` (`look at`) adds "It weighs 3." when `weight.show` allows.
  `weight.show` is `"auto"` (default: only when some capacity exists),
  `true` or `false`. A game with no limit hears no weight at all.
- Weight is **not** part of the item line (ADR 0027). The same item line is
  heard in every place.
- The words (`weigh`, "load", the refusals) are in `texts.carry`.
- A prompt field `{load}` may be added through the prompt's field registry
  (`doc/lib/prefs.md`). It says "12 of 40", and is not in the default prompt.

### Configuration

`game/config/weight.lua` over Lode's defaults, each kit, then the game:

    return {
      capacity = nil,         -- a whole number for every living, or nil
      counts_worn = true,
      show = "auto",
      max_item = 1e6,
      mod_max = 1000,         -- percent
      walk_cap = 500,
      bands = { ... },        -- see Burden
    }

Lode's defaults give no capacity, so a game with no file sees no change.

### Persistence

- The item's `weight`, `fixed`, `holds` and `weight_mods` come from its file.
  They are not saved. The `weight_pct` grant comes from the living's
  sources, which ADR 0028 computes, so no modifier is saved.
- Burden is not saved.
- Nothing else is new. The moved items already persist (ADR 0010, 0023).

### Tooling and lint

`Lint.register("weight", fn)` reports:

- a `weight`, `holds` or `capacity` that is not whole, or is negative, or
  above `max_item`;
- a `fixed` that is neither `true` nor a string;
- `fixed` on an item that a shop sells, a loadout or pool gives, or a recipe
  makes (an error: nobody could take it);
- an item with both `on_get` and `on_take`;
- a `bands` list that does not start at 0, is not ascending, or has a
  duplicate id;
- a `weight.show = true` with no capacity anywhere (a warning);
- a `weight_pct` grant that is not a number;
- a `holds` that is less than the weight of the item's own file contents
  (for example a chest that spawns a load it cannot hold).

### Metrics

One name, `carry{event}` (ADR 0027), with a fixed `event` label:
`refused_weight`, `refused_holds`, `refused_fixed`, `refused_hook`, `burden`
and `walk_cap`. Six values (ADR 0055 adds `refused_receiver` and `offer`).
No item or hook id is a label.

## Consequences

- No driver change. The work is `lode/util/weight.lua` (pure: `of`, `load`,
  `fits`, modifiers and bands), the `gear_change` burden subscriber,
  `Object:weight`, the interaction methods on `Item` and `Living` (and
  `on_examine` on `Object`), `Living:give`, `Living:reaches`, changes to
  `Living:accept`, `take` and `drop`, the `fixed`, `holds` and
  `weight_mods` fields and the new hook fields in the schema, the
  `item_take` and `item_give` kinds, the `living_burden` notice, `give`,
  `inventory` and `examine` text, `texts.carry`, the lint, a guide
  `doc/lib/weight.md`, and a builder help topic.
- **Contracts change first** (`AGENTS.md`). `doc/contracts/object-model.md`
  changes in L2 (`Object:move(dest, opts)`, `opts` passed to `accept` and
  `release`, `force`) and in L12 (the hook names and the fields `fixed`,
  `holds` and `weight_mods`). Its list of things left for later loses
  "weight and capacity". `doc/lib/objects.md`, `doc/lib/traits.md` (if it
  lists hooks) and `lib/lode/help/builder/items.md` follow.
- **Other ADRs are amended.** ADR 0035: whole weights, and the carry rule now
  lives here. ADR 0023: "weight and capacity" points here. ADR 0027: the
  build order, the `carry{event}` name, the vocabulary and the list of
  quantities that Lode holds. ADR 0046: a buy (a `wallet_pay` and an
  `item_give` run together) checks `Weight.fits` before any money moves,
  and a sale asks `can_drop`.
- `item_take` and `item_give` are on the closed list of kinds (ADR 0027).
  A drop is a method and a burden change is a notice, so they add no kind.
- **Soft dependencies only.** The hooks, `fixed` and weight need nothing
  else. The events and the notice need ADR 0020. Stack counts use ADR 0023
  and money uses ADR 0035 when they are built. A law runs with each absent.
- A game that writes its own `accept` and does not call `Weight.fits` has
  turned off capacity for that class. The guide says so, and the lint warns
  when a game `accept` does not mention it.
- Needs a lexlegis law with a model of livings, items, containers and a room
  over: `Weight.of` for nesting, stacks, money and modifiers, with the
  round-up; `weight_mods` multiply and clamp, a `weight_pct` grant that
  comes and goes with its source; `fits` for a living,
  a container and a container inside a carried bag, and the skip when `from`
  is inside the same living; a refused move that changes nothing; force and
  what it does not skip; a limit that falls while the character is over
  (nothing drops, nothing enters); a take of part of a stack; a give; the
  walk cap; burden bands at each edge, and one notice for each change; `fixed`
  through `take` and not through `move`; each hook's order in `take`, `drop`
  and `give`; an ask hook that raises; `on_get` as an alias; the pipeline
  kinds, with a `modify` that cancels; a drop that the room's `accept`
  refuses; and a reboot that leaves no
  modifier behind. It runs with no kit, with the fantasy kit and with the
  cyber test kit. It is checked with mutation tests through `scripts/capped`
  (`AGENTS.md`). A timeout cannot be tested in a law.
- Accessibility: weight is a whole number and a comparison in words, once
  ("12 of 40"). A refusal says both numbers. A band is a word and is spoken
  only when it changes. No timer, no colour, no weight in the item line.

## Not decided here

- **Containers as commands.** ADR 0048 gives the `container` form, `put`,
  `get from` and the contents list. `holds` and `accept` work for a script
  without it.
- **Encumbrance penalties.** Speed, stamina, a fumble chance. They are game
  subscribers of the `living_burden` notice. Lode ships none.
- **A strength formula.** The game overrides `Living:capacity`.
- **Volume** (how much room an item takes) as a second limit. It would add a
  second number to each item and a second refusal. It can follow.
- **Weight in the item line or in a list**, as a band word ("heavy"). The
  item line of ADR 0027 is left alone until players ask for it.
- **A maximum that one hand can hold,** and carrying by slot. That is a game
  rule over the slots of ADR 0012.
- **Dropping items when over the limit,** such as a collapsing bridge or a
  pack that splits. A game subscribes to `living_burden`.
- **Whether a fixed item shows in the room's item list.** A scenery flag
  may follow.
- **A `put` or a `throw` that moves an item between livings at range,** and
  the hooks for it. They use `item_give` and `can_give` or a new kind.
  ADR 0055 adds `can_receive`, which they will ask too.
