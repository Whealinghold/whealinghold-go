# ADR 0055: Giving and receiving items

Status: proposed. Nothing is built. Owner: Andy.

A character hands an item to an NPC, to finish a quest. A player hands an item
to another player, so that they can trade. Both go through one door, the
`item_give` event of ADR 0047, and both ask the **receiver** first: "do you
want this?" An NPC wants only what its data lists. A player is asked, and
must say yes. No new way to move an item is added. `Object:move` stays the
only write.

Words such as pelt, sword and hunter are example words only. Lode names none
of them (ADR 0027, vocabulary).

## Context

Facts we checked:

- ADR 0047 (proposed): `Object:move(dest, opts)` asks `dest:accept` and
  `from:release`. `Living:give` is the one path for `give <item> to <who>`.
  It checks that the other living is in the same room, runs the item's
  `can_give`, then the move (where `accept` checks capacity, with no force),
  then `on_give`. `item_give` wraps it (stages `base`, `modify`, `apply`,
  `after`). Nothing asks the **receiver** whether it wants the item. The
  receiver's `accept` only checks weight and `holds`.
- ADR 0032: a quest step that needs an item has no term. "A hook that sees the
  pickup calls `Quests.complete`." `Quests.complete(who, quest, step)` and
  `Quests.progress(who, quest, step, n)` are the calls an NPC or hook makes.
- ADR 0038: an NPC is data (`npc { }`), and an NPC command goes through an
  allow-list. ADR 0029: the `needs` grammar can say `quest:<id>/<step>`.
- ADR 0023: `get 3 iron` splits `n` off a stack first and moves the new stack.
  ADR 0035: money is a wallet number, moved by `Money.pay`, never an item.
- ADR 0053: an ignore gives the same sentence as an opt-out, and a seal keeps
  an opt-out that no hook can remove. ADR 0050: a living you cannot see gets
  the refusal of a name that matches nothing.
- ADR 0046 (shops) and ADR 0039 (loot) move items with `force`. They are
  not gifts and need no consent.
- `AGENTS.md`: a listener cannot glance twice. A message must be short, in a
  steady order, and must never depend on a timer.

What an author needs:

- A quest NPC that takes "two bear pelts" in one line of data, and advances
  the step, with no code.
- An NPC that does not swallow whatever a player hands it.
- A way to make a quest item that cannot be traded on.

What a player needs:

- To give and to receive without being spammed, overloaded or tricked.
- To be told what happened in one sentence, in one order.

Alternatives we weighed:

