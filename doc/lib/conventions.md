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

## Bug reports

Player reports (`/bug`, `/typo`, `/idea`), automatic error reports and forwarding live in `std/bugs.lua`, which owns the `bug/` key family. Settings are in `config/bugs.lua`. See `doc/lib/bugs.md` (guide) and `doc/contracts/bugs.md` (contract). Rooms plug in by defining `player:location()`.
