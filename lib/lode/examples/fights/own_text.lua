-- A fight that breaks the reader rules on purpose, to show what the kit says. It tells a fighter its own
-- text, which is not one ordered, budgeted message (R63). Use lode/examples/fights/duel as the model.
local Enc = inherit("lode/std/encounter")
local Own = setmetatable({}, { __index = Enc })

function Own:act(f, action)
  f:tell("You hit.")
end

return Own
