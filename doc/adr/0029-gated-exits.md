# ADR 0029: Gated exits

Status: proposed. Nothing is built. Owner: Andy.

Amended by ADR 0032 (five terms and a resolver form) and ADR 0033 (a follow
is a walk). The amendments are marked "Amendment" below.

Revised after the design review of ADRs 0015 to 0026.

## Context

An exit that only some characters may use was designed inside ADR 0018
(reputation): "the guards bar the gate while your heat is high". The review
found that this does not belong there:

- It changes `std` (the `exits` schema, `Living:go`), which is shared by
  every game and every system.
- Other systems want the same thing. ADR 0028 lets gear grant `flying`, and a
  game will want an exit that needs `effect:flying`. ADRs 0022 and 0024 test
  conditions on a living too. Each would invent its own grammar.
- The grammar is a small language. It needs one owner, one parser and one
  lint.

Facts we checked:

- `exits` in `lib/lode/std/prelude.lua` (about lines 91 to 102) accepts
  `{ to = ... }` and then **discards every other field**. The result is a
  plain table of direction to resolved path. A `needs` or `deny` field is
  silently lost today, so this ADR needs a real schema change.
- `Living:go` resolves the exit and calls `move`. `Object:move` is the one
  write.
- ADR 0020: a seal runs after every hook, may cancel with a sentence, and no
  game file can remove it. Identity fields are fixed. ADR 0028
  defines `Effects.has`. ADR 0027 defines `has_tag`, `texts` and `label()`.
- The word `needs` has **one** meaning in Lode: a needs text, as defined
  here. A recipe's list of inputs is `inputs` (ADR 0024), and a hook's note of
  what it relies on is `relies_on` (ADR 0020). ADR 0027 lists the words.

## Decision

### The needs grammar

A **needs text** is one or more terms joined by `and`. Nothing else: no
`or`, no `not`, no brackets (see "Not decided"). A term is one of:

| Term | True when |
|------|-----------|
| `<measure> <op> <band or number>` | a measure of ADR 0018 compares so |
| `<measure> <op> <band or number> @ <node>` | the same at a place or faction |
| `effect:<id>` | `Effects.has(who, id)` is true (ADR 0028) |
| `status:<id>` | `Status.has(who, id)` is true (ADR 0028) |
| `tag:<id>` | `has_tag(who, id)` is true (ADR 0027) |
| `at:<room id>` | `who` is in that room (ADR 0031 id). Owner: quests |
| `quest:<id>[/<step>]` | the quest (or step) is done. Owner: quests |
| `quest_active:<id>[/<step>]` | the quest (or step) is active. Owner: quests |
| `did:<command>` | `who` has run that command. Owner: quests |
| `pref:<name>=<value>` | `who`'s preference has that value. Owner: prefs |

**Amendment (ADR 0032).** The last five rows are owned by the quest daemon
and the prefs system, and are defined in ADR 0032, part 1. They are read-only
like the others. They follow the same rules here: a term whose resolver is
missing is a load error, and the limits of 200 characters and 6 terms stay.
The `=` in `pref:` belongs to the term and is not an `<op>`.

- `<op>` is one of `<  <=  ==  !=  >=  >`. A band name compares by the order
  of its bands. A number compares as a number.
- Ids match `^[a-z][a-z0-9_]{0,31}$`. A text is at most 200 characters and 6
  terms.
- **Who owns a term.** A measure term is checked by the reputation daemon, and
  an `effect:` term by gear. The module `lode/util/needs.lua` only parses. A
  system registers its resolver with `Needs.resolver(kind, fn)`. A term whose
  resolver is missing (a measure term in a game with no reputation) is a load
  error, not a pass.
- **Amendment (ADR 0032): the resolver form.** A term is `<kind>:<rest>`, or
  a measure term. `Needs.resolver(kind, r)` takes `r` as a function
  `check(who, rest)` (the older form), or a table `{ check = fn, parse = fn }`.
  `parse(rest)` runs once at load. It returns a compiled value or an error
  with a did-you-mean hint, so a typo in `did:` or `pref:` fails the file,
  not the play. `check` then receives the compiled value. The `rest` of a term
  is the text up to the next ` and `, and is at most 64 characters. A resolver
  owns the grammar of its `rest`, so `at:town/square` and `pref:brief=on` need
  no change to the parser.
