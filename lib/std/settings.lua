-- Reads lib/config/accounts.lua and fills in defaults, so an empty table works.
--   local cfg = load_object("std/settings").get()
-- Adds cfg.rank (role -> number, higher outranks lower), cfg.default_role and
-- cfg.staff (set of staff role names).
local Settings = {}

local DEFAULTS = {
  multiplay = "characters",
  providers = { "local" },
  roles = { player = {}, wizard = { "build" }, admin = { "build", "account.reset", "account.lock", "role.set" } },
  role_order = { "player", "wizard", "admin" },
  password_min = 10,
  max_characters = 5,
  elevated_roles = { "admin" },
  reset_ttl = 86400,
  login_timeout = 120,
  first_account_role = "admin",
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
  local user = load_object("config/accounts")
  local cfg = {}
  for key, default in pairs(DEFAULTS) do
    local v = user[key]
    if type(v) ~= type(default) then v = default end
    cfg[key] = v
  end
  if not MULTIPLAY[cfg.multiplay] then cfg.multiplay = DEFAULTS.multiplay end
  cfg.password_min = math.max(cfg.password_min, 8) -- never weaker than this
  cfg.max_characters = math.max(cfg.max_characters, 1)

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
  if not cfg.rank[cfg.first_account_role] then cfg.first_account_role = cfg.default_role end
  return cfg
end

return Settings
