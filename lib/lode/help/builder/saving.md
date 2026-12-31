# Saving state

Floor items and carried items that have `persist = true` are saved for you.
To save state of your own, give a class the persistent trait:

```lua
local traits = load_object("lode/std/traits")
local Box = {}
function Box:state_id() return "box/" .. self.name end
traits.uses(Box, load_object("lode/std/persistent"))

box:state().items = { "sword" }
box:save()
box:restore()
```

- `state_id` must be stable and unique among clones of one program. Use
  `a-z`, `0-9`, `_`, `-` and `/`.
- What must survive goes in the `state()` table. Only plain data fits.
- `save()` is queued and returns at once. `restore()` calls `on_restore` when
  the data arrives.
- The object must come from `clone_object`.
- Call `uses` after the class's own methods, just before `return`.

See `doc/lib/traits.md`.
