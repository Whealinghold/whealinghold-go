# Player preferences

Each character has saved preferences. Code reads one with `Prefs.get` and a
player changes them with `/pref`. Use this instead of a new command and a new
saved field for every option.

```lua
local Prefs = load_object("lode/util/prefs")

-- In your master's create: declare an option once.
Prefs.define("show_weather", { type = "bool", default = true,
  help = "Tell me when the weather changes." })

-- Anywhere later:
if Prefs.get(player, "show_weather") then ... end
```

## Types

- `bool`: `on` or `off` (also yes, no, true, false, 1, 0).
- `int`: a whole number. Give `min` and `max`.
- `enum`: one of `values = { "short", "long" }`.
- `text`: printable ASCII. `max` defaults to 40. `check(text)` may return a
  reason to refuse it.

`after(player, value)` runs when a player sets the option.

## Game defaults

A player's own choice wins. Without one, the game default applies. Put game
defaults in `game/config/prefs.lua`, over `lode/defaults/prefs.lua`:

```lua
return { brief = true, prompt = true, prompt_format = "{room} >" }
```

An invalid default is ignored, and the option's own default is used.

## Prompt fields

The prompt is a template. Add a field a game can use:

```lua
Prefs.field("hp", function(player) return player.hp end)
```

A field returns plain text. The text is cut to 30 characters, loses control
characters, and is escaped, so it cannot inject markup. A field that raises an
error shows as nothing. `Prefs.check_template(text)` says if a template names
only known fields.

Register options and fields from your master's `create`. A reload of
`lode/util/prefs` clears them.

## Options Lode ships for the calendar

`time` (`local`, `home` or `off`) and `accuracy` (a level name) choose what
the `time` and `date` verbs show. See `help calendar`.

## Moving old data

`/prompt` and `/brief` are now short ways into `/pref`. A character's old saved
prompt and brief setting move into their preferences the first time they log
in.

See `doc/lib/prefs.md`.
