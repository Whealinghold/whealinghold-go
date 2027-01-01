-- /pace [seconds|off]: read or set the shortest round you want in a fight (R101). A preference
-- ("pace", lode/master.lua), so /pref pace works too. Spoken text: short, no names, no countdown.
local Command = inherit("lode/cmds/command")
local Pace = setmetatable({}, { __index = Command })
Pace.slash = true

local USAGE = "Use /pace, /pace <seconds from 0 to 20> or /pace off.\n"

local function secs(n) return string.format("%g", n) .. (n == 1 and " second" or " seconds") end

function Pace:run(who, w)
  local Prefs = load_object("lode/util/prefs")
  w = w:lower():match("^%s*(.-)%s*$")
  local fight = find_object("lode/daemons/encounters"):of(who)
  local set
  if w == "off" or w == "none" then set = 0
  elseif w ~= "" then
    if not w:match("^%d+$") then return who:show(USAGE) end -- whole numbers only: no 7.5, -1 or 0x10
    set = tonumber(w)
  end
  if set and not load_object("lode/std/encounter").set_pace(who, set) then return who:show(USAGE) end
  local mine = Prefs.get(who, "pace")
  local out
  if set then
    out = mine > 0 and ("Pace set to " .. secs(mine) .. ".\n") or "Pace cleared.\n"
    if fight then out = out .. "It takes effect from the next round.\n" end
  else
    out = mine > 0 and ("Your pace is " .. secs(mine) .. ".\n") or "You have no pace.\n"
    if fight then
      out = out .. (fight.floor > 0 and ("In this fight, rounds last at least " .. secs(fight.floor) .. ".\n")
        or "In this fight, rounds have no minimum length.\n")
    end
  end
  who:show(out)
end

return Pace
