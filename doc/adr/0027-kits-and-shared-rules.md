# ADR 0027: Kits and shared rules

Status: proposed. Nothing is built. Owner: Andy.

## Context

A design review of the proposed ADRs 0015 to 0026 found the same gaps in
several of them. Each ADR assumed that someone else had decided them:

- **Kits.** Six ADRs say `kit = "<name>"` in a system's config and data in
  `lode/kits/<name>/`. Nothing builds that. `Config.get` only overlays the
  game's config on Lode's defaults, and `lode/kits/` does not exist. ADRs 0018
  and 0019 named the folder `starter` and the rest named it `fantasy`.
- **Deleting a character's saved documents.** Four ADRs promise that deleting
  a character deletes its key. The driver has no delete. The accounts code
  says "keys cannot be deleted" and writes `{unlinked = true}` instead.
  ADR 0030 adds the missing efun.
- **Vocabulary.** "Band", "tier" and "grade" mean the same shape of thing with
  three names. `level` means four things. Event kinds, hook names and stage
  names differ from ADR to ADR.
- **The item line.** Four ADRs each add a suffix to it, in four styles, and
  a comma in "a sword, battered" breaks a spoken list.
- **Metrics.** The lib may have 64 metric names and 512 series in all. The
  ADRs add more than a dozen names, and some label by a game-chosen id.
- **Per-character documents.** ADRs 0015, 0018, 0019 and 0024 each design
  the same loader, dirty set and flush, and none handles a failed read.

Facts we checked:

- `Config.get(name, {by_id = ...})` and `Config.merge_by_id` are built. They
  are the merge tool for every layer below.
- `accounts.lua` already writes a marker where a key cannot be deleted.
- `doc/driver/persistence.md`: keys are at most 128 bytes and values at most
  1 MiB. `PROTECTED` in `lib/lode/master.lua` lists the key prefixes that a
  builder file may not save.
- `TestStdIsGenreNeutral` scans `std`, `util`, `species` and `calendars` for
  a list of fantasy words. It does not scan `defaults/`, `hooks/` or
  `daemons/`, and the list has no `gem`, `iron`, `forge` or `smith`.

## Decision

### Kits

A **kit** is a folder of optional sample data for one genre. Lode's own
defaults are always neutral. A kit adds words and content. It is never
required.

- **Where.** `lode/kits/<kit>/`. The name is a genre: `fantasy` first. The
  name `starter` is not used. A sci-fi or cyberpunk kit is a folder of the same
  shape.
- **Layout.** The folder mirrors `lode/` where it matters:
  `config/<system>.lua` for a system's settings, `hooks/<kind>/<name>.lua` for
  hook files, and `<thing>/<id>.lua` for data such as `materials/iron.lua`.
- **Layers.** Lode defaults, then each kit in the order named, then the game.
  Later wins. Tables merge by id through `Config.get(name, {by_id = ...})`.
  `false` removes an entry from a lower layer. Hooks follow the same rule by
  path (ADR 0020).
- **One place names the kits.** `game/config/kits.lua` returns a list:
  `{ "fantasy" }`. A game with no such file uses no kit. Several kits may be
  named, and a later one wins. A system config may set `kits = false` to
  ignore them for that system. The per-system `kit = "..."` key of the earlier
  ADRs is dropped.
- **Unknown kit.** `just check-game` reports an error. At boot the daemon logs
  it once and goes on without that kit.
- **A kit that lacks a file** for a system adds nothing for it. It is not an
  error.
- **`Config.get` grows the middle layer.** This needs a change to
  `doc/lib/layout.md` first, and then to the code.
- **A kit may not be required by Lode code.** Code must work with no kit.
  Laws run both ways, with no kit and with the fantasy kit.
- **A chip-and-module fixture.** The test suite keeps a small second kit
  (`tests/kits/cyber/`) with no fantasy word in it. The same laws run against
  it, so a fantasy assumption fails a test. ADR 0012 did the same for species.

### Genre neutrality is a test

`TestStdIsGenreNeutral` grows. It scans `std`, `util`, `species`,
`calendars`, `defaults`, `hooks` and `daemons` (not `kits`). Its word list
adds `gem`, `rune`, `iron`, `leather`, `forge`, `anvil`, `smith`, `priest`,
`temple`, `mana`, `spell`, `sword` and `armor`, and, for ADR 0019, `god`,
`pray`, `holy`, `divine` and `worship`. A hit needs a comment that says
why, or a move into a kit.

