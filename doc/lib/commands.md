# Commands

A command is one file. The folder it sits in says which role may run it. All
commands inherit one ancestor, so counting and logging live in one place.

```
lib/lode/cmds/             shipped
  command.lua              the ancestor of every command
  cmd.lua                  finds the file for a verb and runs it
  players/                 every player: look.lua, get.lua, go.lua ...
  moderators/              moderators and above
  wizards/ arch_wizards/ admins/ site_owners/
lib/game/cmds/<role>s/     your commands, the same layout
```

The folder is the role name plus `s`. The roles and their order are
`role_order` in `defaults/accounts.lua` (`role-config` help). A game with its
own roles gets its own folders. A role runs the commands of its own folder
and of every lower one.

## Write a command

Describe it with `command { ... }`, as you describe a room with `room { ... }`
(ADR 0007). You need no `inherit`, no `setmetatable` and no class table.

```lua
-- game/cmds/players/wave.lua
return command {
  aliases = { "w" },            -- other verbs for it (optional)
  run = function(self, who, rest, ctx)   -- rest is the text after the verb
    who:show("You wave.\n")
  end,
}
```

`run` is the only field you must give. The constructor checks every field
when the file loads. A wrong name or type is an error that names the file and
the field, with a "did you mean" hint, as for a room:

```
game/cmds/players/wave.lua: command.alias: unknown field (did you mean 'aliases'?)
game/cmds/players/wave.lua: command.run: required
```

A command that fails to load is skipped and logged, as before.

The older class form still works, and every shipped command written in it is
unchanged. Use it when you need a class of your own, for example to share
helpers between commands:

```lua
local Command = inherit("lode/cmds/command")
local Wave = setmetatable({}, { __index = Command })
Wave.aliases = { "w" }

function Wave:run(who, rest)
  who:show("You wave.\n")
end

return Wave
```

Both forms give the same command. `command { }` is a file in a role folder,
so it is only available there (`players/`, `moderators/` and so on), not in
`game/std/`. `lode/cmds/players/brief.lua` is written in the new form, as an
example.

The file name is the verb: `wave.lua` is `wave`. It starts with a letter, then
letters, digits and `_`, at most 32 long. Fields a command may set:

| Field | Meaning |
|---|---|
| `aliases` | More verbs for the same command. |
| `slash` | `true`: typed `/wave`, never `wave`. For commands that are not words a player might chat. (ADR 0054, proposed: for controls outside the story, and plain verbs for what a character does.) |
| `perm` | A permission (`defaults/accounts.lua`). A role that has it may run the command even from below the folder. |
| `needs_room` | `false`: also runs before the player has a room (`/quit`, the staff commands). Default `true`. |
| `always` | `true`: runs even while a question is open (`/quit`). |
| `audit` | `true` or `false` to force the log line. Unset: logged for every role above the lowest. |
| `syntax` | How to split the text (see Arguments). |

Methods a command may set (in `command { }` they are fields; in the class form
they are methods):

- `run(who, rest, ctx)`: the work. `ctx.verb` is the word typed and
  `ctx.master` is the master object, for the services (`ctx.master.accounts`,
  `ctx.master.bugs`).
- `accepts(verb, rest)`: return `false` to leave the line as chat. `inventory`
  uses it so "i think so" is not a command.

## Arguments

A command that takes more than a word declares a `syntax`. The ancestor splits
the text for it (`lode/util/args.lua`) and puts the parts in `ctx.args`.

```lua
Cast.syntax = {
  first = "spell",                           -- the words right after the verb
  words = { at = "target", with = "extra" }, -- marker word -> part it starts
  need  = { "spell" },                       -- parts that must be there
}
```

`cast enchant armour at heavy belt with protection` gives
`{ spell = "enchant armour", target = "heavy belt", extra = "protection" }`.
The order of the parts after `first` is free (`with` may come before `at`).

- A marker is a whole word in any case, and always starts a new part. A name
  that holds a marker word cannot be typed. Choose markers (`at`, `with`,
  `from`, `in`) that are not part of names.
- A missing needed part shows the usage line, made from the syntax:
  `Usage: cast <spell> [at <target>] [with <extra>]`. An empty part
  (`cast heal at`), a marker twice and more than 40 words are refused.
- The values are the player's text. `escape()` them before you show them. To
  find the thing a part names, use `who.find_in(where, text)`, which already
  takes several words.
- A command with no `syntax` gets the raw `rest`, as before.

## What the ancestor does

`Command:invoke` runs for every command, so every command that runs is tracked
in one place. It counts the run in `wheal_lib_command` (label: the file name,
so an alias counts with its command) and in `wheal_lib_command_role` (label:
the role of the player). `Cmd.run` counts a slash command refused to a lower
role in `wheal_lib_command_denied`. A plain word above your role is chat and
counts nothing here. The driver already times every apply, so a slow or failing
command shows in its apply metrics. A command above the lowest role also writes
a log line (who and which command, never the arguments); set `audit` to change
that. Labels are fixed small sets: a name and a role, never a player. Add
anything else that all commands need in `invoke`, not in each file.
`Command:said` and
`Command:carried` are small helpers for commands that act on what you carry.

## Rules

- A plain word above your role is chat, as for an unknown word. (ADR 0054,
  proposed, replaces this with a typo reply.) A slash verb
  above your role is refused ("You may not do that."), never said aloud.
- A folder whose role the game does not have (no `moderator`, say) is still
  read. Its commands go to the next shipped role above that the game has.
- The folder sets who sees a command. The service behind it still checks the
  permission and does the rate limit and the audit record.
- Shipped files load first. A game file with a shipped verb, or a verb another
  file already took (by name or alias), is skipped and logged. A file that does
  not inherit the ancestor, or has a bad name, is skipped and logged.
- Commands are found at boot (`Cmd.load`). `Cmd.reload()` forgets them, and
  they are found again on the next line.
- `Cmd.add(verb, fn)` still adds a one-off verb for every player. It raises for
  a shipped verb. Prefer a file, which can have a role and aliases.

## Shipped commands

| Folder | Commands |
|---|---|
| `players/` | look, go (and every direction), get, drop, inventory, equipment, wear, remove, help, `/brief`, `/set`, `/quit`, `/bug`, `/typo`, `/idea`, `/bugs`, and the demos `/map`, `/later`, `/save`, `/recall`, `/saved` |
| `moderators/` | `/lock`, `/unlock` (need `account.lock`) |
| `admins/` | `/reset` (needs `account.reset`), `/promote` (needs `role.set`) |

`/bugs` is in `players/` because `/bugs help` is for everyone. The bug service
refuses each sub-command the player has no permission for.

`/promote` is typed from `admins/`, but the accounts service allows it only for
a role with `role.set`: `admin` and `site_owner` by default.

Not files yet: `/prompt`, `/pref` and `/colour`. They are wrapped around the
master's input in `lode/cmds/prompt.lua`.

The driver side is the efun `list_programs` (`doc/contracts/efuns.md`).

Help for builders: `help commands`.
