-- Config.get(name): the shipped defaults in lode/defaults/<name>.lua with the game's own file
-- game/config/<name>.lua laid over them, key by key (top level only: a game key replaces the
-- whole value, so give a full list, not a patch). A game file is optional. One that is there but
-- broken raises, so a typo is not mistaken for "no overrides". After an edit run
-- update("game/config/<name>") (or restart).
--
-- Config.get(name, { by_id = { "measures", ... } }) also merges those keys by id with
-- Config.merge_by_id, so a game can change one entry of a big table without restating it.
-- Callers that pass no second argument see no change.
local Config = {}

-- Config.merge_by_id(base, over): a new table of entries keyed by id (doc/lib/layout.md).
--  * an id only in over is added;
--  * an id in both is merged one level down: each field over gives replaces base's field, the rest
--    stay, and a table inside the entry replaces the shipped one whole;
--  * an id set to false removes the shipped entry;
--  * an entry that is not a table (and not false) replaces the shipped one.
function Config.merge_by_id(base, over)
  local out = {}
  for id, e in pairs(base or {}) do out[id] = e end
  for id, e in pairs(over or {}) do
    local old = out[id]
    if e == false then
      out[id] = nil
    elseif type(e) == "table" and type(old) == "table" then
      local m = {}
      for k, v in pairs(old) do m[k] = v end
      for k, v in pairs(e) do m[k] = v end
      out[id] = m
    else
      out[id] = e
    end
  end
  return out
end

function Config.get(name, opts)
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
  for _, k in ipairs(opts and opts.by_id or {}) do
    local mine = over[k]
    if mine ~= nil and type(mine) ~= "table" then
      error("game/config/" .. name .. ": " .. k .. " must be a table of entries keyed by id", 0)
    end
    if mine ~= nil then out[k] = Config.merge_by_id(base[k], mine) end
  end
  return out
end

return Config
