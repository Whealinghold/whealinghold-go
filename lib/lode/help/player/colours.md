# Colours

`/colour` lists the colours of your screen: room names, exits, boxes and more.
Each line shows the colour in words, and where it came from: yours, your
preset, or the default. Colour never carries meaning alone, so you lose
nothing if you leave it all as it is.

- `/colour`: list every role.
- `/colour <role> <colour>`: change one, for example `/colour exits green`.
- `/colour <role> none`: use the plain default for that role.
- `/colour reset <role>`: undo your choice. Your preset then applies.
- `/colour reset`: undo every colour choice.
- `/colour presets`: list the ready-made sets.
- `/colour preset <name>`: pick one. Try `ice`, `fire`, `poison` or `lode`.
- `/colour copy <character>`: take the colours of another character on your
  account.

## What you can type as a colour

- A basic name: `red`, `green`, `cyan`, and `bright_red` and so on.
- A 256-colour name: `orange1`, `deepskyblue1`, `grey50`.
- A number from 0 to 255 (`c33` or `33`).
- A hex code: `#33aaff`.
- Add `bold` first for bold text: `bold cyan`.

The `box_border` role takes two or more colours and blends them across the
box: `/colour box_border #ff0000 #0000ff`.

Your own choice beats your preset, and your preset beats the game's. A client
with fewer colours shows the nearest one it can. Screen-reader mode shows no
colour at all.

See also `help prefs` and `help accessibility`.
