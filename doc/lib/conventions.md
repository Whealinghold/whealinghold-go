# Lib conventions

The lib is Lua, run by gopher-lua (ADR 0003). It lives in `lib/`. The driver
reads `lib/game/master.lua` at startup (`-master` and `LIB_DIR` override it). Shipped code is in
`lib/lode/`; your game is in `lib/game/`. Read `layout.md` first.

- **A file is a program.** It returns one class table:
  ```lua
  local Room = {}
  function Room:create() self.exits = {} end
  return Room
  ```
  The driver sets `Room.__index = Room` if you did not. Objects are made with
  `clone_object(path)`. Methods use `:` and `self`.
- **Inheritance:** `local Base = inherit("lode/std/room")` then
  `setmetatable(Class, {__index = Base})`. Call the parent with
  `Base.method(self, ...)`.
- **State goes in fields of `self`, not in file-level locals.** `update(path)`
  replaces the code but keeps objects. Fields survive. File-level locals are
  re-created and the old copies stay with the old functions.
- **Paths** are relative to `lib/`, without `.lua`: `"lode/std/player"`.
- **Available:** `string`, `table`, `math` and the base functions, plus the
  efuns in `contracts/efuns.md`. Not available: `os`, `io`, `debug`, `print`
  (use `log`), `load`, `dofile`.
- Lua arrays start at 1, and arrays and mappings are both tables.
- Errors in a file or an apply are logged with the file and line. They do not
  stop the driver.
- Not yet enforced: sandbox isolation between builders (they share the global
  table), memory limits, and handles for destructed objects.

## What `std` may and may not own

`std` gives game libs the basic mechanics (parties, and others later) without fixing the shape
of a game. The rule: **`std` owns relationships and events. The game lib owns quantities and rules.**

`std` may hold:
- **Relationships and identity:** who is in a party, who leads it, who invited whom, ids.
- **Events** with a default that does nothing, such as `on_party_join(party, who)`. A game lib
  overrides the ones it cares about.
- **Policy functions with a dull default** that a game lib replaces, such as `can_join` or
  `max_size`. Std calls them and never reads a stat to decide.
- **One opaque slot** for plain data (for example `self.game`) that the game lib fills in. Std
  saves it through `lode/std/persistent` and never looks inside.

`std` must not hold:
- **Quantities:** `hp`, `level`, `xp`, `mana`, damage, armour, skills, classes, or any number
  whose meaning a game defines. If std needs a number, it asks a hook.
- **Rules of play:** combat rounds, XP splits, loot rules, death. Std may call a hook where
  these would happen. It does not decide them.

A game lib plugs in by subclassing (`inherit`), by adding its own traits (`uses`), and by
overriding hooks. See `traits.md`.

Worked example: species, tags and slots (`species.md`, `slots.md`, ADR
0012). A body is a relationship, so `std` owns it: which slots a creature has,
which item covers which slot, and the hooks `can_wear` and `on_wear` with dull
defaults. Tags and a species' `game` table are opaque, so `std` stores them
and never reads them. Armour values, fit and what a tag means stay in the game
lib. **`std` is genre-neutral:** kinds, layers and tags are opaque strings, no
genre word appears in `std` code, and a game adds its own vocabulary in
`game/config/slots.lua`, `tags.lua` and `game/species/`.

Checks for a new `std` feature:
1. Does it store anything a game could count or compare? Move that to a hook or the opaque slot.
2. Does every hook have a default and a test that std calls it?
3. Could two different games use it with different stats and no change to `std`?

## Output

Full rules in `driver/output.md` (ADR 0004).

- **Never write raw escape codes.** Use markup: `{red}`, `{#rrggbb}`, `{/}`.
  The driver converts it for each client.
- **Escape player text** before putting it in a string you send:
  `escape(line)`. Otherwise a player can type `{red}` or `{reader}`.
