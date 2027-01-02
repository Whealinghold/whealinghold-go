# ADR 0048: Item forms: equippable, wearable, wieldable, and the container trait

Status: proposed. Nothing is built. Owner: Andy.

`std` ships a small tree of common item classes, so an author does not
rebuild them in each game. An item file picks one with a `form` field. The
classes are named for what they do, never for a genre. A sword is a
wieldable with the tag `weapon`. A breastplate is a wearable with the tag
`armour`. Holding other things is not a branch of the tree. It is a trait
that any form can switch on with a field, so a worn backpack is one file.

Words such as sword, breastplate and chest are example words only. Lode names
none of them (ADR 0027, vocabulary).

## Context

Facts we checked:

- Items are flat. `lode/std/item` has one method, `changed()`. An `item { }`
  file builds a class whose parent is `lode/std/item`
  (`lode/std/prelude.lua`, `build`, taking `def.base` from the constructor).
  There is no weapon, armour or container class.
- Wearing exists and is built (ADR 0012, `doc/lib/slots.md`). An item with a
  `covers` list is wearable. The bookkeeping is on the living (`Wearer`:
  `wear`, `unwear`, `plan`, `wearing`), the state is `item.worn`, and the
  hooks `can_wear`, `can_remove`, `on_wear` and `on_remove` are on the
  wearer. An item has no hooks for being worn.
- The shipped slot kinds include `hand` and `grip`. ADR 0039 says a weapon
  goes in a `grip` slot, so there is no new mechanism for it. ADR 0041
  says a living with no slot for a held thing cannot hold it.
- ADR 0028 makes an item a source of effects only when it is worn or held.
  It adds the `item_equip` event. ADRs 0021, 0022 and 0026
  add level and grade, condition and sockets to items. A fitted thing, a
  tool, a station and a loot item use them too, not only worn gear.
- There is no container class. ADR 0034 says any object can hold others, and
  that a chest is an item that uses the lock trait. ADR 0039 makes a corpse an
  optional container. ADR 0047 gives `holds` and the `accept` gate.
- ADR 0007: a builder file is one call that names what kind of thing it is.
  No `setmetatable` and no `inherit` in a builder file.
- ADR 0027 (vocabulary): **kind** is a name for an event, and is not used for a
  class. **type** is a damage type, and is not an item kind. A slot also has a
  `kind`. So neither word may name an item's class.
- ADR 0027 (genre neutrality): `TestStdIsGenreNeutral` scans `std` for the
  words `sword` and `armor`, among others.
- `doc/lib/conventions.md`: `std` owns relationships and events. The game owns
  quantities and rules. A weapon's damage is a quantity.

What an author needs:

- Say what a thing is in one word, and get its behaviour: `form =
  "container"`, `form = "wieldable"`.
- One set of hooks for anything a character puts on, holds or installs, so a
  cursed ring, a cyber-limb and a shield use the same ones.
- Errors that say which field belongs to which form.
- Existing items and saved data keep working.

What a screen-reader player needs:

- The same short sentence shape for each action ("You wield the sword."),
  and a contents list that says its length first.

Alternatives we weighed:

- **Only fields and traits on one `Item`.** It is what exists. Every item
  carries every optional field, the schema cannot say which field goes with
  what, and a command has to test for each field to know what an item is.
- **Genre classes** (`Weapon`, `Armour`). They break the neutrality test, and a
  cyberpunk game would have to ignore them.
- **Sibling constructors** (`container { }`, `weapon { }`). Clear, but it adds
  a name to every builder's global table for each form, and a game cannot
  tell which one makes a base for another. One `item { form = ... }` keeps one
  loader and one schema.
- **Container as a branch of the tree.** With single inheritance a container
  cannot also be worn, wielded or consumed. A backpack, a belt pouch, a
  quiver and a hollow staff are among the first things an author builds, and
  each is two things. So holding is a trait (has-a, `doc/lib/traits.md`) and
  the tree stays about what an item is used for.
- **The word `kind` for the field.** It is taken (see the facts above). So is
  `type`. The word `form` is free.

## Decision

An `item { }` file may set `form`. The prelude builds the class from the
form's base. Each form has its own list of extra fields, checked by the
schema. No driver change.

### The tree

    Object
      Item                    form omitted, or "item"
        Container             form = "container"  (Item plus the holder trait)
        Equippable            form = "equippable"
          Wearable            form = "wearable"
          Wieldable           form = "wieldable"

    Trait: Holder             any form, switched on by a holder field

