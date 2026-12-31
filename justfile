# Settings in a .env file become environment variables for every recipe.
set dotenv-load

# Running `just` with no target lists the recipes below.
[private]
default:
    @just --list

# Start the driver on :4000 (LIB_DIR and LOG_FORMAT override the defaults)
serve:
    go run ./driver/cmd/wheal

# Start the driver with plain telnet on :4000 and telnet over TLS on :4443 (self-signed dev cert in .dev-cert/)
serve-tls:
    #!/usr/bin/env bash
    set -euo pipefail
    [ -f .dev-cert/cert.pem ] || { mkdir -p .dev-cert && openssl req -x509 -newkey ec -pkeyopt ec_paramgen_curve:prime256v1 -nodes -keyout .dev-cert/key.pem -out .dev-cert/cert.pem -days 30 -subj /CN=localhost -addext subjectAltName=DNS:localhost,IP:127.0.0.1; }
    go run ./driver/cmd/wheal -tls-addr :4443 -tls-cert .dev-cert/cert.pem -tls-key .dev-cert/key.pem

# Run the lexlegis laws (random call sequences that must never break a rule)
laws:
    go test -count=1 ./driver/laws/...

# Run the store tests and laws against a throwaway Postgres in Docker (capped CPU and memory)
test-postgres:
    #!/usr/bin/env bash
    set -euo pipefail
    name=whealinghold-pg-recipe
    docker rm -f $name >/dev/null 2>&1 || true
    docker run -d --rm --name $name --cpus=2 --memory=1g -e POSTGRES_PASSWORD=test -p 127.0.0.1:55433:5432 postgres:17-alpine >/dev/null
    trap 'docker rm -f $name >/dev/null' EXIT
    until docker exec $name pg_isready -U postgres -h 127.0.0.1 >/dev/null 2>&1; do sleep 0.5; done
    TEST_POSTGRES_URL='postgres://postgres:test@127.0.0.1:55433/postgres?sslmode=disable' \
        go test -race -count=1 ./driver/internal/store ./driver/laws

# Strict lint (config in .golangci.yml); the pre-push hook runs the same
lint:
    gofmt -l driver | (! grep .)
    go vet ./...
    golangci-lint run ./...

# Scan dependencies and the standard library for known vulnerabilities (go install golang.org/x/vuln/cmd/govulncheck@v1.11.0)
vuln:
    govulncheck ./...

# Turn on the git hooks in .githooks (pre-push runs the strict lint). Run once per clone
hooks:
    git config core.hooksPath .githooks

# Break the encounter clock on purpose, one change at a time: the law must fail for each (minutes)
mutate-encounter:
    ENCOUNTER_MUTATE=1 go test -count=1 -timeout 30m -run TestEncounterMutants ./driver/internal/vm/luart/

# Syntax and whitespace check of every lib/*.lua file, and that the efun stubs match the driver (lib/stubs)
lua-check:
    go test -count=1 -run 'TestLuaCheck|TestEfunStubs' ./driver/internal/vm/luart

# New random read-receipt tokens in every doc listed in AGENTS.md
receipts-regen:
    scripts/receipts.sh regen

# Check "path: TOKEN" lines on stdin against the docs, e.g. `just receipts-check < reply.txt`
receipts-check:
    scripts/receipts.sh check
