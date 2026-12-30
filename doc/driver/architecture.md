# Driver architecture: threading model

## Principle

Many goroutines do I/O. Exactly one goroutine runs game logic. Channels connect
them. This keeps the LPC-driver property that lib code never needs locks.

## Separation of concerns

| Piece | Job | Must not |
|---|---|---|
| `cmd/wheal/main.go` | Wire and start everything: listener, events channel, context. Settings come from `internal/config` | Contain game logic |
| `server.Serve` | Accept TCP connections, start goroutines for them | Know what the game does |
| Reader and writer goroutines (in `server`), one pair per client | Translate between a socket and the game loop | Touch game state |
| `loop.Run` | Own the driver's state, route events to the lib, implement efuns | Touch sockets, block on I/O, or hold game rules |
| `vm` (`Runtime`, `Host`) | The boundary: applies in, efuns out. See `runtime.md` | Import the rest of the driver |
| The lib (`vm/fake` today) | Game rules | Touch sockets or driver internals |

```
client --bytes--> [reader] --Event--> events chan --> [game loop]
client <--bytes-- [writer] <--string-- conn.out chan <-- [game loop]
```

Two channels are the only crossing points between the network side and the game
side:

- `events`: network to loop ("something happened"): `Connect`, `Input`,
  `Disconnect`.
- `conn.out`: loop to network ("say this to the client").

Why:

- Socket reads and writes block. If the loop did them, one slow client would
  freeze every player. Blocking work lives in its own goroutines.
- Only the loop touches game state, so it needs no locks. The channels are the
  synchronization.
- The loop sees `Conn` and `Event` values, not TCP. We can add the telnet layer
  or the Lua runtime without rewriting game logic.

Package dependencies:

```
main --> config   (reads and checks every setting; config imports nothing else of the driver)
main --> server   (starts it)
main --> loop     (starts it)
main --> vm/fake  (chooses the lib implementation)
loop --> server   (imports the Conn and Event types only)
loop --> vm       (calls the lib through Runtime, implements Host)
loop --> render   (renders every send for the client's profile)
vm/luart --> render  (the escape efun; render is pure, no I/O)
vm/fake --> vm    (the lib only knows the vm interfaces)
server --> telnet  (the reader strips commands and reports capabilities)
loop --> telnet   (Caps type only, inside the Terminal event)
server -x-> loop  (never: server only sends into a channel it is given)
vm -x-> anything else in the driver
```

Keep it this way. A new feature that needs `server` to import `loop` means the
design is leaking.

Following one chat line: the client types a line, its reader sends
`Event{Input}`, the loop builds the reply and calls `Send` on each `Conn` (a
non-blocking put on `out`), and each writer writes its string to its socket.
Only the first and last steps can block.

## Goroutines

| Goroutine | Count | Job |
|---|---|---|
| Accept loop | 1 | `Accept()` connections, start a handler for each |
| Conn reader | 1 per connection | Block on the socket, send input events to the loop |
| Conn writer | 1 per connection | Read from the connection's `out` channel, write to the socket |
| Game loop | 1 | Own all game state. Run all lib code. |
| Store worker | 1 | Run the lib's saves and loads against the database, in order. Hand finished loads back to the loop on a channel. |
| LLM pool | `concurrency` (default 2) | Run `llm_complete` calls (`Host`-side `vm.LLMHost`) against the model gateway, off the loop. Admission (rates, budget) runs on the loop and is memory only. Results go back on the same channel as finished loads. Queued calls are dropped at shutdown and running ones cancelled, as for HTTP. |
| IdP flows | one per live sign-in, capped | Run `idp_begin`/`idp_wait`/`idp_password` (device-code polling, LDAP binds) off the loop through `driver/internal/idp`; results return on the loaded channel. Cancelled when the connection drops. `wheal operator ...` runs the lib once with no listeners. See `idp.md`. |
| Usage flusher | 1 (only with LLM on) | Write the daily LLM token totals to `driver_llm_usage` every second and on exit. `main` closes it before the store. |
| Work pool | 2 | Run slow jobs for the lib (`Host.Work`, for example password hashing) off the loop. Hand each result back on the same channel as finished loads. |

The Go runtime multiplexes goroutines onto OS threads. We do not write an
epoll loop.

