# Commands

One file is one command. The folder says who may run it:
`game/cmds/players/` is for everyone, `game/cmds/moderators/` for moderators
and above, and so on for each role. The folder is the role name plus `s`.

```lua
return command {
  aliases = { "w" },
  run = function(self, who, rest)
    who:show("You wave.\n")
  end,
}
```

Save it as `game/cmds/players/wave.lua`. The file name is the verb.

`run` is the only field you must give. A misspelt field is an error with a
hint: `command.alias: unknown field (did you mean 'aliases'?)`.

- `aliases`: more verbs for the command.
- `slash = true`: the verb is typed `/wave`.
- `syntax`: split the text into parts, so `cast enchant armour at heavy belt`
  gives you `ctx.args.spell` and `ctx.args.target`. See `doc/lib/commands.md`.
- `accepts = function(self, verb, rest)`: return false to leave the line
  as chat.
- Every run is counted. Commands above the lowest role are also logged.

The older class form (`inherit("lode/cmds/command")`) still works.
`doc/lib/commands.md` shows it.

You cannot take a verb that Lode already has. A player who types a verb above
their role gets chat. For a quick one-off verb, `help extending`.

See `doc/lib/commands.md`.
