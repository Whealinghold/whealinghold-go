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
| `TelnetSplitLaw` | What the telnet reader makes of a byte stream (data, replies, GMCP messages, window sizes, charset and MSSP results, caps) is the same wherever the network cuts it. |
| `MCCPLaw` | (in `driver/internal/server`) For any mix of writes, with the MCCP2 start sequence queued at any point, the client sees exactly what an uncompressed connection would deliver: plain bytes before the start, the same bytes out of the zlib stream after it (readable after every write), and a cleanly finished stream after close. |
| `ChatLaw` | The real `lib/` in the real Lua runtime matches a simple model of a chat room: exactly what each client was sent, across connects, chat (with markup escaped), disconnects and heartbeats. |
| `AccountsLaw`, `AccountsRanksLaw`, `AccountsOneLaw` | The real `lib/std/accounts.lua`, `std/login.lua` and `master.lua` in the real Lua runtime (in-memory store, fake clock, cheap argon2) match a model of accounts. Each action is a whole client script: register, log in (repeated wrong passwords, lockouts, forced change after a reset, elevated-role re-check), play, chat, leave, `/reset`, wait. Checked: a wrong or locked login never gets in; lockouts follow `max_failures` and `lockout_seconds`; only the first account's first character gets the first-account role; a typed password is never sent to a client or stored (only hashes; a temporary password goes once to the admin); a character has one connection (takeover closes the old one, `Disconnect` runs once); a takeover announces neither "joined" nor "left", and any other enter or leave (including a `/reset` kick) announces it to everyone playing; a client that goes quiet mid-login stays until `login_timeout`, is then kicked with `Disconnect` once, and holds no name;  `/reset` obeys permission, rank, rate limit and kicks the target; abandoned registrations free their name; a builder file cannot save, read or list `account/`, `identity/`, `name/`, `audit/`. The second law uses a config where every character may `/reset`, to test equal and higher ranks. The third uses `multiplay = "one"`: a second character of a playing account is refused with the lib's message and the connection closes, while a takeover of the same character still works. A `relogin` action aims at online characters so takeovers and refusals are common; each test fails if it never saw one. |
| `AccountsLockLaw` | The real accounts lib with `staff_lockout` cycling over `"normal"`, `"off"` and `"address"`, one per run. A staff account, a player and an unknown name are attacked and logged in to from three addresses, and an admin uses `/lock` and `/unlock`. Checked against a model of the documented rules: an account an admin locked never logs in (the right password gets the lock message) until unlocked; in `"address"` mode the owner from another address gets in; in `"off"` mode a staff name is not refused because of its own failures, and a wrong password still looks locked; `"normal"` follows the ordinary lockout; a failure never reveals a lock; the lock flag in the store equals the model; no typed password is sent or stored. |
| `HTTPPolicyLaw` | The outbound HTTP policy equals a plain model, for random URLs (host case, trailing dot, wildcard and apex, port, scheme, credentials) and random IPv4, IPv6 and IPv4-mapped addresses: a URL is allowed exactly when a listed rule fits its host, port and scheme; an address is refused exactly when it is in a blocked class and not listed by the operator. Nothing blocked gets through and nothing listed is refused. Pure policy (no sockets): the dial-time check, rebinding and redirects are in the `httpx` tests. |
| `StoreMemoryLaw`, `StoreSQLiteLaw` | Through the store worker, any mix of saves and loads behaves like a map: a load sees the saves queued before it, a key never saved is not found, keys do not disturb each other, and a listing is exactly the sorted keys with that prefix. Same law on each backend. |
| `ProtectionLaw` | A tiny lib with the `player/` policy of `lib/master.lua`, and two files (the player file and a builder's) trying saves and loads on random keys. Only the allowed saves, loads and listings happen, the builder never changes or reads a `player/` key, and the lib's replies match the model. |
| `KeyLaw` | `store.CheckKey` accepts exactly the keys the documented grammar allows, for any mix of pieces glued together. |
| `ClientAutoLaw`, `ClientHintLaw`, `ClientIgnoreLaw` | Drive the game loop with no sockets: connect, terminal changes, `/set`, text, GMCP from the client, `gmcp()`, disconnect, across three clients. Every client gets exactly the bytes its own model says (colour, UTF-8, reader mode, subscriptions) and `get_option` agrees. One law per reader policy. |
| `ProtoLaw` | (in `driver/internal/loop`, no sockets) Connects (raw, telnet, EOR), window sizes, terminal changes, `prompt` and `send`, GMCP from the client, events for unknown or gone clients, across three clients. `get_option` width and height equal the last size the loop was given (0 if none); a `prompt` is the rendered text plus `IAC EOR` if the client agreed to EOR, else `IAC GA` if it speaks telnet, else nothing, and `send` never carries a marker; the lib hears a client's GMCP in order, only between `Connect` and `Disconnect`, never `Core.Supports.*`, never a bad package name or bad JSON; resize and GMCP for a client the loop does not know change nothing. |
| `ProtoMSSPLaw` | (in `driver/internal/loop`, loopback sockets, no loop) Whatever the lib's `mssp` apply returns (names that clash with the driver's in any case, empty names, bytes 0x00, 0x01, 0x02, 0xFF, 5000-byte values, up to 120 pairs), a client that sends `DO MSSP` gets one well-formed `IAC SB MSSP ... IAC SE` of at most 4100 bytes, with no 0x00 or 0xFF inside, no empty or malformed pair, the driver's `NAME`, `WEBSITE`, `PLAYERS` and `UPTIME` once each with the driver's values, and at most 32 lib pairs of at most 64 + 256 bytes. |
| `ProtoFloodLaw` | (in `driver/internal/server`, loopback socket, tiny refill rate) A client sends any mix of GMCP frames, lines and window sizes (out of range, with 0xFF bytes). The loop gets `Connect` first, each kind in the order sent, no line or GMCP after `Disconnect`, at most the burst of events in all (resizes pay a token too), and every `Resize` is 1..1000 by 1..500. |
| `SecretLaw` | Drive the loop with no sockets: connects (telnet or not), lines, `ReadSecret`, `Kick`, disconnects. A line taken by `ReadSecret` goes to its callback and never to `Runtime.Input`; echo is on whenever no secret is pending (and a non-telnet client never gets an echo byte); `Disconnect` runs exactly once per connection, even after a kick. |
| `FloodLaw` | Whatever the arrival pattern, the per-connection input bucket lets through at most its burst plus what the rate refills over the elapsed time. |
| `ApplyStatsLaw` | However many distinct keys are recorded, the apply-time table holds at most 256 plus `(other)`, no apply is lost (counts and total time add up), and a key that fits keeps exact figures. |
| `ErrReportLaw` | However many records of any level are logged, logging never blocks, only error-level ones reach the tracker, and each is either delivered or counted as dropped. |
| `ShutdownLaw` | Run the real loop with the real Lua runtime and fake clients: connects, lines, saves, call_outs, disconnects, `valid_shutdown` changes, then signals, `shutdown` efun calls (allowed, denied or erroring hook) and a forced second stop. The shutdown apply runs only for an accepted stop (an unprivileged efun call never starts one), falls strictly from the requested time to a final 0 and never restarts; each connected client hears the applies it was connected for; `Run` returns after the countdown, at once on force, while input is still answered; every queued save is in the store once the worker closes; no goroutine outlives `Run`. Real time: the countdown ticks each second. |
| `LimiterLaw` | With `-max-conn-per-ip` 3, `Acquire` says yes exactly when the address has a free slot, a refused one takes no slot, a `Release` frees exactly one, and addresses do not disturb each other. (A plain test covers max 0 or less meaning no limit. The IPv4-in-IPv6 folding is in the unexported `peerIP`, not covered.) |
| `SecretHashLaw` | `Verify(Hash(p))` is true, any other password is false, malformed or out-of-bounds PHC strings (huge or zero m, t, p, bad salt or key, junk) give `ErrBadHash` and never panic, `rehash` is true exactly when the stored cost is below the current one, and `Random(n)` is `2n` lower-case hex digits for n in 8..64, an error outside, and never repeats. |
| `MetricsLaw` | Whatever counters are bumped and apply keys recorded (quotes, backslashes, newlines), the `/metrics` text parses, counter series never go down between scrapes, counters show what was added, and labels stay at one name (`apply`) and at most `MaxKeys`+1 values. |
| `BanLaw` | With a `valid_connect` hook (true allows; false, nil or an error refuses, even `true` plus an error), random connects from several addresses with changing hook answers, lines, GMCP and disconnects: a refused client is told why and closed, and never causes `Connect`, `Input` or `Disconnect`; an allowed one behaves as with no hook; `Disconnect` runs exactly once per admitted client. |
| `IdleLaw` | On a virtual clock (`sweepIdle` with a chosen time), with random input, time jumps, `set_idle_timeout` (0 off, 10s to 24h, else an error) and `read_secret` waits: a client is warned at most once per quiet spell and only inside the warning window, dropped (and always dropped) only once its limit has passed with no input, input restarts the clock, a limit of 0 is never warned or dropped, a pending secret changes nothing, and a dropped client gets `Disconnect` exactly once. |

