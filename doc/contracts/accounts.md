# Accounts and login

Status: **phases 1 and 2 are built** (local password accounts; external identity by
OIDC device code and LDAP bind; the operator command). External identity is off until the
operator sets `-idp-config` (`doc/driver/idp.md`). The decision and its reasons are in
`doc/adr/0006-accounts-and-login.md`.

**A MUD author does not write any of this.** The driver supplies the efuns, and the
repo ships the rules below as `lib/lode/daemons/accounts.lua` and `lib/lode/daemons/login.lua`. The
author puts overrides in `lib/game/config/accounts.lua` (laid over the shipped `lib/lode/defaults/accounts.lua`) and, for anything the settings cannot
express, overrides a method with a trait. "The lib's side" below describes what the
standard lib does, so a different lib can replace it.

## Settings an author edits

`lib/lode/defaults/accounts.lua` returns one table, and a game's `lib/game/config/accounts.lua`
is laid over it key by key (`lode/util/config.lua`). Every key has a default, so an empty
table works.

```lua
return {
  multiplay    = "characters",  -- "one": one connection per account
                                -- "characters": one per character, several characters allowed
                                -- "any": no limit (the same character still kicks the old one)
  providers    = { "local" },   -- login choices, in order; names other than "local"
                                -- must exist in the driver's config
  roles = {                     -- role -> what it may do (the full table is in the defaults file)
    player = {},
    moderator   = { "bug.manage", "account.lock" },
    wizard      = { "build", "bug.manage" },
    arch_wizard = { "build", "bug.manage", "bug.admin" },
    admin       = { "build", "bug.manage", "bug.admin", "account.reset", "account.lock", "role.set", "time.set" },
    site_owner  = { "build", "bug.manage", "bug.admin", "account.reset", "account.lock", "role.set", "time.set" },
  },
  role_order   = { "player", "moderator", "wizard", "arch_wizard", "admin", "site_owner" },  -- lowest rank first
  password_min    = 10,
  max_characters  = 5,
  elevated_roles  = {},           -- roles that ask for the password again when chosen (off by default)
  reset_ttl       = 86400,        -- seconds a temporary password stays valid
  login_timeout   = 120,          -- seconds to finish logging in
  linkdead_seconds = 120,         -- seconds a dropped character in a fight is kept (0 = never kept, else 10 or more)
  first_account_role = "site_owner", -- role of the first character on an empty database
  max_failures    = 5,            -- failed logins per name before a lockout
  lockout_seconds = 300,          -- length of a lockout
  reset_limit     = 5,            -- /reset uses per admin character ...
  reset_window    = 3600,         -- ... per this many seconds
  staff_roles     = {},           -- roles that count as staff; {} = every role above the lowest
  staff_lockout   = "normal",     -- failed-login lockout of staff: "normal" | "off" | "address"
  reserved_names  = { "new", "quit", "system", "guest" },
}
```

This block equals `lib/lode/defaults/accounts.lua`. The standard lib reads one table and
each key has a default. `role_order` exists because Lua tables have no key order.
The first character created on an empty database gets `first_account_role`; this is
how the first site owner exists. Every later account gets the lowest role. The operator
command (`grant`) can also name one. If a game's `roles` has no `first_account_role`, the
first character gets the top role of `role_order`.

Built differently from the first sketch: roles are stored in the account record
(`account/<id>.characters = {{name, role}}`), not in `player/<name>`;
`multiplay = "any"` acts like `"characters"` (the same character always kicks the
old connection); `login_timeout` is an idle timeout; `/reset` writes
`audit/<time>-<random>`.

## Model

- An **account** is one login. It has linked **identities** and a list of
  **characters**.
- A **character** is a game object with a unique lower-case name.
- The accounts service can list the other characters of the account a live
  connection plays (`Accounts:siblings(id)`, names only). The list is taken when
  the character enters the world. Lib features that move settings between
  characters (`/colour copy`) accept only a name from it.
- An **identity** is `(provider, subject)`. Providers: `local` (a password hash held
  in the account) and, in phase 2, the operator-configured external ones.
- A **role** (player, wizard, admin, ...) is lib policy and belongs to a
  **character**. A person can have an ordinary player character and a separate
  wizard character on one account. The account has no role. The driver knows
  nothing about roles.
