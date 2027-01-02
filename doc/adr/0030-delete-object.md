# ADR 0030: Deleting saved keys

Status: proposed. Nothing is built. Owner: Andy.

## Context

Several proposed systems save one document for each character: stats
(ADR 0015), reputation (ADR 0018), faith (ADR 0019) and known recipes
(ADR 0024). Each promises that deleting a character deletes its document. It
is a privacy promise, and the owner wants it kept in full.

The driver cannot keep it today. It has `save_object`, `restore_object` and
`list_objects`, and no delete. The accounts code says so: "keys cannot be
deleted", and it writes `{unlinked = true}` in place of a key it wants gone.
Overwriting a key with a marker removes the content but leaves the key. The
owner prefers **proper deletion**.

Facts we checked:

- `store.Worker` wraps a `Store` with one goroutine and a queue of 1024 jobs.
  One goroutine runs jobs in queue order, so a load always sees the saves made
  before it (`doc/driver/persistence.md`). A delete on the same queue keeps
  that guarantee.
- A `Store` has three backends: memory, SQLite and Postgres. A new method must
  work in all three, and `just test-postgres` exists for the last.
- `valid_save`, `valid_restore` and `valid_list` are master applies that
  decide which code may use which key prefix (`doc/contracts/applies.md`).
  `PROTECTED` in `lib/lode/master.lua` lists the prefixes that a builder file
  may not touch.
- The driver does mechanism and security. Which keys belong to a character is
  policy, and stays in the lib (ADR 0027 `Characters`).

## Decision

### The efun

    delete_object(key [, obj, "method"])

- It **queues a delete** of `key` and returns. It does not wait.
- It raises an error in the cases where `save_object` does: a key that is not
  a string or is too long, a queue that is full, and a `valid_delete` that
  refuses.
- **The optional callback** works as for `restore_object`: when the delete has
  run, the driver calls `obj:method(key, err)` in a later apply, with `err`
  `nil` on success and a string on failure (the shape of `restore_object`'s
  callback, without `data`). The object is checked when the call runs, as
  for the other callbacks. A system that must be sure the data is gone (a
  character deletion) uses it.
- **Deleting a key that does not exist is not an error.** The call is
  idempotent, so a retry after a crash is safe.
- It is **ordered with saves and loads** on the same queue. A save queued
  before the delete is deleted. A save queued **after** it makes the key again.
  The lib must not queue one (see below).
- A delete that is queued when the driver shuts down finishes before the
  database closes, as for saves.

### The master apply

    valid_delete(obj, key)   -- answers true or false

- It is called at queue time, as `valid_save` is. A refusal raises in
  `delete_object`.
- **The default rule is the rule of `valid_save`** for the same key: the
  files that may save a prefix may delete it, and nothing else may. A builder
  file cannot delete a protected family.
- **A prefix may have several owner files.** Today a `PROTECTED` entry names
  one file. For a character family it names a list, fixed in `master.lua`
  and never changed at run time: the family's daemon,
  `lode/util/chardoc.lua` and `lode/daemons/characters.lua` (ADR 0015 shows
  the form). So `Characters` may delete every character family because it
  is on each list, and the `valid_save` rule is unchanged.
  `doc/contracts/master-object.md` changes first.
- The master may add rules. It cannot widen the default for a protected
  prefix without a change to `PROTECTED`.

### The store

- `Store` gains `Delete(key string) error`. Memory, SQLite and Postgres each
  implement it. A missing key returns nil.
- `Worker` gains a delete job that runs in queue order. A failed delete is
  logged and reported to the callback, and it counts in the store's existing
  error metric (no new metric name, see ADR 0027 on the budget).
- **No soft delete.** The row is removed. The driver keeps no copy.

### What the lib does (ADR 0027)

- **The flow is ADR 0027's** ("Deleting"): `Characters.forget(name)` stops
  saves of the name, calls `delete_object` for every registered family, and
  waits for the callbacks. If one fails, it logs and retries. This ADR only
  adds the efun it needs. A character is marked deleted only after every
  delete has answered, and only then may a new character take the name.
- **A prerequisite: a character-delete flow.** `accounts.lua` has no way to
  delete a character today. The accounts contract
  (`doc/contracts/accounts.md`) gains one first, and that flow calls
  `Characters.forget`. **Decision for the owner.**
- **`forget` covers the keys outside the families too.** A character also
  has `player/<name>`, `name/<name>` and its preferences at
  `state/lode/util/prefstore/<name>` (`doc/lib/prefs.md`; the time zone of
  ADR 0037 is one of them). The accounts daemon deletes `name/<name>`,
  because it owns `name/`. `lode/daemons/characters.lua` is added, in
  `master.lua`, to the owner lists of `player/` and `state/`, so `forget`
  deletes the other two. This gives `Characters` the right to save those
  prefixes too. It is lib code that no builder can replace (ADR 0011).
  **Decision for the owner.**
- The `{deleted = stamp}` marker and the wording "cleared" of the first draft
  of ADR 0027 are dropped. A new character with the same name simply finds no
  document.
- The accounts daemon can use the same call for an unlinked identity, in
  place of the `{unlinked = true}` marker. That is a change in the lib, and it
  is not part of this ADR.

### What deleting does not cover

Deleting removes the key from the live store. It does not reach backups,
database exports, logs or copies an operator made. Those follow the operator's
own retention rules. The player-facing text says the data is **deleted from
the game**, not that no copy exists anywhere. The operator's guide
(`doc/driver/operations.md`) notes this.

## Consequences

- **A driver change.** The contract comes first: `doc/contracts/efuns.md` (the
  new efun), `doc/contracts/applies.md` (`valid_delete`) and
  `doc/driver/persistence.md` (the delete job and its order). Then the three
  backends, the worker, the efun and the master default.
- Needs tests at the driver level, not only a law: a store contract test that
  runs for memory, SQLite and Postgres (a present key, a missing key, a key
  after a delete and a new save); an order test (save, delete, save, load);
  a shutdown test with a queued delete; `valid_delete` refusing a protected
  prefix; a full queue; and the callback with and without an error. The
  existing store laws extend to include delete in their model.
- No new metric name. A failed delete uses the store's existing error count.
- The lib change is small, because ADR 0027 already routes every character
  family through one registry.
- **Security.** A delete is a strong action. Only code that may save a prefix
  may delete it. The accounts flow, not a player command, triggers a character
  deletion.

## Not decided here

- **A delete by prefix** (for example all keys of a character in one call).
  It is convenient and dangerous. `list_objects` plus `delete_object` does the
  job, and the registry already knows the families.
- **Deleting the account itself** and its identity keys. That is the accounts
  contract's, and it may reuse this efun.
- **Retention and backups.** An operator's policy, not the driver's.
- **An undo window** (a delay before deletion is final). It is a game or
  operator choice, built in the lib.
