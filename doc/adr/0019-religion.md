# ADR 0019: Religion

Status: proposed. Nothing is built. Owner: Andy.

## Context

The mechanism is **allegiance to a power that grants things**. A game may
call that power a god, a corporation, a gang, a machine intelligence or an
ideology (see "Words are data"). Religion is the fantasy reading of it.

A game wants religion to be a real mechanic, and a source of power: a
character follows a god, earns its favor by acts it values, spends grace on
rites, gains boons, holds a rank in the clergy, and suffers its wrath. A game
may have several pantheons. A god is a force, not a character. An author may
still give a god an avatar that is an ordinary monster.

As for reputation (ADR 0018), this is not a driver feature. What a god wants,
what a boon does and what a curse is are content. The rules in
`doc/lib/conventions.md` hold: `std` owns relationships and events, and the
game owns quantities and rules. So Lode ships the mechanism and no gods, and a
boon is data the game reads, not a number Lode applies.

Most of what religion needs already exists or is proposed:

- **Favor** is standing with a faction, and a pantheon, a god and a temple are
  a tree of factions, with the bubbling of ADR 0018.
- **Grace**, the pool prayer spends, is a measure that decays toward its
  maximum, so it refills by itself (ADR 0018, lazy decay).
- **Tenets**, what a god values, are the acts of ADR 0018.
- **Rites** take ticks and can be interrupted: timed actions (ADR 0016).
- **Boons** are data on bands (`Rep.data`, ADR 0018).
- **An avatar** is an NPC. Every rule of NPCs, fights and loot already applies.

Nearly all of it is still proposed (ADRs 0016, 0017 and 0018). This ADR comes
last in the build order.

## Decision

- **A lib daemon, no driver change.** `lode/daemons/faith.lua`, built on the
  reputation daemon. No new efun. Lode ships the mechanism, defaults and an
  optional starter kit, and no god a game did not ask for. Pantheons and
  settings are in `game/config/faith.lua` over `lode/defaults/faith.lua`.
  Each god is its own file (see "Configuring it"). The rules are those of the
  reputation config: did-you-mean errors, a bad entry is logged and ignored,
  hooks are functions, overrides merge by id.
- **Pantheons and gods are factions.** The faith config lists them, and the
  daemon adds them to the reputation factions, a god's `parent` being its
  pantheon. The measure `favor` (scope `faction`) is standing with a god, and
  `grace` (scope `faction`, `decay.toward = "max"`) is its prayer pool. Both
  are ordinary measures in `game/config/reputation.lua`, so a game can tune
  bands, decay and rates. Favor is standing, and anyone may have it. Powers
  need more: the character must follow the god.
- **Following is a saved choice.** `Faith.follow(who, god)` and
  `Faith.leave(who, god)`. The list is in `faith/<character>` (below).
  Leaving applies the effects the config lists for it (a cost in favor, for
  example) and removes any rank in that god.
- **A character may follow several gods only if all of them favour each
  other.** Each god may list `allies` and `opposes`. A pantheon may too, and
  then the list holds between every god of both pantheons. A pantheon may set
  `within = "allied"`, `"neutral"` or `"opposed"` for the relation of its own
  gods, and the default is `"neutral"`. Where lists disagree, the most
  specific wins: a god's own list, then its pantheon's list, then `within`.
  **Opposed beats allied** if one side names the other both ways. Two gods
  with no relation are neutral.
  - `Faith.follow` succeeds only when the character follows no god, or when
    **every pair** of the gods they would then follow is allied. Allied is not
    transitive: sun allied with harvest, and harvest allied with hearth, gives
    no right to follow sun and hearth unless those two are allied.
  - A neutral or opposed god is refused, with one plain sentence that names
    both ("You cannot follow Night while you follow Sun."). The character may
    leave the other god first.
  - `max_gods` (a setting, default 3) caps how many a character may follow.
    `follow_rule` (a setting) chooses the rule itself: `"allied"` (the
    default, the rule above), `"one"` (at most one, whatever the relations)
    or `"any"` (no relation check, only `max_gods`). The default is the
    owner's choice. The others cost nothing and keep a game from being forced
    into it.
  - A change to the relations in the config does not release anyone. Existing
    follows stay, and only a new follow is checked.
