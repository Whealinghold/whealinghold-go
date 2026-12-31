# Boxes

`lode/util/box.lua` draws a bordered box around text, with an optional title:

    local Box = load_object("lode/util/box")
    send(id, Box.draw("The door is locked.", {title = "Notice", width = 30}))
    send(id, Box.draw_for(id, text, {border = {"#ff5533", "#3355ff"}}))

- `Box.draw(text, opts)` returns the box. Pass it to `send`.
- `Box.draw_for(id, text, opts)` is the same, but never wider than the client's
  window. `width` is then the most it uses.

## Options

- `title`: plain text in the top border. It is not escaped, so pass trusted
  text. A title wider than the box widens it.
- `width`: the whole box, borders included. The game default is 60.
- `style`: `single`, `double` or `ascii`. The game default is `single`.
- `border`: the border colour (below), or `false` for none. Lode ships a blue
  to purple gradient.

A key you leave out uses the game default. `text` is markup and wraps to fit.
Escape player text first, as for `send`.

## Colour

`border` colours only the border. Give one colour, as a name (`"cyan"`), a
palette index (`"c33"`) or hex (`"#33aaff"`). Or give a gradient as a list of
two or more hex colours, blended left to right:

    Box.draw(text, {border = "#33aaff"})
    Box.draw(text, {border = {"#ff0000", "#00ff00", "#0000ff"}})

A gradient needs hex colours. A bad value is ignored and the box has no colour,
so a typo does not break a screen.

## The game default

Set the defaults for every box in `game/config/box.lua`, with only the keys you
change:

    return {border = {"#ff5533", "#3355ff"}, style = "double", width = 50}

A call overrides the default for that box. `border = false` turns the colour
off for one box. After an edit run `update("game/config/box")`.

## Every client

You do not handle clients yourself:

- No UTF-8: the borders become `+ - |`.
- Fewer colours: the colour is lowered to the nearest, then dropped.
- Screen reader: no border. The reader hears the title, then the text.

Do not put information only in the border.

## Limits

A word longer than the box runs over the right border. Wide characters (CJK)
count as one column. The box does not redraw when the window changes.

See `doc/lib/box.md`.
