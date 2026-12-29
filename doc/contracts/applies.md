# Applies: functions the driver calls on the lib

The driver calls these on the **master object**: an instance of the program in
`master.lua`, created at startup with `create()` called. Each call runs on the
game loop goroutine, to completion, under a time limit (default 1s). An error or
timeout aborts that apply. The driver logs it and carries on.

All four are required. A missing apply is an error each time it is called.

| Apply | When |
|---|---|
| `connect(self, id)` | A client connected. `id` is the connection id. |
| `input(self, id, line)` | A client sent a line (no newline). |
| `disconnect(self, id)` | A client left, or the driver dropped it as too slow. |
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
  return clone_object("std/login"):begin(id)   -- begin returns the login object
end
```

## Optional applies

A missing optional apply is skipped silently.

| Apply | When |
|---|---|
| `save_failed(self, key, reason)` | A `save_object` write the driver had accepted failed in the database. `reason` is `"timeout"` or `"database error"`. The data is lost unless the lib saves again. The detail is in the driver log. |
| `shutdown(self, seconds_left)` | The driver is stopping. Called when the countdown starts and then every second, with the whole seconds left; the last call has `0` and the driver stops right after it. Warn players with `send`, and queue final saves with `save_object` in the `0` call: the driver finishes queued saves before it exits. Optional: a master without it just waits out the countdown. |
| `lib_error(self, file, line, message, conn)` | A lib apply failed (an error, a timeout, a memory limit). `file` and `line` come from the Lua error (`"std/player.lua"`, `12`); they are `""` and `0` when the error has no position, such as a timeout. `message` is cut to 1024 bytes. `conn` is the connection the apply was for, or `0` (heartbeat, call_out, store results). The lib can file a bug report or alert wizards. |

`lib_error` runs as its own apply, after the failed one, under the same time limit. It
is never called for its own failure: an error inside it is only logged. It is
only called for an apply that failed, not for an error the lib caught itself. If the failed apply handled a `ReadSecret` line, the driver cannot
know whether the message holds that line, so `message` is a fixed text and `file` is
`""`. The line itself is never given to `lib_error`.

## Apply times

The driver times each master apply and each login-object or `call_out` method call.
The key is the lib file that defines the function and the function name, for example
`std/login.lua:input`. The table keeps at most 256 keys; later ones are counted under
`(other)`. `-slow-apply DURATION` (or `SLOW_APPLY`; default `0`, off) logs a warning for
any apply at least that long. The totals (count, total time, slowest) are logged at
shutdown, and `applystats.Stats.Snapshot()` returns them for the metrics endpoint.

## Not decided yet

- A `create()` / `init()` convention for objects beyond `create`.
- `master-object.md` covers the optional `valid_*` hooks. They guard `save_object` and `restore_object`.
