# ADR 0019: Patrons and allegiance (religion)

Status: proposed. Nothing is built. Owner: Andy.

Revised after the design review of ADRs 0015 to 0026.

## Context

The mechanism is **allegiance to a power that grants things**. A game may call
that power a god, a corporation, a gang, a machine intelligence or an ideology.
Religion is the fantasy reading of it. Lode calls the power a **patron**, and
the fantasy kit (ADR 0027) calls it a god.

A game wants this to be a real mechanic: a character follows a patron, earns
its favor by acts it values, spends a reserve on rites, gains boons, holds a
rank, and suffers its wrath. A patron is a force, not a character. An author
may still give it an avatar that is an ordinary monster.

As for reputation (ADR 0018), this is not a driver feature. Rules that govern
this ADR: ADR 0020 (event pipeline), ADR 0027 (kits, `chardoc`, band, metric
budget, `texts`) and ADR 0030 (deleting keys). `doc/lib/conventions.md` holds:
`std` owns relationships and events, and the game owns quantities and rules.
Lode ships the mechanism and no patron. A boon is data the game reads.

What exists or is proposed:

- **Favor** is standing with a faction. A pantheon, a patron and a temple are a
  tree of factions (ADR 0018, phase 2; in phase 1 each is a flat faction).
- **Grace**, the pool a rite spends, is a measure with `decay.toward = "max"`
  (ADR 0018), so it refills by itself.
- **Tenets** are acts (`living_act`, ADR 0018).
- **Rites** are timed actions (ADR 0016). **Avatars** are NPCs.

Most of this is still proposed. This ADR comes last in the build order.

## Phases

This ADR is built in two phases, as ADR 0018 is.

- **Phase 1** needs only ADR 0018's phase 1: patrons, favor and grace as
  measures for each patron's faction, following, tenets, boons, rites,
  ranks, wrath, abandonment and the saved document.
- **Phase 2 of this ADR:** avatars, echo, and the ordination cost and
  cooldown that limit ordination by alts. Each is marked "(phase 2)" below.
- **Needs ADR 0018's phase 2:** a pantheon as the parent faction of its
  patrons, so that favor bubbles from a patron to its pantheon (the faction
  tree). In phase 1 a pantheon groups patrons for relations only
  (`allies`, `opposes`, `within`), and favor is kept for each patron alone.

## Decision

### Names, and what was renamed

Lode defaults must be neutral, so the first draft's names change:

- **Renamed.** The constructor `god { }` becomes `patron { }`. The folder
  `game/faith/gods/` becomes `game/faith/patrons/`. The module `Faith` becomes
  `Patron` (`Patron.follow`, `Patron.rite`, ...). The hook names `on_*` are
  gone (see "Events"). `faith_*` metric names become the one name `faith`.
- **Kept, and why.** The saved key `faith/<character>`, the config file
  `game/config/faith.lua` and the daemon file `lode/daemons/faith.lua` keep the
  word "faith". They are internal names that a player never hears, and
  "faith" here means allegiance. A game that dislikes them can rename them at
  a later cost. The metric name `faith` is fixed by ADR 0027.
- **One namespace.** Patron, pantheon and faction ids share one namespace,
  because patrons and pantheons are factions (ADR 0018). A collision is an
  error at load and in `Patron.lint()`.

### Words are data

Every word a player reads comes from `terms` and `texts`, with **neutral
defaults**. `terms` covers: patron, pantheon, favor, grace, boon, tenet, rite,
rank, follow, leave, ordain, excommunicate, wrath, avatar and manifest.

| Term | Lode default | Fantasy kit (sample) |
|---|---|---|
| patron, pantheon | patron, group | god, pantheon |
| grace, wrath | reserve, censure | grace, wrath |
| boon, tenet, rite | benefit, principle, service | boon, tenet, rite |
| ordain, excommunicate | appoint, expel | ordain, excommunicate |
| avatar, manifest | envoy, send | avatar, manifest |

