# ADR 0015: Player stats and achievements

Status: proposed. Nothing is built. Owner: Andy.

Revised after the design review of ADRs 0015 to 0026.

## Context

We want to count what a character does (kills, damage dealt, damage healed,
rooms found) and to give achievements for it. The combat PRD
(`doc/prd/tactical-combat.md`) will produce many of these events.

The first question was whether this is a driver feature because it must be
saved. It is not. The lib already saves data through `save_object`,
`restore_object` and `list_objects` (`doc/driver/persistence.md`). The driver
does mechanism and security. The lib does policy and content. Counting kills
is content.

Facts we checked in the code:

- Every key family today belongs to one trusted file. `lode/master.lua` keeps
  a `PROTECTED` table (`account/`, `bug/`, `player/`, `time/`, `world/` and
  others). `valid_save`, `valid_restore` and `valid_list` refuse any other
  caller. A new family is one more entry.
- Every writer today is rare: login, a bug report, an admin action, or a
  floor change that waits 10 seconds before it is saved (`daemons/world.lua`).
  Stats would be the first writer that is hit many times a minute.
- `save_object` writes one whole document (at most 1 MiB) and the store
  queue holds 1024 jobs. When the queue is full, `save_object` raises an
  error.
- `Player:save()` writes the `player/<name>` document. It is saved on
  logout and by command, not on every event.
- `doc/lib/conventions.md` says `std` must not own quantities such as damage
  or level. So stats cannot live in `std`.

We did not measure the real write rate, and we have not tested how close the
queue gets under load.

## Decision

- **A lib daemon, no driver change.** An optional Lode daemon,
  `lode/daemons/stats.lua`, like `bugs.lua`. No new efun.
- **Counters are plain names the game picks.** A name is lower-case words of
  `a-z`, `0-9`, `_` and `-`, at most 32 characters, for example
  `damage_dealt`. A value is a number. The daemon never reads a name's
  meaning. Two games can count different things with no change to Lode.
- **Only two operations: add and max.** `add(who, name, n)` sums.
  `max(who, name, n)` keeps the best. Both can be applied in any order and
  merged, which makes the rest of this design safe. There is no `set` and no
  decrement in the first version.
- **Bad numbers are refused.** Both operations reject a value that is not a
  finite number or is below 0, and log once. A sum is clamped to 2^53. A
  character holds at most 256 counters. A new name past that is refused and
  logged, so the document stays far below 1 MiB.
- **Events in, from `after` hooks.** A counter is raised by an `after` hook
  of an ADR 0020 event (`living_damage`, `living_move`, ...). An `after` hook
  cannot change the outcome, so counting never does. There is no separate
  hook mechanism. `std` never counts anything.
- **One saved document for each character.** Key `stats/<character>`, not
  part of `player/<name>`. A separate key has its own flush and its own
  access rule, and a flush does not rewrite the inventory. The owner of the
  character is the character, not the account (ADR 0006). Account totals are
  a later view.
- **Only the family's own files may touch `stats/`.** Add `stats/` to
  `PROTECTED` in `lode/master.lua`. Today an entry names one owner file, and
  the caller is the nearest Lua file on the stack
  (`doc/contracts/master-object.md`). A character family has three callers
  (ADR 0027): the daemon, `lode/util/chardoc.lua`, which saves and restores,
  and `lode/daemons/characters.lua`, which deletes. So an entry may name a
  list of owner files:

      ["stats/"] = { "lode/daemons/stats.lua", "lode/util/chardoc.lua",
                     "lode/daemons/characters.lua" },

  The list is written in `master.lua` and never changes at run time.
  `doc/contracts/master-object.md` changes first. `valid_save`,
  `valid_restore`, `valid_list` and `valid_delete` (ADR 0030) accept only
  those files for the prefix. Builder code reads copies through the daemon
  and cannot write, so a stat cannot be forged.
