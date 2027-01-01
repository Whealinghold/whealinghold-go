# Accounts in the standard lib

A MUD author writes no account code. `lib/lode/daemons/accounts.lua`, `lib/lode/daemons/login.lua`
and `lib/lode/daemons/settings.lua` ship a finished system. You override settings in
`lib/game/config/accounts.lua` (the shipped values are in `lib/lode/defaults/accounts.lua`; see `doc/lib/layout.md`). The decision is in `doc/adr/0006-accounts-and-login.md`
and the driver side is in `doc/contracts/accounts.md`.

## What a player sees

1. Connect. Type an account name, or `new` to register, or `quit`.
2. Registration: choose an account name, then a password twice. The client is asked
   not to echo the password. If it cannot hide input, the player gets a warning.
3. Login: name, then password. A wrong name and a wrong password give the same
   message, after a short delay.
4. Pick a character by number or name, or type `new`. The first character of an
   account is named at once: the lib asks for the name.
5. In the game: `/quit` leaves. A player who drops or quits in a fight is held
   in it for a while (`linkdead_seconds`). Logging in again returns to the same
   character, with "Welcome back. Your connection was lost." Outside a fight
   the character leaves at once. `/reset`, `/lock` and `/unlock` are for
   staff, and `/promote` is for the site owner (below).

The first account created on an empty database gets `first_account_role`
(default `site_owner`) for its first character: whoever registers first on a new
game owns the site. Everyone after that is a `player`. Nobody else gets a role this
way. Until the lib has checked whether any account exists (a moment after start),
`new` says to try again. Only a site owner or an admin can change roles (see "Roles").

## Settings (`lib/game/config/accounts.lua` over `lib/lode/defaults/accounts.lua`)

Every key is optional. A missing key, or one of the wrong type, uses the default.
A game key replaces the whole shipped value (give a full list for `providers`, not a patch). After an edit run `update("game/config/accounts")` or restart.

| Key | Default | Meaning |
|---|---|---|
| `multiplay` | `"characters"` | `"one"`: one connection per account (a second character is refused and its connection closed). `"characters"` and `"any"`: one account may play several characters at once. In every mode, logging in again as a character that is already online closes the old connection. |
| `providers` | `{"local"}` | Login methods. Only `"local"` (password) exists. Without it nobody can log in. |
| `roles` | The six roles in "Roles" | Role name to its permissions. |
| `role_order` | `{"player","moderator","wizard","arch_wizard","admin","site_owner"}` | Roles from lowest rank to highest. Lua tables have no order, so the order is its own list. The first role is what new characters get. Roles missing from it come last, fewest permissions first. |
| `password_min` | `10` | Shortest password (never below 8). Maximum is 200. |
| `max_characters` | `5` | Characters per account. |
| `elevated_roles` | `{}` | Roles that ask for the password again when a character is chosen, after the player has already logged in. Off by default; a game that wants it lists the roles, for example `{"admin","site_owner"}`. |
| `reset_ttl` | `86400` | Seconds an admin's temporary password works. |
| `login_timeout` | `120` | Seconds without input before an unfinished login is closed. |
| `linkdead_seconds` | `120` | Seconds a character that drops in a fight is kept for its player to return. `0` keeps nobody; a smaller positive number counts as `10`. Keep it above three rounds at the longest pace (R84). |
| `first_account_role` | `"site_owner"` | Role of the first character on an empty database. A game whose own `roles` has no such role gives it the top role of `role_order`. |
| `max_failures` | `5` | Failed logins for one account name before it is locked. |
| `lockout_seconds` | `300` | Length of a lockout, and the window failures are counted in. |
| `reset_limit`, `reset_window` | `5`, `3600` | One admin character may use `/reset`, `/lock`, `/unlock` and `/promote` (together) this many times per window. |
| `staff_roles` | `{}` | Roles that make an account "staff". An account is staff if any of its characters has one of these roles. `{}` means every role above the lowest one in `role_order`. |
| `staff_lockout` | `"normal"` | How failed logins lock a staff account. `"normal"`: like every account. `"off"`: failures never lock the name. `"address"`: failures lock only the address they came from. Any other value means `"normal"`. See "Locking staff accounts". |
| `reserved_names` | `new quit system guest` | Not allowed as character names. |

Failed logins are counted per account name (existing or not) and per address (four
times `max_failures`, because addresses are shared). Replies to a failure are
delayed up to 10 seconds with `call_out`; after three failures on one connection it
is closed. `permissions` are plain strings. `account.reset`, `account.lock`, `role.set`, `build`, `bug.manage` and `bug.admin` are
checked by the standard lib today. The calendar adds `time.set` (`/time set`,
`pause`, `resume`) to `admin` and `site_owner` (`calendar.md`). A role table of
your own must add it.