The client laws live in `driver/internal/loop/client_law_test.go`, because they
need the loop's private state. They use `server.NewConn` and `Conn.Take`, which
make a connection with no socket.

Each law was checked by breaking the code on purpose: dropping the parser state
between reads, removing `escape` from the lib, letting negotiation override a
player's `/set colour`, and matching GMCP packages without their parents. Each
failed with a short sequence.

Not a law, but covered by plain tests with real sockets (`server/slow_test.go`,
`loop/slow_test.go`; the 10 s ones skip under `-short`): the 10 s write deadline,
the goroutines of a stalled client ending, a client whose queue fills being
dropped with one `Disconnect` while another client is still served, `Kick`
text flushed to a slow reader, shutdown with a stalled client, and the 250 ms
negotiation hold. Not covered: a client that reads just fast enough to keep each
write under the deadline (see networking.md). The laws for accounts do not model `multiplay = "any"`, a reset landing in the middle of
another client's login, or real argon2 cost; the luart tests cover some of these.

## Writing one

- One struct per law, with `Given`, `Actions` and `Check`. Name it `...Law`.
- Keep a model of the expected state in the struct and compare in `Check`.
- Use `gen.Choice` with a function for ids that depend on state, and sort the list.
- Give raw bytes names (see `pieces`), so reports are readable.
- Lua runs cost a setup each; lower `Runs()` for such laws.
