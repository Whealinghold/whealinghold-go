-- Account settings. This is the only file a MUD author edits for accounts.
-- Every key is optional: a missing or wrongly typed key uses its default, so
-- `return {}` works. After an edit run update("config/accounts") (or restart).
-- See doc/lib/accounts.md for what each key does.
return {
  multiplay = "characters",        -- "one" | "characters" | "any"
  providers = { "local" },         -- login methods: "local", and names the operator set up with -idp-config
                                   -- (an OIDC or LDAP provider, see doc/driver/idp.md). A name the driver
                                   -- does not know is logged at boot and not offered.
  external_signup = true,          -- a first sign-in through a provider creates an account
  roles = {                        -- role -> permissions
    player = {},
    wizard = { "build", "bug.manage" },
    admin = { "build", "bug.manage", "bug.admin", "account.reset", "account.lock", "role.set" },
  },
  role_order = { "player", "wizard", "admin" }, -- lowest rank first
  password_min = 10,
  max_characters = 5,
  elevated_roles = { "admin" },    -- choosing one of these asks for the password again
  reset_ttl = 86400,               -- seconds a temporary password stays valid
  login_timeout = 120,             -- seconds without input before an unfinished login is closed
  first_account_role = "admin",    -- role of the first character on an empty database
  max_failures = 5,                -- failed logins per account name before a lockout
  lockout_seconds = 300,           -- length of a lockout, and the window failures are counted in
  reset_limit = 5,                 -- /reset uses per admin character ...
  reset_window = 3600,             -- ... per this many seconds
  staff_roles = {},                -- roles that count as staff; {} = every role above the lowest in role_order
  staff_lockout = "normal",        -- failed-login lockout of a staff account: "normal" | "off" | "address"
  reserved_names = { "new", "quit", "system", "guest" }, -- not allowed as character names
}
