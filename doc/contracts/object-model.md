# The object model

Status: designed, not built. Decision record: `adr/0010-object-model.md`. Builder guide:
`lib/objects.md`. This file is the source of truth for the driver and the lib. Change it first.

The driver does mechanism and security: identity, containment, lifetime, limits. The lib does
policy and content: names, exits, weight, who may enter, saving, respawn.

## Vocabulary

- **Program**: a lib file that returns a class table (`conventions.md`).
- **Object**: a table the driver made from a program with `clone_object` or `get_object`. The
  driver records it in a registry. A table that only looks like an object (a forged
  `setmetatable({}, Class)`, or a class table) is not an object.
- **Blueprint**: the one object of a program that `get_object(path)` makes. Rooms and services
  are blueprints. Items and NPCs are clones.
- **Handle**: the object table itself. Fields stay plain (`self.name`), so traits, `toJSON` and
  existing lib code keep working. The driver invalidates a handle by marking the registry
  record dead, clearing the table and giving it a tombstone metatable. Liveness never depends
  on the metatable.
- **Environment**: the object that holds this one, or `nil`. **Inventory**: the objects it holds,
  in arrival order. The driver keeps both in Go. Lib code cannot write them.

## Lifetime

- `clone_object` and `get_object` register the object, then run `create()`. If `create()` raises
  or times out, the object is unregistered and unlinked, the count is restored and the error
  propagates. No half-built object survives.
- An object is held strongly while it holds contents (a container holds what is in it), is a
  blueprint, or has a pending call_out. The link from an object up to its container is weak. An
  unreferenced container is garbage collected together with what it holds, and the live count
  drops (soft, see Limits; a collection may take several cycles for nested containers). Cost: a
  container that nothing else holds can vanish, and what Lua still holds then has no
  `environment`.
- `update(path)` is unchanged: the class table is patched in place. Blueprints and clones keep
  identity and contents. `create()` does not re-run. Rule for the lib: a program holds its
  definition (data and methods) in the class, an instance holds only runtime state. A builder's
  edit then shows at once. To rebuild a room from scratch: move players out, `destruct` it, then
  `get_object` it again.

## Efuns

New and changed efuns. `efuns.md` gets matching entries when the code lands.

| Efun | Behaviour |
|---|---|
| `load_object(path)`, `inherit(path)` | Unchanged. Return the class. (LPC returns an object here. We do not.) |
| `clone_object(path)` | As today, plus: `valid_clone`, the live-object cap, create nesting cap, rollback on `create()` failure. Cloning `master` after boot is refused. |
| `get_object(path)` | Loads the program, makes its one blueprint on first call (`create()` runs once), returns it. A failed load or `create()` caches nothing: the next call retries. A call for a path whose `create()` is still running raises `blueprint cycle: a -> b -> a`. |
| `find_object(path)` | The blueprint if loaded, else `nil`. Never loads. |
| `objectp(x)` | `true` only for a registered, live object. `false` for dead, forged, class and non-table values. Never raises. The one liveness test. |
| `destruct(obj)` | See Destruct. Returns `true`, or `false` if `obj` is dead, dying or not an object. Raises for the master and for a `valid_destruct` refusal. |
| `environment(obj)` | The container or `nil`. |
| `all_inventory(obj)` | A fresh array in arrival order. Changing it changes nothing, so destructing while iterating is safe. At most `max-contents` entries. |
| `move_object(obj, dest)` | See Move. |
| `object_name(obj)` | `"path"` for a blueprint, `"path#serial"` for a clone. For logs and messages. Never build a key from it. |
| `has_program(path)` | `true` if the program file exists in the lib root. Reveals nothing `load_object` would not. Used for exit checks. |
| `call_out`, `remove_call_outs`, `bind_connection` | `obj` must be a live object, or the call raises. |
| `save_object`, `gmcp` | Refuse any value that contains a registered object: `save_object: value at x.items[2] is an object; save its path or id`. |
| `object_path`, `object_maker` | Unchanged. They still work on a dead object, for logs. |

