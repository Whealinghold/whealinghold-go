-- Splits the text after a verb into named parts, for commands like
--   cast enchant armour at heavy belt with protection
-- where a part may be several words and little words (at, with, from ...) mark where the next
-- part starts. A command declares its syntax (doc/lib/commands.md, "Arguments"):
--
--   Cast.syntax = {
--     first = "spell",                          -- the words right after the verb
--     words = { at = "target", with = "extra" }, -- a marker word -> the name of the part after it
--     need  = { "spell" },                      -- parts that must be there
--   }
--
-- Args.parse("enchant armour at heavy belt with protection", Cast.syntax) returns
--   { spell = "enchant armour", target = "heavy belt", extra = "protection" }
-- or nil and a message for the player. Markers match whole words in any case. A marker always
-- starts a new part, so a name that holds a marker word cannot be typed. Values keep the player's
-- own text: escape() it before you show it, and look names up with who.find_in.
local Args = {}

local MAX_WORDS = 40 -- a longer line is not a command line

-- "<spell> [at <target>] [with <extra>]": the syntax as a player reads it.
function Args.usage(verb, syntax)
  local need = {}
  for _, n in ipairs(syntax.need or {}) do need[n] = true end
  local function part(name, marker)
    local s = (marker and (marker .. " ") or "") .. "<" .. name .. ">"
    return need[name] and s or ("[" .. s .. "]")
  end
  local out = { verb }
  if syntax.first then out[#out + 1] = part(syntax.first) end
  local markers = {}
  for m in pairs(syntax.words or {}) do markers[#markers + 1] = m end
  table.sort(markers)
  for _, m in ipairs(markers) do out[#out + 1] = part(syntax.words[m], m) end
  return "Usage: " .. table.concat(out, " ")
end

function Args.parse(rest, syntax, verb)
  local words = syntax.words or {}
  local out, cur, buf, n = {}, syntax.first, {}, 0
  local function close(marker)
    if #buf > 0 then
      out[cur] = table.concat(buf, " ")
    elseif cur then
      return nil, marker and ("Nothing after '" .. marker .. "'.") or Args.usage(verb, syntax)
    end
    return true
  end
  local marker
  for w in rest:gmatch("%S+") do
    n = n + 1
    if n > MAX_WORDS then return nil, "That is too long." end
    local field = words[w:lower()]
    if field then
      local ok, why = close(marker)
      if not ok then return nil, why end
      if out[field] then return nil, "'" .. w:lower() .. "' twice." end
      cur, buf, marker = field, {}, w:lower()
    elseif cur then
      buf[#buf + 1] = w
    else
      return nil, Args.usage(verb, syntax) -- words where the syntax has no place for them
    end
  end
  local ok, why = close(marker)
  if not ok then return nil, why end
  for _, name in ipairs(syntax.need or {}) do
    if not out[name] then return nil, Args.usage(verb, syntax) end
  end
  return out
end

return Args
