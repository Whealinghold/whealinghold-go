# Calendar and clocks

Status: built. The calendar spec and arithmetic (`lode/util/calendar.lua`, the
shipped calendars, `lode/defaults/calendar.lua`), the clocks and the Time
daemon (`lode/daemons/time.lua`, `lode/defaults/clocks.lua`), areas and the
clock of a room (`lode/std/area.lua`, `Room:clock()`), accuracy, the prefs and
the verbs `time` and `date` (`lode/util/timefmt.lua`,
`lode/cmds/players/time.lua`), the staff command `/time`
(`lode/cmds/players/staff_time.lua`) and boundary events are all built. The
laws are listed in `doc/driver/laws.md`.
Decision: `adr/0013-calendar-and-clocks.md`.
Areas: `areas.md`. Builder help: `lib/lode/help/builder/calendar.md`.

This is the contract for the feature. Code and tests follow it. If they
disagree, one of them is a bug.

A game has one calendar or many (a world, plane or planet each). Lode ships
a calendar that follows real time 1:1. A site owner changes it with small
files in `game/`. Players choose whether they see the time where they stand,
and the owner sets how exact the time may be. No driver change is needed: it
uses the efuns `time`, `call_out`, `save_object`, `restore_object`, `log` and
`metric_*` (`contracts/efuns.md`).

## Parts

| File | Role |
|---|---|
| `lode/util/calendar.lua` | Pure. Checks a calendar spec, compiles it, converts game seconds to fields and back. No state. |
| `lode/util/timefmt.lua` | Pure. Checks and renders an accuracy format with escaped values. |
| `lode/calendars/standard.lua`, `simple.lua` | Shipped calendars, plain tables. |
| `game/calendars/<name>.lua` | Your calendars, plain tables, like the shipped ones. |
| `lode/defaults/calendar.lua`, `game/config/calendar.lua` | Accuracy levels, texts, the events switch. |
| `lode/defaults/clocks.lua`, `game/config/clocks.lua` | Clocks, the default clock, world to clock map. |
| `lode/daemons/time.lua` | The Time daemon: the registry, the saved anchors, the boundary timer. Owns the key prefix `time/`. |
| `lode/std/area.lua`, `Room:clock()` | Binding (`areas.md`). |
| `lode/cmds/players/time.lua`, `date.lua` | The verbs `time` and `date`. `date.lua` inherits `time.lua`. |
| `lode/master.lua` | The prefs (from `create`) and the `save_failed` forward. |
| `lode/cmds/players/staff_time.lua` | The staff command `/time`. |

## Calendar and clock

A **calendar** says how a count of game seconds divides into units. It is
data. A **clock** says how real time becomes game seconds: which calendar,
which rate, a fixed origin and offset, an accuracy ceiling. Its state is an
anchor, saved. One calendar serves many clocks.

Game seconds are integers from 0. Second 0 is the start of the calendar's
`epoch_year`, month 1, day 1, 00:00:00. There is no time before it.

## The calendar spec

A file under `game/calendars/<name>.lua` returns a plain table `{ ... }`.
The file name is the calendar name: `^[a-z][a-z0-9_]{0,31}$`. The shipped
calendars are plain tables in `lode/calendars/`. A game file with the name of
a shipped calendar is refused (logged), as code in `game/` never replaces
`lode/`.

```lua
-- game/calendars/far_world.lua
return {
  base   = "standard",
  months = { { "First", 120 }, { "Second", 120 }, { "Third", 120 } },
  leap   = false,
}
```

