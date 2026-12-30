# Building items

An item file returns one `item { ... }` call:

```lua
-- game/domains/town/items/brass_key.lua
return item {
  name    = "brass key",
  ids     = { "key", "brass key" },
  desc    = "A small brass key, worn smooth.",
  weight  = 1,
  persist = true,
}
```

- `ids` are the words a player may type to refer to the item.
- `persist = true` keeps the item on the floor or in a pack across a reboot.
  Without it, the item is gone when the player who carries it logs out, or when
  the server restarts with it on the floor.
- Items that a room spawns are never saved. They come back at the next reset.
- `covers` makes an item wearable (`help slots`).

An item with changing state says how to save it. Only plain data fits: numbers,
strings, booleans and tables of them. Never an object.

```lua
return item {
  name = "lantern", ids = { "lantern", "lamp" }, desc = "A brass lantern.",
  persist = true,
  save_state = function(self) return { oil = self.oil } end,
  load_state = function(self, s) self.oil = s.oil end,
}
```
