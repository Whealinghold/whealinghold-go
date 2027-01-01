# Player preferences

A player's options live in one place: `lode/util/prefs.lua`. A player reads and
changes them with `/pref`. Lib code reads them with `Prefs.get`. This replaces
a separate command and a separate saved field for each option.

## Parts

- `lode/util/prefs.lua`: the option schema, `get`, `set`, `reset`, the
  `/pref` command, the prompt template (`render`, `check_template`) and the
  prompt fields.
- `lode/util/prefstore.lua`: one saved document per character. It uses
  `lode/std/persistent`, so the key is
  `state/lode/util/prefstore/<character>`. The document is
  `{ v = { name = value }, migrated = true }`. A name that is absent means "use
  the default".
- `lode/cmds/prompt.lua`: wraps the master's `enter`, `input` and `disconnect`
  (as before). It sends the prompt line, routes `/prompt` and `/pref`, and
  releases the store when the player leaves.
- `lode/defaults/prefs.lua` and `game/config/prefs.lua`: game defaults.
- `Prefs.define(name, { hidden = true, ... })` keeps an option out of the
  `/pref` list. Colours use it (`doc/lib/theme.md`). `Prefs.player(id)` gives
  the player on a connection who has preferences loaded.

## Order of values

1. The player's saved value.
2. The game default (`game/config/prefs.lua` over `lode/defaults/prefs.lua`).
   A default that does not parse is ignored.
3. The default in the option's `Prefs.define` call.

## Options Lode ships

| Name | Type | Meaning |
|---|---|---|
| `brief` | bool | Travel shows only the room title and exits. |
| `prompt` | bool | Send a prompt line after each command. On by default. |
| `prompt_format` | text | The prompt template. Setting it turns `prompt` on. |
| `time` | enum | `local`, `home` or `off`: which clock the `time` and `date` verbs read (`calendar.md`). Defined in `Master:create`. |
| `report_length` | enum | `short`, `normal` or `long`: how long fight reports are. It scales the words for each second, never the floor of 12 (`report.md`). Defined in `Master:create`. |
| `accuracy` | enum | The finest time level the player wants, never finer than the clock allows. The values are the level names of `game/config/calendar.lua`, so it is defined in `Master:create` too. |

## The prompt template

The text is at most 40 printable ASCII characters. `{name}` is a field and
`{{` is one literal brace. Lode ships `{name}`, `{room}` and `{role}`. A game
adds one with `Prefs.field(name, fn)`. `fn(player)` returns text, which is cut
to 30 characters, stripped of control characters and escaped. An error in `fn`
gives an empty field. A template with an unknown field is refused when the
player sets it. The prompt itself is sent with the `prompt` efun (see
`doc/lib/conventions.md`, "Accessibility checklist").

## Loading

The values arrive asynchronously (`restore_object`). Until they do, `get`
returns the defaults. `store(player, fn)` runs `fn` when the values have
arrived. The master uses it to send the first prompt, and the player record
uses it to offer the screen-reader tip about `/brief` once.

## Moving old data

Before this, `/prompt` kept its state in
`state/lode/cmds/prompt/<character>` and `/brief` kept `brief` in the player
record. On the first load of a character with no `migrated` flag, the store
reads the old prompt state once (through a short-lived clone of
`lode/cmds/prompt`) and copies it. A saved prompt text has its braces doubled,
so it stays literal. The player record passes `brief` to `Prefs.import`, which
keeps it only if the player has no value. The record no longer writes `brief`.
The old prompt document is left in place and never read again.

## Limits

- Registrations (`define`, `field`) are file locals. Register from the master's
  `create`. An `update` of `lode/util/prefs` clears them, and a restart brings
  them back.
- A value is plain data: a boolean, a number or a string.
- There is no per-account setting. Options are per character.

See `help prefs` (players), `help pref-options` (builders), and `PrefsLaw` in
`doc/driver/laws.md`.
