-- /brief on|off: travel shows only the room title; look is always full. A preference
-- (lode/util/prefs.lua), so /pref brief works too.
local Command = inherit("lode/cmds/command")
local Brief = setmetatable({}, { __index = Command })
Brief.slash = true

function Brief:run(who, w)
  local Prefs = load_object("lode/util/prefs")
  w = w:lower()
  if w == "on" or w == "off" then
    Prefs.set(who, "brief", w)
    return who:show(w == "on" and "Brief mode on. Moving shows only the room name and exits. Use look for the full room.\n"
      or "Brief mode off.\n")
  end
  who:show("Brief mode is " .. (Prefs.get(who, "brief") and "on" or "off") .. ". Use /brief on or /brief off.\n")
end

return Brief