### Words come from `texts`

Every command word and message that a system adds is data. Each system has a
`texts` table in its config (the pattern of ADR 0019 `terms`), with neutral
defaults such as `craft`, `recipes`, `salvage`, `fit`, `unfit` and `sets`. A
kit or a game renames them: a cyberpunk game says `install` or `scrap`. The
text rules of `doc/lib/conventions.md` apply to the defaults. Command words
are `texts.verbs.<name>`, and `false` ships no verb, so a game can free a
shipped verb and take it (ADRs 0050, 0051 and 0053 amend
`doc/lib/commands.md` for this).

### Vocabulary

| Word | Means | Not used for |
|------|-------|--------------|
| **band** | a named range of a number, with a `from` (ADRs 0018, 0021, 0022, 0023) | "tier", "grade" as a general word |
| **grade** | the band of an item's level (ADR 0021) | condition or quality |
| **condition** | how worn an item is (ADR 0022) | grade |
| **quality** | a material property or a crafted item's number, shown by its band (ADR 0023) | grade |
| **stage** | a step of the event pipeline (ADR 0020) | a band |
| **kind** | a name for an event (ADR 0020) | a class |
| **item level** | the number a grade band reads (ADR 0021) | recipe difficulty (that is `difficulty`) or an NPC's level |
| **needs** | a requirement text such as `heat < high and effect:flying` (ADR 0029). The only meaning of the word | a recipe's list of inputs (`inputs`, ADR 0024), a hook's note of what it relies on (`relies_on`, ADR 0020) |
| **grant** | a passive effect id that a source carries (ADR 0028) | a timed effect |
| **status** | a source that a living has for a while, with an end time (ADR 0028) | a grant, or a condition |
| **type** | a damage type id such as `fire` or `electric` (ADR 0042) | a slot kind, an item kind or an event kind |
| **form** | which `std` item class an item file builds: consumable, equippable, wearable, wieldable, and container as a plain form (ADR 0048, ADR 0049) | kind, type or a character class |
| **light** | a room's number from -100 to 100, shown as a band (ADR 0050) | a grant, a status or a colour |
| **sight** | the range of light a species sees, `from` and `to` (ADR 0050) | a stat or a skill |
| **cover** | a spot in a room where a character can hide (ADR 0051) | a room, an item or a status |
| **attention** | how alert an NPC is to one subject, 0 to 100, shown as a band (ADR 0051) | a stat, a mood or a skill |
| **conceal** | how hard a thing is to notice, 0 to 100 (ADR 0050) | a lock, a trap or a status |
| **notice** | how much a living notices, 0 to 100 (ADR 0050) | a skill or a stat |
| **origin** | where a stamped item came from: an NPC path and its tags at death (ADR 0055) | a quest, a material or a stat |
| **meter** | a named bounded number on a living, such as life (ADR 0040) | a stat, a band or a counter (ADR 0015) |
| **channel** | a named chat line with members who turn it on or off, as data (ADR 0053) | a room, a party or a command |
| **voice** | how a species or a status makes a speaker sound: a spoken verb and an optional respelling (ADR 0053) | a language, a skill or a stat |
| **sense** | which sense a room line needs, `sight` or `sound` (ADR 0052) | a grant, a stat or a status |
| **pronoun set** | a file of five words and a label for a living, such as `she/her` (ADR 0057) | a gender, a species or a voice |
| **gender** | an opaque string on an NPC or species that a config map turns into a pronoun set (ADR 0057) | a pronoun set, or a field Lode asks a player for |
| **emote** | a line about what a character does: a canned file or freeform text (ADR 0058) | a social command, a pose or a skill |
| **adverb** | a word from a closed list that an emote may take (ADR 0058) | freeform text |
| **who field** | a file that adds one piece of text to each line of `who`, such as a level or a title (ADR 0059) | a stat, or a species tag |
| **badge** | a file whose words show next to a name in `who` while its `needs` hold (ADR 0059) | a tag (an opaque string on a species or an item) |
| **title** | words a player shows in `who`, from an author's list or written by the player (ADR 0059) | a reputation title, which one may unlock |

- **`from` always means the low end of a band,** and each ADR says what it
  measures: item level (0021), percent (0022), 0 to 100 (0023).
