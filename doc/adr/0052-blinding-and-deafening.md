# ADR 0052: Blinding and deafening

Status: proposed. Nothing is built. Owner: Andy.

A skill, a spell, a curse, an explosion or an item can blind or deafen any
living, player or NPC. It is a status with a grant, so it lasts, stacks and
is dispelled like any status. Lode reads two grants, `blind` and `deaf`,
and makes them true in three places: what a living sees (ADR 0050), what it
hears in a room, and what an NPC notices (ADR 0051). Lode then **exposes**
both to the author's combat system, so a game can turn them into penalties.
Lode ships no penalty. Every number is the game's.

Words such as flash, thunder, curse and potion are example words only.

## Context

Facts we checked:

- ADR 0028: a status is data. It has `grants`, a duration, `tags`, stacking
  and a dispel rule. `Effects.has(who, id)` and `Effects.value` read grants
  from worn items, natural abilities and statuses. Lode ships no grant
  (opaque ids). ADR 0045's `status` effect verb applies one, so a skill, a
  trap or a consumable (ADR 0049) needs no new code to apply a status.
- ADR 0050 has a `blind` modifier (`Sight.mod(who, id, { blind = true })`)
  that the caller removes. It makes the outcome `blind`: exits only, one
  sentence, and a hidden thing is not told from an absent one. It names
  sound as a later sense and gives no way to deafen.
- ADR 0051: `Stealth.noise` raises an NPC's attention, and a routine is a
  list of commands.
- ADR 0040: `Combat.attack` emits `living_attack`. Its `modify` stage is where
  "cover, range, line of sight" go. `Combat.preview` runs the same hooks so a
  refusal is told at choice time. Lode knows no damage formula.
- `Room:tell_room(text, except)` sends a line to every living in a room but
  one. It has no idea what sense a line needs, and it names the actor to
  every listener (`lode/std/room.lua`, `lode/std/living.lua`). "X
  arrives", "X takes a sword" are sights. Speech is a sound.
- `conventions.md`: `std` owns relationships and events, the game owns
  quantities and rules of play.

What an author needs:

- Blind and deaf as statuses that a spell, trap or item applies in one line.
- The combat system to ask "can the attacker see the target?" and "is this
  fighter deaf?", and to change a chance, with no Lode edit.
- A flash that blinds and a blast that deafens in one skill.

What a screen-reader player needs:

- One sentence when a sense goes, with how long it lasts, and one when it
  returns.
- A blinded character is not told what only sight shows. A deafened
  character is not told what only hearing gives. Neither is told that
  something was left out, because that would give away what they cannot
  perceive (ADR 0050).
- Reader mode (`doc/driver/output.md`) is a setting of the player's client
  and is independent of the `blind` grant, which is a fact about the
  character. No accommodation changes a game rule, and a blinded
  character's lines work in reader mode like any others.
- Speech cannot be glanced at twice, so a status that ends says so once.

Alternatives we weighed:

- **A deafness meter on every living.** It is a number a game must keep in
  step with statuses. A grant is already the place for it.
- **Lode applies the penalty** (for example -20 to hit). That is a game
  quantity (`conventions.md`). Lode would be wrong for every game but one.
- **Filter every `tell`.** A private line (`tell`, a quest sentence, a system
  message) is not a sound in the room. Only room lines have a sense.

## Decision

One module, `lode/util/senses.lua` (`Senses`), and a small change to
`Room:tell_room`. No driver change. No saved key. No efun.

### The grants

Lode reads exactly two grant ids, and no others. They amend ADR 0028's "Lode
ships none":

| Grant | Meaning |
|-------|---------|
| `blind` | the living cannot see. The ADR 0050 outcome is `blind`. |
| `deaf` | the living cannot hear room sounds, and an NPC notices no noise. |

- A source is any ADR 0028 source: a status, a worn item (a blindfold, ear
  plugs), a natural ability (a cave creature with no eyes, a species that
  cannot hear). They all count the same.
- **Both are `true` or absent.** A number is read as `true` when it is above
  0. There is no half-deaf. Partial sight is the sight range (ADR 0050), and a
  game that wants a weak ear writes its own grant and its own hook
  (see "Not decided here").
- `Sight.mod(... blind = true)` of ADR 0050 stays for a caller that has no
  status. `Senses.blind(who)` is true when either says so.