- **Bands.** The default `favor` bands are neutral: `lowest` -100, `low` -30,
  `middle` -5, `high` 20, `higher` 60, `highest` 90. `hated..exalted` is a
  sample in `lode/kits/fantasy/`.
- **Ranks.** The default is `ranks = {}`. `acolyte`, `priest` and
  `high_priest` are sample data in `lode/kits/fantasy/`.
- **A lint for raw words.** The genre test of ADR 0027 scans `defaults/`. Its
  word list adds `god`, `temple`, `priest`, `pray`, `holy`, `divine` and
  `worship`, so a fantasy word in a default text fails the build. Kits are not
  scanned.

### Patrons

- **A lib daemon, no driver change.** `lode/daemons/faith.lua`, built on the
  reputation daemon. Settings and pantheons are in `game/config/faith.lua`
  over `lode/defaults/faith.lua`, merged by id (`Config.merge_by_id`). A
  patron is a file `game/faith/patrons/<id>.lua` returning `patron { ... }`,
  with checked fields and did-you-mean errors (ADR 0007). A file that returns
  `false` removes a shipped patron. Pantheons are few and stay in the config.
  A patron needs only a `name` and optionally a `pantheon`.
- **Favor and grace** are measures of scope `faction` in
  `game/config/reputation.lua`, built in with defaults so a patron file works
  with no reputation config. A patron may set `favor = false`: it has **no
  favor measure**. It still has followers, boons and rites, but a `needs` on
  favor is a lint error, there is no wrath or abandonment, and tenets apply
  nothing. Use it for a simple allegiance.
- **Following is a saved choice.** `Patron.follow(who, id)`,
  `Patron.leave(who, id)` and `Patron.can_follow`, which answers yes, or no with
  a sentence.
