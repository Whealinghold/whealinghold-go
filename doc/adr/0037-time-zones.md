# ADR 0037: Time zones and real dates

Status: proposed. Nothing is built. Owner: Andy.

## Context

Lode stores real times as unix seconds (`time()`, ADR 0013, ADR 0036's
ledger). It has no way to show one to a player in the player's own time. A
bank statement, a mail, a bug report, a ban that ends, a "last seen", a daily
reward: each needs "what time is this for me?". The owner wants players to set
their time zone, and wants it **easy for an author** to show a date in a
player's local time without knowing how time zones work.

Facts we checked:

- `time()` returns the current unix time in seconds, which is UTC
  (`doc/contracts/efuns.md`). The lib has no `os` (`doc/lib/conventions.md`),
  so it cannot turn an instant into a date. gopher-lua has no time zone data.
- The driver has no time zone code. Go 1.27 has `time.LoadLocation`, and the
  `time/tzdata` package embeds the IANA database in the binary, so a driver
  does not depend on the host's `/usr/share/zoneinfo`.
- Player options are **preferences** (`doc/lib/prefs.md`): one document for
  each character, a value that is a boolean, a number or a string, a default
  from `game/config/prefs.lua`, and `/pref`. There are no per-account options.
  The `time` pref there chooses a game clock, not a zone.
- ADR 0013 (calendars and clocks) is built. Its default clock is the real UTC
  date at rate 1, and a clock `offset` is one fixed shift. It lists "real time
  zones" as **not decided.**
- `lode/util/timefmt.lua` renders a format such as `{year}`, `{month_name}`,
  `{hour}` from a table of fields. A real date in a zone can produce the same
  table, so it reuses the formatter and the `texts` rule (words are data).
- `AGENTS.md`: code goes in Go only if it is a pure function of plain data, a
  security boundary or too costly. A time zone conversion is a pure function of
  plain data and a database that Lua does not have. Every new efun is a
  contract that each VM must bind.
- ADR 0036 keeps the ledger by UTC day and says statement dates are UTC.

## Decision

### The rules

These are the industry rules for time, and Lode follows all of them.

1. **Store instants in UTC.** A time in a saved document, a key or a message is
   an integer unix second. Never a local time, never an offset, never a string
   such as "3pm". Sort, compare and subtract instants.
2. **Store the player's zone as an IANA id,** such as `Europe/London`. Never an
   offset (`+01:00`), which is wrong half of the year, and never an
   abbreviation (`EST`, `BST`), which is ambiguous (`CST` is three zones).
3. **Convert at the edge,** when text is built for one player, with the time
   zone database. Nobody does `t + 3600`. A zone's rules change (laws, summer
   time), so the id is stable and the offset is looked up for that instant.
4. **Calendar arithmetic is not second arithmetic.** "Tomorrow" is not
   `t + 86400`: a day is 23 or 25 hours when the clocks change. `Dt.add_days`
   and `Dt.start_of` work in the zone.
5. **A local time may not exist, or may exist twice,** when the clocks change.
   Turning a local time into an instant follows one stated rule (below).
6. **A bad or removed zone never breaks the game.** The player's text falls
   back to the game's zone, and the lib logs it once.

### Three efuns

The driver gains three pure efuns (`doc/contracts/efuns.md` first, then the
code, and the `vm/fake` binding). They use Go's `time` package with
`time/tzdata` embedded. No state, no I/O, no clock, so they are safe in the
loop.

| Efun | Returns |
|------|---------|
| `time_parts(t, zone)` | A table for instant `t` in `zone` (`nil` means `"UTC"`): `year, month, day, hour, min, sec, wday, yday, offset, abbr, dst, zone`. `wday` is 1 for Monday to 7 for Sunday. `offset` is seconds east of UTC. `abbr` is the zone's abbreviation, and may be a number such as `+03` where the zone has no letters. |
| `time_from_parts(parts, zone)` | The instant for a local time in `zone`, and a second value: `"ok"`, `"gap"` (the time did not exist) or `"overlap"` (it happened twice). |
| `time_zones()` | The sorted list of zone ids the driver knows. |

- **The rule for a local time.** Follow the `compatible` rule that the
  Temporal and Java standards use. An **overlap** (the clocks went back) gives
  the **earlier** instant. A **gap** (the clocks went forward) moves **forward**
  by the length of the gap. The second value says which happened, so a caller
  may ask the player.
- **Errors.** An unknown zone, a `t` outside years 1 to 9999, or a parts table
  that is not whole numbers in range, raises a clear error (`bad_zone`,
  `out_of_range`). The lib catches it.
- **Cost.** Locations are cached in the driver. A call is cheap against the
  1 s limit, and the zone list is built once at start.
