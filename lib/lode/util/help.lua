-- The `help` command: topics are markdown files (doc/lib/texts.md).
--   help/player/<topic>.md    for everyone
--   help/builder/<topic>.md   for roles that have the "build" permission; searched first
--   help/driver/<topic>.md    what the driver gives the lib (efuns, markup, limits); builders too
-- In each, game/ is searched before lode/, so a game replaces or adds topics.
local Texts = load_object("lode/util/texts")
local Help = {}

local function builder(role)
  local cfg = load_object("lode/daemons/settings").get() -- accounts settings, defaults filled in
  for _, p in ipairs(cfg.roles[role] or {}) do
    if p == "build" then return true end
  end
  return false
end

local function kinds(role)
  if builder(role) then return { "help/builder", "help/driver", "help/player" } end
  return { "help/player" }
end

-- The topics this role can read, minus the index.
function Help.topics(role)
  local seen, out = {}, {}
  for _, kind in ipairs(kinds(role)) do
    for _, n in ipairs(Texts.names(kind, "md")) do
      if n ~= "index" and not seen[n] then
        seen[n] = true
        out[#out + 1] = n
      end
    end
  end
  table.sort(out)
  return out
end

-- The markup to show for `help <word>` (word may be empty). Always ends in a newline.
function Help.text(role, word)
  local asked = word
  word = word:lower():gsub("^/", ""):gsub("%s+", "-")
  if word == "" then word = "index" end
  local body
  for _, kind in ipairs(kinds(role)) do
    body = Texts.find(kind, word, "md")
    if body then break end
  end
  if word == "index" then
    local list = table.concat(Help.topics(role), ", ")
    body = (body and (body:gsub("%s+$", "") .. "\n") or "")
    return body .. (list ~= "" and ("Help topics: " .. list .. ".\n") or "There are no help topics.\n")
  end
  if body then return (body:gsub("%s+$", "")) .. "\n" end
  return "There is no help on '" .. escape(asked) .. "'. Type help for the list of topics.\n"
end

return Help
