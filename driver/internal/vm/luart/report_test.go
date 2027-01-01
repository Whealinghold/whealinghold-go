package luart

import (
	"regexp"
	"strings"
	"testing"
)

// The round report kit (lode/util/report.lua, doc/lib/report.md, doc/prd/tactical-combat.md U8).

const repFighter = `local F = {}
function F:tell(s) self.got = self.got or {} self.got[#self.got + 1] = s end
function F:name() return "p" .. tostring(self.id) end
return F`

const repPre = `R = load_object("lode/util/report")
local function ev(t, f) t.fmt = t.fmt or "x" return t end
function RP(secs, round) return R.new{ round = round or 5, secs = secs or 6 } end
function W(n, name) return name .. string.rep(" w", n - 1) .. "." end -- a sentence of n words
function TRY(fn, ...) local ok, e = pcall(fn, ...) return ok and "ok" or tostring(e) end
`

func repHost(t *testing.T, cfg string) *timeHost {
	t.Helper()
	files := map[string]string{"areas/t/rfighter.lua": repFighter, "areas/t/enc.lua": encClass}
	if cfg == "" {
		cfg = `return { hint = "" }` // the kit tests below count words with no hint in the tail
	}
	files["game/config/report.lua"] = cfg
	h := newTime(t, files, nil, nil)
	h.ev(repPre + " return 1")
	return h
}

func (h *timeHost) repWant(src, want string) {
	h.t.Helper()
	h.want(src, want)
}

func TestReportBudget(t *testing.T) { // S55, R65, Q16
	h := repHost(t, "")
	h.repWant(`return R.budget(2) .. "," .. R.budget(6) .. "," .. R.budget(10) .. "," .. R.budget(0)`, "12,18,30,12")
	// the setting scales the rate, never the floor
	h.ev(`P = clone_object("areas/t/rfighter") P.id = 1 P.is_player = true
	  Prefs = load_object("lode/util/prefs") return 1`)
	h.repWant(`return R.budget(10, P)`, "30")
	h.repWant(`Prefs.set(P, "report_length", "short") return R.budget(10, P) .. "," .. R.budget(2, P) .. "," .. R.budget(4, P)`, "15,12,12")
	h.repWant(`Prefs.set(P, "report_length", "long") return R.budget(10, P) .. "," .. R.budget(1, P) .. "," .. R.budget(3, P)`, "60,12,18")
	h.repWant(`local n = clone_object("areas/t/rfighter") return R.budget(10, n)`, "30") // not a player: normal
	// a longer round gives a longer report, and neither is under 12 words
	h.repWant(`local a, b = RP(2), RP(6)
	  for i = 1, 6 do a:add{ fmt = W(4, "e" .. i) } b:add{ fmt = W(4, "e" .. i) } end
	  local _, ca = a:text(nil, {}) local _, cb = b:text(nil, {})
	  return ca .. "," .. cb`, "5,3")
}

func TestReportFloorAndHintLimit(t *testing.T) { // R65: a config cannot lower the floor; a lone event fits beside the hint
	h := repHost(t, `return { floor_words = 3, hint = "Say report." }`)
	h.repWant(`return R.budget(0)`, "12")
	h.repWant(`local r = RP(0) r:add{ fmt = W(5, "a") } return "ok"`, "ok")
	h.repWant(`local r = RP(0) return TRY(r.add, r, { fmt = W(6, "a") }):find("too long") and "refused" or "no"`, "refused")
}

func TestReportConfig(t *testing.T) {
	h := repHost(t, `return { words_per_second = 2, floor_words = 20, scale = { short = 1, normal = 1, long = 1 }, hint = "Say report." }`)
	h.repWant(`return R.budget(2) .. "," .. R.budget(30)`, "20,60")
	h.repWant(`local r = RP(6) for i = 1, 5 do r:add{ fmt = W(5, "e" .. i) } end -- 25 words, budget 20
	  local t = r:text(nil, {}) return t`, "Round 5.\ne1 w w w w. e2 w w w w. 3 more events. Say report.") // the hint counts: 13 words are left for events
}

