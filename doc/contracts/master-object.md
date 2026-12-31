# The master object

The master object is the lib's entry point. The four required applies
(`connect`, `input`, `disconnect`, `heartbeat`) are in `applies.md`. This file
covers the optional `valid_*` hooks. The optional `lib_error` apply (see `applies.md`)
is not a `valid_*` hook: it fails open, because it only reports.

The optional `gmcp`, `resize` and `mssp` applies (client protocols) are in `applies.md`.

## `valid_*` hooks

Before a sensitive action, the driver asks the master whether it is allowed.
The hooks are how a lib has privilege levels (player, wizard, admin, and so on).
The driver does not define roles, ranks or names. It only asks.

Rules:

1. **Every hook is optional.** If the master has no such function, the action
   is allowed. A lib with no privilege levels needs no hooks.
2. **A hook returns a boolean.** `true` allows the action. `false` or `nil`
   denies it, and the efun raises an error. Any other value, or an error inside
   the hook, also denies it, and the driver logs it. A broken hook fails closed.
3. **Hooks run in the same apply** as the efun that triggered them. They are
   subject to the time limit and the other runtime rules (`doc/driver/runtime.md`).
4. **Hooks must not block or call efuns that block.** They decide, nothing more.

| Hook | Asked by | Meaning |
|---|---|---|
| `valid_save(self, caller, key)` | `save_object` | May `caller` write `key`? |
| `valid_restore(self, caller, key)` | `restore_object` | May `caller` read `key`? |
| `valid_list(self, caller, prefix)` | `list_objects` | May `caller` list the keys under `prefix`? |
| `valid_shutdown(self, caller)` | `shutdown` efun | May `caller` stop the driver? Unlike the other hooks, **no hook means no**: stopping the game is closed until the lib allows it. |
| `valid_connect(self, ip)` | A client connects | May a client at address `ip` (no port, as `peer_address` shows it) connect? |
| `valid_model(self, caller, kind, request)` | `llm_complete`, `decide` | May `caller` make this model call? `kind` is `"llm"` or `"decide"`. A denial is delivered as `err = "refused"`, not raised. See `llm.md` and `decide.md`. |
| `valid_idp(self, caller, provider)` | `idp_begin`, `idp_password` | May `caller` start a sign-in with `provider`? Like `valid_shutdown`, **no hook means no**: external identity is closed until the lib allows it. The standard master allows only `lode/daemons/login.lua`. |

`valid_connect` has no `caller`: it is asked by the driver, not by an efun. It runs as its
own apply, before `connect`, so it is under the usual time limit, and efuns that save or
start background work fail inside it. A refused client is told "You are not allowed to
connect.", then closed. The lib never hears of it: no `connect`, `input` or `disconnect`.
An error counts as a refusal and goes to `lib_error`. The hook sees only the address, so
make it fast: a list in memory, not a database call. It runs after the driver's own
per-address connection limit (`-max-conn-per-ip`), which needs no lib.

`lib/lode/master.lua` has a working policy (a `PROTECTED` table of prefix to owning file):
`player/` belongs to `lode/std/player.lua`, `state/` to `lode/std/persistent.lua`, and
`account/`, `identity/`, `name/` and `audit/` to `lode/daemons/accounts.lua`.
The `time/` prefix (the saved clocks, `doc/lib/calendar.md`)
belongs to `lode/daemons/time.lua`, and the master forwards `save_failed` for
`time/` keys to it. It also refuses a listing whose prefix could match a
player key (`""`, `"pl"`, `"player/a"`), because key names reveal which players
exist. `valid_list` is separate from `valid_restore` for this reason: a prefix
is not a key, so a rule written for keys would miss `""`.

`caller` is the lib file of the code that called the efun, as a path such as
`"lode/std/player.lua"` (`"lode/master.lua"` for the shipped master, whose code a game master inherits). The driver sets it
when it loads a file and the lib cannot change it. It is the nearest Lua
function on the call stack, so Go functions such as `pcall` are skipped.

What it does not do: if `lode/std/player.lua` has a function `Player:save(key)` that
saves any key it is given, builder code can call that function. The hook cannot
see that. Keep such functions narrow, and let the policy name the files that may
use a prefix.

A hook may not call `save_object` or `restore_object`. If it does, the call
fails, the hook fails, and the action is denied.

Hooks for file access (`valid_read`, `valid_write`) are **not implemented**. No file efun exists yet, so there is nothing for them to guard. They ship in the same change as the first file efun. Do not call them: the driver never does.

```lua
-- Only lode/std/player.lua may write player files.
function Master:valid_save(caller, key)
  if key:find("^player/") then return caller == "lode/std/player.lua" end
  return true
end
```

## Seeding the first privileged user

Someone must hold the highest role on a new game. The driver does not decide
who. The lib can create that user on first boot, or read a name that the driver
passes through from config (for example `SITE_OWNER`). Roles themselves are
saved as data in the lib's own objects (`doc/driver/persistence.md`).
