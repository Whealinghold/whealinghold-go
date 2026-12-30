-- Text helpers for screen readers and narrow terminals (doc/lib/conventions.md).
--   local Text = load_object("lode/util/text")
--   send(id, Text.wrap_for(id, long_text))            -- wrap to the client's NAWS width
--   Text.pair("HP", 20, 30)                           -- {visual}HP 20/30{/visual}{reader}HP 20 of 30{/reader}
local Text = {}

-- Number of characters the player sees: markup tags count for nothing and "{{" is one "{".
-- shortcut: counts UTF-8 characters, not terminal cells, so wide (CJK) glyphs run over.
local function width_of(s)
  s = s:gsub("{{", "\1"):gsub("%b{}", "")
  return #(s:gsub("[\128-\191]", ""))
end
Text.width_of = width_of

-- Wrap text to at most `width` visible characters per line. Tags stay whole and never
-- count, "\n" starts a new line, a line's leading spaces repeat on its wrapped lines, and
-- spacing inside a line (columns, double spaces, tabs) is kept; it is dropped only at a break.
-- A word longer than the width stays on a line of its own (it is not cut). width < 1
-- (no NAWS) returns the text unchanged.
function Text.wrap(text, width)
  if type(width) ~= "number" or width < 1 then return text end
  local out = {}
  for line in (text .. "\n"):gmatch("(.-)\n") do
    local indent = line:match("^ *")
    local cur, curw = indent, #indent
    local started, first = false, true
    for gap, word in line:gmatch("(%s*)(%S+)") do
      local w = width_of(word)
      if first then gap, first = line:match("^%s*"):sub(#indent + 1), false end
      if started and curw + #gap + w > width then
        out[#out + 1] = cur
        cur, curw, started, gap = indent, #indent, false, ""
      end
      if started then cur, curw = cur .. gap .. word, curw + #gap + w
      else cur, curw, started = cur .. gap .. word, curw + #gap + w, true end
    end
    if started then cur = cur .. line:match("%s*$") end
    out[#out + 1] = cur
  end
  return table.concat(out, "\n")
end

-- Wrap for client id. The hidden half of {visual}/{reader} is removed first, so it does not
-- count toward the width. A client without a size is left alone.
function Text.wrap_for(id, text)
  local w = tonumber(get_option(id, "width")) or 0
  local reader = get_option(id, "reader") == "on"
  if reader then text = text:gsub("{visual}.-{/visual}", "")
  else text = text:gsub("{reader}.-{/reader}", "") end
  return Text.wrap(text, w)
end

-- "a", "a and b", "a, b and c": a spoken list.
function Text.list(words)
  if #words < 2 then return words[1] or "" end
  return table.concat(words, ", ", 1, #words - 1) .. " and " .. words[#words]
end

-- "20 of 30": what a reader says for a pair of numbers.
function Text.of(cur, max) return cur .. " of " .. max end

-- A labelled pair with both forms: "HP 20/30" on screen, "HP 20 of 30" spoken.
-- label is trusted lib text, not player text.
function Text.pair(label, cur, max)
  return "{visual}" .. label .. " " .. cur .. "/" .. max .. "{/visual}"
    .. "{reader}" .. label .. " " .. Text.of(cur, max) .. "{/reader}"
end

return Text
