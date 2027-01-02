# ADR 0045: Skills

Status: proposed. Nothing is built. Owner: Andy.

A skill is one file that says what it needs, whom it targets, how long it
takes and what it does. A daemon runs it through fixed phases. This ADR is the
"spells and skills as objects" decision that ADR 0016 left open. It also
answers "who owns skills" in ADR 0027.

Words such as spell, Fireball and mana are example words only. Lode names
none of them (ADR 0027, vocabulary).

## Context

- ADR 0016 is the timed action under a skill. Its completion is a call to an
  object and a method, `obj:method(actor, target, data)`. A skill is a shared
  program and holds no per-cast state.
- Before this ADR no ADR defined skills. Systems call `who:skill_level(id)`
  if the game defines it (ADR 0027). ADR 0038 named `use_skill(id, target)`,
  `can_use_skill` and `intents` for NPC packs. This ADR now owns
  `use_skill` and `can_use_skill`, and ADR 0038 keeps `intents`.
- ADR 0020 gives one way to hook a rule. ADR 0044 is the one door for damage.
  ADR 0028 holds timed statuses. A skill should use all three, not add a
  fourth way to hook in.
- ADR 0007: a builder file is one call that names what kind of thing it is.
- `doc/lib/conventions.md`: `std` owns relationships and events. The game owns
  quantities and rules. A skill level, a mana cost and a damage number are
  quantities.
- `std` is genre-neutral. Kinds, tags and target words are opaque strings.

What an author needs:

- Most skills are a name, a target, a time, a cost and a few effects. That
  must be data, with no code.
- A skill with a twist must be one function, not a new class.
- A new kind of effect (teleport, summon, steal) must be written once and
  then used from data by any skill.
- A rule that touches many skills ("silence stops spells", "rain halves fire")
  must not need an edit to each skill.
- Every refusal and every line must be short and spoken-first.

Alternatives we weighed:

- **A class for each skill.** Flexible, but every simple skill becomes code,
  and ADR 0007 says builder code stays declarative.
- **An effect language in strings** (`"2d6+level fire"`). It needs a parser we
  would have to keep and secure. A number or a function does the same job.
- **Spells and skills as two systems.** They share the same phases and the
  same timed action. Two systems would drift apart.

## Decision

### One noun, and where it lives

- **A skill is one noun.** A spell is a skill with the tag `spell`. Tags are
  opaque. Lode reads `tags` only to match an NPC pack's `intents` (ADR 0038).
- **`lode/std/skill.lua`** is the base class. It holds the default phases and
  the relationship (a skill has tags, a target mode, effects). The builder
  call `skill { ... }` makes a skill from it. A function in the table replaces
  the phase of the same name.
- **`lode/daemons/skills.lua`** owns the registry and the one entry point,
  `Skills.use(caster, id, args)`. Nothing is saved in it. The registry is
  rebuilt from files at boot.
- **Files.** A skill is `lode/kits/<genre>/skills/<id>.lua` or
  `game/skills/<id>.lua`. The file name is the id. A game overrides one field
  or removes a skill in `game/config/skills.lua`, merged by id like other
  overrides (`false` removes). A game file cannot replace a file in `lode/`
  (`doc/lib/layout.md`).
- **Lode ships no skill.** The fantasy kit ships a few examples and the `cast`
  verb. A game may use none of them.

### The fields

```lua
skill {
  id      = "fireball",
  name    = "Fireball",
  tags    = { "spell", "damage", "evocation", "fire" },  -- author's words
  game    = { school = "evocation" },  -- optional opaque data, Lode never reads
  verb    = "cast",                  -- optional: a command of its own
  syntax  = "[at <target>]",         -- optional: the target mode gives one
  target  = "enemy",                 -- a target mode, see below
  when    = "fight",                 -- fight | world | any (default any)
  ticks   = 3,                       -- rounds in a fight, heartbeats outside
  cost    = { mana = 12 },           -- opaque meter names and amounts
  power   = 8,                       -- optional: loot points and NPC ties
  needs_slot = { "arm" },            -- optional: slot kinds (ADR 0041)
  effects = {
    { "damage", type = "fire",
      amount = function(ctx) return 6 + ctx.level end },
    { "status", id = "burning" },
  },
  text    = { start = "You begin Fireball." },  -- optional, plain text
}
```

