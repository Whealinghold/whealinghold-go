# Laws (lexlegis)

A law is a rule that must always hold. [lexlegis](https://github.com/quodlex/lexlegis-go)
runs many random sequences of calls and checks the rule after each one. When a
rule breaks it shrinks the sequence and prints a seed that repeats it. **A pass
is not proof**, only that the search found no failure.

Run them with `just laws`. They also run in plain `go test ./...`.

## Where they live, and why not `laws/`

lexlegis expects laws under `./laws` at the module root, and its `go tool
lexlegis` command only looks there. Our packages are `driver/internal/...`, and
Go forbids importing those from the root. So the laws live in `driver/laws/`
and run with `go test`. We lose the command's exit codes and its check for
duplicate law names. If that matters in CI, expose what the laws need through a
small non-internal package, then move them.

The module depends on an unreleased version (a pseudo-version of `main`).

## The laws

| Law | Rule |
|---|---|
| `TelnetSplitLaw` | What the telnet reader makes of a byte stream (data, replies, GMCP messages, caps) is the same wherever the network cuts it. |
| `ChatLaw` | The real `lib/` in the real Lua runtime matches a simple model of a chat room: exactly what each client was sent, across connects, chat (with markup escaped), disconnects and heartbeats. |
| `StoreMemoryLaw`, `StoreSQLiteLaw` | Through the store worker, any mix of saves and loads behaves like a map: a load sees the saves queued before it, a key never saved is not found, keys do not disturb each other, and a listing is exactly the sorted keys with that prefix. Same law on each backend. |
| `ProtectionLaw` | A tiny lib with the `player/` policy of `lib/master.lua`, and two files (the player file and a builder's) trying saves and loads on random keys. Only the allowed saves, loads and listings happen, the builder never changes or reads a `player/` key, and the lib's replies match the model. |
| `KeyLaw` | `store.CheckKey` accepts exactly the keys the documented grammar allows, for any mix of pieces glued together. |
| `ClientAutoLaw`, `ClientHintLaw`, `ClientIgnoreLaw` | Drive the game loop with no sockets: connect, terminal changes, `/set`, text, GMCP from the client, `gmcp()`, disconnect, across three clients. Every client gets exactly the bytes its own model says (colour, UTF-8, reader mode, subscriptions) and `get_option` agrees. One law per reader policy. |
| `SecretLaw` | Drive the loop with no sockets: connects (telnet or not), lines, `ReadSecret`, `Kick`, disconnects. A line taken by `ReadSecret` goes to its callback and never to `Runtime.Input`; echo is on whenever no secret is pending (and a non-telnet client never gets an echo byte); `Disconnect` runs exactly once per connection, even after a kick. |
| `FloodLaw` | Whatever the arrival pattern, the per-connection input bucket lets through at most its burst plus what the rate refills over the elapsed time. |
| `ApplyStatsLaw` | However many distinct keys are recorded, the apply-time table holds at most 256 plus `(other)`, no apply is lost (counts and total time add up), and a key that fits keeps exact figures. |
| `ErrReportLaw` | However many records of any level are logged, logging never blocks, only error-level ones reach the tracker, and each is either delivered or counted as dropped. |

The client laws live in `driver/internal/loop/client_law_test.go`, because they
need the loop's private state. They use `server.NewConn` and `Conn.Take`, which
make a connection with no socket.

Each law was checked by breaking the code on purpose: dropping the parser state
between reads, removing `escape` from the lib, letting negotiation override a
player's `/set colour`, and matching GMCP packages without their parents. Each
failed with a short sequence.

Not covered yet: slow clients being dropped, and the 250 ms negotiation hold
(both need real sockets or a clock).

## Writing one

- One struct per law, with `Given`, `Actions` and `Check`. Name it `...Law`.
- Keep a model of the expected state in the struct and compare in `Check`.
- Use `gen.Choice` with a function for ids that depend on state, and sort the list.
- Give raw bytes names (see `pieces`), so reports are readable.
- Lua runs cost a setup each; lower `Runs()` for such laws.