- **A general `move` daemon.** `Object:move` with `accept` and `release`
  already is the one gate, and ADR 0047 made the hooks for it. A daemon
  would be a second door, and a game could use either. We add the missing
  question (the receiver's) to the door that exists.
- **Give to a player at once, as to the floor.** A player can then fill
  another's pack with junk, push them over their load, or flood a screen
  reader with lines. The receiver must agree.
- **Escrow** (take the item first, give it back if refused). The item then
  vanishes from the giver during an offer, and a crash loses it. The item
  stays put, and everything is checked again at the end.
- **An NPC that takes anything.** A player who fumbles `give` loses the item
  to a guard. An NPC refuses before anything moves.
- **A timer on an offer.** A listener cannot race a clock. An offer ends by a
  change of state, never by time.

## Decision

Three pieces, and no driver change, no efun and no saved key:

1. a receiver gate, `can_receive`, in the core stage of `item_give`;
2. `wants` on an NPC, for hand-in to quests;
3. `Offers`, a memory-only daemon for a player's consent, and `Transfer`, a
   pure module for preflight and a batch commit (the seam for trade).

### 1. The receiver gate

| Question | Asked of | Hook | Default |
|----------|----------|------|---------|
| May it leave? | the item, the giver | `can_give` (ADR 0047) | `true` |
| Does the receiver want it? | the receiver | `can_receive(item, from, count)` | a player: `true`, then part 3. An NPC: `false`, then part 2 |
| Can the receiver carry it? | the receiver | `accept` (ADR 0047) | weight and `holds` |
| After the move | item, receiver | `on_give`, `on_receive(item, from, count)` | nothing |

- `can_receive` is an **ask hook**: pure, and it returns `true` or one short
  sentence (at most 200 bytes, escaped). It is a method on any living, so a
  game class overrides it: a shrine that takes only offerings, a vault that
  takes nothing.
- "Will you take it" and "can you carry it" are two questions with two
  sentences: "The hunter doesn't want that." and "Bo cannot carry that."
- **The order in `item_give`.** In `base`: the item is not `fixed`, then
  `can_give`, then the receiver is in the same room and the giver sees it
  (`Vis.sees`, ADR 0050), then `can_receive`, then the consent of part 3.
  `modify` is for game rules ("nothing changes hands in a sanctuary") and may
  cancel. `apply` is the move, where `accept` checks capacity. Then
  `on_give`, `on_receive`, and `after`.
- **The seal.** `can_receive` and the consent are core hooks. A `modify` hook
  may cancel, and can never add a receiver or overrule a refusal. `force`
  skips them, and Lode uses `force` only for loot, shops, crafting and staff
  (ADR 0047).
- **`item_give` data** gains `via`: `"give"`, `"offer"`, `"trade"` or
  `"quest"`, and `receiver` (a living). ADR 0020's kinds do not grow.

### 2. An NPC takes only what it wants

An NPC has an optional `wants` list:

    npc {
      name = "the hunter",
      wants = {
        { match = { item = "game/items/bear_pelt" }, count = 2,
          needs = "quest:pelts", quest = "pelts", step = "deliver",
          say = "The hunter nods. \"That will do.\"" },
        { match = { tag = "tail", from_tag = "animal" }, count = 3,
          quest = "tails", step = "deliver" },
      },
    }

`item = "game/items/bear_pelt"` alone is a short form of `match = { item =
"game/items/bear_pelt" }`. What `match` may say is in "What an item is"
below.

| Field | Rule |
|-------|------|
| `match` | what the item must be (see "What an item is"). Never a name |
| `count` | a whole number from 1 (default 1): units needed in total |
| `consume` | `true` (default): the item is destroyed. `false`: the NPC keeps it |
| `needs` | optional, a needs text (ADR 0029). The entry counts only while it is met |
| `quest`, `step` | optional: the quest step that this hand-in finishes |
| `say` | optional sentence. Without it, Lode says "{name} takes {item}." |
| `can_receive` | optional function for a game rule over the entry |

- **A default of no.** The NPC's `can_receive` is true only if some entry
  matches the item and its `needs` are met. Nothing matches: "The hunter
  doesn't want that." Nothing has moved. A player never loses an item to an
  NPC that did not ask for it.
- **Counts over several gives.** `count = 2` with `give 1 pelt` twice: the
  first is taken and the NPC says "{name} takes the pelt. One more." The
  progress is `Quests.progress(who, quest, step, n)` (ADR 0032, a `count`
  step), so it is saved with the quest journal and not on the NPC. With no
  `quest`, the hand-in is a one-shot: the whole `count` must come in one give.
- **Too many.** A give of more than the NPC still needs moves only what it
  needs. One sentence says how many: "The hunter takes 2 of the 3."
- **What the quest sees.** When the move is done (`item_give`, `after`), Lode
  calls `Quests.progress` or `Quests.complete` for the giver, in a protected
  call. The quest daemon never moves an item and never looks at the NPC.
  `consume = false` leaves the item in the NPC's inventory, and a reset clears
  it (ADR 0038). A `consume = true` item is `destruct`ed after the quest call.
- **A quest item that must not trade on.** The item sets `can_give` to refuse
  a living that is not a quest NPC (ADR 0047), with its own sentence. Lode
  ships no `quest_item` flag. It is one hook.
- **Other NPC reactions** (a thank-you, a follow-up line) go in `on_receive`.
  It is a game hook and runs after the move.
- NPC `wants` is per NPC and is data, so a reset needs nothing saved.

### 2a. What an item is

A quest asks for one of three things, and each needs a different fact:

| The quest says | The fact | Example |
|----------------|----------|---------|
| a kind of thing | the item's blueprint, `item` | "a bear pelt" |
| a category | a tag or a material, `tag`, `material` | "a tail", "pelt" |
| where it came from | the item's **origin**, `from`, `from_tag` | "the head of the pirate king", "a tail from any animal" |

A `match` table holds any of these fields. **Every field that is present must
hold** (they are joined by "and"). At least one is required.

| Field | Holds when |
|-------|------------|
| `item` | the item's blueprint path is this one |
| `tag` | the item has this tag (items carry opaque tags, ADR 0048) |
| `material` | the item or stack is made of this material (ADR 0023) |
| `from` | the item's origin is this NPC blueprint |
| `from_tag` | the origin's creature had this tag when it died (ADR 0012) |
| `level_min` | the item level is at least this (ADR 0021) |

- **Origin is a fact that Lode stamps, and a player cannot forge.** An item
  has an optional `origin`, `{ path = "<npc blueprint path>", tags = { ... } }`.
  It is a small part of the corpse's `origin()` (ADR 0039, N36): `path` and
  the creature's tags at the moment it died. It is
  saved in a reserved key (`_origin`, like `_lit`), and only when present.
  The path is at most 96 characters, and there are at most 8 tags of at most 32
  characters each.
- **Who writes it.** Only two callers: `Npc.die` for a drop whose entry says
  `origin = true` (ADR 0039, N34), and `Item.stamp(item, origin)`, which a
  game's own skill or crafting step calls (a butchering skill, a trophy
  maker). An item file may **not** set `origin`: it is an error in
  `check-game`. A shop, a loadout, a pool and a recipe never stamp one. So a
  head bought from a vendor can never match `from = "game/npcs/pirate_king"`.