**Casting time.** `ticks` is the number of rounds a cast takes in a fight and
the number of heartbeats outside one (ADR 0016: a tick is a round inside a
fight and a heartbeat outside it). `ticks = 3` started in round 4 means the
caster is busy in rounds 5 to 7 and the effect lands in round 7, at the
caster's turn, so it is summed before the settle (ADR 0040, "The round").
A slow pace changes how long a round lasts, never how many rounds a cast
needs. A `modify` hook on `skill_start` may change `ticks` (haste, a slowing
curse), and `ticks` may be a `function(ctx)`.

**When it may be used.** `when` says where a skill works: `fight` (only in a
fight), `world` (only outside one) or `any`, the default. Lode enforces it,
so it is a field and not a tag. In phase 3 the default `can_use` refuses a
wrong use in one sentence ("Not while fighting." or "Only in a fight."), and
`can_use_skill` gives an NPC pack the same answer. A `world` skill that is
cast when a fight starts is interrupted with the reason `fight`: phase 4
starts the timed action with `when = "world"` in its spec, and ADR 0016
raises `fight` only for such an action (it keeps other timed actions
across the switch).
A game may still hook `skill_start` to allow a case. Lode reads the fight
registry of ADR 0016 to know which side it is on, and reads nothing else.
`combat` is then not a tag, so an author does not have to add it.

**Tags.** `tags` is a free list of strings the mud author picks: a school of
magic, an element, a class or anything else. Lode gives none of them a
meaning. They are used in three ways: an NPC pack's `intents` matches them
(ADR 0038), a hook tests them (`ctx.skill:has_tag("evocation")`, so "a
silence stops `spell`" or "the Circle of Ice boosts `cold`" is one rule), and
`use` and `help` may list skills by tag. `game` is one opaque table for data
that is not a label, such as a number or a table. `std` saves and reads
neither (`doc/lib/conventions.md`). A tag is a word, so it has no value. Use
`game` when you need one.

**One owner.** A skill's `tags` and `power` live only in its file. An NPC
pack (ADR 0038) lists which skills an NPC has and how it prefers them, and
holds no tags, power or cooldown of its own. `power` is a whole number,
default 0, that Lode reads for two things only: loot points (ADR 0039) and
the tie between two matching pack skills (ADR 0038). `needs_slot` lists
slot kinds the skill needs (ADR 0041). The default `can_use` refuses when
one of them is gone or disabled. Without limbs it is never checked.

`id`, `name` and `target` are required. Everything else has a default.
`check-game` reports an unknown field, so a typo does not pass silently.

### The phases

`Skills.use` runs five phases in order. A phase that refuses returns
`false, "one short sentence"`. Nothing of the caster's is spent before
phase 4, so a refusal costs nothing.

| # | Phase | Job | Default |
|---|---|---|---|
| 1 | `parse(ctx)` | Turn the typed words into `ctx.args`. | Read `syntax`. On failure say "Use: cast Fireball [at <target>]." |
| 2 | `targets(ctx)` | Find the targets and put them in `ctx.targets`. | Ask the target mode. |
| 3 | `can_use(ctx)` | Does the caster know it, and may it be used now? | Check `when` and `needs_slot`, ask `who:knows_skill(id)`, emit `skill_start`, then ask `who:can_pay(cost)` with the cost as the event left it (`ev.data.cost`, after its seal). |
| 4 | `start(ctx)` | Pay the cost, then start a timed action (ADR 0016). | Call `who:pay_cost(cost)`. If it fails, the use is refused with its sentence, no action starts and `refused` is counted. With `ticks = 0`, run phase 5 at once. |
| 5 | `effect(ctx)` | Do the work when the ticks run out. | Re-check the caster and targets, run `effects`, then send the notice `skill_finish`. |

Rules:

- **An item may run a skill.** `Skills.use_spec(caster, spec, args)` runs the
  same phases for an inline spec that is not in the registry (ADR 0049's
  consumables). A spec with `source` (the item) skips `knows_skill` and
  `can_pay` in phase 3, and `ctx.source` is set so a rule can tell an item use
  from a learned skill. The event and the notice are the same.
- **Repair is a skill use** (ADR 0022): a `repair_<category>` skill run
  through `Skills.use`, so its outside rules are `skill_start` hooks.
- **An NPC skips phase 1.** `use_skill(id, target)` is the NPC entry. This
  ADR defines it on the living, with this default, and a game may override
  it: it calls `Skills.use(who, id, { target = target })` with `ctx.args`
  already set. `can_use_skill(id, target)` runs phases 2 and 3 as a probe
  and stops. In the probe `skill_start` runs as `Events.preview` (ADR
  0020), so no `apply` or `after` hook runs, and `can_pay` reads the
  previewed cost. It pays nothing and changes nothing. A player's `/choose`
  of a skill (ADR 0040) uses the same probe after phase 1.
- **The completion is a call, not a closure** (ADR 0016). Phase 4 starts the
  timed action with the daemon as the object, `finish` as the method and
  `ctx` as `data`. The `ctx` table lives only for that use. It is not saved,
  and a logout drops it with the action.
- **Phase 5 re-checks its inputs.** A target may have died or left during the
  wait. A target that is gone is dropped. If none is left, the skill is
  cancelled with one sentence. Nothing more is spent, and the cost that was
  paid stays paid (see "Cost" below).
- **An interrupt** (ADR 0016) first calls the action's own
  `obj:on_interrupt(data, reason)`. The object is the skills daemon and
  `data` is `ctx`, so the daemon forwards it as the skill's
  `on_interrupt(ctx, reason)`. The default says one sentence and does
  nothing else. The living's `on_interrupt` (a `notify` hook of ADR 0016,
  through `hooks.lua`) runs after it.