- **Several patrons only if all favour each other.** A patron may list
  `allies` and `opposes`, and so may a pantheon (then it holds between every
  patron of both). A pantheon may set `within = "allied"`, `"neutral"` or
  `"opposed"`. The most specific wins: the patron's list, the pantheon's list,
  then `within`. **Opposed beats allied.** Unrelated patrons are neutral.
  - `follow` succeeds when the character follows none, or when **every pair**
    they would follow is allied. Allied is not transitive. A refusal is one
    sentence naming both ("You cannot follow Night while you follow Sun.").
  - `max_gods` (renamed `max_patrons`, default 3) caps the number.
    `follow_rule` is `"allied"` (default, the owner's choice), `"one"` or
    `"any"`.
  - A change to the relations releases no one. Only a new follow is checked.
- **Conversion cycling is limited, now.** Follow, take a benefit, leave and
  follow again must cost something:
  - **Leaving caps the favor.** `leave` sets favor with that patron to at most
    its `start`, through `Rep.set` with `via = "leave"`, so it is not logged
    or counted as a staff set (ADR 0018), and applies the patron's own leave
    effects. Earned favor is lost.
  - **A re-follow delay.** The character cannot follow the same patron for
    `refollow_delay` seconds after leaving (default 86400, wall-clock). The
    stamp is saved (`left`).
  - **A minimum time.** A boon needs the character to have followed for
    `min_follow` seconds (default 3600, saved as `since`).
  - A patron removed from data does not release its follower (see "Saved").

### Tenets and echo

- A patron lists `tenets`: an act id or a tag (ADR 0018) and the favor it is
  worth. `tenets = { heal = 2, war = -3, slay_sleeper = -10 }`.
- A tenet is a **`modify` hook on `living_act`** (ADR 0020), a tunable Lode
  default (`living_act.tenets`). It is not core, because it guards no
  invariant, so a game may replace tenets with its own rule without touching
  the rest of `living_act`. For each followed patron whose tenets match the
  act, it adds an effect `{ "favor", n, faction = patron }` to
  `ev.data.effects`, with a reason. It applies to followers only.
- **Echo (phase 2).** When favor with a patron rises, favor with its allies
  rises by a share (default 0.25) and with its opposed patrons falls by a
  share (default 0.5), each cut toward zero. It is an `after` hook on
  `reputation_change` that emits a change with `via = "echo"`. Echo applies
  to gains only and goes one hop, because an `echo` change does not echo.

### Boons and rites

- **Boons are data on the patron.** `boons = { higher = { "mend" } }` (favor
  band names) and `boon = { mend = { game = ... } }` (opaque data, depth 4, 64
  entries). A character has a boon when they follow the patron, have followed
  for `min_follow`, their favor is at or above the band, and the patron is not
  in wrath. `Patron.boons(who, id)`, `Patron.has(who, boon)` and
  `Patron.data(boon)` answer. What a boon does is game code. A boon that should
  act on the wearer or the fight uses the gear and event hooks (ADRs 0020
  and 0028).
- **Rites are timed actions that cost grace.**
  `rites = { bless = { needs = "favor >= high", cost = 10, ticks = 3 } }`.
  - **`Patron.rite` injects the patron.** `favor >= high` has no `@ patron`
    in the file. The daemon adds `@ <this patron>` to each measure term before
    it calls `Needs.compile` (ADR 0029).
  - **`rank` is not a measure.** A rank is an ordered per-patron list, so
    `rank >= priest` is not a band test and `Rep.compile` cannot check it.
    `Patron.compile` removes `rank` terms, checks each against that patron's
    own `ranks` list when the file loads, and hands the rest to `Needs`.
  - The start checks the follow, the needs and that there is enough grace
    (`Rep.spend` tested, not spent). The grace is **spent at completion** with
    `Rep.spend`, which needs a loaded document. **Grace is checked again at
    completion**: if it is gone (another rite used it), the rite fails with
    one sentence and costs nothing. An interrupted rite costs nothing.
  - The effect is a subscriber of the notice `patron_rite` (a file under
    `game/notices/patron_rite/`, see "Events"). An answer is
    **deterministic**. An author may roll in the subscriber.

### Ranks

- A patron lists `ranks` in order, each with an `order`, optionally
  `granted_by` (the rank the giver must hold, default one above) and `keeps`
  (the lowest favor band at which it still counts). The default list is empty.
  A game with no clergy sets nothing.
- The one way to grant is `Patron.ordain(by, target, id, rank)`. It checks
  that `by` holds the needed rank, that `target` follows the patron and has
  followed for `min_follow`, and that the rank is above the current one.
  `Patron.revoke` works the same way and may subtract favor.
- **Ordination by alts is limited (phase 2).** Every ordination costs the giver
  `ordain_cost` favor (default 5) and starts a saved cooldown for the giver,
  `ordain_cooldown` seconds (default 3600). A refusal says which.
- Lode ships the API and not the skill. The skill is a timed action (ADR 0016)
  whose effect calls `Patron.ordain`. Until then staff grant, and each grant
  is logged.
- A rank counts while favor stays at or above `keeps`. Below it the rank is
  **suspended** (computed, not stored) and returns when favor recovers. Leaving
  removes it. An NPC's rank is data on its file (`clergy = { sun = "..." }`)
  and `Patron.rank(who, id)` answers for both.

### Wrath

- Automatic by default. A patron, a pantheon or the game may set
  `wrath = false`. A patron may set `wrath = { below = "low" }` and
  `abandon = { below = "lowest" }` (off by default).
- A follower whose favor falls below `wrath` is **in wrath**. Their boons from
  that patron are withdrawn at once. This state is **computed** from favor,
  never stored. `Patron.wrath(who, id)` answers it.
- Entry and exit are notices, not event kinds: wrath is computed from
  favor, so no outside rule can change it. An `after` hook on
  `reputation_change` for the favor measure compares the state before and
  after and sends the notice `patron_wrath` (`Events.notify`, ADR 0020)
  with `entered = true` or `false` and the change's `via`. A game adds a
  subscriber, a file under `game/notices/patron_wrath/`, to lay a curse
  (entry) or lift it (appeased).
- **The wrath sentence.** A notice carries no line. The favor measure
  names a `phrase` function (ADR 0018, "Bands crossed in one act"): when a
  favor change crosses the patron's `wrath` band, it gives the wrath
  sentence in place of the band sentence and puts it first. So when the
  change ran inside an act (`via = "direct"`), the wrath sentence is part
  of the act's one line (see "Output"). For any other `via` (decay, a set,
  echo) there is no act line, and Lode's default subscriber of
  `patron_wrath` tells the player the one sentence.