| Field | Meaning and limits |
|---|---|
| `base` | Name of a calendar to start from. Optional. The chain (this calendar, its base, its base's base) has at most 4 calendars. A cycle is an error. |
| `epoch_year` | Whole number 0 to 1,000,000,000. The year number at game second 0. Default 1. |
| `epoch_weekday` | Index into `week` of day 0, 1 to the length of `week` (any whole number 1 or more with no `week`). Default 1. |
| `day` | Exactly `{ hours, minutes, seconds }` (positional), each 1 to 1000, default 24, 60, 60. The day has at most 1,000,000 seconds. An hour is `minutes * seconds` seconds. |
| `week` | List of names, 0 to 32. Empty means no weekday. |
| `months` | List of `{ name, days }` or `{ name, days, leap = n }`, 1 to 64 entries, names unique. `days` is 1 to 1000. `leap` (1 to 1000) is the length in a leap year (it may be shorter). A year has at most 100,000 days, and the leap extra (the sum of `leap - days`) is at most the length of an ordinary year. |
| `leap` | `{ every = n, except = n, unless = n }` or `false` (none). See below. |
| `eras` | List of `{ name, year }`, at most 16, `year` (0 to 1,000,000,000) strictly ascending. |
| `seasons` | List of `{ name, month }`, at most 16, `month` (an index into `months`) strictly ascending. |
| `dayparts` | List of `{ name, hour }`, at most 16, `hour` (0 to `day.hours - 1`) strictly ascending. |
| `moons` | List of `{ name, period, phases = { names }, shift = n }`, at most 8. `name` matches `^[a-z][a-z0-9_]{0,23}$` and is unique. `period` is whole seconds, 1 to 1,000,000,000. `phases` has 1 to 16 names. `shift` (default 0) moves the cycle. |
| `extra` | List of at most 8 field names (`^[a-z][a-z_]{0,23}$`, not a built-in field) that the `fields` hook may add. |
| `fields` | A function `f(fields) -> table`. Allowed only in files under `game/calendars/`. See "The fields hook". |
| `add`, `remove` | Edit the lists of the base. See "Composition". |

Names (months, weekdays, eras, seasons, dayparts, phases) are 1 to 24
characters, with no control characters. They are opaque and escaped when
shown. A format is at most 120 characters. A name, format or field that is
too long, an out-of-range number or an unknown key is an error. Nothing is
cut or ignored in silence. An unknown key gets a did-you-mean hint through
`lode/util/suggest.lua` (`calendar: unknown field 'mnths' (did you mean
'months'?)`).

**Leap years.** Year `y` is a leap year when `y` is a multiple of `every`,
except when it is also a multiple of `except`, unless it is a multiple of
`unless` as well. `every` is 1 to 100,000. `except` (optional) and `unless`
(optional, needs `except`) are 1 to 100,000. The least common multiple of
the three must be at most 1,000,000,000. A leap year uses `leap` for each
month that has one. A month with `leap` and a calendar with no leap rule is
an error. A rule with no month that has `leap` changes nothing. Leap years in
a range are counted in closed form: `n(every) - n(lcm(every, except)) +
n(lcm(every, except, unless))`, where `n(m)` counts the multiples of `m` in
the range. Conversion never loops over years. It is `O(months + log years)`.

**Composition.** `base` names a calendar. Every key you write replaces the
whole value of that key in the base (give the full `months` list, not a
patch). Then `remove` and `add` edit the lists `week`, `months`, `eras`,
`seasons`, `dayparts` and `moons`: `remove = { months = { "Name" } }` removes
entries by name (an unknown name is an error with a did-you-mean hint), and
`add = { months = { { "Name", 5 } } }` appends entries. The result is checked
as a whole, so an ordering rule still holds after `add`.

**Checking and loading.** `Calendar.check(spec, label, opts)` in
`lode/util/calendar.lua` returns the compiled calendar, or `nil, message` (it
never raises; a message starts with `label`, default `calendar`).
`opts.game = true` says the spec came from `game/calendars/`, the only place a
`fields` hook is allowed. `Calendar.load(name)` finds `lode/calendars/<name>`
or `game/calendars/<name>` and does the same. A name in both places is an
error.

**Fields.** A calendar gives these fields for a game second (`cal:fields`):

| Field | Value |
|---|---|
| `year`, `era`, `era_year` | The year number. The name of the last era with `year <= year` (`""` if none). The year counted from that era's start year (1 in the first year of the era), or `year` when there is no era. |
| `month`, `month_name` | Index and name. |
| `day` | 1-based day of the month. |
| `weekday`, `weekday_name` | Index and name (`0` and `""` with no `week`). |
| `hour`, `minute`, `second` | Numbers. |
| `daypart` | Name of the last daypart with `hour <=` the hour. Before the first, the last one (the list wraps). `""` if none. |
| `season` | Name of the last season with `month <=` the month. Before the first, the last one. `""` if none. |
| `moon` | A table: moon name to the phase name. A phase is `floor(((t - shift) mod period) / period * n) + 1` of `n` phases. |
| extras | The fields from the `fields` hook, strings. |

`cal:fields(s)` takes a whole number 0 to 2^52, and gives `nil, message`
for anything else. `cal:seconds(f)` is the inverse. It takes `{ year, month,
day, hour, minute, second }` (`month` an index; hour, minute and second
default to 0) and returns the game second. A field out of range for that
year, a year before `epoch_year` or over 10^15, or a result over 2^52 seconds
gives `nil, message` (it never raises). The round trip `fields -> seconds ->
fields` is the identity.

**The fields hook.** The oddities of a world that data cannot say (for
example, a name for each day of the year) go in `fields(f)`. It runs under
`lode/util/hooks.lua` rules: it receives a copy of the fields, returns a
table of name to string (at most 64 characters, names listed in `extra`,
others dropped and counted), and an error or a bad return is logged and
changes nothing. It cannot replace the arithmetic. It runs only when a
format or an event needs the extra fields.

**Shipped.** `standard`: Gregorian months and leap rule (`every = 4,
except = 100, unless = 400`), `epoch_year = 1970`, week Monday to Sunday,
`epoch_weekday = 4` (Thursday, so second 0 is 1970-01-01), seasons `spring`
(month 3), `summer` (6), `autumn` (9) and `winter` (12), dayparts `night`
(hour 0), `early morning` (5), `morning` (8), `afternoon` (12), `evening`
(17) and `night` (21). `simple`: 12 months named `First` to `Twelfth` of 30
days, no leap, `epoch_year = 1`, the standard week. The names are
neutral for fantasy and science fiction alike.

## The clock

Configured in `game/config/clocks.lua` over `lode/defaults/clocks.lua`
(`Config.get("clocks")`, so each top-level key replaces the shipped value
whole).

```lua
return {
  default = "earth",                        -- the site default clock
  clocks = {
    earth = { calendar = "standard" },
    far   = { calendar = "far_world", accuracy_max = "daypart" },
  },
  worlds = { outer_world = "far" },         -- world name -> clock name
}
```

| Field | Meaning and limits |
|---|---|
| `calendar` | A calendar name. Default `standard`. A calendar that does not load drops the clock. |
| `rate` | Game seconds per real second. A finite number, 0.001 to 10,000. Default 1. Out of range is an error. |
| `origin` | Whole number of game seconds, 0 to 2^52. The game second at unix time 0 for a clock that has no saved anchor. Default 0, so `standard` at rate 1 shows the real UTC date. |
| `offset` | Whole number of seconds added to the game time, -2^52 to 2^52. Default 0. The result is never below 0. |
| `accuracy_max` | A level name. Default: the first (most exact) level. The finest level this clock may show. |

Clock and world names match `^[a-z][a-z0-9_]{0,31}$`. At most 32 clocks,
`main` among them (a game that names more loses the last names, in order, with
a log line). An unknown field in a clock is an error, with a did-you-mean hint.
A bad clock is dropped, and the reason is kept for `/time`. The
shipped file defines `default = "main"`, one clock `main` (calendar
`standard`, all defaults) and no worlds. The registry always holds `main`
built from the shipped values, unless the game defines its own `main`. So a
default clock always exists.

A site with one world needs no `clocks.lua` and no area files. To start a
game at a chosen date, use `/time set` once.

**The time model.** For a running clock at wall time `t = time()`:

    game = max(0, anchor_game + floor(max(0, t - anchor_real) * rate)
                  + offset)

For a paused clock, `game = max(0, anchor_game + offset)`. If the wall clock
steps backwards, `t - anchor_real` is held at 0, so a clock never goes back
because of it. A clock that is new (no saved anchor) has
`anchor_real = 0` and `anchor_game = origin`. Game seconds above 2^52 are
clamped to 2^52. The clock runs while the server is down, because the anchor
is wall time. The rate is the only thing that scales time: a year is a
calendar property, so a planet twice as far from its sun gets a calendar with
longer months and the same rate.

**Re-basing.** To change rate, pause or resume without moving the past, the
daemon first computes `g = anchor_game + floor(max(0, t - anchor_real) *
rate)` with the old rate, then sets `anchor_real = t` and `anchor_game = g`,
and then applies the change. `/time set` sets `anchor_real = t` and
`anchor_game = target - offset`. If that value is below 0 or above 2^52 (a
large `offset`), the set is refused with "That date cannot be set on this
clock." and nothing changes, so a saved record is always valid.

## The saved document

Key `time/clocks`, owned by `lode/daemons/time.lua` (the protected prefixes
are listed in `contracts/master-object.md`). One document, saved only when
something changes (a re-base on boot, `/time set`, `pause`, `resume`), never
per tick:

```lua
{ v = 1,
  clocks = {
    main = { calendar = "standard", rate = 1, anchor_real = 0,
             anchor_game = 0, paused = false },
  } }
```

| Field | Rule |
|---|---|
| `v` | Must be 1. Any other value (for example a newer Lode wrote it): handled as a failed read (state `degraded`, nothing is written). |
| `clocks` | Name to record, at most 64 records (the 32 live clocks, plus kept records). A missing list, or more than 64 records, is handled as a failed read too. |
| `calendar` | String, the calendar name the anchor was made under. |
| `rate` | Number in 0.001 to 10,000, the rate the anchor was made under. |
| `anchor_real` | Whole number of unix seconds, 0 to 2^52. |
| `anchor_game` | Whole number of game seconds, 0 to 2^52. |
| `paused` | Boolean. |

A record with a bad field is ignored on its own, with one log line. That
clock then starts as a new clock. A record for a clock that is not in config
is kept and left alone (a typo in config must not destroy staff changes).

**Who owns what on restart.** Config owns `calendar`, `rate`, `origin`,
`offset` and `accuracy_max`. The saved document owns `anchor_real`,
`anchor_game` and `paused`. Rules on load, per clock:

- No usable record: the clock is new (anchor `0`, `origin`), and a record is
  written at once with the configured rate. So editing the rate of a clock
  later is seen as a change.
- The saved `rate` differs from config: re-base at now with the old rate,
  then use the new one. Metric `time_rebases{rate}`.
- The saved `calendar` differs: the anchor stays (game seconds do not depend
  on the calendar). The record is updated. Metric `time_rebases{calendar}`.
- `origin` and `offset` changes: `origin` matters only for a new clock. A
  changed `offset` moves the clock at once, and that is its purpose.
- Writes after load happen only when a record was added or changed.

**The daemon states** (the daemon never blocks the boot or a login):

| State | When | Behaviour |
|---|---|---|
| `loading` | From `create` until `got_clocks` runs. | `time` and `date` answer from config alone (new-clock rule, no saved anchors). `/time` says "loading". Staff changes are refused ("The clocks are still loading."). |
| `ready` | The load succeeded, or there was no document (first boot). | Normal. |
| `degraded` | The document is not a table, its `v` is not 1, or the read failed. | A document that is not a table is logged once and treated as empty, so play carries on and the first save replaces it (the state is `ready` once that save is accepted). A read that failed (`err`, or `restore_object` raised), a `v` other than 1, no clock list or too many records (logged once, so a rollback never destroys newer data) is retried from the pump after 30 s, doubling to 300 s. While it has not succeeded, staff changes are refused ("The saved clock state is unavailable."), and nothing is written, so a good document is never overwritten. The clocks answer from config alone meanwhile. When a read succeeds the state becomes `ready`. |

`unsaved` is a flag on any state, set when a `save_object` raised (queue full
or `busy`) or the master forwarded a `save_failed("time/clocks", reason)`.
The daemon keeps the table in memory and retries from its pump (the
`inflight` and `unsaved` pattern of `lode/daemons/bugs.lua`: a `call_out`
every 10 s, set only while something is waiting). `/time` shows "unsaved"
until a save is accepted. A staff change is therefore never lost while the
store is down.

**The Time daemon API** (`lode/daemons/time.lua`). The master makes it with
`clone_object`, so builder code cannot reach it (it could pause or set a
clock). Std reads it through the view `lode/daemons/clocks` (`has`, `names`,
`world_clock`, `default_name`: plain values only). The master calls `boot` and
`save_failed`; a failure to boot is logged and play goes on. The view holds the
daemon in a file-level local, so that builder code cannot read it. Restart
after `update("lode/daemons/clocks")`: the new copy of the file has no daemon.

| Call | Gives |
|---|---|
| `Time:now(name)` | Game seconds now, or `nil` for an unknown clock. No name means the default clock. |
| `Time:fields(name)` | The calendar fields now, or `nil` and a message. |
| `Time:clock(name)`, `names()`, `default_name()`, `world_clock(world)` | The registry: a clock (`calendar`, compiled `cal`, `rate`, `origin`, `offset`, `accuracy_max`), the sorted names, the default, the clock a world maps to. |
| `Time:status()` | `{ state, unsaved, hold, last_error, clocks }` for `/time`. |
| `Time:set(name, seconds, who, label)`, `pause(name, who)`, `resume(name, who)` | `true`, or `nil` and a message. The caller checks `time.set`. `label` (the date as typed) is only logged. A clock name in a message is escaped. |
| `Time:reload()` | After `update` of `game/config/clocks` or `calendar`: builds the registry again. A changed rate re-bases, a record of a clock removed from config is kept, and a failed save is retried. |

A clock added by `reload` takes up a kept record of its name if the record is
valid, and a bad one is logged and replaced.

## Which clock a room uses

`Room:clock()` and `Living:clock()` return a **clock name**. The first step
that gives a name that is in the registry wins:

1. `clock` on the room (`room { clock = "far" }`, rare).
2. `clock` on the room's area (`areas.md`).
3. `worlds[area:world()]` from `clocks.lua`.
4. The site default clock (`default`).

A name that is not in the registry is logged once (naming the file or the
config key) and the next step is used. A creature with no environment gets
the default. A `clock` field on `room { }` or `area { }` is checked against
the registry with a did-you-mean hint when the file loads. Rooms and areas
may load before the registry exists (during boot), so the check is repeated
at lookup and falls back as above.

## How exact the time is

`lode/defaults/calendar.lua`, laid over by `game/config/calendar.lua`
(`Config.get("calendar")`; a key you set replaces the whole value, so give the
whole `levels` list, not a patch):

```lua
return {
  levels = {                         -- from most to least exact
    { name = "exact",
      time = "It is {hour:02}:{minute:02}:{second:02}.",
      date = "It is {weekday_name}, {day} {month_name} {year}." },
    -- minute, hour, daypart, season, none
  },
  events = true,                     -- false turns boundary events off
  text = {
    off     = "You do not keep track of the time.",
    no_time = "You cannot tell the time.",
    no_date = "You cannot tell the date.",
  },
}
```

A level is `{ name, time, date }`. `name` matches `^[a-z][a-z_]{0,23}$` and is
unique. `time` and `date` are formats of at most 120 characters, and a
missing one or `""` means "nothing to show at this level". There are 1 to 16
levels. The text values are at most 120 characters. The shipped levels:

| Level | `time` shows | `date` shows |
|---|---|---|
| `exact` | `It is 14:07:31.` | `It is Thursday, 1 January 1970.` |
| `minute` | `It is 14:07.` | the same date |
| `hour` | `It is past 14:00.` | `It is January 1970.` |
| `daypart` | `It is early morning.` | `It is winter, year 1970.` |
| `season` | nothing | `It is winter.` |
| `none` | nothing | nothing |

**Format tokens.** `{name}` inserts a field. `{name:0N}` pads a number with
zeros to N digits (`:01` to `:06`; only a number takes padding). `{{` and `}}`
are literal braces. The names are the fields in "The calendar spec", and
`moon.<moon name>` for a phase, and an extra name from `extra` (any other lower
case word, as the config cannot know which calendar a clock will use). A lone
brace, a name that fits none of these (`{Hour}`, a bare `{moon}`), a bad
padding, a control character or a format over 120 characters is an error when
config is checked, never at play time. A token that names a moon or an extra
that the clock's calendar does not have renders as nothing, and a format whose
tokens are all empty shows nothing at all (the `no_time` or `no_date` text).
Values and literal text are escaped (`escape()`) before they are shown, so a
`{` or a markup tag in a calendar name cannot inject markup. A level may have
only `name`, `time` and `date`; another key is an error with a did-you-mean
hint. The fields hook runs only for a format that has an extra token.

A bad `levels` value (not a list, a bad name, a bad format) is logged once
with the reason, and the whole shipped list is used instead. A bad `text`
entry (not a string, empty, over 120 characters, a control character, or an
unknown key) is reported the same way, and only that sentence falls back to
the shipped one. Each counts `time_config_errors{levels}`. A clock whose
`accuracy_max` is not a level name is dropped (logged).

**Ceiling and choice.** The clock sets `accuracy_max`. The player sets the pref
`accuracy`. The **effective level** is the less exact (later in the list) of
the two. So a player never sees a level finer than the ceiling, and a pref
that names no level (the list changed since it was saved) counts as the
default. With `accuracy_max = "daypart"` no combination of prefs shows a
clock time.

## Player preferences and verbs

Registered from `Master:create` with `Prefs.define` (`prefs.md`):

| Pref | Type | Default | Meaning |
|---|---|---|---|
| `time` | enum `local`, `home`, `off` | `local` | `local`: the clock where the player stands. `home`: the site default clock. `off`: the player keeps no time. |
| `accuracy` | enum over the level names at boot | the first level | The finest level the player wants. |

Enum values are fixed when the pref is defined (in `Master:create`, from the
level names at boot). After a change of `levels`, restart. A saved `accuracy`
that is no longer a level counts as the first level.

The verbs `time` and `date` work only alone. With more words (`time flies`)
the line is chat, as for `equipment` and `inventory`. With `time = off` both
print the `off` text. Otherwise:

1. The clock is `Living:clock()` for `local`, or the default for `home`.
2. The effective level is chosen as above.
3. The level's `time` (or `date`) format is rendered with the fields. An empty
   result prints `no_time` (or `no_date`).

Output is one plain sentence, the same in reader mode (no layout, no
`{visual}` block), wrapped to the client width by `Player:show`. Without a
Time daemon (it failed to start) or while it is `loading`, the verbs still
answer: the clock comes from config alone, and with no clock at all they print
`no_time` or `no_date`. The verbs are command files, so they count in the
metric `command` as well as `time_queries`.

A game that already adds the verb `time` or `date` with `Cmd.add` must rename
it before upgrading: `Cmd.add` raises for a shipped verb, which stops that
game's boot (a command file with the same name is skipped and logged). Games
can protect themselves with `requires_lode`. No file in `lib/` or the shipped
examples defines either verb.

## Staff commands

`/time` is a command file, `lode/cmds/players/staff_time.lua`, with the alias
`/time`. It is in `players/` so that a game with its own role names still has
it. It checks `build` (show the clocks) and `time.set` (change one) itself,
and a character without `build` gets "You may not do that.".

| Command | Needs | Effect |
|---|---|---|
| `/time` | `build` | Shows the daemon state (`loading`, `ready`, `degraded`, `unsaved`), then whether events are on and how many subscribers there are, then for each clock its name, calendar, rate, paused, accuracy ceiling and the exact date and time now, then the last config error (at most 200 characters). The error text names files, so players never see it. |
| `/time set <clock> <date and time>` | `time.set` | Sets the clock to the date. |
| `/time pause <clock>` | `time.set` | Freezes the clock at its game time. |
| `/time resume <clock>` | `time.set` | Runs it again from that time. |

Date and time is `<year>-<month>-<day>` and an optional ` <hh>:<mm>` or
` <hh>:<mm>:<ss>`. `month` is its index or its name with `_` for spaces
(`far_world`: `/time set far 12-Second-9 06:30`). It is parsed by
`cal:seconds`, so every range is checked. A bad date, an unknown clock (with a
did-you-mean hint), a missing argument or a clock that is already paused (or
running) is a plain message, never an error. Without `time.set`: "You may not
do that.", one log line and `time_changes{denied}`. While the state is
`loading` or `degraded` (read failed) a change is refused with the messages
above. Each accepted change logs one line,
`time: <character> set|pause|resume <clock> [<date>]`, and is reversible with
the opposite command. A game with its own role table must add `time.set` to
a role itself. The shipped `admin` and `site_owner` have it, in both places
that hold the shipped roles: `lode/defaults/accounts.lua` and the `DEFAULTS`
in `lode/daemons/settings.lua` (used when the config is empty). `/time` with
no arguments and the player verbs work without it.

## Boundary events

Optional. Off when `events = false` in `game/config/calendar.lua`.

- `Time:on(clock, kind, obj)` subscribes a live object to `kind`, one of `hour`,
  `day`, `season`. It returns `true`, or `false` and a reason (bad kind, unknown
  clock, not a live object, events off, or the limit of 1000 subscribers over
  all clocks and kinds). Subscribing twice is the same as once. `Time:off(clock,
  kind, obj)` removes it and returns whether it was there. Builder code calls
  the same two through the clocks view
  (`get_object("lode/daemons/clocks"):on(...)`). The table holds the objects
  weakly: a destructed object drops out.
- The subscriber's method is `obj:on_hour(clock, fields, skipped)`, and
  `on_day`, `on_season` likewise. `clock` is the clock name, `fields` a copy of
  the fields at the moment the event is sent (the boundary, or a little after
  it), `skipped` a whole number. Each subscriber gets its own copy. `Object` has
  these methods with empty bodies, so the default does nothing. Each call is
  made through `hooks.notify`, so a failing subscriber is logged and the rest
  still run.
- A subscriber that raises counts `time_hook_failures{event}` (`hooks.notify`
  returns false for it). Events wait while the daemon state is `loading`. Clock
  changes (`/time set|pause|resume`) and `reload` set the timer again. If a
  pending timer is later than the new nearest boundary, a second, nearer timer
  is set, and the older one is ignored when it fires while a newer one is due.
- Any live object can subscribe, so one builder can use all the subscriber
  slots. This is accepted: builder code is trusted to this degree.
- A boundary of `hour` is a multiple of an hour in game seconds, `day` a
  multiple of the day, and `season` a change of the `season` field (a calendar
  with no seasons never sends it).
- The daemon keeps for each clock and kind the index of the last boundary it
  reported. It makes one call to `call_out` for the next boundary of any running
  clock that has a subscriber, the delay at least 1 s and at most 60 s, so a
  reload, a rate change or a missed call heals itself. It makes no timer without
  subscribers.
- When the index has moved forward by `n` boundaries (a high rate, a pause, a
  `/time set` jump), it sends **one** event with `skipped = n - 1`. When it has
  moved back (a `/time set` into the past) it sets the index to the new value
  and sends nothing.
- Max rate: an hour passes every 0.36 s, so the events coalesce as above.

## Failure handling

| Problem | What happens |
|---|---|
| `game/config/clocks.lua` or `calendar.lua` raises (syntax error, wrong type) | One log line with the file name. The whole shipped file is used. The boot goes on. |
| One clock entry is bad (rate range, unknown calendar, bad ceiling, a bad name) | That clock is dropped with one log line. The others stay. A room that named it falls back (see "Which clock a room uses"). `default` naming a missing clock means `main`. |
| A calendar file is bad | One log line with the file name and the message. A clock that needs it is dropped. |
| `levels` bad | One log line. The shipped list. |
| Saved document bad or unreadable | See the daemon states. |
| A `fields` hook raises | Logged, ignored. |

A message is logged once per distinct text (the calendar module remembers up
to 64 texts) until the file is updated. `/time` shows the
last one.

## Metrics

Emitted with `metric_count`, `metric_gauge` and `metric_observe` inside `pcall`
(as `lode/master.lua` does). They show on the driver's `/metrics` page as
`wheal_lib_<name>` (`contracts/efuns.md`). Names are fixed and few, and a
label comes from a small fixed set. Never a clock, calendar, area or player
name.

| Name | Kind | Label | Meaning |
|---|---|---|---|
| `time_state` | gauge | none | 0 loading, 1 ready, 2 degraded. |
| `time_unsaved` | gauge | none | 1 while a save is waiting, else 0. |
| `time_clocks` | gauge | none | Clocks in the registry. |
| `time_config_errors` | counter | `clocks`, `calendar`, `levels`, `area`, `state` | A problem found. Every one counts; the log line is once per text. `Calendar.load` emits `calendar` (it is the one place a bad calendar file is logged, so callers must not log it again). |
| `time_reloads` | counter | none | The registry rebuilt from config (`reload`). |
| `time_state_loads` | counter | `ok`, `empty`, `bad`, `error`, `ignored` | Result of reading `time/clocks` (`ignored`: an answer that came when no read was waiting). |
| `time_saves` | counter | `queued`, `refused`, `failed` | A save accepted by `save_object`, raised by it, or reported by `save_failed`. A `refused` save also counts `time_config_errors{state}` and logs once per text. |
| `time_rebases` | counter | `new`, `rate`, `calendar` | A clock re-based or created on load. |
| `time_changes` | counter | `set`, `pause`, `resume`, `denied`, `refused` | Staff changes (`denied`: no `time.set`; `refused`: bad input or the daemon not ready). |
| `time_queries` | counter | `time`, `date`, `off`, `empty`, `error` | Player verbs answered (`empty`: nothing to show at the level; `error`: the clock could not give the fields, so the player got the "cannot tell" sentence). |
| `time_area_loads` | counter | `ok`, `default`, `broken` | An area file read (`default`: no file, or a file in a directory whose name is not allowed, which also counts `time_config_errors{area}`). |
| `time_fallbacks` | counter | `clock`, `level` | `clock`: a room's or area's clock name was not in the registry. `level`: a player's accuracy preference, or a clock's ceiling, is not a level of the list (it changed since it was saved), so the first or the least exact level is used. |
| `time_hook_failures` | counter | `fields`, `dropped`, `event` | A `fields` hook raised or returned a non-table (`fields`), a field it returned was dropped (`dropped`, counts fields), or an event handler failed (`event`). |
| `time_events` | counter | `hour`, `day`, `season` | Events sent (an event that cannot be built because its clock gives no fields counts `time_config_errors{state}` and not this). |
| `time_skipped` | histogram | none | The `skipped` value of an event that coalesced. |
| `time_subscribers` | gauge | none | Live subscribers. |
| `time_subscribe_refused` | counter | `kind`, `clock`, `object`, `off`, `limit` | `Time:on` said no, by reason. `limit` also logs once. |
| `time_tick_lag` | histogram | none | Seconds between the due time of the event timer and the tick (0 is on time; the clock is whole seconds). |

Not counted on purpose: a lookup that falls to the site default because
an area names a world with no entry in `worlds` (normal on a one-world site,
and a count would never be zero); `Time:fields` for an unknown clock (the
caller shows the message, and bad names are counted where they are read);
and the Time view being absent in `Area.resolve_clock` (the boot already
counted `time_config_errors{state}`). A counter cannot be read back from Lua,
so `/time` shows the daemon state, `unsaved`, the hold reason and the last
error, and the counters stay on `/metrics`.

`time_events`, `time_skipped`, `time_subscribers`, `time_subscribe_refused`,
`time_tick_lag` and `time_hook_failures{event}` are emitted by the events. A
clock that leaves the config while it has subscribers, and a clock that cannot
give its fields when an event is due,
count `time_config_errors` and log once. `time_skipped` is
only observed when `skipped` is above 0. `time_subscribers` is set when someone
subscribes, leaves, or a tick runs.

Not counted on purpose: a `/time set` into the past, which sends nothing by
design (the index moves back), and a stale timer that is ignored when it fires.

Logged but not counted: the end of `degraded`. When a retried read succeeds
the daemon logs "the saved clocks were read again; writes resume" once
(`time_state_loads{ok}` and the `time_state` gauge already show it).

Also not counted on purpose: `/time` typed by a character without `build`
(a player may type any slash word, so it would be noise; only a refused
change by a character who has `build` counts as `time_changes{denied}`), a
wrong `/time` usage line, and the time a save takes (the driver writes it
later, and `save_failed` is the only answer; a save that stays pending shows as
`time_unsaved` at 1). A `restore_object` that never answers (the state stays
`loading`, and `time_state` reads 0 for good; the driver always answers or
reports an error, which is counted), and the boot of the daemon failing before
its gauges are set (`time_config_errors{state}` counts it, and the gauges are
absent).

That is 18 names. The driver allows 64 in all, and the lib uses 5 today
(the command metrics, in `driver/operations.md`).

## Examples

**Two planets, one sun.** The far planet has a day and a rate like the
other and a year twice as long:

```lua
-- game/calendars/far_world.lua
return {
  base   = "standard",
  months = { { "First", 120 }, { "Second", 120 }, { "Third", 120 },
             { "Fourth", 120 }, { "Fifth", 120 }, { "Sixth", 120 } },
  leap   = false,
  seasons = { { "thaw", 1 }, { "bloom", 3 }, { "dry", 5 } },
}
-- game/config/clocks.lua
return {
  default = "earth",
  clocks  = { earth = { calendar = "standard" },
              far   = { calendar = "far_world" } },
  worlds  = { far_world = "far" },
}
-- game/domains/ridge/area.lua
return area { name = "The Ridge", world = "far_world" }
```

**A medieval site.** Players see "early morning", never a number:

```lua
-- game/config/clocks.lua
return { clocks = { main = { calendar = "standard",
                             accuracy_max = "daypart" } } }
```

**A game that runs fast.** One game day in two hours at rate 12:

```lua
return { clocks = { main = { calendar = "standard", rate = 12 } } }
```

## Compatibility

- Additive. `time/clocks` is new, and preference documents gain two optional
  keys, so older records default.
- Players who never change a preference see the real UTC time.
- `time` and `date` typed alone now answer. With more words they are chat.
- A game with its own role table lacks `time.set` until it adds it.
- A game's `game/config/calendar.lua` replaces top-level keys whole.

See `help calendar`, `help areas`, `doc/lib/areas.md` and `doc/lib/prefs.md`.
