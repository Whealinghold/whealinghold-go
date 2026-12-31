# Driver persistence

See ADR 0002 for the decision. This file holds the rules.

## What is stored

Game state lives in memory (see `architecture.md`). Only data that must survive
a restart is stored: players, mail, boards, and anything the lib explicitly
saves. Rooms, NPCs and items are rebuilt from lib source on boot.

## Contract with the lib

The lib calls `save_object(key, table)` and `restore_object(key, obj, "method")`
(see `contracts/efuns.md`). The driver turns the table into a JSON document and
passes it to the `Store`. The lib knows nothing about tables or SQL.

## Ownership: driver tables and lib tables

Two owners share one database. Each owns its tables and its migrations.

| Owner  | Table prefix | Holds | Example |
|--------|--------------|-------|---------|
| Driver | `driver_`    | Bookkeeping the lib must never touch | `driver_migrations`, `driver_llm_usage` |
| Lib    | `lib_`       | Game data saved through the efuns | `lib_objects(key, version, data, updated_at)` |

Rules:

1. The driver never reads or writes `lib_*` data except through the `Store`
   methods that serve `save_object` and `restore_object`.
2. The lib never sees SQL or table names. Today it has one table, `lib_objects`.
3. Each owner has its own migration track and its own version counter, so a
   driver upgrade and a lib upgrade do not depend on each other. The runner
   records both in `driver_migrations` (columns: `track`, `version`,
   `applied_at`). `track` is `driver` or `lib`.
4. Table names carry the prefix. We use prefixes, not database schemas,
   because SQLite has no schemas. `ATTACH DATABASE` gives qualified names, but
   it applies per connection (a pool needs a hook), and transactions across
   attached files are not atomic without WAL.
5. If we need per-role permissions in production (for example, a role that
   cannot read `driver_*`), we can move to Postgres schemas then. Only the
   `Store` implementation and the migrations change. The lib contract does not.

Lib-defined tables are out of scope. If builders need queries, we add a
lib-facing way to declare tables and update ADR 0002, which says the lib never
sees SQL.

## The generic object table

`lib_objects` holds one row per saved object:

```sql
CREATE TABLE lib_objects (
    key        TEXT PRIMARY KEY,
    data       TEXT NOT NULL,      -- JSON document
    updated_at TEXT NOT NULL       -- UTC, RFC 3339
);
```

The driver does not interpret `data`. The lib keeps its own data version inside
the document (for example a `version` field) and upgrades old data when it
restores it.

## Keys and values

A key is lower-case words of `a-z`, `0-9`, `_` and `-` joined by single `/`,
at most 128 bytes: `player/ann`, `board/news/12`. Upper case is refused so two
spellings can never be one key to a policy. This is what lets a hook match on a
prefix such as `player/` and trust it (`store.CheckKey`).

A value is one Lua table, saved as JSON, at most 1 MiB. A table with keys 1..n
is an array. Any other table is an object with string keys. Functions, tables
that contain themselves, nesting deeper than 16, and mixed or non-string keys
are errors. Numbers are doubles, as in Lua.

## Access control

Lib code, including builder code, can call `save_object` with any key. Without
a check, a wizard's object could overwrite `player/admin` and grant itself a
higher role. So the driver asks the master object first:

- `save_object` calls `valid_save(caller, key)`.
- `restore_object` calls `valid_restore(caller, key)`.

`caller` is the lib file of the code that called the efun, for example
`"lode/std/player.lua"`. The driver knows it because it names each file when it
loads it, and the lib has no `load()` to forge one. It looks past Go frames, so
`pcall(save_object, ...)` is still attributed to the code that wrote the
`pcall`. The key is checked with `store.CheckKey` before the hook runs, so the
hook only ever sees a well-formed key.

The hooks are optional. With no hook, the action is allowed. A hook that
returns anything but `true`, or fails, denies the action. See
`contracts/master-object.md`.

The standard lib protects `player/`, `state/`, `account/`, `identity/`, `name/` and
`audit/` this way (see `contracts/master-object.md`). The calendar adds `time/`,
owned by `lode/daemons/time.lua` (`lib/calendar.md`).

Roles and privilege levels are lib data, saved in `lib_objects` like any other
field. The driver stores no role table and knows no role names. A suggested lib
policy: an object may write only its own key, and only admins may write other
players' keys. The hook runs in the same apply as the efun, so the check is
synchronous and does not touch the database. Role changes should be logged with
`slog`.

## The `Store` interface

Lives in the driver, for example `driver/internal/store`. Small and
domain-shaped, not "run this SQL":

```go
type Store interface {
    Save(ctx context.Context, key string, data []byte) error
    Load(ctx context.Context, key string) ([]byte, error) // ErrNotFound if missing
    List(ctx context.Context, prefix string) ([]string, error) // sorted; ErrTooMany past 10000
    Close() error
}
```

Add typed methods (mail, boards, queries) only when a feature needs them.
Each method is one portable SQL statement or transaction.

## How the loop uses the store