`move_object(obj, dest)`: `dest` may be `nil` (to nowhere). Checks run first and nothing changes
on failure.

- Raises for misuse: `obj` or `dest` not a live object (`dest` may be `nil`), `obj` is the master.
- Returns `false, reason` for a state failure: `"loop"` (`dest` is `obj` or inside `obj`),
  `"full"` (`dest` holds `max-contents`), `"deep"` (chain deeper than 16), `"dying"`.
- Moving to the current environment is a no-op that returns `true`.
- On success the link changes in Go, atomically, with `obj` appended to `dest`'s inventory. **No
  applies run.** The driver has no `init`, `enter` or veto hook. The lib wraps `move_object`
  (`lode/std/object.lua`, `Object:move`) and does vetoes and notifications in order. A timeout or an
  error in lib code can therefore never leave a half-made move.

## Destruct

`destruct(obj)` in this order:

1. Dead, dying or not an object: return `false`. The master: raise.
2. `valid_destruct(self, caller, obj)` on the master. No hook allows. `false`, `nil`, any other
   value or an error denies (fail closed) and raises. It runs as the other `valid_*` hooks do.
3. Mark `dying`. Call `obj:remove()` if it has one, in a protected call, inside the same apply and
   time limit. An error or timeout is logged and teardown continues, so a broken object stays
   destructible. Contents are still inside, so `remove` can move players out or save. While
   `dying`, `move_object` into `obj` returns `false, "dying"`.
4. Teardown, in Go, with no Lua calls, so nothing can fail half way:
   - move the remaining contents to `obj`'s environment (appended, not capped), or to nowhere if
     there is none. They are never destructed recursively;
   - unlink `obj` from its environment;
   - remove all its call_outs;
   - give back any connection bound to it (the same as `bind_connection(id, nil)`);
   - if it was a blueprint, forget it, so `get_object` makes a fresh one;
   - clear all its fields, set the tombstone metatable, mark it dead, decrement the live count.

The tombstone: reading or writing a field raises `destructed object lode/std/room#41`. `tostring`
gives `<destructed ...>`. `__metatable` is set, so `setmetatable` on it fails (gopher-lua honours
`__metatable`; verify in the first build). After `destruct(self)` a method must not touch `self`.
Lua cannot turn references into `nil` as LPC does: a cached dead handle fails loudly on use, and
`objectp` tests it.

Callbacks that arrive for a dead object (`restore_object`, `list_objects`, `hash_password`,
`http_request`, `read_secret`, call_out) are dropped with a debug log. This goes through the one
`callMethod` choke point.

## Hooks on the master (optional, see `master-object.md`)

| Hook | Asked by | Policy in the sample lib |
|---|---|---|
| `valid_clone(self, caller, path)` | `clone_object`, `get_object` | Protected programs (`lode/std/player`, `lode/daemons/accounts`, `lode/daemons/login`, `lode/daemons/bugs`, `lode/daemons/world`) only from the files that own them. Closes the route where a builder clones `lode/std/player` and calls its setup as admin. |
| `valid_destruct(self, caller, obj)` | `destruct` | Objects of a protected program only by `lode/master.lua`. Policy uses `object_path` and `object_maker`, which the driver records. It never uses the metatable. |

Both are fail-closed on a broken hook and must not clone, destruct, save or move inside the hook.
The limit already stated in `master-object.md` applies: the hook sees the nearest Lua file, so a
builder who calls a std function that clones or destructs narrowly is not stopped. Keep such
functions narrow.

## Applies on objects

| Apply | When |
|---|---|
| `create(self)` | At clone or blueprint creation, as today. Fresh defaults only. It runs before any restore. |
| `remove(self)` | Just before `destruct` tears down (see Destruct). Optional. |

Nothing else. No `init`, `enter`, `leave`, `reset` or `heart_beat` from the driver. Timers use
`call_out`, which is safe now because destruct removes pending calls. Applies run inside the
current apply, under its time limit, with a nesting depth cap of 16 (`apply nesting too deep`).
This amends rule 4 of `driver/runtime.md`: efuns still never call back into the lib through
`vm.Host`, but object applies (`create`, `remove`, the hooks) run synchronously in the caller's
apply.