func TestReportOrderAndCut(t *testing.T) { // S53, S54, R64, R65, R66
	h := repHost(t, "")
	h.ev(`L = clone_object("areas/t/rfighter") L.id = 1
	  O = clone_object("areas/t/rfighter") O.id = 2 return 1`)
	// the listener's event comes first, the rest by group, row, nearest, then as added
	h.repWant(`local r = RP(20)
	  r:add{ fmt = "Goblin B moves.", group = "b", row = 1, near = 1 }
	  r:add{ fmt = "Goblin A2 moves.", group = "a", row = 2, near = 1 }
	  r:add{ fmt = "Goblin A1 moves.", group = "a", row = 1, near = 3 }
	  r:add{ fmt = "Goblin A3 moves.", group = "a", row = 1, near = 2 }
	  r:add{ fmt = "Goblin A4 moves.", group = "a", row = 1, near = 2 }
	  r:add{ fmt = "A goblin hits you.", about = { O, L } }
	  return (r:text(L, {}))`,
		"Round 5.\nA goblin hits you. Goblin A3 moves. Goblin A4 moves. Goblin A1 moves. Goblin A2 moves. Goblin B moves.")
	h.repWant(`local r = RP() r:add{ fmt = "It hits him.", about = O } r:add{ fmt = "You win.", about = L }
	  return (r:text(L, {}))`, "Round 5.\nYou win. It hits him.")
	// cut by priority, and kept in report order; the tail counts what was left out
	h.repWant(`local r = RP() local p = { 5, 9, 1, 9, 5 }
	  for i = 1, 5 do r:add{ fmt = W(4, "e" .. i), prio = p[i] } end
	  return (r:text(nil, {}))`, "Round 5.\ne1 w w w. e2 w w w. e4 w w w. 2 more events.")
	// the listener's events are cut last, whatever their priority
	h.repWant(`local r = RP()
	  for i = 1, 4 do r:add{ fmt = W(4, "o" .. i), prio = 9 } end
	  r:add{ fmt = W(4, "me"), prio = 1, about = L }
	  return (r:text(L, {}))`, "Round 5.\nme w w w. o1 w w w. o2 w w w. 2 more events.")
	// it stops at the first event that does not fit: a short one never jumps ahead
	h.repWant(`local r = RP()
	  r:add{ fmt = W(7, "a"), prio = 9 } r:add{ fmt = W(7, "b"), prio = 8 }
	  r:add{ fmt = W(2, "c"), prio = 1 } r:add{ fmt = W(2, "d"), prio = 1 }
	  return (r:text(nil, {}))`, "Round 5.\na w w w w w w. 3 more events.")
	// the header counts: 16 words and the header are 18, exactly the budget
	h.repWant(`local r = RP() for i = 1, 4 do r:add{ fmt = W(4, "e" .. i) } end
	  local t, c = r:text(nil, {}) return c .. t:gsub("\n", "|")`, "0Round 5.|e1 w w w. e2 w w w. e3 w w w. e4 w w w.")
	// one word more, and the tail counts too
	h.repWant(`local r = RP() for i = 1, 4 do r:add{ fmt = W(4, "e" .. i) } end r:add{ fmt = "Z." }
	  local t, c = r:text(nil, {}) return c .. ":" .. select(2, t:gsub("e%d", ""))`, "2:3")
	h.repWant(`local r = RP() for i = 1, 3 do r:add{ fmt = W(4, "e" .. i) } end r:add{ fmt = W(5, "z") }
	  local t, c = r:text(nil, {}) return c .. t:match("[^\n]*$")`, "1e1 w w w. e2 w w w. e3 w w w. 1 more event.")
	// a report never goes over its budget, and the events over the cap are counted
	h.repWant(`local r = RP() for i = 1, 203 do r:add{ fmt = "Go." } end
	  local t, c = r:text(nil, {}) return c .. ":" .. #r.events .. ":" .. r.over`, "190:200:3")
	h.repWant(`local r = RP() return (r:text(nil, {}))`, "Round 5. No actions.") // S90 in the kit
	h.repWant(`local r = RP(6, 12) return (r:text(nil, {width = 22}))`, "Round 12. No actions.")
	h.repWant(`local r = RP(6, 12) return (r:text(nil, {width = 20}))`, "Round 12. No\nactions.") // S60: never wider than the client
}

