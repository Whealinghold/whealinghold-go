# ADR 0015: Player stats and achievements

Status: proposed. Nothing is built. Owner: Andy.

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
- **Events in, not polling.** `std` and the combat kit emit events through
  hooks with dull defaults. The game's hooks call the daemon. `std` never
  counts anything.
- **One saved document for each character.** Key `stats/<character>`, not
  part of `player/<name>`. A separate key has its own flush and its own
  access rule, and a flush does not rewrite the inventory. The owner of the
  character is the character, not the account (ADR 0006). Account totals are
  a later view.
- **Only the daemon may touch `stats/`.** Add `stats/` to `PROTECTED` in
  `lode/master.lua`, owned by `lode/daemons/stats.lua`. Builder code reads
  copies through the daemon and cannot write, so a stat cannot be forged.
- **Memory first, flushed in batches.**
  - Counters live in memory. A changed character goes in a dirty set.
  - A timer flushes the dirty set (default 10 seconds, a setting). It also
    flushes at logout and in the `shutdown` apply.
  - A character's document is read when they enter the world. Adds that
    arrive before the read finishes are held and merged when it arrives, so
    nothing is lost and nothing is overwritten.
  - If `save_object` raises (a full queue) or the driver calls `save_failed`,
    the character stays dirty and is retried at the next tick, as
    `bugs.lua` does with its in-flight saves.
- **Achievements are data over counters.** The game lists them in
  `game/config/achievements.lua`: an id, a counter name and a threshold.
  The daemon checks them when a counter changes, awards each one once,
  stores the ids in the same document, and calls a hook. Anything more
  complex is game code in that hook.
- **Output is plain and short.** An award is one sentence. `/stats` uses
  `Text.pair` and `Text.list`, no tables of symbols, so it reads well aloud
  (`doc/lib/conventions.md`, accessibility checklist).
- **Not in the first version:** leaderboards, seasons or resets, and any
  stat that goes down.

## Consequences

- No driver change. Work is one daemon, one `PROTECTED` entry, a command, a
  guide in `doc/lib/`, and a contract for the saved document.
- The document has a `v` field. Lode still has no migration runner for its
  saved data (`doc/roadmap.md`), so the reader must accept older versions.
- Needs a lexlegis law with a model of counters over add, max, restore,
  flush, a failed save, a full queue, logout and shutdown, checked with
  mutation tests like `EncounterLaw`.
- Stats are personal data of a character. Deleting a character deletes its
  `stats/` key. No stat leaves the server.
- Operator time series ("damage per day") stay in the metrics efuns with no
  per-player label. They are not player stats.

## Not decided here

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
