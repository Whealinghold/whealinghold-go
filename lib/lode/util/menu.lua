-- "Pick an option": show a numbered list, and take the player's next line as the choice
-- (doc/lib/modal.md).
--   local Menu = load_object("lode/util/menu")
--   Menu.pick(player, {
--     title = "Your characters",
--     options = {{key = "hagrat", label = "hagrat (site owner)", value = 1}, ...},
--   }, self, "chosen")
--   function Thing:chosen(player, option, line) ... end   -- option is nil if they cancelled
-- The player answers with a number, a key, or the start of a key. `?` shows the list again, and
-- `q` or `cancel` cancels. Labels are plain text and are escaped for you.
local Modal = load_object("lode/util/modal")
local Box = load_object("lode/util/box")
local Menu = {}

local MAX_OPTIONS = 50
local DEFAULT_PROMPT = "Type a number or name, or 'q' to cancel:"

local function listing(state)
  local lines = {}
  for i, o in ipairs(state.options) do lines[i] = i .. ". " .. escape(o.label) end
  return Box.draw_for(state.id, table.concat(lines, "\n"), { title = state.title })
end

local function ask(state) prompt(state.id, escape(state.prompt) .. " ") end

local function show(state)
  send(state.id, listing(state))
  ask(state)
end

-- The option the player meant: a number, a key, or a key prefix that fits one option only.
local function find(options, word)
  local n = tonumber(word)
  if n and n == math.floor(n) then return options[n] end
  local found
  for _, o in ipairs(options) do
    local key = o.key:lower()
    if key == word then return o end
    if key:sub(1, #word) == word then
      if found then return nil end -- two options start this way
      found = o
    end
  end
  return found
end

-- Called by the modal stack with the player's next line. Not for other code.
function Menu:answer(player, line, state)
  if state.live and not objectp(state.target) then return end -- the asker is gone: just end
  local word = line:lower():match("^%s*(.-)%s*$")
  if word == "q" or word == "cancel" then
    state.target[state.method](state.target, player, nil, line)
    return
  end
  if word == "" or word == "?" or word == "h" or word == "help" then
    show(state)
    return true
  end
  local option = find(state.options, word)
  if not option then
    send(state.id, "No such choice.\n")
    ask(state)
    return true
  end
  state.target[state.method](state.target, player, option, line)
end

-- Ask `player` to pick one of opts.options. Later target:method(player, option, line) runs with
-- the chosen option (the table you gave), or option = nil if the player cancelled. Returns true.
--   opts.options: 1 to 50 tables {key = "short name", label = "what is shown", value = anything}
--   opts.title:   shown on the box (plain text)
--   opts.prompt:  the question after the list (plain text)
-- Errors: bad arguments. The key "q" and the word "cancel" cannot be used, as they cancel.
function Menu.pick(player, opts, target, method)
  if type(opts) ~= "table" or type(opts.options) ~= "table" then error("menu: options is required", 2) end
  local n = #opts.options
  if n < 1 or n > MAX_OPTIONS then error("menu: give 1 to " .. MAX_OPTIONS .. " options", 2) end
  if type(target) ~= "table" or type(method) ~= "string" or type(target[method]) ~= "function" then
    error("menu: no such method " .. tostring(method), 2)
  end
  local options = {}
  for i, o in ipairs(opts.options) do
    local key = type(o) == "table" and o.key
    if type(key) ~= "string" or key == "" or type(o.label) ~= "string"
       or key:lower() == "q" or key:lower() == "cancel" then
      error("menu: option " .. i .. " needs a key (not q or cancel) and a label", 2)
    end
    options[i] = o
  end
  local state = {
    id = player.id, options = options, title = opts.title,
    prompt = opts.prompt or DEFAULT_PROMPT, target = target, method = method, live = objectp(target),
  }
  Modal.push(player, Menu, "answer", state)
  show(state)
  return true
end

return Menu
