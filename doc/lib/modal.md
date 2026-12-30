# Asking the player a question

Some code needs an answer from the player: which character, which item, yes or
no. Two helpers do this. The player's next line goes to your code as the answer.
It is not read as a command and is not said to the room.

- `lode/util/menu.lua`: show a numbered list and read the choice. Use this
  first.
- `lode/util/modal.lua`: the general mechanism under it, for any question.

## Pick an option

```lua
local Menu = load_object("lode/util/menu")

Menu.pick(player, {
  title = "Your characters",
  options = {
    { key = "hagrat", label = "hagrat (site owner)", value = 1 },
    { key = "ann",    label = "ann (player)",        value = 2 },
  },
}, self, "chosen")

function Thing:chosen(player, option, line)
  if not option then return player:tell("Cancelled.\n") end
  player:tell("You chose " .. escape(option.key) .. ".\n")
end
```

The player sees:

```
┌─ Your characters ────────────────────────────────────────┐
│ 1. hagrat (site owner)                                   │
│ 2. ann (player)                                          │
└──────────────────────────────────────────────────────────┘
Type a number or name, or 'q' to cancel:
```

`Menu.pick(player, opts, target, method)` returns `true`. Later, as its own
call, `target:method(player, option, line)` runs.

- `opts.options` is 1 to 50 tables. Each has a `key` (the short name the player
  can type), a `label` (what is shown) and any `value` you want back.
- `option` is the table you gave for the choice, or `nil` if the player
  cancelled.
- `opts.title` and `opts.prompt` are optional. All text is plain and is
  escaped for you.
- The player may answer with the number, the key, or the start of a key that
  fits one option only. `?` shows the list again. `q` or `cancel` cancels, so
  those two cannot be keys.
- A wrong answer says "No such choice." and asks again. The question stays
  until the player answers or cancels.
- The list is drawn with `Box`, so it follows the game's border settings
  (`doc/lib/box.md`). A client with no UTF-8 gets ASCII borders, and a screen
  reader hears the title and the numbered lines.
- Wrong arguments raise an error: no options, more than 50, a missing key or
  label, the key `q`, or a method the target does not have.

Choices are matched against your options only. The line is never run as code.

## Any question

```lua
local Modal = load_object("lode/util/modal")

Modal.push(player, self, "answer", { item = sword })

function Thing:answer(player, line, state)
  if line == "" then return true end -- ask again
  -- use line and state
end
```

`Modal.push(player, obj, method, state)` makes `obj:method(player, line, state)`
take the player's next line. `obj` is a live object or a loaded program. The
method is looked up when the line arrives.

- A handler that returns `true` keeps the question open. Anything else ends it.
  So a handler that forgets cannot trap a player.
- Questions nest. A handler may push another one: the new one gets the next
  line, and the old one waits. There can be 8 at once.
- `Modal.pop(player)` ends the newest, `Modal.clear(player)` ends all, and
  `Modal.depth(player)` counts them.
- A handler that raises an error, or whose object is destructed, ends its
  question. The player is told it was cancelled.
- `/quit` always works. Every other line, including slash commands, goes to the
  question.

## Limits

- Questions are not saved. They end when the player leaves, and when someone
  runs `update("lode/util/modal")`.
- There is no timeout. Offer a way out (`Menu` always does). The driver's idle
  timeout (`-idle-timeout`) still disconnects a player who goes away.
- This is for players in the game. The login flow (`lode/daemons/login.lua`)
  has its own prompts and does not use it yet.
- Hidden input (a password) is not offered. Use `read_secret`
  (`doc/contracts/efuns.md`).
