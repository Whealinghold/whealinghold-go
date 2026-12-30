# ADR 0006: Accounts, characters and login

Status: accepted. Phases 1 and 2 are built (plain OAuth2 without an ID token is not). The contract is `doc/contracts/accounts.md`.

## Context

Today a connection is a number and a player is a name. We need real login, and
the requirements are:

- One login (an *account*) with several *characters*.
- Passwords, and also external identity: LDAP, OAuth2, OIDC.
- Password recovery that does not depend on email.
- A password prompt that the client does not echo.
- Admins can reset a player's access. Which role may do it is configurable.
- Re-logging in as the same character kicks the old connection. Whether one
  account may play several characters at once is a lib choice.
- The driver supports privilege levels but does not define them (persistence.md,
  "Access control"). Roles are lib policy.

## Decision

**The repo ships the standard lib.** A MUD author does not write accounts. The
driver stays small and policy-free, and `lib/std/` ships a finished account and
login system (`std/accounts.lua`, `std/login.lua`) that works with only
configuration. This is how LPC works in practice: FluffOS has no accounts, and
authors start from a complete mudlib such as Lima or Dead Souls. Here the starter
lib is in this repo, and `lib/std/` is the part that becomes a separate repo if the
lib is split off.

| Tier | Written by | Holds |
|---|---|---|
| Driver (Go) | us | Mechanism and security (below) |
| Standard lib (`lib/std/`, Lua) | us; authors rarely edit it | Accounts, login, roles, admin reset, reconnect and multiplay rules, audit, the persistent-state trait |
| The game (`lib/domains/`, `lib/config/`) | the MUD author | Rooms, items, NPCs, wording, settings |

An author sets behaviour in `lib/config/accounts.lua` (see `accounts.md`) and
overrides single methods with traits when the settings are not enough. The
operator lists the real sign-in providers (URLs and secrets) in the driver's own
config.

**Who owns what.** The driver owns what is dangerous to get wrong or needs the
network. The lib owns every rule and every record.

| Driver | Lib |
|---|---|
| Hidden input (telnet echo) for one line | The login flow, prompts, wording |
| Password hashing and checking (`argon2id`), off the game loop | Account and character records |
| Secure random values and digests | Roles, who may reset whom, the audit trail |
| Closing a connection with a message (`kick`) | The reconnect and multiplay rules |
| External identity: device-code OIDC/OAuth2 and LDAP bind, with the secrets kept out of the lib (phase 2) | Which providers a player may use, and how identities link to accounts |
| Connection limits per address | Login-attempt throttling |
| An operator entry point to run lib code with no players (phase 2) | What the operator commands do |

**Records.** The lib stores accounts as ordinary `save_object` documents in key
families that only one trusted lib file may touch (the existing `valid_*` rules):
`account/`, `identity/`, `name/`, `audit/`, and the existing `player/` for
characters. The driver does not know their shape.

**Identity is a provider plus a subject**, never an email address or a name. An
account has a list of linked identities. A local password is one of them.
Recovery is "sign in with another linked identity", or an admin reset.

**External providers are configured by the operator**, not by the lib. The
driver holds the client ids, secrets and URLs. The lib names a provider and gets
back verified claims only (issuer, subject, a display name). It never sees a
token. OIDC and OAuth2 use the device-code flow: the player gets a URL and a
short code, signs in on another device, and the game waits. That works over plain
telnet, which has no browser.

**Admin reset acts on an account, but authority comes from a character.** The
admin must be playing a character whose role allows it, and that role must outrank
the highest role among the target account's characters.

**Admin reset never lets the admin choose the password.** The driver makes a
random temporary secret. The lib stores its hash with an expiry and a "must
change" flag, kicks the account's sessions, and records an audit entry. The role
needed lives in lib config. An admin may reset only accounts of a lower rank.

**`connect` may return a login object** (the LPC way). The driver then sends that
connection's input and disconnect to the object. This replaces routing by id in
the master, and gives `destruct` a place to clean up. The master stays the
fallback when `connect` returns nothing. This changes `applies.md` when built.

## Consequences

- The driver gains efuns that are generic security building blocks, not policy.
  A lib that wants only passwords never touches the identity ones.
- Hashing is slow on purpose, so it runs on a bounded worker pool. A flood of
  login attempts queues, then fails with "busy", and cannot stall the game loop.
- Because the lib owns the records, the driver cannot reset a password on its
  own. The operator entry point has to run the lib's own code. Without it, a
  locked-out site owner has no way back in. That entry point is part of phase 2.
- We write and maintain the standard lib's login code too. That is a few hundred
  lines of Lua, tested with the same laws as the driver. It is the price of
  authors not having to write it.
- A function in a trusted lib file that acts on "any account name" can be called
  by builder code with forged arguments. Its permission check must read the lib's
  own record of who owns the connection, never an argument.
- **Roles belong to the character, not the account.** A wizard plays the game as
  an ordinary player character and keeps a separate wizard character for building
  and administration. The account holds no role. What a connection may do depends
  on the character it is playing.
- The account password now guards every character on it, wizard ones included. A
  lib may therefore require a stronger login (an external identity, say) before it
  lets a character with an elevated role be chosen. That is lib policy.

## Phases

1. Local accounts: hidden input, hashing, random values, `kick`, the login
   object, per-address connection limits, **and a finished, configurable
   `std/accounts.lua` and `std/login.lua`** with admin reset. Phase 1 is done when
   a new MUD can start, create an account, make a character and log in after
   editing only `lib/config/accounts.lua`. **Built**: the efuns, both lib files, admin
   reset and lock, throttling, and tests and laws for them.
2. **Not built.** Still owed: external identity (OIDC device flow, LDAP bind, the
   `idp_*` efuns with their secrets kept out of the lib) and the operator entry
   point that runs lib code with no players, so a locked-out site owner has a way
   back in.
3. A web or API front end for login, once WebSockets and the API exist (see the
   transports discussion; none of this ADR depends on them).

## Alternatives not taken

- **The driver owns accounts.** It would fix the schema and the rules, which is
  the opposite of the driver/lib split. The shipped standard lib gives authors the
  same ease without that.
- **Every author writes accounts.** Too much work, and a security risk. Hence the
  standard lib.
- **Email as identity.** It ties recovery to an email system and puts personal
  data in the driver's scope.
- **Hashing in Lua.** Slow, and one weak choice by a builder would put every
  password at risk.
- **Letting the lib handle OIDC tokens.** The signature and claim checks are the
  part that is easy to get wrong.