func TestReportWidthAndReader(t *testing.T) { // R71, S60
	h := repHost(t, "")
	h.repWant(`local r = RP() r:add{ fmt = "One fact." } r:add{ fmt = "Another fact." }
	  return (r:text(nil, {width = 59}):gsub("\n", "|"))`, "Round 5.|One fact.|Another fact.")
	h.repWant(`local r = RP() r:add{ fmt = "One fact." } r:add{ fmt = "Another fact." }
	  return (r:text(nil, {width = 60}):gsub("\n", "|"))`, "Round 5.|One fact. Another fact.")
	h.repWant(`local r = RP() r:add{ fmt = "One fact." } r:add{ fmt = "Another fact." }
	  return (r:text(nil, {}):gsub("\n", "|"))`, "Round 5.|One fact. Another fact.")
	h.repWant(`local r = RP() r:add{ fmt = "One fact." } r:add{ fmt = "Another fact." }
	  return (r:text(nil, {width = 0}):gsub("\n", "|"))`, "Round 5.|One fact. Another fact.") // no NAWS: not narrow
	h.repWant(`local r = RP() r:add{ fmt = "Alpha beta gamma." } r:add{ fmt = "Delta epsilon zeta." }
	  return (r:text(nil, {width = 20}):gsub("\n", "|"))`, "Round 5.|Alpha beta gamma.|Delta epsilon zeta.")
	h.repWant(`local r = RP() r:add{ fmt = "Alpha beta gamma delta." }
	  return (r:text(nil, {width = 12}):gsub("\n", "|"))`, "Round 5.|Alpha beta|gamma delta.")
	// a reader hears the {reader} half and it is counted; a screen gets the {visual} half
	h.ev(`PAIR = "{visual}HP 5/9{/visual}{reader}HP 5 of 9{/reader} left." return 1`)
	h.repWant(`local r = RP() r:add{ fmt = PAIR } return r:text(nil, {reader = true}) .. "#" .. r:text(nil, {reader = false})`,
		"Round 5.\nHP 5 of 9 left.#Round 5.\nHP 5/9 left.")
	// 11 words in the spoken form: the reader half counts, so two of them cannot both fit
	h.repWant(`local r = RP(2) r:add{ fmt = "{visual}x{/visual}{reader}one two three four five six seven{/reader}" }
	  r:add{ fmt = "{visual}x{/visual}{reader}one two three four five six seven{/reader}" }
	  local _, c = r:text(nil, {reader = true}) local _, d = r:text(nil, {reader = false}) return c .. d`, "10")
}

func TestReportRefuses(t *testing.T) { // S62, R65, R69
	h := repHost(t, "")
	for src, rule := range map[string]string{
		`{}`:                              "needs fmt",
		`{ fmt = 5 }`:                     "needs fmt",
		`{ fmt = "" }`:                    "needs words",
		`{ fmt = "   " }`:                 "needs words",
		`{ fmt = "{visual}--{/visual}" }`: "needs words",
		`{ fmt = "One.\nTwo." }`:          "no newline",
		`{ fmt = "The door closes in 5 seconds." }`:           "no timer",
		`{ fmt = "You have 3 seconds left." }`:                "no timer",
		`{ fmt = "Countdown begins." }`:                       "no timer",
		`{ fmt = "one two three four five six seven eight" }`: "too long",
		`{ fmt = "Hits.", prio = "high" }`:                    "prio must be a number",
	} {
		got := h.ev(`return TRY(function() RP():add(` + src + `) end)`)
		if !strings.Contains(got, "report event") || !strings.Contains(got, rule) {
			t.Errorf("%s: %q, want an error with %q", src, got, rule)
		}
	}
	// exactly at the limit is fine, and a timer word that is not a countdown is fine
	h.repWant(`return TRY(function() RP():add{ fmt = "one two three four five six seven" } end)`, "ok")
	h.repWant(`return TRY(function() RP():add{ fmt = "Three goblins remaining." } end)`, "ok")
	h.repWant(`return tostring(TRY(function() R.new{ round = "x", secs = 1 } end):find("Report.new needs", 1, true) ~= nil)`, "true")
}