```
reader(s) --events chan--> game loop --out chan--> writer(s)
                              ^
                        ticker (heartbeat, call_out)

game loop --jobs chan--> store worker --loaded chan--> game loop
game loop --work chan (64)--> work pool (2) --loaded chan--> game loop
game loop --llm chan--> LLM pool (N) --loaded chan--> game loop
```

The work pool is for CPU-heavy jobs the lib must not run on the loop. `Host.Work(run, done)`
puts the job on a queue of 64 and returns at once; a full queue returns the error
`busy` and `done` never runs. A worker calls `run` (a panic is recovered and
becomes an error result; the panic value is not kept, because the job may hold a
secret) and sends `done` with the result to the `loaded` channel, so `done` runs
on the loop as its own apply. `run` must not touch lib or driver state. The pool
starts with `loop.Run`. At shutdown the workers stop taking jobs (queued jobs are
dropped), a job already running finishes, its result is discarded, and `Run`
waits for the workers before it returns, so none outlives it.

## Rules

1. **Only the game loop touches objects, the script runtime, and driver state.**
   Connection goroutines never read or write them. Data crosses between
   goroutines as values on channels.
2. **The game loop is a `select`** over the events channel, the heartbeat
   ticker, a `call_out` timer, finished store loads and work results, and the
   shutdown context.
3. **The game loop never blocks on I/O.** It writes to a connection's `out`
   channel. That channel is buffered. When it is full, the driver disconnects
   the client. It must not wait.
4. **Every goroutine has an exit path.** The reader sends a `Disconnect` event
   when the socket closes. The loop (or the reader) closes `out`, which ends the
   writer. A goroutine blocked forever on a channel is a leak.
5. **Shutdown uses `context.Context`.** Pass one to the accept loop and the game
   loop. SIGINT calls `cancel()`. `Serve` waits for all connection goroutines
   before it returns (see Shutdown).
6. **Lib code has an execution limit.** One thread means an infinite loop in the
   lib freezes the game. The runtime enforces a time or instruction limit per
   call (the LPC "eval cost"). On limit, the driver aborts the call and logs it.
7. **Run tests and dev builds with `-race`.** A data race is a bug in rule 1.
8. **Log with `log/slog` and structured fields**, for example
   `slog.Info("connected", "remote", addr)`. Do not use `log.Printf`. Output
   goes to stdout or stderr. `LOG_FORMAT=json` selects JSON for production, where
   the platform ships it to an external service. A handler that sends logs over
   the network must be asynchronous (buffered channel, separate goroutine, drop
   and count when full), because logging from the game loop must never block on
   I/O (rule 3).

## Connections (`driver/internal/server`)

- `Conn` is the game loop's handle on a client. It holds no socket, only an
  `out` channel (buffer 64) and a `done` channel.
- `Conn.Send(s)` is non-blocking and returns false when `out` is full. The loop
  then drops the client (rule 3).
- `out` is never closed, so `Send` cannot panic. `Conn.Close()` closes `done`
  instead. It is idempotent and safe to call from any goroutine. The writer
  flushes what is already queued, then closes the socket.
- The loop calls `Close` when it handles a `Disconnect`, or when it drops a slow
  client. The reader calls it only on shutdown, when the loop may be gone.
  Closing earlier would lose output the loop queued for the last input lines.
- The reader sends events with `emit`, which also watches `ctx.Done()`, so it
  cannot block forever after the loop stops.
- The writer sets a write deadline on each write, so a stalled client cannot
  hold its goroutine forever.
- `Conn.Telnet()` says whether the client has sent a telnet command (the reader
  sets it; it is an atomic flag, safe from any goroutine). `Conn.IP()` is the
  peer address without the port.
- A `Limiter` (`-max-conn-per-ip`) counts open connections per address across
  all listeners. `ServeLimited` takes one; an over-limit connection is told why
  and closed before it gets an id or an event.
- Input flood control (`-input-rate` lines per second, `-input-burst`; defaults 10 and 30;
  rate 0 turns it off). `ServeFlood` gives each reader goroutine a token bucket. A line
  over the limit is dropped before the loop sees it; the first of a run gets a notice, and
  a client that drops 100 lines without pausing long enough to refill the bucket is told
  and closed (the loop then hears `Disconnect` as usual). The reader never blocks on
  this, and game state is not touched.