- **Tag decoration for screen readers.** Wrap maps, banners and rulers in
  `{visual}...{/visual}`. If the content carries information, add a spoken
  version in `{reader}...{/reader}`.
- **Model replies are untrusted.** Ask a model through `lode/daemons/llm.lua` (`doc/lib/llm.md`): it escapes the reply and falls back to fixed text. A reply never decides a rule or a permission.
- **Boxes:** `lode/util/box.lua`. `Box.draw(text, {title, width, style})` or
  `Box.draw_for(id, text, opts)` (sized to the client's window). Styles are
  `single`, `double` and `ascii`. The border is `{visual}` and the title has a
  spoken twin, so do not draw boxes by hand. Escape player text first.
- **Questions:** to ask the player to pick something, use `lode/util/menu.lua`
  (`Menu.pick`), and for any other question `lode/util/modal.lua`. Do not read
  the next line of input yourself. See `doc/lib/modal.md`.
- **Colour a player may want to change** goes through a role:
  `Theme.paint(player, "exits", text)` (`lode/util/theme.lua`,
  `doc/lib/theme.md`), not a hardcoded tag.
- Never use colour as the only carrier of meaning, and do not redraw output in
  place. Output only appends.

## Accessibility checklist

Check these before you merge lib code that sends text. Reader mode (ADR 0004) and the
helpers are in `lode/util/text.lua` and `lode/cmds/prompt.lua`.

- [ ] Every `{visual}` block that carries information has a `{reader}` twin within three
      lines. A test (`driver/internal/render/a11y_lint_test.go`) fails the build if not.
      Pure decoration (a ruler) may end its line with `-- a11y:decorative`.
- [ ] Numbers with a maximum use `Text.pair("HP", 20, 30)`: "HP 20/30" on screen, "HP 20 of 30"
      for a reader. `Text.of(20, 30)` gives just "20 of 30".
- [ ] Long text goes through `Text.wrap_for(id, text)`. It wraps to the client's NAWS width
      (no wrap if the client sent none), counts only visible characters and drops the half
      of `{visual}`/`{reader}` the client will not see. Wrap before you add a prefix you
      do not want wrapped, and not twice.
- [ ] No blank-line padding, no output that only works if redrawn in place, no colour as the
      only signal ("{red}Danger{/}" needs the word).
- [ ] Prompts use the `prompt` efun, never `send`. The player's prompt is `lode/cmds/prompt.lua`
      (`/prompt on|off|set <text>|reset`, a short way into `/pref`); it is on by default,
      a player can turn it off, and the setting is saved per character. Do not add a second prompt line.
- [ ] A setting a player can change is a preference (`lode/util/prefs.lua`, `doc/lib/prefs.md`), not
      a new command with its own saved field.
- [ ] Rooms are shown only through `Room:describe` (`player:see_room()` for a player). Reader
      mode gets an exits sentence ("Exits: north and south.", `Text.list`) and no padding.
      Recommend `/brief on` to readers: moving shows only the room title and exits, and `look` is always
      full. Use `see_room()` after a teleport so brief mode is respected.
- [ ] Fight text goes through `lode/util/report.lua` (`self:event{...}` in an
      encounter, `doc/lib/report.md`), or `Report.check` passes in your test.
      No timer or countdown text, and one short sentence to an event.
- [ ] Anything sent with `gmcp()` also exists as text (see `contracts/gmcp.md`, "Plain-text
      fallback").
- [ ] Player text goes through `escape()`. An emoji never carries meaning alone (`emoji.md`).

## Bug reports

Player reports (`/bug`, `/typo`, `/idea`), automatic error reports and forwarding live in `lode/daemons/bugs.lua`, which owns the `bug/` key family. Settings are in `game/config/bugs.lua` over `lode/defaults/bugs.lua`. See `doc/lib/bugs.md` (guide) and `doc/contracts/bugs.md` (contract). Rooms plug in by defining `player:location()`.

Read receipt: VWBFVXB4
