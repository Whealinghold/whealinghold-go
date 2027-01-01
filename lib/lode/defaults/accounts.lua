-- SHIPPED account defaults. Do not edit: an upgrade replaces this file. Put your changes in
-- game/config/accounts.lua (same keys; a key you set replaces the whole value here).
-- Every key is optional: a missing or wrongly typed key uses its default, so
-- `return {}` works. After an edit run update("game/config/accounts") (or restart).
-- See doc/lib/accounts.md for what each key does.
return {
  multiplay = "characters",        -- "one" | "characters" | "any"
  providers = { "local" },         -- login methods: "local", and names the operator set up with -idp-config
                                   -- (an OIDC or LDAP provider, see doc/driver/idp.md). A name the driver
                                   -- does not know is logged at boot and not offered.
  external_signup = true,          -- a first sign-in through a provider creates an account
  roles = {                        -- role -> permissions
    player = {},
    moderator = { "bug.manage", "account.lock" },
    wizard = { "build", "bug.manage" },
    arch_wizard = { "build", "bug.manage", "bug.admin" },
    admin = { "build", "bug.manage", "bug.admin", "account.reset", "account.lock", "role.set", "time.set" },
    site_owner = { "build", "bug.manage", "bug.admin", "account.reset", "account.lock", "role.set", "time.set" },
  },
  -- lowest rank first. Only a role with role.set (admin, site_owner) may change roles (/promote, "role.set").
  role_order = { "player", "moderator", "wizard", "arch_wizard", "admin", "site_owner" },
  password_min = 10,
  max_characters = 5,
  elevated_roles = {},             -- roles that ask for the password again when chosen; none by default
  reset_ttl = 86400,               -- seconds a temporary password stays valid
  login_timeout = 120,             -- seconds without input before an unfinished login is closed
  linkdead_seconds = 120,          -- seconds a character that drops in a fight is kept (0 = never; else 10 or more)
  first_account_role = "site_owner", -- role of the first character on an empty database; everyone after is a player
  max_failures = 5,                -- failed logins per account name before a lockout
  lockout_seconds = 300,           -- length of a lockout, and the window failures are counted in
  reset_limit = 5,                 -- /reset uses per admin character ...
  reset_window = 3600,             -- ... per this many seconds
  staff_roles = {},                -- roles that count as staff; {} = every role above the lowest in role_order
  staff_lockout = "normal",        -- failed-login lockout of a staff account: "normal" | "off" | "address"
  reserved_names = { "new", "quit", "system", "guest" }, -- not allowed as character names
}
