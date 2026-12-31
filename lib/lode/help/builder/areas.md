# Areas

Status: built.

An area is the group of rooms in one directory under `game/domains/`. One
optional file, `area.lua`, says what the area is: the place for things all its
rooms share, such as which world it is in.

```lua
-- game/domains/town/area.lua
return area {
  name  = "Town of Ash",
  world = "outer_world",
  owner = "marlow",
  clock = nil,
  game  = { danger = 2 },
}
```

- `name`: shown to staff, and to players where wanted. Up to 40 bytes.
  The default is the directory name.
- `world`: which world, plane or region this is. A short lower case word.
  Lode never reads what it means.
- `owner`: who looks after the area. A label only. It gives no rights: who
  may build where is set by roles (`help role-config`).
- `clock`: this area keeps its own clock (`help calendar`). Most areas leave
  it out and use the clock of their world.
- `game`: plain data for your own code. Strings, numbers, booleans and tables
  of them. You read a copy with `area:game()`.

A directory with no `area.lua` is still an area, with defaults. A one-world
site needs no area files. A broken file is logged once, with its file name,
and the defaults are used, so rooms keep working. After an edit run
`update("game/domains/town/area")`.

In code, `room:area()` gives the area, and `area:name()`, `:world()`,
`:owner()`, `:clock()` and `:game()` read the fields.

See `doc/lib/areas.md`.
