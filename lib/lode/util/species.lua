-- Species resolver (doc/lib/species.md). Pure apart from load_object and has_program.
--   resolve("quadruped" | { base = ..., add = ... }) -> { body = {{id, kind}, ...}, tags = {set}, game = table }
--   check(spec) -> spec | nil, message    (shape only: no base lookup)
-- Both return nil, message on a bad species and never raise. A game species lives in
-- game/species/<name>.lua; a Lode one in lode/species/<name>.lua. Lode's are plain tables.
local Covers = load_object("lode/util/covers")
local Suggest = load_object("lode/util/suggest")
local Config = load_object("lode/util/config")
local Species = {}

local NAME, TAG = "^[a-z][a-z0-9_]*$", "^[a-z][a-z0-9_ -]*$"
local MAX_SLOTS, MAX_TAGS, MAX_TAG_LEN, MAX_DEPTH = 64, 16, 24, 4
local MAX_GAME_DEPTH, MAX_GAME_ENTRIES = 4, 64
local FIELDS = { base = true, body = true, add = true, remove = true, tags = true, remove_tags = true, game = true }
-- Shipped names, for "did you mean". There is no efun to list game/species/, so a game
-- species is not suggested.
local SHIPPED = { humanoid = true, quadruped = true, serpentine = true, avian = true, insectoid = true }

local function set(list)
  local s = {}
  for _, v in ipairs(list or {}) do s[v] = true end
  return s
end

local function tag_ok(t, allowed)
  if type(t) ~= "string" then return "must be a string" end
  if #t > MAX_TAG_LEN or not t:match(TAG) then return "is not a tag (a-z, 0-9, _ - and spaces, at most " .. MAX_TAG_LEN .. ")" end
  if allowed and not allowed[t] then return "unknown tag '" .. t .. "'" .. Suggest.hint(t, allowed) end
end

-- Plain data only: strings, numbers, booleans and tables of them.
local function plain(v, depth, budget)
  local t = type(v)
  if t == "string" or t == "number" or t == "boolean" then return true end
  if t ~= "table" then return false, "holds a " .. t end
  if getmetatable(v) ~= nil then return false, "holds an object" end
  if depth > MAX_GAME_DEPTH then return false, "is nested deeper than " .. MAX_GAME_DEPTH end
  for k, x in pairs(v) do
    budget.n = budget.n + 1
    if budget.n > MAX_GAME_ENTRIES then return false, "has more than " .. MAX_GAME_ENTRIES .. " entries" end
    if type(k) ~= "string" and type(k) ~= "number" then return false, "has a " .. type(k) .. " key" end
    local ok, why = plain(x, depth + 1, budget)
    if not ok then return false, why end
  end
  return true
end

-- A deep copy of plain data (already checked by `plain`: no cycles, capped depth and size).
local function deep(v)
  if type(v) ~= "table" then return v end
  local out = {}
  for k, x in pairs(v) do out[k] = deep(x) end
  return out
end

