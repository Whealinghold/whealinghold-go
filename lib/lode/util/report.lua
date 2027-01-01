-- The round report of a fight (doc/lib/report.md, PRD U8: R63 to R66, R71, R72). An author adds events;
-- the kit orders them, cuts them to a word budget, wraps them for the client and sends them in one tell.
--   local r = Report.new{ round = 5, secs = 6 }
--   r:add{ fmt = "%s hits you.", args = { name }, about = victim, prio = 8 }
--   r:send(listener)
-- fmt is trusted lib text; args are escaped here, so player text can never inject {reader}.
-- shortcut: a word is a run of non-blank characters, so accented or CJK text counts roughly; upgrade when a
-- game writes reports in a language that does not put blanks between words.
local Config = load_object("lode/util/config")
local Text = load_object("lode/util/text")
local Prefs = load_object("lode/util/prefs")

local Report = {}
Report.__index = Report

local HEADER_WORDS = 2 -- "Round N."
local TAIL_WORDS = 3 -- "N more events." / "1 more event."
local MAX_EVENTS = 200 -- a report holds this many; the rest are counted as left out
local FLOOR = 12 -- PRD R65: no report has a smaller budget, whatever a game's config says
local TIMERS = { "%d+%s*seconds?%s+left", "%d+%s*seconds?%s+remain", "in%s+%d+%s*seconds?", "countdown",
  "time%s+left", "time%s+remaining", "%d+%s*seconds?%s+are%s+left", "ends%s+very%s+soon" } -- what a listener cannot use (R65, R69)

-- The text a client shows: the half it does not see is dropped, the other loses its tag. "{{" is kept whole.
local function half(s, reader)
  s = s:gsub("{{", "\1")
  if reader then
    s = s:gsub("{visual}.-{/visual}", ""):gsub("{reader}(.-){/reader}", "%1")
  else
    s = s:gsub("{reader}.-{/reader}", ""):gsub("{visual}(.-){/visual}", "%1")
  end
  return (s:gsub("\1", "{{"))
end

-- What a listener hears: the shown half without its tags.
local function spoken(s, reader)
  s = half(s, reader):gsub("{{", "\1")
  s = s:gsub("%b{}", "")
  return (s:gsub("\1", "{"))
end

local function words(s, reader)
  local n = 0
  for _ in spoken(s, reader):gmatch("%S+") do n = n + 1 end
  return n
end

local function length_of(who)
  if objectp(who) and who.is_player then return Prefs.get(who, "report_length") end
  return "normal"
end

-- The word budget of a report of `secs` seconds for `who` (R65). The floor is never scaled.
function Report.budget(secs, who)
  local c = Config.get("report")
  local scale = c.scale[length_of(who)] or 1
  return math.max(FLOOR, c.floor_words, math.ceil(c.words_per_second * scale * secs))
end

function Report.new(o)
  if type(o) ~= "table" or type(o.round) ~= "number" or type(o.secs) ~= "number" then
    error("Report.new needs round and secs, both numbers", 2)
  end
  return setmetatable({ round = o.round, secs = o.secs, events = {}, over = 0 }, Report)
end

local function bad(e, rule) error("report event " .. string.format("%q", tostring(e.fmt)) .. ": " .. rule, 3) end

-- The rule an event breaks (S62), or nil when it could be heard well.
local function problem(e, text)
  if text:find("\n", 1, true) then return "a sentence has no newline: one event is one line" end
  if math.min(words(text, true), words(text, false)) == 0 then return "a sentence needs words" end
  local low = text:lower()
  for _, p in ipairs(TIMERS) do
    if low:find(p) then return "no timer or countdown in a report (R65)" end
  end
  local hint = Config.get("report").hint
  hint = type(hint) == "string" and hint or ""
  local most = math.max(FLOOR, Config.get("report").floor_words) - HEADER_WORDS - TAIL_WORDS
    - math.max(words(hint, true), words(hint, false)) -- the tail carries the hint, so a lone event must still fit
  if math.max(words(text, true), words(text, false)) > most then
    return "too long: at most " .. most .. " words, or it can never be shown whole"
  end
  for _, k in ipairs({ "prio", "row", "near" }) do
    if e[k] ~= nil and type(e[k]) ~= "number" then return k .. " must be a number" end
  end
end