- **Database age.** The data comes from the Go release that built the driver,
  so a rebuild brings new rules. `doc/driver/operations.md` says so, and the
  release notes name the tzdata version. A saved zone id stays valid, because
  old ids are kept as links.
- **Why Go.** Lua has neither the rules nor a way to read them. The function is
  pure and small, and it is the case `AGENTS.md` allows for Go. It is three
  efuns, not a library of them.

### The standard lib: `lode/util/datetime.lua`

Authors never call the efuns. They use `Dt`, which is `require`d like `Text`.

    local Dt = load_object("lode/util/datetime")

    Dt.format(t, who, style)     -- text for a player: "2 January 2027, 14:05"
    Dt.parts(t, who)             -- the fields, for Timefmt or your own text
    Dt.zone(who)                 -- "Europe/London": the player's zone id
    Dt.ago(t, now)               -- "3 days ago": no zone is needed
    Dt.start_of(t, "day", who)   -- the instant the player's day began
    Dt.add_days(t, n, who)       -- the same local time n days on, across DST
    Dt.to_instant(parts, who)    -- local time to instant, plus "ok"|"gap"|"overlap"
    Dt.day_key(t)                -- "20270102": the UTC day, for a storage key

- **`Dt.parts` maps the names.** `time_parts` uses short names (`min`,
  `sec`, `wday`), and `lode/util/timefmt.lua` reads `minute`, `second` and
  `weekday`. `Dt.parts` copies the table and renames those three, so
  `Timefmt.render` gets the names it already knows. The efun keeps its own
  names.

- **`who` is a player, a zone id, or `nil`.** A player gives their zone. A zone
  id gives that zone. `nil` gives the game's zone. So `Dt.format(entry.t, p)`
  is the one line a typical author writes.
