-- The wearing trait of Living (doc/lib/slots.md). The state is on the item: item.worn is the
-- list of slot ids it covers, in the order of its covers parts (an id repeats if two layers of
-- one slot are covered). The body is Living:body(). Nothing is cached: every call derives the
-- layout from the carried items, and trusts nothing in `worn` (builder code can write it).
local Covers = load_object("lode/util/covers")
local Hooks = load_object("lode/util/hooks")
local ask, notify = Hooks.ask, Hooks.notify
local Wearer = {}

local MAX_WORN = 512 -- 8 parts of 64 slots: a longer list is forged

local function printable(x) return (tostring(x):sub(1, 60):gsub("%c", "?")) end
local function copy(list)
  local out = {}
  for i, v in ipairs(list) do out[i] = v end
  return out
end
local function name(o) return escape(o:short()) end
local PLURAL = { foot = "feet" }
local function plural(kind) return PLURAL[kind] or kind .. "s" end

local function layer_rank()
  local rank = {}
  for i, l in ipairs(load_object("lode/util/config").get("slots").layers) do rank[l] = i end
  return rank
end

-- "torso", or "foot 2" when the body has several of the kind.
local function slotname(self, id)
  local kind, n, idx
  for _, s in ipairs(self:body()) do
    if s.id == id then kind = s.kind end
  end
  for _, s in ipairs(self:body()) do
    if s.kind == kind then
      n = (n or 0) + 1
      if s.id == id then idx = n end
    end
  end
  if not kind then return printable(id) end
  return n > 1 and (kind .. " " .. idx) or kind
end