- Below `abandon`, the patron leaves the follower: `patron_leave` with
  `via = "abandoned"`.
- Wrath that **decay** caused is found when ADR 0018 writes the decay: at
  load (login) or just before the next change to favor. That write is a
  `reputation_change` with `via = "decay"`, so the same `after` hook sends
  `patron_wrath`, and the player hears one line then. Other decay is
  silent, as in ADR 0018.

### Avatars (phase 2)

A patron may name `avatar = "<npc file>"`. `Patron.manifest(id, where, opts)`
clones it, marks it `avatar_of`, and allows one live avatar for each patron by
default. After that it is a normal NPC under the encounter rules. The patron
itself is never hurt. A `cooldown` says how long before it may manifest again.
Lode never decides when. **The registry and the cooldown are not saved.** NPCs
are rebuilt at boot, so no avatar lives after a restart and the one-live rule
still holds. The cooldown resets at a restart. We accept that.

### Events

ADR 0020 replaces the first draft's `on_*` functions, and god-file `on_*`
functions are not a third hook style. This ADR adds **no event kind**. The
only kinds it uses are `living_act` and `reputation_change` from ADR 0018.

- **Notices.** `patron_follow`, `patron_leave`, `patron_rite`,
  `patron_ordain`, `patron_revoke`, `patron_wrath` and `patron_manifest`
  are notices (`Events.notify`, ADR 0020, "What earns a kind"). What used
  to be `on_rite`, `on_wrath`, `on_appeased`, `on_abandoned`,
  `on_ordained` and `on_revoked` is a subscriber, a file under
  `game/notices/<name>/`. A subscriber that belongs to one patron checks
  `data.patron`.
- **Refusals are config functions.** A rule that refuses a follow, a rite
  or an ordination is a function in `game/config/faith.lua` (`can_follow`,
  `can_rite`, `can_ordain`), merged by layer (ADR 0027), which
  `Patron.can_follow` and the other checks call. A refusal is one sentence.
- **The invariants live in the one write.** `Patron.follow`, `leave`,
  `ordain` and `revoke` are the only code that writes the `faith/`
  document (`chardoc`, ADR 0027). Each checks the relations,
  `max_patrons`, the re-follow delay, the leave cap on favor and the rank
  rules itself, after the config functions, so no game rule can skip
  them.

### The saved document

Key `faith/<character>`, by `chardoc` (ADR 0027), registered with
`Characters.register("faith/")`:

    { version = 1, f = { sun = 1780000000 }, rank = { sun = "..." },
      left = { night = 1780000000 }, ord = 1780000000, q = { ... } }

- **Only choices are stored:** `f` (patron to the time it was followed),
  `rank`, `left`, `ord` (last ordination) and `q`. **Derived state is not
  stored:** wrath and suspension are computed from favor.
- **Two documents flush separately.** `faith/` and `reputation/` can differ
  after a crash by one flush interval. The rule: **the faith document wins for
  choices** and the reputation document for numbers. At load the daemon
  reconciles: a followed patron with no favor value uses the start. A `left`
  stamp inside `refollow_delay` re-applies the favor cap, which is idempotent.
  A rank whose patron has no favor is suspended, not lost.
- **A patron removed from data is quarantined, not dropped.** It stays in `f`
  and `q`, still counts toward `max_patrons`, and gives no boon. It returns if
  the id returns.