- **Event kinds** are `noun_verb` (ADR 0020). **Stage names** are `base`,
  `modify`, `cap`, `seal`, `apply` and `after`.
- **`on_band` and `on_change` are `after` hooks** (ADR 0020), not config
  functions and not item methods.
- **Ids are not shown.** A band id such as `fine` is internal. The word a
  player reads is the band's `name`. Ids that clash with an engine word
  (`worn`, `fine`) are avoided in Lode's defaults.
- **Stat words.** ADR 0015 "stats" are counters. Numbers on gear that feed a
  game's own rules are not stats of Lode. Lode names neither.

### Quantities that Lode holds are mechanism

`doc/lib/conventions.md` says std holds no quantities. A few numbers are
mechanism, not game rules, and they are allowed: an item's **level**, its
**durability** and **condition**, a stack's **count**, an item's
**weight** (ADR 0047), a room's **light** and a species' **sight**
range, a thing's **conceal** and a living's **notice** (ADR 0050), an
NPC's **attention** (ADR 0051), a material's **properties**, a living's
**vitals** (ADR 0040) and a wallet's **balance** (ADR 0035, which Lode
changes only when a game rule calls it). Lode stores
them, saves them and shows their band. It never compares one to a stat,
never spends one on its own, and never decides what it does.
What it does is a hook that a game writes. The conventions list is updated
when the first of these is built.

### The item line

One template builds every item line, in one function, `label(item)`, so that
a listener always hears the same order:

    [count ]name[ (band)]

- A **stack** says its count first: "3 iron". A single item has no count.
- A **grade** comes before the noun, as an adjective that the game's `texts`
  chooses: "a Keen sword" (ADR 0021). That is the name, not a suffix.
- **Condition** is a parenthesis, and only when it is below the top band:
  "a Keen sword (battered)". A parenthesis is list-safe: a comma is not.
  A stack of a material shows the band of its quality in the same place:
  "3 iron (fine)".
- **Nothing else goes on the line.** Sockets, sets, made quality, repair
  cost and the exact numbers appear on `examine` only, each as one short
  sentence. A game may set `texts.line` to change the template, and the lint
  checks that the template keeps the order.
- Every place that names an item uses `label()`: pick up, drop, inventory,
  examine and the messages. `short()` stays for the bare name.
- **Each system supplies its own part.** `Label.part(slot, fn)` registers the
  count, the grade word or the band. `label()` knows only the template and the
  slots, and works with none registered. So condition can be built without
  stacks or grades, and the reverse.

### Tags on items and rooms

An item or room may set `tags = { "anvil", "terminal" }`, a list of opaque
words. Lode ships none. `has_tag` is shared with the species tags of
`defaults/tags.lua`. A **tool** or **station** is a tag that is carried or
present in the same room. ADRs 0024 and 0028 use it. This is a schema change
in `std/schema.lua`.

### Per-character documents and deleting them

**One helper.** `lode/util/chardoc.lua` loads, holds, flushes and forgets a
per-character document. ADRs 0015, 0018, 0019 and 0024 use it and do not
write their own. It does the following:

- **Read on entry,** with the restore callback. If the read returns an error,
  pending changes stay in memory, the read is retried after a delay, and the
  document is **never flushed** until a read has succeeded or has returned
  no data without an error. Pending changes are bounded (a counter or amount
  merges, a list is cut at a limit), so memory cannot grow without end.
- **Dirty set and slices.** Changed documents go in a dirty set. A flush
  saves at most 20 in one call and re-arms itself with `call_out`, because a
  `call_out` never repeats. The queue has a limit of 1024 saves, so a flush
  never fills it alone.
- **A failed save stays dirty** and is retried. A value that cannot be saved
  (a number that is not finite) is rejected when it is added, not at save.
- **Shutdown.** `Master:shutdown` and `Master:save_failed` read their list
  from the helper's registry, not from a fixed list. A new family needs no
  master change. It needs one `register` call.
- **Protected keys.** Each family's prefix is a `PROTECTED` entry in
  `lib/lode/master.lua` with a list of owner files, written there and never
  changed at run time: the family's daemon, `lode/util/chardoc.lua` and
  `lode/daemons/characters.lua`. A builder file cannot save it.
  `doc/contracts/master-object.md` changes first (today an entry has one
  owner). `Characters.register` adds nothing to `PROTECTED`. Open point:
  `chardoc` must refuse a family it did not get from trusted code.
