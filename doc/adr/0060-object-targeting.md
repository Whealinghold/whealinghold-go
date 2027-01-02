# ADR 0060: Object targeting

Status: proposed. Nothing is built. Owner: Andy.

One central targeting system turns what a player types for "which things" into
a list of objects, and it is the one place that checks what the character can
see. No command matches a name or lists candidates on its own. `get all`,
`get all sharpened`, `get all knife` and `get all knife except sharpened` all
work, and so does every command that takes a thing. The grammar has one rule
for a word and one word, `except`. An author adds a tag to an item and players
can target it at once.

## Context

Facts we checked:

- `Living:find_in(box, word)` finds the first thing that `matches` one word.
  `get` and `drop` pass the whole argument as that one word, so `get all`,
  `get 2 knife` and `get sharp knife` cannot work.
- `Object:matches(word)` compares the word with each of the item's `ids`
  (`lode/std/object.lua`). Items have no tags today. ADR 0048 gives items
  `tags`, and ADR 0055 already matches an item by tag. A skill such as `hone`
  (ADR 0045) can add a tag when it runs.
- `lode/util/args.lua` already splits a line into parts (`from chest`,
  `to Bob`). It hands a command the part text as the player typed it. This ADR
  parses one such part. It does not replace `Args`.
- ADR 0050 says one gate, `Vis.sees`, filters every list and name. ADR 0047
  says a `fixed` item refuses the take path. ADR 0055 says give has one door.
- `AGENTS.md`: a listener cannot glance twice. The answer to `get all` must be
  one short sentence that says what happened.

What a player needs: to say "all of these, but not those" in plain words, and
to hear what was done in one line.

What an author needs: to add a word to an item and have it work in every
command, with no parser change.

The RetroMUD help (the reference we were given) shows what players expect:
`all`, a number, `except`, and a long list of built-in words (`weapons`, `worn`,
`weight over:10`, container states and so on). We take the first three. The
long list is a second vocabulary to learn and to keep in step with the game.
Here, every one of those words is a **tag** the author chooses.

Alternatives we weighed:

- **RetroMUD's syntax.** It has `max`, nested `except`, comma lists and
  `over:` and `under:` filters. It is powerful and hard to remember, which is
  the complaint we start from.
- **A query language** (`tag=sharpened and not worn`). Exact, but nobody types
  it in a fight, and a screen-reader player must spell the symbols.
- **Built-in words for each property** (`worn`, `heavy`, `empty`). Each is
  a rule of play, so it does not belong in `std`. As tags a game adds them.

## Decision

`lode/util/target.lua`, a Lua module. **No driver change and no efun.** It is
text handling over objects, it may call hooks, and it is not a security
boundary (`AGENTS.md`, "Go or Lua").

### 1. The grammar

```
target  = [ "all" | number ] words [ "except" words ]
words   = word { word }
```

- **A word is matched against the item's target words**: the words of each
  of its `ids`, and its tags. A term matches when **every** word of it is
  found. So `sharpened`, `knife` and `sharpened knife` are all terms, with no
  mode to choose. A tag and an id share one rule.
- **`all`** takes every match. `all` alone takes every visible thing in the
  scope. Without `all`, the command gets the first match, as today.
- **A number** takes that many matches: `get 2 knife`. `get knife 2` takes the
  second knife, which is how people say it now.
- **`except`** removes every item that matches the words after it. It comes
  last. There is one `except` and no nesting. `get all knife except sharpened`.
- **Little words are ignored**: `a`, `an`, `the`, `of`, `my`, `some`. So
  `get all of the knives` works. A plural `s` is tried after the exact word.
- **A comma** ends one target and starts another: `get knife, shield`. Each
  target is parsed alone, and `except` ends the whole line, so
  `get all knife, all sword except sharpened` removes from both. There is no
  `max` (use a number) and no `or` other than the comma.

The four commands in the request, with a sharpened knife (`sharpened`), a
plain knife and a sword in the room:

| Line | Result |
|---|---|
| `get all` | knife, knife, sword |
| `get all sharpened` | the sharpened knife |
| `get all knife` | both knives |
| `get all knife except sharpened` | the plain knife |

### 2. The API

