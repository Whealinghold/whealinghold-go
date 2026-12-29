-- The login object: one per connection, returned from Master:connect. The driver
-- sends this connection's input and disconnect here until a character is chosen;
-- then the connection is handed to the master (bind_connection(id, nil)).
--
-- Steps: account name or "new" -> password (hidden) -> [forced new password after
-- an admin reset] -> pick or create a character -> play.
--
-- Override points (a trait on this class, see doc/lib/accounts.md): say(), the
-- text of the greeting() and the prompts, and the checks check_password_text()
-- and svc:check_char_name().
-- State is in fields of self. Reading and writing account records goes through
-- the accounts service (std/accounts.lua), the only file that may.
local Login = {}

-- Wrap a callback: ignore it if the connection is gone, and mark us not busy.
local function cb(fn)
  return function(self, ...)
    if self.dead then return end
    self.busy = false
    return fn(self, ...)
  end
end

-- Start an efun that answers later. It raises when the driver is busy.
function Login:async(f, ...)
  if pcall(f, ...) then
    self.busy = true
    return true
  end
  log("login: the driver refused a request (busy)") -- never include arguments: they may be secrets
  self:say("The server is busy. Try again in a moment.\n")
  return false
end

function Login:say(text) pcall(send, self.id, text) end

function Login:setup(id, svc)
  self.id, self.svc, self.addr = id, svc, svc:peer(id)
  self.fails = 0
  self:arm()
  self:greeting()
  self:prompt_account()
end

function Login:greeting() self:say("{green}Welcome.{/}\n") end

-- Idle timeout: reset on every line.
function Login:arm()
  if self.timer then remove_call_out(self.timer) end
  self.timer = call_out(self, "timeout", self.svc:cfg().login_timeout)
end

function Login:timeout()
  self.timer = nil
  kick(self.id, "\nLogin timed out.\n")
end

function Login:input(line)
  if self.dead or self.busy then return end
  self:arm()
  self[self.handler](self, line:sub(1, 200))
end

function Login:disconnect()
  self:finish()
end

-- Release everything this login holds: timers, held names, secrets.
function Login:finish()
  self.dead = true
  remove_call_outs(self)
  self.secret, self.pw_first, self._mut = nil, nil, nil
  self.svc:drop(self)
end

-- Ask for a line that the client should not echo.
function Login:ask_secret(prompt, method)
  local ok, hidden = pcall(read_secret, self.id, prompt, self, method)
  if not ok then
    log("login: read_secret refused")
    return kick(self.id, "\nSomething went wrong.\n")
  end
  if not hidden and not self.warned then
    self.warned = true
    self:say("{yellow}Warning: your client may show what you type.{/}\n")
  end
end

------------------------------------------------------------------------------
-- Account name

function Login:prompt_account()
  self:say("Account name, 'new' to register, or 'quit': ")
  self.handler = "in_account"
end

function Login:in_account(line)
  local name = line:lower():match("^%s*(.-)%s*$")
  if name == "quit" then return kick(self.id, "Goodbye.\n") end
  if not self.svc:providers() then return kick(self.id, "No login method is available.\n") end
  if name == "new" then
    if not self.svc:ready() then
      self:say("The server is still starting. Try again in a moment.\n")
      return self:prompt_account()
    end
    self:say("Choose an account name (3 to 20 lower-case letters, digits, - or _): ")
    self.handler = "in_regname"
    return
  end
  self.login_name = name
  self:ask_secret("Password: ", "got_password")
end

-- The password for an existing account arrived.
Login.got_password = cb(function(self, _, line)
  self:arm()
  -- With a staff_lockout rule the name's lockout waits until the account is known
  -- (see checked), so that a locked name still costs one password check.
  local early = self.svc:cfg().staff_lockout == "normal" and self.login_name or nil
  local wait = self.svc:locked(early, self.addr)
  if wait > 0 then
    self.secret = nil
    return self:fail(false, wait)
  end
  self.secret, self.candidate, self.stamp = line:sub(1, 200), nil, self.svc:tick()
  -- Every path below ends in one check_password call, so a missing account costs
  -- the same as a wrong password.
  if self.svc:check_login_name(self.login_name) then return self:check(nil) end
  if not self:async(self.svc.load_identity, self.svc, self, self.login_name, "got_identity") then self:recover() end
end)

Login.got_identity = cb(function(self, _, data, err)
  if err then return self:unavailable() end
  if not data then return self:check(nil) end
  if not self:async(self.svc.load_account, self.svc, self, data.account, "got_account") then self:recover() end
end)

