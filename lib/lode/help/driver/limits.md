# Limits you can hit

The driver runs all lib code on one thread, so it guards it.

- **Time.** Each call into your code has a time limit, 1 second by default.
  A call that runs longer is stopped and logged. Do slow work with `call_out`,
  or spread it over several calls.
- **Memory.** A lib call that grows the heap past the limit is aborted.
- **Objects.** There is a cap on live objects, on what one container holds,
  and on how deep containers nest (16). `move_object` returns `false` and a
  reason when you hit one.
- **Timers.** At most 256 pending `call_out`s on one object.
- **Saves.** A saved value is at most 1 MiB. Keys use `a-z`, `0-9`, `_`, `-`
  and `/`. An object cannot be saved as a value: save its path or id.
- **Text files.** `read_text` reads `.txt` and `.md` files up to 64 KiB.

An error in one call is logged with the file and line. It does not stop the
game or other players. The operator sets the exact numbers, so ask them if
you need a bigger one.

See `doc/driver/runtime.md` and `doc/contracts/efuns.md`.
