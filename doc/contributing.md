# Working on Wheal

Run `just` to list every recipe.

## Run the driver

`just serve` starts it on :4000 (`LIB_DIR` and `LOG_FORMAT` override the
defaults). `just serve-tls` adds telnet over TLS on :4443 with a self-signed
dev cert. Connect with `telnet localhost 4000`.

## Checks

- `just lint`: gofmt, `go vet` and `golangci-lint` with the strict config in
  `.golangci.yml`. Do not weaken that file. Every `//nolint` names the linter
  and gives a reason.
- `go test -race ./...`: all tests. Driver and lib tests sit next to the code
  (for example `driver/internal/vm/luart/accounts_*_test.go` for the accounts lib).
- `just check-game`: loads every room, item, NPC, setting and command of
  `lib/game` (the example game while it is empty) and lists each problem
  (`doc/lib/lint.md`). Exit 1 when there is one.
- `just laws`: the lexlegis laws, random call sequences that must never break a
  rule. They live in `driver/laws/`; see `doc/driver/laws.md`.
- `just test-postgres`: the store tests and laws against a throwaway Postgres in
  Docker (capped CPU and memory). Needs Docker.
- `just vuln`: govulncheck.
- Heavy commands (the full `luart` tests, `go test -race ./...`, the
  `just mutate-*` recipes) can take every core and all the RAM. Run them one at
  a time as `scripts/capped <command>`, which holds a kernel cap of 4 CPUs and
  16G (`WHEAL_CPUS`, `WHEAL_MEM`) and a lock. The mutate recipes already do.
  `WHEAL_CAP=off` turns it off, for CI.

## Git hooks

Run `just hooks` once per clone. It sets `core.hooksPath` to `.githooks`, so
`git push` runs the pre-push hook: gofmt, `go vet` and the strict
`golangci-lint`. Fix findings before you push. Use `git push --no-verify` only
on purpose and rarely (for example a push that only moves a docs branch while
the tools are broken), and say why in the pull request. CI runs the same checks.

Codacy reviews every pull request through its GitHub app. A quality gate in
Codacy sets what counts as a failure, and the "Codacy Static Code Analysis"
status is a required check on `main`. The test job also sends the coverage
profile to Codacy when the repository secret `CODACY_PROJECT_TOKEN` is set.

## Commits

- Small, logical commits. Tests and laws pass before you commit.
- A subject line in the imperative ("Fix the throttle key bound"), then an
  optional body that says why.
- No attribution lines: no `Co-Authored-By` trailer for a tool, no "Generated
  with" line, no session links, in commits or pull request text.

## Docs

`doc/contracts/` is the source of truth; change the contract first, then the
code. See `doc/README.md`.

- Documents are markdown (`.md`). This includes the help topics in
  `lib/*/help/`.
- The longest line is 80 characters. Wrap prose at 80. A table row, a code
  block or a URL that cannot be split may go over.
- New and changed documents follow this. Older documents are wrapped when
  someone next edits them. A test checks the shipped help files.

Read receipt: VUNT5QU9
