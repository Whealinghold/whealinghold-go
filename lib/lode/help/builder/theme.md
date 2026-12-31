# Colour themes

Players choose the colour of each kind of output with `/colour`. A role is one
kind of output, and a preset is a named set of colours for roles. Lode ships
roles for rooms and boxes, and four presets: `ice`, `fire`, `poison`, `lode`.
You can add your own.

```lua
local Theme = load_object("lode/util/theme")

-- In your master's create:
Theme.role("shop_name", { default = "bright_magenta", help = "Shop names." })
Theme.preset("swamp", { exits = "darkolivegreen3", shop_name = "#9cff00" },
  "Mud and moss.")

-- Anywhere later. Escape player text first:
send(id, Theme.paint(player, "shop_name", escape(name)))
```

- A role has an optional `default` colour. With none, the text is not
  coloured. `gradient = true` lets the role take several colours.
- A preset names the roles it colours. Others keep their default.
- Colours are basic names, 256-colour names, `c0` to `c255` or `#rrggbb`.
- Set the preset new players start with in `game/config/theme.lua`:
  `return { preset = "swamp" }`.
- Use a role for any output a player might want to recolour. Do not write a
  colour tag for it by hand.

Register from your master's `create`. A reload of `lode/util/theme` clears
registrations.

See `doc/lib/theme.md`.
