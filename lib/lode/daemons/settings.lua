-- Reads lib/lode/defaults/accounts.lua and fills in defaults, so an empty table works.
--   local cfg = load_object("lode/daemons/settings").get()
-- Adds cfg.rank (role -> number, higher outranks lower), cfg.default_role and
-- cfg.staff (set of staff role names).
local Settings = {}

local DEFAULTS = {
  multiplay = "characters",
  providers = { "local" },
  external_signup = true,
  roles = {
    player = {},
    moderator = { "bug.manage", "account.lock" },
    wizard = { "build", "bug.manage" },
    arch_wizard = { "build", "bug.manage", "bug.admin" },
    admin = { "build", "bug.manage", "bug.admin", "account.reset", "account.lock", "role.set", "time.set" },
    site_owner = { "build", "bug.manage", "bug.admin", "account.reset", "account.lock", "role.set", "time.set" },
  },
  role_order = { "player", "moderator", "wizard", "arch_wizard", "admin", "site_owner" },
  password_min = 10,
  max_characters = 5,
  elevated_roles = {},
  reset_ttl = 86400,
  login_timeout = 120,
  linkdead_seconds = 120,
  first_account_role = "site_owner",
  max_failures = 5,
  lockout_seconds = 300,
  reset_limit = 5,
  reset_window = 3600,
  staff_roles = {},
  staff_lockout = "normal",
  reserved_names = { "new", "quit", "system", "guest" },
}

local MULTIPLAY = { one = true, characters = true, any = true }
local LOCKOUT = { normal = true, off = true, address = true }

function Settings.get()
  local user = load_object("lode/util/config").get("accounts")
  local cfg = {}
  for key, default in pairs(DEFAULTS) do
    local v = user[key]
    if type(v) ~= type(default) then v = default end
    cfg[key] = v
  end
  if not MULTIPLAY[cfg.multiplay] then cfg.multiplay = DEFAULTS.multiplay end
  cfg.password_min = math.max(cfg.password_min, 8) -- never weaker than this
  cfg.max_characters = math.max(cfg.max_characters, 1)
  -- 0 turns link dead off. Below 10 s a fighter could not come back before the reap.
  cfg.linkdead_seconds = cfg.linkdead_seconds <= 0 and 0 or math.max(math.floor(cfg.linkdead_seconds), 10)

  -- Rank order: role_order as written, then any role that is only in roles.
  -- Lua tables have no key order, so roles without role_order are sorted by
  -- how many permissions they have.
  if type(user.roles) == "table" and type(user.role_order) ~= "table" then cfg.role_order = {} end
  local order, seen = {}, {}
  for _, r in ipairs(cfg.role_order) do
    if type(r) == "string" and not seen[r] then seen[r] = true; order[#order + 1] = r end
  end
  local extra = {}
  for r in pairs(cfg.roles) do
    if not seen[r] then extra[#extra + 1] = r end
  end
  table.sort(extra, function(a, b)
    local pa, pb = #cfg.roles[a], #cfg.roles[b]
    if pa ~= pb then return pa < pb end
    return a < b
  end)
  for _, r in ipairs(extra) do order[#order + 1] = r end
  if #order == 0 then order[1] = "player" end
  cfg.role_order = order

  cfg.rank = {}
  for i, r in ipairs(order) do
    cfg.rank[r] = i
    if type(cfg.roles[r]) ~= "table" then cfg.roles[r] = {} end
  end
  cfg.default_role = order[1]
  -- Staff roles (a set): staff_roles, or every role above the lowest one.
  cfg.staff = {}
  for _, r in ipairs(cfg.staff_roles) do
    if type(r) == "string" then cfg.staff[r] = true end
  end
  if next(cfg.staff) == nil then
    for i = 2, #order do cfg.staff[order[i]] = true end
  end
  if not LOCKOUT[cfg.staff_lockout] then cfg.staff_lockout = DEFAULTS.staff_lockout end
  -- A game with its own role table may not have site_owner: its first account then gets its top role.
  if not cfg.rank[cfg.first_account_role] then cfg.first_account_role = order[#order] end
  return cfg
end

-- Bug report settings (lode/defaults/bugs.lua, doc/lib/bugs.md). A missing or wrongly
-- typed key uses its default; numbers must be whole and at least 1.
local BUGS = {
  text_max = 500, comment_max = 500, resolution_text_max = 200, comments_max = 20,
  errors_per_report = 5, error_msg_max = 256, page_size = 10,
  rate_limit = 3, rate_window = 600, rate_account = 5,
  max_open = 500, max_open_each = 5, max_reports = 9000,
  error_ring = 50, auto_report = true, auto_min_count = 1, auto_rate = 5,
  auto_window = 600, auto_max_open = 50, auto_reopen_after = 86400,
}
local FORWARD = {
  kind = "none", url_secret = "bug_webhook", kinds = { "bug", "error" },
  names = false, max = 1500, tries = 6, gap = 15,
}
local FORWARD_KINDS = { none = true, discord = true, json = true }
local REPORT_KINDS = { bug = true, typo = true, idea = true, error = true }

local function typed(user, key, default)
  local v = user[key]
  if type(v) ~= type(default) then return default end
  if type(v) == "number" then
    if v ~= v or v < 1 or v == math.huge then return default end
    v = math.floor(v)
  end
  return v
end

function Settings.bugs()
  local ok, user = pcall(load_object("lode/util/config").get, "bugs") -- no game file: shipped defaults
  if not ok then log("bugs: game/config/bugs.lua is broken, using the shipped defaults: " .. tostring(user)) end
  if not ok or type(user) ~= "table" then user = {} end
  local cfg = {}
  for key, default in pairs(BUGS) do cfg[key] = typed(user, key, default) end
  local fu = type(user.forward) == "table" and user.forward or {}
  local fwd = {}
  for key, default in pairs(FORWARD) do
    if key ~= "kinds" then fwd[key] = typed(fu, key, default) end
  end
  if not FORWARD_KINDS[fwd.kind] then fwd.kind = "none" end
  fwd.auth_secret = type(fu.auth_secret) == "string" and fu.auth_secret or nil
  fwd.kinds = {}
  if type(fu.kinds) == "table" then
    for _, k in ipairs(fu.kinds) do
      if REPORT_KINDS[k] then fwd.kinds[#fwd.kinds + 1] = k end
    end
  else
    fwd.kinds = FORWARD.kinds
  end
  -- A literal URL or token must never sit in a file that is committed: name a secret instead.
  for _, tbl in ipairs({ user, fu }) do
    for _, bad in ipairs({ "url", "token", "webhook", "auth", "authorization", "password" }) do
      if tbl[bad] ~= nil then
        log("bugs: bugs config has a literal '" .. bad .. "'; forwarding is off. Use url_secret / auth_secret.")
        fwd.kind = "none"
      end
    end
  end
  cfg.forward = fwd
  return cfg
end

return Settings
