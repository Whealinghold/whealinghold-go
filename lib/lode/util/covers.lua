-- Parsers for body parts (doc/lib/slots.md). Pure: no objects, and they never raise on any input.
--   parse_covers({"torso@outer", "foot*2", "arm?"}) -> {{kind, layer, count, all, optional}, ...}
--   parse_counts({"arm*2", "head"})                  -> {{kind, count}, ...}
-- Both return nil, message on a bad entry. The vocabulary is Config "slots" unless `cfg` is given.
local Suggest = load_object("lode/util/suggest")
local Covers = {}

local MAX_PARTS, MAX_COUNTS, MAX_N, MAX_LEN = 8, 32, 16, 64

local function set(list)
  local s = {}
  for _, v in ipairs(list or {}) do s[v] = true end
  return s
end

-- A slot id is kind..index and is saved, so a kind is a short lower-case word that does not end in
-- a digit: that keeps ids unique ("foot1".."foot11" vs kind "foot1") and valid for saving.
local function check_kind(k)
  if type(k) ~= "string" or #k > 24 or not k:match("^[a-z][a-z0-9_]*$") then
    local fix = type(k) == "string" and k:lower():gsub("[^a-z0-9_]", "_") or "?"
    error("kind " .. tostring(k) .. " must match ^[a-z][a-z0-9_]{0,23}$ (did you mean '" .. fix .. "'?)", 0)
  end
  if k:match("%d$") then error("kind '" .. k .. "' must not end in a digit (ids are kind..number)", 0) end
end

local function vocab(cfg)
  cfg = cfg or load_object("lode/util/config").get("slots")
  for _, k in ipairs(cfg.kinds or {}) do check_kind(k) end
  return set(cfg.kinds), set(cfg.layers), cfg.default_layer
end

-- One entry. `species` forbids @layer, *all and ?. Returns part or nil, message (no prefix).
local function entry(s, kinds, layers, default_layer, species)
  if type(s) ~= "string" then return nil, "must be a string" end
  if #s > MAX_LEN then return nil, "is too long" end
  local rest, optional = s, false
  if rest:sub(-1) == "?" then rest, optional = rest:sub(1, -2), true end
  local kind, layer, tail = rest:match("^([^@*?]+)(@?[^*?]*)(%*?.*)$")
  if not kind or tail:find("?", 1, true) or layer:find("?", 1, true) then return nil, "is not kind[@layer][*N|*all][?]: '" .. s .. "'" end
  layer = layer:sub(2)
  if layer == "" and rest:find("@", 1, true) then return nil, "has an empty layer: '" .. s .. "'" end
  if not kinds[kind] then return nil, "unknown kind '" .. kind .. "'" .. Suggest.hint(kind, kinds) end
  local count, all = 1, false
  if tail ~= "" then
    local n = tail:sub(2)
    if n == "all" then all = true
    elseif n:match("^%d+$") and #n <= 3 then
      count = tonumber(n)
      if count < 1 or count > MAX_N then return nil, "count must be 1 to " .. MAX_N .. ": '" .. s .. "'" end
    else return nil, "bad count '" .. n .. "' (use *N or *all)" end
  end
  if species then
    if rest:find("@", 1, true) or all or optional then return nil, "takes only kind or kind*N: '" .. s .. "'" end
    return { kind = kind, count = count }
  end
  if layer == "" then layer = default_layer
  elseif not layers[layer] then return nil, "unknown layer '" .. layer .. "'" .. Suggest.hint(layer, layers) end
  return { kind = kind, layer = layer, count = count, all = all, optional = optional }
end

local function parse(strings, label, max, species, cfg)
  if type(strings) ~= "table" then return nil, label .. ": must be a list of strings" end
  local n = #strings
  if n == 0 then return nil, label .. ": must have at least one entry" end
  if n > max then return nil, label .. ": at most " .. max .. " entries" end
  local ok, kinds, layers, default_layer = pcall(vocab, cfg)
  if not ok then return nil, label .. ": no slot vocabulary (" .. tostring(kinds) .. ")" end
  local out, seen, required = {}, {}, false
  for i = 1, n do
    local part, msg = entry(strings[i], kinds, layers, default_layer, species)
    if not part then return nil, label .. "[" .. i .. "]: " .. msg end
    if not species then
      local key = part.kind .. "@" .. part.layer
      if seen[key] then return nil, label .. "[" .. i .. "]: '" .. key .. "' is listed twice" end
      seen[key] = true
      if not part.optional then required = true end
    end
    out[i] = part
  end
  if not species and not required then return nil, label .. ": needs at least one part without '?'" end
  return out
end

function Covers.parse_covers(strings, cfg) return parse(strings, "covers", MAX_PARTS, false, cfg) end

-- `label` names the field in messages (default "body").
function Covers.parse_counts(strings, label, cfg) return parse(strings, label or "body", MAX_COUNTS, true, cfg) end

return Covers
