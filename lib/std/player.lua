-- A connected player.
local Player = {}

-- A character being played. The name is the character's unique lower-case name;
-- the role comes from the account record (std/accounts.lua).
function Player:setup(id, name, role)
  self.id, self.char_name, self.role = id, name, role
end

function Player:name() return self.char_name end

function Player:tell(text) send(self.id, text) end

-- A call_out target (see /later in master.lua).
function Player:ding() self:tell("Ding!\n") end

-- Persistence demo. The key is "player/<name>"; master.lua only lets this file
-- touch keys under "player/" (valid_save / valid_restore). Names are unique
-- (std/accounts.lua), so two characters never share a key.
function Player:key() return "player/" .. self:name() end

function Player:save() save_object(self:key(), {note = self.note}) end

function Player:recall() restore_object(self:key(), self, "recalled") end

-- "/saved": list_objects calls listed() later, with every saved player key.
function Player:saved() list_objects("player/", self, "listed") end

function Player:listed(prefix, keys, err)
  if err then return self:tell("Could not list: " .. escape(err) .. "\n") end
  self:tell(#keys .. " saved under " .. prefix .. ": " .. escape(table.concat(keys, ", ")) .. "\n")
end

-- restore_object calls this later, as its own apply.
function Player:recalled(key, data, err)
  if err then return self:tell("Could not load: " .. escape(err) .. "\n") end
  if not data then return self:tell("Nothing saved yet.\n") end
  self.note = data.note
  self:tell("Your note: " .. escape(data.note or "") .. "\n")
end

return Player
