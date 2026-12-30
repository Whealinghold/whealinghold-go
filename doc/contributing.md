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
- `just laws`: the lexlegis laws, random call sequences that must never break a
  rule. They live in `driver/laws/`; see `doc/driver/laws.md`.
- `just test-postgres`: the store tests and laws against a throwaway Postgres in
  Docker (capped CPU and memory). Needs Docker.
- `just vuln`: govulncheck.

## Git hooks

Run `just hooks` once per clone. It sets `core.hooksPath` to `.githooks`, so
`git push` runs the pre-push hook: gofmt, `go vet` and the strict
`golangci-lint`. Fix findings before you push. Use `git push --no-verify` only
on purpose and rarely (for example a push that only moves a docs branch while
the tools are broken), and say why in the pull request. CI runs the same checks.

## Commits

- Small, logical commits. Tests and laws pass before you commit.
- A subject line in the imperative ("Fix the throttle key bound"), then an
  optional body that says why.
- No attribution lines: no `Co-Authored-By` trailer for a tool, no "Generated
  with" line, no session links, in commits or pull request text.

## Codacy

CI sends the Go coverage of `go test` to Codacy (the `test` job in `.github/workflows/ci.yml`).
Setup, once per repository:

1. In Codacy, add the repository (this turns on its static analysis and the pull request checks).
2. Copy the repository's project token (Codacy: Settings, Integrations, Repository API tokens).
3. Add it to GitHub as the Actions secret `CODACY_PROJECT_TOKEN`.

Without the secret the step is skipped, so forks and fresh clones still pass. The coverage file
`coverage.out` is not committed.

## Docs

`doc/contracts/` is the source of truth; change the contract first, then the
code. See `doc/README.md`.

Read receipt: VUAJ4T6R
