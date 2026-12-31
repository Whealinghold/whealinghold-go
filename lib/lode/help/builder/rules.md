# Rules to know

- Room file names use `a-z`, `0-9`, `_`, `-` and `/`, at most 110 bytes. Other
  names still work, but the room's floor will not be saved.
- A destroyed object cannot be used again. If a hook keeps an object across
  calls, check it with `objectp(x)` first.
- Timers: use `call_out(self, "method", seconds)`. They stop by themselves
  when the object is destroyed.
- Your file's globals are your own. `string`, `table` and `math` are your
  copies. You cannot cancel timers that lib code set.
- Chat that starts with a command word (`i think so`, `get lost`) is a
  command. A line that starts with `'` is always chat.
- Logging out destroys what a player carries, bags and contents too, after
  saving the items that persist.
- You cannot save to the database directly, list keys, or clone the standard
  player, accounts, login or bug objects. The standard lib saves for you.
- A player's save name cannot be changed from a hook.
