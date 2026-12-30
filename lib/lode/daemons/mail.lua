-- Outbound email (doc/contracts/mail.md, doc/lib/mail.md). Not a player feature:
-- other lib code calls it.
--   local ok, why = load_object("lode/daemons/mail").send(to, subject, body)
-- send() checks and queues; it never blocks and never raises. why is one of
-- "off", "address", "subject", "body", "utf8", "rate", "full".
-- One http_request is in flight at a time. A message is sent again until the
-- provider says 2xx or the tries run out (at least once, so a rare duplicate).
-- The queue is in memory: a restart drops it. Everything stateful is in fields of
-- the service object (self.svc), so update() keeps it.
local Mail = {}

local DEFAULTS = {
  kind = "none", url_secret = "mail_url", auth_secret = "mail_token", from = "",
  queue_max = 100, tries = 6, gap = 5, backoff = 30, subject_max = 150, body_max = 4000,
  per_recipient = 3, rate_window = 3600, recipients_max = 2000,
}

-- A provider is data: the JSON field names, and how the token travels. "json" is the
-- generic shape; its token (Authorization: Bearer) is optional.
local PRESETS = {
  json = { from = "from", to = "to", subject = "subject", body = "text", auth = "Authorization", prefix = "Bearer ", optional = true },
  postmark = {
    from = "From", to = "To", subject = "Subject", body = "TextBody",
    auth = "X-Postmark-Server-Token", prefix = "", extra = { MessageStream = "outbound" }, accept = true,
  },
  resend = { from = "from", to = "to", subject = "subject", body = "text", auth = "Authorization", prefix = "Bearer ", list = true },
}

local MAX_ADDRESS = 254
local RETRY_CAP = 3600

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

-- Plain ASCII addresses only (no quotes, comments, display names or IDN). Nothing
-- that can end a header line or add a recipient can pass: no space, comma, angle
-- bracket, quote, control byte or byte above 127.
function Mail.valid_address(a)
  if type(a) ~= "string" or #a < 3 or #a > MAX_ADDRESS then return false end
  local lp, domain = a:match("^([^@]+)@([^@]+)$")
  if not lp or #lp > 64 or #domain > 253 then return false end
  if not lp:find("^[%w!#$%%&'*+/=?^_`{|}~.-]+$") or lp:find("^%.") or lp:find("%.$") or lp:find("%.%.") then return false end
  local labels = 0
  for label in (domain .. "."):gmatch("([^.]*)%.") do
    labels = labels + 1
    if #label < 1 or #label > 63 or not label:find("^[%w-]+$") or label:find("^%-") or label:find("%-$") then return false end
  end
  return labels >= 2 and not domain:find("%.[%d]+$") -- a name, not an address literal
end

-- Header-safe subject: valid UTF-8, one line, no control, line-separator or bidi characters.
local function clean_subject(s)
  s = s:gsub("[\t\r\n]", " "):gsub("%c", "")
  s = s:gsub("\194[\128-\159]", ""):gsub("\226\128[\139-\143\168-\174]", ""):gsub("\226\129[\160\166-\169]", "")
  s = s:gsub("\239\187\191", ""):gsub(" +", " ")
  return (s:gsub("^ ", ""):gsub(" $", ""))
end

-- Body: lines kept, every other control character dropped, line ends become \n.
local function clean_body(s)
  s = s:gsub("\r\n", "\n"):gsub("\r", "\n"):gsub("[%z\1-\8\11-\31\127]", "")
  return (s:gsub("\194[\128-\159]", ""):gsub("\226\128[\168\169]", "\n"):gsub("\239\187\191", ""))
end

local function typed(user, key, default)
  local v = user[key]
  if type(v) ~= type(default) then return default end
  if type(v) == "number" then
    if v ~= v or v < 1 or v == math.huge then return default end
    v = math.floor(v)
  end
  return v
end

-- The settings, read fresh each time (load_object caches the file; update() reloads it).
-- A provider that cannot work (no sender, no secret it needs) is "none".
function Mail.settings()
  local ok, user = pcall(load_object("lode/util/config").get, "mail") -- no game file: shipped defaults
  if not ok then log("mail: game/config/mail.lua is broken, mail stays off: " .. tostring(user)) end
  if not ok or type(user) ~= "table" then user = {} end
  local cfg = {}
  for key, default in pairs(DEFAULTS) do cfg[key] = typed(user, key, default) end
  local p = PRESETS[cfg.kind]
  if not p or not Mail.valid_address(cfg.from) or cfg.url_secret == "" then
    cfg.kind, p = "none", nil
  elseif cfg.auth_secret == "" and not p.optional then
    cfg.kind, p = "none", nil
  end
  if p and p.optional and user.auth_secret == nil then cfg.auth_secret = "" end -- "json" is open unless told otherwise
  cfg.preset = p
  return cfg
end

------------------------------------------------------------------------------
-- The service object

function Mail:create()
  self.queue = {}   -- {to, subject, body, tries, next_at}, oldest first
  self.hits = {}    -- lower-case recipient -> {times}
  self.hit_count = 0
  self.busy = false -- a request is in flight
  self.off = false  -- the driver has no outbound http: stop for this run
  self.sent, self.dropped = 0, 0
end

local function service()
  if not Mail.svc then Mail.svc = clone_object("lode/daemons/mail") end
  return Mail.svc
end

function Mail.send(to, subject, body)
  return service():enqueue(to, subject, body)
