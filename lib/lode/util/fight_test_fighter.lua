-- A fighter that only listens, for the reader test kit (lode/util/fight_test_kit.lua, doc/lib/report.md).
-- It is a player to the fight (so widths and reader mode are read), and keeps every message it is sent.
local F = {}

function F:name() return self.label or "Fighter" end

-- src is set by the kit's sink just before a message from the report builder or the clock's notices.
function F:tell(text)
  local log = self.kit_log
  if log then log[#log + 1] = { fighter = self.label, text = text, src = self.src } end
  self.src = nil
end
F.show = F.tell

return F