- A connection has an *active character* once the player has chosen one. Every
  permission check uses the active character's role. The role is read from the
  account record when the character is chosen, so changing a role in the record
  does not affect a session that is already open: it applies at the next login
  as that character. To make it apply now, `kick` the session.

## Records (lib-owned)

All are `save_object` documents under protected key families. Only
`lode/daemons/accounts.lua` may use `account/`, `identity/`, `name/` and `audit/`; the
master's `valid_*` hooks enforce it, as they do for `player/` and `state/`.

| Key | Holds |
|---|---|
| `account/<id>` | `id`, `created`, `identities`, `characters`, and for `local`: `hash`, `must_change`, `expires`; after `/lock`: `locked` (true), `locked_by` (character name), `locked_at` (seconds), `locked_reason` (at most 100 characters, optional). `/unlock` removes all four. |
| `identity/<provider>/<digest>` | the account id for an identity. `digest` is `digest(subject)` because subjects hold characters a key cannot |
| `name/<name>` | the account id that owns a character name (uniqueness) |
| `player/<name>` | the character itself (existing), including its `role` |
| `audit/<time>-<n>` | who did what to whom. Fields `kind`, `by`, `by_account`, `account`, `login`, `time`. `kind` is `reset`, `lock` (also `reason`), `unlock`, or `role` (also `character`, `role`, `previous`). |

`<id>` is `random_secret(12)`, so it is lower-case hex and valid in a key.

## Driver efuns

Built (phase 1): `read_secret`, `hash_password`, `check_password`, `random_secret`,
`digest`, `kick`, `peer_address`. Built (phase 2): `idp_providers`, `idp_begin`, `idp_wait`,
`idp_password` and `operator_result`, at the end. Exact signatures and errors are in
`efuns.md`.

**`read_secret(id, prompt, obj, "method")`**: send `prompt`, ask the client not to
echo (telnet `WILL ECHO`), and deliver the connection's *next line* to
`obj:method(id, line)` instead of `input`. Then turn echo back on and send a
newline. Rules:

- One line only; echo is always restored, including when the lib errors.
- The line is never logged and never reaches `input`.
- Returns `true` if the client can hide input, `false` if it cannot (no telnet,
  or it refused `ECHO`). The prompt is sent either way, so the lib can warn.
- A second `read_secret` on the same connection raises an error.
- The driver sets no timeout. The lib uses `call_out` for a login timeout.

**`hash_password(secret, obj, "method")`**: `argon2id`, run off the game loop.
Calls `obj:method(hash, err)`. `hash` is a PHC string (`$argon2id$...`), so the
parameters travel with it.

**`check_password(secret, hash, obj, "method")`**: calls `obj:method(ok, rehash,
err)`. `rehash` is `true` when the stored hash uses weaker parameters than the
current ones, and the lib should store a new one.

Both run on a bounded pool. When the queue is full the efun raises `busy`, like
`save_object`. Secrets are not logged and are dropped after use. A secret is 1 to
1024 bytes. A malformed stored hash gives `err = "bad hash"`. `read_secret`,
`hash_password` and `check_password` raise an error inside a `valid_*` hook.

**`random_secret(n)`**: `n` random bytes (8 to 64) as lower-case hex, from
`crypto/rand`. Synchronous. For temporary passwords, reset codes and ids.

**`digest(text)`**: SHA-256 as lower-case hex. Synchronous.

**`kick(id, text)`**: send `text`, then close that connection. The loop then calls
the usual disconnect. Does nothing if `id` is already gone.

**`peer_address(id)`**: the client's address as text, for the lib's throttling.
It is personal data. A `valid_*` hook for it is an open question.

Phase 2, external identity (provider names come from operator config, never from
lib code, and secrets never reach the lib):

- **`idp_providers()`** lists `{name, kind}` of the configured providers.
- **`idp_begin(provider, id, obj, "method")`** starts a device-code sign-in. Calls
  `obj:method(info, err)` with `info = {url, code, expires_in, ticket}` to show
  the player. `id` is the connection: the driver counts flows per address and cancels
  them when it closes. (The first sketch had no `id`; it is needed for both.)
- **`idp_wait(ticket, obj, "method")`** waits until the player finishes, then calls
  `obj:method(claims, err)`. `claims` is `{issuer, subject, name}` and is
  verified: signature, issuer, audience and expiry are checked by the driver.
  Errors are `denied`, `expired`, `timeout`, `unavailable`.