```lua
local Target = load_object("lode/util/target")
local res = Target.find(who, text, { scope = here, many = true })
-- res.items   the matched objects, in a steady order (see 4)
-- res.count   how many matched before the cap
-- res.why     a short sentence for the player when items is empty, or nil
```

- `who` is **the viewer**. It is required and it is a living. Every call is
  judged by what `who` can see (section 4). There is no option to turn that
  off, and no call that takes a list of objects from the caller and skips the
  gate.
- `scope` is a container, or a list of them for `drop` (you, then the room).
  The command names the scope. `from chest` gives `scope = chest`.
- `many = false` is for a command that takes one thing (`look at`, `give`):
  `all` and a number greater than one are refused with a short line.
- The command keeps its own rule for what it does to each item. `Target` only
  chooses. `get` still calls `Living:take` for each item, so `can_take`,
  `fixed` and capacity (ADR 0047) run as before.
- `Target.words(item)` returns the item's target words. It is
  `item:target_words()` if the item has one, so an author overrides it.

### 3. Tags on items

Targeting reads `item:has_tag(t)` and `item:tags()`, the calls `Living`
already has (ADR 0012). ADR 0048 adds them to items. This ADR adds no tag
storage.

- A tag that changes at run time (`hone` adds `sharpened`) is saved with the
  item through `persistent`. Two methods write it, so one place owns it:
  `Item:add_tag(t)` and `Item:remove_tag(t)`. Both are no-ops when nothing
  changes, and both are plain data (no hook, no event).
- **A tag a player must not learn is not a target word.** `get all cursed`
  would tell a player which items are cursed. The default `target_words`
  leaves out a tag that is listed in `game/config/targeting.lua`
  `secret = { cursed = true }`, and a tag that starts with `_`. Lode ships
  no secret tags.
- Tag words are plain lower-case words. A tag with a space or a digit is a
  lint error in `just check-game`.

### 4. Order, caps and what it may reveal

- **One gate, in one place.** `Target.find` is the central targeting system.
  It keeps every candidate in `scope` that passes `Vis.sees(who, item)`
  (ADR 0050) and throws the rest away **before** it does anything else. The
  order is fixed:
  1. walk `scope` in order and keep what `who` sees;
  2. match the words, `except` and `all` against that seen set only;
  3. count, apply a number and the cap over the matches.
  So a number counts only seen things (`get knife 2` is the second knife you
  see, and a hidden knife before it does not shift it), `all` never takes a
  hidden item, and `get all sharpened` cannot show that a hidden item has the
  tag. A word that matches only a hidden item gets the same reply as a word
  that matches nothing, and a typo suggestion is drawn from the seen set
  only (ADR 0050, "Not told apart from absent").
- **The viewer is the whole rule.** An NPC that uses `Target.find` is judged
  by its own sight, the same as a player. A seen set is never cached between
  calls: a light going out between two lines changes the next answer.
- **Two exceptions, both from ADR 0050, both named in the code.**
  What you carry is not filtered: a scope that is the viewer's own inventory
  skips the gate, so you can drop a knife in the dark. And in a fight, a
  fighter may name an opponent it already fights even if it does not see it:
  the command passes `opponents = true`, the match then also admits those
  opponents, and the attack has `sees = false` (ADR 0052). Nothing else
  widens the set.
- **Other listings use it too.** `Room:describe` and the item lists, `look`,
  `examine`, `give`, `put`, `wear` and the shop lists ask `Target` for
  "what can `who` see in `scope`" through `Target.visible(who, scope)`, which
  is the same step 1. A game that writes a listing or a command and reads
  `all_inventory` itself has turned hiding off for it (ADR 0050, Consequences).
  `just check-game` warns when a command file calls `all_inventory` or
  `Living.find_in`.
- **A steady order.** Items come in the order of `all_inventory`, so the
  same line gives the same list, and a number picks the same knife twice.
  Stacks (ADR 0023) count as one item, and `get 3 iron` takes from the stack.
- **A cap.** `all` returns at most `max_targets` items (default 50, in
  `game/config/targeting.lua`). The loop has an execution limit, and a room
  with 500 coins must not stall it. The reply says so: "That is the first 50."
- **Worn things are not in a pack.** `drop all` skips what is worn. To drop a
  worn item you name it (`drop helm`), the same as now. A game that wants
  otherwise adds a tag to the filter (section 6).