## call_out cleanup

luart keeps `byObj map[*LTable]map[handle]struct{}` instead of scanning all pending calls.
`remove_call_outs(obj)` and destruct are O(that object's calls). The scheduler's `owner` is a
`ConnID` and stays one: do not reuse it for objects. A comment in the code says so, so the
roadmap line "the owner mechanism exists but is unused" is understood. Limits: 256 pending per
object, 100000 in all.

## Limits

Flags with these defaults. Every failure is a Lua error that names the cap.

| Limit | Default | Flag |
|---|---|---|
| Live objects | 100000, soft | `-max-objects` |
| Contents per container | 1024 | `-max-contents` |
| Containment depth | 16 | |
| `create`/`remove` nesting | 16 | |
| Pending call_outs per object | 256 | |

The object cap is soft because dropped clones leave the count only after a GC cleanup. At the cap
the driver forces one `runtime.GC()` and rechecks, at most once a second. If still over, the error
is `too many objects (100000); most are lode/std/item` and names the top paths from a per-path count.
`-heap` stays the hard bound. The per-apply time and memory limits bound spawn loops.

## Persistence and rebuild

The driver persists no object graph. Rooms, exits, NPCs and item definitions come from source.
Only mutable state is saved, by the lib, on top of `save_object`.

| Key | Owner file | Content |
|---|---|---|
| `player/<name>` | `lode/std/player.lua` | existing record, plus `v`, `loc` (room path), `inv` (nodes) and `brief` (true, false or nil: brief travel mode; nil means never chosen) and `tipped` (true once the `/brief` tip was shown), and `species` (a string, the species name; absent when none, see L18) |
| `world/room/<room path>` | `lode/daemons/world.lua` (new protected prefix `world/`) | `{v=1, items=[nodes], lost=[raw nodes]}` |
| `state/...` | `lode/std/persistent.lua` | unchanged: singleton state such as a door |

Node: `{p = program path, u = uid, s = state, c = [child nodes], w = [slot ids]}`. `s` is the item's
`save_state()` (plain data). `u` is `random_secret(8)`, set once when an item first persists. `w` is
optional: the slot ids the item is worn on, written only when the holder is a living thing (see L18).

Rules:

1. **A container is saved as one document**, built from its live contents at save time. An
   item that no longer exists is simply absent. There are no per-item delete records.
2. **Never save a room before its restore finished.** A room starts `ready = false` and sets
   `ready` in its `restore_object` callback when it arrives with no error (found or not found).
   `save` is a no-op while not ready. On a load error the room stays not ready, retries every 5
   seconds up to 5 times, and logs. Stored data is never touched.
3. **A drop into a room that is not ready is refused** ("You cannot put that down here right
   now."). Silently not persisting would lose the item later.
4. **A failed rebuild never deletes data.** A node whose program is gone (`has_program`), whose
   `create` or `load_state` fails, or whose `u` is already live is kept verbatim in `lost`
   (at most 50, logged once) and written back on every save. When the program returns, the
   next load rebuilds it.
5. **Crash window.** A transfer between a room and a player is two keys, not one transaction.
   Save the destination first, the source second: a crash can duplicate, never lose. `take`
   saves the player at once for this reason. A drop saves nothing: the player's last record
   still lists the item, and the floor's debounce follows. The `u`
   check at rebuild keeps the first copy and skips the second. Written down honestly: there is
   no cross-key transaction.
6. **Triggers** (lib policy): mark dirty when a persistent item enters or leaves, flush after 10
   seconds through a debounced `call_out`, and flush at once on player logout, on `remove()` of a
   loaded room, and in the master's `shutdown(0)` apply (the driver finishes queued saves). A
   hard kill loses at most the debounce window. Failure: `save_failed(key)` re-marks the room
   dirty and the world service retries with backoff.
7. **Caps** (lib): 200 persisted items per room, 200 carried per player, nesting 4, 4 KiB per
   item state. The 1 MiB `save_object` limit is the backstop.
8. **Which items persist:** those whose spec has `persist = true` and that were not spawned. NPCs,
   spawned items, call_outs and connections never persist. An item without `persist` is lost when
   its holder logs out. This is documented for builders.

Boot:

1. The master clones the services, then `get_object("lode/daemons/world")`. `world:boot()` calls
   `get_object` on `lode/defaults/world.lua`'s `start` (or the game's `game/config/world.lua`) and its `preload` list. There is no directory
   listing and no `list_objects` scan, so the 10000-key cap never applies and boot is O(preload).
2. A room's `create()` sets `ready = false`, spawns its NPCs from `spawn`, then calls
   `restore_object("world/room/<path>", self, "floor_restored")`. The callback rebuilds each
   node (`clone_object`, `load_state`, `move_object`), each in a protected call.
3. Other rooms load on first use of an exit, so boot cost is O(visited).
4. Player login: clone the player, `restore_object("player/<name>")`, rebuild `inv`, then
   `get_object(loc)` under `pcall`. If it fails: `start`, then `lode/std/void`, a plain room that
   cannot fail. A bad location never refuses a login. The fallback used is logged.

`world/` joins `PROTECTED` in `lode/master.lua`. `valid_list`'s overlap rule then also blocks `""`, `w`
and `wo`. Builder code never holds save rights: `lode/std/room.lua` calls the world service, which
derives the key from `object_path(room)`, never from an argument, and saves only what is
really in the room.

## Not in this contract (deferred)

- Driver `heart_beat`, `init`, `enter` and veto applies. Timers are lib `call_out` chains.
- A `valid_move` hook, a `valid_find` hook (enumeration gating), `objects_of`, a per-program
  clone cap, `clones()` pagination, a notification queue.
- Atomic multi-key `save_objects` and a `Store.SaveBatch`. Needs both backends.
- Heap watermarks with a `low_memory` apply, and roll-back of clones made by an aborted apply.
- `valid_bind` for `bind_connection` (known gap: code that knows a connection id can take it).
- Persistent call_outs, `data_version` and `upgrade` for saved items, post-`update` migration
  of instances.
- Doors, locks, containers that are closed, weight and capacity, light, combat, a command
  parser beyond `look`, `go`, `get`, `drop`. All lib work.
- Read-only copies of `string`, `table` and `math` per file, parse-error normalisation to
  `file:line: msg`, enforcing the program-path character set in the driver.
- DAP and a language server (roadmap).

## Required tests

Unit tests in `luart` (`-race`, temp lib dirs): singleton and `find_object`; `create` that raises
leaves no residue; `move_object` rejects self, a descendant, depth 17, a full container, dead,
forged and class tables and the master, and changes nothing; `all_inventory` is a copy in arrival
order; destruct (fields cleared, `setmetatable` blocked, `remove` once and tolerant of errors,
contents spill to the environment or to `nil`, call_outs removed and late ones dropped, bound
connection given back, double destruct, destruct inside `remove`, master refused); hooks absent,
false and erroring; `save_object` and `gmcp` refuse objects; caps; GC of dropped clones lowers
the count. Worn state (L18): a worn persistent item restores on the same slots; a bad or oversized
`w` is ignored and the item still restores; an item on a floor never gets `w`; `species` survives a
restart; a vanished species clears the worn flag and keeps the item; a node and a player record with
unknown extra keys still load.

Laws (lexlegis, listed in `driver/laws.md`):

- `ContainmentLaw`: random clone, destruct, move (nil, self, descendants), call_out and queries
  against a parent-map model. After each step, `environment` and `all_inventory` equal the model,
  each object is in at most one inventory, there are no cycles, a failed operation changes
  nothing, a dead object is in no inventory, has no call_outs and raises on use.
- `WorldPersistLaw`: real lib, in-memory store, fake clock, restart, fault injection. No item is
  lost, and an item is duplicated only after an injected crash between the two saves; no write
  to a `world/room/` key before that room's restore finished; a failed restore never overwrites
  the stored document; `lost` survives a re-save; players land in their room, or the start room
  when the room program is gone.
- `ProtectionLaw` extended: a builder file cannot save, restore or list `world/` or `player/`, or
  clone or destruct a protected program.
- A table test of builder-error messages (file and field named, never a panic).

## DECISIONS

Every open question, settled. Implementers follow these. Where the design was disputed, the
choice and the reason are given.

### DRIVER decisions (Go, `driver/internal/vm/luart`, `cmd/wheal`)

D1. **Handle = the object table**, not userdata. Reason: userdata would break `self.x`, traits
    and `toJSON`. Invalidation is registry flag plus tombstone. Every efun checks the registry,
    never the metatable.
D2. **The driver owns containment** in Go, next to the origin record. `origins.go` becomes the
    `objects` registry: `{serial, path, maker, env, inv, blueprint, dying, dead}`, keyed by weak
    pointer as today. Containment edges and blueprints are strong, an unplaced clone is weak.
    One `AddCleanup` decrements the live count exactly once.
D3. **`load_object` and `inherit` keep returning the class.** The new name for "the object" is
    `get_object`. A deliberate departure from LPC, because seven lib files use the current meaning.
D4. **No driver move applies, no `init`.** `move_object` relinks and returns. Reason: an `init`
    fan-out is O(n) per move, a driver `move` apply cannot let the lib order veto, link and
    notify, and a raising apply would strand a mover. Veto and notification are lib policy in
    `Object:move`.
D5. **`move_object` raises for misuse, returns `false, reason` for state failures** (`loop`, `full`,
    `deep`, `dying`). The lib turns reasons into messages without `pcall`.
D6. **Destruct is total.** `remove()` runs first and its failure is tolerated. Teardown is pure Go.
    Contents spill to the environment, never destructed recursively. The wipe is immediate, not
    deferred to the end of the apply, so a method must not use `self` after `destruct(self)`.
    Reason: simpler, and a mistake fails loudly.
D7. **Tombstone** `__index`, `__newindex`, `__tostring` and `__metatable`. Not relied on for
    security.
D8. **call_out ownership by object lives in luart** (`byObj` index), `sched` unchanged. `callMethod`
    drops calls to dead objects. `call_out`, `remove_call_outs` and `bind_connection` need a live
    object.
D9. **Hooks:** add `valid_clone` and `valid_destruct`, optional, fail closed, `inHook` rules as the
    other `valid_*`. `checkAccess` takes variadic arguments so a hook can receive an object.
D10. **Nested applies** run in the current apply's context and deadline. No nested `guard` (it
    would reset the deadline). A depth counter caps them at 16.
