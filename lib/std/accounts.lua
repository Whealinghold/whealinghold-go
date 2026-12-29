-- The account store and its rules (doc/contracts/accounts.md, doc/lib/accounts.md).
--
-- This is the ONLY file that may use the key families account/, identity/,
-- name/ and audit/ (see PROTECTED in master.lua). Records:
--   account/<id>                {id, login, created, hash, must_change, expires,
--                                reset_by, bootstrap_role, characters = {{name, role}}}
--   identity/local/<digest>     {account = id}      digest = digest(lower-case login name)
--   name/<character name>       {account = id}      keeps character names unique
--   audit/<time>-<random>       {kind, by, account, time, ...}
-- A character's role is stored in its account record; player/<name> (std/player.lua)
-- holds only the character's game data.
--
-- Everything stateful is in fields of self, so a reload keeps it. The master makes
-- one service object (clone_object("std/accounts")). A /reset also clones one per
-- request to receive the async results; those carry .svc and are not services.
local Accounts = {}

local function settings() return load_object("std/settings").get() end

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

function Accounts:providers()
  for _, p in ipairs(settings().providers) do
    if p == "local" then return true end
  end
  return false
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

function Accounts:release(kind, name)
  self.reserved[kind .. ":" .. name] = nil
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
-- Audit entries for other services (std/bugs.lua): only this file may write audit/.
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
-- std/accounts gets a working copy, but object_maker (set by the driver) shows
-- it was not made by master.lua.
local function served(self, who)
  if object_maker(self) ~= "master.lua" or not self.live[who] then error("not a login object", 3) end
end

function Accounts:new_login(id)
  if object_maker(self) ~= "master.lua" then error("not the accounts service", 2) end
  local login = clone_object(self.login_path or "std/login") -- set login_path to use your own class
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

-- Add a character to a fresh copy of the account (mutate in std/login.lua does it).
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
  self.sessions[id] = { account = who.account.id, name = ch.name, role = ch.role }
  self.online[ch.name] = id
  self.master:enter(id, ch.name, ch.role)
  return true
end

-- The master calls this when a playing connection goes away.
function Accounts:left(id)
  local s = self.sessions[id]
  if not s then return end
  self.sessions[id] = nil
  if self.online[s.name] == id then self.online[s.name] = nil end
end

------------------------------------------------------------------------------------------------------------------------------------------------------
-- Admin actions: /reset, /lock and /unlock <login name or character name>
-- They share one request flow and one rate limit (reset_limit per reset_window).

local PERMISSION = { reset = "account.reset", lock = "account.lock", unlock = "account.lock" }
local USAGE = {
  reset = "Usage: /reset <account login name or character name>\n",
  lock = "Usage: /lock <account login name or character name> [reason]\n",
  unlock = "Usage: /unlock <account login name or character name>\n",
}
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

  local recent = {}
  for _, t in ipairs(self.resets[s.name] or {}) do
    if now - t < cfg.reset_window then recent[#recent + 1] = t end
  end
  if #recent >= cfg.reset_limit then
    self.resets[s.name] = recent
    return tell(id, (action == "reset" and "You have reset too many accounts recently."
      or "You have used /reset, /lock and /unlock too many times recently.") .. " Try again later.\n")
  end
  recent[#recent + 1] = now
  self.resets[s.name] = recent

  local req = clone_object("std/accounts")
  req.svc, req.target, req.action = self, target, action
  -- Keep the reason short and free of control characters; it is escaped when shown.
  req.reason = reason and reason:gsub("%c", " "):sub(1, REASON_MAX) or nil
  req.admin = { id = id, name = s.name, role = s.role, account = s.account }
  self.live[req] = true
  if not pcall(restore_object, "name/" .. target, req, "_r_name") then
    finish(req, "The server is busy. Try again in a moment.\n")
  end
end

function Accounts:reset(id, target) return self:admin_action(id, "reset", target) end
function Accounts:lock(id, target, reason) return self:admin_action(id, "lock", target, reason) end
function Accounts:unlock(id, target) return self:admin_action(id, "unlock", target) end

local NOPE = "No such account or character.\n"
local BUSY = "That did not work. Try again in a moment.\n"

function Accounts:_r_name(_, data, err)
  if err then return finish(self, BUSY) end
  if data then return self:_r_load(data.account) end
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

function Accounts:_r_commit(_, acc, err)
  if err or not acc then return finish(self, BUSY) end
  local cfg, now = settings(), time()
  local msg = self:_r_refuse(cfg, acc)
  if msg then return finish(self, msg ~= "" and msg or nil) end
  local done
  if self.action == "reset" then
    acc.hash, acc.must_change = self.new_hash, true
    acc.expires, acc.reset_by = now + cfg.reset_ttl, self.admin.name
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
    })
  end)
  if not ok then return finish(self, BUSY) end
  log("accounts: " .. self.admin.name .. " did " .. self.action .. " on account " .. acc.id)

  local svc = self.svc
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

return Accounts
