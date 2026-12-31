# Client options and size

Each connection has options the driver keeps. Read them with
`get_option(id, name)` and change them with `set_option(id, name, value)`.

- `colour`: `none`, `16`, `256` or `truecolor`.
- `utf8`: `on` or `off`. Off turns box and quote characters into ASCII.
- `reader`: `on` or `off`. Screen-reader mode.
- `width`, `height`: the window size in characters, read only. `0` means the
  client never said. Wrap with `Text.wrap_for(id, text)` and do not read the
  size yourself.
- `gmcp`, `mtts_reader`: read only, `on` or `off`.

The player's own setting always wins over what the driver detected. Players
change them with `/set`. A client that says nothing keeps the safe defaults:
no colour, ASCII, no reader mode.

Send structured data with `gmcp(id, package, value)`. It returns `false` for a
client without GMCP, so send the same facts as text too.

See `doc/contracts/efuns.md` and `doc/driver/output.md`.