- **`style`** is a name in `texts.datetime`: `date`, `time`, `datetime` (the
  default), `short`. Each is a format for `Timefmt.render`, with the existing
  tokens (`{year}`, `{month_name}`, `{day}`, `{hour}`, `{minute}`) and two new
  ones, `{offset}` ("UTC+1", "UTC+5:30") and `{zone}` (the id's city, "London").
  A game renames or replaces a style as data. A style the game never defines
  falls back to the Lode default.
- **Words are data.** Month and weekday names come from `texts.datetime`, so a
  game in another language or setting changes them in one file. The defaults
  are English.
- **Accessible by default.** The styles say the date in words and digits a
  listener can follow ("2 January 2027, 14:05"), never a symbol form such as
  `02/01/27` that reads two ways. The abbreviation (`BST`) is not in any style:
  a reader says it as a word. A list of dates names the zone **once, in its
  heading**, not on every line: "Times are in your time zone, London."
- **`Dt.format` never raises.** A bad zone falls back to the game zone. A bad
  instant gives the text in `texts.datetime.unknown`.
- **Relative time.** `Dt.ago` gives "just now", "5 minutes ago", "3 days ago",
  "about 2 months ago", in words and one unit. It is short and zone-free,
  which suits a list of recent things.
- **Calendar arithmetic and day starts** use `time_parts` and
  `time_from_parts`, so a daily reward that resets "at the player's midnight" is
  `Dt.start_of(now, "day", p)`, correct on a 23 hour day. Units in v1 are `day`
  and `month` (`Dt.start_of`), and days (`Dt.add_days`).
- **Storage keys stay UTC.** `Dt.day_key` is for partitioning data (ADR 0036's
  ledger). A player-visible "day" uses the player's zone. The two never mix.
- **A lint** (`Lint.register("datetime", fn)`) warns about: a `texts.datetime`
  style with an unknown token or no closing brace; a `texts.datetime` name that
  has no default; a game `zone` that is not in `time_zones()`.

### The player's zone: a preference

One new preference, `timezone`, in `lode/util/prefs.lua` (the rules of
`doc/lib/prefs.md` apply). It is a string, the zone id, with a check.

- **Order of values (`prefs.md`):** the player's saved zone; the game's
  default, `zone` in `game/config/time.lua` (Lode's default is `UTC`);
  `UTC`.
- **`/pref timezone`** with no value says the current zone, and how to set it.
  **`/pref timezone London`** finds a zone. Setting is forgiving and exact:
  - An exact id (`Europe/London`), in any case, is taken.
  - Otherwise the words match the **city** part of every id (`London`,
    `new york`, `Kolkata`). One match is taken. More than one (a city name
    that two zones share) gives one sentence that lists up to five ids for the
    player to choose from.
  - No match suggests the nearest ids through `lode/util/suggest.lua`.
  - The reply always says the result in words and shows a sample: "Your time
    zone is now Europe/London. It is 14:05 there."
  - A saved value is the canonical id, so a typo never reaches the store.
- **`/pref timezone off`** is not a value. The zone is never empty. `/pref
  timezone reset` returns to the game's default.
- **Prefs `check` is built.** `Prefs.define(name, { type = "text", check =
  fn })` refuses a value that `check` rejects, with its sentence. The prompt
  template already uses it (`lib/lode/util/prefs.lua`). Only
  `doc/lib/prefs.md` changes, to describe the field.
- **Per character.** Prefs are per character, so a player with several
  characters sets the zone on each. A copy (as `/colour` does) is a later step.
- **The client may suggest, never decide.** A GMCP package `Lode.Client.Zone`
  (client to server, `{ "zone": "Europe/London" }`) lets a client that knows
  its zone (the browser client of ADR 0031 does, Mudlet does not) say it.
  The lib **saves nothing** from it. A player with no saved zone hears one
  line, once: "Your client says your time zone is Europe/London. Type `/pref
  timezone Europe/London` to use it." A zone is a location hint, so the player
  chooses. The contract, `doc/contracts/gmcp.md`, is changed first.
- **A saved zone that no longer loads** uses the game's zone and is logged once
  for the character, as in rule 6.

### Users of time in Lode

- **ADR 0036 (banks) is amended:** a statement's dates are in the **player's
  zone**, and the heading names it once ("Times are in your time zone,
  London."). The ledger stays partitioned by **UTC** day with UTC `t` on every
  entry, so retention and keys do not move when a player changes zone.
  `statement days 7` counts 24 hour periods back from now, and the first line
  still says the dates that result. "Statement in the player's own time zone" is
  removed from its "Not decided".
- **Mail, bug reports, bans, "last seen" and any future list of times** call
  `Dt.format` or `Dt.ago`. They store UTC seconds, as they do today.
- **Calendars (ADR 0013).** The default clock is the real UTC date. Whether a
  clock can follow the player's zone (`zone = "player"` in place of a fixed
  `offset`) is not decided here. The verbs `time` and `date` keep the game's
  clock as now.
- **The event pipeline (ADR 0020), stats (ADR 0015) and the rest** store UTC
  seconds and show them through `Dt`.

## Consequences

- One driver change: three efuns, the embedded tzdata, a zone list, and their
  contract, the `vm/fake` binding and laws. The binary grows by about 450 KB
  for the embedded database.
- The lib work is `lode/util/datetime.lua`, `texts.datetime`, the `timezone`
  preference (with the `check` that `Prefs` already has), the `/pref`
  wording, `game/config/time.lua`, the GMCP hint, a lint, a guide in
  `doc/lib/` and a builder help topic that shows the one-line use.
- Amendments: `doc/contracts/efuns.md`, `doc/contracts/gmcp.md`,
  `doc/lib/prefs.md`, ADR 0036 (statement dates), and ADR 0013's "Not decided"
  gains a pointer.
- Needs laws and tests (through `scripts/capped`, `AGENTS.md`):
  - **Fixed vectors** for `time_parts` in many zones at chosen instants:
    London, New York, Sydney (southern summer), Kolkata (+5:30), Kathmandu
    (+5:45), Lord Howe (a 30 minute change), and a zone that skipped a day
    (Pacific/Apia, 2011). Both sides of each change in 2027.
  - **Round trip:** `time_from_parts(time_parts(t, z), z)` returns `t` for every
    `t` except in an overlap, where it returns the earlier instant and says
    `"overlap"`.
  - **Gap and overlap** are reported, and a gap moves forward by its length.
  - **Order:** two instants keep their order in every zone, and the offset
    changes only at a known change.
  - **`Dt` laws:** `Dt.format` never raises, for any input, and a bad zone
    falls back; `start_of` and `add_days` on a 23 and a 25 hour day; a style
    with every token; a renamed month; the prefs value path (exact, city, many,
    none, reset, a value that later stops loading).
  - The same vectors run against the `vm/fake` binding, and the GMCP hint never
    writes a preference.
- Metrics: none new.
- Accessibility: dates in words, one zone statement in a heading, no
  abbreviation, no symbol date, a relative form for lists, and a sentence that
  shows the result of `/pref timezone`.

## Not decided here

- **A player's zone kept for the account,** not each character, and a copy
  between characters.
- **12 or 24 hour clocks and languages.** The styles are data, so a game picks
  one. A per-player choice is a later preference.
- **Clocks that follow the player's zone** (ADR 0013).
- **Scheduled events in a zone** ("every day at 8:00 for the player"). They
  store a zone and a local rule, and are not an instant. A game writes them with
  `Dt.to_instant` for now.
- **Leap seconds.** Unix time has none, and Lode does not add any.
- **Picking a zone from a list of countries** when the city is not known.
