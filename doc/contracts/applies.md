# Applies: functions the driver calls on the lib

The driver calls these on the **master object**: an instance of the program in
`game/master.lua` (the driver's `-master` flag; `master` when unset in code), created at startup with `create()` called. Each call runs on the
game loop goroutine, to completion, under a time limit (default 1s). An error or
timeout aborts that apply. The driver logs it and carries on.

All four are required. A missing apply is an error each time it is called.

| Apply | When |
|---|---|
| `connect(self, id)` | A client connected. `id` is the connection id. |
| `input(self, id, line)` | A client sent a line (no newline). |
| `disconnect(self, id)` | A client left, or the driver dropped it as too slow. The driver only reports it. What becomes of the character is lib policy (`doc/contracts/accounts.md`, link dead). |
| `heartbeat(self)` | Every heartbeat interval (2s today). |

```lua
function Master:input(id, line)
  send(id, "You said: " .. line .. "\n")
end
```

## Login objects

`connect` may return a table, the **login object** for that connection. The driver
then calls `obj:input(line)` and `obj:disconnect()` for that connection
instead of the master's `input` and `disconnect`. A master that returns nothing (or
anything but a table) keeps the plain behaviour above. The efun
`bind_connection(id, obj)` moves the connection to another object, and
`bind_connection(id, nil)` gives it back to the master. The binding is removed when
`disconnect` is delivered, even if that apply fails. The object's methods are looked
up each time, and an error in one aborts that apply like any other.

```lua
function Master:connect(id)
  return clone_object("lode/daemons/login"):begin(id)   -- begin returns the login object
end
```

## Optional applies

A missing optional apply is skipped silently.

| Apply | When |
|---|---|
| `save_failed(self, key, reason)` | A `save_object` write the driver had accepted failed in the database. `reason` is `"timeout"` or `"database error"`. The data is lost unless the lib saves again. The detail is in the driver log. |
| `shutdown(self, seconds_left)` | The driver is stopping. Called when the countdown starts and then every second, with the whole seconds left; the last call has `0` and the driver stops right after it. Warn players with `send`, and queue final saves with `save_object` in the `0` call: the driver finishes queued saves before it exits. Optional: a master without it just waits out the countdown. |
| `gmcp(self, id, pkg, data)` | A client sent a GMCP message, other than `Core.Supports.*` (the driver handles those). `pkg` is a valid package name, `data` is valid JSON text or `""`; decode it with `json_decode`. Never called before `connect`, or for a connection that is gone. Rate limited by the same bucket as input lines. See `doc/contracts/gmcp.md`. |
| `resize(self, id, width, height)` | A client that agreed to NAWS reported a new window size (both at least 1; at most 1000 columns and 500 rows). The driver coalesces a drag into a few calls (one per 200 ms at most) and each one pays a token of the input flood bucket. The size is also in `get_option(id, "width")` and `"height"`. Never called before `connect` (the first size is already readable there) or for a connection that is gone. |
| `mssp(self)` | The driver builds its MSSP status block (see `networking.md`) at start and then each minute, and asks for extra variables: return a table of name to string (numbers are accepted; other pairs are skipped). Read at most 256 pairs, then the driver keeps at most 32 in name order, with names cut to 64 bytes and values to 256. The driver's own names (`NAME`, `PLAYERS`, `UPTIME`, and `HOSTNAME`, `WEBSITE` when set) win over yours, and the control bytes MSSP uses are removed. It runs as an apply with the usual limits and has no connection; an error is only logged. |
| `lib_error(self, file, line, message, conn)` | A lib apply failed (an error, a timeout, a memory limit). `file` and `line` come from the Lua error (`"lode/std/player.lua"`, `12`); they are `""` and `0` when the error has no position, such as a timeout. `message` is cut to 1024 bytes. `conn` is the connection the apply was for, or `0` (heartbeat, call_out, store results). The lib can file a bug report or alert wizards. |
| `operator(self, args)` | Operator mode only (`wheal [flags] operator ARG...`): the driver starts the lib with **no listeners, no metrics page and no outbound HTTP or IdP**, calls this once and exits. `args` is an array of up to 16 strings of up to 200 bytes. Return a string to print, or call `operator_result(text, ok)` later (hashing is asynchronous). A run that gives no result in `-operator-timeout` (default 30s) exits 1. The result goes to standard output only, never to the log. One command per run. See `accounts.md`. The shipped master also answers `operator check`, the game check (`lib/lint.md`): no account is needed, and the run exits 1 when it finds a problem. |

`lib_error` runs as its own apply, after the failed one, under the same time limit. It
is never called for its own failure: an error inside it is only logged. It is
only called for an apply that failed, not for an error the lib caught itself. If the failed apply handled a `ReadSecret` line, the driver cannot
know whether the message holds that line, so `message` is a fixed text and `file` is
`""`. The line itself is never given to `lib_error`.

## Apply times

The driver times each master apply and each login-object or `call_out` method call.
The key is the lib file that defines the function and the function name, for example
`lode/daemons/login.lua:input`. The table keeps at most 256 keys; later ones are counted under
`(other)`. `-slow-apply DURATION` (or `SLOW_APPLY`; default `0`, off) logs a warning for
any apply at least that long. The totals (count, total time, slowest) are logged at
shutdown, and `applystats.Stats.Snapshot()` returns them for the metrics endpoint.

## Not decided yet

- A `create()` / `init()` convention for objects beyond `create`.
- `master-object.md` covers the optional `valid_*` hooks. They guard `save_object` and `restore_object`.

Read receipt: AQ2K6UQC