- **`idp_password(provider, id, username, password, obj, "method")`** is an LDAP bind
  to the configured directory. Calls `obj:method(claims, err)`.
- All of these need `valid_idp(caller, provider)` (no hook means no), make network calls
  off the game loop with a size limit and a time limit, and log failures without the
  secrets. The lib never sees a token, a device code or a client secret.

## Applies

- **`connect(self, id)` may return an object.** If it does, the driver sends that
  connection's `input(self, line)` and `disconnect(self)` to it and the master is
  no longer asked. If it returns nothing, today's behaviour stays.
- **`operator(self, args)`**: run by `wheal [flags] operator ARG...` with no listeners,
  to let a person with server access manage accounts. It returns text to print, or calls
  `operator_result(text, ok)` later when it waits for hashing. It is how a locked-out site
  owner gets back in, and how the first admin is created. **One command per run**, no shell.
  Operator mode opens the store and the lib, and nothing else: no listener, no metrics page,
  no outbound HTTP or IdP. It does not authenticate: shell and database access are the trust.
  The result goes to standard output and never to the log.

## The lib's side (not the driver's)

These are rules the standard lib's `lode/daemons/accounts.lua` and `lode/daemons/login.lua`
implement. The driver does not enforce them. Overriding one is a trait on the
login or accounts class, not an edit to `lode/std/`.

**Login.** Show the choice of identity (local password, or a provider). Local:
`read_secret` for the password, then `check_password`. Failures give the same
message whether the account exists or not. After login the player picks or creates
a character. Names are unique through `name/<name>`. A lib may ask for more before
a character with an elevated role can be picked: a recent password check, or a
login through an external identity. The password guards every character on the
account, so this is where wizard characters get their extra protection.

**Throttling.** Count failures per account and per `peer_address`. Back off by
delaying the reply with `call_out`. The driver's connection limit per address is
the backstop. Throttle keys are capped at 64 bytes, so a typed name of any length
costs bounded memory (valid names are at most 20 bytes and never collide). Past 2000 entries,
those older than one lockout window (`lockout_seconds`) and not locked are swept, so the table holds
about one window's worth of failures, not a total.

**Elevated roles.** The password prompt for an elevated character checks the
throttle first, then the password, then the account lock. This leaks nothing: the
player has already proved the password for this account, so its lock and throttle
state are theirs to know, and the elevated prompt can only be reached with the
account's own login name. A lock set meanwhile is still caught (the same stale-read
rule as at login) and the sessions of a locked account are kicked.

**Name rules.** `check_login_name(name)` and `check_char_name(name)` belong to the
accounts object, not to the login class. Replace them as fields of that object in
`Master:create` (see `doc/lib/accounts.md`); the replacement is the whole check.

**Reconnect and multiplay.** The lib keeps `online[name] = id`.

- The same character logs in again: `kick` the old connection, with a message to
  both, and attach the new one.
- A different character of the same account: allowed or refused by a lib setting
  (`multiplay = "characters" | "one" | "any"` in `game/config/accounts.lua`, over `lode/defaults/accounts.lua`). `"characters"`
  means one connection per character.
- **Link dead.** A character whose connection drops while it is in a fight is
  kept, not destructed. The lib saves it, marks it `linkdead = true`, frees its
  session (so `online`, `sessions` and the multiplay count no longer hold it) and keeps
  it in its room and its fight. The same character logging in again takes that
  object back: the new connection is bound to it, the mark is cleared, and no
  second object is made. A kept character is let go (saved, then destructed)
  when it is in no fight any more, or after `linkdead_seconds`, whichever is
  first. `linkdead_seconds = 0` turns the rule off: a drop always destructs. A
  character that is not in a fight, or whose record has not arrived yet, is
  destructed at once. A second live login of the same character still kicks the
  old connection (a take-over, above) and never keeps the old object. A kept
  character is never in `players`, and the lib never holds two objects for one
  character name. This is lib policy: the driver only reports the lost
  connection (`doc/contracts/applies.md`), and needs no new efun.

**Admin reset.**

1. The caller's *active character* must have a role that allows `account.reset`,
   from a roles table in `game/config/accounts.lua` (for example `admin = {"account.reset"}`),
   and that role must outrank the highest role among the target account's
   characters. So a wizard cannot reset the login of an account that holds an admin
   character. The caller is found from the lib's own session table, never from an
   argument.
