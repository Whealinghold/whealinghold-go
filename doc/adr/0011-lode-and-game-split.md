# ADR 0011: Lode ships, the game owns its own tree

Status: accepted and built. The guide is `doc/lib/layout.md`.

## Context

The lib began as one tree: `std/`, `config/`, `world/` and a `master.lua` that held both the
driver contract and demo commands. A game built on it had to edit shipped files (its settings,
its master, its start room). Every upstream change then meant a merge by hand, and a mistake in
one of those merges could silently weaken a protection rule. We looked at Lima: it separates
`std/` (inheritables), `daemons/`, `cmds/`, `secure/` and `domains/`, but all in one tree, so a
game that changes the base cannot take upstream fixes without conflicts.

## Decision

- **Two top-level directories under `lib/`.** `lode/` is shipped: it is replaced as a whole on
  upgrade and a game never edits it. `game/` is the game's: an upgrade never touches it.
- **`lode/` is split by role:** `std/` (inheritables), `daemons/` (services: accounts, login,
  bugs, mail, llm, world, settings), `cmds/` (player commands), `util/` (text, json, config),
  `defaults/` (shipped settings), `examples/` (a demo area), `master.lua` and `version.lua`.
- **`game/` holds:** `master.lua`, `config/`, `std/`, `cmds/` and `domains/`.
- **The driver loads `game/master`** (`-master`, `MASTER`). That master inherits `lode/master`.
  The driver does not know about Lode: it only takes a master path.
- **Extension, not replacement.** A game extends by inheritance (its own classes inherit from
  `lode/std/...`), by registering commands (`Master:command`, `Cmd.add`), by setting config, and by
  overriding hooks on its master. A file under `game/` never shadows a file under `lode/`, and a
  game cannot replace a shipped command or verb.
- **Config is an overlay.** `lode/util/config.lua` returns `lode/defaults/<name>` with
  `game/config/<name>` laid over it, key by key. A broken game file stops the boot.
- **Trust follows the path.** The `valid_*` hooks and `object_maker` checks already name the
  file that may act. They now name `lode/...` files, and a `game/` file is never one of them.
- **A version contract.** `lode/version.lua` holds the version. A game master may set
  `requires_lode = "MAJOR.MINOR"`. The boot fails with a clear message unless the major number
  matches and the minor is at least that.

## Consequences

- Upgrading is replacing `lib/lode/`. Settings, master and content in `game/` carry over.
- Save-key families (`player/`, `account/`, `bug/`, `world/`, ...) stay as they were, so
  existing data keeps working. Lode owns those families. A game uses its own prefix, such as
  `game/`.
- Moving the master means the identity of the trusted maker is `lode/master.lua`. A game master
  that clones a protected program itself is refused. It must call the shipped path.
- Demo commands (`/map`, `/later`, `/save`, `/recall`, `/saved`) still live in `lode/master.lua`.
  Moving them out is left for later.
- The default `start` in `lode/defaults/world.lua` is still the example room, so a fresh checkout
  can be played. A real game sets `start` in `game/config/world.lua`.
- Not done: a stability list that marks which `lode` functions are public, and a migration
  runner for changes to Lode's saved data. Both are needed before the first breaking release.
