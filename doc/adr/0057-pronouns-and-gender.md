# ADR 0057: Pronouns and gender

Status: proposed. Nothing is built. Owner: Andy.

Text that talks about a living ("Bo waves his hat") needs a pronoun. Emotes
(ADR 0058) need it first. Combat text, NPC lines and quests will need it too.
This ADR adds one small piece to `std`: a **pronoun set** for each living, a
helper that reads it, and the rule that picks it.

- An NPC, a monster or a species has a **gender**. A config map turns the
  gender into a pronoun set. The builder writes one word.
- A player **chooses** their own pronouns. Lode never guesses them from
  anything.

Words such as he, she, they and it are the shipped set ids. A game may add
its own, or remove any.

## Context

Facts we checked:

- Nothing in `lib/` or `doc/` names a pronoun or a gender today.
- ADR 0012: a species has opaque fields that `std` stores and never reads,
  composed from a base. ADR 0053 adds `voice` in the same way.
- `doc/lib/conventions.md`: `std` owns relationships and identity. It does not
  own quantities or rules of play. **A pronoun is identity**, so it may live
  in `std`. `std` stores the id and never reads what it means.
- `doc/lib/prefs.md`: a setting a player can change is a preference. Prefs
  are saved for each character in one document, and `/prompt` is a short way
  into `/pref`.
- ADR 0050: a listener that cannot see a living gets "Someone", never a name.
  A pronoun must follow the same rule, or "Someone stretches their arms" in
  the dark gives the actor's gender away.
- ADR 0027: data files merge by id, and `false` removes one. Genre words stay
  out of `std`.

What an author needs:

- Write `gender = "female"` on a monster, or nothing at all, and get the right
  words in every system that talks about it.
- Add a set (or a gender) with one file or one config line. No edit to Lode.
- Call one helper from any text, and never write "his or her".

What a player needs:

- To say which words are used for their character, at any time, in one
  command, and to be sure Lode never changes them.
- The same words in every line that mentions them.

What a screen-reader player needs:

- Pronouns are spoken. A label such as "she/her" is read as "she slash her",
  so a label has a spoken twin (`{reader}`, ADR 0004).
- A line never changes its pronoun between two hearings. The pick is stable.

Alternatives we weighed:

- **A gender field on every player, and pronouns from it.** It forces a
  choice of a category on a person and guesses wrong. A player sets the
  pronouns, and a game that wants a gender on players may still set one.
- **Pronouns only, no gender, and every NPC names its set.** It is simple, but
  "a female goblin" then needs `pronouns = "she"` in every file, and a species
  cannot say "all of these are `it`". A gender is a short word a builder
  already thinks in.
- **Write `{his}` and `{her}` in the text and let each author branch.** Every
  author would write the same `if`. A helper is one place to test.
- **Free-text pronouns for players.** They need validation and a saved table.
  Not decided here (below).

## Decision

One helper, `lode/std/pronoun.lua` (`Pron`). Pronoun sets are files in
`lode/pronouns/`. Genders are a config map. No driver change, no efun, no new
event kind. A player's choice is an ordinary preference.

### 1. Pronoun sets

A set is a file, `pronouns/<id>.lua`, in the style of ADR 0007:

    -- lode/pronouns/she.lua
    return pronoun {
      id = "she", name = "she/her",
      subject = "she", object = "her",
      possessive = "her", possessive_pronoun = "hers",
      reflexive = "herself",
    }

| Field | Use | Example |
|-------|-----|---------|
| `id` | `^[a-z][a-z0-9_]{0,15}$`. The key everywhere | `she` |
| `name` | what a player reads in a list | `she/her` |
| `subject` | "*she* waves" | she |
| `object` | "wave at *her*" | her |
| `possessive` | "*her* hat" | her |
| `possessive_pronoun` | "the hat is *hers*" | hers |
| `reflexive` | "pokes *herself*" | herself |
| `plural` | verbs agree in the plural (`be`, `have`), default `false` | true for `they` |

- Each word is 1 to 16 lower-case letters. No brace, no space, no control
  character. Lint reports any other value, and a bad file is not loaded.
- **Lode ships four sets:** `he`, `she`, `they` (`plural = true`) and `it`.
  They are ordinary files. A game removes one with `false` or adds its own, by
  merge on id (ADR 0027).
- `Pron.name(who)` gives the label with its twin:
  `{visual}she/her{/visual}{reader}she, her{/reader}`. The spoken form is the
  set's words joined by commas, not by a slash.

### 2. Gender, and how an NPC gets its set

**Gender** is an opaque string on a living (`gender = "female"`). `std` stores
it and never reads it. It is a field of an NPC file and an optional field of a
species (amends ADR 0012 and `doc/lib/species.md`, composed like `tags`: a base
is inherited, a field replaces it). `Living:gender()` returns it, or `nil`.

A config map gives a gender its default set, in `game/config/pronoun.lua` over
`lode/defaults/pronoun.lua`:

    genders = { male = "he", female = "she", neuter = "it" },
    default = "they",
    allowed = { "he", "she", "they", "it" },

- A game adds a gender with one line (`genders.ageless = "they"`). Lode has no
  opinion about the words, and a genre kit may add its own.
- `default` is the set of a living with no choice and no gender. It is `they`.
- A gender that is not in the map gives `default`. `check-game` reports it.

### 3. Which set a living has

`Living:pronouns()` returns a set id. The first rule that applies wins:

1. **The living's own choice:** `self.pronouns`, for an NPC file that names a
   set (`pronouns = "she"`), or the player's preference (part 4).
2. **Its gender**, through the `genders` map.
3. **`default`.**

A game overrides `Living:pronouns()` for a disguise or a polymorph, as it does
`voice()` (ADR 0053). An unknown id from the method is `default`, and
`check-game` reports it.

