-- Texts: find a text file by kind and name, the game's copy first, then Lode's.
--   Texts.find("screens", "welcome")      -> text, "game" | "lode"   (or nil)
--   Texts.find("help/player", "brief", "md")  help is markdown; the default extension is "txt"
--   Texts.screen("welcome", fallback)     -> the screen, ending in a newline, or fallback
--   Texts.names("help/player")            -> sorted topic names, game and lode merged
-- Files are lib/<game|lode>/<kind>/<name>.<ext>. The text is the author's, so it is markup.
-- See doc/lib/texts.md.
local Texts = {}

local ROOTS = { "game", "lode" } -- first one with the file wins
local KIND = "^[a-z0-9_-]+$"
local NAME = "^[a-z0-9][a-z0-9_-]*$"

-- kind is one or two lower-case segments ("screens", "help/player"); name is a safe file name.
-- A name from a player must pass this before it becomes part of a path.
local function ok_kind(kind)
  if type(kind) ~= "string" then return false end
  local a, b = kind:match("^([^/]+)/?(.*)$")
  return a ~= nil and a:match(KIND) ~= nil and (b == "" or b:match(KIND) ~= nil)
end

function Texts.valid_name(name) return type(name) == "string" and #name <= 40 and name:match(NAME) ~= nil end

function Texts.find(kind, name, ext)
  ext = ext or "txt"
  if not ok_kind(kind) or not Texts.valid_name(name) or (ext ~= "txt" and ext ~= "md") then return nil end
  for _, root in ipairs(ROOTS) do
    local path = root .. "/" .. kind .. "/" .. name .. "." .. ext
    local text, why = read_text(path)
    if text then return text, root end
    if why ~= "not found" then log("texts: " .. path .. ": " .. why) end -- skip a bad file, try the next root
  end
  return nil
end

-- A static screen. A file the site owner emptied gives "" (show nothing); no file gives fallback.
function Texts.screen(name, fallback)
  local text = Texts.find("screens", name)
  if not text then return fallback end
  text = text:gsub("%s+$", "")
  return text == "" and "" or (text .. "\n")
end

function Texts.names(kind, ext)
  ext = ext or "txt"
  if not ok_kind(kind) or (ext ~= "txt" and ext ~= "md") then return {} end
  local seen, out = {}, {}
  for _, root in ipairs(ROOTS) do
    for _, file in ipairs(list_text(root .. "/" .. kind)) do
      local n = file:match("^(.*)%." .. ext .. "$")
      if n and not seen[n] and Texts.valid_name(n) then
        seen[n] = true
        out[#out + 1] = n
      end
    end
  end
  table.sort(out)
  return out
end

return Texts
