# Accounts in the standard lib

A MUD author writes no account code. `lib/std/accounts.lua`, `lib/std/login.lua`
and `lib/std/settings.lua` ship a finished system. You edit
`lib/config/accounts.lua`. The decision is in `doc/adr/0006-accounts-and-login.md`
and the driver side is in `doc/contracts/accounts.md`.

## What a player sees

1. Connect. Type an account name, or `new` to register, or `quit`.
2. Registration: choose an account name, then a password twice. The client is asked
   not to echo the password. If it cannot hide input, the player gets a warning.
3. Login: name, then password. A wrong name and a wrong password give the same
   message, after a short delay.
4. Pick a character by number or name, or type `new`. The first character of an
   account is named at once: the lib asks for the name.
5. In the game: `/quit` leaves. `/reset <name>` is for admins (below).

The first account created on an empty database gets `first_account_role`
(default `admin`) for its first character. Nobody else gets a role this way. Until
the lib has checked whether any account exists (a moment after start), `new` says
to try again.

## Settings (`lib/config/accounts.lua`)

Every key is optional. A missing key, or one of the wrong type, uses the default.
After an edit run `update("config/accounts")` or restart.

| Key | Default | Meaning |
|---|---|---|
| `multiplay` | `"characters"` | `"one"`: one connection per account (a second character is refused and its connection closed). `"characters"` and `"any"`: one account may play several characters at once. In every mode, logging in again as a character that is already online closes the old connection. |
| `providers` | `{"local"}` | Login methods. Only `"local"` (password) exists. Without it nobody can log in. |
| `roles` | player, wizard (`build`), admin (`build`, `account.reset`, `role.set`) | Role name to its permissions. |
| `role_order` | `{"player","wizard","admin"}` | Roles from lowest rank to highest. Lua tables have no order, so the order is its own list. The first role is what new characters get. Roles missing from it come last, fewest permissions first. |
| `password_min` | `10` | Shortest password (never below 8). Maximum is 200. |
| `max_characters` | `5` | Characters per account. |
| `elevated_roles` | `{"admin"}` | Choosing an existing character with one of these roles asks for the password again. |
| `reset_ttl` | `86400` | Seconds an admin's temporary password works. |
| `login_timeout` | `120` | Seconds without input before an unfinished login is closed. |
| `first_account_role` | `"admin"` | Role of the first character on an empty database. |
| `max_failures` | `5` | Failed logins for one account name before it is locked. |
| `lockout_seconds` | `300` | Length of a lockout, and the window failures are counted in. |
| `reset_limit`, `reset_window` | `5`, `3600` | One admin character may use `/reset` this many times per window. |
| `reserved_names` | `new quit system guest` | Not allowed as character names. |

Failed logins are counted per account name (existing or not) and per address (four
times `max_failures`, because addresses are shared). Replies to a failure are
delayed up to 10 seconds with `call_out`; after three failures on one connection it
is closed. `permissions` are plain strings. Only `account.reset` is checked by the
standard lib today; `build` and `role.set` are for your own code and later work.

## Commands

- `/quit`: close your connection.
- `/reset <login name or character name>`: needs a character whose role has
  `account.reset`, and a role that outranks every character on the target account.
  The command shows a temporary password once. The lib stores only its hash, marks
  it "must change" with an expiry, closes the account's connections and writes an
  `audit/` entry. At the next login the player must choose a new password before
  anything else, and is told an admin reset it and who. An account with no local
  password cannot be reset. Your role is read from the lib's own record of who is
  playing, not from anything you type.

## Where data lives

All of `account/`, `identity/`, `name/` and `audit/` belong to
`std/accounts.lua`; `master.lua` refuses save, restore and list on those prefixes
from any other file. A character's role is stored in its account record (not under
`player/`); `player/<name>` holds only game data and belongs to `std/player.lua`.
Only the accounts service the master made serves records (checked with
`object_maker`), so a builder cannot clone `std/accounts` to read hashes or forge
roles. The driver does not yet isolate builder code from the lib's tables, and
`kick`, `bind_connection` and `read_secret` are still open to any lib code.

Accounts need persistence. Without a database nobody can register.

## Changing behaviour with a trait

Override one method on the login class instead of editing `std/`:

```lua
local Mine = {}   -- lib/mud/login.lua
function Mine:greeting() self:say("Welcome to {green}My MUD{/}.\n") end
function Mine:check_password_text(pw)       -- return a message to refuse a password
  if pw:lower():find("password") then return "Pick something less obvious." end
end
traits.uses(Mine, load_object("std/login"))
return Mine
```

Then in `Master:create`, after the accounts object is made, add
`self.accounts.login_path = "mud/login"`.

Supported override points on `std/login.lua`: `greeting`, `say`,
`check_password_text`. On `std/accounts.lua`: `check_login_name` and
`check_char_name` (return a message to refuse a name). The prompts are plain
strings in the login methods.