The failure table is not a fixed size. When it holds more than 2000 entries the lib
removes every entry that is old and not locked. So its size is about the number of
distinct names and addresses that failed in one `lockout_seconds` window, plus what
arrives before the next sweep. It is not capped at 2000.

### Locking staff accounts

A stranger can lock any account by typing wrong passwords for its name. For a
player that is a nuisance; for the only admin it is a way to lock the admin out.
`staff_lockout` lets you choose the trade:

- `"normal"` (default): a staff account locks like any other.
- `"address"`: failures are counted per name **and address** for staff accounts. A
  stranger locks only their own address. The owner, from another address, can still
  log in. Behind a shared address (one office, a proxy) people share a lockout.
- `"off"`: the name of a staff account is never locked by failures. Guessing is
  then limited only by the delay of each reply (up to 10 seconds, three tries per
  connection) and by the per-address limit, which still applies. Use it only with a
  strong password rule (`password_min`) and when losing an admin to a lockout
  costs more than a slow guess.

In every mode a stranger cannot tell a staff name from a player name or from a
name that does not exist. Staff status is read from the account record after the
password prompt, and replies, delays and lockout messages are the same for all three:
with `"off"` the lib still counts failures for the name, still answers wrong
passwords with the lockout message and the same delay, and ignores that lockout
only when the password is right. (So the right password gets in while a wrong one
is told "Too many failed attempts".) In the two non-default modes a name's lockout is
checked after one password hash, not before it, so a locked name costs the server one
hash per attempt. The per-address lockout still stops that before the hash.

### Locking an account by hand

`/lock <login name or character name> [reason]` sets a lock in the account record
(`locked`, `locked_by`, `locked_at`, `locked_reason`). `/unlock <name>` clears it.
Rules, the same as for `/reset`:

- the caller's character needs `account.lock`;
- the caller's role must outrank every character on the target account, and nobody
  can lock their own account;
- `/reset`, `/lock` and `/unlock` share one rate limit (`reset_limit` per
  `reset_window`, per admin character);
- the reason is cut to 100 characters, control characters become spaces, and it is
  escaped when shown to the admin. The locked player is not shown it.

Locking closes every connection of the account (playing or logging in) with a
message. A locked account is refused at login **after the right password** with
"This account is locked. Ask an administrator." A wrong password, or a name that
does not exist, gets the usual "Login failed.", so the lock message cannot be used
to find which names exist. A login that read the account before the lock was saved
is refused too. The lock is in the record, so it survives a restart, and it lasts
until `/unlock`. Both commands write an `audit/` entry (`lock`, `unlock`).

## Roles

Six roles ship, lowest rank first. Each character has one. A role is a set of
permissions; the table is in `lode/defaults/accounts.lua`.

| Role | Permissions | For |
|---|---|---|
| `player` | none | Everyone who registers after the first account. |
| `moderator` | `bug.manage`, `account.lock` | Handles players and reports; cannot build. |
| `wizard` | `build`, `bug.manage` | Builds areas. |
| `arch_wizard` | `build`, `bug.manage`, `bug.admin` | Leads the builders. |
| `admin` | the above, `account.reset`, `account.lock`, `role.set` | Runs accounts and changes roles. |
| `site_owner` | the same as `admin` | The first account. |

In text a role is written with a space (`arch wizard`, `site owner`), and `/promote`
accepts a space, `-` or `_`.

### Defining your own roles

Roles are configuration. Put them in `lib/game/config/accounts.lua`, which is laid
over the shipped file. Roles you do not set keep their shipped value, but a key you
set replaces the whole shipped value, so give the full `roles` table and a matching
`role_order`:

```lua
return {
  roles = {
    player  = {},
    helper  = { "bug.manage" },
    builder = { "build", "bug.manage" },
    admin   = { "build", "bug.manage", "bug.admin", "account.reset", "account.lock" },
    owner   = { "build", "bug.manage", "bug.admin", "account.reset", "account.lock", "role.set" },
  },
  role_order = { "player", "helper", "builder", "admin", "owner" }, -- lowest rank first
  first_account_role = "owner",
}
```

- Always set `role_order` with `roles`. Without it the roles are ranked by how many
  permissions they have, which is rarely what you mean. Rank matters: `/reset` and
  `/lock` only work on accounts whose characters you outrank.