func TestReportEscapesArgs(t *testing.T) { // R72: the builder escapes, so a name cannot inject tags
	h := repHost(t, "")
	h.repWant(`local r = RP() r:add{ fmt = "%s hits you for %d.", args = { "{reader}x{/reader}", 4 } }
	  return (r:text(nil, {reader = false}))`, "Round 5.\n{{reader}x{{/reader} hits you for 4.")
	h.repWant(`local r = RP() r:add{ fmt = "%s hits you.", args = { "{visual}x{/visual}" } }
	  return r:text(nil, {reader = true}) == r:text(nil, {reader = false}) and "same" or "differ"`, "same")
}

func TestReportCheck(t *testing.T) { // S61: the part of the reader kit that runs today
	h := repHost(t, "")
	h.repWant(`return #R.check("Round 5.\nYou miss.", 6)`, "0")
	h.repWant(`return R.check("You miss.", 6)[1]`, `the first line is not "Round N."`)
	h.repWant(`return R.check("Round 5.\nThe door closes in 3 seconds.", 6)[1]`, "timer or countdown text")
	h.repWant(`return R.check("Round 5.\n" .. string.rep("w ", 30), 6)[1]`, "over the word budget of 18")
	h.repWant(`return R.check("Round 5.\n{visual}+--+{/visual}", 6)[1]`, "a {visual} part with no {reader} twin")
	h.repWant(`return R.check("Round 5.\nA longer line of words.", 6, nil, 12)[1]`, "a line wider than 12")
	h.repWant(`return #R.check("Round 5.\nSupercalifragilistic.", 6, nil, 12)`, "0") // one word may be too long
}

// The clock sends the report (U8): one tell to each fighter at the end of each round.
func TestEncounterReports(t *testing.T) { // S52, S90, R63
	cls := `local Base = inherit("lode/std/encounter")
local E = setmetatable({}, { __index = Base })
function E:in_melee(f) return f.melee == true end
function E:report(n) self.order = (self.order or "") .. "r" Base.report(self, n) end
function E:on_round(n) self.order = (self.order or "") .. "o" end
function E:act(f, a)
  if self.say then self:event{ fmt = "%s acts.", args = { f.id }, about = f } end
  if self.many then for i = 1, 3 do self:event{ fmt = "%s goes up now.", args = { f.id } } end end
  if self.bad then self:event{ fmt = "Closes in 4 seconds." } end
end
return E`
	h := newTime(t, map[string]string{"areas/t/rfighter.lua": repFighter, "areas/t/enc.lua": encClass, "areas/t/rep.lua": cls}, nil, nil)
	h.ev(`E = clone_object("areas/t/rep")
	  for _, id in ipairs({ "a", "b" }) do _G[id] = clone_object("areas/t/rfighter") _G[id].id = id E:add(_G[id]) end
	  E:start() return 1`)
	h.secs(6) // a round with no events still has a report
	h.want(`return table.concat(a.got, "|")`, "Round 1. No actions.\n")
	h.ev(`E.say = true return 1`)
	h.secs(6)
	// one tell holds the whole report, and it starts with the header; each hears its own event first
	h.want(`return #a.got .. ":" .. a.got[2]`, "2:Round 2.\na acts. b acts.\n")
	h.want(`return b.got[2]`, "Round 2.\nb acts. a acts.\n")
	// the round length is the one that just ended: a fight that quickens at its end reports with the old one
	h.ev(`E.say = false E.many = true a.melee = true return 1`)
	h.secs(6)
	h.want(`return E.speed .. ":" .. a.got[3]`, "fast:Round 3.\na goes up now. a goes up now. 4 more events. Type /report.\n")
	// events are cleared each round, and nothing stays for the next fight
	h.ev(`E.many = false return 1`)
	h.secs(2)
	h.want(`return a.got[5] .. tostring(E.rep)`, "Round 4. No actions.\nnil")
	h.want(`return E.order`, "rorororo") // the report comes before on_round, in every round
	// an event filed before the round (a join, on_round) takes the round number and length of the report it lands in
	h.ev(`E.rep = nil E:event{ fmt = "c waits." } E.secs = 30 E:report(9) return 1`)
	h.want(`return a.got[#a.got]`, "Round 9.\nc waits.\n")
	h.want(`return E.rep.round .. "," .. E.rep.secs`, "9,30")
	// a bad event raises in act: the fight ends as for any rule that breaks (R99)
	h.ev(`E.many = false E.bad = true return 1`)
	h.secs(2)
	h.want(`return tostring(E.running)`, "false")
	h.want(`return table.concat(a.got, ""):find("The fight is over") ~= nil and "told" or "silent"`, "told")
}