`store.Worker` wraps a `Store` with one goroutine and a queue (1024 jobs).

- `save_object` queues the write and returns. If the queue is full it raises an
  error (`ErrBusy`) instead of blocking the loop. The lib can retry later. A
  write that fails in the database is logged with `slog`, and the worker tells the
  loop, which calls the master's optional `save_failed(key, reason)` apply. `reason`
  is `"timeout"` or `"database error"`; the detail stays in the log. A save refused
  at queue time raises an error in `save_object` instead.
- `list_objects(prefix, obj, "method")` queues a listing and is delivered the same
  way as a restore. It uses `LIKE ... ESCAPE`, so `_` in a prefix matches itself.
  The order is byte order on both backends: SQLite's default, and `COLLATE "C"` in
  the Postgres query (a database with a locale such as `en_US` would put `_` before
  `-`). `TestPostgresByteOrder` checks this on a database with an ICU locale.
- `restore_object(key, obj, "method")` queues a read. When it finishes, the
  worker puts the result on a channel the loop's `select` reads, and the loop
  runs `obj:method(key, data, err)` as an apply. The lib is never called from
  another goroutine.
- One goroutine runs jobs in queue order, so a load always sees the saves made
  before it. That is the only ordering the lib is promised. (If a Postgres
  backend needs more throughput, shard by key so each key still has one queue.)
- Shutdown: `main` calls `loop.Run`, and after it returns closes the worker,
  which finishes the queued saves, and only then closes the database.

## Rules

1. **Never write to the store from the game loop.** The loop copies the data to
   a plain value, then sends it to a saver goroutine over a channel. This
   follows architecture rule 3: the loop never blocks on I/O.
2. **Loads on login also stay off the loop.** Start the load in a goroutine and
   deliver the result back as an event (`Loaded`). Add that event to
   `architecture.md`.
3. **Every store call takes a `context.Context`** with a timeout.
4. **Writes are idempotent.** Use an upsert, so a retried save is safe.
5. **On shutdown, drain the saver channel** before closing the database.

## Writing SQL for both SQLite and Postgres

- **Placeholders differ.** SQLite accepts `?` and `$1`. Postgres (pgx) only
  accepts `$1`. Always write `$1, $2, ...`, which both accept.
- **Upsert:** use `INSERT ... ON CONFLICT (key) DO UPDATE SET ...`. Both
  support it.
- **Types:** use `TEXT`, `INTEGER`, `BIGINT`, and `TIMESTAMP`/`TEXT` for times.
  Avoid `AUTOINCREMENT`, `SERIAL` and `BOOLEAN` tricks, because they differ.
  Generate IDs in Go (UUID or ULID).
- **JSON:** store player data as a JSON document. Use `TEXT` in SQLite and
  `JSONB` in Postgres only if we need to query inside it. Otherwise use `TEXT`
  in both, and parse it in Go.
- **Transactions and isolation** differ. Do not rely on SQLite's single-writer
  behavior. SQLite also needs `PRAGMA journal_mode=WAL` and a busy timeout.
- **No vendor features** (arrays, `RETURNING` quirks, full-text search) outside
  the `Store` implementation, and then only with a test on each backend.

## Migrations

Versioned, forward-only, in `driver/internal/store/migrations/`, run by our own
small runner (ADR 0005). There are two tracks (see "Ownership"): `driver/` and
`lib/` under that directory. A file is `NNNN_name.sql` with statements separated
by `;`. Each file runs in one transaction with its record in
`driver_migrations`. The runner creates `driver_migrations` itself. The driver track
holds `0001_llm_usage.sql`: `driver_llm_usage(day, alias, calls, prompt_tokens,
completion_tokens, updated_at)`, one row per UTC day and LLM alias, written by
`(*SQL).AddUsage` (it adds to the row, so processes sharing a database sum up) and read
by `LoadUsage` at start (`doc/driver/llm.md`). It is not part of the `Store` interface:
the lib never sees it. Each migration must run on both backends.

## Open questions

- Postgres runs the store tests and `StorePostgresLaw` through `just test-postgres`
  (a throwaway Docker container). CI should run the same recipe.
- Whether to use `sqlc` to generate typed queries (it supports both engines but
  needs one query file per engine when SQL differs).
- Whether player data stays one JSON blob or is split into tables once we need
  queries (leaderboards, who-owns-what). That is also the point where the lib
  may need to declare its own tables.
- What the lib should do on `save_failed`: retry, tell the player, keep the object
  dirty. The driver does not retry. The lib's master only logs it today.

## Config

`-db` or `DATABASE_URL`, default `sqlite:whealinghold.db` (a file in the working
directory). A `postgres://user:pass@host/db` URL selects Postgres (driver `pgx`, pool
of 4). On Postgres, a session advisory lock makes two drivers that start together
run each migration once; SQLite has no such lock. The log line at startup shows a SQLite path. For any other scheme it
shows only the scheme, because a Postgres URL can hold a password.

Read receipt: FGP5P2XR
