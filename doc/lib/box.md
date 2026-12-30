# Boxes

`lode/util/box.lua` draws a bordered box around text, with an optional title.
Use it for notices, cards and menus. Do not draw a border by hand: the helper
pads by visible width and works for every client (see below).

```lua
local Box = load_object("lode/util/box")

send(id, Box.draw("The door is locked.", {title = "Notice", width = 30}))
send(id, Box.draw_for(id, "Line one\nLine two", {style = "double"}))
```

A client with UTF-8 sees:

```
┌─ Notice ───────────────────┐
│ The door is locked.        │
└────────────────────────────┘
```

## Calls

- `Box.draw(text, opts)` returns the box as a string. It ends in a newline.
  Pass it to `send`.
- `Box.draw_for(id, text, opts)` is the same, but no wider than the client's
  window. `opts.width` (default from the game config) is the most it uses. A
  client that sent no size gets `opts.width`.

## Player colours

`Box.draw_for(id, ...)` uses the player's own `box_border` colour (`/colour`,
`doc/lib/theme.md`) when they or their preset set one, and the game default
otherwise. A `border` in `opts` always wins. `Box.draw` has no player and keeps
the game default.

## Options

| Option | Meaning | Default |
|---|---|---|
| `title` | Plain text in the top border. | none |
| `width` | Width of the whole box, borders included. | 60 |
| `style` | `single`, `double` or `ascii`. | `single` |
| `border` | Border colour or gradient, or `false` for none. | blue to purple |

A title wider than the box makes the box wider. The smallest box is 6 wide.
An unknown `style` gives `single`.

## Colour and gradients

`border` colours the border glyphs. The title and the text keep the client's
colour. It takes one of:

- A name (`"cyan"`; the eight in `doc/driver/output.md`), a palette index
  (`"c33"`) or a hex colour (`"#33aaff"`): one colour for the whole border.
- A list of two or more hex colours: a gradient across the box, left to right.

```lua
Box.draw(text, {border = "#33aaff"})
Box.draw(text, {border = {"#ff5533", "#3355ff"}})           -- two stops
Box.draw(text, {border = {"#ff0000", "#00ff00", "#0000ff"}}) -- three stops
```

A gradient needs hex stops, because the driver cannot blend a name. A bad
value (a typo, one stop) is ignored and the border has no colour, so a mistake
in a config file does not break every screen with a box.

The driver lowers a colour for a client with fewer colours (truecolor, 256, 16,
then none), so a gradient looks like bands on a 16-colour client. A screen
reader never sees the border.

## The game default

The shipped defaults are in `lode/defaults/box.lua`: `style`, `width` and
`border`. A game changes them in `game/config/box.lua`, which holds only the
keys it changes (`doc/lib/layout.md`):

```lua
return { border = {"#ff5533", "#3355ff"}, style = "double" }
```

Lode ships a blue to purple gradient (`#3b82f6` to `#a855f7`). Set
`border = false` in your config for plain borders.

A call overrides the default for that box. A key you leave out uses the game
default, and `border = false` turns the colour off for one box. After an edit
run `update("game/config/box")` or restart.

## The text

`text` is markup. It wraps to fit, and `\n` starts a new line. A blank line
stays blank inside the box. Colour tags such as `{red}` work and do not count
toward the width. Escape player text before you put it in the box:

```lua
Box.draw("You say: " .. escape(line), {title = "Chat"})
```

The `title` is not escaped. Pass trusted text only.

## What each client sees

- **No UTF-8.** The driver turns the box characters into `+`, `-`, `=` and
  `|`, so the box keeps its shape. `style = "ascii"` gives the same result for
  everyone.
- **Screen reader.** The border is `{visual}`, so a reader never hears it. A box
  with a title is read as `Title:` and then the text. Do not put information
  only in the border.
- **Colour.** Only the border has colour, and only when `border` is set. A
  client with no colour gets none.

## Limits

- A word longer than the box runs over the right border.
- Wide characters (Chinese, Japanese, Korean) are counted as one column, so the
  right border can be off.
- The box is drawn once. It does not redraw when the client resizes.
