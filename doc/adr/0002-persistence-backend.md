# ADR 0002: Persistence uses a SQL database (SQLite in dev, Postgres in prod)

Status: accepted

## Context

Player data and other long-lived state must survive restarts. We considered
files and a database. We want SQL features (queries, transactions) and we want
to run Postgres in production. SQLite is the simplest option for development
and tests.

## Decision

- Persistence goes through a `Store` interface in the driver. The lib never sees
  SQL. It uses the `save_object` / `restore_object` efuns.
- Backends: SQLite for dev and tests, Postgres for production. Both are used
  through Go's `database/sql`.
- Drivers: `modernc.org/sqlite` (pure Go, no cgo) and `pgx` (`pgx/v5/stdlib`).
- Schema changes are versioned migrations. Each migration must run on both
  backends.
- The SQL we write must be portable. See `doc/driver/persistence.md` for the
  rules.
- CI runs the store tests against both SQLite and Postgres.

## Consequences

- More setup than files: schema, migrations, two drivers.
- The portability rules limit us to the SQL both databases share. We give up
  vendor-specific features unless we hide them behind the `Store` interface.
- The lib's contract does not change if we change backend later.
- Postgres in CI needs a container (for example, `testcontainers-go` or a
  service in the CI config).