func TestEncounterReportHook(t *testing.T) { // the report is a hook a game may replace; a hook that raises ends the fight
	cls := `local Base = inherit("lode/std/encounter")
local E = setmetatable({}, { __index = Base })
function E:report(n) if self.boom then error("no report") end self.seen = (self.seen or "") .. n .. "," end
return E`
	h := newTime(t, map[string]string{"areas/t/rfighter.lua": repFighter, "areas/t/rep.lua": cls}, nil, nil)
	h.ev(`E = clone_object("areas/t/rep") a = clone_object("areas/t/rfighter") a.id = "a" E:add(a) E:start() return 1`)
	h.secs(18)
	h.want(`return E.seen .. tostring(a.got)`, "1,2,3,nil") // replaced: the default sends nothing
	h.ev(`E.boom = true return 1`)
	h.secs(6)
	h.want(`return tostring(E.running)`, "false")
}

// The presence lines stay outside the report, at once, and short (R88, S91).
func TestEncounterPresenceOutsideReport(t *testing.T) {
	h := newTime(t, map[string]string{"areas/t/rfighter.lua": repFighter, "areas/t/enc.lua": encClass}, nil, nil)
	h.ev(`E = clone_object("areas/t/enc") E.mode = "slow"
	  for _, id in ipairs({ "a", "b" }) do _G[id] = clone_object("areas/t/rfighter") _G[id].id = id E:add(_G[id]) end
	  E:start() b.linkdead = true return 1`)
	h.secs(6)
	// a hears the line as its own message, before the report of that round
	h.want(`return #a.got .. "|" .. a.got[1] .. "|" .. a.got[2]`, "2|A fighter has gone quiet.\n|Round 1. No actions.\n")
	h.want(`return #b.got .. b.got[1]`, "1Round 1. No actions.\n") // b never hears of its own going quiet
}

func TestEncounterPresenceDuringCutReport(t *testing.T) { // S91: a full, cut report leaves the presence line whole
	h := newTime(t, map[string]string{"areas/t/rfighter.lua": repFighter, "areas/t/enc.lua": encClass}, nil, nil)
	h.ev(`E = clone_object("areas/t/enc") E.mode = "slow"
	  for _, id in ipairs({ "a", "b" }) do _G[id] = clone_object("areas/t/rfighter") _G[id].id = id E:add(_G[id]) end
	  E:start() b.linkdead = true
	  for i = 1, 6 do E:event{ fmt = "Ev" .. i .. " w w w." } end -- 24 words: over the budget of 18
	  return 1`)
	h.secs(6)
	// the presence line is its own message, is not counted in the budget, and is never part of the cut
	h.want(`return #a.got`, "2")
	h.want(`return a.got[1]`, "A fighter has gone quiet.\n")
	h.want(`return a.got[2]`, "Round 1.\nEv1 w w w. Ev2 w w w. 4 more events. Type /report.\n")
}