2. `random_secret` makes a temporary password. The admin sees it once.
3. Store its hash with `must_change = true` and an expiry. Kick the account's
   sessions. Write an `audit/` entry.
4. At the next login the player must set a new password before anything else. They
   are told that an admin reset it, and by whom.
5. An account with no `local` identity cannot be reset this way. The command says
   so and offers to unlink an external identity, or to add a temporary local one.

Resets are rate-limited per admin.

**External identity.** A provider login yields `{issuer, subject}`. The lib stores
`identity/<issuer-key>/<digest(subject)> = {account}`, where `issuer-key` is the provider
name, and `account.identities` lists `{provider, subject_digest}`. Accounts link **only** by
`(provider, subject)`, never by e-mail or display name. The first sign-in with a provider
name that is not yet linked creates a new account with no password (unless `external_signup`
is false). To add a provider to an account you already have, sign in, then type `link @name`
at the character menu. An identity belongs to one account. A refused or failed provider login gives the
same text as an unknown user, and counts against the throttle like a wrong password.
`idp_password` attempts are throttled per name and per address. An account made by a provider
sign-in never gets `first_account_role`: use the operator `grant` for the first admin. Elevated
characters still use the password.

**Operator commands** (`lode/daemons/accounts.lua`, `Accounts:operator`): `grant <login> <character>
<role>` (creates the first admin), `reset <login>` (a temporary password, shown once, with
`must_change` and an expiry), `unlock <login>`, `unlink <login|provider:subject> <provider>` and
`list-admins`. Each writes an `audit/` entry with `by = "operator"`. A running server keeps
stale sessions: after a reset or a grant, `kick` the account in game or restart. Do not run
operator mode against a SQLite file a live server holds.

**Role changes.** `/promote <character> <role>` needs `role.set` (`admin` and `site_owner` by default).
The target is a character name found through `name/<name>`, never a login name. The role
(spaces, `-` and `_` are the same) must exist in `roles`. The caller cannot change their own
character, and there is no outrank rule: `role.set` is the top of the ladder, so it may set
any level, including `site_owner`: an admin may make a site owner. The caller is found from the lib's own session table, as for
`/reset`, and the request is checked again against the fresh account record. The change is
saved with an `audit/` entry, shares the `/reset` rate limit, and closes the target's
connection if the character is playing, so the new role applies at its next login.

**Admin lock.** `/lock <name> [reason]` and `/unlock <name>` need the permission
`account.lock` and follow the same rank rule, target lookup (login name or
character name), caller lookup and rate limit (`reset_limit` per `reset_window`,
shared with `/reset`) as above. Nobody can lock their own account. Locking saves
the flag in the account record, kicks the account's sessions and logins, and writes
an `audit/` entry of kind `lock` (or `unlock`). A login whose account read began
before the lock was saved is refused as well (the same stale-read rule as for a
reset). At login a locked account is refused only after the correct password, with
"This account is locked. Ask an administrator."; before that it looks like any
failure ("Login failed."), and the refusal does not count as a failed login.

**Failed-login lockout of staff.** `staff_lockout` (`"normal"`, `"off"`,
`"address"`) changes how failures lock an account that has a character in a staff
role (`staff_roles`, default: every role above the lowest). Whether the account is
staff is read from its record after the password prompt; replies, delays and
messages must not differ between an unknown name, a staff name and a player name.
`"off"` ignores the name's lockout for staff when the password is right (a wrong
password still gets the same lockout reply); `"address"` keys staff failures by name
and address, in a table a typed name cannot forge. The per-address limit applies in
every mode.

## Open questions

- Whether changing a character's role needs a second site owner, or only the audit
  entry.
- Whether a person's player and wizard characters should be linked in the game (for
  example a wizard cannot use wizard powers to benefit the linked player character).
  That is a lib rule, but builders will ask for it.
- Whether `peer_address` needs its own hook, since an address is personal data.
- Whether the check before an elevated character needs more override points than
  `greeting`, `say` and `check_password_text` (see `doc/lib/accounts.md`).
- Which `argon2id` parameters to ship, and how they are configured.
- Whether recovery needs more than "another linked identity or an admin". For
  example recovery codes printed at account creation.