Login.got_account = cb(function(self, _, acc, err)
  if err then return self:unavailable() end
  self:check(acc)
end)

-- Compare the password with acc.hash, or with a dummy hash if acc is nil.
function Login:check(acc)
  self.candidate = acc
  local hash = acc and acc.hash or self.svc.dummy
  if not hash then return self:fail(true) end
  if not self:async(check_password, self.secret, hash, self, "checked") then self:recover() end
end

-- Something could not be started: go back to the last menu, with no message.
function Login:recover()
  self.secret, self.pw_text = nil, nil
  if self.mode == "elevated" then self.mode = nil end
  if self.account then return self:menu() end
  self:prompt_account()
end

function Login:unavailable()
  self:say("Login is not available right now. Try again in a moment.\n")
  self:recover()
end

-- A wrong password (or locked out). The reply is delayed by call_out, never by
-- blocking. Same text whether or not the account exists.
function Login:fail(count, wait)
  self.secret = nil
  local delay = 1
  if wait then
    self.fail_text = "Too many failed attempts. Try again in " .. math.ceil(wait / 60) .. " minutes.\n"
  else
    self.fail_text = "Login failed.\n"
    if count ~= false then
      local name = self.mode == "elevated" and self.account.login or self.login_name
      delay = self.svc:fail(name, self.addr, self.candidate)
    end
  end
  self.fails = self.fails + 1
  self.busy = true
  call_out(self, "failed", delay)
end

Login.failed = cb(function(self)
  self:say(self.fail_text)
  if self.fails >= 3 then return kick(self.id, "Too many failed attempts.\n") end
  if self.mode == "elevated" then
    self.mode = nil
    return self:menu()
  end
  self:prompt_account()
end)

Login.checked = cb(function(self, ok, rehash, err)
  if err then return self:unavailable() end
  local acc = self.candidate
  if self.mode ~= "elevated" and self.svc:cfg().staff_lockout ~= "normal" then
    -- The name's lockout, now that we know whether the account is staff. A name
    -- whose lockout a staff account ignores ("shadow") still gets the lockout
    -- reply for a wrong password, so it looks like any other name.
    local wait, shadow = self.svc:locked(self.login_name, self.addr, acc)
    if wait > 0 then return self:fail(false, wait) end
    if shadow > 0 and not (ok and acc) then return self:fail(false, shadow) end
  end
  if not ok or not acc then return self:fail() end
  -- An admin reset after this attempt started makes the account we read stale.
  if self.svc:reset_since(acc.id, self.stamp) then return self:fail(false) end
  -- A locked account is refused only after the right password, so the message
  -- cannot be used to find out which names exist. A lock that landed after we
  -- read the record counts too.
  if acc.locked or self.svc:lock_since(acc.id, self.stamp) then
    self.secret, self.candidate, self.mode = nil, nil, nil
    self:say("This account is locked. Ask an administrator.\n")
    return self:prompt_account()
  end
  local secret = self.secret
  self.secret = nil
  if self.mode == "elevated" then
    self.mode = nil
    return self:play(self.pending_char)
  end
  self.svc:succeeded(self.login_name, self.addr)
  self.account = acc
  self.fails = 0
  if acc.must_change then
    if acc.expires and time() > acc.expires then
      self.account = nil
      self:say("That temporary password has expired. Ask an administrator for a new one.\n")
      return self:prompt_account()
    end
    local by = acc.reset_by and (" (" .. escape(acc.reset_by) .. ")") or ""
    self:say("{yellow}An administrator" .. by .. " reset your password.{/} Choose a new one before you continue.\n")
    return self:ask_new("change_commit")
  end
  if rehash and pcall(hash_password, secret, self, "rehashed") then
    self.busy = true -- wait for it, then go on
    return
  end
  self:menu()
end)

-- The stored hash used weaker settings; store a stronger one, then go on.
Login.rehashed = cb(function(self, hash, err)
  if err or not hash or self.svc:reset_since(self.account.id, self.stamp) then return self:menu() end
  self:modify(function(acc) acc.hash = hash end, "menu")
end)

------------------------------------------------------------------------------
-- Choosing a new password (registration and the forced change after a reset)

-- Returns a message if the password is not acceptable. Override for other rules.
function Login:check_password_text(pw)
  local min = self.svc:cfg().password_min
  if #pw < min then return "Use at least " .. min .. " characters." end
  if #pw > 200 then return "Use at most 200 characters." end