func TestEncounterPresenceLinesWrap(t *testing.T) { // R71: a notice line fits a narrow window, as a report does
	h := newTime(t, map[string]string{"areas/t/rfighter.lua": repFighter, "areas/t/enc.lua": encClass}, nil, nil)
	h.ev(`local real = get_option
	  get_option = function(id, name) if name == "width" then return "20" end return real(id, name) end
	  E = clone_object("areas/t/enc")
	  P = clone_object("areas/t/rfighter") P.id = 1 P.is_player = true
	  Q = clone_object("areas/t/rfighter") Q.id = 2
	  E:add(P) E:add(Q)
	  E:on_absent(Q) E:on_dropped(Q) E:on_end("x") -- P hears three lines, wrapped
	  E:on_refused(P, E)                           -- the refusal is a notice line too
	  E:on_pace(8)                                 -- a line to all, long enough to wrap
	  E:on_absent(P)                               -- Q is not a player: its line is sent whole
	  return 1`)
	h.want(`return #P.got`, "5")
	h.want(`return P.got[1]`, "A fighter has gone\nquiet.\n")
	h.want(`return P.got[2]`, "A fighter has left\nthe fight.\n")
	h.want(`return P.got[3]`, "The fight is over.\n") // 18 characters: fits, unchanged
	h.want(`return P.got[4]`, "You are already in a\nfight.\n")
	h.want(`return P.got[5]`, "Rounds now last at\nleast 8 seconds.\n")
	h.want(`return Q.got[#Q.got - 0]`, "A fighter has gone quiet.\n")
}

func TestEncounterShippedLinesAreShort(t *testing.T) { // R65: no line is longer than the floor, none has a timer
	h := newTime(t, map[string]string{"areas/t/rfighter.lua": repFighter, "areas/t/enc.lua": encClass}, nil, nil)
	h.ev(`E = clone_object("areas/t/enc") a = clone_object("areas/t/rfighter") a.id = "a" b = clone_object("areas/t/rfighter") b.id = "b"
	  E:add(a) E:add(b)
	  E:on_absent(b) E:on_back(b) E:on_dropped(b) E:on_end("x") E:on_speed("fast", true) E:on_speed("slow", true)
	  E:on_pace(1) E:on_pace(0) E:on_pace(8) return 1`)
	h.want(`local R = load_object("lode/util/report") local bad = {}
	  for _, s in ipairs(a.got) do
	    local _, n = s:gsub("%S+", "")
	    if n > 12 or #R.check("Round 1.\n" .. s, 6) > 0 then bad[#bad + 1] = s end
	  end
	  return #a.got .. ":" .. table.concat(bad, "|")`, "9:")
}

func TestEncounterReportTakesRoundAndLengthAtSend(t *testing.T) { // an event filed early uses the round that ends
	h := newTime(t, map[string]string{"areas/t/rfighter.lua": repFighter, "areas/t/enc.lua": encClass}, nil, nil)
	h.ev(`E = clone_object("areas/t/enc") E.mode = "slow" a = clone_object("areas/t/rfighter") a.id = "a" E:add(a)
	  E:start()
	  for i = 1, 6 do E:event{ fmt = "Ev" .. i .. " w w w." } end -- 24 words: over the budget of 18
	  E.rep.round, E.rep.secs = 9, 100 -- as if filed in the round before, with its length
	  return 1`)
	h.secs(6)
	h.want(`return a.got[1]`, "Round 1.\nEv1 w w w. Ev2 w w w. 4 more events. Type /report.\n")
}

