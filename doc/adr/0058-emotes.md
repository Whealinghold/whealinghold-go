# ADR 0058: Emotes

Status: proposed. Nothing is built. Owner: Andy.

An **emote** is a line about what a character does: "Ann smiles warmly at
Bo." There is **one command**, `emote`, and no emote is a command of its
own. Two kinds share it:

- **Canned emotes** are data files, tagged so they list in groups. Each may
  take an adverb and a target, or not.
- **Freeform emotes** are text the player writes. The owner may restrict who
  may write them.

Both are a new mode of `Comm` (ADR 0053), so they share its pipeline, its
ignore list, its history and its seal. Words such as smile, bow and warmly are
example words only.

## Context

Facts we checked:

- ADR 0053 lists "emotes and poses" as not decided, and gives `Comm` one event
  kind, `comm_send`, with a seal that no hook can pass. ADR 0052 says an emote
  is a `sight` line unless its author says otherwise, and gives the actor
  rule: a listener that cannot see the actor gets "Someone", or nothing for a
  `sight` line.
- ADR 0057 gives every living a pronoun set, and `Pron` takes a viewer so an
  unseen actor never leaks one.
- ADR 0054: a word that is not a command gets a typo reply. A bare `smile` is
  **not** a command here. Some MUDs make each emote a command, and a list of
  a hundred verbs buries the real ones.