- `Needs.compile(text)` parses once and caches. It answers a list of terms or
  an error with a did-you-mean hint. `Needs.check(who, text_or_compiled)`
  answers `ok` and a list of the **missing** terms. It reads state and never
  writes it. `Rep.check` and `Rep.compile` of ADR 0018 are these two calls
  for a measure-only text.

### Exit fields

An exit is a path, or a table:

    exits = {
      south = "game/domains/port/quay",
      north = { to = "game/domains/keep/gate", needs = "heat < high",
                deny = "The guards bar the gate." },
      up    = { to = "game/domains/sky/ledge", needs = "effect:flying" },
    }

- `to` is required, as today.
- `needs` is a needs text. Without it the exit is open to all.
- `deny` is the refusal the player hears: one plain sentence, at most 120
  characters. Without it Lode builds one (see "Speaking").
- Any other field is an error with a did-you-mean hint. Today it is lost
  without a word.
- **Schema change.** The `exits` type in `lode/std/prelude.lua` keeps its
  result as it is (direction to resolved path), so nothing that reads
  `self.exits` changes. It adds a second result, `self.exit_rules`: direction,
  or link key (ADR 0031), to `{ needs = <compiled>, deny = <text> }`, filled
  only for an exit or link that has a rule. Direction keys and link keys
  never clash, because a link key that equals a direction is refused.
  `Needs.compile` runs when the room loads. A typo in a measure, band
  or effect fails the room load with the room, the exit and the hint.
- A room with no rule has no `exit_rules` table, and nothing changes for it.
  This is an amendment to ADR 0007 and `doc/lib/objects.md`, made first.

### The event and who may pass

`Living:go` emits the event `living_move` (ADR 0020) with
`data = { who, from, to, dir, via }` and `subjects = { "who" }`. `via` is
`"exit"` for a walk and another word for anything else (`"teleport"`,
`"recall"`, `"staff"`). `apply` is `Object:move`.

- **The `living_move` seal** (ADR 0020, "Core hooks and seals") checks the
  exit rule when `via = "exit"`. If the exit has a rule and `Needs.check`
  fails, it cancels with the refusal. It runs after every hook, so a game
  file can neither remove it nor defeat it. The builder list names this
  check `living_move.needs`.
- **Fixed fields:** `who`, `from`, `to`, `dir`, `via` and `follow` (ADR
  0020). A hook cannot send a walk to another room, or turn it into a
  teleport, to slip past the rule.
- A game adds its own rules as `modify` hooks on `living_move`, for anything a
  needs text cannot say. A `modify` hook may also cancel.
- **Amendment (ADR 0033): a follow is a walk.** A party member who follows
  the party's guide (the `party_follow` preference) calls
  `Living:go(dir, { follow = true, done = fn })`. The second argument is
  optional, and a typed direction leaves it out. `Living:go` copies `follow`
  into the event, so the data becomes `{ who, from, to, dir, via, follow }`,
  with `follow` `nil` for any other move, and passes `done` to `Events.run`
  (ADR 0020, "Results of a follow-up"). A follow starts from an `after` hook,
  so its move is queued, and `done` tells the party how it ended. `via`
  stays `"exit"`, so the seal gates a follow like a typed direction. A
  follower who fails a rule hears the same refusal and stays.
- **Only exits are gated.** A teleport, `recall` and a staff move are not
  asked, so a rule can never trap a player or lock out staff.
- **It fails closed.** A rule that cannot be evaluated (a measure a game
  removed after load) cancels the move with the default refusal and is logged
  once for the room and exit. A typo cannot let the wrong player through.
- The check reads state at the moment of the move. A living that loses the
  effect a moment later is not pulled back.

### Speaking