-- Match `worn` to the parts of the item against the body: list of { id, layer }, or nil and why.
local function assign(parts, worn, body)
  if type(worn) ~= "table" or #worn == 0 or #worn > MAX_WORN then return nil, "bad list" end
  local kind_of, count = {}, {}
  for _, s in ipairs(body) do
    kind_of[s.id] = s.kind
    count[s.kind] = (count[s.kind] or 0) + 1
  end
  local out, i = {}, 1
  for _, p in ipairs(parts) do
    local have = count[p.kind] or 0
    local n = p.all and have or p.count
    -- an optional part the body cannot hold was skipped by plan(): it has no ids to match
    if have == 0 and p.optional then n = 0 elseif n == 0 then return nil, "no " .. p.kind end
    local seen = {}
    for _ = 1, n do
      local id = worn[i]
      if type(id) ~= "string" or kind_of[id] ~= p.kind or seen[id] then return nil, "slot " .. printable(id) end
      seen[id] = true
      out[#out + 1] = { id = id, layer = p.layer }
      i = i + 1
    end
  end
  if i - 1 ~= #worn then return nil, "wrong length" end
  return out
end

-- Every carried item with a valid `worn`: entries { item, slots = ids, cover = { {id, layer} } }
-- and occ[id][layer] = item. An item whose `worn` is forged, stale or in conflict with an earlier
-- item is cleared and logged; with `removed` it also gets on_remove (a species change).
local function scan(self, removed)
  local entries, occ, body = {}, {}, self:body()
  for _, o in ipairs(all_inventory(self)) do
    if o.worn ~= nil then
      local parts = type(o.covers) == "table" and Covers.parse_covers(o.covers)
      local cover, why = nil, "no covers"
      if parts then cover, why = assign(parts, o.worn, body) end
      for _, c in ipairs(cover or {}) do
        if occ[c.id] and occ[c.id][c.layer] then
          cover, why = nil, "slot " .. c.id .. " already claimed"
          break
        end
      end
      if cover then
        for _, c in ipairs(cover) do
          occ[c.id] = occ[c.id] or {}
          occ[c.id][c.layer] = o
        end
        entries[#entries + 1] = { item = o, slots = o.worn, cover = cover }
      else
        o.worn = nil
        log("worn state cleared on " .. object_name(o) .. " in " .. object_name(self) .. ": " .. why)
        if removed then notify(self, "on_remove", o) end
      end
    end
  end
  return entries, occ
end

function Wearer:wearing() return (scan(self)) end

-- What is worn, one sentence per item, slots and layers in words: "a suit on torso (base layer)".
function Wearer:equipment()
  local lines = {}
  for _, e in ipairs((scan(self))) do
    local at = {}
    for _, c in ipairs(e.cover) do at[#at + 1] = slotname(self, c.id) .. " (" .. c.layer .. " layer)" end
    lines[#lines + 1] = name(e.item) .. " on " .. load_object("lode/util/text").list(at)
  end
  return lines
end

-- The slot ids `item` would take, or nil and the reason (nothing changes).
function Wearer:plan(item)
  local parts = type(item.covers) == "table" and Covers.parse_covers(item.covers)
  if not parts then return nil, "You can't wear " .. name(item) .. "." end
  local _, occ = scan(self)
  local ids = {}
  for _, p in ipairs(parts) do
    local slots = {}
    for _, s in ipairs(self:body()) do
      if s.kind == p.kind then slots[#slots + 1] = s.id end
    end
    local want = p.all and #slots or p.count
    if #slots == 0 and p.optional then want = 0 end
    if #slots == 0 and not p.optional then return nil, "You have no " .. plural(p.kind) .. " to wear that on." end
    if #slots < want then return nil, "You don't have enough " .. plural(p.kind) .. " to wear that on." end
    local free, blocker = {}, nil
    for _, id in ipairs(slots) do
      local by = occ[id] and occ[id][p.layer]
      if by then blocker = blocker or { id = id, by = by } else free[#free + 1] = id end
    end
    if #free < want then return nil, "Your " .. slotname(self, blocker.id) .. " is already covered by " .. name(blocker.by) .. "." end
    for i = 1, want do ids[#ids + 1] = free[i] end
  end
  return ids
end

local function say(self, text)
  local here = environment(self)
  if here and here.tell_room then here:tell_room(text, self) end
end

-- Put `item` on. True, or false and a reason; nothing changes on failure.
function Wearer:wear(item)
  if not objectp(item) or environment(item) ~= self then return false, "You are not carrying that." end
  self:wearing() -- clears a forged `worn` first
  if item.worn ~= nil then return false, "You are already wearing " .. name(item) .. "." end
  local ids, why = self:plan(item)
  if not ids then return false, why end
  -- hooks get copies: a hook that edits its list must not corrupt the worn state
  local ok, reason = ask(self, "can_wear", item, copy(ids))
  if not ok then return false, reason end
  item.worn = ids
  notify(self, "on_wear", item, copy(ids))
  say(self, name(self) .. " wears " .. name(item) .. ".\n")
  return true, "You wear " .. name(item) .. "."
end

-- Take `item` off. True, or false and a reason.
function Wearer:unwear(item)
  if not objectp(item) or environment(item) ~= self then return false, "You are not carrying that." end
  self:wearing()
  if item.worn == nil then return false, "You are not wearing " .. name(item) .. "." end
  local ok, reason = ask(self, "can_remove", item)
  if not ok then return false, reason end
  item.worn = nil
  notify(self, "on_remove", item)
  say(self, name(self) .. " removes " .. name(item) .. ".\n")
  return true, "You remove " .. name(item) .. "."
end

-- A worn item cannot be dropped or given (Object:move asks the holder).
function Wearer:release(what, to)
  self:wearing()
  if what.worn ~= nil then return "Take it off first." end
  return true
end

-- The species changed: unwear what no longer fits. Items stay in the pack.
function Wearer:refresh_body() scan(self, true) end

-- Hooks, with dull defaults (a game overrides them). can_* answer true or a reason string.
function Wearer:can_wear(item, slots) return true end
function Wearer:on_wear(item, slots) end
function Wearer:on_remove(item) end
-- Refuse while a higher layer covers any slot of the item.
function Wearer:can_remove(item)
  local entries, occ = scan(self)
  local rank = layer_rank()
  for _, e in ipairs(entries) do
    if e.item == item then
      for _, c in ipairs(e.cover) do
        for layer, by in pairs(occ[c.id]) do
          if by ~= item and rank[layer] > rank[c.layer] then
            return "You'd have to take off " .. name(by) .. " first."
          end
        end
      end
    end
  end
  return true
end

return Wearer
