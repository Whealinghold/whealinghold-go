-- Modal input: ask a player something, and take their next line as the answer instead of a
-- command (doc/lib/modal.md). Handlers nest, so a menu can open another menu.
--   local Modal = load_object("lode/util/modal")
--   Modal.push(player, self, "answer", {any = "state"})   -- the next line goes to self:answer
--   function Thing:answer(player, line, state) ... return true end -- true: keep asking
-- The handler is called as obj:method(player, line, state). Unless it returns true it is done
-- and the modal ends, so a handler that forgets to clean up cannot trap a player. A handler that
-- fails, or whose object was destructed, ends the modal too. /quit always works.
-- Most code uses lode/util/menu.lua, not this.
--
-- The stacks are file locals on purpose: an `update` of this file drops them, which frees every
-- player from a pending question (the safe way to fail). They are weak, so a left player is
-- forgotten.
local Modal = {}

local MAX_DEPTH = 8
local stacks = setmetatable({}, { __mode = "k" })

-- Make obj:method(player, line, state) take player's next line. obj is a live object or a loaded
-- program (load_object); method is a name, looked up when the line arrives so a reload counts.
function Modal.push(player, obj, method, state)
  if not objectp(player) then error("modal: not a player", 2) end
  if type(obj) ~= "table" or type(method) ~= "string" or type(obj[method]) ~= "function" then
    error("modal: no such method " .. tostring(method), 2)
  end
  local stack = stacks[player]
  if not stack then stack = {}; stacks[player] = stack end
  if #stack >= MAX_DEPTH then error("modal: too many nested questions", 2) end
  stack[#stack + 1] = { obj = obj, method = method, state = state, live = objectp(obj) }
end

function Modal.depth(player) return stacks[player] and #stacks[player] or 0 end

-- End the newest question.
function Modal.pop(player)
  local stack = stacks[player]
  if stack and #stack > 0 then stack[#stack] = nil end
end

-- End every question.
function Modal.clear(player) stacks[player] = nil end

local function remove(stack, entry)
  for i = #stack, 1, -1 do
    if stack[i] == entry then table.remove(stack, i); return end
  end
end

-- The master offers every line here first. True if a question took it.
function Modal.input(player, line)
  local stack = stacks[player]
  local top = stack and stack[#stack]
  if not top then return false end
  local fn = top.obj[top.method]
  if type(fn) ~= "function" or (top.live and not objectp(top.obj)) then
    remove(stack, top) -- the asker is gone: do not trap the player; the line is a command
    return false
  end
  local ok, keep = pcall(fn, top.obj, player, line, top.state)
  if not ok then
    log("modal: " .. object_name(player) .. ": " .. tostring(keep))
    remove(stack, top)
    pcall(send, player.id, "Something went wrong, so that question was cancelled.\n")
    return true
  end
  if keep ~= true then remove(stack, top) end
  return true
end

return Modal