- **The refusal is one short sentence and says what is missing.** With a
  `deny`, the player hears that sentence and nothing else. Without one the
  default is `texts.exit_denied`: "You cannot go north. You need flight." It
  names the direction and at most two missing terms, in the player's words
  (`Text.list`). Measure terms use the band's name. An `effect:` term uses
  `texts.effects[<id>].name` from the gear config (ADR 0028) and falls back
  to the id with underscores as spaces. A `status:` term uses
  `texts.status[<id>].name` in the same way. A hidden measure (ADR 0018) is
  never named: the text says "You cannot go north." and no more.
- **The exits line shows a gated exit as gated.** When the viewer would be
  refused now, the exit carries a parenthesis: "Exits: south and north
  (barred)." The word is `texts.exit_gated`. A parenthesis is safe in a
  spoken list, and a listener learns it before walking. An exit the viewer
  may use is plain. This tells a screen-reader player what a sighted player
  sees at once. It adds one word and no timer.
- The same words are in the room line, the `exits` command and the refusal.
  `deny` is author text and goes through the same text path as a room
  description.
- An NPC reacts with `on_greet(who)` as today. It may read the same checks.

### Tooling and lint

- `Lint.register("needs", fn)` reports: a term that does not parse; an unknown
  measure, band or node; an `effect:` id that no `texts.effects` entry names
  (a warning, because Lode holds no list of effects); an unknown tag (a
  warning); a `deny` that is long or has no full stop; a `needs` on an exit
  with no `deny` when the game sets `require_deny = true`.
- **Amendment (ADR 0032):** the lint knows the five new terms. An `at:` term
  on an exit is a warning (it says only that the walker is already in a room).
  A `did:` or `pref:` term that names nothing known is an error with a
  did-you-mean hint (the resolvers' `parse`).
- The builder command that lists a room shows each exit's rule, so an author
  can see why a gate is shut.

## Consequences

- No driver change. The work is `lode/util/needs.lua`, the `exits` change in
  the prelude, `Living:go` emitting `living_move`, the seal, the room
  line, a lint, a guide in `doc/lib/` and a builder help topic.
- ADR 0018 drops its gating section and cites this ADR. ADR 0028 names its
  `effect:` term here. It depends only on ADR 0020 for the event, so it may
  be built before reputation. A game with no `needs` on any exit sees no
  change.
- Needs a lexlegis law with a model of rooms, exits and livings over: parse and
  compile errors, `and` of several terms, band and number comparison, an
  `effect:` term after a wear and a remove, a `tag:` term, a walk, a teleport
  and a staff move, a failed rule, a rule that cannot be evaluated (closed), a
  `modify` hook that cancels, the default and the custom refusal, and the
  exits line before and after the state changes. Checked with mutation tests
  like `EncounterLaw`, through `scripts/capped` (`AGENTS.md`). The same law
  runs with no kit and with the fantasy kit (ADR 0027).
- Metrics: none new. The pipeline counts in `events{family}` (ADR 0020). A
  refusal is a cancelled `living_move`, counted as `cancelled` in
  `events_outcome` and logged with its kind.
- Accessibility: one short refusal sentence, the same words everywhere, the
  gate told before the walk, no colour or timer, and the missing thing named.

## Not decided here

- **`or` and `not`.** A text is a list of `and` terms today. A door that needs
  "flying or a key" is a `modify` hook until we see how often it is asked.
- **A hidden exit.** A gated exit still shows. **Amendment (ADR 0050):** an
  exit may set `conceal`, and it is hidden until a character notices it.
- **Gating other things:** a room that refuses entry. A later ADR may add
  `needs` to it with this grammar. **Amendment (ADR 0034):** doors, locks and
  containers are in ADR 0034. An exit gains a `door` field, and `needs` stays
  on the exit.
- **Tags of carried items in `tag:`.** Today `tag:` reads the living's own
  tags.
- **Pets.** Whether a pet may pass when its owner may. A party follower
  passes only on its own (ADR 0033, amendment above).
- **A separate refusal for each term.** One `deny` covers the whole text.