end

function Mail.status()
  local s = service()
  return { queued = #s.queue, sent = s.sent, dropped = s.dropped, busy = s.busy, off = s.off }
end

local function sweep(self, now, window)
  for k, list in pairs(self.hits) do
    while list[1] and list[1] <= now - window do
      table.remove(list, 1)
    end
    if not list[1] then self.hits[k] = nil; self.hit_count = self.hit_count - 1 end
  end
end

function Mail:enqueue(to, subject, body)
  local cfg = Mail.settings()
  if cfg.kind == "none" then return nil, "off" end
  if not Mail.valid_address(to) then return nil, "address" end
  if type(subject) ~= "string" or type(body) ~= "string" then return nil, type(subject) == "string" and "body" or "subject" end
  if #subject > cfg.subject_max * 4 or #body > cfg.body_max * 4 then return nil, #subject > cfg.subject_max * 4 and "subject" or "body" end
  if not valid_utf8(subject) or not valid_utf8(body) then return nil, "utf8" end
  subject, body = clean_subject(subject), clean_body(body)
  if subject == "" or #subject > cfg.subject_max then return nil, "subject" end
  if body == "" or #body > cfg.body_max then return nil, "body" end
  if #self.queue >= cfg.queue_max then return nil, "full" end
  local now = time()
  local key = to:lower()
  local list = self.hits[key]
  if not list and self.hit_count >= cfg.recipients_max then
    sweep(self, now, cfg.rate_window)
    if self.hit_count >= cfg.recipients_max then return nil, "rate" end
  end
  if list then
    while list[1] and list[1] <= now - cfg.rate_window do table.remove(list, 1) end
  else
    list = {}
    self.hits[key], self.hit_count = list, self.hit_count + 1
  end
  if #list >= cfg.per_recipient then return nil, "rate" end
  list[#list + 1] = now
  self.queue[#self.queue + 1] = { to = to, subject = subject, body = body, tries = 0, next_at = now }
  self:wake(0)
  return true
end

function Mail:wake(delay)
  local due = time() + delay
  if self.pump_set then
    -- A pending pump that is later than this one (a long retry wait) must not hold up new mail.
    if due >= self.pump_at then return end
    remove_call_out(self.pump_h)
    self.pump_set = false
  end
  local ok, h = pcall(call_out, self, "pump", delay)
  if ok then self.pump_set, self.pump_h, self.pump_at = true, h, due end
end

-- Never holds anything but the secrets' names: no URL, no token.
function Mail:request(msg, cfg)
  local p = cfg.preset
  local m = {}
  m[p.from], m[p.subject], m[p.body] = cfg.from, msg.subject, msg.body
  m[p.to] = p.list and { msg.to } or msg.to
  for k, v in pairs(p.extra or {}) do m[k] = v end
  local headers = { ["Content-Type"] = "application/json" }
  if p.accept then headers.Accept = "application/json" end
  if cfg.auth_secret ~= "" then
    headers[p.auth] = { secret = cfg.auth_secret }
    if p.prefix ~= "" then headers[p.auth].prefix = p.prefix end
  end
  return { url = { secret = cfg.url_secret }, method = "POST", headers = headers, body = load_object("lode/util/json").encode(m) }
end

-- The call_out loop: send the oldest message that is due, or sleep until one is.
function Mail:pump()
  self.pump_set = false
  local cfg = Mail.settings()
  if self.off or self.busy or #self.queue == 0 then return end
  if cfg.kind == "none" then return log("mail: switched off with " .. #self.queue .. " queued") end
  local now, soonest = time(), nil
  for _, msg in ipairs(self.queue) do
    if msg.next_at <= now then
      local ok, e = pcall(function() return http_request(self:request(msg, cfg), self, "posted") end)
      if ok then
        self.busy, self.sending = true, msg
        return
      end
      if tostring(e):find("outbound http is not configured", 1, true) then
        self.off = true
        return log("mail: off for this run: outbound http is not configured")
      end
      return self:outcome(msg, "retry", nil, "could not send", cfg)
    end
    soonest = math.min(soonest or msg.next_at, msg.next_at)
  end
  self:wake(math.max(soonest - now, 1))
end

-- The http_request reply. The body is never kept or logged.
function Mail:posted(res)
  local msg = self.sending
  self.busy, self.sending = false, nil
  if not msg or type(res) ~= "table" then return end
  local status, outcome, problem, retry = tonumber(res.status) or 0, "fatal", nil, nil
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
  self:outcome(msg, outcome, retry, problem, Mail.settings())
end

function Mail:outcome(msg, outcome, retry, problem, cfg)
  local function remove()
    for i, m in ipairs(self.queue) do
      if m == msg then return table.remove(self.queue, i) end
    end
  end
  if outcome == "sent" then
    remove()
    self.sent = self.sent + 1
  else
    msg.tries = msg.tries + 1
    if outcome == "fatal" or msg.tries >= cfg.tries then
      remove()
      self.dropped = self.dropped + 1
      log("mail: dropped a message after " .. msg.tries .. " attempt(s): " .. tostring(problem)) -- never the address or text
    else
      local wait = math.min(RETRY_CAP, cfg.backoff * 2 ^ (msg.tries - 1))
      msg.next_at = time() + math.max(wait, math.min(retry or 0, RETRY_CAP))
    end
  end
  self:wake(cfg.gap)
end

return Mail
