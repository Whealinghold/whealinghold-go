# Defining roles

Roles are set in `game/config/accounts.lua`. It is laid over the shipped file,
and a key you set replaces the whole shipped value, so give all of `roles`:

    return {
      roles = {
        player  = {},
        builder = {"build", "bug.manage"},
        owner   = {"build", "bug.manage", "account.reset",
                   "account.lock", "role.set"},
      },
      role_order = {"player", "builder", "owner"},
      first_account_role = "owner",
    }

- `role_order` is lowest rank first. Always set it with `roles`.
- The first role is what new characters get.
- Permissions the lib checks: `build`, `bug.manage`, `bug.admin`,
  `account.reset`, `account.lock`, `role.set` and `time.set` (change a clock,
  see `help calendar`). Add `time.set` to a role of your own table, or
  `/time set` is refused.
- One role needs `role.set`, so someone can use `/promote`.
- Run `update("game/config/accounts")` or restart. A character that is playing
  keeps its role until it logs in again.

See `help promote` and `doc/lib/accounts.md`.