- The first role in `role_order` is what every new character gets.
- Someone must be able to change roles: give `role.set` to one role, and make it
  `first_account_role` so the first account gets it.
- A `first_account_role` that is not in `roles` gives the first account the top role.
- Run `update("game/config/accounts")` or restart. A character that is playing keeps
  its old role until it logs in again.
- Removing a role that characters already have leaves them with an unknown role, which
  has no permissions and the lowest rank. `/promote` them to a role that exists.

### Changing a role

`/promote <character> <role>` sets a character to any role: up, down, or to
`site_owner`. Rules:

- the caller's character needs `role.set` (`admin` and `site_owner` have it);
- the target is a character name, not a login name;
- nobody can change their own role, so the last site owner cannot lock the site by
  accident (the operator `grant` command recovers a site with no owner);
- there is no outrank rule: a role with `role.set` may set any level, so an admin can make a site owner;
- it shares the `/reset` rate limit, and writes an `audit/` entry of kind `role` with
  `character`, `role` and `previous`;
- the role is read when a character is chosen, so a character that is playing is
  closed with a message and gets the new role at its next login.

Choosing a character does not ask for the password again: the player proved it at
login. A game that wants a second check for some roles lists them in `elevated_roles`.

## Commands

- `/quit`: close your connection.
- `/promote <character> <role>`: see "Changing a role".
- `/lock <name> [reason]` and `/unlock <name>`: see "Locking an account by hand".
- `/reset <login name or character name>`: needs a character whose role has
  `account.reset`, and a role that outranks every character on the target account.
  The command shows a temporary password once. The lib stores only its hash, marks
  it "must change" with an expiry, closes the account's connections and writes an
  `audit/` entry. At the next login the player must choose a new password before
  anything else, and is told an admin reset it and who. An account with no local
  password cannot be reset. Your role is read from the lib's own record of who is
  playing, not from anything you type.

## External identity and the operator command

List provider names in `providers` in `lib/game/config/accounts.lua` (the driver side is in
`driver/idp.md`). A player types `@name` at the first prompt to sign in with that provider, and
`link @name` at the character menu to add it to an account. A first sign-in makes a new account
(unless `external_signup = false`) with no staff role. Identities link by `(provider, subject)`
only. `wheal operator grant|reset|unlock|unlink|list-admins` runs the same lib with no players;
see `driver/idp.md` for its flags and cautions.

## Where data lives

All of `account/`, `identity/`, `name/` and `audit/` belong to
`lode/daemons/accounts.lua`; `lode/master.lua` refuses save, restore and list on those prefixes
from any other file. A character's role is stored in its account record (not under
`player/`); `player/<name>` holds only game data and belongs to `lode/std/player.lua`.
Only the accounts service the master made serves records (checked with
`object_maker`), so a builder cannot clone `lode/daemons/accounts` to read hashes or forge
roles. The driver does not yet isolate builder code from the lib's tables, and
`kick`, `bind_connection` and `read_secret` are still open to any lib code.

A character's role is read when the character is chosen. Changing it in the
record does not affect a session that is already open; it applies at the next
login as that character (`kick` the session to force this).

Accounts need persistence. Without a database nobody can register.

## Changing behaviour with a trait

Override one method on the login class instead of editing `lode/`:

```lua
local traits = load_object("lode/std/traits")
local Mine = {}   -- lib/mud/login.lua
function Mine:greeting() self:say("Welcome to {green}My MUD{/}.\n") end
function Mine:check_password_text(pw)       -- return a message to refuse a password
  if pw:lower():find("password") then return "Pick something less obvious." end
end
traits.uses(Mine, load_object("lode/daemons/login"))
return Mine
```

Then in `Master:create`, after the accounts object is made, add
`self.accounts.login_path = "mud/login"`.

Supported override points on `lode/daemons/login.lua`: `greeting`, `say`,
`check_password_text`. On `lode/daemons/accounts.lua`: `check_login_name` and
`check_char_name` (return a message to refuse a name). The prompts are plain
strings in the login methods.

`check_login_name` and `check_char_name` belong to the accounts object, not to the
login class, so a trait on the login class cannot change them. Set them as fields
of that one object in `Master:create`, after it is made:

```lua
function Master:create()
  ...
  self.accounts = clone_object("lode/daemons/accounts")
  self.accounts.check_char_name = function(_, name)
    if name:find("orc") then return "No orcs." end
  end
```

The function replaces the whole check (including the length and reserved-name
rules), so repeat the ones you want to keep. A reload of `lode/daemons/accounts` keeps the
field.