- **In a fight** a skill use is the fighter's one action for the round, as
  ADR 0016 says. Ticks are counted by ADR 0016's rules.

### `ctx`

`ctx` is a plain table made for one use:

- Fields: `caster`, `skill`, `args`, `targets`, `level` (from
  `caster:skill_level(id)`, or 0 if the game does not define it), `ticks`,
  `cost`.
- Helpers for effect code. Each one goes through the pipeline, so shields,
  resistances and thorns still work:
  - `ctx:damage(target, amount, type)` and `ctx:heal(target, amount)` go
    through the one door of ADR 0044. As in ADRs 0040 and 0044, the
    attacker (or healer) is the caster, who did it, and the source is the
    skill id, the cause.
  - `ctx:status(target, id)` applies a status (ADR 0028).
  - `ctx:say(text)` sends one short sentence to the caster and, for a fight,
    goes through the round report (`doc/lib/report.md`).
  - `ctx:each_target(fn)` calls `fn` for each live target.
- Effect code must not write a meter or a saved field by hand. A test can
  find this by reading the calls a skill makes.

### Targets

A **target mode** is a file, `lode/skills/targets/<mode>.lua`. It has one
function, `resolve(ctx)`, that returns a list of targets, or `nil, "reason"`.
Lode ships a small set: `self`, `none`, `enemy`, `ally`, `room_enemies`,
`room_allies`, `party` and `item`. `room_enemies` and `room_allies` take
the room's fighters by side, so they need no battle map (ADR 0040). A
target by range or area by position waits for the map. A game adds a mode in
`game/skills/targets/<mode>.lua` and any skill may then name it.

`enemy` takes the target the player named, else the fighter's current target
in a fight, else refuses: "Cast Fireball at whom?". Every mode says who could
not be chosen in one sentence. Two words mean the same thing in every mode:
"not here" and "not found".

### Syntax

