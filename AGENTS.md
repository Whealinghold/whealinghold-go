# AGENTS.md: Agent Reference

**Wheal** is the driver (`driver/`, Go). **Lode** is the standard lib (`lib/`, Lua). The driver
does mechanism and security. The lib does policy and content. `doc/documentation_index.md`
says which doc answers which question.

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

## Commands

- Run `just` to list every recipe.
- Lint: `just lint` · Tests: `go test -race ./...` · Laws: `just laws` · Lua check: `just lua-check`

## Documentation

Do not write temporary reports or any other document that is not intended
to be committed into the repository.
When you add new documentation you must update doc/documentation_index.md