-- Add one event. Raises an error that names the rule when the event could not be heard well (S62).
function Report:add(e)
  if type(e) ~= "table" or type(e.fmt) ~= "string" then error("report event needs fmt, one short sentence", 2) end
  local args = {}
  for i = 1, #(e.args or {}) do
    local a = e.args[i]
    args[i] = type(a) == "number" and a or escape(tostring(a)) -- player text never reaches the tags
  end
  local text = string.format(e.fmt, unpack(args))
  local rule = problem(e, text)
  if rule then bad(e, rule) end
  if #self.events >= MAX_EVENTS then self.over = self.over + 1 return end
  self.events[#self.events + 1] = { text = text, about = e.about, prio = e.prio or 5, group = tostring(e.group or ""),
    row = e.row or 0, near = e.near or 0, seq = #self.events + 1 }
end

local function concerns(about, listener)
  if about == nil or listener == nil then return false end
  if objectp(about) then return about == listener end
  if type(about) ~= "table" then return false end
  for _, f in ipairs(about) do
    if f == listener then return true end
  end
  return false
end

-- The events in report order (R64): the listener's first, then group, row, nearest, as added.
local function ordered(self, listener)
  local mine, rest = {}, {}
  for _, e in ipairs(self.events) do
    if concerns(e.about, listener) then mine[#mine + 1] = e else rest[#rest + 1] = e end
  end
  table.sort(rest, function(a, b)
    if a.group ~= b.group then return a.group < b.group end
    if a.row ~= b.row then return a.row < b.row end
    if a.near ~= b.near then return a.near < b.near end
    return a.seq < b.seq
  end)
  local out = {}
  for _, e in ipairs(mine) do out[#out + 1] = { e = e, mine = true } end
  for _, e in ipairs(rest) do out[#out + 1] = { e = e, mine = false } end
  for i, it in ipairs(out) do it.pos = i end
  return out
end

-- Keep the events that fit in `left` words: the listener's first, then by priority, then in order.
-- The first that does not fit ends the list. Answers how many were kept.
local function keep_best(items, left)
  local rank, kept = {}, 0
  for i, it in ipairs(items) do rank[i] = it end
  table.sort(rank, function(a, b)
    if a.mine ~= b.mine then return a.mine end
    if a.e.prio ~= b.e.prio then return a.e.prio > b.e.prio end
    return a.pos < b.pos
  end)
  for _, it in ipairs(rank) do
    if it.w > left then break end -- the first that does not fit ends the list: a short event never jumps ahead
    left = left - it.w
    it.keep = true
    kept = kept + 1
  end
  return kept
end

-- The kept events as wrapped text: one line to a fact on a narrow client, and the "more events" tail.
local function render(items, header, cut, hint, o, reader, width)
  local lines = { header }
  for _, it in ipairs(items) do
    if it.keep then lines[#lines + 1] = half(it.e.text, reader) end
  end
  if cut > 0 then
    local tail = string.format(cut == 1 and "%d more event." or "%d more events.", cut)
    lines[#lines + 1] = (hint ~= "" and not o.full) and (tail .. " " .. hint) or tail
  end
  local text
  if width and width < 60 then
    text = table.concat(lines, "\n")
  else
    text = header .. "\n" .. table.concat(lines, " ", 2)
  end
  return Text.wrap(text, width)
end

-- The report for `listener` as text. o.reader: the listener hears {reader} text; o.width: the client's
-- columns (under 60, one fact to a line; R71). o.full: every event, no budget cut (R66, the report command).
-- Answers the text and how many events were left out.
function Report:text(listener, o)
  o = o or {}
  local reader, width = o.reader == true, tonumber(o.width)
  if width and width < 1 then width = nil end -- 0 is what a client that sent no size reports (as Text.wrap)
  local c = Config.get("report")
  local budget = Report.budget(self.secs, listener)
  local header = string.format("Round %d.", self.round)
  local items = ordered(self, listener)
  local total, sum = #items + self.over, 0
  for _, it in ipairs(items) do
    it.w = words(it.e.text, reader)
    sum = sum + it.w
  end
  local cut = 0
  if total == 0 then
    return Text.wrap(header .. " No actions.", width), 0 -- one short line, unless the client is very narrow (S90)
  end
  local hint = type(c.hint) == "string" and c.hint or ""
  if o.full or (self.over == 0 and HEADER_WORDS + sum <= budget) then
    for _, it in ipairs(items) do it.keep = true end
    cut = self.over -- only the events past MAX_EVENTS are ever left out of a full text
  else
    cut = total - keep_best(items, budget - HEADER_WORDS - TAIL_WORDS - words(hint, reader))
  end
  return render(items, header, cut, hint, o, reader, width), cut
end

-- Send the report to a fighter in one tell (R63). A player gets its own width and reader mode.
-- Answers the text sent and the full text (the same when nothing was cut), for the last and report commands.
function Report:send(f)
  if not (objectp(f) and f.tell) then return end
  local o = {}
  if f.is_player and f.id ~= nil then
    local ok, r = pcall(get_option, f.id, "reader")
    o.reader = ok and r == "on"
    local okw, w = pcall(get_option, f.id, "width")
    o.width = okw and tonumber(w) or nil
  end
  local sent, cut = self:text(f, o)
  if Report.sink then Report.sink(f, "report") end -- nil in a game: the reader test kit sets it (doc/lib/report.md)
  f:tell(sent .. "\n")
  if cut == 0 then return sent, sent end
  o.full = true
  return sent, (self:text(f, o))
end

-- Problems in a report text: a list of strings, empty when it is fine. For an author's tests.
function Report.check(text, secs, who, width)
  local bads = {}
  local first = text:match("^[^\n]*")
  if not first:match("^Round %d+%.") then bads[#bads + 1] = 'the first line is not "Round N."' end
  local budget = Report.budget(secs, who)
  local n = words(text, true)
  if n > budget and words(text, false) > budget then bads[#bads + 1] = "over the word budget of " .. budget end
  local low = text:lower()
  for _, p in ipairs(TIMERS) do
    if low:find(p) then bads[#bads + 1] = "timer or countdown text" break end
  end
  if text:find("{visual}", 1, true) and not text:find("{reader}", 1, true) then
    bads[#bads + 1] = "a {visual} part with no {reader} twin"
  end
  if width then
    for line in (text .. "\n"):gmatch("(.-)\n") do
      if Text.width_of(line) > width and line:find("%s") then bads[#bads + 1] = "a line wider than " .. width break end
    end
  end
  return bads
end

return Report