- A read does not write, and a newer `version` is never overwritten (`chardoc`).
- Deleting a character deletes this key (ADR 0030, see "Consequences").

### Output

Every message is one sentence that names the patron, in a steady order (by
`order`, then id), with no bar, no colour as the only signal and no timer. The
player's command lists the patrons followed, the band and the rank, one line
each. A refusal says why. **The act's one spoken line** (ADR 0018) carries
faith text too: a wrath entry wins over a band change, and a faith line and a
reputation line never both speak for one act. The wrath sentence reaches the
join through the favor measure's `phrase` function (see "Wrath"). A boon
that acts in a fight is a line in the round report (PRD U8).

## Author API

`Patron.follow`, `leave`, `can_follow`, `patrons` (those followed),
`relation`, `boons`, `has`, `data`, `rite`, `rank`, `ordain`, `revoke`,
`wrath`, `manifest`, `avatar`, `relations` (the whole table, as allied,
neutral or opposed), `lint` and `check(who, text)`: the `needs` grammar of ADR
0029 plus the `rank` word. `Patron.lint()` reports a patron that lists itself,
an unknown `allies` or `opposes`, a boon, `wrath` or `abandon` naming a band
the favor measure lacks, a pair both allied and opposed, a `rank` term that
names no rank, a `needs` on favor for a patron with `favor = false`, and an id
collision.

## Consequences

- No driver change. One daemon, one `Characters.register` call, a command, a
  guide in `doc/lib/`, a builder help topic and a contract for the document.
- ADR 0018 provides `Rep.spend`, `decay.toward` of `"max"` or `"min"`, tags on
  acts, `Rep.set` with a `via`, and the `living_act` kind, all in its phase
  1. Only the faction tree needs its phase 2.
- It adds `patron { }` to the builder layer (ADR 0007), the folder
  `game/faith/patrons/` (`doc/lib/layout.md`) and kit data in
  `lode/kits/fantasy/`.
- **Deleting a character.** The driver deletes the key (ADR 0030).
  `Characters.forget(name)` stops saves and deletes every registered family,
  including `faith/`. A reused name finds no document.
- Needs a lexlegis law with a model of followers over follow and leave against
  the relations, `max_patrons`, `favor = false`, the re-follow delay, the
  favor cap on leave, echo (gains only, one hop), tenets as a `modify` hook,
  boons by band and wrath, wrath entry and exit, abandonment, ranks (order,
  too low a giver, `ordain_cost` and cooldown, suspension), rites (start check,
  spend at completion, grace gone, interrupted), avatars, restore with a
  crash between two documents, a removed patron, a newer version, and a
  namespace collision. It runs with no kit, the fantasy kit and the
  chip-and-module fixture. Mutation tests as for `EncounterLaw`, through
  `scripts/capped`.
- **Metrics:** one name, `faith{event}`, with the values `follow`, `leave`,
  `refused`, `wrath`, `rite`, `ordain`, `manifest` and `quarantined`. Never a
  patron or character id. The reason of a refusal goes to the log.
- Build order: reputation (0018), timed actions (0016), then this. Pulses are
  not needed, because grace refills by lazy decay.

## Not decided here

- **Command names** and how they sit with the other commands.
- **The skill that ordains.** Its name, cost and first holder. Staff grant
  until then.
- **Influence over places.** Each patron holding influence over each area,
  consecrated and defiled ground, and a saved world document. Second phase.
- **Feast and fast days** tied to the calendar (ADR 0013).
- **Repeated wrath.** A curse that keeps acting is a status with a tick hook
  (ADR 0028), which the game applies from a subscriber of `patron_wrath`.
  Lode sends the entry and exit notices only.
- **An avatar's death.** The kind is `living_die` (ADR 0040).
- **Relations across three or more pantheons** beyond the rules above.
- **Patrons that grant power to non-followers,** such as a shrine blessing.
- **Several servers.** Memory values are only right with one game loop in one
  process.
