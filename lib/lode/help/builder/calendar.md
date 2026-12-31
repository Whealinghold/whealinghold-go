# Calendar and clocks

Status: built.

A game can have one calendar or many: one per world, plane or planet. You
change the shipped calendar by writing the parts that differ.

## The classes

```
 game/config/                    lode/calendars/
 calendar.lua  clocks.lua        standard.lua  (shipped, 1:1)
      |             |                  |
      v             v                  v
 +---------------------------------------------------------+
 |  Time daemon  (lode/daemons/time.lua)                   |
 |  loads and checks config, owns the clock registry,      |
 |  sets ONE call_out to the next boundary                 |
 +--------+-----------------------+------------------------+
          | resolves              | looks up by name
          v                       v
 +------------------+     +----------------------------+
 | CalendarSpec     |     | Clock                      |
 | base/add/remove  |     | calendar  = "standard"     |
 | day, week,       |<----| origin, rate (1.0 = 1:1)   |
 | months, leap,    |     | offset, paused (saved)     |
 | eras, seasons,   |     | accuracy_max = "daypart"   |
 | dayparts, moons  |     | now() -> game seconds      |
 +--------+---------+     +-------------+--------------+
          | compiled                    ^ by name
          v                             |
 +------------------+     +-------------+--------------+
 | Calendar (pure)  |     | Area / Region              |
 | from_seconds ->  |     | clock = "outer_world"      |
 |   Fields         |     | (inherited by its rooms)   |
 | to_seconds       |     +-------------+--------------+
 | no state         |                   ^ environment
 +--------+---------+     +-------------+--------------+
          | Fields        | Room:clock()               |
          v               | walks up to an area,       |
 +------------------+     | else the site default      |
 | Accuracy levels  |     +-------------+--------------+
 | exact > minute > |                   | where the player stands
 | hour > daypart > |                   v
 | season > none    |     +----------------------------+
 | each is {name,   |<----| Player                     |
 | time, date }     |     | pref: time = local|home|off|
 +------------------+     | pref: accuracy <= owner max|
                          +-------------+--------------+
                                        |
                          +-------------+--------------+
                          | verbs: time, date          |
                          | staff: /time set|pause     |
                          +----------------------------+

 Events: Time daemon -> on_hour / on_day / on_season
 -> subscribers (rooms, NPCs)
```

## Calendar and clock

- A calendar says how a count of game seconds divides into units: days,
  weeks, months, leap rules, eras, seasons and parts of the day. It holds no
  state. Its `epoch_year` is the year number at game second 0.
- A clock says how real time becomes game time: which calendar, the `origin`
  (the game second at unix time 0), the rate, and an optional offset or
  pause.
- The shipped clock runs at rate 1.0, the same speed as real time. Set a
  different `rate` to speed game time up or slow it down.

## Two planets, one sun

A year is part of the calendar, not the clock. A planet twice as far from the
sun gets its own calendar with a longer year: here six months of 120 days
(the shipped year has 365). The day stays the same, so the rate stays the
same. The calendar starts from the shipped one, so give it its own `seasons`
too: the shipped ones name months that this calendar does not have.

```lua
-- game/calendars/far_world.lua
return {
  base   = "standard",
  months = { { "First", 120 }, { "Second", 120 }, { "Third", 120 },
             { "Fourth", 120 }, { "Fifth", 120 }, { "Sixth", 120 } },
  leap   = false,
  seasons = { { "thaw", 1 }, { "bloom", 3 }, { "dry", 5 } },
}
```

## Which clock a room uses

Each area has a file, `game/domains/<area>/area.lua`, that says what the
area is. It is the place for things all its rooms share:

```lua
-- game/domains/town/area.lua
return area {
  name  = "Town of Ash",
  world = "outer_world",
  owner = "marlow",
}
```

The room's clock is the first one found in this order: the room's own
`clock`, the area's `clock`, the clock for the area's `world` (set in
`game/config/clocks.lua`), then the site default. A site with one world needs
no area files and no clocks file. An area with no file still works.

## How exact the time is

Accuracy is an ordered list of levels. Each level is a name and two format
strings, one for `time` and one for `date`. The shipped levels run from
`exact` ("It is 14:07:31.") through `minute`, `hour`, `daypart` ("It is early
morning.") and `season` ("It is winter.") to `none`. You can add your own.

- You set the most exact level a clock may show (`accuracy_max`). A medieval
  game sets it to `daypart`.
- A player may ask for less exact time, never more.
- A player can turn local time off, or see the site default time instead of
  the time where they stand.

## Events at the turn of the hour

An object can ask to hear when an hour, a day or a season turns on a clock.
Subscribe it once, and write the method that answers:

    local Clocks = get_object("lode/daemons/clocks")
    Clocks:on("main", "day", self)

    function Lamp:on_day(clock, fields, skipped) ... end

`skipped` is 0 normally. If many turns pass at once (a fast clock, or staff
set the date), you get one call and `skipped` says how many turns you missed.
A destructed object drops out. A method that fails is logged and the others
still run. Set `events = false` in `game/config/calendar.lua` to turn this off.

All names, formats and levels are plain strings. Lode never reads what they
mean.

See `doc/lib/calendar.md`.