The pick is a **pure read**. It is never random, and it never changes unless
the choice changes. So the same line is the same on two hearings.

### 4. A player chooses

- The preference `pronouns` (an enum of `allowed`) is in `lode/util/prefs.lua`,
  defined in `Master:create` like `time`. `/pronouns` is a short way into
  `/pref`, as `/prompt` is (`doc/lib/prefs.md`).
  - `/pronouns` says the current set and the allowed ones, in one sentence.
  - `/pronouns <id>` sets it and says the new set. Any time, no cost.
  - `/pronouns reset` goes back to the rule of part 3.
- A player who never chose has the rule of part 3: their gender if a game gave
  one, else `default`. **Lode never asks for, stores or shows a player's
  gender.** A game that wants one sets `gender` in its own creation step.
- `allowed` is the list the owner offers. It is the only list a player may
  pick from. A set not in `allowed` still works for NPCs.
- The value is saved with the other preferences, so it is deleted with the
  character (ADR 0030) and needs no new document.
- While preferences are loading, `Prefs.get` returns the default (`doc/lib/
  prefs.md`), so a player reads as `they` for a moment after login. Lode sends
  no player text in that window.
- A player's choice is **public**: it is read by every line that names them.
  `look <player>` adds one sentence, "Ann uses she/her.", to a viewer that
  sees Ann. It is not shown for an NPC, and not to a viewer that cannot see.

### 5. The helper

    Pron.subject(who, viewer, opts)       Pron.object(who, viewer, opts)
    Pron.possessive(who, viewer, opts)    Pron.possessive_pronoun(who, ...)
    Pron.reflexive(who, viewer, opts)     Pron.be(who, viewer)
    Pron.have(who, viewer)                Pron.name(who)
    Pron.set(who, viewer) -> set table

- Each call returns a word. `opts.cap = true` capitalises the first letter.
- `viewer` is optional. **With a viewer who cannot see `who`** (`Vis.sees`,
  ADR 0050), the helper uses the `they` set, whatever `who` chose. With no
  `Vis` built, every viewer sees. With no `viewer`, the helper is for the
  owner's own text and uses the true set.
- `be` gives "is", or "are" for a plural set. `have` gives "has" or "have".
  Text should avoid a verb after a pronoun, but a set with `plural` makes the
  rare case right.
- Every word is plain text. The caller escapes a name, but never a set word
  (a set file is author data and lint checks it).

### 6. Lint and tests

`Lint.register("pronoun", fn)` reports:

- a set with a missing field, a value that fails the pattern, or a repeated id;
- a gender that maps to an unknown set, `default` or `allowed` naming an
  unknown set, or an empty `allowed`;
- a species, an NPC file or a `Living:pronouns()` result that names an unknown
  set or gender.

A lexlegis law with a model of livings, genders, choices and viewers:

- a choice beats a gender, a gender beats `default`, and nothing returns nil;
- the same living and viewer always give the same word;
- a viewer that cannot see a living never gets that living's true set;
- a player can only choose a set in `allowed`, and `reset` goes back to the
  rule of part 3;
- a deleted character's choice is deleted with the preference document.

It runs with no kit, the fantasy kit and the cyber fixture kit, and with `Vis`
absent. It is checked with mutation tests through `scripts/capped`
(`AGENTS.md`).

## Builder and player documentation

- **In-game help:** `lib/lode/help/player/pronouns.md` (`/pronouns`, what it
  changes, who sees it), and `lib/lode/help/builder/pronouns.md` (a set, a
  gender, `Pron` in your own text), indexed in `help/builder/index.md`. The
  builder topic ends with "See `doc/lib/pronoun.md`".
- **Repo doc:** `doc/lib/pronoun.md`, the contract. Indexed in
  `doc/documentation_index.md` and `doc/README.md`. Lines are at most 80
  characters, and each example is loaded by a test.
- `pronouns` goes in the "Options Lode ships" table of `doc/lib/prefs.md`.

## Dependencies and build order

After 0012 for the species field. Nothing else is needed. `Vis.sees` is used
only when built (ADR 0050), and a law runs with it absent. ADR 0058 (emotes)
is the first user, and any text that mentions a living may call `Pron`.

## Consequences

- **No driver change and no efun.** The work is `lode/std/pronoun.lua`, the
  `pronoun { }` constructor, four set files, the `gender` and `pronouns`
  fields, the preference and its command, the lint, help and a contract.
- **Contracts change first** (`AGENTS.md`): `doc/lib/pronoun.md`. Amended:
  ADR 0012 and `doc/lib/species.md` (`gender`), `doc/lib/npc.md` (`gender` and
  `pronouns` in an NPC file), `doc/lib/prefs.md` (the option). ADR 0027 gets
  the words **pronoun set** (a file of five words and a label) and **gender**
  (an opaque string that a config map turns into a set), and a row in the build
  order. The metric budget is unchanged: this ADR adds no metric name.
- **`std` stays neutral.** The four shipped sets are data, not code, and `std`
  reads no gender. The map is config.
- **Accessibility:** the label has a spoken twin, a pick is stable, a player
  chooses in one command, and an unseen living never leaks a set.

## Not decided here

- **Custom sets chosen by a player** (a set they spell out). It needs the
  validation of part 1 applied to player text, and a saved table. A later
  amendment could add it behind an owner switch.
- **Several sets at once** (for example "she/they"), and which one a line
  uses. A random pick breaks part 3's rule, so it needs a rule of its own.
- **An account-wide choice** shared by every character of an account.
- **Titles and forms of address** (Sir, Lady), and languages with grammatical
  gender on nouns. A game builds those on `gender()` and a hook.
- **A player's gender** as a field Lode asks for. It stays out on purpose.