D11. **Caps:** `-max-objects` (soft, GC then recount), `-max-contents`, depth 16, 256 call_outs per
    object. New fields on `Config`. Per-program caps, a clone budget per apply and heap
    watermarks are deferred.
D12. **`toJSON` refuses registered objects** in `save_object` and `gmcp`.
D13. **Failed `get_object`/`clone_object` leaves nothing and caches nothing.** A broken room costs one
    timeout per attempt. The lib caches failure (L8), not the driver.
D14. **Per-file environment for the prelude.** Before `exec` runs a file, call the optional
    `master:prelude(path)`. Skip it for the master program (`Config.Master`), when there is no master yet, and while
    `prelude` itself runs (nested loads get none). It returns a plain table `L`, which the driver
    rejects if it has a metatable. The driver sets `setmetatable(L, {__index = _G})` and
    `env = setmetatable({}, {__index = L})`, then `SetFEnv` on the loaded function. Closures
    inherit it. A global written in a file stays in that file, so builders no longer share the
    global table. The driver also seals the environment: `_G` is the environment itself,
    `getfenv`/`setfenv` raise, `getmetatable` returns nil for the environment chain and for strings,
    and `string`, `table` and `math` are per-file copies. This is separable from the rest and can ship second. **Not verified:** that
    `SetFEnv` per file works under the sandbox. Spike it first.