- **Tenets are acts, and gods echo.**
  - A god lists `tenets`: an act id or a tag (acts gain an optional `tags`
    list in ADR 0018) and the favor it is worth to that god. Example:
    `tenets = { heal = 2, war = -3, slay_sleeper = -10 }`. Tenets apply to a
    god's followers only, when an act is done.
  - **Echo.** When favor with a god rises, favor with its allies rises by a
    share (default 0.25) and favor with its opposed gods falls by a share
    (default 0.5), each cut toward zero to a whole number. Echo applies to
    gains only, goes one hop (an echo never echoes), and is set per relation.
    So service to the sun warms the harvest and chills the night.
- **Boons are data on the god.** A god lists `boons = { devout = { "mend" } }`,
  band names of the favor measure, and a table
  `boon = { mend = { game = ... } }` with opaque data, with the same limits as
  an area's `game` (depth 4, 64 entries). A character has a boon when they
  follow the god, their favor is at or above the band, and the god is not in
  wrath. `Faith.boons(who, god)` lists the ids, `Faith.has(who, boon)` says
  yes or no, and `Faith.data(boon)` gives a copy of its data. What a boon
  does is game code that asks.
- **Rites are timed actions that cost grace.** A god lists
  `rites = { bless = { needs = "favor >= observant", cost = 10, ticks = 3,
  game = { ... } } }`. `Faith.rite(who, god, rite, opts)` checks the follow,
  the `needs` condition (which may also say `rank >= priest`, see below) and
  the grace, then starts a timed action (ADR 0016). The grace is checked at
  the start and paid when the rite completes, so an interrupted rite costs
  nothing. On completion the daemon calls `on_rite(who, god, rite, opts)`, the
  game's effect. An answer to a prayer is **deterministic**: the same state
  gives the same result, with no dice in Lode. An author may roll in the hook.
- **Clergy ranks are granted by a skill, never set directly.**
  - A god lists ranks in order:
    `ranks = { "acolyte", "priest", "high_priest" }`. A rank entry may say
    `granted_by = "high_priest"` (the rank the giver must hold, default: one
    above) and `keeps = "observant"` (the lowest favor band at which the rank
    still counts).
  - The one way to grant is `Faith.ordain(by, target, god, rank)`. It checks
    that `by` holds the needed rank in that god, that `target` follows the
    god, and that the rank is above the target's current one. It answers yes
    or no and a reason. `Faith.revoke(by, target, god)` (excommunication)
    works the same way and may also subtract favor, as the config says.
  - A game with no clergy sets `ranks = {}` and none of this exists for it.
    Any game code may also call `Faith.ordain`, so a game that wants a
    different rule (a vote, a quest, a purchase) writes it and calls the same
    API.
  - Lode ships this API and not the skill. The skill is a timed action (ADR
    0016) that a game gives to players and NPCs when skills exist, and its
    effect calls `Faith.ordain`. Until then only staff can grant a rank, with
    the staff command, and every grant is logged.
  - A rank counts as long as favor stays at or above `keeps`. Below it the
    rank is **suspended**: `Faith.rank` answers nothing, and it returns when
    favor recovers. Leaving the god removes it.
  - A player's rank is in their saved document. An NPC's rank is data on the
    NPC file (`clergy = { sun = "high_priest" }`), and `Faith.rank(who, god)`
    answers for both, so rites and conditions treat an NPC priest like a
    player one.
