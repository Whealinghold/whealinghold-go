-- Config.get(name): the shipped defaults in lode/defaults/<name>.lua with the game's own file
-- game/config/<name>.lua laid over them, key by key (top level only: a game key replaces the
-- whole value, so give a full list, not a patch). A game file is optional. One that is there but
-- broken raises, so a typo is not mistaken for "no overrides". After an edit run
-- update("game/config/<name>") (or restart).
local Config = {}

function Config.get(name)
  local base = load_object("lode/defaults/" .. name)
  local ok, over = pcall(load_object, "game/config/" .. name)
  if not ok then
    if tostring(over):find("no such file", 1, true) then return base end
    error(over, 0)
  end
  if type(over) ~= "table" then error("game/config/" .. name .. " must return a table", 0) end
  local out = {}
  for k, v in pairs(base) do out[k] = v end
  for k, v in pairs(over) do out[k] = v end
  return out
end

return Config