D15. **`has_program(path)`** is added (a stat through `os.Root`).
D16. **ADR 0003's "handles the driver can invalidate"** is met by D1 and D7. ADR 0010 records it.
D17. **Docs the driver change must update with the code:** `efuns.md`, `applies.md`,
    `master-object.md` (two hooks), `runtime.md` rule 4, `lib/conventions.md` (the "not yet
    enforced" line), `driver/persistence.md` (the `world/` family), `driver/laws.md`,
    `driver/operations.md` (flags), `roadmap.md`.

### LIB decisions (Lua, `lib/`)

L1. **Classes:** `lode/std/object` (ids, short, long, `move`), `lode/std/room`, `lode/std/item`, `lode/std/living`,
    `lode/std/npc`, `lode/std/void`, `lode/daemons/world` (service), `lode/std/prelude` and `lode/std/schema` (builder layer),
    `lode/cmds/cmd` (look, go, get, drop only). `lode/std/player` becomes a `lode/std/living`. Traits and
    `lode/std/persistent` are unchanged.
L2. **`Object:move(dest)`** asks `dest:accept(self, from)` and the old environment's
    `release(self, to)` (both optional, `true` allows, anything else or an error denies with a
    reason capped at 200 bytes), calls `move_object`, then notifies in a protected call:
    `from:on_leave(self, to)`, `dest:on_enter(self, from)`, `self:on_moved(from, dest)`. A raising
    notification is logged and the move stays. Returns `true`, or `false, reason`.
L3. **Exits are data**: `exits = {north = "gate", up = {to = "../roof"}}`. A target is a path
    string, never a held handle. A bare name is a sibling of the room file, `../` works, a leading
    `/` is the lib root. The prelude closure knows the file's path and resolves it. Targets are
    resolved at use with `get_object` under `pcall`: on failure the mover stays, sees "You can't
    go there." and the builder error is logged. Targets are not loaded at definition, so cycles
    cannot happen. They are checked by `has_program` at blueprint creation (warning) and by the
    area check test. Directions: `north`, `south`, `east`, `west`, `up`, `down`, `in`, `out` and the
    diagonals, plus free names `[a-z ]{1,24}`.
L4. **A room never holds a handle to another room.** It holds paths. That makes it safe against
    destruct and reload.
L5. **Movement:** `Living:go(dir)` resolves the target first, then moves, so a bad target changes
    nothing.
L6. **NPCs and respawn.** `spawn = {{"game/domains/town/guard", max = 1}}`. The room's `create` clones
    them. A reset `call_out` (default 300 s, field `reset`) counts `object_path` matches in the
    room and tops up. NPCs time themselves with `call_out` chains. No central tick yet.
L7. **`lode/daemons/world` is a blueprint**, made by the master at boot, so it is reachable by
    `get_object` and its methods are narrow: `mark_dirty(room)` derives the key from
    `object_path(room)`. It owns `world/`, the save policy, the `u` set and the boot sequence.
L8. **Failure cache:** `lode/daemons/world` caches a failed `get_object` of a room path for 30 seconds with
    the same error.
L9. **`lode/std/void`** is the always-available fallback room: no exits, not persistent.
L10. **Master:** `Master:enter` places the player (restored room, else start, else void).
    `disconnect` saves, then destructs the player, unless the player is in a fight and
    link dead is on: then it saves, frees the session, sets `linkdead` and keeps the object
    in `master.linkdead[name]` until it resumes or is let go (`doc/contracts/accounts.md`).
    Guard `master.linkdead` with `objectp` too. `valid_clone` and `valid_destruct` as in the
    table above. Guard every `self.players` iteration with `objectp` (`elsewhere()` and
    `disconnect` call methods on entries that may be dead), and purge in the player's `remove`.
L11. **Persistence rules 1 to 8 above are lib policy**, implemented in `lode/daemons/world.lua` and
    `lode/std/player.lua`. Item hooks: `save_state()` returns plain data, `load_state(t)` restores
    it. Room path must match `[a-z0-9_/-]` and fit 110 bytes, or the room is not persistent and
    the problem is logged at creation.
L12. **Prelude** (`lode/std/prelude.lua`): `room`, `item`, `npc`, `area` and `command`
    constructors (`command` only in a command file in a role folder, see `lib/commands.md`). Each validates against
    `lode/std/schema.lua`, then returns a class table that inherits the std class and carries the
    checked fields as class data. Unknown fields raise with a "did you mean" suggestion (edit
    distance 2). Functions are allowed only in whitelisted hook fields (`on_enter`, `on_leave`,
    `on_reset`, `on_get`, `on_drop`, `on_greet`, `on_tick`), anything else raises, so data stays
    data. Message form: `game/domains/town/square.lua: room.exits.north: expected a room path or
    {to = ...}, got number`. Use `error(msg, 2)` so Lua's own position is the builder's call line.
    A typo such as `romm {` is explained by the driver: a builder file that fails with
    `attempt to call a non-function object` gets "(did you mean 'room'?)" when a name called
    on that line is near a constructor the prelude gave it (edit distance 2). A field in a
    schema's `unused` table is accepted but never used by the lib: the constructor logs
    `<file>.lua: warning: <sentence>` once for each load and keeps it in
    `Prelude.warnings[path]` for `lode/util/lint.lua`.
L13. **`call_out` for the reset and the flush.** Cancelled by destruct for free.
L14. **Reload:** `update` keeps identity. Definitions are class data, so no migration. `lode/daemons/world`
    offers `reset_room(path)`: move players out, destruct, `get_object`. A migration of instances
    after `update` is deferred.
L15. **Starter area** `lib/lode/examples/start/` (two rooms, one item, one NPC) for tests and the guide.
L16. **Output:** every string from a player or a builder field that reaches a client goes through
    `escape` unless it is a trusted `desc` field of a std-checked builder file. Descriptions may
    use markup, which the existing renderer validates.
L17. **Hooks the driver calls are the only ones.** The lib never relies on the driver for
    `init`. A room that wants to greet arrivals does it in `on_enter`.

L18. **Worn state and species** (ADR 0012, `lib/species.md`, `lib/slots.md`). A persistent item worn by a
    living thing gets the key `w` in its node: a list of at most 512 slot id strings (`^[a-z][a-z0-9_]*$`),
    a copy of the item's `worn` field. `World:pack` writes it only when the box is a living thing, never
    for a room floor. `World:rebuild` sets `worn` from `w` only when the holder is a living thing and
    `w` is a valid list; any other `w` is ignored and logged, and the item is still restored (a bad `w`
    never sends a node to `lost`). The wearing code re-checks the ids against the body, so a stale `w`
    means "not worn", never a lost item. The `player/<name>` record gains `species`, the species name
    as a string, written by `Player:save` and read at login before the pack is rebuilt. The name is
    re-validated on load and never trusted. Only the name is saved: the body is derived from it. An
    unknown or broken species gives the empty species and one log line, and never refuses a login.
    Both keys are optional. Old documents load unchanged. Older code ignores them, but its next save
    drops them: worn state and species are lost, no item is.

### Build order

1. Driver: registry, efuns, hooks, caps, tests, `ContainmentLaw`. (M)
2. Lib: std classes, `lode/std/void`, `lode/cmds/cmd`, master wiring. Can use plain Lua class files.
3. Driver D14 spike, then the prelude and schema.
4. `lode/daemons/world` persistence and `WorldPersistLaw`.

### Not verified when this was written

Nothing was built or run. From reading, not testing: gopher-lua's `__metatable` handling, `SetFEnv`
per file, whether every callback path (`hash`, `http`, `read_secret`, `accounts.go`) goes through
`callMethod`, the cost of weak cleanups at 100000 objects, and which existing tests pass plain
tables to `call_out` or `bind_connection` (they will need real objects). A stray
`driver/internal/vm/luart/luart.test` binary exists in the tree and should not be committed.

Read receipt: 7YBMXN36
