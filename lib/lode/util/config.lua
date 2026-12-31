-- Config.get(name): the shipped defaults in lode/defaults/<name>.lua with the game's own file
-- game/config/<name>.lua laid over them, key by key (top level only: a game key replaces the
-- whole value, so give a full list, not a patch). A game file is optional. One that is there but
-- broken raises, so a typo is not mistaken for "no overrides". After an edit run
-- update("game/config/<name>") (or restart).
local Config = {}

function Config.get(name)
  local base = load_object("lode/defaults/" .. name)
  local path = "game/config/" .. name
  local ok, over = pcall(load_object, path)
  if not ok then
    -- Only the game file itself being absent means "no overrides"; a file it loads that is
    -- missing is a broken config.
    local msg = tostring(over)
    if msg:find('load "' .. path .. '"', 1, true) and msg:find("no such file", 1, true) then return base end
    error(over, 0)
  end
  if type(over) ~= "table" then error("game/config/" .. name .. " must return a table", 0) end
  local out = {}
  for k, v in pairs(base) do out[k] = v end
  for k, v in pairs(over) do out[k] = v end
  return out
end

return Config
