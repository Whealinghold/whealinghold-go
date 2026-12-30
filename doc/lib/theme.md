# Colour themes

A player chooses the colour of each kind of output: room titles, exits, the
border of boxes. Lode ships a base list of these kinds (roles) and four
presets. A game adds its own roles and presets. The driver is not involved:
colour is policy, and the driver already turns `{red}` into the right bytes
for each client (`doc/driver/output.md`).

## Parts

- `lode/util/colour.lua`: reads the colour words a player types.
- `lode/util/theme.lua`: the roles, the presets, `Theme.paint` and `/colour`.
- `lode/defaults/theme.lua` and `game/config/theme.lua`: the game's default
  preset.
- The saved values are hidden preferences (`doc/lib/prefs.md`): one text
  value per role, `colour_<role>`, and `colour_preset`. They sit in the
  character's prefs document. `/pref` does not list them.

## Colour words

One colour is any of these (case does not matter):

| Form | Example | Becomes |
|---|---|---|
| ANSI name | `red`, `cyan` | `{red}` |
| bright ANSI | `bright_red`, `brightred`, `grey` | `{c9}`, `{c8}` |
| xterm name | `orange1`, `DeepSkyBlue1`, `grey50` | `{c214}`, `{c39}` |
| palette index | `c33` or `33` (0 to 255) | `{c33}` |
| hex | `#33aaff` | `{#33aaff}` |

An xterm name may use `_` or `-` between its words (`deep_sky_blue1`). Where
xterm repeats a name, the lowest index wins: use `c<N>` for the others. A
value may start with `bold`. A role that allows a gradient takes up to 8
colours, which Box blends left to right (`#ff0000 #0000ff`). `none` or
`default` alone means "the role's default colour". Anything else is refused
with a fixed message that does not repeat the input.

The renderer lowers colour for clients that cannot show it, so a hex value
still works on a 16-colour terminal.

## Which colour a role gets

The first of these that applies:

1. The player's own value (`/colour exits green`). `none` here means the
   role's default and skips the preset.
2. The player's preset, if it names the role. Otherwise the game's preset
   (`preset` in `game/config/theme.lua`), if the player has not picked.
3. The role's default (`default` in `Theme.role`). A role with no default has
   no colour, so output stays as plain as it was before themes.

Lode ships with no game preset, so a new player sees the role defaults.
Reader mode ignores colour, as always, and no role carries meaning by colour.

## Roles Lode ships

| Role | Default | Used for |
|---|---|---|
| `room_title` | `bold` | the room's name |
| `room_desc` | none | the room's description |
| `exits` | `cyan` | each exit |
| `room_items` | none | things lying in a room |
| `room_npcs` | none | creatures in a room |
| `room_players` | none | other players in a room |
| `box_border` | none (the box default) | the border of a box or menu |

`box_border` is the one role that allows a gradient. With no value from the
player or the preset, a box keeps the border from `game/config/box.lua`. A
border the caller passes to `Box.draw_for` always wins.

## Presets Lode ships

`ice` (frosty blues), `fire` (flame reds and oranges), `poison` (greens) and
`lode` (gold and cyan on slate). Each names every shipped role.

## Adding a role or a preset

Register from the game master's `create` (a reload of `lode/util/theme`
clears registrations, as for prefs):

```lua
local Theme = load_object("lode/util/theme")
Theme.role("shop_name", { default = "bright_magenta", help = "Shop names." })
Theme.preset("swamp", { exits = "darkolivegreen3", shop_name = "#9cff00" },
  "Mud and moss.")
```

Then paint with the role. `text` is markup, so escape player text first:

```lua
send(id, Theme.paint(player, "shop_name", escape(name)))
```

- A role name is lower-case letters and `_`. A preset name is lower case
  letters, digits and `_`, and is not `none`.
- A preset may add colours for roles of Lode or of your game, and may leave
  roles out. A bad colour in a preset or a default is an error at `create`.
- `Theme.open(player, role)` gives only the opening tag (or nil) and
  `Theme.resolve(player, role)` gives the spec, its source and its text.
- Only a player object has colours. Anything else gets the defaults.
- Set the game's starting preset in `game/config/theme.lua`:
  `return { preset = "swamp" }`.

Built-in code uses the same calls. `Room:describe` paints with
`Theme.paint(viewer, "exits", dir)`. Do not hardcode a colour for output a
player might want to change.

## `/colour`

| Command | Effect |
|---|---|
| `/colour` | list every role, its colour and where it came from |
| `/colour <role>` | show one |
| `/colour <role> <colour...>` | set it |
| `/colour <role> none` | use the role's default, ignoring the preset |
| `/colour reset <role>` | clear the player's value (the preset applies) |
| `/colour reset` | clear every colour setting |
| `/colour presets`, `/colour preset <name>` | list or pick a preset |
| `/colour preset none` | no preset (role defaults) |
| `/colour preset reset` | back to the game's preset |
| `/colour copy <character>` | take the settings of another character |

`/color` works too. A list line shows the role painted in its colour and the
colour in words, so it reads the same without colour.

## Copying between characters

Settings are per character. `/colour copy <name>` copies the colour settings
of another character on the same account, and only those. The accounts service
keeps the names of the account's characters with each live session
(`Accounts:siblings(id)`), so a name from another account is refused. The copy
makes the two characters the same: a role the source never set is cleared. The
source character's saved document is read and never written
(`lode/util/prefstore` with `readonly`), so copying cannot change it, even
while that character is online.

## Limits

- Values are per character, not per account.
- The list of the account's characters is taken when the player enters the
  world. A character made later shows up at the next login.
- A role value is up to 80 characters.
- `{/}` ends all colour, so an author's description that contains `{/}` ends
  the role's colour early. A role with no colour does not wrap its text at all.
- Box titles and the text inside a box are not roles yet.

See `help colours` (players), `help theme` (builders), `doc/lib/prefs.md` and
`doc/lib/box.md`.
