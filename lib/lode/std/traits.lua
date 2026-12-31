-- Traits: compose behaviour from several files.
--
--   local traits = load_object("lode/std/traits")
--   local Room = setmetatable({}, {__index = Base})   -- is-a: inherit()
--   function Room:look() ... end
--   traits.uses(Room, load_object("lode/std/persistent"))  -- has-a: a trait
--   return Room
--
-- Call uses() after the class's own methods, just before `return`.
--
-- Methods are looked up in the trait tables when they are called, not copied
-- into the class. So update("lode/std/persistent") changes every class that uses it,
-- with no need to update them one by one (unlike LPC inherit).
--
-- Lookup order: the class's own methods, then the traits in the order given,
-- then the class's existing parent (its inherit chain).
local Traits = {}

function Traits.uses(class, ...)
  local list = {...}
  if #list == 0 then error("uses: no traits given", 2) end

  -- Two traits that define the same method are a mistake, unless the class
  -- defines it too (that is how a class says which one it means).
  local owner = {}
  for i, trait in ipairs(list) do
    if type(trait) ~= "table" then error("uses: argument " .. (i + 1) .. " is not a trait", 2) end
    for name in pairs(trait) do
      if type(name) == "string" and name:sub(1, 2) ~= "__" and rawget(class, name) == nil then
        if owner[name] and owner[name] ~= trait then
          error("uses: two traits define '" .. name .. "'; define it in the class to choose", 2)
        end
        owner[name] = trait
      end
    end
  end

  local meta = getmetatable(class)
  local parent = meta and meta.__index
  if #list == 1 and not parent then
    setmetatable(class, {__index = list[1]}) -- the plain table path
    return class
  end
  setmetatable(class, {__index = function(_, name)
    for _, trait in ipairs(list) do
      local v = trait[name]
      if v ~= nil then return v end
    end
    if type(parent) == "function" then return parent(class, name) end
    if parent then return parent[name] end
  end})
  return class
end

return Traits