`syntax` is a short pattern. Words in `<angle>` are slots, typed by the
slot's name (`<target>`, `<item>`, `<word>`, `<number>`, `<text>`). Words in
`[ ]` are optional. Other words must match. A pattern is not a parser for a
language. It is enough for `cast fireball at orc` and nothing more. A skill
that needs more overrides `parse`.

Player text is untrusted. It is escaped before it is echoed in a refusal, and
it is never used to look up anything except the registry and the room.

### Effects

An effect is a step `{ verb, field = value, ... }`. Steps run in order, once
for each target. A step with `per = "once"` runs once for the whole use.

- **A verb is a file**, `lode/skills/effects/<verb>.lua`, with
  `run(ctx, target, step)` and an optional `check(step)` that
  `check-game` calls to report a bad field.
- **Lode ships five:** `damage`, `heal`, `status`, `dispel` and `say`. They
  are thin. Each one calls a `ctx` helper. **Amendment (ADR 0052):** a
  sixth, `cure`, removes a blinding or a deafening by the grant it gives.
- **A game adds a verb** in `game/skills/effects/<verb>.lua`, for example
  `teleport` or `summon`. Any skill may then use it from data.
- **A number or a function.** A field that is a quantity (`amount`,
  `duration`) is a number or `function(ctx)`. Lode adds no string formula.

### One kind and one notice: one rule for many skills

Skills use one kind, `skill_start`, on the closed list of ADR 0027. It
meets two of the reasons of ADR 0020, "What earns a kind": a rule from
outside the skill (silence, a status, an area) changes the result, and the
probe needs a preview.

| Name | What it is | When | What it allows |
|---|---|---|---|
| `skill_start` | a kind | Phase 3, before anything is paid | A `modify` hook may cancel with a reason, or change `ticks`, `cost` or `targets`. |
| `skill_finish` | a notice (`Events.notify`) | End of phase 5, after the effects | Observers only, for example a stat counter (ADR 0015). |

`data` holds the skill id, its tags, the caster, the targets, the ticks and
the cost. A rule such as "silence stops every skill tagged `spell`" is one
hook on `skill_start`. It needs no edit to any skill. A rule that must stop
a skill already under way (silence put on mid-cast) interrupts its timed
action (ADR 0016), and the re-check of phase 5 refuses a caster or target
that is gone. A skill that needs more at the end says so in its own
`effect` function.

### Who knows a skill

`std` holds no quantity, so the daemon asks three hooks on the caster:

- `knows_skill(id)`. The default is true for an NPC whose pack lists the id,
  and false for anyone else. The fantasy kit ships the player's saved list
  through `chardoc` (ADR 0027). Training and learning are the game's.
- `skill_level(id)`. The seam of ADR 0027. A missing method is level 0 and
  does not block use.
- `can_pay(cost)` and `pay_cost(cost)`. The keys of `cost` are opaque meter
  names. The default refuses any non-empty cost. The fantasy kit maps them to
  `Vitals` (ADR 0040).

### Commands

- **`use <skill> [args]`** ships in Lode. It finds the skill by id or name
  among those the caster knows, then calls `Skills.use`.
- **`cast`** ships in the fantasy kit. A skill may declare its own `verb`,
  for example `backstab`. The daemon registers it as a command through the
  command ancestor (`doc/lib/commands.md`). Two skills may share a verb, and
  then the first word after it picks the skill.
- The command says nothing by itself. Every spoken line comes from a phase.

### Cost

Lode never works out a cost. `cost` is an opaque table, or a `function(ctx)`
that returns one, so a cost can scale with level or gear. Lode never reads its
keys or amounts. Only the game's `can_pay` and `pay_cost` (see "Who knows a
skill") give them meaning, because only the game knows what its meters are.

The cost is paid in phase 4, when the action starts. An interrupt or a
cancel in phase 5 does not refund it by default. A game that wants a refund
does it in `on_interrupt`. This is a decision, not a law of nature: casters
who lose the cost on a stun are a rule most games already want to tune.

### Speech

- One short sentence to an event. The start line is spoken only when
  `ticks > 0`. The default is "You begin Fireball." to the caster, and
  "Aria begins Fireball." to the others. Ticks are silent (ADR 0016).
