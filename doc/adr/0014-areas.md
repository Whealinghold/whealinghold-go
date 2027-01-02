# ADR 0014: Areas

Status: built. Guide and format: `doc/lib/areas.md`.
Builder help: `lib/lode/help/builder/areas.md`.

## Context

In LPC libs each area has one place, a `.h` file with functions such as
`query_world()` and `query_coder()`, where it says what it is. `std` has no
such place. Rooms are files under `game/domains/<area>/`, and nothing records
which area a room belongs to. The calendar (ADR 0013) needs to know which
world a room is in, and other features will want the same.

## Decision

- **An area is a `std` concept with an optional file.** The file is
  `game/domains/<area>/area.lua`. It returns `area { ... }` with the fields
  `name`, `world`, `owner`, `clock` and `game`. It is declarative, like
  `room { }` (ADR 0007), and checked with did-you-mean errors. `Area:name()`,
  `:world()`, `:owner()`, `:clock()` and `:game()` are the `query_*`
  functions.
- **The area of a room is the directory after `domains/`.** A directory with
  no `area.lua` is still an area, with defaults. Nothing that exists breaks,
  and a one-world site needs no file.
- **`std` stores and never interprets.** `world` and `owner` are opaque
  strings. `owner` is a label, not a permission: who may build where stays
  with the role system. `game` is opaque plain data for the game lib, copied
  on read.
- **The area is the extension point.** Weather, naming and build rights may
  later read the area. They are separate decisions.
- **Why a separate ADR.** The area is general. The calendar is its first user.

## Consequences

- One new class, `lode/std/area.lua`, one constructor, and `Room:area()`.
- A broken `area.lua` logs once and the default area is used, so one bad file
  does not break a room.
- A game that wants real functions on an area subclasses it from `game/std/`,
  as for other classes.
- ADR 0038 adds a `reset` field (seconds, or `"never"`). It is the one
  field that `std` reads, and it is a number of seconds, not a game quantity.
- **Amendment (ADR 0051): `cover`.** An area may set `cover`, a default list
  of hiding spots for its rooms. `std` reads it only to merge it under a
  room's own list. It is a list of names and whole numbers for one feature,
  not a game rule.

## Not decided here

- What else is derived from an area, and nested areas or regions. ADR 0018
  (proposed) asks for an optional `parent` field for reputation.