- **Several keys for one character.** A family may split a character's data
  over keys of the form `<prefix><name>/<part>`, such as one key for each day
  (ADR 0036, phase 2 only). The keys must be computable, so no scan is
  needed. `forget` deletes each key the family can name, and the family says
  its own window.
- **Editing an away character.** `Chardoc.edit(name, fn, done)` changes a
  character's document whether or not the character is online. It is the
  one path for this: reputation (ADR 0018) and banks (ADR 0036) use it, and
  no system writes its own.
  Online, it applies to the document in memory at once. Away, the edits for
  one name run one at a time: read, apply the pure `fn`, save, then `done`.
  `fn` may return an error, and then nothing is saved. A login of that name
  waits behind the queue, so an edit and a login never overwrite each other.
  A queue holds at most 50 edits for a name, and a caller that cannot join it
  is refused before it changes anything else.
- **Read does not write.** Decay and other derived values are computed when
  read and do not mark the document dirty.
- **A newer version.** A document with a version above the code's is read as
  far as it can be and **never overwritten**. The character goes on with
  defaults and the daemon logs once.

**Deleting.** The driver gains a real delete, `delete_object` (ADR 0030). A
deleted character's documents are **deleted**, not overwritten:

- `lode/daemons/characters.lua` keeps the registry of families. Each system
  calls `Characters.register("stats/")` when it loads.
- The accounts contract first gains a character-delete flow. There is none
  today (`accounts.lua` writes only an `unlinked` marker).
- When an account deletes a character, the accounts daemon calls
  `Characters.forget(name)`. It first drops the name from every dirty set and
  makes each `chardoc` refuse to save it, so a later flush cannot make the
  key again. Then it calls `delete_object` for each family and waits for the
  callbacks. If one fails, it logs and retries. `forget` also deletes
  `player/<name>` and `state/lode/util/prefstore/<name>` (`characters.lua`
  is on those owner lists), and the accounts daemon deletes `name/<name>`.
  The name is free only after every delete has answered.
- A new character with the same name finds no document and starts blank. No
  marker is needed.
- Docs and help say the data is **deleted from the game**. Backups and
  exports follow the operator's own rules (ADR 0030).
- A law checks that every registered family is deleted, that a family added
  later is deleted too, that no flush runs between the stop and the delete,
  and that a name reused starts blank.

### Metrics budget

The lib may have 64 metric names and 512 series in all
(`doc/contracts/efuns.md`). It is shared with `time_`, `encounter_` and
the commands. So:

- **One name for each system,** with one label `event` whose values are a
  fixed list of at most 8 words. No game id, item, material, recipe, set or
  measure is ever a label. A game's own ids fold into one value, `game`.
- **One exception:** `events{family}` (ADR 0020) has one value for each
  noun of a Lode kind, plus `game` and `notice`: at most 12 values. A new
  kind of a known noun adds no series, so the count of kinds no longer
  touches the budget.
- **The closed list of Lode kinds.** ADR 0020, "What earns a kind", sets
  the test. These 22 kinds pass it, and Lode ships no other:

  | Kind | Owner | Why it is a kind |
  |---|---|---|
  | `living_move` | 0029 | exit rules, doors, area laws, following, maps |
  | `living_attack`, `living_damage`, `living_heal`, `living_down`, `living_die` | 0040 | weather, worn gear, statuses and death rules from other systems |
  | `living_act`, `reputation_change` | 0018 | tenets and acts from many systems, the clamp |
  | `status_apply` | 0028 | immunity and resistance from other sources |
  | `wallet_pay`, `wallet_exchange`, `wallet_steal` | 0035 | taxes and fees, the balance invariant |
  | `bank_action` | 0036 | fees and limits, the balance invariant (one kind, `data.action` says which) |
  | `shop_quote` | 0046 | preview, economy modules, the no-profit seal |
  | `item_take`, `item_give` | 0047, 0055 | area rules, consent, the receiver's seal |
  | `item_equip` | 0048 | gear rules from other systems, all slots or none |
  | `item_craft`, `item_salvage` | 0024, 0025 | preview, the no-profit-loop seal |
  | `skill_start` | 0045 | rules such as silence that reach every skill, the probe |
  | `lockable_use` | 0034 | pick and bash chances that weather or a class change (one kind, `data.action` says which) |
  | `comm_send` | 0053 | ignore, deafness, languages, hiding |

  Demoted, with what replaces each: notices (`Events.notify`) for
  `stats_award`, `patron_wrath`, `gear_change`, `gear_tick`, `status_end`,
  `status_tick`, `item_break`, `living_burden`, `npc_die`, `skill_finish`,
  `sense_change`, `quest_step`, `quest_finish`, the `patron_` events of
  ADR 0019 (`follow`, `leave`, `rite`, `ordain`, `revoke`, `manifest`) and
  the `party_` events of ADR 0033 (`join`, `leave`, `lead`, `end`); methods
  or per-object
  hooks for `item_drop`, `item_put`, `item_unequip`, `item_consume`,
  `item_wear`, `item_repair`, `socket_insert`, `socket_remove`,
  `limb_down`, `living_flee`, `living_revive` (a `living_heal` with its
  own method), `vis_find`, `attention_gain` and `stealth_change`;
  `shop_buy` and `shop_sell` are a `wallet_pay` and an `item_give` run
  together. A rule a kit shipped as a hook on a demoted kind is now a
  config function that the method calls (ADR 0020).
