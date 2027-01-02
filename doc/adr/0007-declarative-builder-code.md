# ADR 0007: Builder code is declarative and close to boilerplate

Status: accepted as a direction, and its core is built: the master's
`prelude(path)` gives each builder file its own environment with
`room { }`, `item { }`, `npc { }`, `area { }` and `command { }`
(`lib/lode/master.lua`, `lode/std/prelude.lua`), with checked fields in
`lode/std/schema.lua`.
Other kinds of thing are added by later ADRs.

## Context

Builders write the lib's content. We expect them to range from experienced MUD
builders to newcomers, so the code they see should be as small and as uniform as
we can make it. The lib language is Lua (ADR 0003). We also considered giving
builders LPC syntax or a Python-like syntax (compiled to Lua, or run on another
engine), and chose to stay with plain Lua. The syntax builders see is a separate
decision from the runtime, so a front end can be added later without changing the
runtime.

## Decision

- **Builders describe things; they do not program them.** A builder's file is
  mainly a table of data that the standard lib (`lib/lode/std/`) turns into a
  working object. Code appears only where a thing behaves in a way data
  cannot express, as an optional function in the same table.
- **No ceremony in builder files.** No class setup, no `setmetatable`, no
  `load_object` of the standard classes, no `return` of a hand-built table. The
  shape is "a file returns one call that names what kind of thing it is".
- **Settings follow the same shape.** Lib configuration (for example
  `lib/lode/defaults/accounts.lua`, which `game/config/accounts.lua`
  overrides) is a table with defaults, not code.
- **The standard lib owns the machinery.** Traits, persistence, key protection
  and object wiring live in `lib/lode/std/`. Builders get them through fields
  in the table, not by calling them.
- **Mistakes must be readable.** The standard lib checks what builders give it and
  fails with the file, the field and a suggestion. Short code is only pleasant if
  its errors are clear.

## What this does not decide

Which kinds of thing exist, which fields each has, and what rooms, items and NPCs
can do. That is the object model (`doc/contracts/object-model.md`, ADR 0010).
Nothing here limits it.

## Consequences

- The driver may need to give each lib file a standard set of names already in
  scope, so builder files do not load them by hand. If it does, each file gets its
  own environment, so one file cannot change another's globals. This is a change
  to how `luart` loads files and is decided when it is built.
- The standard lib grows a validation layer and a few builder functions.
- Stack traces pass through those builder functions. Error messages must name the
  builder's file and field.
- A builder who needs more can still write ordinary Lua in the optional functions,
  or override a method with a trait.
- Adding a different syntax for builders later (LPC or Python-like, compiled to
  Lua) stays possible. It would sit in front of the same runtime.
