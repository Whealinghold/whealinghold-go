# Commands

One file is one command. The folder says who may run it:
`game/cmds/players/` is for everyone, `game/cmds/moderators/` for moderators
and above, and so on for each role. The folder is the role name plus `s`.

```lua
local Command = inherit("lode/cmds/command")
local Wave = setmetatable({}, { __index = Command })
Wave.aliases = { "w" }

function Wave:run(who, rest)
  who:show("You wave.\n")
end

return Wave
```

Save it as `game/cmds/players/wave.lua`. The file name is the verb.

- `aliases`: more verbs for the command.
- `slash = true`: the verb is typed `/wave`.
- `syntax`: split the text into parts, so `cast enchant armour at heavy belt`
  gives you `ctx.args.spell` and `ctx.args.target`. See `doc/lib/commands.md`.
- `accepts(verb, rest)`: return false to leave the line as chat.
- Every run is counted. Commands above the lowest role are also logged.

You cannot take a verb that Lode already has. A player who types a verb above
their role gets chat. For a quick one-off verb, `help extending`.

See `doc/lib/commands.md`.