- **Hook order conventions** (ADR 0044): 20 to 49 the game's conversion, 50
  the world, 60 to 66 the shipped defenses, 68 absorbing layers, 70 and above
  see the final number. They are not enforced.
- Proposed names (each ADR's Consequences says which it uses):
  `events{family}` and `events_outcome{event}` (ADR 0020), `timed_action{event}`
  (ADR 0016), `pulse{event}`, `stats{event}`, `reputation{event}`,
  `faith{event}`, `condition{event}`, `stack{event}`, `craft{event}`,
  `salvage{event}`, `socket{event}`, `gear{event}` and `status{event}`
  (ADR 0028), `map_events{event}` (ADR 0031), `quest{event}` (ADR 0032) and
  `party{event}` (ADR 0033) and `npc{event}` (ADRs 0038 and 0039). That is 18
  names and at most about 150 series (12 for `events`, 8 for each of the
  others). ADRs 0034 to 0036 add no name (their events count in
  `events{family}`). ADR 0040 adds
  `combat{event}` ADR 0041 adds `limb{event}` and ADR 0042 adds
  `defense{event}` ADR 0043 adds `dot{event}` and ADR 0044 adds
  `damage{event}`. ADR 0046 adds `shop{event}` and ADR 0047 adds
  `carry{event}`. ADR 0050 adds `vis{event}`, ADR 0051 adds
  `stealth{event}` and ADR 0053 adds `comm{event}`. ADR 0054 adds a plain
  counter, `command_unknown`, with no label. ADR 0045 adds `skill_use{event}`.
  ADR 0055 adds no name: it adds two values to `carry{event}`.
- **What is already used.** The lib uses about 20 names today (`time_`,
  `encounter_`, `linkdead`, `logins`, `llm_replies` and others), and
  `command` has one series for each command name. With the 18 above that is
  about 38 of the 64 names (ADRs 0034 to 0036 add none). ADRs 0040 to
  0044 add five more (`combat`, `limb`, `defense`, `dot`, `damage`), and ADRs
  0046 and 0047 add `shop` and `carry`, ADRs 0050, 0051 and 0053 add `vis`,
  `stealth` and `comm`, ADR 0045 adds `skill_use`, and ADR 0054 adds
  `command_unknown`, about 50 in all. Past 64 names or 512 series
  `metric_count` raises, and the lib's `pcall` wrappers would then drop
  metrics without a word, so the budget is checked, not hoped for.
- Each ADR that adds a name lists the values of its `event` label. A lint in
  `check-game` cannot count lib names, so the law test for each system does,
  and one test counts every name and series the lib can make.

### Build order

The ADRs were not written in the order they must be built. The order is:

| Wave | Build | Why first |
|------|-------|-----------|
| 0 | This ADR's kit layer, `chardoc`, `Characters`, `label()`, tags | everything else uses them |
| 1 | ADR 0020 (pipeline), ADR 0021 (grades) | the keystone, and the smallest useful slice |
| 2 | ADR 0016 (timed actions), ADR 0017 (pulses), ADR 0028 (gear effects and statuses), ADR 0015 (stats), ADR 0022 (condition) | ticks, statuses and gear |
| 3 | ADR 0023 (stacks and materials) | items that come in counts |
| 4 | ADR 0024 (crafting), then ADR 0026 (sets, then sockets) | uses 0023 and 0028 |
| 5 | ADR 0025 (salvage) | uses 0022, 0023, 0024 and 0026 |
| 0 | ADR 0030 (`delete_object` efun, a driver change) | `Characters.forget` needs it |
| - | ADR 0029 (gated exits), ADR 0018 (reputation), ADR 0019 (religion) | a separate track on top of 0020 and 0016 |
| any | ADR 0031 parts 1 to 3 (directions, room ids, layout), ADR 0033 (parties, without following; invites use `Requests` of ADR 0055 when built), ADR 0037 (time zones, a driver change) | they need no other proposed ADR |
| after 0029 | ADR 0031 part 4 (map daemon), ADR 0033 following, ADR 0034 (doors; `pick` also needs 0016) | they hook `living_move` or change `Living:go` |
| after 0029, 0031 | ADR 0032 (quests), then its reputation link after 0018 | it reads room ids, `Map.route` and the needs grammar |
| after 0020 | ADR 0035 (wallets) | money moves through events and `chardoc` |
| after 0035, 0037 | ADR 0036 (banks) | the wallet document, `Chardoc.edit`, and dates in the player's zone |
| after 0017, 0020, 0021, 0023, 0035 | ADR 0038 and ADR 0039 (`lib/npc.md`), with 0016 for skills in packs | spawn, loadout, drops and corpses use the pipeline, item levels, stacks and wallets |
| after 0020, with 0016, 0028 | ADR 0040 (combat, damage, death: vitals, the seven `living_` kinds, the combat fight) | it wires 0038 and 0039 to a real fight, and needs no battle map |
| after 0040, 0012, 0028 | ADR 0041 (limb meters, disabled limbs, severing for monsters) | optional, and a game that leaves `limbs.kinds` unset pays nothing |
| after 0040, 0028 | ADR 0042 (damage types as data, defenses as grants, the order of the hooks) | works with or without limbs, and a game with no types sees `hit` only |
| after 0028, 0040 | ADR 0043 (damage over time: `ticks`, `dot`, `hot`, the round tick) | with 0042 for types, and it needs no limbs |
| with 0040 | ADR 0044 (one door for damage, `ev:write`, `ev:absorb`, `ev.result`, the trace, the mitigation helpers) | it completes 0040, so build it with 0040 |
| after 0016, 0020, 0028, 0040; with 0044 | ADR 0045 (skills: the five phases, target modes, effect verbs, `skill_start` and `skill_finish`) | it completes the `use_skill` seam of 0038 and calls the one door of 0044 |
| after 0020, 0035; soft 0022, 0023, 0038 | ADR 0046 (shops: vendors, the `shop_quote` event, economy files, `list`, `buy`, `sell`, `value`) | money moves through events, and the quote is a pipeline kind |
| after 0020; soft 0023, 0035 | ADR 0047 (weight, capacity, `fixed`, interaction hooks, `item_take`, `item_drop`, `item_give`, `living_burden`) | the hooks and `fixed` need nothing; the events need the pipeline; 0046 uses its gate |
| after 0012; soft 0020, 0028, 0034, 0047 | ADR 0048 (item forms: the `form` field, equippable, wearable, wieldable, container, `put`, `wield`) | it widens the wearing of ADR 0012, and containers use the lock trait and `holds` when built |
| after 0045, 0048; soft 0023, 0028, 0046, 0047 | ADR 0049 (consumables: the `consumable` form, `consume`, `item_consume`, `Skills.use_spec`) | an item use is an inline skill, so it needs the skill phases and the form tree |
| after 0012; soft 0013, 0020, 0028, 0029, 0034, 0048 | ADR 0050 (light, sight ranges, `Vis.sees`, hidden exits and items, `search`, `sense_change`, `vis_find`) | the gate and the numbers need nothing; the events need the pipeline; a found exit needs `chardoc` |
| after 0050; soft 0017, 0020, 0038, 0045 | ADR 0051 (stealth: cover, `hide`, attention bands, `on_attention`, `case`, `attention_gain`, `stealth_change`) | it reuses the gate and `conceal` of 0050; reactions need the routines of 0038; the events need the pipeline |
| after 0028, 0050; soft 0040, 0045 | ADR 0052 (blind and deaf grants, `Senses`, a sense on `tell_room`, the `hearing` value of `sense_change`, `sees` and `seen` on `living_attack`) | it reads grants (0028) and the gate (0050); the combat fields need 0040 |
| after 0012; soft 0020, 0033, 0050, 0051, 0052 | ADR 0053 (communication: `say`, `whisper`, `tell`, channels, the party channel, voices, ignore, `/history`, `comm_send`) | it needs `chardoc` for opt-outs; the pipeline, parties, the gate and the senses are used only when built |
| with 0053 | ADR 0054 (unknown-input reply, `unknown_say`, `command_unknown`) | it needs nothing, and ADR 0053 removes the bare line as chat |
| after 0047; soft 0032, 0038, 0039, 0023, 0033, 0053 | ADR 0055 (giving and receiving: `can_receive`, NPC `wants` and `match`, origin, `Requests` for offers and party invites, `accept`, `decline`, `Transfer.batch`) | the receiver gate needs only `Living:give`; `wants` needs the NPC and quest files; origin needs the drops and stacks |
| after 0031 parts 1 to 4; soft 0038, 0050, 0052 | ADR 0056 (virtual room servers: rooms built from a path, a grid and symbols, `World:path_of`, region fog bitmaps, the "around you" sentence) | ids, cells and the fog bitmap live in 0031's rules and map document; spawns, ambient senses and the sight gate are used only when built |
| after 0012; soft 0050 | ADR 0057 (pronoun sets, `Pron`, `gender`, `/pronouns`) | it needs only the species field; the viewer rule uses the sight gate when built |
| after 0053, 0057; soft 0038, 0050, 0051, 0052, 0054 | ADR 0058 (emotes: the `emote` mode of `Comm`, groups, adverbs, `emote info`, freeform) | it needs the `Comm` daemon and pronouns; the senses, hiding, NPC routines and the typo suggestion are used only when built |
| after 0053; soft 0018, 0029 | ADR 0059 (`who`, fields, titles, badges, `Who.reachable`) | it needs the `tell` name match; reputation and the needs parser are used only when built |
| last | ADR 0031 part 5 (WebSocket and web client, a driver change) | it changes nothing in parts 1 to 4 |

Each wave is shippable alone. A game that uses nothing from a later wave sees
no change.

**Waves are an order of value, not of need.** Apart from wave 0 and ADR 0020,
each ADR works with the others absent. Where one ADR can use another, the link
is a registration (`Gear.exclude`, `Label.part`) or a check that is skipped
when the other is missing, and the used system never calls the user. ADR 0022
needs neither 0023 nor 0028. ADR 0024 needs 0022 only for tool wear.

## Consequences

- One driver change, ADR 0030. The rest is lib: the kit layer in
  `Config.get`, `chardoc`, `Characters`, `label()`, `tags` in the schema, a
  wider genre test and a fixture kit.
- `doc/lib/layout.md`, `doc/lib/conventions.md` and the accounts contract
  change first, then the code.
- Every earlier ADR is amended to match: the kit name and layer, the word
  band, the item line, the metric names and the delete promise.
- A game with no kit and no new system sees no change.
- Needs a lexlegis law with a model for: the layer order with several kits,
  `false` removing an entry, an unknown kit, `kits = false`; `chardoc` with a
  failing read, a held flush, slices, a newer version and a non-finite value;
  `Characters.forget` over every family and a name reused; and `label()` for
  every combination of count, grade and condition. **Every system's own law
  also runs with each soft dependency absent** (condition with no gear and no
  stacks, crafting with no condition, and so on). Checked with mutation tests
  through `scripts/capped`.
- Accessibility: one item line in one order, the count first, no commas inside
  a name, and the same words in every place that names the item.

## Not decided here

- **A migration runner** for saved documents. Each family carries a version
  and reads older ones. A runner is not built.
- **Kit versioning.** A kit changes when Lode does. We have not decided how a
  game pins it.
- **Who owns skills** is now decided, in ADR 0045. Its daemon asks
  `knows_skill`, `skill_level` and `can_pay`. Knowing a skill is the only
  gate. A missing `skill_level` is level 0, and a system puts the level in
  `data.skill` of its event, where a `modify` hook reads it (ADRs 0019,
  0022, 0024, 0025 and 0034). ADR 0045 also owns `use_skill`,
  `can_use_skill`, a skill's tags and power, and any cooldown. ADR 0038 owns
  `intents` and a pack's list of skills.