end

-- after is the name of the method that receives the new hash.
function Login:ask_new(after)
  self.after_pw = after
  self:ask_secret("New password: ", "pw_first")
end

Login.pw_first = cb(function(self, _, line)
  self:arm()
  local problem = self:check_password_text(line)
  if problem then
    self:say(problem .. "\n")
    return self:ask_new(self.after_pw)
  end
  self.pw_text = line
  self:ask_secret("Repeat the password: ", "pw_second")
end)

Login.pw_second = cb(function(self, _, line)
  self:arm()
  local first = self.pw_text
  self.pw_text = nil
  if line ~= first then
    self:say("The passwords do not match.\n")
    return self:ask_new(self.after_pw)
  end
  if not self:async(hash_password, first, self, "pw_hashed") then self:ask_new(self.after_pw) end -- busy: ask again
end)

Login.pw_hashed = cb(function(self, hash, err)
  if err or not hash then
    self:say("Could not set the password. Try again.\n")
    return self:ask_new(self.after_pw)
  end
  self[self.after_pw](self, hash)
end)

------------------------------------------------------------------------------
-- Registration

function Login:in_regname(line)
  local name = line:lower():match("^%s*(.-)%s*$")
  if name == "" or name == "quit" then return self:prompt_account() end
  local problem = self.svc:check_login_name(name)
  if problem then
    self:say(problem .. "\n")
    return self:say("Choose an account name: ")
  end
  if self.svc:locked(nil, self.addr) > 0 then
    self:say("Too many attempts. Try again later.\n")
    return self:prompt_account()
  end
  if not self.svc:reserve("l", name, self.id) then
    self:say("That name is taken.\n")
    return self:say("Choose an account name: ")
  end
  self.reg_name = name
  if not self:async(self.svc.load_identity, self.svc, self, name, "reg_checked") then
    self.svc:release("l", name)
    self:prompt_account()
  end
end

Login.reg_checked = cb(function(self, _, data, err)
  if err then
    self.svc:release("l", self.reg_name)
    return self:unavailable()
  end
  if data then
    self.svc:release("l", self.reg_name)
    self.svc:fail(nil, self.addr) -- name probing counts against the address
    self:say("That name is taken.\n")
    self:say("Choose an account name: ")
    self.handler = "in_regname"
    return
  end
  self:ask_new("register_commit")
end)

function Login:register_commit(hash)
  local acc, msg = self.svc:create_account(self, hash)
  if not acc then
    if self.reg_name then self.svc:release("l", self.reg_name) end
    self:say(msg .. "\n")
    return self:prompt_account()
  end
  self.account, self.reg_name = acc, nil
  self:say("Account created.\n")
  self:menu()
end

function Login:change_commit(hash)
  self:modify(function(acc)
    acc.hash, acc.must_change, acc.expires, acc.reset_by = hash, false, nil, nil
  end, "menu")
end

-- Change the account on a fresh copy from the store, then call self[after]().
function Login:modify(mutate, after)
  self._mut, self.after_mod = mutate, after
  if not self:async(self.svc.load_account, self.svc, self, self.account.id, "modify_loaded") then
    self._mut = nil
    kick(self.id, "Something went wrong. Please log in again.\n")
  end
end

Login.modify_loaded = cb(function(self, _, acc, err)
  local mutate = self._mut
  self._mut = nil
  if err or not acc then return kick(self.id, "Something went wrong. Please log in again.\n") end
  local ok, msg = pcall(mutate, acc)
  if not ok or msg == false then
    self:release_name()
    self:say((ok and "That is not allowed.\n") or "Something went wrong.\n")
    return self:menu()
  end
  if not pcall(self.svc.save_account, self.svc, self, acc) then
    return kick(self.id, "The server is busy. Please log in again.\n")
  end
  self.account = acc
  self[self.after_mod](self)
end)

------------------------------------------------------------------------------
-- Characters

function Login:menu()
  local acc, cfg = self.account, self.svc:cfg()
  self.mode = nil
  if #acc.characters == 0 then return self:ask_charname() end
  self:say("Your characters:\n")
  for i, ch in ipairs(acc.characters) do
    self:say("  " .. i .. ". " .. ch.name .. " (" .. escape(ch.role) .. ")\n")
  end
  local more = #acc.characters < cfg.max_characters and "'new' for a new character, " or ""
  self:say("Type a number or name to play, " .. more .. "or 'quit': ")
  self.handler = "in_menu"
end