- `Equippable` is a child of `Item`. `Wearable` and `Wieldable` are children
  of `Equippable`. `Container` is `Item` with the `Holder` trait on. The files
  are `lode/std/equippable.lua`, `wearable.lua`, `wieldable.lua`,
  `container.lua` (a few lines) and the trait `holder.lua`. Each form has a
  flag (`is_equippable`, `is_wearable`, `is_wieldable`) in the pattern of
  `is_living`, and `Item:form()` returns the id as a string. A wearable is
  also equippable, and the flags say so.
- **`is_container` is a flag of the trait,** true for any item whose class has
  the `Holder` trait. The prelude calls `traits.uses(class, Holder)` on the
  class it builds, when the file has a holder field or `form = "container"`.
  `form()` of a worn backpack still says `wearable`.
- **`equippable` is a real form,** not only a base. It is for a thing that is
  put on or installed in a way that is neither wearing nor wielding, such as
  cyberware, with its own word in `texts`.
- `Npc`, `Room` and `Player` are not items and are not changed.
- A builder never writes `inherit`. The form is a field, as in ADR 0007.
- **Unknown form:** an error with a suggestion. **A field that the form does
  not take:** an error that names the forms that do, for example "`hands` is
  a field of wieldable, not of item." The holder fields (below) belong to
  every form.
- **Compatibility.** An item with `covers` and no `form` is a `wearable`, so
  every built item and saved document keeps working. The lint asks the author
  to add `form = "wearable"`.
- A game may not add a form in this ADR (see "Not decided here").

### What is shared by every item

Every form inherits what ADR 0047 puts on `Object` and `Item`: `weight`,
`fixed`, `weight_mods`, the interaction hooks, and the item's `game` data and
`tags`. Nothing here changes them.

### Equippable

An equippable is an item that occupies one or more slots of a living while it
is in use. It owns the part of ADR 0012 that is about the item.

- Fields: `covers` (the grammar of `doc/lib/slots.md`, unchanged) and
  `needs` (below).
- **Fields of other ADRs are on every item.** `level` and `grade` (ADR
  0021), `durability` and `repair` (ADR 0022), `sockets` and `socket` (ADR
  0026), and `grants` and `hooks` (ADR 0028) are item fields, not
  equippable ones. A fitted thing is often a plain item with `socket` and
  `grants`. A tool or a station may have `durability`. Any loot item may
  have a `level`. What a form limits is where a field **takes effect**:
  `grants` and `hooks` act only while the item is a source (ADR 0028:
  equipped, or fitted into an equipped item). The lint warns about a field
  that can have no effect, such as `grants` on an item that is neither
  equippable nor has a `socket`. A stack still has no `durability` (ADR
  0022).
- **State.** `item.worn` (the slot list) stays as ADR 0012 has it. Every move
  clears it. The saved form `w` is unchanged.
- **Hooks.** One set, the same names on the living and on the item, for
  every form:

  | Hook | Kind | On | Arguments | Default |
  |------|------|----|-----------|---------|
  | `can_equip` | ask | living | `item`, `slots` | `true` |
  | `can_equip` | ask | item | `who`, `slots` | `true` |
  | `can_unequip` | ask | living | `item` | the layer check of ADR 0012 |
  | `can_unequip` | ask | item | `who` | `true` |
  | `on_equip` | notify | both | as `can_equip` | nothing |
  | `on_unequip` | notify | both | as `can_unequip` | nothing |

  `slots` is a copy of the slot ids. An ask hook is pure and returns `true`
  or a short sentence. A notify hook may write and cannot undo. A cursed
  item is an item `can_unequip` that refuses, with the words the author
  chooses.
- **Old names are aliases.** ADR 0012's wearer hooks `can_wear`,
  `can_remove`, `on_wear` and `on_remove` still work: on a living that does
  not define the generic hook, the old name runs in its place, so no
  existing code changes. A living with both runs the generic one, and the
  lint warns. There are no separate `wield` hooks: a hook reads
  `item:form()` if it cares.
- **The order, once.** Equip runs these steps, and the first refusal stops
  with one spoken sentence and changes nothing:
  1. the living's `can_equip`;
  2. the item's `needs`, if any, then its `can_equip`;
  3. the event `item_equip` (ADR 0028), with `mode` set to `"wear"`,
     `"wield"` or `"equip"`. `modify` holds game rules and may cancel. The
     seal keeps ADR 0012's invariants (all slots or none, no slot twice).
     `apply` is the write of `worn`;
  4. the living's `on_equip`, then the item's, after `apply` and before the
     `after` stage.

  A rule tied to one object is a hook in step 1 or 2. A rule that is not
  ("no armour in the temple") is a `modify` hook in step 3. Nothing else
  may refuse.
