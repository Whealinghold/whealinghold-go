-- inventory: what you carry. Only alone: "i think so" is chat.
local Command = inherit("lode/cmds/command")
local Inventory = setmetatable({}, { __index = Command })
Inventory.aliases = { "i", "inv" }

function Inventory:accepts(_, rest) return rest == "" end

function Inventory:run(who)
  local names = {}
  for _, o in ipairs(all_inventory(who)) do names[#names + 1] = escape(o:short()) end
  who:show(#names == 0 and "You are carrying nothing.\n"
    or ("You are carrying: " .. table.concat(names, ", ") .. ".\n"))
end

return Inventory