- A new `Connect` event is first offered to the runtime's optional `valid_connect(ip)`
  (`vm.ConnectGuard`). A refused `Conn` is told, closed and never entered in the
  loop's table, so its later `Input` and `Disconnect` events are ignored like those of
  any dropped client.
- Idle timeout (`-idle-timeout`, default 0, never): each client keeps the time of its
  last line. The heartbeat tick warns and then kicks clients past their limit, which the
  lib can change per client with `set_idle_timeout`. The check is in the loop, so it
  needs no timer per connection and the lib's `disconnect` runs as for any kick.
- The loop ignores `Input` and `Disconnect` events from a `Conn` it already
  dropped (dropped clients still produce a `Disconnect` when their socket
  closes).

## Heartbeat

The loop's `select` has a `time.Ticker` case. Each tick runs the heartbeat.
Right now the heartbeat only broadcasts `* tick N` to all clients. It is a
placeholder for calling the lib's `heart_beat` apply. The interval is a
parameter of `loop.Run` (2s in `main`, short in tests).

## call_out

The loop owns a `sched.Scheduler`: a min-heap of pending calls with no clock and
no goroutines of its own. Before each `select` the loop sets one `time.Timer` to
the earliest due time; when it fires, `runDue` pops the due calls and runs each
as an apply (same time limit, errors logged). The lib's `call_out` efun only
adds to the heap, so it never blocks. A call added while a round runs waits for
the next one. Calls owned by a connection are removed when it disconnects or is
dropped. The object and method name are held by a Go closure made in `luart`, so
`loop` and `sched` know nothing about Lua. The loop's owner cleanup is ready for
when objects are bound to connections; the lib's `call_out` passes no owner yet
and uses `remove_call_outs(obj)` instead. Behaviour is in `contracts/efuns.md`.

## Shutdown

0. The first SIGINT or SIGTERM closes `loop.Config.Stop`, which starts a countdown of
   `-shutdown-countdown` (default 10s; the `shutdown` efun starts the same one). The
   loop calls the optional `shutdown(seconds_left)` apply at the start and then every
   second. The loop never blocks: the countdown is a ticker in its `select`, and input,
   call_outs and new connections carry on. The efun only records the stop; the apply runs
   after the current apply ends, never inside it. After the call with `0`, `loop.Run`
   returns. A second signal cancels the root `context` at once and skips the rest of the
   countdown.
1. `main` cancels the root `context` after `loop.Run` returns, so nothing new is
   accepted. Saves the lib queued, including in the final `shutdown(0)`, stay in the
   store worker's queue.
2. `loop.Run` has returned. `Serve` closes the listener, which ends the accept loop.
3. Each reader is woken (the context sets an expired read deadline on its
   socket), calls `conn.Close()`, and waits for its writer.
4. Each writer flushes what is queued, closes the socket, and exits.
5. `Serve` waits (`sync.WaitGroup`) until every connection goroutine has exited,
   then returns.
6. `main` calls `saver.Close()`, which writes every queued save (each bounded by the
   store timeout, 5s), then closes the database and exits. Even a forced stop goes
   through this step, so no accepted save is lost.

The wait is bounded: a writer stuck on a dead client gives up after the 10s
write deadline. `TestShutdown` checks that `Serve` returns and the client sees
the socket close.

## Event types

Events sent to the game loop: `Connect`, `Input` (one line), `Disconnect`,
`Terminal` (negotiation learned the client's colour, UTF-8 or screen-reader
flags; see `networking.md`).
A `Kick` (the lib closing a connection) and a slow client both end the same way:
the loop deletes the client, closes the `Conn` (the writer flushes the queue
first, so the kick text arrives), and calls `Disconnect` on the lib once the
current apply returns. The `Disconnect` event the reader sends later is ignored.
`GMCP` (a message from the client) and `Resize` (NAWS: the client's window size
changed; `Event.W` and `H` hold the latest size). `Connect` also carries the size
known so far. The reader coalesces resizes: it stores the size on the `Conn` and
schedules at most one `Resize` event per 200 ms per connection, charged to the flood
bucket, so a window drag cannot flood the loop.
Planned: `Loaded` (a player load from the store finished, see `persistence.md`).
Add new types here before adding them in code.

## Open questions

- Buffer size of `out` and the exact policy when full (drop vs disconnect).
- Eval-cost limit values.

Read receipt: DZZXKG4E
