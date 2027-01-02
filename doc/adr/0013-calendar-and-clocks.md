# ADR 0013: Calendar and clocks

Status: built.
Guide and format: `doc/lib/calendar.md`.
Builder help: `lib/lode/help/builder/calendar.md`. Areas are ADR 0014.

## Context

A game wants a date and a time of day. Some games want one calendar. Others
want one per world, plane or planet, with years of different length. Owners
want to change the shipped calendar by writing only what differs, to run game
time faster or slower than real time, and to say how exactly players may read
the time (a medieval game shows "early morning", not "07:42").

`conventions.md` says `std` owns relationships and events, and the game lib
owns quantities and rules. The driver already gives `time()` (unix seconds)
and `call_out`. Nothing here needs a driver change.

## Decision

- **A calendar is data and a clock is state.** A calendar says how a count of
  game seconds divides into years, months, days, hours, seasons and so on.
  It holds no state and does the arithmetic in closed form. A clock says
  which calendar, how fast, and where it is now.
- **Time is derived from the wall clock, not stored.** Game seconds are
  `anchor_game + floor((time() - anchor_real) * rate)` (plus a fixed
  offset). Only the anchor, the rate and the pause flag are saved, and only
  when staff or config change them. The clock keeps running while the server
  is down. Changing the rate re-bases the anchor at now, so the past is
  never rewritten.
- **The year is a calendar property, not a clock property.** Two planets
  around one sun share a day length and a rate. The far one gets a calendar
  with longer months. A faster rate is for games that want fast time.
- **Config owns what a site decides, the saved document owns what staff did.**
  Config owns the calendar name, rate, origin, offset and accuracy ceiling.
  The saved document owns the anchors and the pause flag. Editing config
  re-bases instead of moving the clock.
- **Accuracy is a ceiling set by the owner and a choice made by the player.**
  An ordered list of levels, each a format. The player may ask for less
  exact time, never more.
- **Binding goes through the area** (ADR 0014): room, then area, then the
  world's clock, then the site default.
- **Vocabulary is opaque.** Names, formats and levels are plain strings. The
  shipped `standard` calendar uses ordinary Gregorian names, which suit any
  genre. `TestStdIsGenreNeutral` scans `lode/calendars/`.
- **Time is not essential to play.** A broken game calendar or clock file
  never stops the boot. It is logged once and the shipped default runs. This
  differs from other configs on purpose.
- **Events are optional and bounded.** `on_hour`, `on_day` and `on_season`
  come from one timer, with a cap on subscribers and coalescing at high
  rates. They are the last part to ship.

## Consequences

- No driver change, no new efun. The saved document `time/clocks` is new and
  the prefix `time/` is protected for `lode/daemons/time.lua`.
- A game that already adds verbs `time` or `date` with `Cmd.add` stops its
  boot after the upgrade (`Cmd.add` raises on a shipped verb). The release
  notes say so. The game renames its verb.
- A game with its own role table must add `time.set` to use `/time set`.
- The default is the real UTC date at rate 1. Players who never change their
  preferences see it.

## Not decided here

- Real time zones (a clock `offset` is one fixed shift). ADR 0037 adds a
  player time zone and a `Dt` library. Whether a clock follows the player's
  zone is still not decided.
- Time in the prompt, weather, tides and NPC schedules. They are users of
  time, built later from the game lib through the events.
- A player's own home clock.