- The done line is silent by default. The effect verbs speak, through the
  round report, so a hit reads like any other hit.
- `text` may replace a line. `check-game` reports a line over the word budget
  of `lode/util/report.lua`.
- A skill's one-line `help` feeds the `help` command (`doc/lib/texts.md`).

### Metrics

One name: `skill_use{event}`. The `event` values are `start`, `done`,
`refused`, `interrupted` and `cancelled`. No skill id, tag or verb is a label
(ADR 0027). `skill_start` counts in `events{family}` under the noun
`skill` (ADR 0020). The `skill_finish` notice counts as `notice`.

### Lint

`just check-game` (`doc/lib/lint.md`) reports: a missing `id`, `name` or
`target`; a `when` that is not `fight`, `world` or `any`; an unknown field,
target mode or effect verb; a `syntax` that names a slot no mode can fill; a
`cost` key the game's `can_pay` does not know, when it can tell; a tag that is
not a lowercase word; a line over the word budget; and a pack skill id
(ADR 0038) that names no skill.

## Consequences

- The simple skill is data. The skill with a twist is one function. A new kind
  of effect or target is one file, written once.
- ADR 0038 gets what it needed. This ADR owns `use_skill`, `can_use_skill`,
  a skill's tags and power, and cooldowns if Lode ever ships them. ADR 0038
  owns `intents` and the pack's list of skill ids and choice preferences,
  and `check-game` can check the ids.
- ADR 0016 gives this ADR what it needs: a per-action
  `obj:on_interrupt(data, reason)`, `when = "world"` on the start spec with
  the reason `fight`, and a timed action that spends nothing, so the caller
  pays first (phase 4). Otherwise a skill uses its timed action as any
  other system does.
- Every effect goes through the pipeline. A game that wraps damage (ADR 0044)
  wraps skill damage with no extra work.
- The cost of a use is a few table reads and one timed action. No driver
  change and no new efun. Nothing moves to Go.
- When this is built, it needs:
  - a contract, `doc/lib/skills.md`, and a builder help topic
    (`lib/lode/help/builder/skills.md`, listed in the builder index);
  - a lexlegis law: a refused use spends nothing; a use that starts always
    ends in exactly one of done, interrupted or cancelled; the cost is paid
    once; a target lost during the wait is dropped; a world with no kit has no
    skill and no error;
  - tests with `Report.check` for every shipped line, and a reader-mode test
    of each refusal;
  - mutation tests through `scripts/capped`.
- Build it after 0016, 0020, 0028 and 0040, and with 0044 (it uses the one
  door for damage).
- ADR 0027's "who owns skills" entry and ADR 0038's last open question now
  point here. ADR 0016's last bullet does too.

## Not decided here

- **Cooldowns and charges.** A hook in `can_use` can do it. Whether Lode
  ships a saved cooldown is open. Do not build it until a game needs one.
  If it ships, it is a field of the skill file, here, not of a pack. A
  pack's `retry` (ADR 0038) is not a cooldown: it is how often one NPC
  tries a skill, and it never stops the skill for anyone else.
- **Learning, training and levels.** The game's. The kit ships a saved list
  of known ids and no progression.
- **Queued skills**, so a second use waits instead of interrupting (open in
  ADR 0016).
- **Passive skills** (always on, with no use). Gear grants (ADR 0028) do this
  today. A skill that grants a status while known may follow.
- **Skills that work in both places differently.** One skill with `any`
  and a `can_use` that reads the fight is enough. Two ids may be clearer.
- **Targeting a place or an exit.** A target mode can do it. None ships.
- **A dice helper** for `amount`. A kit helper may add one, as a function.
- **Field-level override merge.** `game/config/skills.lua` is meant to change
  one field of a shipped skill. Check that `Config.merge_by_id` merges a
  nested table by field before the build, and change the rule here if not.
- **Skill help in a game with many skills.** One line each is a guess. Test it
  with screen-reader players.
