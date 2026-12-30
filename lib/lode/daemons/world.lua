-- The world service: one blueprint, made by the master. It owns the "world/" save keys, the
-- floor save policy, the set of live item ids and the start-up sequence
-- (doc/contracts/object-model.md, "Persistence and rebuild").
--
-- Rooms and players call it through find_object("lode/daemons/world"). Every key is built from
-- object_path(room), never from an argument, so a builder cannot make it write elsewhere.
local World = {}

World.CAP = 200       -- persisted items per room, and carried per player
local DEPTH = 4       -- nesting of saved items
local LOST = 50       -- unrebuildable nodes kept per container
local FLUSH = 10      -- seconds a change waits before it is saved
local COOLDOWN = 30   -- seconds a failed room load is remembered
local KEY = "world/room/"

function World:create()
  self.dirty = {}   -- room -> true
  self.fails = {}   -- path -> {err, retry}
  self.uids = {} -- item id -> item (strong: gopher-lua has no weak tables; wipe() removes entries)
end

-- Load the start room and the preload list. A broken room is logged; boot goes on.
function World:boot()
  local cfg = load_object("lode/util/config").get("world")
  self.start = cfg.start
  local list = { cfg.start }
  for _, p in ipairs(cfg.preload or {}) do list[#list + 1] = p end
  for _, path in ipairs(list) do self:room(path) end
end

-- The room at path, or nil and an error. A failed load is remembered for 30 seconds.
function World:room(path)
  local f = self.fails[path]
  if f and time() < f.retry then return nil, f.err end
  local ok, r = pcall(get_object, path)
  if ok and type(r) == "table" and r.is_room then
    self.fails[path] = nil
    return r
  end
  local err = ok and "not a room" or tostring(r)
  self.fails[path] = { err = err, retry = time() + COOLDOWN }
  log("world: room " .. path .. ": " .. err)
  return nil, err
end

-- Where to put a player whose saved room is `path`: that room, else start, else the void.
function World:place_for(path)
  local r = path and self:room(path)
  if r then return r end
  if path then log("world: " .. path .. " is gone, using the start room") end
  return self:room(self.start) or get_object("lode/std/void")
end

function World:persistable(path)
  return #path <= 110 and path:match("^[a-z0-9_/%-]+$") ~= nil
end

-- How many persistent items `box` holds (all depths).
function World:count(box)
  local n = 0
  for _, o in ipairs(all_inventory(box)) do
    if o.persist and not o.spawned then n = n + 1 + self:count(o) end
  end
  return n
end

-- Join two node lists (either may be nil).
function World:join(a, b)
  local out = {}
  for _, l in ipairs({ type(a) == "table" and a or {}, type(b) == "table" and b or {} }) do
    for _, n in ipairs(l) do out[#out + 1] = n end
  end
  return out
end

------------------------------------------------------------------------------
-- Nodes: {p = program, u = id, s = state, c = children, w = slot ids (worn; living holders only)}

local SLOT_ID = "^[a-z][a-z0-9_]*$"

-- A copy of a saved or live `worn` list if it is a valid list of at most 512 slot ids (the wearer's MAX_WORN), else nil.
local function slot_list(w)
  if type(w) ~= "table" or #w == 0 or #w > 512 then return nil end
  local out = {}
  for i = 1, #w do
    if type(w[i]) ~= "string" or not w[i]:match(SLOT_ID) then return nil end
    out[i] = w[i]
  end
  return out
end

-- The saved form of what `box` holds now. Whatever no longer exists is simply absent.
function World:pack(box, depth)
  depth = depth or 1
  local out = {}
  for _, o in ipairs(all_inventory(box)) do
    if o.persist == true and not o.spawned then
      if depth > DEPTH then
        log("world: " .. object_name(o) .. " is nested too deep and is not saved")
      else
        local u = o.uid
        if not u then u = random_secret(8); o.uid = u end
        self.uids[u] = o
        local node = { p = object_path(o), u = u, c = self:pack(o, depth + 1) }
        if o.save_state then
          local ok, s = pcall(o.save_state, o)
          if ok then node.s = s else log("world: save_state failed in " .. object_name(o) .. ": " .. tostring(s)) end
        end
        local w = box.is_living and o.worn ~= nil and slot_list(o.worn)
        if w then
          node.w = w
        elseif box.is_living and o.worn ~= nil then
          log("world: dropped the worn list of " .. object_name(o) .. " (not a list of 1 to 512 valid slot ids)")
        end
        out[#out + 1] = node
      end
    end
  end
  return out
end

-- Destruct an item and all it holds (destruct itself moves contents out, it does not recurse),
-- and forget its id.
function World:wipe(o)
  for _, c in ipairs(all_inventory(o)) do self:wipe(c) end
  local u = o.uid
  if u and self.uids[u] == o then self.uids[u] = nil end
  destruct(o)
end

-- Make one node and put it in box. Raises with a short message; nothing is left behind.
function World:rebuild(n, box, depth)
  if type(n) ~= "table" or type(n.p) ~= "string" or type(n.u) ~= "string" then error("malformed node", 0) end
  if depth > DEPTH then error("nested too deep", 0) end
  if not has_program(n.p) then error("program is gone: " .. n.p, 0) end
  if objectp(self.uids[n.u]) then error("already exists: " .. n.u, 0) end
  local o = clone_object(n.p)
  local ok, err = pcall(function()
    if o.persist ~= true then error("not a persistent item", 0) end
    if n.s ~= nil and o.load_state then o:load_state(n.s) end
    if n.w ~= nil and box.is_living then
      o.worn = slot_list(n.w) -- wearing re-checks the ids against the body
      if not o.worn then log("world: ignored a bad worn list on " .. n.p) end
    end
    if type(n.c) == "table" then
      for _, c in ipairs(n.c) do self:rebuild(c, o, depth + 1) end
    end
    o.uid = n.u
    local moved, why = move_object(o, box)
    if not moved then error("cannot place: " .. tostring(why), 0) end
  end)
  if not ok then
    self:wipe(o)
    error(tostring(err), 0)
  end
  self.uids[n.u] = o
end

-- Rebuild every node into box. Returns the nodes that failed: the caller keeps them and
-- writes them back, so a failed rebuild never deletes data.
function World:unpack(nodes, box, depth)
  local lost = {}
  if type(nodes) ~= "table" then return lost end
  for _, n in ipairs(nodes) do
    local ok, err = pcall(self.rebuild, self, n, box, depth or 1)
    if not ok then
      log("world: kept a node that could not be rebuilt in " .. object_name(box) .. ": " .. tostring(err))
      if #lost < LOST then lost[#lost + 1] = n end
    end
  end
  return lost
end

------------------------------------------------------------------------------
-- Room floors

function World:restore_room(room)
  restore_object(KEY .. object_path(room), room, "floor_restored")
end

-- Write the floor now. A no-op until the room's restore finished.
function World:save_room(room)
  if not objectp(room) or not room.ready or room.no_persist then return end
  local path = object_path(room)
  if not self:persistable(path) then return end
  local ok, err = pcall(save_object, KEY .. path, { v = 1, items = self:pack(room), lost = room.lost })
  if not ok then log("world: could not save " .. path .. ": " .. tostring(err)) end
end

-- Save soon (debounced), not on every move.
function World:mark_dirty(room)
  self.dirty[room] = true
  if not self.timer then self.timer = call_out(self, "flush", FLUSH) end
end

function World:flush()
  self.timer = nil
  local d = self.dirty
  self.dirty = {}
  for room in pairs(d) do self:save_room(room) end
end

-- The driver could not write a key. Try that floor again after the debounce.
function World:save_failed(key)
  local path = key:match("^world/room/(.+)$")
  local room = path and find_object(path)
  if room then self:mark_dirty(room) end
end

return World