- **Wrath is automatic.**
  - Automatic is the default. A god, a pantheon or the whole game may set
    `wrath = false`, and then nothing is withdrawn by itself and the hooks
    are the only reaction.
  - A god may set `wrath = { below = "wary" }` (a favor band) and `abandon =
    { below = "hated" }`.
  - When a follower's favor falls below `wrath`, they are **in wrath**: their
    boons from that god are withdrawn, at once and with no code, and the hook
    `on_wrath(who, god)` runs once on entry. Its default tells the player one
    short sentence. The game uses it to lay a curse. `Faith.wrath(who, god)`
    says whether they are still in it, so a rule (resting, prayer, a shop)
    can act on it. `on_appeased(who, god)` runs when favor rises above the
    band again.
  - When favor falls below `abandon`, the god leaves the follower: they stop
    following it, rank and all, and `on_abandoned(who, god)` runs.
  - Neglect works through the favor decay of ADR 0018, so a follower who
    never prays slides toward the bands by themselves.
- **Avatars are ordinary monsters.** A god may name `avatar = "<npc file>"`.
  `Faith.manifest(god, where, opts)` clones it at a room or area, marks it
  `avatar_of = god` and keeps a registry, one live avatar for each god by
  default (`opts.max`). After that it is a normal NPC: it fights, dies and
  drops what its file says, under the same encounter rules as any monster. The
  god itself is never hurt. The avatar's death calls the dull hook
  `on_avatar_slain(god, slayer)`. What follows is the game's choice, often an
  act such as `{ "favor", -50, faction = "@" }`. A `cooldown` (seconds) says
  how long before the god may manifest again. Lode never decides when a god
  manifests: the game's hooks and rules call `manifest`.
- **Influence over places comes later.** Each god may hold influence over each
  area, raised by its followers' acts there and bubbling up the area tree (ADR
  0018). Consecrated ground would give boons and desecrated ground would drain
  favor. It is world state, not a character's, so it needs its own saved
  document. It is a second phase and the details are left open below.
- **One saved document for each character**, key `faith/<character>`, in the
  same style as `reputation/<character>`:

      { v = 1, f = { "sun", "harvest" }, rank = { sun = "priest" },
        wrath = { night = 1780000000 }, susp = { sun = true } }

  Favor and grace are not here. They are measures in `reputation/`. The key is
  in `PROTECTED`, owned by `lode/daemons/faith.lua`, and it shares the batched
  flush helper with stats and reputation. Deleting a character deletes it.
- **Output is plain, short and spoken first.** Every message is one sentence
  that names the god, with no bars, no colour as the only signal and no timer.
  A player's command (name open) lists the gods they follow, their band with
  each and their rank, one line for each, in a steady order. A refusal says why
  in one sentence. A boon that acts in a fight is a line in the round report
  (PRD U8), so it is ordered and counted in the word budget, never a free
  running message.

## Configuring it

The goal is the same as in ADR 0018: rich behaviour in Lode that a game
switches on, tunes or replaces. The same four optional steps hold: switch on
the starter kit (`kit = "starter"`), override by id, write your own, and add
hooks or subclass. Nothing is loaded until a game takes one of them.

- **One file for each god.** A god is `game/faith/gods/<id>.lua`, which returns
  `god { ... }`: a declarative file in the style of `room { }` and `area { }`
  (ADR 0007), with checked fields, did-you-mean errors and `on_*` hooks as the
  only functions. The id is the file name (`^[a-z][a-z0-9_]{0,31}$`), and a
  game with forty gods has forty small files and no giant table. Pantheons are
  few and plain data, so they stay in the config. A file that returns `false`
  removes the shipped god of that id.
- **Overrides merge by id**, with the helper of ADR 0018: a game file with the
  id of a kit god overlays it field by field, and a nested table replaces the
  shipped one whole.
