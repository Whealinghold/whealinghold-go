-- Player text with :shortcodes: (doc/lib/emoji.md).
--   local Emoji = load_object("lode/util/emoji")
--   self:say(p:name() .. ": " .. Emoji.expand(line) .. "\n")
local Emoji = {}

-- Escape first, then turn each :name: into {emoji:name}. A name starts with a letter, so times like 12:30:45 are left alone. Only [a-z0-9_] reaches a tag, so
-- player text cannot carry {red} or {reader}. An unknown name is shown as ":name:" by the driver.
function Emoji.expand(text)
  return (escape(text):gsub(":([a-z][a-z0-9_]*):", function(n)
    if #n <= 24 then return "{emoji:" .. n .. "}" end
  end))
end

return Emoji