- **Unequip is a method, not an event** (ADR 0020, "What earns a kind").
  `Living:unequip(item)` asks the living's `can_unequip`, then the item's.
  Then it makes the one write, `Wearer:unwear`, which clears every slot of
  the item at once, so all or none holds here too and an override that
  skips a parent cannot leave half a worn item. Then the living's
  `on_unequip` runs, then the item's. Last, the write sends the
  `gear_change` notice with `removed` set (ADR 0028), always, even when no
  effect changed, so a quest step (ADR 0032) or any other watcher hears
  the removal. A rule that stops a removal belongs to the item (a curse) or
  the living.
- **`needs`.** An optional requirement text (ADR 0029), checked in step 2
  with its spoken refusal. If ADR 0029 is not built, `needs` is an error in
  the lint, and the author writes an item `can_equip` hook.
- **Listing.** `Living:equipped()` lists every equippable in use, in slot
  order (the `wearing()` of ADR 0012, widened). `Living:wielded()` lists the
  ones in `grip` slots, and `Living:worn_items()` the ones in other slots.
  Combat (ADR 0040), gear effects (ADR 0028) and shops (ADR 0046) read these.
- **A worn item is not released.** ADR 0012's rule "Take it off first" applies
  to every equippable. It is said with the form's word.

### Wearable

A wearable is an equippable that is put on a body. It is the form of what ADR
0012 built.

- Fields: none beyond equippable's. `covers` is required, and a layer in a
  part means what it does today.
- Verbs: `wear <item>` and `remove <item>`, as now. Their words are in
  `texts`. `equipment` lists what is in use, as now.
- Hook names: the generic four, with ADR 0012's `can_wear`, `can_remove`,
  `on_wear` and `on_remove` as their aliases.
