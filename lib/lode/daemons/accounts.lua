-- The account store and its rules (doc/contracts/accounts.md, doc/lib/accounts.md).
--
-- This is the ONLY file that may use the key families account/, identity/,
-- name/ and audit/ (see PROTECTED in master.lua). Records:
--   account/<id>                {id, login, created, hash, must_change, expires,
--                                reset_by, bootstrap_role, characters = {{name, role}}}
--   identity/local/<digest>     {account = id}      digest = digest(lower-case login name)
--   name/<character name>       {account = id}      keeps character names unique
--   audit/<time>-<random>       {kind, by, account, time, ...}
-- A character's role is stored in its account record; player/<name> (lode/std/player.lua)
-- holds only the character's game data.
--
-- Everything stateful is in fields of self, so a reload keeps it. The master makes
-- one service object (clone_object("lode/daemons/accounts")). A /reset also clones one per
-- request to receive the async results; those carry .svc and are not services.
local Accounts = {}

local function settings() return load_object("lode/daemons/settings").get() end

-- send() can fail when the client is gone; that is never worth stopping for.
local function tell(id, text) pcall(send, id, text) end

function Accounts:create()
  self.online = {}   -- character name -> connection id
  self.sessions = {} -- connection id -> {account, name, role}: who is playing what
  self.logins = {}   -- connection id -> login object
  self.live = {}     -- login and reset objects this service made (the only ones it serves)
  self.reserved = {} -- "n:<char name>" / "l:<login name>" -> connection id
  self.throttle = { names = {}, peers = {}, size = 0 }
  self.resets = {}   -- admin character -> times of recent resets
  self.boot_tries = 0
  self.seq = 0       -- counts login attempts and resets, to tell which came first
  self.reset_seq = {} -- account id -> seq of its latest admin reset
  self.lock_seq = {}  -- account id -> seq of its latest admin lock
end

function Accounts:tick()
  self.seq = self.seq + 1
  return self.seq
end

-- Did an admin reset this account after attempt stamp began?
function Accounts:reset_since(id, stamp)
  return (self.reset_seq[id] or 0) > (stamp or 0)
end

-- Did an admin lock this account after attempt stamp began?
function Accounts:lock_since(id, stamp)
  return ((self.lock_seq or {})[id] or 0) > (stamp or 0)
end

function Accounts:cfg() return settings() end

------------------------------------------------------------------------------
-- Start up: do any accounts exist? (the first one becomes an admin)

function Accounts:boot()
  local ok = pcall(list_objects, "account/", self, "_booted")
  if not ok then self:_booted("account/", nil, "unavailable") end
  if not self.dummy and not self.dummy_pending then
    self.dummy_pending = pcall(hash_password, random_secret(16), self, "_dummy")
  end
end

function Accounts:_booted(_, keys, err)
  if err then
    self.boot_tries = self.boot_tries + 1
    if self.boot_tries >= 3 then
      -- Too many accounts to list (or no database): safer to assume some exist
      -- than to hand out the admin role.
      log("accounts: cannot tell whether accounts exist; assuming they do")
      self.any = true
    else
      call_out(self, "boot", 5)
    end
    return
  end
  self.any = #keys > 0
end

-- A hash to check against when the account does not exist, so a missing account
-- costs the same time as a wrong password.
function Accounts:_dummy(hash, err)
  self.dummy_pending = nil
  if not err then self.dummy = hash end
end

-- nil until we know whether any account exists.
function Accounts:ready() return self.any ~= nil end

-- Does the config offer password accounts?
function Accounts:local_enabled()
  for _, p in ipairs(settings().providers) do
    if p == "local" then return true end
  end
  return false
end

-- Is any way to log in on offer?
function Accounts:providers()
  return self:local_enabled() or next(self:idp_set()) ~= nil
end

-- The external providers the config names and the driver has (idp_providers). A name
-- the driver does not know is logged and not offered.
-- Read on first use, not at boot: the settings file may run builder code, and the world is not up yet.
function Accounts:idp_set()
  if not self.idps then self:idp_boot() end
  return self.idps
end

function Accounts:idp_list()
  self:idp_set()
  return self.idp_order
end