-- True, or nil and why: `v` is plain data (also used for an item's `game` field).
function Species.plain(v) return plain(v, 1, { n = 0 }) end

function Species.check(spec)
  if type(spec) ~= "table" then return nil, "expected a species name or a table, got " .. type(spec) end
  local allowed
  local ok, cfg = pcall(Config.get, "tags")
  if not ok then return nil, "tags config: " .. tostring(cfg) end
  if cfg.list then allowed = set(cfg.list) end
  for k, v in pairs(spec) do
    if k ~= "__index" then -- the driver adds __index to a file's table
      if type(k) ~= "string" or not FIELDS[k] then
        return nil, "unknown field " .. tostring(k) .. (type(k) == "string" and Suggest.hint(k, FIELDS) or "")
      end
      if k == "base" then
        if type(v) ~= "string" then return nil, "base: must be a species name" end
      elseif k == "game" then
        local good, why = plain(v, 1, { n = 0 })
        if not good then return nil, "game: " .. why end
      elseif type(v) ~= "table" then
        return nil, k .. ": must be a list of strings"
      elseif k == "tags" or k == "remove_tags" then
        if #v > MAX_TAGS then return nil, k .. ": at most " .. MAX_TAGS .. " entries" end
        for i, t in ipairs(v) do
          local why = tag_ok(t, k == "tags" and allowed or nil)
          if why then return nil, k .. "[" .. i .. "]: " .. why end
        end
      elseif #v > 0 then
        local _, why = Covers.parse_counts(v, k)
        if why then return nil, why end
      end
    end
  end
  return spec
end

-- A program by name; the lode/ and game/ homes may not both have it (ADR 0011).
local function load_named(name)
  if type(name) ~= "string" or #name > 32 or not name:match(NAME) then return nil, "bad species name (a-z, 0-9 and _, at most 32)" end
  local lp, gp = "lode/species/" .. name, "game/species/" .. name
  local a, b = has_program(lp), has_program(gp)
  if a and b then return nil, "species '" .. name .. "' is in both lode/ and game/ (a game cannot shadow Lode)" end
  local path = (a and lp) or (b and gp)
  if not path then return nil, "unknown species '" .. name .. "'" .. Suggest.hint(name, SHIPPED) end
  local ok, t = pcall(load_object, path)
  if not ok then return nil, "species '" .. name .. "' is broken: " .. tostring(t) end
  return t, path
end

local function apply(st, list, label, sign)
  if not list or #list == 0 then return true end
  local parts, why = Covers.parse_counts(list, label)
  if not parts then return nil, why end
  for i, p in ipairs(parts) do
    local have = st.counts[p.kind] or 0
    local n = have + sign * p.count
    if n < 0 then
      return nil, label .. "[" .. i .. "]: takes " .. p.count .. " " .. p.kind .. " but the body has " .. have
    end
    if have == 0 and n > 0 then st.order[#st.order + 1] = p.kind end
    st.counts[p.kind] = n
    st.total = st.total + sign * p.count
  end
  if st.total > MAX_SLOTS then return nil, label .. ": the body would have more than " .. MAX_SLOTS .. " parts" end
  return true
end

-- The counts, kind order, tags and game table of spec. `seen` holds the base chain's paths.
local function expand(spec, depth, seen)
  if type(spec) == "string" then
    if depth > MAX_DEPTH then return nil, "base chain is deeper than " .. MAX_DEPTH end
    local t, p = load_named(spec)
    if not t then return nil, p end
    if seen[p] then return nil, "base chain loops back to '" .. spec .. "'" end
    seen[p] = true
    local st, why = expand(t, depth, seen)
    if not st then return nil, "species '" .. spec .. "': " .. why end
    return st
  end
  local good, why = Species.check(spec)
  if not good then return nil, why end
  local st = { counts = {}, order = {}, total = 0, tags = {}, game = spec.game }
  if spec.base then
    local b, msg = expand(spec.base, depth + 1, seen)
    if not b then return nil, msg end
    st.counts, st.order, st.total, st.tags = b.counts, b.order, b.total, b.tags
  end
  if spec.body then
    st.counts, st.order, st.total = {}, {}, 0
    local ok, msg = apply(st, spec.body, "body", 1)
    if not ok then return nil, msg end
  end
  for _, step in ipairs({ { "add", 1 }, { "remove", -1 } }) do
    local ok, msg = apply(st, spec[step[1]], step[1], step[2])
    if not ok then return nil, msg end
  end
  -- compact the order: a kind taken to zero leaves it
  local order = {}
  for _, k in ipairs(st.order) do
    if st.counts[k] > 0 then order[#order + 1] = k end
  end
  st.order = order
  for _, t in ipairs(spec.tags or {}) do st.tags[t] = true end
  for _, t in ipairs(spec.remove_tags or {}) do st.tags[t] = nil end
  local n = 0
  for _ in pairs(st.tags) do n = n + 1 end
  if n > MAX_TAGS then return nil, "more than " .. MAX_TAGS .. " tags" end
  return st
end

function Species.resolve(spec)
  local ok, st, why = pcall(expand, spec, 0, {})
  if not ok then return nil, tostring(st) end
  if not st then return nil, why end
  local body = {}
  for _, kind in ipairs(st.order) do
    for i = 1, st.counts[kind] do body[#body + 1] = { id = kind .. i, kind = kind } end
  end
  local tags = {}
  for t in pairs(st.tags) do tags[t] = true end
  return { body = body, tags = tags, game = deep(st.game) }
end

return Species