### 5. What the player hears

One sentence for the whole action, in a steady order, and never a line for
each item. A command builds it with `Target.said`:

- done: "You take a knife, a knife and a sword." Three or fewer items are
  named. Above three: "You take 12 things." The room hears the same count.
- part done: "You take 2 things. You leave 1: too heavy." The reasons come
  from the hooks that refused, and the same reason is said once.
- nothing matched: "You see nothing like that here." If a word of the term
  matches **no** item in the scope and is near a tag or id that does (a typo,
  `Suggest.distance`), add "Did you mean sharpened?" A hidden item never
  gives a suggestion.
- a word after `except` that matches nothing is not an error. `get all except
  cursed` works in a room with no cursed things.

### 6. Authors add words, not syntax

`game/config/targeting.lua` over `lode/defaults/targeting.lua` (merged by
key, ADR 0027):

```lua
return {
  max_targets = 50,
  secret = { cursed = true },
  -- a word that means "any item with one of these tags"
  groups = { weapons = { "weapon" }, armour = { "armour", "shield" } },
  -- words that are not targets, added to the ignored list
  ignore = { "that" },
}
```

A **group** is a word that stands for a tag list. `get all weapons` is a term
of one word, and it matches an item with any tag of the group. Lode ships no
groups, because no genre word may be in `std` (`doc/lib/conventions.md`). The
fantasy kit ships `weapons` and `armour`.

What an author does for the `hone` case: the skill calls
`item:add_tag("sharpened")`. Nothing else changes. `get all sharpened`, `drop
all sharpened` and `give all sharpened to Bob` work with no further code.

### 7. Where it is used

Every command that names a thing, in this order of work: `get`, `drop`,
`put` (ADR 0048), `give` (ADR 0055), `wear` and `remove`, then `look`. Each
passes its scope and whether it takes many. `Living:take(word)` and
`Living:drop(word)` keep working for one word, so lib code that calls them
does not change. `Living.find_in` is removed: ADR 0050 already gives it a
viewer and a skip, and `Target.find` is that function, so there is only one.
A call that still names `find_in` fails the lint above.

### 8. Accessibility

- The grammar has no symbols. Everything is a word a screen reader speaks,
  and no punctuation is required (the comma is optional: `get knife and
  shield` is also a list, with `and` as a comma).
- The reply is one sentence with a count, so a listener learns the size of
  the action first.
- A typo gets a spoken suggestion, not silence.
- Nothing depends on timing, and nothing is redrawn.

## Consequences

- One rule replaces the question "is this word an id or a tag?". An author
  who names a tag `knife` on a sword gets a sword that answers to `knife`.
  That is the author's choice and the lint does not stop it. It warns when a
  tag is also the first id of any item in the game.
- A tag can now leak what an author meant to hide. The `secret` list and the
  leading `_` are the guard, and the default is open, so an author has to mark
  a secret. The help topic for builders says so.
- The parser has no `over:10` or `under:10`. An author who wants "heavy"
  makes a tag and keeps it in step, or writes a group hook later. This ADR
  leaves that out on purpose.
- `all` in `get` is now a real risk to the loop and to a player's pack, so it
  has a cap, a single message and the same hooks as a single take.

## Tests

A lexlegis law over random rooms, items, tags and viewers (some blind, some
with hidden things) checks what the central system must never do:

- no item in `res.items` fails `Vis.sees(who, item)`, except the two named
  exceptions;
- the result for a line is the same if hidden things are added to or removed
  from the scope (nothing leaks, and a number never shifts);
- `res.why` is equal for "matches only a hidden item" and "matches nothing";
- `all` never returns more than `max_targets`, and the order is steady.

Plus plain tests for each row of the table in section 1 and for the grammar
(little words, plural, comma, `except`, a bad line).

## Open

- Should `except` accept a number (`get all knife except 2`)? Left out:
  numbers change as items move.
- `drop all` with worn gear: skip, as decided, or ask once with `Modal`?
- A `keep` tag that protects an item from `drop all`, `give all` and
  `sell all` is a likely first request. It needs no code: it is a tag and
  `except keep`. A per-command default `except` is not designed.