function Accounts:idp_boot()
  self.idps, self.idp_order = {}, {}
  local have = {}
  local ok, list = pcall(idp_providers)
  for _, p in ipairs(ok and type(list) == "table" and list or {}) do have[p.name] = p.kind end
  for _, name in ipairs(settings().providers) do
    if name ~= "local" then
      if type(name) == "string" and have[name] then
        self.idps[name] = have[name]
        self.idp_order[#self.idp_order + 1] = name
      else
        log("accounts: provider '" .. tostring(name) .. "' is not set up in the driver (-idp-config); not offered")
      end
    end
  end
end

------------------------------------------------------------------------------
-- Names

local function word(name, min, max)
  return type(name) == "string" and #name >= min and #name <= max and name:match("^[a-z][a-z0-9_-]*$") ~= nil
end

-- Returns nil if fine, else a message.
function Accounts:check_login_name(name)
  if name == "new" or name == "quit" or not word(name, 3, 20) then
    return "Use 3 to 20 lower-case letters, digits, - or _, starting with a letter."
  end
end

function Accounts:check_char_name(name)
  if not word(name, 3, 16) then
    return "Use 3 to 16 lower-case letters, digits, - or _, starting with a letter."
  end
  for _, r in ipairs(settings().reserved_names) do
    if r == name then return "That name is not available." end
  end
end

-- Hold a name for one connection while it is being claimed, so two players
-- cannot both win. kind is "n" (character) or "l" (login). False if held.
function Accounts:reserve(kind, name, id)
  local k = kind .. ":" .. name
  if self.reserved[k] and self.reserved[k] ~= id then return false end
  self.reserved[k] = id
  return true
end

-- id (optional): free the hold only if that connection holds it.
function Accounts:release(kind, name, id)
  local k = kind .. ":" .. name
  if id == nil or self.reserved[k] == id then self.reserved[k] = nil end
end

-- A connection is gone or finished: free everything it held.
function Accounts:drop(login)
  self.live[login] = nil
  if self.logins[login.id] == login then self.logins[login.id] = nil end
  for k, id in pairs(self.reserved) do
    if id == login.id then self.reserved[k] = nil end
  end
end

------------------------------------------------------------------------------
-- Throttling: failures per account name and per address, with a lockout.

function Accounts:peer(id)
  local ok, addr = pcall(peer_address, id)
  return ok and addr or "unknown"
end

-- Throttle keys are capped so a typed name of any length costs bounded memory.
-- Valid names are at most 20 bytes, so they never collide; only junk names can
-- share a key, and they are never real accounts.
local function nkey(name) return name and name:sub(1, 64) end

local function entry(tbl, key, now, window)
  local e = tbl[key]
  if e and now - e.last > window and now >= e.locked then e = nil end -- stale
  return e
end

-- Staff accounts (cfg.staff_roles) may get their own lockout rule (cfg.staff_lockout).
function Accounts:is_staff(acc, cfg)
  cfg = cfg or settings()
  for _, ch in ipairs(acc and acc.characters or {}) do
    if cfg.staff[ch.role] then return true end
  end
  return false
end

-- Which table and key count failures for this name: a staff account in "address"
-- mode is counted per name+address, in its own table so that a typed name can
-- never forge such a key.
local function slot(self, cfg, name, addr, acc)
  local t = self.throttle
  name = nkey(name)
  if cfg.staff_lockout == "address" and acc and self:is_staff(acc, cfg) then
    t.pairs = t.pairs or {}
    return t.pairs, name .. "\0" .. addr, true
  end
  return t.names, name, false
end

-- Seconds left on a lockout for this name or address (0 if none). name may be nil.
-- acc (the account record, when known) lets a staff account follow staff_lockout:
--   "off": its name's lockout is ignored, but still returned as the second value
--          ("shadow") so the reply can look exactly like that of any other name;
--   "address": only the lockout of this name+address counts.
-- Without acc, or with staff_lockout "normal", every name is treated alike.
function Accounts:locked(name, addr, acc)
  local now, cfg, left, shadow = time(), settings(), 0, 0
  local staff = acc and cfg.staff_lockout ~= "normal" and self:is_staff(acc, cfg)
  local tbl, key, own = slot(self, cfg, name or "", addr, acc)
  local en = name and entry(self.throttle.names, nkey(name), now, cfg.lockout_seconds)
  local ep = entry(self.throttle.peers, addr, now, cfg.lockout_seconds)
  if en then
    if not staff then left = en.locked - now elseif cfg.staff_lockout == "off" then shadow = en.locked - now end
  end
  local eo = name and own and entry(tbl, key, now, cfg.lockout_seconds)
  if eo then left = math.max(left, eo.locked - now) end
  if ep then left = math.max(left, ep.locked - now) end
  return math.max(left, 0), math.max(shadow, 0)
end

local function bump(self, tbl, key, now, cfg, limit)
  local e = entry(tbl, key, now, cfg.lockout_seconds)
  if not e then
    e = { count = 0, last = now, locked = 0 }
    tbl[key] = e
    self.throttle.size = self.throttle.size + 1
  end
  e.count, e.last = e.count + 1, now
  local count = e.count
  if count >= limit then e.locked, e.count = now + cfg.lockout_seconds, 0 end
  return count
end

-- Count a failure. Returns how many seconds to delay the reply (never blocks).
-- Addresses may be shared, so their limit is higher than the per-name one.
-- acc is the account record when the name exists (see locked).
function Accounts:fail(name, addr, acc)
  local now, cfg = time(), settings()
  if self.throttle.size > 2000 then self:_sweep(now, cfg) end
  local n = 0
  if name then
    local tbl, key = slot(self, cfg, name, addr, acc)
    n = bump(self, tbl, key, now, cfg, cfg.max_failures)
  end
  local p = bump(self, self.throttle.peers, addr, now, cfg, cfg.max_failures * 4)
  return math.min(math.max(n, p), 10)
end

function Accounts:succeeded(name, addr)
  name = nkey(name)
  self.throttle.names[name] = nil
  if self.throttle.pairs and addr then self.throttle.pairs[name .. "\0" .. addr] = nil end
end

function Accounts:_sweep(now, cfg)
  local size = 0
  for _, tbl in pairs({ self.throttle.names, self.throttle.peers, self.throttle.pairs or {} }) do
    for k, e in pairs(tbl) do
      if now - e.last > cfg.lockout_seconds and now >= e.locked then tbl[k] = nil else size = size + 1 end
    end
  end
  self.throttle.size = size
end

------------------------------------------------------------------------------
-- Roles

function Accounts:can(cfg, role, permission)
  for _, p in ipairs(cfg.roles[role] or {}) do
    if p == permission then return true end
  end
  return false
end

local function highest(cfg, acc)
  local top = 0
  for _, ch in ipairs(acc.characters or {}) do top = math.max(top, cfg.rank[ch.role] or 0) end
  return top
end

------------------------------------------------------------------------------
-- Audit entries for other services (lode/daemons/bugs.lua): only this file may write audit/.
-- fields holds ids and numbers, never player text. It cannot override kind, by or time.
function Accounts:audit(kind, by, fields)
  local now = time()
  local entry = {}
  for k, v in pairs(fields or {}) do entry[k] = v end
  entry.kind, entry.by, entry.time = kind, by, now
  save_object("audit/" .. now .. "-" .. random_secret(8), entry)
end

------------------------------------------------------------------------------
-- Records. Only objects this service made may use these, and each acts only on
-- what that object holds. (The driver does not isolate builder code yet, so this
-- stops mistakes and casual misuse, not a determined attacker; the hard guard is
-- valid_save / valid_restore / valid_list in master.lua.) They raise when the
-- driver is busy; callers use pcall.

-- Only the service the master made may serve records: a builder who clones
-- lode/daemons/accounts gets a working copy, but object_maker (set by the driver) shows
-- it was not made by master.lua.
local function served(self, who)
  if object_maker(self) ~= "lode/master.lua" or not self.live[who] then error("not a login object", 3) end
end

function Accounts:new_login(id)
  if object_maker(self) ~= "lode/master.lua" then error("not the accounts service", 2) end
  local login = clone_object(self.login_path or "lode/daemons/login") -- set login_path to use your own class
  self.live[login] = true
  self.logins[id] = login
  login:setup(id, self)
  return login
end

function Accounts:load_identity(who, name, method)
  served(self, who)
  restore_object("identity/local/" .. digest(name), who, method)
end

function Accounts:load_account(who, id, method)
  served(self, who)
  if type(id) ~= "string" or not id:match("^[0-9a-f]+$") then error("bad account id", 2) end
  restore_object("account/" .. id, who, method)
end

function Accounts:load_name(who, name, method)
  served(self, who)
  if not word(name, 3, 20) then error("bad name", 2) end
  restore_object("name/" .. name, who, method)
end

function Accounts:save_name(who, name)
  served(self, who)
  if self.reserved["n:" .. name] ~= who.id then error("name not reserved", 2) end
  save_object("name/" .. name, { account = who.account.id })
end

function Accounts:save_account(who, acc)
  served(self, who)
  if acc.id ~= who.account.id then error("wrong account", 2) end
  save_object("account/" .. acc.id, acc)
end

-- Make the account for a finished registration. Returns the record, or nil and
-- a message. The first account on an empty database gets the first_account_role
-- for its first character.
function Accounts:create_account(who, hash)
  served(self, who)
  local cfg = settings()
  if self.any == nil then return nil, "The server is still starting. Try again in a moment." end
  if self.reserved["l:" .. who.reg_name] ~= who.id then return nil, "That account name is no longer held. Start again." end
  local acc = {
    id = random_secret(12), login = who.reg_name, created = time(), hash = hash,
    must_change = false, characters = {}, identities = { { provider = "local" } },
  }
  if not self.any then acc.bootstrap_role = cfg.first_account_role end
  -- Account first: an account with no identity is unreachable, but an identity
  -- with no account would be a login name that cannot work.
  local ok = pcall(function()
    save_object("account/" .. acc.id, acc)
    save_object("identity/local/" .. digest(acc.login), { account = acc.id })
  end)
  if not ok then return nil, "The server is busy. Try again in a moment." end
  self.any = true -- set in the same apply as the check, so two first accounts cannot both win
  self:release("l", acc.login)
  return acc
end

-- Add a character to a fresh copy of the account (mutate in lode/daemons/login.lua does it).
function Accounts:next_role(cfg, acc)
  local role = acc.bootstrap_role or cfg.default_role
  acc.bootstrap_role = nil
  return role
end

------------------------------------------------------------------------------
-- Sessions

-- Register a connection as playing a character. Returns true, or false and a
-- message. The same character on another connection is kicked; other characters
-- of the account follow the multiplay setting.
function Accounts:attach(who, ch)
  served(self, who)
  local cfg, id = settings(), who.id
  if cfg.multiplay == "one" then
    for sid, s in pairs(self.sessions) do
      if s.account == who.account.id and s.name ~= ch.name and sid ~= id then
        return false, "Another character on this account is already playing, and this MUD allows one at a time."
      end
    end
  end
  local old = self.online[ch.name]
  if old and old ~= id then
    self.sessions[old] = nil
    kick(old, "\n{yellow}You logged in again from another connection; this one is closed.{/}\n")
    tell(id, "{yellow}You took over " .. ch.name .. " from your other connection.{/}\n")
  end
  local names = {}
  for _, c in ipairs(who.account.characters or {}) do names[#names + 1] = c.name end
  self.sessions[id] = { account = who.account.id, name = ch.name, role = ch.role, characters = names }
  self.online[ch.name] = id
  self.master:enter(id, ch.name, ch.role)
  return true
end

-- The names of the other characters on the account of the player on connection id (empty if
-- none, or if the connection is not playing). For features that move settings between them.
function Accounts:siblings(id)
  local s, out = self.sessions[id], {}
  for _, n in ipairs(s and s.characters or {}) do
    if n ~= s.name then out[#out + 1] = n end
  end
  return out
end

-- The master calls this when a playing connection goes away.
function Accounts:left(id)
  local s = self.sessions[id]
  if not s then return end
  self.sessions[id] = nil
  if self.online[s.name] == id then self.online[s.name] = nil end
end

------------------------------------------------------------------------------------------------------------------------------------------------------
-- Admin actions: /reset, /lock and /unlock <login name or character name>, and
-- /promote <character> <role> (the "role" action: a character name only).
-- They share one request flow and one rate limit (reset_limit per reset_window).

local PERMISSION = { reset = "account.reset", lock = "account.lock", unlock = "account.lock", role = "role.set" }
local USAGE = {
  reset = "Usage: /reset <account login name or character name>\n",
  lock = "Usage: /lock <account login name or character name> [reason]\n",
  unlock = "Usage: /unlock <account login name or character name>\n",
  role = "Usage: /promote <character> <role>\n",
}

-- "Arch Wizard", "arch-wizard" and "arch_wizard" all name the role arch_wizard.
local function role_key(text) return (text:lower():gsub("^%s+", ""):gsub("%s+$", ""):gsub("[%s-]+", "_")) end
local function role_label(role) return (role:gsub("_", " ")) end
local REASON_MAX = 100

local function finish(self, msg)
  if msg then tell(self.admin.id, msg) end
  self.svc.live[self] = nil
  self.temp, self.new_hash = nil, nil
end

-- Called by the master for /reset, /lock or /unlock typed on connection id. The
-- caller is found in our own session table, never taken from an argument.
function Accounts:admin_action(id, action, target, reason)
  local s = self.sessions[id]
  if not s then return end
  local cfg, now = settings(), time()
  if not self:can(cfg, s.role, PERMISSION[action]) then return tell(id, "You may not do that.\n") end
  if not target then return tell(id, USAGE[action]) end
  target = target:lower()
  if #target > 40 or not target:match("^[a-z0-9_-]+$") then return tell(id, "No such account or character.\n") end
  local new_role
  if action == "role" then
    new_role = role_key(reason or "")
    if new_role == "" then return tell(id, USAGE[action]) end
    if not cfg.rank[new_role] then
      local names = {}
      for _, r in ipairs(cfg.role_order) do names[#names + 1] = role_label(r) end
      return tell(id, "Unknown role. Roles: " .. escape(table.concat(names, ", ")) .. ".\n")
    end
    if target == s.name then return tell(id, "You cannot change your own role.\n") end
  end

  local recent = {}
  for _, t in ipairs(self.resets[s.name] or {}) do
    if now - t < cfg.reset_window then recent[#recent + 1] = t end
  end
  if #recent >= cfg.reset_limit then
    self.resets[s.name] = recent
    return tell(id, (action == "reset" and "You have reset too many accounts recently."
      or "You have used /reset, /lock, /unlock and /promote too many times recently.") .. " Try again later.\n")
  end
  recent[#recent + 1] = now
  self.resets[s.name] = recent

  local req = clone_object("lode/daemons/accounts")
  req.svc, req.target, req.action = self, target, action
  -- Keep the reason short and free of control characters; it is escaped when shown.
  req.reason = reason and action ~= "role" and reason:gsub("%c", " "):sub(1, REASON_MAX) or nil
  req.new_role = new_role
  req.admin = { id = id, name = s.name, role = s.role, account = s.account }
  self.live[req] = true
  if not pcall(restore_object, "name/" .. target, req, "_r_name") then
    finish(req, "The server is busy. Try again in a moment.\n")
  end
end

function Accounts:reset(id, target) return self:admin_action(id, "reset", target) end
function Accounts:lock(id, target, reason) return self:admin_action(id, "lock", target, reason) end
function Accounts:unlock(id, target) return self:admin_action(id, "unlock", target) end
function Accounts:promote(id, target, role) return self:admin_action(id, "role", target, role) end

local NOPE = "No such account or character.\n"
local BUSY = "That did not work. Try again in a moment.\n"

function Accounts:_r_name(_, data, err)
  if err then return finish(self, BUSY) end
  if data then return self:_r_load(data.account) end
  if self.action == "role" then return finish(self, NOPE) end -- a character name, never a login name
  if not pcall(restore_object, "identity/local/" .. digest(self.target), self, "_r_ident") then finish(self, BUSY) end
end

function Accounts:_r_ident(_, data, err)
  if err then return finish(self, BUSY) end
  if not data then return finish(self, NOPE) end
  self:_r_load(data.account)
end

function Accounts:_r_load(account_id)
  self.acc_id = account_id
  if type(account_id) ~= "string" or not pcall(restore_object, "account/" .. account_id, self, "_r_acct") then
    finish(self, BUSY)
  end
end

-- Is the admin still playing the same character, and does it outrank the account?
-- Returns nil if so, else a message ("" means say nothing).
function Accounts:_r_refuse(cfg, acc)
  local s = self.svc.sessions[self.admin.id]
  if not s or s.name ~= self.admin.name or not self.svc:can(cfg, s.role, PERMISSION[self.action]) then return "" end
  if self.action == "reset" and not acc.hash then
    return "That account has no local password, so a password reset does not apply to it.\n"
  end
  if self.action == "lock" and acc.id == s.account then return "You cannot lock your own account.\n" end
  if self.action == "role" then
    if self.target == s.name then return "You cannot change your own role.\n" end
    return nil -- role.set is the top of the ladder: no outrank rule, any level may be set
  end
  if (cfg.rank[s.role] or 0) <= highest(cfg, acc) then
    return "Your role does not outrank every character on that account.\n"
  end
end

function Accounts:_r_acct(_, acc, err)
  if err then return finish(self, BUSY) end
  if not acc then return finish(self, NOPE) end
  local msg = self:_r_refuse(settings(), acc)
  if msg then return finish(self, msg ~= "" and msg or nil) end
  if self.action ~= "reset" then return self:_r_commit(nil, acc) end -- no hashing to wait for
  self.temp = random_secret(8)
  if not pcall(hash_password, self.temp, self, "_r_hashed") then finish(self, BUSY) end
end

function Accounts:_r_hashed(hash, err)
  if err then return finish(self, BUSY) end
  self.new_hash = hash
  -- Read the account again: it may have changed while the hash was made.
  if not pcall(restore_object, "account/" .. self.acc_id, self, "_r_commit") then finish(self, BUSY) end
end

-- Close every connection of the account that is playing or logging in.
local function kick_account(svc, id, text)
  for sid, s in pairs(svc.sessions) do
    if s.account == id then kick(sid, text) end
  end
  for sid, l in pairs(svc.logins) do
    local known = l.account or l.candidate
    if known and known.id == id then kick(sid, text) end
  end
end

-- Lock or unlock the account record (fields: locked, locked_by, locked_at,
-- locked_reason). Returns the message for the admin, or nil if nothing changed.
function Accounts:_r_flag(acc, now)
  if self.action == "lock" then
    acc.locked, acc.locked_by, acc.locked_at, acc.locked_reason = true, self.admin.name, now, self.reason
    return "Locked account '" .. acc.login .. "'" .. (self.reason and (" (" .. escape(self.reason) .. ")") or "")
      .. ". Its open connections were closed.\n"
  end
  if not acc.locked then return nil, "That account is not locked.\n" end
  acc.locked, acc.locked_by, acc.locked_at, acc.locked_reason = nil, nil, nil, nil
  return "Unlocked account '" .. acc.login .. "'.\n"
end

-- Set the role of the character self.target. Returns the message for the admin, or nil and
-- a reason nothing changed, and the old role.
function Accounts:_r_setrole(acc)
  for _, ch in ipairs(acc.characters or {}) do
    if ch.name == self.target then
      if ch.role == self.new_role then return nil, ch.name .. " is already " .. role_label(ch.role) .. ".\n" end
      local old = ch.role
      ch.role = self.new_role
      return ch.name .. " is now " .. role_label(self.new_role) .. " (was " .. role_label(old) .. ").\n", nil, old
    end
  end
  return nil, NOPE
end

function Accounts:_r_commit(_, acc, err)
  if err or not acc then return finish(self, BUSY) end
  local cfg, now = settings(), time()
  local msg = self:_r_refuse(cfg, acc)
  if msg then return finish(self, msg ~= "" and msg or nil) end
  local done, old_role
  if self.action == "reset" then
    acc.hash, acc.must_change = self.new_hash, true
    acc.expires, acc.reset_by = now + cfg.reset_ttl, self.admin.name
  elseif self.action == "role" then
    local nothing
    done, nothing, old_role = self:_r_setrole(acc)
    if nothing then return finish(self, nothing) end
  else
    local nothing
    done, nothing = self:_r_flag(acc, now)
    if nothing then return finish(self, nothing) end
  end
  local ok = pcall(function()
    save_object("account/" .. acc.id, acc)
    save_object("audit/" .. now .. "-" .. random_secret(8), {
      kind = self.action, by = self.admin.name, by_account = self.admin.account,
      account = acc.id, login = acc.login, time = now,
      reason = self.action == "lock" and self.reason or nil,
      character = self.action == "role" and self.target or nil,
      role = self.action == "role" and self.new_role or nil, previous = old_role,
    })
  end)
  if not ok then return finish(self, BUSY) end
  log("accounts: " .. self.admin.name .. " did " .. self.action .. " on account " .. acc.id)

  local svc = self.svc
  if self.action == "role" then
    -- The role is read when a character is chosen, so a character that is playing now keeps the
    -- old one until it logs in again: close that connection so the change applies at once.
    local sid = svc.online[self.target]
    if sid then kick(sid, "\n{yellow}Your role changed to " .. role_label(self.new_role) .. ". Please log in again.{/}\n") end
    return finish(self, done)
  end
  if self.action == "lock" then
    svc.lock_seq = svc.lock_seq or {}
    svc.lock_seq[acc.id] = svc:tick()
    kick_account(svc, acc.id, "\n{yellow}An administrator locked this account.{/}\n")
    return finish(self, done)
  elseif self.action == "unlock" then
    return finish(self, done)
  end
  svc.reset_seq[acc.id] = svc:tick()
  kick_account(svc, acc.id, "\n{yellow}An administrator reset this account's password.{/}\n")
  finish(self, "Password reset for account '" .. acc.login .. "'. Temporary password (shown once): "
    .. self.temp .. "\nIt works for " .. math.floor(cfg.reset_ttl / 3600) .. " hours. The player must choose a new one at login.\n")
end

------------------------------------------------------------------------------
-- External identity (doc/contracts/accounts.md): identity/<provider>/<digest(subject)>
-- holds {account = id}. Accounts link by (provider, subject) only, never by name or e-mail.
-- An unlinked identity is saved as {unlinked = true}, since keys cannot be deleted.

local function ext_key(provider, subject) return "identity/" .. provider .. "/" .. digest(subject) end

function Accounts:load_ext(who, provider, subject, method)
  served(self, who)
  if not self:idp_set()[provider] or type(subject) ~= "string" then error("unknown provider", 2) end
  restore_object(ext_key(provider, subject), who, method)
end

-- Record that the (loaded, saved) account owns this identity. The caller has reserved
-- the identity ("i" in reserve) and has just read that nothing owns it.
function Accounts:link_ext(who, acc, provider, subject)
  served(self, who)
  if acc.id ~= who.account.id or not self:idp_set()[provider] then error("wrong account", 2) end
  save_object(ext_key(provider, subject), { account = acc.id })
end

-- A first sign-in with no linked account makes one with no password. It never gets
-- first_account_role: whoever the provider lets in must not become the first admin;
-- use the operator command "grant" for that. Returns the record, or nil and a message.
function Accounts:create_ext_account(who, provider, claims)
  served(self, who)
  if not self:idp_set()[provider] then error("unknown provider", 2) end
  local d = digest(claims.subject)
  local acc = {
    id = random_secret(12), login = (provider .. "-" .. d:sub(1, 12)):sub(1, 40), created = time(),
    must_change = false, characters = {}, identities = { { provider = provider, subject = d } },
  }
  local ok = pcall(function()
    save_object("account/" .. acc.id, acc)
    save_object(ext_key(provider, claims.subject), { account = acc.id })
  end)
  if not ok then return nil, "The server is busy. Try again in a moment." end
  self.any = true
  return acc
end

------------------------------------------------------------------------------
-- Operator commands: `wheal operator <command> ARG...` (doc/contracts/accounts.md).
-- One command per run, no players. The master hands args to Accounts:operator, which
-- returns text at once or calls operator_result when it is done. Nothing here is ever
-- logged with a password. Every change writes an audit/ entry with by = "operator".

local OPERATOR_USAGE = [[
Commands:
  grant <login> <character> <role>   add a character with a role; makes the account (with a temporary password) if it has none
  reset <login>                      new temporary password for a password account
  unlock <login>                     undo /lock
  unlink <login|provider:subject> <provider>   remove an external identity
  list-admins                        accounts with a character that may reset passwords
]]

local function op_done(self, text, ok)
  self.finished = true
  operator_result(text, ok ~= false)
end

local function op_busy(self) return op_done(self, "The database is busy. Nothing was changed.", false) end

-- Read several keys; then self[after](self, got) with got[key] = data or false.
function Accounts:op_fetch(keys, after)
  self.got, self.want, self.after = {}, #keys, after
  for _, k in ipairs(keys) do
    if not pcall(restore_object, k, self, "_op_got") then return op_busy(self) end
  end
end

function Accounts:_op_got(key, data, err)
  if err then return op_busy(self) end
  self.got[key], self.want = data or false, self.want - 1
  if self.want == 0 then self[self.after](self, self.got) end
end

function Accounts:operator(args)
  if object_maker(self) ~= "lode/master.lua" then error("not the accounts service", 2) end
  local cmd = args[1]
  local handler = ({ grant = "op_grant", reset = "op_reset", unlock = "op_unlock", unlink = "op_unlink",
    ["list-admins"] = "op_list" })[cmd]
  if not handler then return operator_result("Unknown command.\n" .. OPERATOR_USAGE, false) end
  local req = clone_object("lode/daemons/accounts") -- one request object receives the async results
  req.svc, req.args, req.cfg = self, args, settings()
  self.live[req] = true
  -- A handler returns text only to refuse (bad arguments, busy); otherwise the answer
  -- arrives later through operator_result, when the reads, hashing and saves are done.
  local text = req[handler](req)
  if text then
    self.live[req] = nil
    operator_result(text, false)
  end
end

-- Save the account and an audit entry, then finish.
local function op_commit(self, kind, acc, extra, text, more)
  local now = time()
  local ok = pcall(function()
    save_object("account/" .. acc.id, acc)
    for k, v in pairs(more or {}) do save_object(k, v) end
    save_object("audit/" .. now .. "-" .. random_secret(8), {
      kind = kind, by = "operator", account = acc.id, login = acc.login, time = now, detail = extra })
  end)
  if not ok then return op_busy(self) end
  op_done(self, text, true)
end

local function op_login_arg(self, i)
  local login = (self.args[i] or ""):lower()
  if self.svc:check_login_name(login) then return nil, "That is not a valid login name.\n" end
  return login
end

-- Find an account by local login, or by provider:subject. Calls self[after](acc) via fetch.
function Accounts:op_find(target, after)
  self.found_after = after
  local key
  local prov, subject = target:match("^([a-z0-9_-]+):(.+)$")
  if prov then key = "identity/" .. prov .. "/" .. digest(subject) else key = "identity/local/" .. digest(target:lower()) end
  self:op_fetch({ key }, "_op_found_ident")
end

function Accounts:_op_found_ident(got)
  local _, ident = next(got)
  if not ident or not ident.account then return op_done(self, "No such account.\n", false) end
  self:op_fetch({ "account/" .. ident.account }, "_op_found_acct")
end

function Accounts:_op_found_acct(got)
  local _, acc = next(got)
  if not acc then return op_done(self, "No such account.\n", false) end
  self[self.found_after](self, acc)
end

local function temp_password_text(self, acc, what)
  return what .. " for account '" .. acc.login .. "'. Temporary password (shown once): " .. self.temp .. "\nIt works for "
    .. math.floor(self.cfg.reset_ttl / 3600) .. " hours; the player must choose a new one at login. A server that is running keeps old sessions: kick the account or restart it.\n"
end

function Accounts:op_reset()
  local login, bad = op_login_arg(self, 2)
  if not login then return bad end
  self.target = login
  self:op_find(login, "_op_reset_have")
end

function Accounts:_op_reset_have(acc)
  if not acc.hash then return op_done(self, "That account has no local password. Use grant, or unlink then sign in again.\n", false) end
  self.acc, self.temp = acc, random_secret(8)
  if not pcall(hash_password, self.temp, self, "_op_reset_hashed") then op_busy(self) end
end

function Accounts:_op_reset_hashed(hash, err)
  if err then return op_done(self, "Could not hash the password. Nothing was changed.\n", false) end
  local acc = self.acc
  acc.hash, acc.must_change, acc.expires, acc.reset_by = hash, true, time() + self.cfg.reset_ttl, "operator"
  op_commit(self, "reset", acc, nil, temp_password_text(self, acc, "Password reset"))
end

function Accounts:op_unlock()
  local login, bad = op_login_arg(self, 2)
  if not login then return bad end
  self:op_find(login, "_op_unlock_have")
end

function Accounts:_op_unlock_have(acc)
  if not acc.locked then return op_done(self, "That account is not locked.\n", false) end
  acc.locked, acc.locked_by, acc.locked_at, acc.locked_reason = nil, nil, nil, nil
  op_commit(self, "unlock", acc, nil, "Unlocked account '" .. acc.login .. "'.\n")
end

function Accounts:op_unlink()
  local target, provider = self.args[2], self.args[3]
  if not target or not provider or provider == "local" or #target > 120 or not provider:match("^[a-z0-9_-]+$") then
    return "Usage: unlink <login|provider:subject> <provider>\n"
  end
  if not target:find(":", 1, true) then
    local login, bad = op_login_arg(self, 2)
    if not login then return bad end
    target = login
  end
  self.provider = provider
  self:op_find(target, "_op_unlink_have")
end

function Accounts:_op_unlink_have(acc)
  local keep, tombs, removed = {}, {}, false
  for _, ident in ipairs(acc.identities or {}) do
    if ident.provider == self.provider and ident.subject then
      removed = true
      tombs["identity/" .. ident.provider .. "/" .. ident.subject] = { unlinked = true }
    else
      keep[#keep + 1] = ident
    end
  end
  if not removed then return op_done(self, "That account has no such identity.\n", false) end
  if #keep == 0 and not acc.hash then
    return op_done(self, "That is the account's only way in. Give it a password first (grant), then unlink.\n", false)
  end
  acc.identities = keep
  op_commit(self, "unlink", acc, self.provider, "Unlinked " .. self.provider .. " from account '" .. acc.login .. "'.\n", tombs)
end

function Accounts:op_grant()
  local login, bad = op_login_arg(self, 2)
  if not login then return bad end
  local char, role = (self.args[3] or ""):lower(), self.args[4] or ""
  if self.svc:check_char_name(char) then return "That is not a valid character name.\n" end
  if not self.cfg.rank[role] then return "Unknown role. Roles: " .. table.concat(self.cfg.role_order, ", ") .. "\n" end
  self.login, self.char, self.role = login, char, role
  self:op_fetch({ "identity/local/" .. digest(login), "name/" .. char }, "_op_grant_read")
end

function Accounts:_op_grant_read(got)
  local ident, name = got["identity/local/" .. digest(self.login)], got["name/" .. self.char]
  if ident and ident.account then
    if name and name.account ~= ident.account then return op_done(self, "That character name belongs to another account.\n", false) end
    return self:op_fetch({ "account/" .. ident.account }, "_op_grant_have")
  end
  if name then return op_done(self, "That character name is taken.\n", false) end
  self.temp = random_secret(8)
  if not pcall(hash_password, self.temp, self, "_op_grant_hashed") then op_busy(self) end
end

function Accounts:_op_grant_have(got)
  local _, acc = next(got)
  if not acc then return op_done(self, "The account record is missing.\n", false) end
  local more = {}
  for _, ch in ipairs(acc.characters) do
    if ch.name == self.char then ch.role, more = self.role, nil end
  end
  if more then
    if #acc.characters >= self.cfg.max_characters then return op_done(self, "That account has the most characters allowed.\n", false) end
    acc.characters[#acc.characters + 1] = { name = self.char, role = self.role }
    more = { ["name/" .. self.char] = { account = acc.id } }
  end
  op_commit(self, "grant", acc, self.char .. ":" .. self.role, "Granted " .. self.role .. " to " .. self.char .. " on account '" .. acc.login .. "'.\n", more)
end

function Accounts:_op_grant_hashed(hash, err)
  if err then return op_done(self, "Could not hash the password. Nothing was changed.\n", false) end
  local acc = {
    id = random_secret(12), login = self.login, created = time(), hash = hash, must_change = true,
    expires = time() + self.cfg.reset_ttl, reset_by = "operator", identities = { { provider = "local" } },
    characters = { { name = self.char, role = self.role } },
  }
  local more = { ["identity/local/" .. digest(self.login)] = { account = acc.id }, ["name/" .. self.char] = { account = acc.id } }
  op_commit(self, "grant", acc, self.char .. ":" .. self.role, temp_password_text(self, acc, "Created account and granted " .. self.role .. " to " .. self.char), more)
end

local ADMIN_SCAN = 2000 -- accounts read by list-admins

function Accounts:op_list()
  if not pcall(list_objects, "account/", self, "_op_list_keys") then return "The database is busy.\n" end
end

function Accounts:_op_list_keys(_, keys, err)
  if err or not keys then return op_busy(self) end
  self.keys, self.at, self.lines = keys, 1, {}
  if #keys > ADMIN_SCAN then self.lines[1] = "(only the first " .. ADMIN_SCAN .. " accounts were read)" end
  self:_op_list_next()
end

function Accounts:_op_list_next()
  local batch = {}
  for i = self.at, math.min(self.at + 19, #self.keys, ADMIN_SCAN) do batch[#batch + 1] = self.keys[i] end
  self.at = self.at + 20
  if #batch == 0 then
    table.sort(self.lines)
    return op_done(self, (#self.lines > 0 and table.concat(self.lines, "\n") or "No admin accounts.") .. "\n", true)
  end
  self:op_fetch(batch, "_op_list_got")
end

function Accounts:_op_list_got(got)
  for _, acc in pairs(got) do
    if acc then
      for _, ch in ipairs(acc.characters or {}) do
        if self.svc:can(self.cfg, ch.role, "account.reset") then
          self.lines[#self.lines + 1] = (acc.login or "?") .. "  " .. ch.name .. " (" .. ch.role .. ")" .. (acc.locked and "  LOCKED" or "")
        end
      end
    end
  end
  self:_op_list_next()
end

return Accounts
