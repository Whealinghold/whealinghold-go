-- A small JSON encoder (there is no json_encode efun; json_decode is the only half).
--   local json = load_object("lode/util/json")
--   json.encode({a = 1, b = {"x", true}})  --> {"a":1,"b":["x",true]}
-- Strings, finite numbers, booleans, arrays (keys 1..n), objects (string keys,
-- sorted so the output is stable). An empty table is an array: `[]`. It refuses
-- functions, cycles, NaN and infinity. Invalid UTF-8 becomes U+FFFD, and bytes below
-- 0x20, DEL, U+2028 and U+2029 are escaped as \uXXXX.
local Json = {}

local MAX_DEPTH = 16

local function str(s)
  local out, i, n = {}, 1, #s
  while i <= n do
    local c = s:byte(i)
    local len = c < 0x80 and 0 or (c >= 0xC2 and c <= 0xDF) and 1 or (c >= 0xE0 and c <= 0xEF) and 2
      or (c >= 0xF0 and c <= 0xF4) and 3 or nil
    local ok = len ~= nil
    if ok then
      for k = 1, len do
        local b = s:byte(i + k)
        if not b or b < 0x80 or b > 0xBF then ok = false; break end
      end
    end
    if ok and len > 0 then
      local b1 = s:byte(i + 1)
      if (c == 0xE0 and b1 < 0xA0) or (c == 0xED and b1 > 0x9F)
        or (c == 0xF0 and b1 < 0x90) or (c == 0xF4 and b1 > 0x8F) then ok = false end
    end
    if not ok then
      out[#out + 1] = "\239\191\189" -- U+FFFD for one bad byte
      i = i + 1
    else
      local ch = s:sub(i, i + len)
      if c == 0x22 then ch = '\\"'
      elseif c == 0x5C then ch = "\\\\"
      elseif c < 0x20 or c == 0x7F then ch = string.format("\\u%04x", c)
      elseif ch == "\226\128\168" then ch = "\\u2028"
      elseif ch == "\226\128\169" then ch = "\\u2029" end
      out[#out + 1] = ch
      i = i + len + 1
    end
  end
  return '"' .. table.concat(out) .. '"'
end

local function enc(v, depth)
  local t = type(v)
  if t == "string" then return str(v) end
  if t == "boolean" then return tostring(v) end
  if t == "number" then
    if v ~= v or v == math.huge or v == -math.huge then error("json: number is not finite", 0) end
    if v == math.floor(v) and math.abs(v) < 2 ^ 53 then return string.format("%d", v) end
    return string.format("%.14g", v)
  end
  if t ~= "table" then error("json: cannot encode a " .. t, 0) end
  if depth > MAX_DEPTH then error("json: nested too deeply (or contains itself)", 0) end
  local n, keys = 0, {}
  for k in pairs(v) do
    n = n + 1
    keys[#keys + 1] = k
  end
  local out = {}
  if n == #v then -- empty, or keys 1..n
    for i = 1, n do out[i] = enc(v[i], depth + 1) end
    return "[" .. table.concat(out, ",") .. "]"
  end
  for _, k in ipairs(keys) do
    if type(k) ~= "string" then error("json: object keys must be strings", 0) end
  end
  table.sort(keys)
  for i, k in ipairs(keys) do out[i] = str(k) .. ":" .. enc(v[k], depth + 1) end
  return "{" .. table.concat(out, ",") .. "}"
end

function Json.encode(v) return enc(v, 0) end

return Json