- **A god needs only a name and a pantheon.** Everything else has a default,
  so a working god is three lines:

      return god { name = "Aurel", pantheon = "high",
                   tenets = { heal = 2 } }

  With no `pantheon` a god stands alone, neutral to every other. Defaults:

  | Part | Default |
  |---|---|
  | `favor` | built in: -100 to 100, start 0, decays toward 0 by 1 a day, so neglect costs |
  | `favor` bands | `hated` -100, `wary` -30, `neutral` -5, `observant` 20, `devout` 60, `exalted` 90 |
  | `grace` | 0 to 100, starts full, refills by 1 every 10 minutes |
  | `wrath`, `abandon` | below `wary`, below `hated`: automatic wrath is on |
  | `ranks` | `acolyte`, `priest`, `high_priest` (a setting) |
  | `max_gods`, echo | 3, allies 0.25 and opposed 0.5 |

  Favor and grace are built in, so a god file works with no reputation config.
  A game tunes them by id in `game/config/reputation.lua` (`favor = { ... }`),
  with the merge rules of ADR 0018. The numbers are proposals to tune in play.
- **Hooks sit on the god.** `on_wrath`, `on_rite`, `on_abandoned` and the
  others may be written inside a god file, and then win for that god. The
  game-wide hooks in `game/config/faith.lua` are the fallback, and Lode's dull
  default is the last.
- **Words are data.** The ids and API names (`god`, `pantheon`, `rite`,
  `rank`, `grace`, `wrath`) are names in code. Every word a player reads comes
  from `terms` and `texts`. `terms = { god = "patron", pantheon = "order",
  rite = "protocol", grace = "standing", wrath = "censure" }` changes the
  words in every default sentence at once, so a corporation or machine-cult
  game says "You cannot serve Helix while you serve Orbit." and never "god".
  A game may also rename a band or a rank freely, as they are ids and names in
  its own files.
- **Texts are data.** Each sentence (a refused follow, wrath, an ordination, a
  refused rite) is a key in `texts`, in `lode/defaults/faith.lua`, with
  placeholders (`{god}`, `{other}`, `{rank}`, `{band}`). A game replaces a key,
  and a god may carry its own, which win. Rewording or translating needs no
  code.
- **The starter kit** (`lode/kits/starter/`) is optional and small: two
  pantheons and three gods named for a role and not for a setting, two allied
  and one opposed, so the follow rules can be tried at once. It is sample data
  to copy or delete. The owner reviews its contents before it is built.
- **Authors can see what they made.** `Faith.lint()` returns every problem in
  the gods and pantheons: a god that lists itself, an `allies` or `opposes`
  that names an unknown god, a boon, `wrath` or `abandon` that names a band
  the favor measure does not have (with a did-you-mean hint), and a pair that
  is both allied and opposed. `Faith.relations()` answers the whole relation
  table, each pair as allied, neutral or opposed, and the staff command prints
  it as short sentences, so an author can check who may follow whom.

## Author API

Calls, all with the `opts` style of ADR 0018 and answering something useful:

- `Faith.follow(who, god)`, `Faith.leave(who, god)` and
  `Faith.can_follow(who, god)`, which answers yes, or no with the reason.
- `Faith.gods(who)`: the gods followed. `Faith.relation(a, b)`: `"allied"`,
  `"neutral"` or `"opposed"`.
- `Faith.boons(who, god)`, `Faith.has(who, boon)`, `Faith.data(boon)`.
- `Faith.rite(who, god, rite, opts)`.
- `Faith.rank(who, god)`, `Faith.ordain(by, target, god, rank)` and
  `Faith.revoke(by, target, god)`.
- `Faith.wrath(who, god)`.
- `Faith.manifest(god, where, opts)` and `Faith.avatar(god)`.
- `Faith.check(who, condition)`: the condition grammar of `Rep.check`, with one
  more word, `rank`: `"favor >= devout @ sun and rank >= priest @ sun"`.

Hooks, in the config file with dull defaults: `on_follow`, `on_leave`,
`on_rite`, `on_wrath`, `on_appeased`, `on_abandoned`, `on_ordained`,
`on_revoked`, `on_avatar_slain`. They run under `pcall`, an error is logged
once and counted, and a change made inside a hook is queued, as in ADR 0018.