- `doc/lib/npc.md` N10 and N11: an NPC may run `emote` in a routine, and an
  idle line that is a string is an emote (the NPC's name, a space, the text),
  under one speech floor.
- ADR 0027: data files merge by id, `false` removes one, and the lib may have
  64 metric names (about 50 are planned). `comm_send` is on the closed list of
  kinds, so this ADR adds none.

What an author needs:

- Add an emote by adding one file. Tag it, and it appears in a group.
- Say in the file whether it takes a target, an adverb, both or neither.
- Ship a demo set that works out of the box, and replace or remove any of it.
- Decide who may write freeform text.

What a player needs:

- To find an emote without reading a hundred names: by group.
- **To see what one emote supports before using it:** whether it takes an
  adverb, whether it takes a target, and an example line.
- To emote what the list lacks, if the owner allows it.

What a screen-reader player needs:

- Lists are short and in a steady order, a group at a time. Speech cannot be
  glanced at twice (`AGENTS.md`).
- Every emote line is one sentence. The actor reads the same facts that the
  room reads.
- Nothing depends on a colour, a timer or a symbol.

Alternatives we weighed:

- **Each emote its own command.** It clutters the command list and the help,
  and it collides with a game's own verbs. One command plus a table is one
  thing to learn.
- **Only freeform.** A player who wants to bow has to write the whole
  sentence, and a listener's line reads differently every time. Canned lines
  are short, steady and testable.
- **A free adverb.** Free text in a canned line is an escape hatch for a
  restriction. Adverbs are a closed list of data, so they need no restriction.
- **Flags for target and adverb in every file.** The fields a file has already
  say what it takes. A flag that disagrees with the fields is a bug, so there
  are none (part 3).
- **A new event kind.** `comm_send` already carries a speaker, a room, a
  listener rule and a seal. A second kind would repeat all four.

## Decision

`lode/daemons/comm.lua` gains a mode, `emote`. Emotes are files in
`lode/emotes/`. Adverbs are files in `lode/adverbs/`. The command is
`lode/cmds/players/emote.lua`, a thin file over `Comm.emote` and
`Comm.emote_free`. No driver change and no efun.

### 1. The command

| Player types | What happens |
|--------------|--------------|
| `emote` | Says the groups and how many emotes each holds |
| `emote list <group> [page]` | Lists the emotes with that tag, 20 a page |
| `emote adverbs [group] [page]` | Lists adverbs, by group the same way |
| `emote info <id>` | **Says what that emote supports** (part 2) |
| `emote <id> [adverb] [target]` | Runs a canned emote |
| `emote free <text>`, `:<text>` | Freeform (part 5) |

- `list`, `adverbs`, `info` and `free` are reserved words. No emote or adverb
  may have one of them as its id (lint).
- The words are data: `texts.verbs.emote` and the subcommand words are in
  `game/config/emote.lua`, and `false` ships none (ADR 0027). `:` is not a
  word and stays, like `'` for `say`.
- **Words that mark a target.** `at` and `to` (`texts.at_words`) force the next
  word to be read as a target, never as an adverb: `emote smile at warmly`
  names a target called Warmly.
- **Grammar.** After the id, the next word is an **adverb** if the emote takes
  adverbs and the word is one. Otherwise it is a **target**. Anything left is
  refused with one sentence. So `emote smile warmly bo` and `emote smile bo`
  both work, and an adverb wins over a name.
- A bare `smile` is still the typo reply of ADR 0054. That reply may suggest
  `emote smile` when the word is an emote id and the player may use it (a
  small amendment to ADR 0054).
- The listing shows only emotes the player may use (part 6). One they may not
  use does not exist for them: not listed, not suggested, and `emote <id>`
  gets the unknown-input reply (the channel rule of ADR 0053).

### 2. Seeing what an emote supports

A player must never have to try an emote to learn what it takes.

- **`emote info <id>`** answers in two sentences. The first says what it
  takes. The second is an example, built from the file's own lines:

      Smile takes an adverb and an optional target.
      For example: emote smile warmly bo.

      Bow needs a target and takes no adverb.
      For example: emote bow bo.

      Yawn takes no adverb and no target.
      For example: emote yawn.

  The example's result line follows, so the player hears what the room hears:
  `You would see: You smile warmly at Bo.` (the actor's line with the example
  target, never sent to anyone).
- **The wording is fixed** by the fields of the file (part 3):
  - adverb: "takes an adverb", "takes an adverb of the mood group" (when the
    file limits the tags, with `emote adverbs <group>` named in the sentence),
    "needs an adverb" (no default, and one is required) or "takes no adverb";
  - target: "takes no target", "takes an optional target", "needs a target".
  - A default adverb adds one clause: "Without one it uses warmly."
- **`emote list <group>`** marks only what is **required**, in a steady order:
  `bow (needs a target)`. An optional adverb or target adds no words, so a
  list of twenty stays short. The rest is one `emote info` away.
- **An unknown id** gets the unknown-input reply, with the nearest ids as in
  ADR 0054.
- **A refusal names the fix.** `emote bow` with no target says: "Whom do you
  want to bow to? Type: emote bow <name>." `emote yawn bo` says: "Yawn takes
  no target." `emote yawn warmly` says: "Yawn takes no adverb." Each is one
  sentence, and a refusal sends nothing to anyone.
- The same facts are in the GMCP package `Comm.Emote.Info` (name, tags,
  `adverb`, `target`), so a client can build a menu. The text is always sent
  too, and the package never replaces it.

### 3. An emote file

    -- lode/emotes/smile.lua
    return emote {
      id = "smile", tags = { "happy", "friendly" },
      adverb = true,
      self      = "You smile{adv}.",
      room      = "{actor} smiles{adv}.",
      to_self   = "You smile{adv} at {target}.",
      to_target = "{actor} smiles{adv} at you.",
      to_room   = "{actor} smiles{adv} at {target}.",
      at_self   = "{actor} smiles{adv} to {refl}.",
    }

| Field | Meaning |
|-------|---------|
| `id` | `^[a-z][a-z0-9_]{0,15}$`. The word after `emote` |
| `tags` | one or more group tags (part 4). None means `other` |
| `self`, `room` | with **no target**: the actor's line, the room's line |
| `to_self`, `to_target`, `to_room` | with a target: the actor's, the target's, and everyone else's |
| `at_self` | the room's line when the target is the actor. The actor reads `self` |
| `required` | `true`: a target is needed |
| `adverb` | `true` (any), or `{ tags = { "mood" }, default = "warmly", required = true }`. Absent: none |
| `sense` | `sight` (default), `sound`, or `either` (part 7) |
| `join`, `can_use(who, target)` | optional limits, as for a channel (ADR 0053) |

**What the file takes follows from the fields it has.** There is no `target`
flag.

| The file has | Target | Typed |
|--------------|--------|-------|
| `self` and `room` only | none | a target is refused |
| the three `to_` lines too | optional | both work |
| the three `to_` lines and `required = true` | required | no target is refused |

An emote with only the `to_` lines must set `required = true`, or lint reports
it. An emote with `adverb` but no `{adv}` in its lines is an error, and so is
the reverse.

**Tokens in a line.** A token is `{name}`. A literal brace is `{{`.

| Token | Gives |
|-------|-------|
| `{actor}` | the actor's name, or "Someone" (the actor rule) |
| `{target}` | the target's name, or "someone" |
| `{adv}` | a space and the adverb, or nothing |
| `{subj}`, `{obj}`, `{poss}`, `{possp}`, `{refl}` | the **actor's** pronouns (ADR 0057) |
| `{t.subj}`, `{t.obj}`, `{t.poss}`, `{t.possp}`, `{t.refl}` | the **target's** pronouns |

- The actor's own line is in the second person, so `self` and `to_self` may not
  use the actor tokens, and `to_target` may not use a target token. Lint
  reports it. `{actor}` is allowed only in `room`, `to_target`, `to_room` and
  `at_self`.
- Each pronoun is chosen for the listener with `Pron` (ADR 0057). A listener
  that cannot see the actor reads `they`. The name and the pronoun of one line
  always agree.
- Every line is one sentence of at most 120 characters, ends with a full stop,
  and has no newline, no brace outside a token and no `{visual}` block. Lint
  reports it.
- A line that is not marked with a token is author data. It is not escaped.
  A name, an adverb and the pronouns are escaped once in `apply` (ADR 0053).

### 4. Groups and adverbs

- **Groups are tags.** An emote may have several. It is listed in each group.
  `game/config/emote.lua` gives the groups an order and a name:

      groups = {
        { id = "friendly", name = "Friendly" },
        { id = "happy",    name = "Happy" },
        { id = "angry",    name = "Angry" },
      }

  A tag that is not in `groups`, and an emote with no tag, are in **other**,
  the last group. Lint reports an unknown tag as a note. A group with no
  emote the player may use is not said.
- `emote` says the groups in one sentence, in that order: "Emote groups:
  Friendly 12, Happy 9, Angry 7, Other 3. Type emote list and a group." A page
  is 20 ids in alphabetical order, so a long group is read in parts.
- **An adverb** is a file, `adverbs/<id>.lua`:

      return adverb { id = "warmly", tags = { "mood" } }

  The id is the word, `^[a-z]{2,16}$`. Adverbs group and list like emotes
  (`emote adverbs`, `emote adverbs mood`), with the groups in
  `game/config/emote.lua` (`adverb_groups`). Lode ships about 40 in four
  groups: `manner`, `mood`, `pace` and `volume`.
- An emote with `adverb = { tags = { "mood" } }` accepts only adverbs with one
  of those tags. `default` must be one of them. With `required = true` and no
  default, a missing adverb is refused: "How do you want to frown? Type:
  emote frown <adverb>."
- A hook at `modify` may set `ev.data.adverb` (a drunk emotes "sloppily"). The
  seal checks that it is a known adverb, and drops it if not.

### 5. Freeform emotes

`emote free <text>` and `:<text>`. The line is the actor's name, a space, and
the text: `:waves to the crowd.` is "Ann waves to the crowd." If the text
begins with `'` or `,` there is no space: `:'s eyes widen.` is "Ann's eyes
widen."

- **The name is always first.** A player cannot begin a line with another
  name, so a line never looks as though someone else did something. The words
  after it are the player's.
- The text is cleaned as for `say` (`plain`, ADR 0053): control characters and
  newlines go, ends are trimmed, runs of spaces become one, `Emoji.expand`
  runs, and the length limit is `comm.max_len`. It is escaped once, in
  `apply`. It never goes through the respelling of a voice.
- The actor reads the same line as everyone else, with their own name. A
  freeform line has no target and no pronoun tokens, so it has no second
  person form.
- The sense is `emote.free_sense` (default `sight`), so a blind listener does
  not get it, as for a canned emote.
- **Who may write one is the owner's choice.** `game/config/emote.lua`:

      free = { join = "player" }

  - `join` is the lowest role that may (`player` by default, as for a channel).
    `join = false` turns freeform off, and `emote free` then gets the
    unknown-input reply.
  - `Living:can_free_emote()` is a policy with a dull default of `true`. A game
    overrides it for a playtime, a tag, an age or a flag that a moderator sets.
    A refusal is one sentence the method returns, or `texts.no_free`: "Free
    emotes are not open to you." Canned emotes still work.
  - The check runs before any event. `emote list` and `emote info` are never
    refused.
  - Lode ships no mute and no per-character ban, because that is a policy and
    it needs the moderation policy the roadmap asks for first. The seam is
    `can_free_emote`.
- **An NPC's idle line and a routine's `emote`** (`doc/lib/npc.md` N10, N11)
  are builder text, not player text. They call `Comm.emote_free(npc, text)`,
  which skips `can_free_emote` and keeps the speech floor. A routine may also
  run a canned emote: `emote bow bo`.

### 6. Who may use one, and ignoring

- A canned emote's `join` and `can_use(who, target)` work as a channel's
  `join` and `can_join`. An emote that a player may not use does not exist
  for them (part 1).
- **The seal of ADR 0053 applies unchanged.** A listener who ignores the actor
  gets no line of any kind, and the actor is never told. A target who ignores
  the actor gets no `to_target` line, the room's `to_room` line goes on, and
  the actor reads the same `to_self` line as always.
- `Comm.ignores(who, name)` is the one reader of the ignore list.
- A speech-rate limit applies: `comm.rate.emote` (default 20 a minute) and
  `comm.rate.emote_free` (default 12). The refusal is "You are talking too
  fast.", with no wait time (ADR 0053).
- `Living:on_emote(data)` is called on a **target** after delivery, default
  nothing. `data` has `emote`, `adverb` and `actor`. It is the seam for an
  NPC that answers a bow. It is a hook on a living, not a command, so it does
  not change the speech floor.

### 7. Sense, hiding and noise

- `sight`: a listener that cannot see the actor (`Vis.sees`, ADR 0050) gets
  nothing, and is not told. A blind listener gets nothing.
- `sound`: a listener that cannot hear (`Senses.hears`, ADR 0052) gets
  nothing. One that hears but cannot see the actor gets the "Someone" form.
- `either`: delivered if the listener has either sense. A listener that only
  hears, or only sees a living they cannot name, gets the "Someone" form.
  A listener with neither gets nothing. Nothing says what was left out.
- **Hiding.** `comm.breaks_hide.emote` (default `true`) ends a hide before the
  names are chosen, as for `say`. A game that lets a hidden character emote
  turns it off, or removes the default hook.
- **Noise.** `comm.noise.emote` (default 0) is the `Stealth.noise` amount.
- With no `Vis` or `Senses` built, a room sees and hears all, and a law runs
  with each absent.

### 8. The pipeline

The event is `comm_send` with `mode = "emote"`. `ev.data` gains `emote` (the
id, or `nil` for freeform), `adverb`, `target` and `free`. The stages are those
of ADR 0053, part 8:

| Stage | Lode does | A hook may |
|-------|-----------|------------|
| `base` | finds the room, the audience, the target, the sense; `breaks_hide` | set a fact |
| `modify` | nothing | set the adverb, set `lines`, add a listener |
| `cap` | nothing | tighten |
| `seal` | ADR 0053's seal, plus: the adverb is known, the target is present and seen, a line holds no control character and no stray brace | cancel only |
| `apply` | ends a hide if set; for each listener chooses the line (actor, target, room), the name or "Someone" and the pronouns; escapes; delivers; writes history | nothing |
| `after` | noise, `on_emote`, the metric | react |

- `Comm.emote(actor, id, args)` and `Comm.emote_free(actor, text)` return
  `ok, reason`, and the reason is the sentence to show, as for every `Comm`
  call.
- A line is kept in `/history` as "Emote, Ann: Ann smiles warmly." so a
  replayed line is not mistaken for a new one.
- **Metric:** one new name, `emote{event}`, with values `canned`, `free`,
  `refused` and `ignored`. No id, adverb or speaker is a label. The `command`
  metric counts `emote` already. `comm_send` counts in `events{family}` under
  the noun `comm`. This adds one name to the budget of ADR 0027.

### 9. The demo set

Lode ships about 30 emotes in `lode/emotes/`, and about 40 adverbs in
`lode/adverbs/`. They use no genre word and no pronoun that is not a token.
They are a demo: a game is expected to replace them. The groups:

| Group | Examples |
|-------|----------|
| `friendly` | wave, bow, nod, greet, hug, thank, welcome |
| `happy` | smile, grin, laugh, cheer, giggle, dance |
| `sad` | frown, sigh, cry, sulk |
| `angry` | glare, scowl, growl, fume |
| `thinking` | ponder, shrug, blink, scratch |
| `tired` | yawn, stretch, slump |

A game removes one with `false` in a file of the same id, changes one by
writing the same id, and adds one by adding a file. The fixture kit ships a
few with no fantasy word, so a law can prove the lib has none.

### 10. Lint

`Lint.register("emote", fn)` reports:

- an id that fails its pattern, repeats one, or is a reserved word;
- a file whose fields break part 3: no `self` or `room`, a `to_` line missing
  from a set, `required` with no `to_` lines, a token in a line where it is
  not allowed, an unknown token, a line over 120 characters or with a brace
  outside a token;
- `adverb` with no `{adv}`, or `{adv}` with no `adverb`; a `default` that is
  not an adverb or not allowed by the tags;
- a tag not in `groups` (a note), a `sense` that is not one of the three, a
  `join` with an unknown role;
- an adverb id that fails its pattern, or a tag not in `adverb_groups`;
- `emote.free.join` with an unknown role, and a `texts.verbs` word that equals
  a shipped command.

## Builder and player documentation

- **In-game help:** `lib/lode/help/player/emotes.md` (groups, `emote info`,
  adverbs, targets, freeform and `:`), and builder topics
  `lib/lode/help/builder/emotes.md` (a file, the tokens, groups, restricting
  freeform) and `.../adverbs.md`, each indexed in `help/builder/index.md`. The
  builder topics end with "See `doc/lib/emote.md`".
- **Repo doc:** `doc/lib/emote.md`, the contract. Indexed in
  `doc/documentation_index.md` and `doc/README.md`. Lines are at most 80
  characters, and each example is loaded by a test.

## Dependencies and build order

After 0053 (the daemon and the seal) and 0057 (pronouns). Soft: 0050 and 0052
for the senses and the actor rule, 0051 for hiding and noise, 0038 for the
NPC routines and the speech floor, 0054 for the suggestion. Each is used only
when built, and a law runs with each absent. Steps, each shippable alone:

1. The contract and docs.
2. Canned emotes with no target and no adverb, listing by group, `emote info`.
3. Targets, `to_` lines, `at_self`, and the ignore rules.
4. Adverbs.
5. Freeform and its restriction.
6. The demo set, the NPC routine and `on_emote`.

## Consequences

- **No driver change and no efun.** The work is the `emote` mode of `Comm`,
  the command, the `emote { }` and `adverb { }` constructors, the demo files,
  the lint, help and a contract.
- **Contracts change first** (`AGENTS.md`): `doc/lib/emote.md`. Amended: ADR
  0053 (a fifth mode, and its "Not decided here" line on emotes), ADR 0052
  (an emote is `sight` by default, with `sound` and `either`), ADR 0054 (the
  suggestion `emote <id>`), `doc/lib/npc.md` (N11: an idle emote calls
  `Comm.emote_free`), `doc/contracts/gmcp.md` (`Comm.Emote.Info`). ADR 0027
  gets the words **emote** (a line about an action, canned or freeform) and
  **adverb** (a word from a closed list), the metric name `emote{event}`, and
  a row in the build order. There is no separate word for a "social": a canned
  emote with a target form is one.
- **The command list stays short.** One verb and one help topic, whatever the
  number of emotes.
- Needs a lexlegis law with a model of livings, groups, emotes, adverbs,
  ignores, senses and hiding:
  - an emote reaches exactly the listeners who have its sense, and the actor
    reads their own line;
  - a target who ignores the actor, or a listener who does, never gets a line,
    whatever a hook adds;
  - what `emote info` says matches the fields: an emote with no `to_` lines
    never takes a target, and one with `required` never runs without one;
  - a refused emote sends no event and nothing to the room;
  - an adverb that is not allowed by the file's tags is refused, and a hook
    cannot add an unknown one;
  - a listener who cannot see the actor reads "Someone" and the `they` set,
    never the actor's name or true pronouns;
  - a freeform line begins with the actor's own name, is escaped exactly once,
    and is refused for a player who fails `join` or `can_free_emote`, while an
    NPC's idle line is not;
  - a group page has at most 20 ids, in alphabetical order, and every emote a
    player may use is in exactly its tagged groups;
  - an emote a player may not use is not listed, not suggested, and answers
    with the unknown-input reply;
  - `at_self` is used when the target is the actor, and a `required` emote
    with no `at_self` refuses a self target;
  - every line has a full stop, at most 120 characters and no stray brace.
  It runs with no kit, the fantasy kit and the cyber fixture kit, and with each
  soft dependency absent. It is checked with mutation tests through
  `scripts/capped` (`AGENTS.md`).
- **Accessibility:** groups of at most 20, a steady order, one sentence per
  line, `emote info` to learn what an emote takes before using it, a refusal
  that names the fix, freeform that always begins with the actor's name, no
  colour or timer text, and GMCP never replaces the text.

## Not decided here

- **Emotes that move or change the world** (sit, kneel, lie down) and keep a
  state. This ADR's emotes are one-shot lines. A pose that lasts, shown in the
  room listing, needs its own rule.
- **Poses** set with a command and shown beside a name.
- **Directed freeform** aimed at a named target, and a freeform line that
  names another character with a pronoun token.
- **A per-player opt-out** of targeted emotes beyond the ignore list.
- **A per-character ban** from freeform, and a moderator's view of it. They
  need the moderation policy of the roadmap. The seam is `can_free_emote`.
- **Language and distance:** an emote seen across rooms, and an emote that
  reads in another language.
- **Bare-word emotes** (`smile` as a command). Off on purpose. A game that
  wants them may name a handler in ADR 0054's fallback.