- **Memory first, flushed in batches, by the shared helper.** The daemon
  uses `lode/util/chardoc.lua` (ADR 0027) and does not write its own loader.
  - Counters live in memory. A changed character goes in a dirty set.
  - The helper flushes the dirty set in slices of at most 20, with a
    self-rearming `call_out` (default every 10 seconds, a setting). It also
    flushes at logout and at shutdown.
  - A document is read when the character enters the world. Adds that
    arrive before the read ends are kept and merged. If the read returns an
    error or no data, the helper keeps the adds, retries the read, and never
    flushes before a read has succeeded. Held adds are bounded: a counter
    merges, and the 256-name limit holds.
  - A failed save (a full queue, or `save_failed`) leaves the character dirty
    and it is retried.
- **Achievements are data over counters.** The game lists them in
  `game/config/achievements.lua`: an id, a counter name and a threshold.
  The daemon checks them when a counter changes and awards each one once.
  Its own write stores the id in the same document, so no override can
  give an award twice or skip storing it. Then it sends the notice
  `stats_award` (`Events.notify`, ADR 0020) with `data = { who, id }`.
  No outside rule changes an award, so it is not an event kind. The game
  reacts with a subscriber, a file under `game/notices/stats_award/`.
  Anything more complex is game code in that file. A counter usually
  changes inside another event's `after` hook, so the notice is queued
  like a follow-up of that event (ADR 0020).
- **Output is plain and short.** An award is one sentence. `/stats` uses
  `Text.pair` and `Text.list`, no tables of symbols, so it reads well aloud
  (`doc/lib/conventions.md`, accessibility checklist).
- **Not in the first version:** leaderboards, seasons or resets, and any
  stat that goes down.

## Consequences

- No driver change. Work is one daemon, one `PROTECTED` entry, the
  `stats_award` notice, a command, a guide in `doc/lib/`, and a contract
  for the saved document. It adds no event kind.
- The document has a `v` field. Lode still has no migration runner for its
  saved data (`doc/roadmap.md`), so the reader must accept older versions.
- The daemon calls `Characters.register("stats/")` (ADR 0027). The flush
  timer is the helper's self-rearming `call_out`. `Master:save_failed` and
  `Master:shutdown` find `stats/` in the helper's registry, so the master
  needs no edit for them.
- Needs a lexlegis law with a model of counters over add, max, a bad value,
  the 256 limit, restore (ok, error, no data), flush, a failed save, a full
  queue, logout and shutdown, checked with mutation tests like
  `EncounterLaw`. Run through `scripts/capped`.
- Stats are personal data of a character. When a character is deleted,
  `Characters.forget` stops saves of `stats/<name>` and then calls
  `delete_object` on it (ADRs 0027 and 0030). The key is **deleted**. A new
  character with the same name finds no document and starts at zero. No stat
  leaves the server.
- Metrics: one name, `stats{event}`. The `event` values are `add`, `max`,
  `rejected`, `flush`, `flush_failed`, `award` and `read_failed`. No counter
  name, character or achievement is a label (ADR 0027).
- Operator time series ("damage per day") stay in the metrics efuns with no
  per-player label. They are not player stats.

## Not decided here

- **Which events count.** Kills and damage come from `living_damage` and
  `living_die` `after` hooks (ADR 0040, 0044).
- **Leaderboards.** `list_objects` returns only keys, at most 10000, with no
  sorting or sums. The likely answer is a small top-N document per counter,
  written at flush time. A driver-side aggregate is only worth discussing if
  that proves too slow.
- **Several servers.** Memory counters are only right with one game loop in
  one process. Atomic counters across servers would need a database
  feature.
- **Abuse.** Rate limits per counter, and farming a counter in a safe room.
- **Account totals** and how they follow a character that moves between
  accounts.
- **Flush interval and queue headroom.** Measure events per player per minute
  from real combat before fixing the interval.
- **The names of the commands** (`/stats`, `/achievements`).