func TestEncounterReportClearedOnStart(t *testing.T) { // an event from before the fight is not in its first report
	h := newTime(t, map[string]string{"areas/t/rfighter.lua": repFighter, "areas/t/enc.lua": encClass}, nil, nil)
	h.ev(`E = clone_object("areas/t/enc") a = clone_object("areas/t/rfighter") a.id = "a" E:add(a)
	  E:event{ fmt = "Stale news." } E:start() return 1`)
	h.secs(6)
	h.want(`return a.got[1]`, "Round 1. No actions.\n")
}

const repTalkClass = `local E = inherit("lode/std/encounter")
function E:act(f, a)
  if self.many then for i = 1, 6 do self:event{ fmt = "Ev" .. i .. " w w w." } end
  else self:event{ fmt = "Hit " .. (self.round + 1) .. "." } end
end
return E`

// A player's kept reports, /last and /report (R66, R67, S56), on the real master.
func TestLastAndReportCommands(t *testing.T) {
	w := newWorld(t, "", map[string]string{"areas/t/talk.lua": repTalkClass})
	w.register(1, "alice", "alice")
	w.register(2, "bobby", "bobby")
	w.take(1)
	ticks := regexp.MustCompile(`\* tick \d+\n`)
	say := func(line, want string) {
		t.Helper()
		w.line(1, line)
		if got := ticks.ReplaceAllString(w.take(1), ""); got != want {
			t.Errorf("%q: got %q, want %q", line, got, want)
		}
	}
	round := func(n int) {
		t.Helper()
		for range n {
			w.beat(6)
		}
		w.take(1)
	}
	say("/last", "You have no fight reports.\n")
	say("/report", "You have no fight report.\n")
	w.fight("talk", 1)
	round(3)
	say("/last", "Round 3.\nHit 3.\n")
	say("/report", "Round 3.\nHit 3.\n")
	say("/last 3", "Round 1. No actions.\nRound 2.\nHit 2.\nRound 3.\nHit 3.\n") // oldest first
	say("/last 2", "Round 2.\nHit 2.\nRound 3.\nHit 3.\n")
	for _, bad := range []string{"0", "-1", "x", "1.5", "2 3"} {
		say("/last "+bad, "Use /last or /last <number from 1 to 10>.\n")
	}
	round(9) // 12 reports in all; 10 are kept
	w.line(1, "/last 50")
	got := ticks.ReplaceAllString(w.take(1), "")
	if n := strings.Count(got, "Round "); n != 10 || !strings.HasPrefix(got, "Round 3.\n") || !strings.HasSuffix(got, "Round 12.\nHit 12.\n") {
		t.Errorf("/last 50 gave %d reports: %q", n, got)
	}
	// a cut report: /last says it as it was sent, /report has every event
	w.ev(`E.many = true return 1`)
	round(1)
	say("/last", "Round 13.\nEv1 w w w. Ev2 w w w. 4 more events. Type /report.\n")
	say("/report", "Round 13.\nEv1 w w w. Ev2 w w w. Ev3 w w w. Ev4 w w w. Ev5 w w w. Ev6 w w w.\n")
	// the reports stay when the fight ends, and go when the player's next fight begins
	w.ev(`E:finish("over") return 1`)
	w.take(1)
	say("/last", "Round 13.\nEv1 w w w. Ev2 w w w. 4 more events. Type /report.\n")
	w.fight("talk", 1)
	say("/last", "You have no fight reports.\n")
	say("/report", "You have no fight report.\n")
	// another player's reports are not yours
	w.ev(`E:add(M.players[2]) E.many = nil return 1`)
	round(1)
	w.take(2)
	w.line(2, "/last")
	if got := ticks.ReplaceAllString(w.take(2), ""); got != "Round 1. No actions.\n" {
		t.Errorf("bobby /last: %q", got)
	}
}

