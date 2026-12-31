# Traits and persistent state

Two ways to share behaviour between lib objects:

- **`inherit(path)`** is "is a". A class has one parent, found through its
  metatable (`setmetatable(Room, {__index = Base})`).
- **Traits** are "has this ability". A class can use several. `lode/std/traits.lua`
  provides `uses(class, trait, ...)`.

```lua
local traits = load_object("lode/std/traits")
local Room = setmetatable({}, {__index = Base})
function Room:look() ... end
traits.uses(Room, load_object("lode/std/persistent"))   -- after the class's own methods
return Room
```

## How it works

A trait is an ordinary program (a table of functions). `uses` makes the class look
a method up in its own table, then in each trait in the order given, then in its
existing `inherit` parent. The lookup happens at call time, nothing is copied.
So `update("lode/std/persistent")` changes every class that uses it. In LPC you would
have to update each inheriting program. Copying the functions into the class
would bring that problem back, and a test (`TestTraitSeesReload`) fails if
someone changes `uses` to cache or copy.

Rules:

- Call `uses` after the class's own methods, just before `return`.
- The class's own method beats a trait's. That is how a class overrides a default
  such as `on_restore`.
- If two traits define the same method, `uses` raises an error, unless the class
  defines it too (the class says which one it means).
- A trait keeps its data in its own field (`self._state`) so traits do not
  collide. The leading underscore means "private by convention". Lua does not
  enforce it.

## `lode/std/persistent`: saving an object's state

```lua
local Box = {}
function Box:state_id() return "box/" .. self.name end   -- stable; a-z 0-9 _ - /
function Box:on_restore(found, err) ... end              -- optional
traits.uses(Box, load_object("lode/std/persistent"))

box:state().items = {"sword"}   -- what must survive goes in the state table
box:save()                      -- queued; returns at once
box:restore()                   -- on_restore runs when the data arrives
```

The key is `"state/" .. object_path(self) .. "/" .. state_id()`. The trait builds it,
and the driver supplies the program path, so two programs never share a key.
`state_id` only has to be unique among clones of one program. The object must come
from `clone_object`; the trait refuses any other. The object never passes a
key to `save_object`. `lode/master.lua` lets only `lode/std/persistent.lua` read, write or
list `state/` keys, so a builder's object cannot write other keys through this
path or touch another object's state directly. Two clones of one program with the
same `state_id` still share a key, so use something unique there (a player's name).

Only plain data fits in the state (tables, strings, numbers, booleans). A saved
reference to another object does not work. Save its id and look it up after
restoring. Restoring is asynchronous: the object exists first, and its state
arrives a moment later in `on_restore`.

Not decided yet: when objects save (after each change, on a timer, on quit), and
how the lib rebuilds saved clones at boot with `list_objects("state/", ...)`.
Those belong in `object-model.md`.