- Messages: "You wear the breastplate." and "You remove the breastplate.".
  A refusal names the blocker, as now ("Your torso is already covered by your
  breastplate.").

### Wieldable

A wieldable is an equippable that is held in the hands. It is not worn, has no
layers, and can be swapped as a whole.

- Field `hands`: a whole number from 1 to 4, default 1. It expands to `covers
  = { "grip*N" }` when `covers` is not given. An author may give `covers`
  instead (for a tail or a mouth). Both together is an error in the lint and
  `covers` wins.
- **Slots.** A grip is a slot of kind `grip` (`doc/lib/slots.md`). A living
  with too few free grips cannot wield it: "Your hands are full." A living
  with no grip slot says "You have nothing to hold it with." (ADR 0041). The
  refusal is all-or-nothing, as for wearing. Lode does not swap: the
  author's hook or the player's `unwield` makes room.
- Verbs: `wield <item>` and `unwield <item>`. `equip <item>` picks the verb
  from the form, and `unequip <item>` undoes any form. The words are in
  `texts`, so a game may say `draw` and `sheathe`. `remove` works on any
  equippable too.
- Hook names: the generic four. There are no `wield` hooks.
- Messages: "You wield the sword." and "You put the sword away."
- **What it means in a fight is not here.** A wieldable gives combat a list
  (`Living:wielded()`), its `tags`, its `game` table and its grants. The
  damage, the type and the speed are the game's, reached through the hooks of
  ADRs 0040 to 0044. `std` reads no number of a weapon.
- A wield that drops when a slot is disabled or severed is ADR 0041's rule,
  and works through the slots as written.

### The holder trait and the container form

A holder is an item that holds other things and can be looked into. It is a
trait, so it goes with any form: a chest is `form = "container"`, a backpack
is `form = "wearable"` with `holds`, a quiver is `form = "wearable"` too, and
a hollow staff is `form = "wieldable"` with `holds`.

- **Switched on by a field.** Any of `holds` (ADR 0047: the most weight it
  holds), `max_items` (a whole number, the most things it holds, default
  `container.max_items`, which is 50), `lock` (the lock trait of ADR 0034:
  `state`, `key`, `reset`, and the rest, unchanged) or `can_see_in` (default
  `false`: a closed holder hides its contents. `true` is for a glass case,
  whose contents are read while it is shut) turns the trait on. `form =
  "container"` turns it on with no field, for a plain sack.
- **Contents are ordinary objects.** A holder uses no new storage. The
  driver's containment holds them (ADR 0010). A persistent holder saves them
  like any carried item, counted inside the 200-item limit of the
  object-model contract. `_lock` (ADR 0034) is its saved state key.
- **Sockets are not contents.** An item may be a holder and have sockets
  (ADR 0026). A fitted thing is a child of the item too, but the item's
  `_sockets` list names it, and the holder skips every child so named:
  `look in` does not list it, it does not count against `max_items`, and
  `get from` cannot take it (only `Socket.remove` can). A plain `put` goes
  into the contents, never into a socket. The weight of a fitted thing
  counts, as for any child (ADR 0047).
- **Gate.** Its `accept` refuses, in this order: a loop or too deep
  (`container.max_depth`, default 3, a setting); closed or locked ("It is
  closed.", only with a `lock`); `max_items`; `holds`. `opts.force`
  (ADR 0047) skips closed,
  `max_items` and `holds`, never the depth or the loop. A script that fills a
  locked chest with loot forces.
- **Worn and wielded holders.** A holder that is worn or wielded is still in
  its carrier's pack, so its contents count in the carrier's load (ADR 0047)
  and `put` and `get from` work on it. Its own equip rules are its form's.
  A closed or locked worn holder follows the same gate.
- **No lock, no state.** A holder with no `lock` field has no open or closed
  state. It is always open, so its gate skips the closed test and `examine`
  leaves out "is open" and says only "Inside: ...".
- **Hooks.** The holder has `can_insert(who, item)`, `can_extract(who,
  item)`, `on_insert(who, item)` and `on_extract(who, item)`, with the same
  rules as ADR 0047's (ask is pure, notify may write). The item's own
  `can_take`, `can_drop` and `on_take` also run, with `from` or `to` set to
  the holder. These hooks are valid only on a holder.
- **Verbs.** `put <item> in <container>`, `get <item> from <container>`,
  `examine <container>` and `look in <container>`. The word "container" in
  a pattern means any holder. `put` is a `Living:put` that moves one item (or
  a counted stack, ADR 0023) through `accept`. `get from` is `Living:take`
  with a `from`. Both work with the quantity grammar of ADR 0023 when it is
  built.
- **Events.** `put` is not an event kind (ADR 0020, "What earns a kind"):
  the holder decides for itself, through its `accept` gate and its
  `can_insert` hook. A take from a holder is `item_take` with `from`.
  `open`, `close`, `lock` and `unlock` are ADR 0034's.
- **What the player hears.** `examine` says the state first and then the
  contents, in the order the objects are held:

      The chest is open. Inside: 3 arrows, a rope and a lamp.

  A closed one says "The chest is closed." and nothing else. A list past
  `container.list_max` (default 20) says the count first, then the first
  20, then how many are left: "Inside are 31 things. The first 20: ...
  And 11 more." so the listener hears the size before the list.
  `look in <container> all` says every entry, with no cap, for a player who
  wants the rest. Each entry is the item line (ADR 0027). An empty one says
  "It is empty."
- **Fixed and the corpse.** A chest that cannot be taken is `fixed` (ADR
  0047). The corpse of ADR 0039 is a container, `fixed`, with a `fixed`
  sentence of its own and a `can_extract` that the looting rules use.
- **A holder can hold a holder.** The weight of the inner one counts in the
  outer (ADR 0047). `max_depth` limits the nesting, which also limits the
  cost of `Weight.of`.

### Configuration

`game/config/items.lua` over Lode's defaults, each kit, then the game:

    return {
      container = { max_items = 50, max_depth = 3, list_max = 20 },
      texts = { wear = "wear", remove = "remove", wield = "wield",
                unwield = "unwield", equip = "equip", unequip = "unequip",
                put = "put", ... },
    }

The neutral words are in `texts` (ADR 0027), so a cyberpunk game says
`install` and `uninstall` for an equippable, and `holster` for `unwield`.

### The kit

The fantasy kit (ADR 0027) ships **content, not classes**: tag names
(`weapon`, `armour`, `blade`, `shield`), sample item files with `form =
"wieldable"` and `form = "wearable"`, and a words file. The cyber test kit
ships the same forms with `chip` and `module` words, so that a fantasy
assumption in `std` fails a law. `std` itself never says `weapon` or `armour`.

### Persistence

- A form is from the item's file and is not saved. A saved item restores with
  the class its path builds (ADR 0010). A file that changes its `form` changes
  the class of the saved items at the next load, and the saved state that the
  new form does not read is ignored and logged once.
- `worn` and `w` are as in ADR 0012. A grip slot is a slot, so it is saved the
  same way. A wield of a slot that a species no longer has is undone on load,
  as a worn item is (ADR 0012).
- `_lock` is as in ADR 0034, and `_sockets` as in ADR 0026.

### Tooling and lint

`Lint.register("forms", fn)` reports:

- an unknown `form`, or a field that its form does not take;
- an item with `covers` and no `form` (a warning: add `form = "wearable"`);
- a `hands` outside 1 to 4, a wieldable with both `hands` and `covers`, and a
  wieldable whose `covers` names no `grip` part (a warning);
- a `hands` that no species of the game can meet (a warning: a two-hand weapon
  and a species with one grip);
- a wearable with no `covers`, or an equippable with a `fixed` (a warning:
  nobody can take it, so nobody can equip it);
- `grants` or `hooks` on an item that is not equippable and has no `socket`
  (a warning: it can never be a source);
- a living with both a generic hook and its ADR 0012 alias (a warning);
- a `needs` in a game where ADR 0029 is not built;
- a holder whose `lock.key` names no item, a `holds` below 1, a `max_items`
  below 1, or a file that spawns more than `max_items` things;
- an item with a hook that its form does not have (for example `can_insert`
  on an item with no holder field and no `form = "container"`).

## Consequences

- No driver change. The work is the class files (`equippable`, `wearable`,
  `wieldable`, `container`) and the `holder` trait, `form` handling in the
  prelude and the schema (`forms = { ... }` with a base and extra fields for
  each, and the holder fields for all), the prelude's `traits.uses`, the equip
  path widened from wearing, `Living:wield`, `Living:unequip`, `put`, the
  verbs and their `texts`, the `item_equip` event, the lint, a guide
  `doc/lib/items.md`, and a builder help topic for each form.
- **Contracts change first** (`AGENTS.md`). `doc/contracts/object-model.md`
  L12 names the hook fields the prelude accepts. It gains the form rule, the
  new hook fields, and the fields of each form. `doc/lib/slots.md` and ADR
  0012 are amended: the generic hook names, with `can_wear`, `can_remove`,
  `on_wear` and `on_remove` kept as aliases, the item-side hooks and the
  wider equip path. ADR 0034
  ("no container class") is amended.
- ADR 0020 gains no kind here: `put` and unequip are methods. ADR 0028's
  `item_equip` is used as it defines it. ADR 0027 gains a vocabulary row
  for `form` and a build-order row. ADR 0047 is amended: `force` also skips
  closed and `max_items`.
- ADR 0039's loadout wears and wields "by the normal wearing rule" (`doc/lib/
  npc.md`). It now means `equip`, so the living's and the item's
  `can_equip` run for an NPC as for a player.
- **Soft dependencies.** The holder needs ADR 0047 for `holds`, and the lock
  trait of ADR 0034 for `lock`. Each is skipped when it is not built. Wearing
  and wielding need ADR 0012. The `item_equip` event needs ADR 0028.
  Without it the verbs work and emit nothing.
- Needs a lexlegis law with a model of items, forms, livings with a body and a
  room over: form resolution and the tree (each flag, `form()`); an item with
  `covers` and no form; a field that the form rejects; a wearable equipped and
  removed with the old hooks and with the new ones, in order; a wieldable with
  one hand and two over a body with two grips, one grip and none; the refusal
  that changes nothing; the equip event and its mode; an unequip that clears
  every slot; a holder with each gate
  in its order and with `force`; a closed one; a worn backpack whose contents
  count in the wearer's load and can be put in and taken out; a wieldable
  holder; nested holders and the depth limit; a listing past `list_max`; saved
  and restored equipment and contents; an item whose form changed in the file;
  and a species change. It runs with no kit, with the fantasy kit and with the
  cyber test kit. It is checked with mutation tests through `scripts/capped`
  (`AGENTS.md`).
- Accessibility: the state and the size are said before the list, each item is
  the same item line everywhere, each action is one short sentence, and a
  refusal names what blocks it. No timer, no colour.

## Not decided here

- **Game-defined forms.** A game may want `form = "ammunition"` with its own
  class. A file such as `game/forms/<id>.lua` could add one. Until then a game
  uses tags and hooks, or hand-written Lua for a class that a builder
  cannot write.
- **Swapping.** `wield` that puts away what is in the hand. A hook or a
  preference may give it later.
- **Other forms.** Consumable is ADR 0049. Light source, key, book and vehicle
  are not decided. Each would follow this tree, and a trait where it must go
  with another form.
- **Off-hand and two-weapon rules.** Which grip a one-hander goes in, and
  what two weapons do. The body gives the slots. The rules are the game's.
- **Equip time.** Putting on armour takes time in some games. A timed action
  (ADR 0016) can wrap `wear`. Lode equips at once.
- **A `bound` flag** for a cursed item. It is a `can_unequip` hook today.
- **Clothes with a set look** (a worn item shown in the room text).
- **Holder filters** such as a quiver that holds only arrows. A
  `can_insert` hook does it. A data filter (`holds_tags`) may follow.
- **The speech of a glass case.** `can_see_in` allows it. The exact sentence is
  left to the guide.
