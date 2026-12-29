# Lib conventions

The lib is Lua, run by gopher-lua (ADR 0003). It lives in `lib/`. The driver
reads `lib/master.lua` at startup (`LIB_DIR` overrides the directory).

- **A file is a program.** It returns one class table:
  ```lua
  local Room = {}
  function Room:create() self.exits = {} end
  return Room
  ```
  The driver sets `Room.__index = Room` if you did not. Objects are made with
  `clone_object(path)`. Methods use `:` and `self`.
- **Inheritance:** `local Base = inherit("std/base")` then
  `setmetatable(Class, {__index = Base})`. Call the parent with
  `Base.method(self, ...)`.
- **State goes in fields of `self`, not in file-level locals.** `update(path)`
  replaces the code but keeps objects. Fields survive. File-level locals are
  re-created and the old copies stay with the old functions.
- **Paths** are relative to `lib/`, without `.lua`: `"std/player"`.
- **Available:** `string`, `table`, `math` and the base functions, plus the
  efuns in `contracts/efuns.md`. Not available: `os`, `io`, `debug`, `print`
  (use `log`), `load`, `dofile`.
- Lua arrays start at 1, and arrays and mappings are both tables.
- Errors in a file or an apply are logged with the file and line. They do not
  stop the driver.
- Not yet enforced: sandbox isolation between builders (they share the global
  table), memory limits, and handles for destructed objects.

## Output

Full rules in `driver/output.md` (ADR 0004).

- **Never write raw escape codes.** Use markup: `{red}`, `{#rrggbb}`, `{/}`.
  The driver converts it for each client.
- **Escape player text** before putting it in a string you send:
  `escape(line)`. Otherwise a player can type `{red}` or `{reader}`.
- **Tag decoration for screen readers.** Wrap maps, banners and rulers in
  `{visual}...{/visual}`. If the content carries information, add a spoken
  version in `{reader}...{/reader}`.
- Never use colour as the only carrier of meaning, and do not redraw output in
  place. Output only appends.

## Accessibility checklist

Check these before you merge lib code that sends text. Reader mode (ADR 0004) and the
helpers are in `std/text.lua` and `std/prompt.lua`.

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
- [ ] Prompts use the `prompt` efun, never `send`. The player's prompt is `std/prompt.lua`
      (`/prompt on|off|set <text>|reset`); it is off until the player turns it on, and the
      setting is saved per character. Do not add a second prompt line.
- [ ] Anything sent with `gmcp()` also exists as text (see `contracts/gmcp.md`, "Plain-text
      fallback").
- [ ] Player text goes through `escape()`.

## Bug reports

Player reports (`/bug`, `/typo`, `/idea`), automatic error reports and forwarding live in `std/bugs.lua`, which owns the `bug/` key family. Settings are in `config/bugs.lua`. See `doc/lib/bugs.md` (guide) and `doc/contracts/bugs.md` (contract). Rooms plug in by defining `player:location()`.