- **It is opt-in.** A drop without `origin = true` has none, so ordinary loot
  stays unstamped and merges as before. An unstamped item never matches
  `from` or `from_tag`.
- **Stacks.** The merge key of ADR 0023 gains the origin (`path` and the
  sorted tags). Tails from a wolf and from a rat are two stacks. A split
  keeps the origin. Only stamped drops pay this cost.
- **Counting.** `count` is units. A hand-in may mix stacks and blueprints
  that each match: three tails from three animals are three units. A game
  that wants three **different** animals writes a `can_receive` function on
  the entry (it is asked with the origin).
- **A unique item** ("the head of the pirate king") needs no flag. It is a
  blueprint dropped by one NPC with `origin = true`, and matched by `from`. If
  the NPC respawns, a second head is a second head: that is a game rule, and
  the guide says so.
- **What is said.** "{item}" in a `say` text is the item line (ADR 0027). The
  line never shows the origin, but it may: a game's item `desc` may read it
  (`examine`). Lode adds no word for it.
- **The quest text** says what is wanted in the author's words. It is not
  built from `match`, so a hint never reveals an origin the player has not
  found.

### 3. A player is asked first

- **`give <item> to <name>` to a player makes an offer.** The item stays with
  the giver. The giver hears "You offer a sword to Bo." The receiver hears
  "Ann offers you a sword. Type accept or decline." once.
