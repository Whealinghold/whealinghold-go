# Runtime: the driver/lib boundary in code

Package `driver/internal/vm`. It is the only place where the driver and the lib
meet. Today the lib is a Go stand-in (`vm/fake`). Next it is Lua, run by
gopher-lua (ADR 0003). The rest of the driver does not change when that happens.

## The two interfaces

**`vm.Runtime`: applies (driver calls lib).**

| Apply | When |
|---|---|
| `Connect(id)` | A client connected |
| `Input(id, line)` | A client sent a line |
| `Disconnect(id)` | A client left, or the driver dropped it |
| `Heartbeat()` | Every heartbeat interval |

**`vm.Host`: efuns (lib calls driver).** See `vm/vm.go` for the full list. New efuns
are added to `Host` and documented in `contracts/efuns.md`. Some efuns need an optional interface the Host may also implement: `vm.HTTPHost` for `http_request`, `vm.LLMHost` for `llm_complete` and `vm.DecideHost` for `decide` (a Host without them makes the call deliver `"disabled"`).

`vm.Factory` builds a `Runtime` given a `Host`. `main` passes the factory to
`loop.Run`, so `main` is the only place that picks the implementation.

## Rules

1. **`vm` imports nothing else from the driver.** It uses its own types
   (`ConnID`), never `server.Conn`. The lib never sees a socket.
2. **Applies and efuns run on the game loop goroutine.** One apply at a time, each
   to completion (architecture, rule 1).
3. **A lib error does not crash the driver.** An apply returns an error. The loop
   logs it and carries on.
4. **Efuns never call back into the lib.** `Send` only queues. When a slow client
   is dropped during an apply, the loop notifies the lib with `Disconnect`
   *after* that apply returns, so the lib is never re-entered from inside its own
   call.
   The exceptions run inside the same apply, under its time limit: a `valid_*`
   hook (`contracts/master-object.md`), which may not save, restore, clone,
   destruct or move; and the object applies `create()` and `remove()`, which
   `clone_object`, `get_object` and `destruct` call (`contracts/object-model.md`).
   Both nest at most 16 deep. `move_object` runs no apply at all.
5. **Efuns do not block.** They follow architecture rule 3. `save_object` and
   `restore_object` only queue work for the store worker. Password hashing runs on
   the `Host.Work` pool (2 workers, queue 64) and its result comes back as its own
   apply. `read_secret`, `hash_password` and `check_password` start background
   work, so a `valid_*` hook may not call them (the same `inHook` flag as for
   save and restore).
6. **The lib keeps its own state about players** (who is connected, names). The
   loop only maps `ConnID` to sockets.

## The Lua runtime (`vm/luart`)

- `luart.Factory(luart.Config{LibDir, Timeout})` is what `main` passes to the
  loop. At startup it opens the lib directory (`os.Root`, so file access cannot
  leave it), opens only the safe Lua libraries, registers the efuns
  (`contracts/efuns.md`), and creates the master object from the program named by `Config.Master` (`-master`, default `game/master`).
- An apply calls a method on the master object under a context timeout
  (`SetContext`, default 1s). Lua errors, timeouts and Go panics come back as
  errors.
- Objects and programs: `doc/lib/conventions.md`. Reload: `update(path)` or
  `Runtime.Reload(path)`.
- Connections: `Connect` calls the master's `connect`; if it returns a table, that
  connection is bound to it. `Input` and `Disconnect` go to the bound object, else
  to the master. `bind_connection` changes the binding. `luart.Config` also has
  `Argon2` (hash cost, zero means the OWASP minimum) and `Now` (the clock for
  `time()`), so tests can use cheap hashes and a fixed time.
- The object model (`contracts/object-model.md`, ADR 0010). `objects` in
  `origins.go` is the registry: program path, maker file, serial and place of each
  object (its container and contents, in Go), keyed by weak pointer. The handle
  the lib holds is the object table itself. A container holds its contents strongly
  and an object links to its container weakly, so an unreferenced container is
  garbage collected with what it holds; blueprints are strong. A clone with no
  pending call_out that nothing holds leaves the live count
  (`-max-objects`, soft). `-max-contents` caps one container, depth is 16.
  Liveness is the registry flag, never the metatable. `destruct` runs `remove()`
  (errors tolerated), then tears down in Go and leaves a tombstone. call_outs are
  indexed by object in luart (`sched` keeps its connection owner). `callMethod` is
  the one place callbacks for a dead object are dropped.
- Per-file globals: if the master has `prelude(self, path)`, it returns a plain
  table `L` for each program file (not for the master program, nested loads from
  `prelude`, or when absent). The file runs with an environment of its own: reads
  fall through `L` and then the shared globals; writes stay in the file. Closures
  inherit it. `L` must have no metatable.
- Optional runtime interfaces: `vm.ConnectGuard` (`valid_connect`, asked by the loop
  before `Connect`; no hook allows, an error or a non-true answer refuses), `vm.SaveFailer` (`save_failed`), `vm.GMCPReceiver` (`gmcp`) and `vm.ErrorReporter`
  (`lib_error`, called by the loop after a failed apply; its own error is only logged).
  `vm.Shutdowner` (`shutdown`, called by the loop each second of a countdown).
  `luart.Config.Stats` (`applystats.Stats`) times applies by lib file and function.
- The runtime is closed when the loop stops (it implements `io.Closer`).
- Limits: the time limit is per apply and wall-clock, not an instruction count.
  The operator sets it with `-timeout` or `APPLY_TIMEOUT` (default 1s, between 10ms
  and 1m). It covers every entry into the lib, `call_out` calls included. A spinning
  loop (`while`, `repeat`, recursion, a loop that catches errors with `pcall`)
  is stopped and the apply returns a deadline error; the driver logs it and
  carries on, and objects keep working. The Lua data stack is bounded, so
  infinite recursion fails fast. Memory is limited per apply: a
  watcher checks heap growth every 5 ms and ends the apply with "lib code used too
  much memory" once it passes `-memory` (default 256 MiB, `APPLY_MEMORY`), and
  `string.rep` refuses a result that large up front. The limit is soft (a single
  allocation cannot be interrupted). A second limit, `-heap` (default 1024 MiB,
  `HEAP_LIMIT`), covers the whole heap, so data that applies keep in globals adds up
  to a stop too: while the heap is over it, every apply that runs longer than one poll
  fails with "the heap is over its limit" until the lib is fixed or the driver
  restarted.
  `TestSandboxAndLimits` and `TestTimeLimitVariants` cover the time limit; `TestMemoryLimit` and `TestHeapLimit` cover memory.