func TestReportFullText(t *testing.T) { // R66: no budget cut, and no hint when nothing was cut
	h := repHost(t, `return { hint = "Type /report." }`)
	h.repWant(`local r = RP() for i = 1, 6 do r:add{ fmt = W(4, "e" .. i) } end
	  local t, c = r:text(nil, {}) local f, d = r:text(nil, { full = true })
	  return c .. "|" .. t:match("%d+ more.*$") .. "|" .. d .. "|" .. select(2, f:gsub("e%d", ""))`,
		"4|4 more events. Type /report.|0|6")
	// only the events past the cap of 200 are left out of a full text, and it does not point at itself
	h.repWant(`local r = RP() for i = 1, 203 do r:add{ fmt = "Go." } end
	  local f, d = r:text(nil, { full = true }) return d .. "|" .. f:match("%d+ more.*$")`, "3|3 more events.")
}

// The reader test kit (lode/util/fight_test_kit.lua, doc/lib/report.md "Reader test"): S61, R72, R71.
func TestReaderKit(t *testing.T) {
	h := newTime(t, map[string]string{"game/config/report.lua": `return { hint = "" }`}, nil, nil)
	pre := `Kit = load_object("lode/util/fight_test_kit")
	function GO(o) o.rounds = o.rounds or 2 return Kit.run(o) end
	`
	// a fight that uses the builder passes, and its messages are the builder's
	h.want(pre+`local r = GO{ fight = "lode/examples/fights/duel", script = { [1] = { "shoot", "hide" }, [2] = { "wait" } },
	  width = 40 }
	  return tostring(r.ok) .. "|" .. r.text .. "|" .. #r.log .. "|" .. r.log[1].text`,
		"true||6|Round 1.\nFighter 1 shoot.\nFighter 2 hide.\n")
	// a fight that prints its own text fails, and says which message broke which rule, in which round
	h.want(pre+`local r = GO{ fight = "lode/examples/fights/own_text" }
	  return tostring(r.ok) .. "|" .. r.problems[1].round .. "|" .. r.problems[1].fighter .. "|" .. r.problems[1].rule
	  .. "|" .. r.text:match('^[^\n]*')`,
		`false|1|Fighter 1|R63|round 1, Fighter 1, R63: "You hit.": R63: sent outside the report builder, so not one ordered, budgeted message. Use self:event{...}`)
	// the kit puts back what it swapped, and a fighter is gone after the run
	h.want(`return tostring(Report) .. tostring(get_option ~= nil)`, "niltrue")
}

func TestReaderKitRules(t *testing.T) { // the checks on text the kit can see: R12, R65, R69, R71
	cls := `local Enc = inherit("lode/std/encounter")
local G = setmetatable({}, { __index = Enc })
function G:act(f, a)
  if a == "timer" then f:tell("The door closes in 3 seconds.") end
  if a == "long" then f:tell("Round 1.\n" .. string.rep("word ", 40)) end
  if a == "visual" then f:tell("{visual}+--+{/visual}") end
  if a == "wide" then f:tell("one two three four five six seven") end
  if a == "notice" then self:tell_all("A fighter is back.\n") end
end
return G`
	h := newTime(t, map[string]string{"game/config/report.lua": `return { hint = "" }`, "areas/t/g.lua": cls}, nil, nil)
	pre := `Kit = load_object("lode/util/fight_test_kit")
	function RULES(a, width)
	  local r = Kit.run{ fight = "areas/t/g", fighters = 1, rounds = 1, script = { [1] = { a } }, width = width }
	  local out = {}
	  for _, p in ipairs(r.problems) do out[#out + 1] = p.rule end
	  return table.concat(out, ",")
	end
	`
	h.want(pre+`return RULES("timer")`, "R63,R69")
	h.want(pre+`return RULES("long")`, "R63,R65")
	h.want(pre+`return RULES("visual")`, "R63,R12")
	h.want(pre+`return RULES("wide", 12)`, "R63,R71")
	h.want(pre+`return RULES("notice", 40)`, "") // the clock's own notice is trusted text
}
