-- "did you mean" helpers, shared by the builder prelude and the part parsers.
local Suggest = {}

-- Edit distance.
function Suggest.distance(a, b)
  local prev = {}
  for j = 0, #b do prev[j] = j end
  for i = 1, #a do
    local cur = { [0] = i }
    for j = 1, #b do
      local cost = a:sub(i, i) == b:sub(j, j) and 0 or 1
      cur[j] = math.min(prev[j] + 1, cur[j - 1] + 1, prev[j - 1] + cost)
    end
    prev = cur
  end
  return prev[#b]
end

-- " (did you mean 'x'?)" for the nearest key of the set `fields`, or "" if none is near.
function Suggest.hint(name, fields)
  local best, bd = nil, 3
  for f in pairs(fields) do
    if type(f) == "string" then -- a set built from a game's spec may hold a table or a number as a key
      local d = Suggest.distance(name, f)
      if d < bd then best, bd = f, d end
    end
  end
  return best and (" (did you mean '" .. best .. "'?)") or ""
end

return Suggest
