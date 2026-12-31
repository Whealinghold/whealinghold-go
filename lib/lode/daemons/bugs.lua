-- Codacy ignores this file (.codacy.yml) because of its length. It stays one file on
-- purpose: master.lua's PROTECTED lets only this path use the bug/ keys, so a split
-- would change the key protection, doc/contracts/bugs.md and the object-protect law.
-- Split it only together with those.
--
-- Player bug reports (doc/contracts/bugs.md, doc/lib/bugs.md).
--
-- This is the ONLY file that may use the key family bug/ (see PROTECTED in
-- master.lua):
--   bug/meta        {next, open = {ids}, notify = {name -> {ids}}, fwd = {ids}}
--   bug/r/<id>      one report, id zero-padded to 8 digits (see rkey)
-- The record is authoritative; meta is an index that boot repairs.
--
-- The master makes one service object (clone_object("lode/daemons/bugs")) and calls
-- boot(), command(), greet() and save_failed() on it. Everything stateful is in
-- fields of self, so a reload keeps it.
--
-- Extension points (the master's lib_error apply and rooms plug in here):
--   Bugs:on_error(file, line, message, conn)  lib_error capture: ring, auto reports
--   Bugs:recent_errors(name, loc_id)          errors to attach to a player report
--   Bugs:create_report(fields)                files any report, also automatic ones
--   Bugs:queue_forward(rec)                   before a new report is saved: queue it for forwarding
--   Bugs:pump()                               call_out loop: failed saves and forwarding
--   Bugs.verbs                                the /bugs verb table
--   Bugs:purged(id)                           called when a report is purged
local Bugs = {}

local function settings() return load_object("lode/daemons/settings").bugs() end

-- send() can fail when the client is gone; that is never worth stopping for.
local function tell(id, text) pcall(send, id, text .. "\n") end

local DENY = "You may not do that."
local STARTING = "Bug reports are starting up. Try again in a moment."
local BUSY = "That did not work. Try again in a moment."
local FULL = "Bug reports are full right now. Please tell a wizard."
local NOT_TAKEN = "Reports are not being accepted right now."
local BAD_CHARS = "That text has characters I can't use."
local KIND_NAME = { bug = "Bug", typo = "Typo", idea = "Idea", error = "Error" }
local RESOLUTIONS = { fixed = true, wontfix = true, duplicate = true, invalid = true, done = true }
local RESOLUTION_LIST = "fixed, wontfix, duplicate, invalid or done"
local USAGE_FILE = {
  bug = "Usage: /bug <what went wrong>. Do not put passwords in a report.",
  typo = "Usage: /typo <the mistake and where you saw it>. Do not put passwords in a report.",
  idea = "Usage: /idea <your suggestion>. Do not put passwords in a report.",
}
local SAVE_TRIES = 5     -- tries to write a record the database refused
local INFLIGHT_KEEP = 64 -- closed records kept in memory only to retry a failed save
local NOTIFY_IDS = 20    -- closed reports remembered per offline reporter
local NOTIFY_NAMES = 500
local GREET_MAX = 5      -- report updates told at one login
local SCAN_KEYS = 100    -- keys /bugs closed reads per command

------------------------------------------------------------------------------
-- Text

local function valid_utf8(s)
  local i, n = 1, #s
  while i <= n do
    local c = s:byte(i)
    if c < 0x80 then
      i = i + 1
    else
      local len
      if c >= 0xC2 and c <= 0xDF then len = 1
      elseif c >= 0xE0 and c <= 0xEF then len = 2
      elseif c >= 0xF0 and c <= 0xF4 then len = 3
      else return false end
      for k = 1, len do
        local b = s:byte(i + k)
        if not b or b < 0x80 or b > 0xBF then return false end
      end
      local b1 = s:byte(i + 1)
      if (c == 0xE0 and b1 < 0xA0) or (c == 0xED and b1 > 0x9F)
        or (c == 0xF0 and b1 < 0x90) or (c == 0xF4 and b1 > 0x8F) then return false end
      i = i + len + 1
    end
  end
  return true
end

-- Cut s to at most n bytes without splitting a UTF-8 character.
local function cut(s, n)
  if #s <= n then return s end
  local e = n
  while e > 0 do
    local b = s:byte(e + 1)
    if b and b >= 0x80 and b < 0xC0 then e = e - 1 else break end
  end
  return s:sub(1, e)
end
Bugs.cut = cut

-- Make player text safe to store: valid UTF-8 only; no control, bidi or
-- zero-width characters; one line; single spaces. Returns the text, or nil and
-- "utf8" or "long". It does NOT make text markup-safe: use escape() on output.
-- max (optional) refuses input far over the cap before any scanning.
function Bugs.clean(s, max)
  if type(s) ~= "string" then return nil, "utf8" end
  if max and #s > max * 4 then return nil, "long" end
  if not valid_utf8(s) then return nil, "utf8" end
  s = s:gsub("[\t\n\r]", " ")
  s = s:gsub("%c", "")
  s = s:gsub("\194[\128-\159]", "")        -- C1 controls
  s = s:gsub("\226\128[\139-\143]", "")    -- zero-width, LRM, RLM
  s = s:gsub("\226\128[\168-\174]", "")    -- line and paragraph separators, bidi embeddings
  s = s:gsub("\226\129[\160\166-\169]", "") -- word joiner, bidi isolates
  s = s:gsub("\216\156", "")               -- Arabic letter mark
  s = s:gsub("\239\187\191", "")           -- BOM
  s = s:gsub(" +", " ")
  return (s:gsub("^ ", ""):gsub(" $", ""))
end

-- clean + cut for short fields (names). Returns nil if nothing is left.
local function short(s, n)
  if type(s) ~= "string" then return nil end
  local c = Bugs.clean(s, n)
  if not c or c == "" then return nil end
  return cut(c, n)
end

local function plural(n, word) return n .. " " .. word .. (n == 1 and "" or "s") end

local function ago(then_, now)
  local d = math.max(now - then_, 0)
  if d < 60 then return plural(d, "second") .. " ago" end
  if d < 3600 then return plural(math.floor(d / 60), "minute") .. " ago" end
  if d < 86400 then return plural(math.floor(d / 3600), "hour") .. " ago" end
  return plural(math.floor(d / 86400), "day") .. " ago"
end

-- "2026-12-27 14:02 UTC" (days-to-date after H. Hinnant; Lua 5.1 has no os.date here).
local function stamp(t)
  local z = math.floor(t / 86400) + 719468
  local era = math.floor(z / 146097)
  local doe = z - era * 146097
  local yoe = math.floor((doe - math.floor(doe / 1460) + math.floor(doe / 36524) - math.floor(doe / 146096)) / 365)
  local doy = doe - (365 * yoe + math.floor(yoe / 4) - math.floor(yoe / 100))
  local mp = math.floor((5 * doy + 2) / 153)
  local d = doy - math.floor((153 * mp + 2) / 5) + 1
  local m = mp < 10 and mp + 3 or mp - 9
  local y = yoe + era * 400 + (m <= 2 and 1 or 0)
  local sec = t % 86400
  return string.format("%04d-%02d-%02d %02d:%02d UTC", y, m, d, math.floor(sec / 3600), math.floor(sec % 3600 / 60))
end

local function rkey(id) return string.format("bug/r/%08d", id) end
local function nosuch(id) return "There is no report " .. id .. "." end

-- Where a report was filed. Rooms plug in by replacing this function, or by
-- giving the player a location() method; both return an id and a name (strings).
Bugs.locate = function(player)
  if type(player.location) == "function" then return player:location() end
  return "none", "an unknown place"
end

------------------------------------------------------------------------------
-- State and boot

function Bugs:create()
  self.ready, self.degraded = false, false
  self.next, self.total = 1, 0 -- next id to hand out; reports ever stored
  self.meta = { next = 1, open = {}, notify = {}, fwd = {} }
  self.live = {}          -- id -> record, for every open or claimed report
  self.waits = {}         -- record key -> request waiting for its restore (also "being updated")
  self.inflight = {}      -- key -> last table handed to save_object, to retry a failed save
  self.inflight_keys = {} -- the keys of inflight, oldest first
  self.unsaved = {}       -- key -> true while a save is to be retried
  self.tries = {}         -- key -> failed saves
  self.rate_char, self.rate_acct, self.sent_text = {}, {}, {}
  self.greeting = {}      -- character name -> true while its updates are being read
  self.ring = {}          -- recent errors, memory only (see on_error)
  self.autos = {}         -- fingerprint -> {id, saved, closed}: automatic reports
  self.auto_hits = {}     -- times of automatic reports, for auto_rate
  self.fwd_wait = {}      -- id -> next_at of a report waiting to be retried
  self.fwd_sent, self.fwd_failed, self.fwd_streak = 0, 0, 0
  self.boot_tries = 0
end

local function valid_meta(m)
  if type(m) ~= "table" or type(m.next) ~= "number" or m.next < 1 or type(m.open) ~= "table" then return nil end
  if type(m.notify) ~= "table" then m.notify = {} end
  if type(m.fwd) ~= "table" then m.fwd = {} end
  return m
end

function Bugs:boot()
  if self.ready then return end
  self.live = {}
  self.b = { meta = false, keys = false }
  local ok1 = pcall(restore_object, "bug/meta", self, "got_meta")
  local ok2 = pcall(list_objects, "bug/r/", self, "got_list")
  if not (ok1 and ok2) then self:boot_failed() end
end

-- Try again in 10 seconds (persistence not up, or a read failed).
function Bugs:boot_failed()
  self.b = nil
  self.boot_tries = self.boot_tries + 1
  if self.boot_tries == 1 or self.boot_tries % 30 == 0 then log("bugs: cannot start yet; retrying") end
  if not self.retry_set and pcall(call_out, self, "boot_retry", 10) then self.retry_set = true end
end

function Bugs:boot_retry()
  self.retry_set = false
  self:boot()
end

function Bugs:got_meta(_, data, err)
  local b = self.b
  if not b then return end
  if err then return self:boot_failed() end
  b.meta = { v = data }
  self:boot_plan()
end

function Bugs:got_list(_, keys, err)
  local b = self.b
  if not b then return end
  if err and tostring(err):find("longer prefix", 1, true) then
    log("bugs: too many reports to list; filing is off")
    b.keys = { list = {}, degraded = true }
  elseif err then
    return self:boot_failed()
  else
    b.keys = { list = keys }
  end
  self:boot_plan()
end

-- Meta and the listing are here: decide which records to read.
function Bugs:boot_plan()
  local b = self.b
  if not (b.meta and b.keys) or b.need then return end
  local meta = valid_meta(b.meta.v)
  local ids, high = {}, 0
  for _, k in ipairs(b.keys.list) do
    local n = tonumber(tostring(k):match("^bug/r/(%d+)$"))
    if n then ids[#ids + 1] = n; high = math.max(high, n) end
  end
  local need, seen = {}, {}
  local function want(id)
    if type(id) == "number" and id >= 1 and not seen[id] then seen[id] = true; need[#need + 1] = id end
  end
  if meta then
    for _, id in ipairs(meta.open) do want(id) end
    for _, id in ipairs(ids) do if id >= meta.next then want(id) end end -- filed, but meta was not saved
  else
    for _, id in ipairs(ids) do want(id) end -- meta is lost: read everything to rebuild it
  end
  b.meta_ok = meta ~= nil
  self.meta = meta or { next = 1, open = {}, notify = {}, fwd = {} }
  self.next = math.max(self.meta.next, high + 1) -- ids are never reused
  self.meta.next = self.next
  self.total = #ids
  self.degraded = b.keys.degraded or false
  b.need, b.i = need, 0
  self:boot_load()
end

function Bugs:boot_load()
  local b = self.b
  b.i = b.i + 1
  local id = b.need[b.i]
  if not id then return self:boot_done() end
  if not pcall(restore_object, rkey(id), self, "got_boot") then self:boot_failed() end
end

function Bugs:got_boot(key, data, err)
  local b = self.b
  if not (b and b.need and b.need[b.i] and key == rkey(b.need[b.i])) then return end
  if err then return self:boot_failed() end
  local id = b.need[b.i]
  if type(data) == "table" and data.id == id and not data.purged and data.status ~= "closed" then
    self.live[id] = data
  end
  self:boot_load()
end

local function sorted_ids(live)
  local ids = {}
  for id in pairs(live) do ids[#ids + 1] = id end
  table.sort(ids)
  return ids
end

function Bugs:boot_done()
  local ids = sorted_ids(self.live)
  local same = #ids == #self.meta.open
  for i, id in ipairs(ids) do if self.meta.open[i] ~= id then same = false end end
  self.meta.open = ids -- the records win
  -- Repair meta if it disagrees with the records. A new, empty database writes nothing yet.
  local stale = self.b.meta_ok and self.meta.next ~= self.b.meta.v.next or not self.b.meta_ok and self.total > 0
  if not same or stale then self:save_meta() end
  self.b = nil
  self.ready = true
  self.boot_tries = 0
  self:on_ready()
end

------------------------------------------------------------------------------
-- Saving. save_object returns at once; the write may still fail later (save_failed).

local function remember(self, key, data)
  if not self.inflight[key] then
    self.inflight_keys[#self.inflight_keys + 1] = key
    while #self.inflight_keys > INFLIGHT_KEEP do
      local old = table.remove(self.inflight_keys, 1)
      if not self.unsaved[old] then self.inflight[old] = nil end
    end
  end
  self.inflight[key] = data
end

function Bugs:schedule_pump(delay)
  if not self.pump_set and pcall(call_out, self, "pump", delay or 10) then self.pump_set = true end
end

function Bugs:mark_unsaved(key)
  self.tries[key] = (self.tries[key] or 0) + 1
  if self.tries[key] > SAVE_TRIES then
    self.unsaved[key] = nil
    log("bugs: gave up saving " .. key)
    return
  end
  self.unsaved[key] = true
  self:schedule_pump()
end

local function put(self, key, data, retry)
  if not retry then self.tries[key] = nil end
  remember(self, key, data)
  if not pcall(save_object, key, data) then self:mark_unsaved(key) end
end

function Bugs:save_meta() put(self, "bug/meta", self.meta) end

-- Change a record: bump rev, then save. Memory first, so no command loses another's change.
function Bugs:commit(rec)
  rec.rev = (rec.rev or 0) + 1
  rec.updated = time()
  put(self, rkey(rec.id), rec)
end

-- The master calls this for the save_failed apply.
function Bugs:save_failed(key, reason)
  if object_maker(self) ~= "lode/master.lua" then error("not the bug service", 2) end
  if type(key) ~= "string" or key:sub(1, 4) ~= "bug/" then return end
  log("bugs: save failed for " .. key .. " (" .. tostring(reason) .. ")")
  if self.inflight[key] then self:mark_unsaved(key) end
end

-- Retries failed saves. Forwarding will add its own work here.
function Bugs:pump()
  self.pump_set = false
  local keys = {}
  for key in pairs(self.unsaved) do keys[#keys + 1] = key end
  for _, key in ipairs(keys) do
    self.unsaved[key] = nil
    local data = self.inflight[key]
    if data then put(self, key, data, true) end
  end
  self:fwd_step()
  local f = settings().forward
  if f.kind ~= "none" and #self.meta.fwd > 0 and not self.fwd_off and not self.fwd_busy then self:schedule_pump(f.gap) end
end

local function audit(self, kind, actor, id)
  local ok, err = pcall(self.accounts.audit, self.accounts, "bug." .. kind, actor.name, { report = id })
  if not ok then log("bugs: audit failed: " .. tostring(err)) end
end

------------------------------------------------------------------------------
-- Who may do what

function Bugs:may(id, permission)
  local s = self.accounts.sessions[id]
  if not s or not self.accounts:ready() then return false end -- fail closed
  return self.accounts:can(self.accounts:cfg(), s.role, permission)
end

local function actor_of(self, id)
  local s = self.accounts.sessions[id]
  if s then return { conn = id, name = s.name, role = s.role, account = s.account } end
end

-- Is this actor still playing the same character, with the permission? Refreshes the live role.
function Bugs:still(actor, permission)
  local s = self.accounts.sessions[actor.conn]
  if not s or s.name ~= actor.name or not self:may(actor.conn, permission) then return false end
  actor.role = s.role
  return true
end

local function rank_of(self, role) return self.accounts:cfg().rank[role] or 0 end

-- Rank of whoever holds a claim: live if they are playing, else the rank they had when they claimed.
local function claimer_rank(self, rec)
  local conn = self.accounts.online[rec.claimed_by]
  local s = conn and self.accounts.sessions[conn]
  if s then return rank_of(self, s.role) end
  return rec.claimed_rank or 0
end

------------------------------------------------------------------------------
-- Filing

local function window_hits(list, now, window)
  local keep = {}
  for _, t in ipairs(list or {}) do
    if now - t < window then keep[#keep + 1] = t end
  end
  return keep
end

-- Seconds to wait if adding one more to list would break limit, else nil.
local function wait_for(list, limit, now, window)
  if #list >= limit then return list[#list - limit + 1] + window - now end
end

function Bugs:locate_for(conn)
  local p = self.master and self.master.players[conn]
  local ok, lid, lname
  if p then ok, lid, lname = pcall(self.locate, p) end
  lid, lname = ok and short(lid, 64), ok and short(lname, 64)
  if not lid or not lname then return "none", "an unknown place" end
  return lid, lname
end

-- Allocate an id and save a new report. fields: kind, reporter, location, text,
-- errors, auto. Returns the record, or nil and the refusal text.
function Bugs:create_report(fields)
  local cfg = settings()
  if not self.ready then return nil, STARTING end
  if self.degraded then return nil, NOT_TAKEN end
  if #self.meta.open >= cfg.max_open or self.total >= cfg.max_reports then return nil, FULL end
  local now = time()
  local id = self.next -- no yield between reading and bumping: ids are unique
  self.next = id + 1
  self.total = self.total + 1
  local rec = {
    id = id, rev = 1, kind = fields.kind, status = "open", created = now, updated = now,
    reporter = fields.reporter, location = fields.location, text = fields.text,
    errors = fields.errors or {}, comments = {}, notified = fields.auto and true or false,
    auto = fields.auto or nil, count = fields.auto and 1 or nil,
  }
  self.live[id] = rec
  self.meta.open[#self.meta.open + 1] = id
  self.meta.next = self.next
  pcall(metric_count, "bug_reports", 1, (tostring(rec.kind):gsub("[^%w_]", "_"):sub(1, 32)))
  self:queue_forward(rec)
  put(self, rkey(id), rec)
  self:save_meta()
  if rec.forward then self:schedule_pump(1) end
  return rec
end

-- "/bug text", "/typo text", "/idea text" typed on connection conn.
function Bugs:file(conn, kind, text)
  local s = self.accounts.sessions[conn]
  if not s then return end
  if not self.ready then return tell(conn, STARTING) end
  if self.degraded then return tell(conn, NOT_TAKEN) end
  local cfg = settings()
  local clean, why = Bugs.clean(text, cfg.text_max)
  if why == "utf8" then return tell(conn, BAD_CHARS) end
  if why == "long" or #clean > cfg.text_max then
    return tell(conn, "That is too long. Keep it under " .. cfg.text_max .. " characters.")
  end
  if clean == "" then return tell(conn, USAGE_FILE[kind]) end

  local now = time()
  local exempt = self:may(conn, "bug.manage")
  local mine, theirs = window_hits(self.rate_char[s.name], now, cfg.rate_window), window_hits(self.rate_acct[s.account], now, cfg.rate_window)
  self.rate_char[s.name], self.rate_acct[s.account] = mine, theirs
  local seen = self.sent_text[s.name .. "\0" .. clean]
  if seen and now - seen < cfg.rate_window then return tell(conn, "You already sent that.") end
  if not exempt then
    local wait = math.max(wait_for(mine, cfg.rate_limit, now, cfg.rate_window) or 0,
      wait_for(theirs, cfg.rate_account, now, cfg.rate_window) or 0)
    if wait > 0 then
      return tell(conn, "You are sending reports too fast. Try again in " .. plural(math.ceil(wait / 60), "minute") .. ".")
    end
  end

  if not exempt then
    local n = 0
    for _, r in pairs(self.live) do
      if r.reporter and r.reporter.account == s.account and not r.auto then n = n + 1 end
    end
    if n >= cfg.max_open_each then
      return tell(conn, "You already have " .. plural(n, "open report") .. ". Wait until a wizard closes one.")
    end
  end

  local lid, lname = self:locate_for(conn)
  local rec, refusal = self:create_report({
    kind = kind, reporter = { account = s.account, name = s.name },
    location = { id = lid, name = lname }, text = clean, errors = self:recent_errors(s.name, lid),
  })
  if not rec then return tell(conn, refusal) end
  mine[#mine + 1], theirs[#theirs + 1] = now, now
  self.sent_text[s.name .. "\0" .. clean] = now
  if self.sweep_at == nil or now - self.sweep_at > cfg.rate_window then self:sweep(now, cfg) end
  tell(conn, "Report " .. rec.id .. " filed. Thank you.")
  local line = "A wizard will see it. You will be told when it is closed."
  local f = cfg.forward
  if f.kind ~= "none" then
    for _, k in ipairs(f.kinds) do
      if k == kind then line = line .. " It may also be sent to an outside tracker."; break end
    end
  end
  tell(conn, line)
end

-- Forget old rate counters so memory stays bounded.
function Bugs:sweep(now, cfg)
  self.sweep_at = now
  for _, tbl in ipairs({ self.rate_char, self.rate_acct }) do
    for k, list in pairs(tbl) do
      if #window_hits(list, now, cfg.rate_window) == 0 then tbl[k] = nil end
    end
  end
  for k, t in pairs(self.sent_text) do
    if now - t >= cfg.rate_window then self.sent_text[k] = nil end
  end
end

------------------------------------------------------------------------------
-- Output

local function who(name) return escape(name or "unknown") end

local function status_text(rec)
  if rec.status == "claimed" then return "Claimed by " .. who(rec.claimed_by) end
  if rec.status == "closed" then return "Closed, " .. escape(rec.resolution or "no resolution") end
  return "Open"
end

local function summary(tellf, rec, now)
  tellf("Report " .. rec.id .. ". " .. (KIND_NAME[rec.kind] or "Report") .. ". " .. status_text(rec)
    .. ". Filed by " .. who(rec.reporter and rec.reporter.name) .. ". " .. ago(rec.created or now, now) .. ".")
  tellf("Text: " .. escape(cut(rec.text or "", 60)) .. ".")
end

function Bugs:list(actor, args, only)
  local page = 1
  if args ~= "" then
    page = tonumber(args:match("^(%d+)$") or "")
    if not page or page < 1 then return tell(actor.conn, "Usage: /bugs " .. only .. " [page]") end
  end
  local cfg, now, items = settings(), time(), {}
  for _, id in ipairs(self.meta.open) do
    local rec = self.live[id]
    if rec and (only == "open" or rec.status == "claimed") then items[#items + 1] = rec end
  end
  if #items == 0 then return tell(actor.conn, "There are no " .. only .. " reports.") end
  local first = (page - 1) * cfg.page_size + 1
  if first > #items then return tell(actor.conn, "There is no page " .. page .. ".") end
  local last = math.min(first + cfg.page_size - 1, #items)
  tell(actor.conn, "Showing " .. only .. " reports " .. first .. " to " .. last .. " of " .. #items .. ".")
  for i = first, last do summary(function(t) tell(actor.conn, t) end, items[i], now) end
  if last < #items then tell(actor.conn, "More: /bugs " .. only .. " " .. (page + 1) .. ".") end
end

------------------------------------------------------------------------------
-- Reports by number. A live (open or claimed) record is used at once; any other
-- one is restored first, and nothing else may touch it while that is under way.

function Bugs:with_report(actor, handler, perm, id, args)
  local rec = self.live[id]
  if rec then return self[handler](self, actor, rec, args) end
  local key = rkey(id)
  if self.waits[key] then return tell(actor.conn, "Report " .. id .. " is being updated. Try again.") end
  if not pcall(restore_object, key, self, "got_closed") then return tell(actor.conn, BUSY) end
  self.waits[key] = { actor = actor, handler = handler, perm = perm, id = id, args = args }
end

function Bugs:got_closed(key, data, err)
  local w = self.waits[key]
  self.waits[key] = nil
  if not w then return end
  if w.step then return self[w.step](self, w, data, err) end
  if not self:still(w.actor, w.perm) then return end
  local conn, id = w.actor.conn, w.id
  if err then return tell(conn, BUSY) end
  if type(data) ~= "table" or data.purged or data.id ~= id then return tell(conn, nosuch(id)) end
  if self.live[id] then return tell(conn, "Report " .. id .. " changed. Try again.") end
  if data.status ~= "closed" then -- the index missed it; the record wins
    self.live[id] = data
    self.meta.open[#self.meta.open + 1] = id
    table.sort(self.meta.open)
    self:save_meta()
  end
  self[w.handler](self, w.actor, data, w.args)
end

function Bugs:do_show(actor, rec)
  local t = function(text) tell(actor.conn, text) end
  t("Report " .. rec.id .. ".")
  t("Kind: " .. (KIND_NAME[rec.kind] or "Report") .. ".")
  t("Status: " .. status_text(rec) .. ".")
  t("Filed by: " .. who(rec.reporter and rec.reporter.name) .. ".")
  t("Filed: " .. stamp(rec.created or 0) .. ".")
  t("Where: " .. escape(rec.location and rec.location.name or "an unknown place") .. ".")
  t("Text: " .. escape(rec.text or "") .. ".")
  if rec.status == "closed" then
    if rec.resolution_text then t("Resolution note: " .. escape(rec.resolution_text) .. ".") end
    t("Closed by: " .. who(rec.closed_by) .. ". " .. stamp(rec.closed_at or 0) .. ".")
  end
  if rec.forward then
    t("Forwarding: " .. escape(rec.forward.state) .. ", " .. plural(rec.forward.tries or 0, "attempt") .. "."
      .. (rec.forward.problem and (" Last problem: " .. escape(rec.forward.problem) .. ".") or ""))
  end
  local errors = rec.errors or {}
  t("Errors in that place: " .. #errors .. ".")
  for i, e in ipairs(errors) do
    if e.fp == "withheld" then
      t("Error " .. i .. ": details withheld.")
    else
      t("Error " .. i .. ": " .. escape(tostring(e.file)) .. " line " .. escape(tostring(e.line)) .. ", seen "
        .. plural(tonumber(e.count) or 1, "time") .. ": " .. escape(tostring(e.message or "")) .. ".")
    end
  end
  local comments = rec.comments or {}
  t("Comments: " .. #comments .. ".")
  for i, c in ipairs(comments) do
    t("Comment " .. i .. " by " .. who(c.by) .. ", " .. stamp(c.at or 0) .. ": " .. escape(c.text or "") .. ".")
  end
end

function Bugs:do_claim(actor, rec)
  local id, conn = rec.id, actor.conn
  if rec.status == "closed" then return tell(conn, "Report " .. id .. " is already closed.") end
  if rec.status == "claimed" then
    if rec.claimed_by == actor.name then
      return tell(conn, "Report " .. id .. " is already claimed by " .. who(rec.claimed_by) .. ".")
    end
    -- Taking over needs at least the claimer's rank.
    if rank_of(self, actor.role) < claimer_rank(self, rec) then return tell(conn, DENY) end
  end
  rec.status, rec.claimed_by, rec.claimed_rank = "claimed", actor.name, rank_of(self, actor.role)
  self:commit(rec)
  audit(self, "claim", actor, id)
  tell(conn, "Report " .. id .. " claimed.")
end

function Bugs:do_release(actor, rec)
  local id, conn = rec.id, actor.conn
  if rec.status == "closed" then return tell(conn, "Report " .. id .. " is already closed.") end
  if rec.status ~= "claimed" then return tell(conn, "Report " .. id .. " is not claimed.") end
  if rec.claimed_by ~= actor.name and rank_of(self, actor.role) < claimer_rank(self, rec) then
    return tell(conn, DENY)
  end
  rec.status, rec.claimed_by, rec.claimed_rank = "open", nil, nil
  self:commit(rec)
  audit(self, "release", actor, id)
  tell(conn, "Report " .. id .. " released.")
end

function Bugs:do_comment(actor, rec, args)
  local cfg, id, conn = settings(), rec.id, actor.conn
  local text, why = Bugs.clean(args, cfg.comment_max)
  if why == "utf8" then return tell(conn, BAD_CHARS) end
  if why == "long" or #text > cfg.comment_max then
    return tell(conn, "That is too long. Keep it under " .. cfg.comment_max .. " characters.")
  end
  if text == "" then return tell(conn, "Usage: /bugs comment <n> <text>") end
  rec.comments = rec.comments or {}
  if #rec.comments >= cfg.comments_max then return tell(conn, "Report " .. id .. " has too many comments.") end
  rec.comments[#rec.comments + 1] = { by = actor.name, at = time(), text = text }
  self:commit(rec)
  audit(self, "comment", actor, id)
  tell(conn, "Comment added to report " .. id .. ".")
end

local function remove_id(list, id)
  for i = #list, 1, -1 do
    if list[i] == id then table.remove(list, i) end
  end
end

-- Tell the reporter now if they are playing, else keep a note for their next login.
function Bugs:notify_close(rec)
  local name = rec.reporter and rec.reporter.name
  if rec.auto or not name or name == "system" then rec.notified = true; return end
  local conn = self.accounts.online[name]
  if conn then
    tell(conn, self:closed_text(rec))
    rec.notified = true
    return
  end
  local list = self.meta.notify[name]
  if not list then
    local names = 0
    for _ in pairs(self.meta.notify) do names = names + 1 end
    if names >= NOTIFY_NAMES then return end -- the report stays notified = false
    list = {}
    self.meta.notify[name] = list
  end
  list[#list + 1] = rec.id
  if #list > NOTIFY_IDS then table.remove(list, 1) end
end

-- Two lines; it names no wizard.
function Bugs:closed_text(rec)
  local text = "Your report " .. rec.id .. " was closed. Resolution: " .. escape(rec.resolution or "done") .. "."
  if rec.resolution_text then text = text .. "\nNote: " .. escape(rec.resolution_text) end
  return text
end

function Bugs:do_close(actor, rec, args)
  local cfg, id, conn = settings(), rec.id, actor.conn
  local res, note = args:match("^(%S+)%s*(.*)$")
  if not res then return tell(conn, "Usage: /bugs close <n> <resolution> [text]. The resolution is " .. RESOLUTION_LIST .. ".") end
  if rec.status == "closed" then return tell(conn, "Report " .. id .. " is already closed.") end
  if not RESOLUTIONS[res] then return tell(conn, "The resolution must be " .. RESOLUTION_LIST .. ".") end
  local text, why = Bugs.clean(note, cfg.resolution_text_max)
  if why == "utf8" then return tell(conn, BAD_CHARS) end
  if why == "long" or #text > cfg.resolution_text_max then
    return tell(conn, "That is too long. Keep it under " .. cfg.resolution_text_max .. " characters.")
  end
  rec.status, rec.resolution, rec.resolution_text = "closed", res, text ~= "" and text or nil
  rec.closed_by, rec.closed_at, rec.claimed_by, rec.claimed_rank = actor.name, time(), nil, nil
  self.live[id] = nil
  remove_id(self.meta.open, id)
  local st = rec.auto and rec.errors and rec.errors[1] and self.autos[rec.errors[1].fp]
  if st then st.closed = time() end
  self:notify_close(rec)
  self:commit(rec)
  self:save_meta()
  audit(self, "close", actor, id)
  tell(conn, "Report " .. id .. " closed.")
end

function Bugs:do_reopen(actor, rec)
  local cfg, id, conn = settings(), rec.id, actor.conn
  if rec.status ~= "closed" then return tell(conn, "Report " .. id .. " is not closed.") end
  if #self.meta.open >= cfg.max_open then return tell(conn, FULL) end
  rec.status, rec.resolution, rec.resolution_text, rec.closed_by, rec.closed_at = "open", nil, nil, nil, nil
  rec.notified = false
  local queued = rec.reporter and self.meta.notify[rec.reporter.name]
  if queued then
    remove_id(queued, id) -- a reopened report tells nobody
    if #queued == 0 then self.meta.notify[rec.reporter.name] = nil end -- empty lists would eat NOTIFY_NAMES
  end
  rec.comments = rec.comments or {}
  if #rec.comments < cfg.comments_max then
    rec.comments[#rec.comments + 1] = { by = "system", at = time(), text = "Reopened by " .. actor.name .. "." }
  end
  self.live[id] = rec
  self.meta.open[#self.meta.open + 1] = id
  table.sort(self.meta.open)
  self:save_meta() -- index first: if the record write is lost, boot_done drops the id again
  self:commit(rec)
  audit(self, "reopen", actor, id)
  tell(conn, "Report " .. id .. " reopened.")
end

-- Replace a report by a tombstone. The key stays: there is no delete efun.
function Bugs:do_purge(actor, rec)
  local id = rec.id
  local tomb = {
    id = id, rev = (rec.rev or 0) + 1, kind = rec.kind, status = "closed", purged = true,
    created = rec.created, closed_at = time(),
  }
  self.live[id] = nil
  remove_id(self.meta.open, id)
  remove_id(self.meta.fwd, id)
  for name, list in pairs(self.meta.notify) do
    remove_id(list, id)
    if #list == 0 then self.meta.notify[name] = nil end
  end
  put(self, rkey(id), tomb)
  self:save_meta()
  self:purged(id)
  audit(self, "purge", actor, id)
  tell(actor.conn, "Report " .. id .. " purged.")
end

------------------------------------------------------------------------------
-- /bugs closed: read stored reports, newest first, at most SCAN_KEYS keys per command.

function Bugs:closed(actor, args)
  local before
  if args ~= "" then
    before = tonumber(args:match("^before%s+(%d+)$") or "")
    if not before then return tell(actor.conn, "Usage: /bugs closed [before <n>]") end
  end
  if self.scan then return tell(actor.conn, "Another listing is running. Try again in a moment.") end
  self.scan = { actor = actor, before = before }
  if not pcall(list_objects, "bug/r/", self, "got_scan") then
    self.scan = nil
    tell(actor.conn, BUSY)
  end
end

function Bugs:got_scan(_, keys, err)
  local sc = self.scan
  if not sc then return end
  if not self:still(sc.actor, "bug.manage") then self.scan = nil; return end
  if err then self.scan = nil; return tell(sc.actor.conn, BUSY) end
  local picked = {}
  for i = #keys, 1, -1 do
    local n = tonumber(tostring(keys[i]):match("^bug/r/(%d+)$"))
    if n and (not sc.before or n < sc.before) then
      picked[#picked + 1] = n
      if #picked >= SCAN_KEYS then break end
    end
  end
  sc.ids, sc.i, sc.found, sc.more = picked, 0, {}, #picked >= SCAN_KEYS
  self:scan_next()
end

function Bugs:scan_next()
  local sc, cfg = self.scan, settings()
  while true do
    sc.i = sc.i + 1
    local id = sc.ids[sc.i]
    if not id or #sc.found >= cfg.page_size then break end
    local key = rkey(id)
    if not self.live[id] and not self.waits[key] then
      if pcall(restore_object, key, self, "got_closed") then
        self.waits[key] = { step = "scan_step", id = id }
        return
      end
      self.scan = nil
      return tell(sc.actor.conn, BUSY)
    end
  end
  self.scan = nil
  local conn, now = sc.actor.conn, time()
  if not self:still(sc.actor, "bug.manage") then return end
  if #sc.found == 0 and not sc.more and sc.i > #sc.ids then
    return tell(conn, "There are no closed reports" .. (sc.before and " before report " .. sc.before or "") .. ".")
  end
  tell(conn, "Showing " .. #sc.found .. " closed reports, newest first.")
  for _, rec in ipairs(sc.found) do summary(function(t) tell(conn, t) end, rec, now) end
  local examined = sc.ids[math.min(sc.i - 1, #sc.ids)]
  if examined and (sc.i <= #sc.ids or sc.more) then tell(conn, "More: /bugs closed before " .. examined .. ".") end
end

function Bugs:scan_step(w, data, err)
  local sc = self.scan
  if not sc then return end
  if not err and type(data) == "table" and data.id == w.id and data.status == "closed" and not data.purged
    and not self.live[w.id] then
    sc.found[#sc.found + 1] = data
  end
  self:scan_next()
end

------------------------------------------------------------------------------
-- Errors: the lib_error apply feeds a memory-only ring; a repeat adds to a count.

local ERR_WINDOW = 900   -- seconds an error stays attachable to a player report
local ERR_FILE_MAX = 128
local AUTO_SAVE_GAP = 60 -- seconds between saves of an automatic report's count
local WITHHELD_TEXT = "error while handling a hidden line (message withheld)"

local function ci(word) -- case-insensitive Lua pattern for a word
  return (word:gsub("%a", function(c) return "[" .. c:upper() .. c:lower() .. "]" end))
end

-- Best effort: hide what could be a secret or an address. The docs say so.
local function scrub(s)
  s = s:gsub("https?://%S+", "[removed]")
  s = s:gsub("[%w%._%%%+%-]+@[%w%-]+%.[%w%.%-]+", "[removed]")
  s = s:gsub("%d+%.%d+%.%d+%.%d+", "[removed]")
  s = s:gsub("%x*:%x*:[%x:]*%x", "[removed]") -- IPv6
  for _, w in ipairs({ "secret", "password", "passwd", "token", "key" }) do
    s = s:gsub(ci(w) .. "%s*[=:]%s*%S+", w .. "=[removed]")
  end
  local run = ("[%w%+/=_%-]"):rep(24) .. "[%w%+/=_%-]*"
  return (s:gsub(run, "[removed]"))
end
Bugs.scrub = scrub

local function normalise(s)
  s = s:gsub('"[^"]*"', '"?"'):gsub("'[^']*'", "'?'")
  s = s:gsub("0x%x+", "0x#"):gsub("%d+", "#")
  return s
end

-- Called by the master's lib_error. Never raises for odd input.
function Bugs:on_error(file, line, message, conn)
  if object_maker(self) ~= "lode/master.lua" then error("not the bug service", 2) end
  local cfg, now = settings(), time()
  local fp, entry
  if file == "" and message == WITHHELD_TEXT then
    fp = "withheld" -- the driver may be hiding a secret line: keep no text
  else
    file = scrub(short(tostring(file), ERR_FILE_MAX) or "")
    message = tostring(message):sub(1, 1024)
    while #message > 0 and not valid_utf8(message) do message = message:sub(1, -2) end -- the driver cut mid-character
    message = cut(scrub(short(message, 1024) or ""), cfg.error_msg_max)
    line = math.floor(tonumber(line) or 0)
    fp = cut(digest(file .. ":" .. line .. ":" .. normalise(message)), 16)
  end
  for _, e in ipairs(self.ring) do
    if e.fp == fp then entry = e end
  end
  if not entry then
    if #self.ring >= cfg.error_ring then
      local old = 1
      for i, e in ipairs(self.ring) do
        if e.last < self.ring[old].last then old = i end
      end
      table.remove(self.ring, old)
    end
    entry = { fp = fp, count = 0, first = now }
    if fp ~= "withheld" then entry.file, entry.line, entry.message = file, line, message end
    self.ring[#self.ring + 1] = entry
  end
  entry.count, entry.last = entry.count + 1, now
  local s = conn ~= 0 and self.accounts.sessions[conn]
  if s then
    local lid, lname = self:locate_for(conn)
    entry.loc, entry.char = { id = lid, name = lname }, s.name
  end
  if fp ~= "withheld" and cfg.auto_report then self:auto_report(entry, cfg, now) end
end

local function copy_error(e)
  return { fp = e.fp, file = e.file, line = e.line, message = e.message, count = e.count, last = e.last }
end

-- Errors seen lately in the reporter's place (by id), or by this character when the place is unknown.
function Bugs:recent_errors(name, loc_id)
  local cfg, now, found = settings(), time(), {}
  for _, e in ipairs(self.ring) do
    local here = loc_id ~= "none" and e.loc and e.loc.id == loc_id or loc_id == "none" and e.char == name
    if here and now - e.last <= ERR_WINDOW then found[#found + 1] = e end
  end
  table.sort(found, function(a, b) return a.last > b.last end)
  local out = {}
  for i = 1, math.min(#found, cfg.errors_per_report) do out[i] = copy_error(found[i]) end
  return out
end

-- One automatic report per fingerprint, bounded by auto_rate and auto_max_open.
function Bugs:auto_report(entry, cfg, now)
  if entry.count < cfg.auto_min_count then return end
  local st = self.autos[entry.fp]
  local rec = st and self.live[st.id]
  if rec then
    rec.count, rec.errors[1] = (rec.count or 1) + 1, copy_error(entry)
    if now - st.saved >= AUTO_SAVE_GAP then st.saved = now; self:commit(rec) end
    return
  end
  if st and now - (st.closed or st.saved) < cfg.auto_reopen_after then return end
  local open = 0
  for _, r in pairs(self.live) do
    if r.auto then open = open + 1 end
  end
  self.auto_hits = window_hits(self.auto_hits, now, cfg.auto_window)
  if open >= cfg.auto_max_open or #self.auto_hits >= cfg.auto_rate then return end
  local loc = entry.loc or { id = "none", name = "an unknown place" }
  local made = self:create_report({
    kind = "error", auto = true, reporter = { name = "system" }, location = loc,
    text = "Error in " .. entry.file .. " line " .. entry.line .. ".", errors = { copy_error(entry) },
  })
  if not made then return end
  self.auto_hits[#self.auto_hits + 1] = now
  self.autos[entry.fp] = { id = made.id, saved = now }
end

------------------------------------------------------------------------------
-- Forwarding (doc/contracts/bugs.md): one request in flight, at least once.

local FWD_USAGE = "Usage: /bugs forward, or /bugs forward retry <n>|all"
local FWD_CAP = 200
local FWD_STREAK = 20    -- failures in a row before the pump rests
local FWD_REST = 3600
local FWD_NOT_CONFIGURED = "outbound http is not configured"

-- Mark a new report for forwarding. Runs before its first save.
function Bugs:queue_forward(rec)
  local f = settings().forward
  if f.kind == "none" then return end
  local match = false
  for _, k in ipairs(f.kinds) do
    if k == rec.kind then match = true end
  end
  if not match then return end
  local fwd = self.meta.fwd
  if #fwd >= FWD_CAP then
    rec.forward = { state = "skipped", tries = 0, problem = "the queue is full" }
    return
  end
  rec.forward = { state = "pending", tries = 0, next_at = rec.created }
  fwd[#fwd + 1] = rec.id
end

function Bugs:on_ready()
  for _, r in pairs(self.live) do -- an automatic report that is still open stays one report
    if r.auto and r.errors and r.errors[1] and r.errors[1].fp then self.autos[r.errors[1].fp] = { id = r.id, saved = time() } end
  end
  if #self.meta.fwd > 0 then self:schedule_pump(5) end
end

function Bugs:purged(id) self.fwd_wait[id] = nil end

-- Neutralise a player string for Discord: markdown, mentions and tags are defanged,
-- then it is cut to max bytes at a character boundary (an escape is never split).
local MD = {}
for c in ("\\*_~`|#[]()"):gmatch(".") do MD[c] = "\\" .. c end
local function discord(raw, max)
  local out, used = {}, 0
  for ch in raw:gmatch("[%z\1-\127\194-\244][\128-\191]*") do
    local e = MD[ch] or (ch == "@" and "@\226\128\139") or (ch == "<" and "\226\128\185") or (ch == ">" and "\226\128\186") or ch
    if used + #e > max then break end
    out[#out + 1], used = e, used + #e
  end
  return table.concat(out)
end

local function who_sent(f, rec)
  return f.names and rec.reporter and rec.reporter.name or "a player"
end

-- The request for a report. Never holds a URL, a token, an account or an address.
function Bugs:fwd_request(rec, f)
  local json = load_object("lode/util/json")
  local body
  if f.kind == "discord" then
    local lines = { "[" .. rec.kind .. " #" .. rec.id .. " in " .. ((rec.location or {}).name or "an unknown place") .. "] " .. (rec.text or "") }
    if f.names and not rec.auto then lines[#lines + 1] = "From: " .. who_sent(f, rec) end
    local n = 0
    for _, e in ipairs(rec.errors or {}) do
      if e.fp ~= "withheld" and n < 2 then
        n = n + 1
        lines[#lines + 1] = "Error: " .. tostring(e.file) .. " line " .. tostring(e.line) .. ", seen " .. plural(tonumber(e.count) or 1, "time")
      end
    end
    body = json.encode({ content = discord(table.concat(lines, "\n"), math.min(f.max, 2000)), allowed_mentions = { parse = {} } })
  else
    local errors = {}
    for _, e in ipairs(rec.errors or {}) do
      if e.fp ~= "withheld" then errors[#errors + 1] = { file = e.file, line = e.line, count = e.count, message = e.message } end
    end
    body = json.encode({
      id = rec.id, kind = rec.kind, status = rec.status, location = (rec.location or {}).name or "an unknown place",
      text = rec.text, reporter = who_sent(f, rec), auto = rec.auto or false, created = rec.created, errors = errors,
    })
  end
  local headers = { ["Content-Type"] = "application/json" }
  if f.kind == "json" and f.auth_secret then headers.Authorization = { secret = f.auth_secret, prefix = "Bearer " } end
  return { url = { secret = f.url_secret }, method = "POST", headers = headers, body = body }
end

-- Run step(ctx, rec) with the stored report: the live one, or a fresh read of a
-- closed one (nothing else touches it meanwhile). rec is nil if it is gone.
function Bugs:with_record(id, step, ctx)
  local rec = self.live[id]
  if rec then return self[step](self, ctx, rec) end
  local key = rkey(id)
  if self.waits[key] then return self[step](self, ctx, nil, "busy") end
  if not pcall(restore_object, key, self, "got_closed") then return self[step](self, ctx, nil, "busy") end
  self.waits[key] = { step = "record_step", id = id, next = step, ctx = ctx }
end

function Bugs:record_step(w, data, err)
  local rec = self.live[w.id]
  if not rec and not err and type(data) == "table" and data.id == w.id and not data.purged then rec = data end
  self[w.next](self, w.ctx, rec, err and "busy" or nil)
end

function Bugs:fwd_stop(id) -- no longer queued
  remove_id(self.meta.fwd, id)
  self.fwd_wait[id] = nil
  self:save_meta()
  self:schedule_pump(settings().forward.gap)
end

-- Send the oldest report that is due. Called by the pump.
function Bugs:fwd_step()
  local f, now = settings().forward, time()
  if f.kind == "none" or self.fwd_off or self.fwd_busy or not self.ready then return end
  if self.fwd_rest and now < self.fwd_rest then return end
  for _, id in ipairs(self.meta.fwd) do
    if (self.fwd_wait[id] or 0) <= now then
      self.fwd_busy = true
      return self:with_record(id, "fwd_send", { id = id })
    end
  end
end

function Bugs:fwd_send(ctx, rec, err)
  local id = ctx.id
  if err == "busy" then
    self.fwd_busy = false
    return self:schedule_pump(settings().forward.gap) -- try again later
  end
  if not rec or rec.purged or not rec.forward or rec.forward.state ~= "pending" then
    self.fwd_busy = false
    return self:fwd_stop(id)
  end
  local ok, e = pcall(function()
    return http_request(self:fwd_request(rec, settings().forward), self, "posted")
  end)
  if ok then self.fwd_sending = id; return end
  self.fwd_busy = false
  if tostring(e):find(FWD_NOT_CONFIGURED, 1, true) then
    self.fwd_off = true
    log("bugs: forwarding is off for this run: " .. FWD_NOT_CONFIGURED)
    return
  end
  self:fwd_outcome(rec, "retry", nil, "could not send")
end

-- The http_request reply. The body is never kept or shown.
function Bugs:posted(res)
  local id = self.fwd_sending
  self.fwd_sending, self.fwd_busy = nil, false
  if not id or type(res) ~= "table" then return end
  local status, outcome, problem = tonumber(res.status) or 0, "fatal", nil
  local retry
  if res.err then
    problem = tostring(res.err):sub(1, 80)
    if not (problem:find("^denied") or problem:find("^bad request")) then outcome = "retry" end
  elseif status >= 200 and status < 300 then
    outcome = "sent"
  else
    problem = "http " .. status
    if status == 429 or status >= 500 then
      outcome = "retry"
      retry = tonumber(type(res.headers) == "table" and res.headers["retry-after"] or "")
    end
  end
  self:with_record(id, "fwd_done", { id = id, outcome = outcome, problem = problem, retry = retry })
end

function Bugs:fwd_done(ctx, rec, err)
  if err then return self:schedule_pump(settings().forward.gap) end -- sent, but unread: it is sent again
  if not rec or rec.purged or not rec.forward or rec.forward.state ~= "pending" then return self:fwd_stop(ctx.id) end
  self:fwd_outcome(rec, ctx.outcome, ctx.retry, ctx.problem)
end

function Bugs:fwd_outcome(rec, outcome, retry, problem)
  local fw, now, cfg = rec.forward, time(), settings().forward
  fw.problem = problem
  if outcome == "sent" then
    fw.state, fw.problem = "sent", nil
    self.fwd_sent, self.fwd_streak = self.fwd_sent + 1, 0
    self:fwd_stop(rec.id)
  else
    self.fwd_streak, self.fwd_problem = self.fwd_streak + 1, problem
    fw.tries = (fw.tries or 0) + 1
    if outcome == "fatal" or fw.tries >= cfg.tries then
      fw.state = "failed"
      self.fwd_failed = self.fwd_failed + 1
      self:fwd_stop(rec.id)
    else
      local wait = math.max(math.min(retry or 0, 3600), math.min(3600, 30 * 2 ^ (fw.tries - 1)))
      fw.next_at = now + wait
      self.fwd_wait[rec.id] = fw.next_at
    end
    if self.fwd_streak >= FWD_STREAK and not self.fwd_rest then
      self.fwd_rest = now + FWD_REST
      log("bugs: forwarding failed " .. FWD_STREAK .. " times in a row; resting for an hour")
    end
  end
  if self.fwd_rest and now >= self.fwd_rest then self.fwd_rest = nil end
  self:commit(rec)
  self:schedule_pump(settings().forward.gap)
end

-- /bugs forward: the state, one fact per line.
function Bugs:forward_cmd(actor, args)
  local conn, f = actor.conn, settings().forward
  local t = function(text) tell(conn, text) end
  if args == "" then
    if f.kind == "none" then return t("Forwarding is off.") end
    t("Forwarding goes to " .. f.kind .. ".")
    if self.fwd_off then t("Status: " .. FWD_NOT_CONFIGURED .. ".")
    elseif self.fwd_rest and time() < self.fwd_rest then t("Status: resting after many failures.")
    else t("Status: working.") end
    t("Waiting to send: " .. #self.meta.fwd .. ".")
    t("Sent since start: " .. self.fwd_sent .. ".")
    t("Failed since start: " .. self.fwd_failed .. ".")
    return t("Last problem: " .. escape(self.fwd_problem or "none") .. ".")
  end
  local which = args:match("^retry%s+(%S+)%s*$")
  if which == "all" then
    local n = 0
    for _, id in ipairs(sorted_ids(self.live)) do
      local rec = self.live[id]
      if rec.forward and (rec.forward.state == "failed" or rec.forward.state == "skipped") and self:requeue(actor, rec) then n = n + 1 end
    end
    return t(plural(n, "report") .. " queued again.")
  end
  if which and which:match("^%d+$") then
    local id = tonumber(which)
    if #which > 8 or id < 1 or id >= self.next then return t(nosuch(#which > 8 and which or id)) end
    return self:with_report(actor, "do_fwd_retry", "bug.admin", id, "")
  end
  t(FWD_USAGE)
end

-- Put a failed or skipped report back in the queue. False if the queue is full.
function Bugs:requeue(actor, rec)
  if #self.meta.fwd >= FWD_CAP then return false end
  rec.forward = { state = "pending", tries = 0, next_at = time() }
  self.meta.fwd[#self.meta.fwd + 1] = rec.id
  self.fwd_off, self.fwd_rest, self.fwd_streak = nil, nil, 0
  self:commit(rec)
  self:save_meta()
  self:schedule_pump(1)
  audit(self, "forward_retry", actor, rec.id)
  return true
end

function Bugs:do_fwd_retry(actor, rec)
  local fw, conn = rec.forward, actor.conn
  if not fw then return tell(conn, "Report " .. rec.id .. " was not forwarded.") end
  if fw.state == "pending" then return tell(conn, "Report " .. rec.id .. " is already waiting.") end
  if fw.state == "sent" then return tell(conn, "Report " .. rec.id .. " was already sent.") end
  if not self:requeue(actor, rec) then return tell(conn, "The forwarding queue is full.") end
  tell(conn, "Report " .. rec.id .. " queued again.")
end

------------------------------------------------------------------------------
-- Commands

local function numbered(handler, perm, usage)
  return function(self, actor, args)
    local digits, rest = args:match("^(%d+)%s*(.*)$")
    if not digits then return tell(actor.conn, usage) end
    local id = tonumber(digits)
    if #digits > 8 or id < 1 or id >= self.next then return tell(actor.conn, nosuch(#digits > 8 and digits or id)) end
    self:with_report(actor, handler, perm, id, rest)
  end
end

-- verb -> {perm, fn}. fn(self, actor, args). Add verbs here.
Bugs.verbs = {
  open = { perm = "bug.manage", fn = function(self, a, args) self:list(a, args, "open") end },
  claimed = { perm = "bug.manage", fn = function(self, a, args) self:list(a, args, "claimed") end },
  closed = { perm = "bug.manage", fn = function(self, a, args) self:closed(a, args) end },
  show = { perm = "bug.manage", fn = numbered("do_show", "bug.manage", "Usage: /bugs show <n>") },
  claim = { perm = "bug.manage", fn = numbered("do_claim", "bug.manage", "Usage: /bugs claim <n>") },
  release = { perm = "bug.manage", fn = numbered("do_release", "bug.manage", "Usage: /bugs release <n>") },
  comment = { perm = "bug.manage", fn = numbered("do_comment", "bug.manage", "Usage: /bugs comment <n> <text>") },
  close = { perm = "bug.manage", fn = numbered("do_close", "bug.manage", "Usage: /bugs close <n> <resolution> [text]") },
  reopen = { perm = "bug.manage", fn = numbered("do_reopen", "bug.manage", "Usage: /bugs reopen <n>") },
  forward = { perm = "bug.admin", fn = function(self, a, args) self:forward_cmd(a, args) end },
  purge = { perm = "bug.admin", fn = numbered("do_purge", "bug.admin", "Usage: /bugs purge <n>") },
}
local USAGE = "Usage: /bugs [open|claimed|closed|show|claim|release|comment|close|reopen] ..."

function Bugs:manage(conn, rest)
  local actor = actor_of(self, conn)
  if not actor then return end
  local verb, args = rest:match("^(%S*)%s*(.*)$")
  verb = verb:lower()
  if verb == "" then verb = "open" end
  if verb:match("^%d+$") then args = verb; verb = "open" end -- "/bugs 2" is page 2
  local spec = self.verbs[verb]
  if not self:may(conn, spec and spec.perm or "bug.manage") then return tell(conn, DENY) end
  if not spec then return tell(conn, USAGE) end
  if not self.ready then return tell(conn, STARTING) end
  spec.fn(self, actor, args)
end

-- Lines for /bugs help. Players see the filing commands; wizards also see /bugs.
-- (/help is the help system, lode/util/help.lua; its "bugs" topic points here.)
-- One fact per line, no columns, so a screen reader reads them cleanly.
function Bugs:help(conn)
  tell(conn, "Report a problem with /bug, /typo or /idea, followed by your text.")
  tell(conn, "You are told when a wizard closes your report.")
  if self:may(conn, "bug.manage") then
    tell(conn, "Wizards: /bugs lists open reports. Add claimed or closed for the others.")
    tell(conn, "Wizards: /bugs show, claim, release, comment, close and reopen each take a report number.")
    tell(conn, "Wizards: /bugs close takes a resolution, one of fixed, wontfix, duplicate, invalid or done.")
  end
  if self:may(conn, "bug.admin") then
    tell(conn, "Admins: /bugs forward shows the outside tracker. /bugs purge removes a report.")
  end
end

-- The master offers every input line starting with "/" here. True if it was ours.
function Bugs:command(conn, line)
  if object_maker(self) ~= "lode/master.lua" then error("not the bug service", 2) end
  local verb, rest = line:match("^/(%a+)%s+(.*)$")
  if not verb then verb, rest = line:match("^/(%a+)$"), "" end
  verb = verb and verb:lower()
  if verb == "bugs" and rest == "help" then self:help(conn); return true end
  if verb == "bugs" then self:manage(conn, rest); return true end
  if verb == "bug" or verb == "typo" or verb == "idea" then self:file(conn, verb, rest); return true end
  return false
end

------------------------------------------------------------------------------
-- Login: tell a reporter about reports closed while they were away.

function Bugs:greet(conn, name)
  if object_maker(self) ~= "lode/master.lua" then error("not the bug service", 2) end
  local list = self.ready and self.meta.notify[name]
  if not list or #list == 0 or self.greeting[name] then return end
  self.greeting[name] = true
  local ids = {}
  for i, id in ipairs(list) do ids[i] = id end
  self:greet_next({ step = "greet_step", name = name, ids = ids, i = 0, told = 0, done = {} })
end

function Bugs:greet_next(g)
  while true do
    g.i = g.i + 1
    local id = g.ids[g.i]
    if not id or g.told >= GREET_MAX then break end
    local key = rkey(id)
    if self.live[id] then
      g.done[#g.done + 1] = id -- reopened since: nothing to say
    elseif not self.waits[key] then
      if pcall(restore_object, key, self, "got_closed") then
        g.id = id
        self.waits[key] = g
        return
      end
      break
    end
  end
  self.greeting[g.name] = nil
  local list = self.meta.notify[g.name]
  if list then
    for _, id in ipairs(g.done) do remove_id(list, id) end
    if #list == 0 then self.meta.notify[g.name] = nil end
  end
  self:save_meta()
  local left = list and #list or 0
  local conn = self.accounts.online[g.name]
  if conn and left > 0 then tell(conn, "You have " .. plural(left, "more report update") .. ".") end
end

function Bugs:greet_step(g, data, err)
  if err then return self:greet_next(g) end -- try again at the next login
  local conn = self.accounts.online[g.name]
  if not conn then g.told = GREET_MAX; return self:greet_next(g) end -- they left: keep the rest for next time
  g.done[#g.done + 1] = g.id
  if type(data) == "table" and data.status == "closed" and not data.purged and not data.notified
    and data.id == g.id and not self.live[g.id] then
    tell(conn, self:closed_text(data))
    data.notified = true
    self:commit(data)
    g.told = g.told + 1
  end
  self:greet_next(g)
end

return Bugs
