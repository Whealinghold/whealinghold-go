# AGENTS.md: Agent Reference

**Wheal** is the driver (`driver/`, Go). **Lode** is the standard lib (`lib/`, Lua). The driver
does mechanism and security. The lib does policy and content. `doc/documentation_index.md`
says which doc answers which question.

## Accessibility is a core concern

Making it easier, and possible, for authors to build games that screen-reader
players can play is a main goal of this project. It is not a late polish step.
Treat it as a requirement of every feature that sends text to a player:

- Design for the spoken text first. A map, a colour or a symbol is a second
  view of facts the text already gives.
- Speech cannot be glanced at twice, and it takes time to hear. Keep messages
  short, in a steady order, and never rely on timing a listener cannot meet.
- Follow the accessibility checklist in `doc/lib/conventions.md` and the
  output rules in `doc/driver/output.md` before you finish lib code.
- Make the accessible way the easy way for authors: defaults, helpers and
  tests that do the right thing, so authors do not have to remember it.
- A feature whose PRD or contract has a conflict between speed, looks and
  accessibility is a design question. Raise it. Do not settle it silently.

## Go or Lua

Code goes in Go (the driver) only if it is a pure function of plain data, a
security boundary, or too costly for the loop's execution limit. If it calls a
hook, touches objects or decides a rule of play, it stays in Lua (the lib).
Measure the Lua version before you move it. Every new efun is a contract that
each future VM must bind.

## Mandatory Documents

Read ALL of these, in full, before any task:

- `doc/documentation_index.md`
- `doc/driver/architecture.md`
- `doc/lib/conventions.md`

## Conditional Documents

Read each one in full before you start work in the area it names:

- `doc/contributing.md` before you run checks, push or commit
- `doc/contracts/efuns.md` before you add or change an efun, or write lib code that calls one
- `doc/contracts/applies.md` before you add or change an apply or the master object
- `doc/contracts/object-model.md` before you touch environment, inventory, `destruct` or saved objects
- `doc/driver/persistence.md` before you touch the store or saved keys

## Read receipts

The last line of every document listed above is `Read receipt: <TOKEN>`. The token is random and
changes (`just receipts-regen`), so you cannot know it without reading the file to its end.

Your **first reply** in a task must list a receipt for each mandatory document, and a later reply
must list one for each conditional document before you act in that area:

```
Receipts:
doc/documentation_index.md: <TOKEN>
doc/driver/architecture.md: <TOKEN>
doc/lib/conventions.md: <TOKEN>
```

Rules:
- Copy the token from the file you read in this session. Never from memory, a summary, or an earlier session.
- A document you cannot read is a hard failure. Say so. Do not invent a token.
- A reviewer or hook can check the list: `just receipts-check < reply.txt`.

## Hard Prohibitions

- No attribution lines in commits or pull requests: no `Co-Authored-By` trailer for a tool, no
  "Generated with" line, no session links.
- Never weaken `.golangci.yml`. Every `//nolint` names the linter and gives a reason.
- `doc/contracts/` is the source of truth. Change the contract first, then the code.
- Reports (findings, audits, summaries) go in chat, not in repo files.
- Never run a heavy command bare. The full `luart` tests, `go test -race ./...`,
  `just laws`, `just lint` and any mutation run can take every CPU core and all
  the RAM, and they have crashed the developer's machine. Run one at a time
  under a kernel cap with `scripts/capped <command>` (4 CPUs, 16G of RAM, no
  swap, and a lock so two never run at once; it skips itself when already
  capped, so the `just mutate-*` recipes, which call it, may be run inside it).
  A prompt that says "use fewer cores" is not a cap. Narrow with `-run` while
  you work, run the whole `luart` package once at the end, never in the
  background, and never from several agents or subagents at the same time.
  Run `gomu` only in a capped Docker container.

## Commands

- Run `just` to list every recipe.
- Lint: `just lint` · Tests: `go test -race ./...` · Laws: `just laws` · Lua check: `just lua-check`

## Documentation

Do not write temporary reports or any other document that is not intended
to be committed into the repository.
When you add new documentation you must update doc/documentation_index.md

Put each document where its reader looks for it:

- **In-game help** is for people using the game. It is markdown in
  `lib/lode/help/` and is shown by the `help` command (`doc/lib/texts.md`):
  - `player/`: for every player.
  - `builder/`: for builders, such as how to write rooms or draw a box.
  - `driver/`: for builders, about what the driver gives the lib (efuns,
    markup, limits).
  - A game's own help goes in `lib/game/help/`, never in `lode/`.
  - Add each new builder topic to `lib/lode/help/builder/index.md`.
- **Repo docs** are for people who work on Wheal and Lode. They go in `doc/`,
  in the folder that matches the subject: `contracts/` (driver and lib
  boundary), `driver/`, `lib/`, `adr/` (decisions). Index them in
  `doc/documentation_index.md` and `doc/README.md`.
- A new lib feature usually needs both: a short help topic that says how to use
  it, and a repo doc that holds the detail. The help topic ends with "See
  `doc/...`". Do not copy the detail into both.
Documentation is markdown, with lines of at most 80 characters
(see doc/contributing.md, "Docs").