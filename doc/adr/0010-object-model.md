# ADR 0010: The driver owns identity and containment, the lib owns everything else

Status: accepted, and largely built: the object registry with tombstones,
`get_object`, `objectp`, `destruct` with `valid_destruct`, the caps and the
per-file `prelude(path)` (`driver/internal/vm/luart/objmodel.go`,
`lib/lode/master.lua`). Details are in `contracts/object-model.md`, whose
own status line still says "not built".

## Context

Rooms, items and NPCs need environment and inventory, a lifetime (`destruct`), exits, and a way
to save and rebuild what changes. ADR 0003 left "handles the driver can invalidate" to this
decision. ADR 0007 wants builder files to be data. We compared three designs: a minimal
LPC-like one, one that put safety and persistence first, and one that put builder ergonomics
first.

## Decision

- **Handle = the object table.** The driver keeps a registry record per object and invalidates
  a handle with a dead flag, a cleared table and a tombstone metatable. Not userdata: that
  would break `self.field`, traits and `toJSON`. This replaces the word "handles" in ADR 0003.
- **The driver keeps environment and inventory in Go**, so the lib cannot forge them. Moves are
  atomic and run no Lua. The driver calls no `init` or move applies. Veto and notification are
  lib code around `move_object`.
- **`destruct` is total and ordered**: `valid_destruct`, then `remove()` (errors tolerated), then
  pure-Go teardown (contents spill to the environment, call_outs and bindings go, the table
  is wiped). Pending `call_out` calls are indexed by object in luart, so cleanup is O(its own).
- **`get_object` returns the one blueprint** of a program. `load_object` keeps returning the
  class. We leave LPC's meaning of `load_object` on purpose.
- **The driver saves no object graph.** Rooms and NPCs come from source. The lib saves mutable
  state as one document per container (`world/room/<path>`, and `inv` inside `player/<name>`),
  never saves a room before its restore finished, and keeps unrebuildable entries in `lost`.
- **Builder files** are `return room { ... }`, run in a per-file environment supplied by an optional
  master `prelude(path)`. This also ends the shared global table.
- **Caps** on live objects, contents, depth and call_outs, with readable errors.

## Rejected

- Userdata handles (slow, break the lib's idioms).
- A driver `init` fan-out like LPC (O(n) per move, needs `this_player` and `add_action`).
- Deferred driver notifications and a driver `valid_move` hook (more machinery than the first slice
  needs; the lib wrapper does the same job).
- Giving the scheduler object owners (mixes two ID spaces, and `RemoveOwner` scans everything).
- Rolling back clones of an aborted apply, heap watermarks and `save_objects` (deferred, not
  refused).

## Consequences

- `origins.go` becomes a registry. `call_out`, `remove_call_outs` and `bind_connection` need real
  objects, so some tests that pass plain tables change.
- A contained object is held strongly, so an abandoned one leaks until destruct. The soft object
  cap and `-heap` are the backstops.
- A crash between two saves can duplicate an item, never lose it. We say so rather than hide it.
- Players hold dead handles loudly: a cached destructed object raises on use.