A short example, with names a game might pick:

    -- game/config/faith.lua: settings and pantheons
    return {
      pantheons = { high = { name = "The High Gods", within = "allied" },
                    old = { name = "The Old Ways", opposes = { "high" } } },
      max_gods = 3,
    }

    -- game/faith/gods/sun.lua: one file for each god
    return god {
      name = "Aurel", pantheon = "high",
      tenets = { heal = 2, slay_sleeper = -10 },
      boons = { observant = { "warmth" }, devout = { "mend" } },
      boon = { mend = { game = { heal = 8 } } },
      rites = { bless = { needs = "favor >= observant",
                          cost = 10, ticks = 3 } },
      avatar = "game/domains/sunspire/aurel_avatar",
      on_wrath = function(who, god) ... end,
    }

A follower of Aurel may also follow any god of the High Gods (they are allied
within), and never a god of the Old Ways. A god with no `wrath`, `abandon` or
`ranks` uses the defaults below.

## Consequences

- No driver change. The work is one daemon, one `PROTECTED` entry, a command, a
  guide in `doc/lib/`, a builder help topic and a contract for the document.
- **Four small additions to ADR 0018**, made there when this is built:
  - `Rep.spend(who, measure, n, opts)`: take `n` only if there is enough, and
    answer yes or no. Grace needs it.
  - `decay.toward` may be `"max"` or `"min"` as well as a number, so a pool
    refills to its top.
  - An act may carry `tags`, a list of opaque words, so a tenet can match a
    kind of act (war, healing) and not only one act id.
  - An `act` event that lib daemons may subscribe to, so the faith daemon
    hears every act without the game calling it twice.
- Needs a lexlegis law with a model of followers over follow and leave
  against the relations (clique rule, opposed beats allied, neutral refused,
  `max_gods`, a config change that releases no one), echo (gains only, one
  hop), boons by band and wrath, wrath entry and exit, abandonment, ranks
  (order, a giver of too low a rank, suspension and return, leaving removes
  it), rites (checked at the start, paid at the end, interrupted for free),
  avatars (one live, cooldown), restore with held changes, flush, a failed
  save, logout and shutdown. Mutation tests prove it, as for `EncounterLaw`.
  Laws and mutation runs go through `scripts/capped` (`AGENTS.md`).
- It uses the merge-by-id helper and the `lode/kits/` folder of ADR 0018, and
  adds the folder `game/faith/gods/` (`doc/lib/layout.md` lists it) and the
  `god { }` constructor to the builder layer (ADR 0007).
- Religion is personal data of a character. Deleting a character deletes its
  `faith/` key.
- Metrics use fixed labels: `faith_follows`, `faith_leaves`,
  `faith_refused{reason}`, `faith_wrath{event}`, `faith_rites`,
  `faith_ordinations` and `faith_avatar_manifests`. Never a character name.
- Build order: reputation (0018), timed actions (0016), then faith. Pulses
  (0017) are not needed, because grace refills by lazy decay.

## Not decided here

- **Command names** (`/faith`, `/pray`, `/rite`) and how they sit with the
  other commands.
- **The skill that ordains.** Its name, its cost and who first holds it are for
  the skills work. Until then, staff grant ranks.
- **Influence over areas.** How it is earned, how it decays, who may write the
  world document, and what consecrated and defiled ground do.
- **Feast and fast days.** Tying rites, favor gains or bans to the calendar
  (ADR 0013) is likely and not designed.
- **Repeated wrath.** A curse that keeps acting while a follower stays in
  wrath needs either a game rule that checks `Faith.wrath` or a pulse (ADR
  0017). Lode only fires the entry and exit hooks.
- **An avatar's death.** Whether slaying one has a default consequence. Today
  only the dull hook runs.
- **Relations between pantheons** that disagree across three or more gods,
  beyond the rules above. `Faith.relations()` shows the result.
- **Conversion in a hurry.** Whether leaving one god and joining an opposed one
  should have a delay or a cost beyond what the config lists.
- **Gods that grant power to non-followers,** for example a one-off blessing
  at a shrine.
- **Several servers.** As for reputation: memory values are only right with
  one game loop in one process.