- **`accept [name]`** and **`decline [name]`** answer. With one pending offer
  the name is not needed. With several, the bare word names them in one
  sentence, oldest first: "Offers: a sword from Ann, a map from Cy. Type
  accept and a name." These are plain verbs. They do not clash with `quest
  accept` (ADR 0032), which is a subcommand.
- **The end check.** On `accept`, the normal `item_give` runs with `via =
  "offer"`. Everything is asked again, so the answer is true now: the giver
  still holds the item, the receiver is in the same room, `can_give`,
  `can_receive`, `accept` (capacity). A failure is one sentence to the
  accepter and one to the giver, and the offer ends.
- **An offer ends by a change of state, never by time:** the receiver accepts
  or declines, either leaves the room, either logs out or is link dead, the
  item moves or is destroyed, or the giver makes a new offer of the same item
  to the same player. Each end tells the giver once ("Bo declines." or "The
  offer to Bo ends."). The receiver is told only when they still hold a
  pending offer that stops ("Ann's offer ends.").
- **Limits.** One pending offer for each giver and receiver pair and item, at
  most `offers.per_receiver` (default 5) pending for one receiver, and at most
  `offers.per_giver` (default 5) for one giver. Past that the giver hears
  "Bo has too many offers." The count is the same for a busy and an
  ignoring receiver, so it shows nothing.
- **The preference `gifts`** (`lode/util/prefs.lua`): `ask` (default), `auto`
  (offers from party members are accepted at once, ADR 0033) or `off`. With
  `off`, or when the receiver ignores the giver (ADR 0053), the giver hears
  the **same** sentence, "Bo is not taking gifts." Nothing is queued. `auto`
  still asks `can_receive` and `accept`, so it can never overload anyone.
- **An NPC is not asked.** Part 2 decides. A player never needs `accept` for
  an NPC.
- **Stacks and quantity.** `give 3 arrows to Bo` uses the grammar of ADR 0023:
  it splits `n` off the stack when the offer is accepted, not when it is made,
  so the giver can still use the rest. A count above what is there: "You have
  only 2."
- **Money.** `give 50 gold to Bo` is a wallet change, not an item. It uses
  `Money.pay(from, to, amount, currency, "gift")` (ADR 0035), and the same
  consent, offer and sentences. The offer holds the number, and `accept`
  checks the balance again. Lode adds no kind for it. It is `item_give` with
  `item = nil` and `money = { currency, amount }`. A game that has no wallet
  (ADR 0035 not built) has no money give.
- **What the listeners hear.** Bystanders hear nothing of an offer. A
  completed give is one `sight` line to the room: "Ann gives Bo a sword." (ADR
  0052). It goes only to those who see Ann. A hidden giver stays hidden
  (ADR 0051): a give from hiding ends the hide, as `say` does.

### 4. The seam for trade

A trade window is a later ADR. This one makes the piece that it needs.

**`Transfer.batch(moves, opts)`**, in `lode/util/transfer.lua`. A move is `{
item, to, count }`, or `{ money, from, to }`. The function:

1. **Preflights** every move with the asks only: `release`, `can_give`,
   `can_receive`, and `accept` with the batch's own moves applied in order (so
   two items into one pack are counted together). Nothing is written.
2. If any ask refuses, answers `false, index, reason`, and nothing has moved.
3. Otherwise **commits** in order through `item_give` (`via = opts.via`). The
   loop is one thread, so no other apply runs between two moves. If a hook
   raises in the middle, the completed moves are undone in reverse order and
   the answer is `false, index, reason`.

- `Transfer.batch` is pure apart from the moves. It holds no state, and
  `Offers` (the daemon) holds the pending offers and, later, the sessions.
- A later trade session keeps the items and money of both sides in memory,
  and commits with one `Transfer.batch`. Each side confirms a **version** of
  the whole contents, and any change resets both confirmations. That is a
  rule for that ADR. It is named here so that the seam does not have to
  change.
- One offer is a batch of one move.

### 5. Commands and what the player hears

| Command | Says |
|---------|------|
| `give <item> to <name>` | to an NPC: the hand-in sentence (part 2). To a player: the offer sentence (part 3) |
| `accept [name]`, `decline [name]` | one sentence to each side |
| `offers` | pending offers you gave and got, one sentence each, oldest first |

- Every outcome is one short sentence, in the same order: who, what, result.
  No colour, no timer, no "please wait".
- A refusal never says why a **player** refused, beyond "not taking gifts".
  It never says that a player is ignoring the giver.
- A giver who cannot see the receiver (ADR 0050) gets the refusal of a name
  that matches nothing: "You don't see that here."
- Reader mode gets the same words. The item name is the item line of ADR
  0027.

### 6. Configuration

`game/config/give.lua` over `lode/defaults/give.lua`:

    return {
      offers = { per_receiver = 5, per_giver = 5 },
      gifts_default = "ask",        -- ask, auto or off
      texts = { ... },              -- one sentence for each outcome
    }

Each number is a whole number of 1 or more, and `gifts_default` is one of the
three words, or the file fails to load with a message.

### 7. Persistence

Nothing new is saved. Offers and trade sessions are in memory and end at
logout. `gifts` is a preference, saved with the others. An NPC's `wants` comes
from its file, and the progress of a hand-in is in the quest journal (ADR
0032).

### 8. Tooling and lint

`Lint.register("give", fn)` reports:

- a `match` with no field, an unknown field, an `item` that is not a
  blueprint that exists, or an unknown tag or material (an error);
- a `match` with `from` or `from_tag` that no drop or `Item.stamp` call can
  satisfy: no NPC drop entry with `origin = true` for that blueprint or tag (a
  warning, a scan of files and source, so it can miss some);
- an item file that sets `origin` (an error);
- a `count` that is not a whole number of 1 or more, or a `quest` or `step`
  that does not exist (an error);
- a `wants` entry with a `quest` but no `needs` that names it (a warning: the
  NPC would take the item before the quest is open);
- a `wants` entry with `consume = false` on an NPC with `corpse` or `drops`
  (a note: a kept item may be looted);
- a quest step that names an item in its text, and no NPC `wants` that item
  (a warning, a scan, so it can miss some);
- a `gifts_default` or `offers` value out of range (an error).

### 9. Metrics

`carry{event}` (ADR 0047) gains two values, `refused_receiver` and `offer`,
so it has eight. No item, NPC, player or quest id is a label.

## Builder and player documentation

- **In-game help:** `lib/lode/help/player/giving.md` (give, accept, decline,
  offers, the `gifts` preference) and `lib/lode/help/builder/handing-in.md`
  (`wants`, a quest step, a quest item that must not trade). Both are indexed
  as `AGENTS.md` asks.
- **Repo doc:** `doc/lib/npc.md` holds `wants` (N39). The give rules go in
  `doc/contracts/object-model.md` (L12) and `doc/lib/objects.md` when built.
  Lines stay within 80 characters.

## Dependencies and build order

1. **`can_receive`, `on_receive`, and the NPC default of no.** Needs ADR
   0047's `Living:give`. No events are needed, and a plain function runs the
   same order until ADR 0020 exists.
2. **`wants`, `match` and the quest link.** Needs ADR 0038 and ADR 0032.
   Without ADR 0032 a hand-in runs `on_receive` only. Origin (`from`,
   `from_tag`, `Item.stamp`, the `_origin` key) needs ADR 0039 for the drop
   and ADR 0023 for the merge key. Without them `match` has the other fields.
3. **Offers, `accept`, `decline`, `offers` and the `gifts` preference.** Needs
   `lode/util/prefs.lua`. Uses ADR 0033 for `auto` and ADR 0053 for an ignore
   only when built.
4. **`Transfer.batch`.** Needs nothing. It is built with step 3, or by the
   trade ADR.

Each step is shippable alone. A law runs with each soft dependency absent.

## Consequences

- No driver change. The work is `can_receive` and `on_receive` on `Living`,
  `wants` in the NPC schema, `lode/daemons/offers.lua`,
  `lode/util/transfer.lua`, three commands, a preference, the lint, help and
  texts.
- **Contracts change first** (`AGENTS.md`). `doc/lib/npc.md` (N39) holds
  `wants`. The rest is in this ADR until built.
- **Other ADRs are amended.** ADR 0047: the hook table and the order of
  `give` gain the receiver, `item_give` gains `via` and `receiver`, and
  `carry{event}` gains two values. ADR 0032: a step that needs an item uses
  an NPC `wants` with `quest` and `step`. ADR 0038: `wants` on an NPC. ADR
  0039: a drop entry may set `origin = true`. ADR 0023: the merge key gains the
  origin. ADR 0048: item tags are what `match.tag` reads. ADR 0027: the build
  order and the metric count.
- A game that writes its own `give` command and does not call `Living:give`
  has turned off consent. The guide says so.
- **Privacy.** A hand-in and an offer are not audited beyond the command name
  (`commands.md`). No offer is stored.
- Needs a lexlegis law with a model of players, NPCs with `wants`, items and
  stacks, and rooms:
  - an NPC with no matching entry refuses and nothing moves, for any item;
  - `match` joins its fields with "and", and a missing field never matches;
  - an unstamped item never matches `from` or `from_tag`, and an item file
    with `origin` is refused at load;
  - a drop with `origin = true` is stamped with the NPC's blueprint and its
    tags at death, and one without is not;
  - stacks with different origins do not merge, and a split keeps the origin;
  - a saved `_origin` is restored, and a bad one (too long, too many tags) is
    dropped with a log line;
  - a matching entry takes the item, advances the step once, and a second
    give of the same item after the quest is done is refused;
  - a `count` over several gives, a give of too many, and a one-shot entry;
  - `consume = true` destroys the item, and `false` keeps it in the NPC;
  - an offer never moves an item before `accept`, and `decline` and every end
    of state leave the giver's inventory unchanged;
  - `accept` checks everything again: a moved item, a receiver who left, a
    full pack, a raised `can_give`;
  - a hook or a `force`-less path never reaches a player with `gifts = off` or
    an ignore, and the giver hears the same sentence in both;
  - the limits of `offers`, and the same answer whether or not the receiver
    has room;
  - `auto` accepts only a party member, and still asks `accept` (capacity);
  - a stack split happens at `accept`, and a count above the stack is refused;
  - money: the balance is checked at `accept`, and `Money.pay` is the only
    write;
  - `Transfer.batch`: a refusal on move 2 changes nothing, two items into one
    pack count together, and a hook that raises on move 2 undoes move 1;
  - a giver who cannot see the receiver gets the refusal of no match;
  - no sentence tells a bystander about an offer.
  It runs with no kit, the fantasy kit and the cyber fixture kit, and it is
  checked with mutation tests through `scripts/capped` (`AGENTS.md`).
- **Accessibility:** one short sentence for each outcome, in one order; an
  offer waits until it is answered and never expires on a clock; a refusal
  never reveals an ignore; the same words on screen and in reader mode; no
  colour and no timer text.

## Not decided here

- **The trade window:** a session with items and money on both sides, a
  confirmed version and a commit. It uses `Transfer.batch`.
- **Giving to an offline character,** a parcel or mail. That is mail
  (`doc/roadmap.md`).
- **Give at range** (`throw`, ADR 0047) and **giving to a container** (`put`,
  ADR 0048). They use `can_receive` too, and need their own rules.
- **An NPC that gives back** (a swap: a pelt for a key). It is `on_receive`
  calling `Transfer.batch` from the NPC's own pack, a game rule for now.
- **A receiver who wants a reason:** "why is this gift refused" for a player.
  We say only "not taking gifts", on purpose.
- **Three different animals.** A `distinct` count over origins. A function on
  the entry does it today.
- **The killer.** "Bring the head of a pirate you killed yourself" needs the
  killer's name in the origin, which is a saved name on an item. It is not
  added.
- **Bound items** (a quest item that cannot be given or dropped at all). It is
  a game's `can_give` and `can_drop` today. A shared flag may follow.