function Login:in_menu(line)
  local want = line:lower():match("^%s*(.-)%s*$")
  local acc = self.account
  if want == "quit" then return kick(self.id, "Goodbye.\n") end
  if want == "new" then
    if #acc.characters >= self.svc:cfg().max_characters then
      self:say("You already have the most characters allowed.\n")
      return self:menu()
    end
    return self:ask_charname()
  end
  local ch = acc.characters[tonumber(want) or 0]
  for _, c in ipairs(acc.characters) do
    if c.name == want then ch = c end
  end
  if not ch then
    self:say("No such character.\n")
    return self:menu()
  end
  -- A character with an elevated role needs the password again.
  for _, r in ipairs(self.svc:cfg().elevated_roles) do
    if r == ch.role then
      self.pending_char, self.mode = ch, "elevated"
      return self:ask_secret("Enter your password to play " .. ch.name .. ": ", "got_elevated")
    end
  end
  self:play(ch)
end

Login.got_elevated = cb(function(self, _, line)
  self:arm()
  local wait = self.svc:locked(self.account.login, self.addr, self.account)
  if wait > 0 then return self:fail(false, wait) end
  self.secret, self.stamp = line:sub(1, 200), self.svc:tick()
  self:check(self.account)
end)

function Login:ask_charname()
  self:say("Name for your new character (or 'back'): ")
  self.handler = "in_charname"
end

function Login:in_charname(line)
  local name = line:lower():match("^%s*(.-)%s*$")
  if name == "back" and #self.account.characters > 0 then return self:menu() end
  local problem = self.svc:check_char_name(name)
  if problem then
    self:say(problem .. "\n")
    return self:ask_charname()
  end
  if not self.svc:reserve("n", name, self.id) then
    self:say("Someone is claiming that name right now. Try another.\n")
    return self:ask_charname()
  end
  self.new_name = name
  if not self:async(self.svc.load_name, self.svc, self, name, "name_checked") then
    self.svc:release("n", name)
    self:ask_charname()
  end
end

function Login:release_name()
  if self.new_name then self.svc:release("n", self.new_name) end
  self.new_name = nil
end

Login.name_checked = cb(function(self, _, data, err)
  if err then
    self:release_name()
    return self:unavailable_menu()
  end
  local name = self.new_name
  if data and data.account ~= self.account.id then
    -- Taken, unless its owner has no such character: a half-finished attempt.
    if not self:async(self.svc.load_account, self.svc, self, data.account, "name_owner_loaded") then
      self:release_name()
      return self:menu()
    end
    return
  end
  self:claim_name(name)
end)

local function has_char(acc, name)
  for _, c in ipairs(acc.characters or {}) do
    if c.name == name then return true end
  end
  return false
end

Login.name_owner_loaded = cb(function(self, _, owner, err)
  if err then
    self:release_name()
    return self:unavailable_menu()
  end
  if owner and has_char(owner, self.new_name) then
    self:release_name()
    self:say("That name is taken.\n")
    return self:ask_charname()
  end
  self:claim_name(self.new_name)
end)

-- The name is free, or left over from a failed attempt of ours: take it.
function Login:claim_name(name)
  if has_char(self.account, name) then
    self:release_name()
    self:say("You already have a character with that name.\n")
    return self:ask_charname()
  end
  if not pcall(self.svc.save_name, self.svc, self, name) then
    self:release_name()
    self:say("The server is busy. Try again in a moment.\n")
    return self:menu()
  end
  local cfg = self.svc:cfg()
  self:modify(function(acc)
    if #acc.characters >= cfg.max_characters or has_char(acc, name) then return false end
    local ch = { name = name, role = self.svc:next_role(cfg, acc) }
    acc.characters[#acc.characters + 1] = ch
    self.created = ch
  end, "created_char")
end

function Login:unavailable_menu()
  self:say("That is not available right now. Try again in a moment.\n")
  self:menu()
end

function Login:created_char()
  local ch = self.created
  self.created = nil
  self:release_name()
  self:say("Character " .. ch.name .. " created.\n")
  self:play(ch)
end

------------------------------------------------------------------------------
-- Hand-off

function Login:play(ch)
  self.pending_char = nil
  local ok, msg = self.svc:attach(self, ch)
  if not ok then return kick(self.id, "\n" .. msg .. "\n") end
  -- The master now runs this connection. nil gives the connection back to it.
  if not pcall(bind_connection, self.id, nil) then self.svc.master:disconnect(self.id) end
  self:finish()
end

return Login
