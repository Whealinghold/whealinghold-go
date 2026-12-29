# ADR 0005: Our own small migration runner

Status: accepted

## Context

ADR 0002 says schema changes are versioned migrations that run on SQLite and
Postgres. `doc/driver/persistence.md` also splits tables into a driver track
and a lib track, each with its own version counter. `goose` and
`golang-migrate` are the usual tools. They add a dependency and a version table
of their own. We would run one instance per track and tell each to use its own
table.

## Decision

We write a runner of about 60 lines in `driver/internal/store/sql.go`.

- Files are `migrations/<track>/NNNN_name.sql`, embedded in the binary.
- It keeps one table, `driver_migrations(track, version, applied_at)`, and
  applies each file whose number is above the track's highest, in order.
- A file runs in one transaction with its record. Statements are split on `;`.
- It is forward-only. There are no down migrations.

## Consequences

- No new dependency, and the two tracks are built in.
- We own the code. It has tests, but no features beyond this (no checksum of
  applied files, a Postgres advisory lock covers two drivers started at once; SQLite has none).
- The `;` split means a migration cannot contain a `;` inside a string or a
  function body. If one needs it, we switch to a library then.
- If we later need those features, we can move to `goose` and keep the same file
  layout.