### Asking

| Call | Answers |
|------|---------|
| `Senses.blind(who)` | true if a `blind` grant or a `blind` modifier is active |
| `Senses.deaf(who)` | true if a `deaf` grant is active |
| `Senses.sees(viewer, thing)` | `Vis.sees` (ADR 0050): blind, darkness, hiding and `can_see` all count |
| `Senses.hears(listener, source)` | false if the listener is deaf, else `listener:can_hear(source)` |

- `Living:can_hear(source)` is a policy function with a dull default of `true`,
  like `can_see`. A game may refuse for its own reasons (a silence field, a
  wall). `source` may be a living, an object or nil.
- These are pure reads. A status that lapses is right at once, because the
  sources are computed (ADR 0028).

### What a blind living gets

Nothing new is decided here. ADR 0050 already does it: the outcome is
`blind`, the living gets exits only, and it sees no item and no living. A
`blind` grant counts as the `blind` modifier of that ADR.

### What a deaf living gets

- **Room lines have a sense and an actor.**
  `Room:tell_room(text, except, sense, opts)`:
  - `except` is one living or a list of livings that get nothing (a
    whisper's notice leaves out both the speaker and the target).
  - `sense` is `"sight"`, `"sound"` or nil. With none, the line goes to
    everyone, as now. A blind living does not receive a `sight` line and a
    deaf one does not receive a `sound` line.
  - `opts.actor` is the living the line is about, and `opts.someone` is
    the same line with "Someone" in place of its name. For each listener,
    `Vis.sees(listener, actor)` (ADR 0050) decides: seen, the line as it
    is; not seen, the `someone` line if the line is not a `sight` line and
    `opts.someone` is given; else no line. So "Bo arrives." never reaches
    a listener in the dark, or one that Bo is hidden from (ADR 0050, ADR
    0051), and a sound from a living nobody sees is "Someone ...". With no
    `Vis` built, every listener sees the actor.
  Lode marks its own lines: an arrival, a departure, a take and a drop are
  `sight`, with the moving or taking living as `actor`. `say`, `whisper` and
  an NPC's speech (ADR 0038, idle lines and reactions) are `sound`. When
  emotes exist, an emote is `sight` unless its author says otherwise. A game
  marks its own lines the same way. `say` and `whisper` are sent by `Comm`
  (ADR 0053), because each listener may get other words. `Comm` uses the
  same two tests, `Senses.hears` and the actor rule above, so a `sound` line
  and a say agree.
- **A private line is never filtered.** `tell`, the channels, a status
  sentence and a system message are not room sounds. A deafened character
  may still read `tell` and `who`, as a blinded one may (ADR 0050).
- **Nothing says what was left out.** A deafened character is not told that
  someone spoke. The line is not sent.
- **The status says it.** The one sentence on gaining or losing a sense is
  the status's own text, or `texts.senses` when the status has none: "You
  cannot hear." and "You can hear again.", "You cannot see." (ADR 0050) and
  "You can see again." It is one sentence: a status text **replaces** the
  outcome sentence of ADR 0050, and the two are never both sent.
- **An NPC that is deaf** notices no noise. `Stealth.noise` (ADR 0051) skips
  it, and a `noise` cause never raises its attention. What it can see it still
  sees. **An NPC that is blind** sees nothing by ADR 0050's gate, so it gets
  no `seen` cause and no `near` cause. Its routine goes on.
- A deaf living still speaks. Nothing here stops a command.

### The notice

No new kind. ADR 0050's notice `sense_change` (`Events.notify`, ADR 0020)
is the one notice for every sense. It gains the value `hearing` in its
`sense` field:

| `sense` | `from` and `to` | Sent |
|---------|-----------------|---------|
| `sight` | outcomes (ADR 0050) | when a viewer's outcome changes |
| `hearing` | booleans: can hear | when a living's `deaf` turns true or false |

- One notice for all senses keeps the names few, and a later sense
  (smell) is a new value, not a new notice. A game's subscriber reads it
  and may speak one sentence or start a follow-up, with the rights of an
  `after` hook. Lode ships no penalty and no fear.
- It has **one owner**, `Vis.touch(who)` (ADR 0050), which now works out
  hearing as well as sight and sends `sense_change` whenever either
  changes. `Gear.changed` (ADR 0028) calls it, and `Gear.changed` runs when
  a status starts or ends or an item is worn or removed, so the notice is
  true at the time. A worn source that is destroyed (`destruct`) must also
  reach `Gear.changed`: ADR 0028 says today that it emits nothing, and is
  amended (see Consequences).
- ADR 0027's list of kinds does not grow. Only ADR 0050's notice
  `sense_change` is touched.

### Exposing it to the combat system

A game's combat rules need the facts without writing their own lookups. Lode
gives them in three ways and ships no penalty in any:

1. **The facts on the attack.** `living_attack` (ADR 0040) gets two more
   booleans in `data`, worked out in `base`, before any `modify` hook runs:
   - `sees` is `Senses.sees(attacker, target)`. It is false when the
     attacker is blind, when the room is too dark or bright for the attacker,
     when the target is hidden from it, or when `can_see` refuses.
   - `seen` is `Senses.sees(target, attacker)`, the same from the other side.
   `Combat.preview` computes the same two, so a hook's penalty is told at
   choice time. `base` runs before `apply`, where an attack ends a hide
   (ADR 0051), so `seen` is false for an attacker that was hidden.
   `sees = false` is reached when a fighter names an opponent it is
   already fighting and does not see (ADR 0050, The gate), or by
   auto-target. A fight line about an actor a listener does not see uses
   the "Someone" form of `tell_room`.
2. **The calls.** A hook or a method may call `Senses.blind`, `Senses.deaf`,
   `Senses.sees` and `Senses.hears` on any living, and read the grants with
   `Effects.has`. The armour, the chance and the damage rules stay the game's.
3. **The notice.** `sense_change` (`sense` is `sight` or `hearing`). A
   game that keeps a combat state (a "flustered" status on the first blow,
   a free attack against a blind fighter) subscribes to it.

What the fantasy kit ships are **samples**, and only samples. One hook,
`living_attack.blind_penalty`, is in the kit's files. It reads
`combat.penalty.blind` and `combat.penalty.unseen` from `game/config/`, with
defaults of 0. With the defaults nothing changes. A game sets a number, or
replaces the hook, or removes it (ADR 0020). The same goes for a cast that
needs hearing: `skill_start` (ADR 0045) is the place, and a deaf caster is
one `Senses.deaf(ctx.caster)` in a `modify` hook. Lode adds none.

### Wearing off, and saying how long

A blinding or a deafening from a **status** always ends by itself, and the
player is told how long it lasts when it starts.

- **It must end.** A status that grants `blind` or `deaf` must set `ticks` or
  `duration` (ADR 0028, ADR 0043). `check-game` reports one without either as
  an error. A worn item and a species grant are not statuses. They last while
  worn or while the species does, and a cure is removing the item.
- **A cap.** Lode clamps the time of such a status to `senses.max_seconds`
  (default 300) or `senses.max_ticks` (default 100), so `extend` or `stack`
  cannot make a blinding last for a day. The sentence below tells the
  clamped time, so it is never wrong.
- **Counted in the clock of the living.** A status that gives `ticks` lasts
  that many rounds in a fight and that many heartbeats outside one (ADR 0043).
  It is not changed by the player's pace. The kit samples use `ticks`, so a
  listener counts rounds in a fight. A status may give `duration` (seconds)
  instead.
- **The start sentence holds the time.** `texts.status[<id>].start` may use
  `{duration}`. Lode fills it from what is left **after** the application, in
  coarse words, and the phrase is the same on a refresh or an extension:
  - a status counted in ticks on a fight clock: "3 rounds";
  - outside a fight, ticks are worked out as seconds from the heartbeat, and
    a duration is in seconds: "about 6 seconds", "about a minute";
  - at least 1 of the unit, rounded up, never "0".
  So a player hears "You are blinded for 3 rounds." once. A refresh says the
  new total: "You are blinded for 5 rounds."
- **Said once, never counted down.** The sentence comes at the start only.
  Nothing counts down and nothing goes in the prompt (ADR 0028, ADR 0017). The
  player may ask later: the status command already says the time left in
  coarse words, on request. When the clock changes (a fight begins), the
  remaining time is not announced again.
- **The end is one sentence,** `texts.status[<id>].stop`: "You can see
  again." A cure (a dispel) says it too. A status that ends while the living
  is in a fight goes to the encounter's event line.
- **What the others hear.** Nothing, about a blind or deaf living that is
  hidden (ADR 0050). For a living in plain view, the game's own `after` hook
  on `status_apply` may say "Bo staggers, blinded." as a `sight` line. Lode
  ships none.

### Curing

A skill, a spell, an item or a command can cure blindness or deafness, on
the caster or on another, player or NPC.

- **`Senses.cure(who, sense, opts)`** takes `sense` as `"sight"` or
  `"hearing"`. It removes every **dispellable** status on `who` that grants
  `blind` (for `"sight"`) or `deaf` (for `"hearing"`), through the normal
  status end (ADR 0028), so the `stop` sentence, `sense_change` and the
  `status_end` notice run as for a natural end. `opts.max` limits
  how many are removed, oldest first. It answers the number removed and
  `still`, true if the living still cannot see or hear.
- **It is found by the grant, not by a tag.** An author need not tag a status
  `blind` for a cure to find it. A tag (`dispel`, ADR 0045) still works for a
  cure that targets a kind of curse.
- **`cure` is a shipped effect verb** (ADR 0045, now six): `{ "cure",
  sense = "sight" }`. It runs once for each target and says one sentence.
  When nothing was removed and the target has the sense, it says "{name} is
  not blind." (`texts.senses.not_blind`). It costs what the skill costs: a
  wasted cure is the game's rule (`can_use`), not Lode's.
- **When it does not work.** A status with `dispellable = false` is left, as
  in ADR 0028. A worn blindfold, ear plugs and a natural grant (a species
  with no eyes) are not statuses, so `cure` does not touch them. Then
  `still` is true and the sentence is the `still_blind` or `still_deaf` one
  below. A player can take a blindfold off. A cure
  of a natural grant is a game's own, for example a skill that applies a
  status with a `sight_grant` of its own.
- **Tested on the same terms for an NPC and a player.** The target mode
  decides who can be cured (`ally`, `self`, `enemy`, `room_allies`).
- **A cure says so.** A blinded living hears its `stop` sentence ("You can
  see again.") when the last blinding status is removed. A target that is
  still blind after a partial cure hears `still_blind` once, with the time
  of the longest status that is left when there is one: "{name} is still
  blind for {duration}." (`texts.senses.still_blind`). With a worn item or a
  natural grant left, and no status, it has no time: "{name} is still
  blind." (`texts.senses.still_blind_plain`). The same for `still_deaf`.

### Applying it

Nothing new is needed. The kit ships two sample statuses, in its own words.
The texts are the status texts of ADR 0028:

    -- lode/kits/fantasy/status/blinded.lua
    return status {
      name = "blinded", ticks = 3, grants = { blind = true },
      tags = { "blind", "curse" }, stacking = "extend",
    }

    -- lode/kits/fantasy/status/deafened.lua
    return status {
      name = "deafened", ticks = 10, grants = { deaf = true },
      tags = { "deaf" }, stacking = "extend",
    }

    -- lode/kits/fantasy/config/texts.lua (status section)
    blinded  = { start = "You are blinded for {duration}.",
                 stop = "You can see again." },
    deafened = { start = "You are deafened for {duration}.",
                 stop = "You can hear again." },

A skill or a trap uses the `status` effect verb (ADR 0045). A flash and a
blast are one skill, and a step may set its own `ticks`:

    skill {
      id = "thunderclap", name = "Thunderclap", target = "room_enemies",
      effects = {
        { "damage", type = "blast", amount = 6 },
        { "status", id = "deafened", ticks = 6 },
        { "status", id = "blinded",  ticks = 2 },
      },
    }

An item uses the same steps as a consumable or a throw (ADR 0049). A cure
is the `cure` step (next section). A blindfold or ear plugs is a worn
item with `grants = { blind = true }` or `{ deaf = true }` (ADR 0028). Tags
are opaque, so a game names its own.

### Lint and metrics

`Lint.register("senses", fn)` reports:

- a `grants` with `blind` or `deaf` set to a value that is neither `true` nor
  a positive number (an error);
- a status with `blind` or `deaf` and neither `duration` nor `ticks` (an
  error: it would never wear off. A worn item or a species is not a status
  and is not reported);
- a status with `blind` or `deaf` whose `texts.status` `start` has no
  `{duration}` (a warning: the player is not told how long);
- a `{duration}` in a text for a status that has no time (an error);
- a `tell_room` call whose `sense` is not `sight` or `sound` (an error);
- a `cure` step with no `sense`, or one that is not `sight` or `hearing` (an
  error);
- a species with both `blind` and `deaf` natural grants (a note).

Metrics: `vis{event}` (ADR 0050) gains one value, `deaf` (a living lost its
hearing), so the label has seven values. No new name.

## Consequences

- No driver change. The work is `lode/util/senses.lua`, the change to
  `Room:tell_room` (a sense, an actor, a list for `except`) and the calls
  that should mark a sense and an actor, a `can_hear`
  default on `Living`, the two `living_attack` fields, the `hearing` value of
  `sense_change`, the lint, the kit samples, a guide and a builder help topic.
- **Contracts change first** (`AGENTS.md`). The grants, `Senses`, the room
  line sense, the `living_attack` fields and the cure are in
  `doc/lib/vis.md` (proposed). `doc/lib/npc.md` holds one line: a deaf NPC
  ignores noise. The fields move into the built guides when they are built.
- **Other ADRs are amended.** ADR 0028: Lode reads two grants, and a worn
  source that is destroyed reaches `Gear.changed`, so `Vis.touch` runs and
  `sense_change` is sent (today that ADR says it sends nothing). ADR
  0050: a
  `blind` grant counts as the modifier, `Room:tell_room` has a sense, the
  `vis{event}` value `deaf`, and the "sound" item of "Not decided here"
  points here for hearing. ADR 0051: a deaf NPC ignores `Stealth.noise`, a
  blind NPC gets no causes. ADR 0040: `living_attack` data gains `sees` and
  `seen`. ADR 0027: the vocabulary (`sense`) and the build order.
- **Soft dependencies.** Grants and statuses need ADR 0028. Sight needs ADR
  0050. The skill samples need ADR 0045. The combat fields need ADR 0040. The
  hearing filter of `tell_room` needs only the lib. A law runs with each
  absent.
- Needs a lexlegis law with a model of livings with grants, a room and lines
  with each sense: a `sight` line reaches a deaf living and not a blind one;
  a line with an actor reaches a listener that sees the actor as it is, a
  `sound` line gives the "Someone" form to one that does not, and a `sight`
  line gives it nothing; an `except` list leaves out each living in it;
  a `sound` line reaches a blind living and not a deaf one; a line with no
  sense reaches both; a private line reaches both; `Senses.blind` for a
  grant, a modifier and both; a status that ends restores the sense and
  speaks once; a cure that removes one status, several, and none; `max`; a
  status that is not dispellable, a worn blindfold and a natural grant left
  in place with `still` true; a cure on an NPC; the start sentence's time
  for ticks in a fight, ticks outside
  one, and seconds, rounded up and never 0; a refresh that says the new
  total; the cap on `extend`; a status with neither time refused by lint; `sees`
  and `seen` on an attack with a
  blind attacker, a blind target, a dark room and a hidden target; the preview
  gives the same two; a deaf NPC that a noise does not raise; a blind NPC
  with no causes; one `sense_change` for each change and none for a refresh.
  It runs with no kit, with the fantasy kit and with the cyber test kit. It is
  checked with mutation tests through `scripts/capped` (`AGENTS.md`).
- Accessibility: one sentence when a sense goes, with how long it lasts,
  and one when it returns. The time is said once and is never counted down.
  A filtered line is not replaced by a note that it was filtered. A cure
  says what it did, and when it could not. A blinded and a deafened
  character still read `tell` and every private line. Reader mode is
  independent of the `blind` grant. No timer text and no colour.

## Not decided here

- **Partial hearing** (a weak ear, a muffled room). A game can write its own
  grant and hook `can_hear` with it.
- **Distance and walls.** A sound in the next room, and what stops it. Room
  lines are for the room only.
- **Touch, smell and taste.** The gate takes a viewer and a thing. A third
  sense would follow the same shape.
- **Penalties.** Every number is the game's. The kit sample has none set.
- **Deaf players and voice.** A game with a voice channel is not decided
  here.
- **Who marks which line.** Lode marks its own. A game marks its own, and an
  unmarked line reaches everyone.
