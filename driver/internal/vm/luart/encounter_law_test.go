package luart

import (
	"fmt"
	"math"
	"slices"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"
	"unicode"

	"github.com/quodlex/lexlegis-go"
	"github.com/quodlex/lexlegis-go/gen"
	lua "github.com/yuin/gopher-lua"
	"github.com/yuin/gopher-lua/parse"
)

// encProtos keeps each Lua chunk the law runs, compiled once: the same few hundred sources come back
// in every run, and parsing them was a fifth of the time. A compiled chunk is shared between runs.
var encProtos sync.Map // source -> *lua.FunctionProto

// ev is timeHost.ev with the compiled chunk kept.
func (l *EncounterLaw) ev(src string) string {
	l.t.Helper()
	var out string
	err := l.h.rt.guard(func() error {
		L := l.h.rt.L
		proto, ok := encProtos.Load(src)
		if !ok {
			chunk, err := parse.Parse(strings.NewReader(src), "<string>")
			if err != nil {
				return err
			}
			if proto, err = lua.Compile(chunk, "<string>"); err != nil {
				return err
			}
			encProtos.Store(src, proto)
		}
		L.Push(L.NewFunctionFromProto(proto.(*lua.FunctionProto)))
		if err := L.PCall(0, lua.MultRet, nil); err != nil {
			return err
		}
		out = lua.LVAsString(L.Get(-1))
		L.Pop(1)
		return nil
	})
	if err != nil {
		l.t.Fatalf("%s: %v", src, err)
	}
	return out
}

// EncounterLaw: lode/std/encounter.lua against a model written from the PRD (U3), not from the
// Lua. Two encounters run on one clock at the same time, with six fighters (three each) that
// join, leave, are destroyed and come back.
//
// The model states these rules of doc/prd/tactical-combat.md: one action per fighter per round
// and a newcomer acts from the next round (R18, R40, S15); the round is short in melee and long
// after calm_rounds quiet rounds, and the change takes effect with the next round (R19 to R22);
// an act that fails ends the fight (R23, S17); the modes slow, fast and two-speed (R32); the
// fight takes the longest pace anyone set, cut to the cap, a bad pace counts as none, a change
// is told to everybody with no name, and it takes effect with the next round (R28 to R31, R60 to
// R62); a change of speed that the floor cancels is not told (R61); one fight never changes the
// other (R24); a fighter is in one fight at a time (R55). The refusal reasons are "not a
// fighter", "already here" and "busy". The model keeps its own copy of the daemon's books.
// The rules for a rule of the game that acts on its own fight are R80 to R83: a round that finds
// its fight ended stops at once, a restart keeps the fighters and begins at round 0 with one timer,
// a fighter taken out in a round does not act after it, a choice belongs to a fighter in the fight.
//
// What is independent of the Lua, so a hostile reviewer can see it: the due second of each round
// (ceil of the length or the floor, R19 to R21, R60), who acts and what is logged (R18, R23, R40,
// R82), who is told what and in which words (R31, R61), the floor and the cap (R28, R60), the modes
// (R32, R33), the books (R55), and that a failing hook ends the fight (S17). What is the lib's own
// design, written down in R80 to R83 and not copied from the code: the order of the hooks in a round
// (act, then on_round, then in_melee, then the paces, then the speed), the refusal reasons, that
// on_end raising is only logged, and the generation guard (the model has no counter of its own to
// copy: it stops where R80 says the round stops). The checks that need no model are listed below,
// with the timer count: one per running fight, none for an ended one.
//
// A mode that is not one of the three (a string the PRD does not list, or nil) is not in R32.
// The model treats it as slow and fixed: a fight that starts slow and never changes speed, which is
// what the lib does. S22 gives only the unset default (two-speed, set by create), so nil set on
// purpose is a design question for the PRD, and the law pins the current behaviour until it answers.
// A fighter destroyed in the middle of a round (from act, on_round or in_melee) does not act, is not
// told and does not count, and stays in the list and in the daemon's books until the next round or
// claim drops it (R82). A fighter taken out and put back by a hook before its turn acts that round.
//
// Random actions: start in any mode (also "bogus" and nil), add, remove, choose (also nil, and then let the round come),
// melee on and off, a pace (whole, fractional, over the cap, equal to a length, not a number),
// destruct, respawn, hooks that raise (act, on_round, in_melee, pace, on_join, on_speed, on_pace,
// on_end, on_refused, length, pace_cap, calm_rounds, default_action; differs answers nil), the
// game's numbers (calm_rounds, pace_cap, length also in parts of a second, a default action of
// its own), rules that act on their own fight (on_round ends it, act removes the actor, in_melee
// adds a fighter or ends it, on_pace ends it, on_end starts it again), a fighter of a destroyed
// encounter, and the
// passing of 1 to 30 seconds, one second at a time. The "tour" actions go to the edges that random
// calls reach too seldom. After every second the whole state must equal the model: for each
// encounter whether it runs, the round number, the speed, the ordered log of every action, who is
// in it, the floor, and how often each fighter heard each message; and the lib's and the model's
// answers to add agree down to the reason. The daemon's own answer to "which encounter is this
// fighter in" and the size of its books must equal the model's.
//
// Checked on their own, without the model (verify and properties): no fighter acts twice in one
// round and rounds never go back (R18, R40); no fighter is in two lists (R55, S47); the floor
// never exceeds the cap and no round is shorter than the floor (R28, R60, R61); a fast round is
// never longer than a slow one; no fighter hears the same thing twice in one second (unless a
// fight started again in it); and no pending choice belongs to a fighter outside the list.
//
// The arguments of the hooks are public API and are checked: on_round gets the number of the round
// that ended, on_join the fighter, and on_end the reason ("empty" when nobody is left, "error" when a
// hook raised, or the one the caller gave). The PRD names none of these values, so they are the lib's
// own contract, pinned here. The words of every message are compared in full, per fighter. Only nil
// is no choice: false is an action and is not replaced by default_action. The mode may be set while
// the fight runs (setmode); a running fight keeps its speed and the next round reads the new mode.
// A value that is not an object is not a fighter (junk). A direct resolve on a fight that is not
// running does nothing (poke). Out of scope: a direct play() on an ended fight (it is not part of the
// API: resolve guards it) and a direct resolve() on a running one (a second timer, not a rule of U3).
//
// Also pinned, where the PRD is silent: a fight may start with the mode create gave it (S22: two-speed);
// a "plain" fight runs the std defaults of in_melee, pace, act, on_round and on_join, so nobody is in
// melee, no pace is set and nothing is told or done; default_action may answer false (an action: act is
// given false) or nil (act is given nil); a fighter with no tell method is a fighter and hears nothing;
// every hook that raises leaves one log line "encounter <hook> failed in ..." (try, on_end, on_refused),
// compared as a sorted list of hook names; and self.floor is already the new floor when on_pace runs.
// To stay fast, a second in which no round is due compares only the round numbers and the timers.
//
// Pinned in the last pass, where the PRD was silent (now R84 to R96 and open questions 23 to 26):
//   - calm_rounds 0: decided since (R97, question 23): a number under 1 counts as 1, so a fast fight with
//     melee stays fast and one without slows after a round. Scenario calm0, key calm0/held.
//   - finish() on a fight that is not running frees its fighters and tells nobody (R98). Scenario unstarted.
//   - finish() with no reason: on_end is given nil. Not "end" or "unknown". Action finishbare.
//   - A pace hook that answers a string (also '5'), true, a table, a number below 1 or nothing is no pace
//     (R28): the law offers all of them. A numeric string is not read as a number.
//   - length that answers nil or a string that is no number is as if the hook raised: the fight ends (S17)
//     and the log names "arm" or "differs". A number of 0 or less gives a round of one second, the least
//     the clock counts, and not a round with no end (the fake host spun on it): scenario neglen.
//   - pace_cap that answers nil or a string that is no number is only noticed when a pace has to be cut to
//     it, and then the fight ends as if the hook raised, log "pace_floor"; with no pace the fight goes on
//     (scenarios capnil, capstr, capjunkfree). A cap of nothing or less cuts every pace to nothing: no floor.
//     A numeric string such as '5' is read as a number by Lua, and the law does not offer it.
//   - The log line of a hook that raised must name the hook and the encounter (object_name) and give the
//     error. The model keeps hook@1 or hook@2 for each, and a line of any other form fails the law.
//   - A choice of false is chosen: act is given false and default_action is not asked (key act/chosen-false).
//   - A fighter taken out of the fight loses its choice, also when a rule puts it back in the same round.
//
// The saved pace and the gone fighter (phase 2 of U3). R28 says a pace is a player setting, R60 that
// a player who is disconnected or has left no longer counts, R62 that a change comes with the next round,
// and U3 ("Leaving or disconnecting") that the fighter holds position and then drops out after a few rounds.
// The PRD is silent on the rest, so the law pins the lib (each is a proposed PRD rule):
//   - The setting is "pace": whole seconds from 0 to 20 (the cap of R28), 0 for none. set_pace refuses a
//     value that is not a number (also the string '8'), is not whole or is out of range, and an NPC (an
//     even uid here). The answers are "true:pace is now N.", "false:Use a whole number from 0 to 20." and
//     "false:Only players have a pace.".
//   - The std pace(f) answers the saved pace of a player, and nil for 0 and for an NPC; the game's own
//     answer wins, and a hook that wants the saved pace back calls the std pace (nil alone means no pace). A saved pace is cut to the cap like any.
//   - A fighter is gone when present(f) answers false (the std one reads f.linkdead == true); any other
//     answer, nil too, means it is there. A gone fighter counts for nothing in the floor, whatever its
//     pace (hook or saved). A destroyed fighter is not gone: it leaves at once (R82).
//   - Gone fighters are looked at when their turn comes, never a fresh one. A gone fighter takes the
//     default action and its earlier choice is dropped; in_melee is still asked about it. Its first missed
//     round is told to the others (on_absent), a return is told too (on_back, and the count starts over),
//     and after its turn in the round that makes absent_rounds() (3) missed rounds in a row it is removed
//     and the others are told (on_dropped). A limit of 1 or less drops it after the first miss; an answer
//     that is not a number never drops it. Nobody is told about themselves, nobody is named, and the three
//     lines carry no time ("A fighter has gone quiet.", "A fighter is back.", "A fighter has left the
//     fight.", R65: no countdown).
//   - The order in a turn: present, on_absent or on_back, default_action, act, absent_rounds, remove,
//     on_dropped. A hook that raises ends the fight like any other (S17) and nothing after it runs; the
//     log line names the hook ("present", "on_absent", "on_back", "absent_rounds", "on_dropped"), or
//     "pace_floor" when present raises where the paces are looked at.
//   - The count belongs to one fight: remove, the end of a fight and a new start clear it.
//
// Not covered here: the path where the daemon is missing (std skips the books), which
// TestEncounterNoDaemon checks. The law runs only the registered path.

const encLawClass = `local Base = inherit("lode/std/encounter")
local E = setmetatable({}, { __index = Base })
function E:create() Base.create(self) self.log, self.ev = {}, {} end
function E:note(x) self.ev[#self.ev + 1] = x end -- what the hooks were given, in order
function E:length(s)
  if self.faill then
    if self.faill == "second" then self.faill = "once" return Base.length(self, s) end -- the first call works
    if self.faill == "once" then self.faill = nil end -- raises once: a fight that starts again then works
    error("length hook")
  end
  if self.lennil then return nil end -- an answer that is not a number
  if self.lenstr then return "x" end
  if self.lens then return s == "fast" and self.lenf or self.lens end
  return Base.length(self, s)
end
function E:resolve() -- which of two fights due in the same second goes first is the host's choice
  if self.idx then ORDER[#ORDER + 1] = self.idx end
  Base.resolve(self)
end
function E:calm_rounds()
  if self.failcalm then error("calm hook") end
  if self.calmnil then return nil end -- an answer that is not a number
  local n = self.calm or Base.calm_rounds(self)
  if self.re == "finishc" then -- the rule ends the fight from inside this hook, and answers on
    self:finish("rule")
    self.quiet = 9 -- a fight that started again has quiet rounds the round must not act on (R97 leaves no answer that slows a fresh one)
  end
  return n
end
function E:pace_cap()
  if self.failcap then
    if self.failcap == "once" then self.failcap = nil end -- raises once: a fight that starts again then works
    error("cap hook")
  end
  if self.capnil then return nil end -- an answer that is not a number
  if self.capstr then return "x" end
  return self.cap or Base.pace_cap(self)
end
function E:default_action(f)
  if self.faild then error("default hook") end
  if self.re == "hookdef" and f.id % 2 == 0 then self:remove(f) return "hold" end
  if self.defc == 1 then return "d" .. f.id end
  if self.defc == 2 then return false end -- an action like any other: act gets false
  if self.defc == 3 then return nil end -- no action: act gets nil
  return Base.default_action(self, f)
end
function E:differs(a, b)
  if self.diffnil then return nil end -- a game's answer that is neither true nor false
  return Base.differs(self, a, b)
end
function E:in_melee(f)
  if self.plain then return Base.in_melee(self, f) end -- the std defaults, with nothing of the game's
  if self.failm then error("melee hook") end
  if self.re == "add" or self.re == "finishadd" then self:add(FS[self.nc]) end
  if self.re == "finishm" then self:finish("rule") end
  if self.re == "destroymelee" then -- the rule destroys the last fighter while the loop asks about the first
    local last = self.fighters[#self.fighters]
    if last ~= f and objectp(last) then destruct(last) end
  end
  return f.melee == true
end
function E:pace(f)
  if self.plain then return Base.pace(self, f) end
  if self.failp then error("pace hook") end
  local p = PACE[f] -- read by key: a hook that does not touch the fighter's own fields still answers for a destroyed one
  if p ~= nil then return p end -- the game's own answer wins
  return Base.pace(self, f) -- else the player's saved pace
end
function E:present(f)
  if self.failpres then error("present hook") end
  local here = Base.present(self, f)
  if here == false and self.presodd then -- the game answers something that is not false: it means there
    if self.presodd == 1 then return nil end
    return self.presodd == 2 and 0 or "no"
  end
  return here
end
function E:absent_rounds()
  if self.failar then error("absent_rounds hook") end
  if self.awaynil == "str" then return "x" end -- an answer that is not a number, and not nil
  if self.awaynil then return nil end -- an answer that is not a number
  return self.awayn or Base.absent_rounds(self)
end
function E:on_absent(f)
  self:note("a" .. f.id)
  if self.failab then error("absent hook") end
  Base.on_absent(self, f)
  if self.re == "hookabs" and f.id % 2 == 0 then self:remove(f) end -- the hook takes its own fighter out
end
function E:on_back(f)
  self:note("b" .. f.id .. (self.missed[f] == nil and "c" or "k")) -- c: the count was already cleared
  if self.failbk then error("back hook") end
  Base.on_back(self, f)
  if self.re == "hookback" and f.id % 2 == 0 then self:remove(f) end
end
function E:on_dropped(f)
  self:note("x" .. f.id)
  if self.faildr then error("dropped hook") end
  Base.on_dropped(self, f)
end
function E:act(f, a)
  if self.plain then return Base.act(self, f, a) end
  if self.faila then error("act hook") end
  self.log[#self.log + 1] = (self.round + 1) .. ":" .. f.id .. ":" .. tostring(a)
  if self.re == "remove" and f.id % 2 == 0 then self:remove(f) end
  if self.re == "destroyself" then destruct(f) end -- the actor is destroyed during its own act
  local last = self.fighters[#self.fighters]
  if self.re == "kill" and last ~= f then self:remove(last) end -- the rule takes another fighter out
  if self.re == "destroyact" and last ~= f and objectp(last) then destruct(last) end -- and one is destroyed
  if self.re == "readd" and f == self.fighters[1] and last ~= f then self:remove(last) self:add(last) end
end
function E:on_round(n)
  if self.plain then return Base.on_round(self, n) end
  self:note("r" .. tostring(n))
  if self.failr then error("round hook") end
  if self.re == "destroyround" then
    local last = self.fighters[#self.fighters]
    if objectp(last) then destruct(last) end
  end
  if self.re == "finish" or self.re == "finishclear" or self.re == "finishadd" then
    if self.re == "finishclear" then -- nobody is left when the fight ends and starts again
      for k = #self.fighters, 1, -1 do self:remove(self.fighters[k]) end
    end
    self:finish("rule")
  end
end
function E:on_join(f)
  if self.plain then return Base.on_join(self, f) end
  self:note("j" .. (f and f.id or "nil"))
  if self.failj then error("join hook") end
end
function E:on_speed(s, c)
  if self.fails then error("speed hook") end
  if self.re == "finishspeed" then -- nobody is left when the fight ends and starts again
    for k = #self.fighters, 1, -1 do self:remove(self.fighters[k]) end
    self:finish("rule")
    return
  end
  Base.on_speed(self, s, c)
end
function E:on_pace(x)
  self:note("p" .. string.format("%g/%g", x, self.floor)) -- the floor is already the new one when the hook runs
  if self.failop then
    if self.failop == "once" then self.failop = nil end
    error("on_pace hook")
  end
  if self.re == "finishp" then self:finish("rule") return end
  if self.re == "finishp1" then self.re = nil self:finish("rule") return end -- once: the new fight tells its pace
  Base.on_pace(self, x)
end
function E:on_end(r)
  self:note("e" .. tostring(r))
  if self.faile then error("end hook") end
  Base.on_end(self, r)
  if self.again then self.again = false self:start() end
end
function E:on_refused(f, o)
  if self.failrf then error("refused hook") end
  LASTREF[f.id] = o == ES[1] and 1 or o == ES[2] and 2 or 0 -- the second argument: who holds it
  Base.on_refused(self, f, o)
end
return E`

// A fighter with no tell method: an NPC or a plain object. It hears nothing.
const encLawMute = `return {}`

const encLawFighter = `local F = {}
function F:tell(s)
  if s:find("^Round %d") then return end -- the round report: the model is about the other lines
  local k = s:find("gone quiet") and "a" or s:find("is back") and "b" or s:find("left the fight") and "d"
    or s:find("already") and "r" or s:find("quickens") and "q" or s:find("slows") and "s"
    or s:find("no longer") and "n" or s:find("Rounds") and "p" or "o"
  if k == "p" then self.pt = s:match("at least (%S+) seconds?") end -- the words, as the fighter heard them
  self[k] = (self[k] or 0) + 1
  self.w = self.w or {}
  self.w[k] = s -- the words, in full, of the last message of each kind
end
function F:cloneenc() return clone_object("lode/daemons/encounters") end -- a builder file: the master must refuse
function F:name() return "p" .. self.id end -- a player has a name: its preferences are saved under it
return F`

const encLawSetup = `
ES = { clone_object("areas/t/lawenc"), clone_object("areas/t/lawenc") }
FS, UIDS, ORDER, LASTREF, PACE = {}, { {}, {} }, {}, {}, {}
ES[1].idx, ES[2].idx = 1, 2
function NEWF(i, uid)
  FS[uid] = clone_object(uid % 4 == 0 and "areas/t/lawmute" or "areas/t/lawfighter")
  FS[uid].id = uid
  FS[uid].is_player = uid % 2 == 1 -- an odd uid is a player (has a saved pace); an even one is an NPC, which sets none
  UIDS[i][#UIDS[i] + 1] = uid
end
function WORDS(f) -- the last message of each kind, spaces as _ (the dump is split on blanks)
  local out = {}
  for _, k in ipairs({ "q", "s", "o", "r", "n", "p", "a", "b", "d" }) do out[#out + 1] = f.w and f.w[k] and (f.w[k]:gsub("%s", "_")) or "-" end
  return table.concat(out, "~")
end
function DUMP(i)
  local E = ES[i]
  local ids, heard, stray = {}, {}, 0
  for _, f in ipairs(E.fighters) do ids[#ids + 1] = objectp(f) and f.id or "d" end
  for _, uid in ipairs(UIDS[i]) do
    local f = FS[uid]
    heard[#heard + 1] = objectp(f) and (uid .. ":" .. (f.q or 0) .. "." .. (f.s or 0) .. "." .. (f.p or 0) .. "." .. (f.o or 0) .. "." .. (f.r or 0) .. "." .. (f.n or 0) .. "." .. (f.a or 0) .. "." .. (f.b or 0) .. "." .. (f.d or 0) .. "=" .. (f.pt or "-") .. "~" .. WORDS(f)) or (uid .. ":x")
  end
  for k in pairs(E.pending) do if not E:has(k) then stray = stray + 1 end end
  return table.concat({ tostring(E.running), E.round, E.speed, table.concat(E.log, ","),
    table.concat(ids, ","), table.concat(heard, " "), E.floor, stray,
    tostring(FASTOK(E)), table.concat(E.ev, ","), MISSED(i) }, "|")
end
function MISSED(i) -- who has missed rounds, and how many in a row; stale: keys of destroyed fighters
  local out, stale = {}, 0
  for _, uid in ipairs(UIDS[i]) do
    local f = FS[uid]
    if objectp(f) and ES[i].missed[f] then out[#out + 1] = uid .. "=" .. ES[i].missed[f] end
  end
  for k in pairs(ES[i].missed) do if not objectp(k) then stale = stale + 1 end end
  if stale > 0 then out[#out + 1] = "stale=" .. stale end
  return table.concat(out, ",")
end
function CLONEPROBE() -- may a builder file clone the daemon? Not: it would keep its own books
  for _, f in pairs(FS) do
    if objectp(f) then return tostring((pcall(function() return f:cloneenc() end))) end
  end
  return "false"
end
function FASTOK(E) -- a length hook that raises has no answer: nothing to compare (and a once-only one is not spent)
  if E.faill then return true end
  local ok, r = pcall(function() return E:round_len("fast") <= E:round_len("slow") end)
  return not ok or r
end
function REFS()
  local ks, out = {}, {}
  for k in pairs(LASTREF) do ks[#ks + 1] = k end
  table.sort(ks)
  for _, k in ipairs(ks) do out[#out + 1] = k .. ":" .. LASTREF[k] end
  return table.concat(out, ",")
end
-- A fight that is gone holds nobody: ask the daemon about a fighter of a destroyed encounter.
function GHOST()
  local R, G, F = find_object("lode/daemons/encounters"), clone_object("areas/t/lawenc"), clone_object("areas/t/lawfighter")
  F.id = 0
  local ok = G:add(F)
  local a = R:of(F) == G
  destruct(G)
  local b = R:of(F) == nil
  R:release(F, G)
  return tostring(ok) .. ":" .. tostring(a) .. ":" .. tostring(b)
end
function ALL() return table.concat({ OWN(), find_object("lode/daemons/encounters"):size(), DUMP(1), DUMP(2), REFS() }, "#") end
function OWN()
  local R, out = find_object("lode/daemons/encounters"), {}
  for i = 1, 2 do
    for _, uid in ipairs(UIDS[i]) do
      local e, k = R:of(FS[uid]), "-"
      if e == ES[1] then k = "1" elseif e == ES[2] then k = "2" elseif e ~= nil then k = "?" end
      out[#out + 1] = uid .. "=" .. k
    end
  end
  return table.concat(out, " ")
end
return 1`

// encM is the model of one encounter.
type encM struct {
	idx                 int
	mode                string
	running             bool
	speed               string
	round, quiet        int
	floor               float64
	due                 int   // second of the next timer, when running
	list                []int // uids in order, destroyed ones until the next round
	fresh               map[int]bool
	pend                map[int]string
	failA, failR, failM bool
	failP               bool        // the pace hook raises: no pace counts, the fight goes on
	failJ, failS        bool        // on_join, on_speed raise: the fight ends (S17)
	failOP, failE       bool        // on_pace raises (the fight ends); on_end raises (it is only logged)
	opOnce              bool        // on_pace raises once only
	failRF              bool        // on_refused raises: only logged
	failL, failC        bool        // length raises, pace_cap raises: the fight ends (S17)
	failCalm, failD     bool        // calm_rounds raises, default_action raises: the fight ends
	lenOnce             bool        // length raises on the first call only
	lenSkip             bool        // length answers its first call and raises the second (with lenOnce)
	calmNil, capOnce    bool        // calm_rounds answers nil (never slows); pace_cap raises on the first call only
	lenNil, lenStr      bool        // length answers nil, or a string that is not a number
	capNil, capStr      bool        // pace_cap answers nil, or a string that is not a number
	diffNil             bool        // differs answers nil (no change)
	failPres, failAr    bool        // present raises, absent_rounds raises: the fight ends (S17)
	failAb, failBk      bool        // on_absent, on_back raise: the fight ends
	failDr, awayNil     bool        // on_dropped raises; absent_rounds answers nil (a gone fighter never drops)
	presOdd             int         // present answers, for a dead link: 0 false, 1 nil, 2 zero, 3 a string
	awayN               int         // rounds a gone fighter holds position before it drops out
	missed              map[int]int // uid -> rounds missed in a row, for a fighter that is gone
	defK                int         // default_action answers: 0 "hold", 1 "d<uid>", 2 false, 3 nil
	plain               bool        // in_melee, pace, act, on_round, on_join are the std defaults
	again               bool        // on_end starts the fight again, once
	re                  string
	nc                  int // the uid that "add" re-entry adds from in_melee
	calm                int
	cap, lenF, lenS     float64
	gen                 int      // fights ended so far
	log, ev             []string // ev: what on_round, on_join and on_end were given (rN, jUID, eREASON)
	uids                []int    // every fighter ever made for it, in order
	starts              []int    // where each fight begins in the log
}

// encPrev is what the properties remember of an encounter from the check before.
type encPrev struct {
	set, running bool
	round        int
	at           int
	floor        float64
	starts       int
	total        int // starts in both encounters: a fighter may be told by the other fight
	heard        map[int][9]int
}

type EncounterLaw struct {
	arBase
	now       int
	next      int
	m         [2]*encM
	alive     map[int]bool
	melee     map[int]bool
	pref      map[int]int    // the saved pace of each player (an odd uid), in whole seconds; 0 is none
	away      map[int]bool   // the fighters whose link is dead
	pace      map[int]string // the Lua literal each fighter's pace was set to
	heard     map[int]*[9]int
	ptext     map[int]string    // the words of the last pace message each fighter heard
	words     map[int][9]string // the last message of each kind (q, s, o, r, n, p, a, b, d), in full
	refOther  map[int]int       // uid -> the encounter (1 or 2) named when it was last refused
	baseTimer int               // timers the host holds that are not an encounter's
	failAt    map[[2]int]int    // when each failing hook was last set: it stays a while
	reAt      [2]int
	reSet     [2]bool
	slot      [2][3]int    // slot -> uid
	owner     map[int]int  // R55: the encounter a fighter is in (a live fighter in a list, no other)
	books     map[int]int  // the daemon's map: also a destroyed fighter, until the next claim sweeps it
	freed     map[int]bool // fighters let go (end, remove, destroy) since they were last added
	resolving bool
	prev      [2]encPrev
	logs      []string  // the hooks that raised, in the order of the model: each is one log line (try, on_end, on_refused)
	baseLog   int       // log lines the host held before the run
	names     [2]string // object_name of each encounter, as the lib writes it in a log line
}

func newEncM(i int) *encM {
	return &encM{idx: i, mode: "two-speed", speed: "slow", fresh: map[int]bool{}, pend: map[int]string{},
		calm: 3, cap: 20, lenF: 2, lenS: 6, awayN: 3, missed: map[int]int{}}
}

func (l *EncounterLaw) Runs() int       { return 256 }
func (l *EncounterLaw) MaxActions() int { return 60 }

func (l *EncounterLaw) Given() error {
	l.bad, l.now, l.next, l.resolving, l.logs = "", 0, 0, false, nil
	l.m = [2]*encM{newEncM(0), newEncM(1)}
	l.alive, l.melee, l.pace, l.heard = map[int]bool{}, map[int]bool{}, map[int]string{}, map[int]*[9]int{}
	l.pref, l.away = map[int]int{}, map[int]bool{}
	l.words = map[int][9]string{}
	l.ptext, l.refOther, l.failAt, l.reAt, l.reSet = map[int]string{}, map[int]int{}, map[[2]int]int{}, [2]int{}, [2]bool{}
	l.owner, l.books, l.freed, l.prev = map[int]int{}, map[int]int{}, map[int]bool{}, [2]encPrev{}
	l.h = arHost(l.t, l.st, map[string]string{
		"areas/t/lawenc.lua": encLawClass, "areas/t/lawfighter.lua": encLawFighter, "areas/t/lawmute.lua": encLawMute,
	}, nil)
	l.ev(encLawSetup)
	l.baseTimer = l.h.timers()
	l.baseLog = len(l.h.sink.lines)
	l.names[0], l.names[1], _ = strings.Cut(l.ev("return object_name(ES[1]) .. ',' .. object_name(ES[2])"), ",")
	for i := range 2 {
		for s := range 3 {
			l.spawn(i, s)
		}
	}
	return nil
}

func (l *EncounterLaw) AfterRun() error {
	if l.h != nil {
		_ = l.h.rt.Close()
		l.h = nil
	}
	return nil
}

func (l *EncounterLaw) spawn(i, s int) {
	l.next++
	uid := l.next
	l.ev(fmt.Sprintf("NEWF(%d, %d) return 1", i+1, uid))
	l.slot[i][s] = uid
	l.alive[uid], l.heard[uid], l.pace[uid] = true, &[9]int{}, "nil" // no hook answer, no saved pace
	l.m[i].uids = append(l.m[i].uids, uid)
}

// The kinds of thing a fighter hears, as the index into heard.
const (
	hQuick = iota
	hSlow
	hPace
	hOver
	hRefused
	hNoMin
	hAway // another fighter's link went quiet (U3, "Leaving or disconnecting")
	hBack
	hDrop
)

// mute is a fighter with no tell method (uid divisible by 4): it is a fighter and hears nothing.
func mute(uid int) bool { return uid%4 == 0 }

// logHook is the model of a hook that raised: the lib logs one line "encounter <hook> failed in
// <the encounter>: <the error>". The model keeps the hook and which encounter it was, as hook@1 or hook@2.
func (l *EncounterLaw) logHook(m *encM, hook string) {
	l.logs = append(l.logs, hook+"@"+strconv.Itoa(m.idx+1))
}

// libLogs are the hook and the encounter of each of the lib's log lines of this run, as hook@1 or
// hook@2, sorted: a line that names another object, or says nothing of the error, is kept whole and
// fails the comparison. The builder's only clue is that line (S17), so it must name both.
func (l *EncounterLaw) libLogs() string {
	var out []string
	for _, line := range l.h.sink.lines[l.baseLog:] {
		if rest, ok := strings.CutPrefix(line, "encounter "); ok {
			if hook, rest, ok := strings.Cut(rest, " failed in "); ok {
				if name, msg, ok := strings.Cut(rest, ": "); ok && msg != "" {
					if k := slices.Index(l.names[:], name); k >= 0 {
						out = append(out, hook+"@"+strconv.Itoa(k+1))
						continue
					}
				}
			}
		}
		out = append(out, line)
	}
	slices.Sort(out)
	return strings.Join(out, ",")
}

// under writes the blanks of a message as _, as WORDS does.
func under(text string) string {
	return strings.Map(func(r rune) rune {
		if unicode.IsSpace(r) {
			return '_'
		}
		return r
	}, text)
}

// tellPace is the pace message: the floor in words, as %g writes it, in full (R31).
func (l *EncounterLaw) tellPace(m *encM, floor float64) {
	l.tellAll(m, hPace)
	g := strconv.FormatFloat(floor, 'g', -1, 64)
	for _, u := range m.list {
		if l.alive[u] && !mute(u) {
			l.ptext[u] = g
			a := l.words[u]
			unit := " seconds" // one second is not "1 seconds": a listener hears the grammar
			if floor == 1 {
				unit = " second"
			}
			a[5] = under("Rounds now last at least " + g + unit + ".\n")
			l.words[u] = a
		}
	}
}

// encWords are the default words of each message, by kind, and where the dump keeps them (R31, R61).
var encWords = map[int]struct {
	at   int
	text string
}{
	hQuick: {0, "The fight quickens.\n"}, hSlow: {1, "The fight slows.\n"}, hOver: {2, "The fight is over.\n"},
	hRefused: {3, "You are already in a fight.\n"}, hNoMin: {4, "Rounds no longer have a minimum length.\n"},
	hAway: {6, "A fighter has gone quiet.\n"}, hBack: {7, "A fighter is back.\n"}, hDrop: {8, "A fighter has left the fight.\n"},
}

// said records the words a fighter heard last, with the blanks the dump writes as _.
func (l *EncounterLaw) said(u, kind int) {
	if w, ok := encWords[kind]; ok {
		a := l.words[u]
		a[w.at] = under(w.text)
		l.words[u] = a
	}
}

func (l *EncounterLaw) tellAll(m *encM, kind int) {
	for _, u := range m.list {
		if l.alive[u] && !mute(u) {
			l.heard[u][kind]++
			l.said(u, kind)
		}
	}
}

// tellOthers tells everyone in the fight but one: no name, no reason (U3, "Leaving or disconnecting").
func (l *EncounterLaw) tellOthers(m *encM, who, kind int) {
	for _, u := range m.list {
		if u != who && l.alive[u] && !mute(u) {
			l.heard[u][kind]++
			l.said(u, kind)
		}
	}
}

// finish ends a running fight: everyone is told, then the fight holds nobody (R55). A failing
// on_end is only logged. An on_end that starts the fight again keeps the fighters.
func (l *EncounterLaw) finish(m *encM, reason string) {
	if !m.running { // never started, or over: the fighters go, and nobody is told (R98)
		if len(m.list) > 0 {
			l.st.hit("end/unstarted")
		}
		l.release(m)
		return
	}
	m.running = false
	m.gen++
	m.ev = append(m.ev, "e"+reason) // on_end is given the reason, also when it raises
	if m.failE {
		l.st.hit("fail/end")
		l.logHook(m, "on_end")
	} else {
		l.tellAll(m, hOver)
		if m.again {
			m.again = false
			l.st.hit("reenter/restart")
			l.begin(m)
		}
	}
	if m.running {
		return
	}
	l.release(m)
}

// release lets every fighter of an ended fight go, dead ones too.
func (l *EncounterLaw) release(m *encM) {
	for _, u := range m.list {
		if l.books[u] == m.idx+1 { // the daemon releases dead ones too
			delete(l.books, u)
		}
		if l.alive[u] {
			l.free(u, "end")
		}
	}
	m.list, m.pend, m.fresh, m.missed = nil, map[int]string{}, map[int]bool{}, map[int]int{}
}

// free lets a fighter go from its encounter.
func (l *EncounterLaw) free(uid int, why string) {
	delete(l.owner, uid)
	l.freed[uid] = true
	l.st.hit("released/" + why)
}

// step is the second `now` arriving.
func (l *EncounterLaw) step(m *encM) bool {
	if m.running && m.due == l.now {
		l.resolve(m)
		return true
	}
	return false
}

// quiet checks a second in which no round was due in either fight: nothing may have changed. Only the
// rounds, whether each fight runs and the timers are read; every hook runs in a round, so a round that
// came early shows here, and one that came late shows in the full check of its due second. This keeps
// the law fast: a full comparison of both fights costs most of a second's work.
func (l *EncounterLaw) quiet() {
	got := l.ev("return table.concat({ ES[1].round, tostring(ES[1].running), ES[2].round, tostring(ES[2].running) }, ':')")
	want := fmt.Sprintf("%d:%v:%d:%v", l.m[0].round, l.m[0].running, l.m[1].round, l.m[1].running)
	if got != want {
		l.failf("a round came when none was due, after %d s: lib %s, model %s", l.now, got, want)
	}
	running := 0
	for _, m := range l.m {
		if m.running {
			running++
		}
	}
	if n := l.h.timers() - l.baseTimer; n != running {
		l.failf("%d timers pending after %d s, %d fights running", n, l.now, running)
	}
}

// paceOf is what a pace literal means (R28, R60): a positive number, cut to the cap; anything
// else is none.
func paceOf(lit string, limit float64) float64 {
	n, err := strconv.ParseFloat(lit, 64)
	if err != nil || n <= 0 {
		return 0
	}
	return min(n, limit)
}

// paceLit is the pace a fighter has, as a Lua literal: the game's own answer when its hook gives one,
// else the saved pace of a player (R28). An NPC and a player with no saved pace have none: "nil".
func (l *EncounterLaw) paceLit(m *encM, u int) string {
	if !m.plain && l.pace[u] != "nil" {
		return l.pace[u]
	}
	if u%2 == 1 && l.pref[u] > 0 {
		return strconv.Itoa(l.pref[u])
	}
	return "nil"
}

// refloor is the model of looking at the paces again: the longest one in the fight, told to
// everyone when it changes (R31, R60). It takes effect with the next round (R62). A pace hook
// that raises counts as no pace, and an on_pace that raises ends the fight.
func (l *EncounterLaw) refloor(m *encM) {
	if !m.running {
		return
	}
	if m.failC { // pace_cap raises: the fight ends, whatever the paces are
		l.st.hit("fail/cap")
		l.logHook(m, "pace_floor")
		if m.capOnce {
			m.failC, m.capOnce = false, false
			l.st.hit("fail/cap-once")
		}
		l.finish(m, "error")
		return
	}
	if m.failPres { // present raises where the paces are looked at: asked of every fighter that is there
		for _, u := range m.list {
			if l.alive[u] {
				l.st.hit("fail/present-floor")
				l.logHook(m, "pace_floor")
				l.finish(m, "error")
				return
			}
		}
	}
	if m.capNil || m.capStr { // pace_cap answers with no number: it is only noticed when a pace has to be cut to it
		for _, u := range m.list {
			if l.alive[u] && !l.gone(m, u) && (!m.failP || m.plain) && paceOf(l.paceLit(m, u), math.Inf(1)) > 0 {
				l.st.hit("fail/cap-junk")
				l.logHook(m, "pace_floor")
				l.finish(m, "error")
				return
			}
		}
		l.st.hit("cap/junk-unseen") // nobody has a pace: nothing asks the cap, the fight goes on
	}
	floor, over, exact, goneTop := 0.0, false, false, 0.0
	for _, u := range m.list {
		lit := l.paceLit(m, u)
		switch {
		case !l.alive[u]:
		case l.gone(m, u): // a fighter whose link is dead counts for nothing (R60)
			goneTop = max(goneTop, paceOf(lit, m.cap))
			if paceOf(lit, m.cap) > 0 {
				l.st.hit("absent/pace-skipped")
			}
		case m.failP && !m.plain:
			l.st.hit("fail/pace")
		default:
			if l.away[u] && paceOf(lit, m.cap) > 0 {
				l.st.hit("present/odd-floor") // a dead link that the game says is there: its pace counts
			}
			floor = max(floor, paceOf(lit, m.cap))
			if lit != "nil" && paceOf(lit, math.Inf(1)) == 0 { // not a number, or not above 0 (R28): no pace
				l.st.hit("pace/junk")
			}
			if n, err := strconv.ParseFloat(lit, 64); err == nil {
				over, exact = over || n > m.cap, exact || n == m.cap
				if n > 0 && m.cap <= 0 {
					l.st.hit("pace/cap-nonpositive") // every pace is cut to nothing: no floor
				}
			}
			if lit != "nil" && (m.plain || l.pace[u] == "nil") && paceOf(lit, m.cap) > 0 {
				l.st.hit("pref/counted") // the player's saved pace, not an answer of the game's
			}
		}
	}
	if goneTop > floor {
		l.st.hit("absent/highest-skipped") // the longest pace in the fight is a gone fighter's: the floor ignores it
	}
	if floor == m.floor {
		return
	}
	m.floor = floor
	m.ev = append(m.ev, fmt.Sprintf("p%g/%g", floor, floor)) // on_pace is given the floor, and self.floor is already it
	if m.failOP {
		l.st.hit("fail/pace-hook")
		l.logHook(m, "on_pace")
		if m.opOnce {
			m.failOP, m.opOnce = false, false
		}
		l.finish(m, "error")
		return
	}
	if m.re == "finishp" || m.re == "finishp1" { // on_pace ends its own fight and says nothing
		l.st.hit("reenter/finishp")
		if m.re == "finishp1" {
			m.re = "" // once: the fight that on_end starts tells its pace
			l.st.hit("reenter/finishp1")
		}
		l.finish(m, "rule")
		return
	}
	if floor > 0 && (floor == m.lenF || floor == m.lenS) {
		l.st.hit("boundary/pace=length")
	}
	if floor == 0 {
		l.tellAll(m, hNoMin)
	} else {
		l.tellPace(m, floor)
	}
	l.st.hit("pace/told")
	switch {
	case floor == m.cap:
		l.st.hit("pace/cap")
		if over {
			l.st.hit("pace/cap-over")
		} else if exact {
			l.st.hit("pace/cap-exact")
		}
	case floor > 0 && floor < 1:
		l.st.hit("pace/lt1")
	case floor != math.Trunc(floor):
		l.st.hit("pace/frac")
	}
}

// badLen: length raises or answers with something that is not a number. The lib cannot tell the two
// apart: math.max raises on it, so the fight ends as when the hook raises (S17).
func (m *encM) badLen() bool { return m.failL && !m.lenSkip || m.lenNil || m.lenStr }

func (m *encM) length(speed string) float64 {
	if speed == "fast" {
		return m.lenF
	}
	return m.lenS
}

func (m *encM) roundLen(speed string) float64 { return max(m.length(speed), m.floor) }

// arm is the second the next round is due: the clock counts whole seconds.
// length raising ends the fight at once (S17), so no timer is left hanging.
func (l *EncounterLaw) arm(m *encM) {
	first := m.lenSkip && m.failL // length answers the first time it is asked, and raises the second
	if first {
		m.lenSkip = false
		l.st.hit("length/second")
	}
	if !first && m.badLen() {
		l.st.hit("fail/length")
		l.st.hit("fail/length-arm")
		if m.lenNil || m.lenStr {
			l.st.hit("length/junk")
		}
		l.logHook(m, "arm")
		m.failL, m.lenOnce = m.failL && !m.lenOnce, false
		l.finish(m, "error")
		return
	}
	if rl := m.length(m.speed); rl > m.floor && rl != math.Trunc(rl) {
		l.st.hit("length/fractional") // the clock counts whole seconds: a part of one is a whole one
	}
	if m.mode != "two-speed" && m.floor > 0 {
		l.st.hit("mode/" + m.mode + "-paced")
	}
	rl := m.roundLen(m.speed)
	if rl <= 0 { // a round of no length would spin the clock: the lib gives it one second (the PRD is silent)
		l.st.hit("length/clamped")
	}
	m.due = l.now + max(1, int(math.Ceil(rl)))
}

// begin is a fight starting, from start() or from an on_end that starts it again.
func (l *EncounterLaw) begin(m *encM) {
	gen := m.gen
	m.running, m.round, m.quiet, m.floor = true, 0, 0, 0
	m.speed = "slow"
	if m.mode == "fast" {
		m.speed = "fast"
	}
	m.pend, m.fresh, m.missed = map[int]string{}, map[int]bool{}, map[int]int{}
	m.starts = append(m.starts, len(m.log))
	l.prev[m.idx].at = l.now // the second the first round's timer is set
	l.refloor(m)
	if m.running && m.gen == gen {
		l.arm(m)
	}
}

func (l *EncounterLaw) resolve(m *encM) {
	l.resolving = true
	defer func() { l.resolving = false }()
	gen := m.gen
	live := m.list[:0:0]
	for _, u := range m.list {
		if l.alive[u] {
			live = append(live, u)
		} else {
			l.st.hit("pruned")
			delete(m.missed, u) // a destroyed fighter's count goes with it
		}
	}
	m.list = live
	for _, u := range slices.Clone(live) {
		if m.fresh[u] {
			l.st.hit("fresh/skipped")
			continue
		}
		if !l.alive[u] || !l.memberOf(m, u) { // an earlier action took it out or destroyed it (R82)
			continue
		}
		if m.failPres { // present raises when the fighter's turn comes: the fight ends (S17)
			l.st.hit("fail/present")
			l.logHook(m, "present")
			l.finish(m, "error")
			return
		}
		a, ok := m.pend[u]
		gone := l.gone(m, u)
		if l.away[u] && !gone {
			l.st.hit("present/odd")
		}
		if gone { // a fighter whose link is dead holds position: what it chose before is not used
			n := m.missed[u] + 1
			m.missed[u] = n
			l.st.hit("absent/round")
			if n == 1 {
				m.ev = append(m.ev, fmt.Sprintf("a%d", u)) // on_absent is given the fighter, also when it raises
				if m.failAb {
					l.st.hit("fail/on_absent")
					l.logHook(m, "on_absent")
					l.finish(m, "error")
					return
				}
				l.tellOthers(m, u, hAway)
				l.st.hit("absent/noticed")
				if m.re == "hookabs" && u%2 == 0 { // the hook took the actor out: it does not act (R82)
					l.st.hit("reenter/hook-remove")
					l.removeEffect(m.idx, u)
					continue
				}
			}
			if ok {
				delete(m.pend, u)
				l.st.hit("absent/choice-dropped")
				ok = false
			}
		} else if _, was := m.missed[u]; was { // back before it dropped out: it counts again
			delete(m.missed, u)
			m.ev = append(m.ev, fmt.Sprintf("b%dc", u)) // the count starts over before on_back runs
			if m.failBk {
				l.st.hit("fail/on_back")
				l.logHook(m, "on_back")
				l.finish(m, "error")
				return
			}
			l.tellOthers(m, u, hBack)
			l.st.hit("absent/back")
			if m.re == "hookback" && u%2 == 0 {
				l.st.hit("reenter/hook-remove")
				l.removeEffect(m.idx, u)
				continue
			}
			if paceOf(l.paceLit(m, u), m.cap) > 0 {
				l.st.hit("absent/pace-resumed")
			}
		}
		if !ok && m.re == "hookdef" && u%2 == 0 { // default_action takes the actor out: it does not act
			l.st.hit("reenter/hook-remove")
			l.removeEffect(m.idx, u)
			continue
		}
		switch {
		case ok:
			l.st.hit("act/chosen")
			if a == "false" { // a choice of false is a choice: act is given it, default_action is not asked
				l.st.hit("act/chosen-false")
			}
		case m.failD: // the default is asked for first: it raises, the fight ends
			l.st.hit("fail/default")
			l.logHook(m, "default_action")
			l.finish(m, "error")
			return
		case m.defK == 1:
			a = fmt.Sprintf("d%d", u)
			l.st.hit("act/default-custom")
		case m.defK == 2: // false is an action: act is given it, not nil
			a = "false"
			l.st.hit("act/default-false")
		case m.defK == 3: // no action: act is given nil
			a = "nil"
			l.st.hit("act/default-nil")
		default:
			a = "hold"
			l.st.hit("act/hold")
		}
		if m.plain { // the std act does nothing: no log line, nothing raises
			l.st.hit("plain/act")
			if l.dropCheck(m, u, gone) {
				return
			}
			continue
		}
		if m.failA {
			l.st.hit("fail/act")
			l.logHook(m, "act")
			l.finish(m, "error")
			return
		}
		m.log = append(m.log, fmt.Sprintf("%d:%d:%s", m.round+1, u, a))
		if m.re == "remove" && u%2 == 0 { // the rule takes the actor out as it acts
			l.st.hit("reenter/remove")
			l.removeEffect(m.idx, u)
		}
		if m.re == "destroyself" { // the actor is destroyed during its own act: it is not dropped as gone
			l.st.hit("reenter/destroy-self")
			l.destroyEffect(u)
		}
		if m.re == "kill" && len(m.list) > 0 && m.list[len(m.list)-1] != u {
			l.st.hit("reenter/kill")
			l.removeEffect(m.idx, m.list[len(m.list)-1])
		}
		if m.re == "destroyact" && len(m.list) > 0 { // the last fighter is destroyed: it stays in the books for now
			if last := m.list[len(m.list)-1]; last != u && l.alive[last] {
				l.st.hit("reenter/destroy-act")
				l.destroyEffect(last)
			}
		}
		if m.re == "readd" && len(m.list) > 0 && m.list[0] == u && m.list[len(m.list)-1] != u {
			last := m.list[len(m.list)-1] // taken out and put back inside this round: it acts in it (R82, S15)
			l.st.hit("reenter/readd")
			if _, had := m.pend[last]; had {
				l.st.hit("choose/lost-on-readd") // a choice does not come back with the fighter
			}
			if m.fresh[last] {
				l.st.hit("remove/readd-fresh")
			}
			l.removeEffect(m.idx, last)
			l.addEffect(m.idx, last)
			if m.gen != gen {
				return
			}
		}
		if l.dropCheck(m, u, gone) {
			return
		}
	}
	m.pend, m.fresh = map[int]string{}, map[int]bool{}
	m.round++
	l.st.hit("round")
	if !m.plain { // the std on_round tells nobody and ends nothing
		m.ev = append(m.ev, fmt.Sprintf("r%d", m.round)) // on_round is given the number of the round that ended
		if m.failR {
			l.st.hit("fail/round")
			l.logHook(m, "on_round")
			l.finish(m, "error")
			return
		}
		if m.re == "destroyround" && len(m.list) > 0 { // on_round destroys the last fighter
			if last := m.list[len(m.list)-1]; l.alive[last] {
				l.st.hit("reenter/destroy-round")
				l.destroyEffect(last)
			}
		}
		if m.re == "finish" || m.re == "finishclear" || m.re == "finishadd" {
			l.st.hit("reenter/finish")
			if m.re == "finishclear" {
				l.st.hit("reenter/finishclear")
				for _, u := range slices.Clone(m.list) {
					l.removeEffect(m.idx, u)
				}
			}
			if m.again && !m.failE {
				l.st.hit("reenter/finish-restart") // the round that finds a new fight stops (R80, R81)
			}
			l.finish(m, "rule")
			return
		}
	}
	snap := slices.Clone(m.list)
	nlive := 0 // a destroyed fighter is not asked about melee
	for _, u := range snap {
		if l.alive[u] {
			nlive++
		}
	}
	if nlive > 0 && m.failM && !m.plain {
		l.st.hit("fail/melee")
		l.logHook(m, "in_melee")
		l.finish(m, "error")
		return
	}
	if nlive > 0 && m.re == "finishm" && !m.plain { // the first melee check ends the fight: no more are asked
		l.st.hit("reenter/finishm")
		if m.again && !m.failE {
			l.st.hit("reenter/finishm-restart")
		}
		l.finish(m, "rule")
		return
	}
	melee := false
	for _, u := range snap {
		if !l.alive[u] {
			continue
		}
		if m.re == "add" && !m.plain {
			l.st.hit("reenter/add")
			l.addEffect(m.idx, m.nc)
			if m.gen != gen {
				return
			}
		}
		if m.re == "destroymelee" && !m.plain { // the last fighter is destroyed while the first is asked
			if last := m.list[len(m.list)-1]; last != u && l.alive[last] {
				l.st.hit("reenter/destroy-melee")
				l.destroyEffect(last)
			}
		}
		if l.melee[u] && !m.plain { // the std in_melee answers false
			melee = true
		}
	}
	if melee {
		if m.quiet == 2 && m.speed == "fast" {
			l.st.hit("boundary/quiet2")
		}
		m.quiet = 0
	} else {
		m.quiet++
	}
	l.refloor(m)
	if m.gen != gen {
		return
	}
	if m.mode != "two-speed" { // R32: melee and calm change nothing
		if melee {
			l.st.hit("mode/" + m.mode + "-melee-held")
		} else if m.mode == "fast" && m.quiet >= max(1, m.calm) {
			l.st.hit("mode/fast-calm-held")
		}
	}
	if m.mode == "two-speed" {
		from, to := m.speed, ""
		if from == "slow" && melee {
			to = "fast"
		} else if from == "fast" {
			if m.failCalm { // asked every round while fast: it raises, the fight ends
				l.st.hit("fail/calm")
				l.logHook(m, "calm_rounds")
				l.finish(m, "error")
				return
			}
			if m.re == "finishc" { // the hook ends the fight and answers on: the round stops, whatever it said
				l.st.hit("reenter/finishc")
				l.finish(m, "rule")
				m.quiet = 9 // the hook left it so
				return
			}
			if m.quiet >= max(1, m.calm) { // a number under 1 counts as 1 (R97)
				if m.calmNil { // not a number: the fight never slows
					l.st.hit("speed/calm-nil")
				} else {
					to = "slow"
				}
			} else if m.calm < 1 {
				l.st.hit("calm0/held") // the old flip: 0 slowed the fight in the middle of a brawl
			}
		}
		if to != "" {
			m.speed = to
			if m.badLen() { // differs asks for the lengths
				l.st.hit("fail/length")
				l.st.hit("fail/length-differs")
				if m.lenNil || m.lenStr {
					l.st.hit("length/junk")
				}
				l.logHook(m, "differs")
				m.failL, m.lenOnce = m.failL && !m.lenOnce, false
				l.finish(m, "error")
				return
			}
			if m.failS {
				l.st.hit("fail/speed")
				l.logHook(m, "on_speed")
				l.finish(m, "error")
				return
			}
			if m.re == "finishspeed" { // on_speed empties the fight and ends it: the round stops, it does not end the new one
				l.st.hit("reenter/finishspeed")
				for _, u := range slices.Clone(m.list) {
					l.removeEffect(m.idx, u)
				}
				l.finish(m, "rule")
				return
			}
			changes := m.roundLen(from) != m.roundLen(to)
			if m.diffNil { // an answer that is not true counts as no change
				if changes {
					l.st.hit("speed/differs-nil")
				}
				changes = false
			}
			if changes { // a pace floor can make them the same (R61)
				l.tellAll(m, map[string]int{"fast": hQuick, "slow": hSlow}[to])
				l.st.hit(map[string]string{"fast": "quicken", "slow": "slow"}[to])
			} else if !m.diffNil {
				l.st.hit("speed/suppressed")
			}
		}
	}
	alive := 0
	for _, u := range m.list {
		if l.alive[u] {
			alive++
		}
	}
	if alive == 0 {
		l.st.hit("end/empty")
		l.finish(m, "empty")
		return
	}
	l.arm(m)
}

// gone is the PRD's gone fighter: present(f) answers false (R60). Only a dead link with the game's answer
// left as false is gone; an answer that is nil, 0 or a string is not false, so the fighter is there.
func (l *EncounterLaw) gone(m *encM, u int) bool { return l.away[u] && m.presOdd == 0 }

// dropCheck is the end of a gone fighter's turn: it has missed this round, so it may drop out now. True
// when the round must stop (a hook raised and the fight ended).
func (l *EncounterLaw) dropCheck(m *encM, u int, gone bool) bool {
	if !gone || !l.alive[u] || !l.memberOf(m, u) {
		return false
	}
	if m.failAr {
		l.st.hit("fail/absent_rounds")
		l.logHook(m, "absent_rounds")
		l.finish(m, "error")
		return true
	}
	switch {
	case m.awayNil: // not a number: a gone fighter never drops out
		l.st.hit("absent/never-drops")
	case m.missed[u] >= m.awayN:
		l.st.hit("absent/dropped")
		if m.awayN <= 1 {
			l.st.hit("absent/dropped-at-once")
		}
		l.removeEffect(m.idx, u)
		m.ev = append(m.ev, fmt.Sprintf("x%d", u))
		if m.failDr {
			l.st.hit("fail/on_dropped")
			l.logHook(m, "on_dropped")
			l.finish(m, "error")
			return true
		}
		l.tellOthers(m, u, hDrop)
	}
	return false
}

func (l *EncounterLaw) startF(i int, mode string) {
	m := l.m[i]
	want := "false"
	if !m.running { // the mode is set by the game before start; a running fight keeps its own
		want = "true"
		m.mode = mode
		l.st.hit("start/" + mode)
		lit := strconv.Quote(mode)
		if mode == "nil" { // no value at all
			lit = "nil"
		}
		if mode == "default" { // nothing sets the mode: a new encounter has what create gave it (S22)
			m.mode = "two-speed"
			l.want("the mode create gives", l.ev(fmt.Sprintf(
				"local G = clone_object('areas/t/lawenc') ES[%d].mode = G.mode local d = G.mode destruct(G) return d", i+1)), "two-speed")
		} else {
			l.ev(fmt.Sprintf("ES[%d].mode = %s return 1", i+1, lit))
		}
		l.begin(m)
	} else {
		l.st.hit("start/again")
	}
	l.want("start", l.call(i, "start()"), want)
}

func (l *EncounterLaw) setMode(i int, mode string) {
	m := l.m[i]
	if m.running {
		l.st.hit("setmode/running")
	}
	m.mode = mode
	lit := strconv.Quote(mode)
	if mode == "nil" {
		lit = "nil"
	}
	l.ev(fmt.Sprintf("ES[%d].mode = %s return 1", i+1, lit))
}

// junk offers a value that is not an object as a fighter and as the owner of a choice.
func (l *EncounterLaw) junk(i int, v string) {
	l.st.hit("junk")
	l.want("add of "+v, l.callR(i, "add("+v+")"), "false:not a fighter")
	l.want("choose of "+v, l.call(i, "choose("+v+", 'hit')"), "false")
}

// poke is a direct resolve on a fight that is not running: no round, no timer, nothing told.
func (l *EncounterLaw) poke(i int) {
	if l.m[i].running {
		return
	}
	l.st.hit("poke")
	l.ev(fmt.Sprintf("ES[%d]:resolve() return 1", i+1))
}

func (l *EncounterLaw) addF(i, s int) { l.addUID(i, l.slot[i][s]) }

// addEffect is what an add does to the model, and the answer it gives: true and "nil", or false
// and the reason (the order of the PRD: not a fighter, already here, busy in another fight).
func (l *EncounterLaw) addEffect(i, uid int) string {
	m := l.m[i]
	if !l.alive[uid] {
		l.st.hit("add/dead")
		l.st.hit("add/refused")
		return "false:not a fighter"
	}
	if l.memberOf(m, uid) {
		l.st.hit("add/refused")
		return "false:already here"
	}
	for u := range l.books { // a claim drops the dead first
		if !l.alive[u] {
			delete(l.books, u)
		}
	}
	if b, held := l.books[uid]; held && b != i+1 {
		if !m.failRF {
			if !mute(uid) {
				l.said(uid, hRefused)
				l.heard[uid][hRefused]++ // the refused fighter is told, and nobody else
				l.st.hit("add/refused/told")
			} else {
				l.st.hit("add/refused/mute") // it has no tell: the guard keeps the hook from raising
			}
			l.refOther[uid] = b // and the hook is told which fight holds it
		} else {
			l.st.hit("fail/refused")
			l.logHook(m, "on_refused")
		}
		l.st.hit("add/refused/other")
		return "false:busy"
	}
	m.list = append(m.list, uid)
	if !m.plain {
		m.ev = append(m.ev, fmt.Sprintf("j%d", uid)) // on_join is given the fighter, also when it raises
	}
	l.owner[uid], l.books[uid] = i, i+1
	if m.running && !l.resolving {
		m.fresh[uid] = true
		l.st.hit("add/fresh")
	}
	if l.freed[uid] {
		l.st.hit("add/after-release")
		delete(l.freed, uid)
	}
	l.st.hit("add")
	if m.failJ && !m.plain { // on_join raises: logged, and the fight ends
		l.logHook(m, "on_join")
		if m.running {
			l.st.hit("fail/join")
		}
		l.finish(m, "error")     // a fight that is not running lets everyone go, silently (R98)
		if !l.memberOf(m, uid) { // that ended the fight, and an ended fight holds nobody
			l.st.hit("add/ended")
			return "false:ended"
		}
	}
	return "true:nil"
}

// addUID is an add of any fighter, also one that belongs to the other encounter (R55).
func (l *EncounterLaw) addUID(i, uid int) {
	m := l.m[i]
	wasMember := l.memberOf(m, uid)
	want := l.addEffect(i, uid)
	l.want("add", l.callR(i, fmt.Sprintf("add(FS[%d])", uid)), want)
	if l.alive[uid] && !wasMember { // an add that reached the books: dead fighters are dropped then
		l.st.hit("books/swept")
	}
}

// finishNow is the game ending a fight (finish is public: a rule of the game may call it).
func (l *EncounterLaw) finishNow(i int) {
	l.st.hit("end/forced")
	l.finish(l.m[i], "law")
	l.ev(fmt.Sprintf("ES[%d]:finish('law') return 1", i+1))
}

// finishBare is finish() with no reason: on_end is given nil (the PRD names no reason; the lib's contract).
func (l *EncounterLaw) finishBare(i int) {
	if l.m[i].running {
		l.st.hit("end/bare")
	}
	l.finish(l.m[i], "nil")
	l.ev(fmt.Sprintf("ES[%d]:finish() return 1", i+1))
}

// removeEffect takes a fighter out of a fight, in the model.
func (l *EncounterLaw) removeEffect(i, uid int) {
	m := l.m[i]
	if b, held := l.books[uid]; held && b != i+1 && !l.memberOf(m, uid) {
		l.st.hit("remove/foreign") // not ours: the fight that holds it keeps it
	}
	for k, u := range m.list {
		if u == uid {
			m.list = append(m.list[:k:k], m.list[k+1:]...)
			if l.alive[uid] {
				l.free(uid, "remove")
			}
			break
		}
	}
	if l.books[uid] == i+1 {
		delete(l.books, uid)
	}
	if _, had := m.pend[uid]; had {
		l.st.hit("choose/lost-on-remove")
	}
	delete(m.pend, uid)
	delete(m.fresh, uid)
	delete(m.missed, uid)
}

func (l *EncounterLaw) removeF(i, s int) {
	uid := l.slot[i][s]
	l.removeEffect(i, uid)
	l.st.hit("remove")
	l.call(i, fmt.Sprintf("remove(FS[%d])", uid))
}

// destroyEffect is what a destroyed fighter does to the model: it holds no fight, but it stays in
// the list and in the daemon's books until the next round or claim drops it.
func (l *EncounterLaw) destroyEffect(uid int) {
	l.alive[uid] = false
	if _, held := l.owner[uid]; held {
		l.free(uid, "destroy")
	}
	for _, m := range l.m {
		if _, had := m.pend[uid]; had && l.memberOf(m, uid) {
			l.st.hit("choose/lost-on-destroy") // it never acts: the round drops it
		}
	}
}

func (l *EncounterLaw) destroy(s []int, i int) {
	if uid := s[i]; l.alive[uid] {
		l.destroyEffect(uid)
		l.ev(fmt.Sprintf("destruct(FS[%d]) return 1", uid))
		l.st.hit("destruct")
	}
}

func (l *EncounterLaw) flag(i, s int, v bool) {
	if uid := l.slot[i][s]; l.alive[uid] {
		l.melee[uid] = v
		l.ev(fmt.Sprintf("FS[%d].melee = %v return 1", uid, v))
	}
}

// setPace gives a fighter's player a pace, as a Lua literal: a number, or anything that is not.
func (l *EncounterLaw) setPace(i, s int, lit string) {
	if uid := l.slot[i][s]; l.alive[uid] {
		l.pace[uid] = lit
		l.ev(fmt.Sprintf("FS[%d].pace = %s PACE[FS[%d]] = %s return 1", uid, lit, uid, lit))
	}
}

// prefWant is the model of set_pace (R28): the answer the lib gives, and what it saves. Only a player
// has a pace; the number is whole seconds from 0 to the PRD cap of 20, and a string is not a number.
func (l *EncounterLaw) prefWant(uid int, lit string) (string, int, bool) {
	const refused = "false:Use a whole number from 0 to 20."
	if uid%2 == 0 {
		l.st.hit("pref/npc")
		return "false:Only players have a pace.", 0, false
	}
	n, err := strconv.ParseFloat(lit, 64)
	if err != nil || n != math.Trunc(n) || n < 0 || n > 20 {
		if err == nil && n == math.Trunc(n) && n > 20 {
			l.st.hit("pref/over-cap")
		} else if err == nil && n < 0 {
			l.st.hit("pref/negative")
		} else if err == nil {
			l.st.hit("pref/fraction")
		} else {
			l.st.hit("pref/garbage")
		}
		return refused, 0, false
	}
	if n == 20 || n == 0 {
		l.st.hit("pref/edge")
	}
	return fmt.Sprintf("true:pace is now %d.", int(n)), int(n), true
}

// setPref is set_pace on a fighter, with any Lua value for the seconds.
func (l *EncounterLaw) setPref(i, s int, lit string) {
	uid := l.slot[i][s]
	if !l.alive[uid] {
		return
	}
	want, n, ok := l.prefWant(uid, lit)
	if ok {
		l.pref[uid] = n
		l.st.hit("pref/set")
	}
	l.want("set_pace "+lit, l.ev(fmt.Sprintf(
		"local ok, why = ES[%d].set_pace(FS[%d], %s) return tostring(ok) .. ':' .. tostring(why)", i+1, uid, lit)), want)
}

// link cuts or restores a fighter's link: the field the std present() reads.
func (l *EncounterLaw) link(i, s int, down bool) {
	uid := l.slot[i][s]
	if !l.alive[uid] {
		return
	}
	if l.away[uid] != down {
		l.st.hit(map[bool]string{true: "link/down", false: "link/up"}[down])
	}
	l.away[uid] = down
	l.ev(fmt.Sprintf("FS[%d].linkdead = %v return 1", uid, down))
}

// linkOdd gives a fighter a link field that is not true: the std present() says it is there.
func (l *EncounterLaw) linkOdd(i, s int) {
	if uid := l.slot[i][s]; l.alive[uid] {
		l.away[uid] = false
		l.st.hit("present/linkodd")
		l.ev(fmt.Sprintf("FS[%d].linkdead = 'yes' return 1", uid))
	}
}

// resetPres gives a fighter back its link and no saved pace, for a scenario's calm start.
func (l *EncounterLaw) resetPres(uid int) {
	if l.away[uid] {
		l.away[uid] = false
		l.ev(fmt.Sprintf("FS[%d].linkdead = false return 1", uid))
	}
	if l.pref[uid] != 0 {
		l.pref[uid] = 0
		l.ev(fmt.Sprintf("ES[1].set_pace(FS[%d], 0) return 1", uid))
	}
}

// reset puts every hook of an encounter back to its default.
func (l *EncounterLaw) reset(i int) {
	l.m[i] = &encM{idx: i, mode: l.m[i].mode, speed: l.m[i].speed, round: l.m[i].round, quiet: l.m[i].quiet,
		floor: l.m[i].floor, due: l.m[i].due, running: l.m[i].running, list: l.m[i].list, fresh: l.m[i].fresh,
		pend: l.m[i].pend, log: l.m[i].log, ev: l.m[i].ev, uids: l.m[i].uids, starts: l.m[i].starts, gen: l.m[i].gen,
		calm: 3, cap: 20, lenF: 2, lenS: 6, awayN: 3, missed: l.m[i].missed}
	l.ev(fmt.Sprintf(`local E = ES[%d]
	  E.faila, E.failr, E.failm, E.failp, E.failj, E.fails, E.failop, E.faile, E.failrf = nil, nil, nil, nil, nil, nil, nil, nil, nil
	  E.faill, E.failcap, E.failcalm, E.faild, E.diffnil, E.defc, E.calmnil, E.plain = nil, nil, nil, nil, nil, nil, nil, nil
	  E.lennil, E.lenstr, E.capnil, E.capstr = nil, nil, nil, nil
	  E.failpres, E.failar, E.failab, E.failbk, E.faildr, E.awaynil, E.awayn, E.presodd = nil, nil, nil, nil, nil, nil, nil, nil
	  E.re, E.again, E.calm, E.cap, E.lens, E.lenf = nil, nil, nil, nil, nil, nil
	  return 1`, i+1))
}

// aligned scenarios start from a fresh fight, so the second of each round is known.
var encAligned = map[string]bool{"suppressed": true, "cap": true, "fraction": true, "pace2": true, "pace6": true, "quiet2": true,
	"edgedestroy": true, "edgeadd": true, "edgeremove": true, "badjoin": true, "badspeed": true, "badop": true,
	"badend": true, "rfinish": true, "rremove": true, "rrestart": true, "radd": true, "calm1": true, "calm5": true, "rkill": true,
	"badrestart": true, "restartpace": true, "plain": true, "deffalse": true, "defnil": true, "badlength": true, "badlengthd": true, "badcap": true, "badcalm": true, "baddefault": true,
	"diffnil": true, "defaults": true, "fraclen": true, "tinylen": true, "capexact": true, "capover": true,
	"fastmode": true, "slowmode": true, "fastpace": true, "slowpace": true, "afteradd": true, "afterdestroy": true,
	"prestart": true, "chooselost": true, "rfinishr": true, "rfinishm": true, "rfinishmr": true, "rfinishp": true,
	"bogusmode": true, "nilmode": true, "chosenraise": true, "badmeleepace": true, "dact": true, "dround": true, "dmelee": true, "readd": true, "cooldown": true, "held": true,
	"rfinishpr": true, "rfinishcr": true, "badlengthds": true, "badlengthone": true, "badcapone": true, "calmnil": true, "rfinishadd": true,
	"chosenfalse": true, "pacejunk": true, "calm0": true, "unstarted": true, "bare": true, "neglen": true, "capneg": true,
	"lennil": true, "lenstr": true, "capnil": true, "capstr": true, "capjunkfree": true, "foreignremove": true,
	"prefpace": true, "prefmid": true, "prefhook": true, "prefplain": true, "prefcap": true, "prefrange": true,
	"awaydrop": true, "awayback": true, "awaypace": true, "awayprefpace": true, "awaydestroy": true, "awayjoin": true,
	"awaychoice": true, "awayn1": true, "awaynilpres": true, "awayyes": true, "awayactn0": true, "awaydestroyself": true, "awayn0": true, "awayn5": true, "awaynil": true, "awaycross": true, "awayall": true,
	"badpres": true, "badpresstart": true, "badabsent": true, "badback": true, "baddrop": true, "badar": true,
	"awayrfinish": true, "awayremove": true, "awayhookabs": true, "awayhookback": true, "awayhookdef": true, "awaytwo": true, "awayact": true,
	"awaystr": true, "calmfin": true, "speedfin": true, "startpace": true, "quietstart": true, "prefnpc": true}

// encPlayer are the scenarios that need slot 0 to be a player (an odd uid): only a player has a saved pace.
var encPlayer = map[string]bool{"prefpace": true, "prefmid": true, "prefhook": true, "prefplain": true, "prefcap": true,
	"prefrange": true, "awayprefpace": true, "awaydrop": true, "awayback": true, "awayjoin": true}

// encModes are the scenarios that start the fight in a mode of the game, not two-speed (R32, R33).
var encModes = map[string]string{"fastmode": "fast", "fastpace": "fast", "slowmode": "slow", "slowpace": "slow",
	"bogusmode": "bogus", "nilmode": "nil"} // a value the PRD does not list: fixed and slow

func (l *EncounterLaw) scenario(i int, full string) {
	// A kind ending in +r also starts the fight again from on_end, so that what the broken hook
	// ended is a new fight, and one that did not hold the old round's state (R80, R81). A fighter
	// added after it checks that the round left nothing marked as running.
	kind, again := strings.CutSuffix(full, "+r")
	l.st.hit("scenario/" + full)
	l.reset(i)
	if encAligned[kind] {
		l.finishNow(1 - i) // nobody is held by the other fight, so all three are in
		if l.m[i].running {
			l.finishNow(i)
		}
	}
	m := l.m[i]
	for encPlayer[kind] && l.slot[i][0]%2 == 0 { // slot 0 is a player (an odd uid): only a player has a saved pace
		if l.alive[l.slot[i][0]] {
			l.destroy(l.slot[i][:], 0)
		}
		l.spawn(i, 0)
	}
	if kind == "plain" { // the std defaults of in_melee, pace, act, on_round and on_join, with nothing of the game's
		m.plain = true
		l.ev(fmt.Sprintf("ES[%d].plain = true return 1", i+1))
	}
	for s := range 3 { // everyone alive, in it, and a calm start
		if uid := l.slot[i][s]; !l.alive[uid] {
			l.spawn(i, s)
			l.st.hit("respawn")
		}
		if (kind == "newcomer" || kind == "edgeadd" || kind == "badjoin" || kind == "radd" || kind == "afteradd" || kind == "rfinishadd" || kind == "readd" || kind == "plain" || kind == "awayjoin" || again) && s == 2 {
			continue
		}
		if !l.memberOf(m, l.slot[i][s]) {
			l.addF(i, s)
		}
		l.flag(i, s, false)
		l.setPace(i, s, "nil")
		l.resetPres(l.slot[i][s])
	}
	if !m.running && kind != "prestart" && kind != "badpresstart" && kind != "unstarted" {
		mode := "two-speed"
		if md, ok := encModes[kind]; ok {
			mode = md
		}
		l.startF(i, mode)
	}
	if again {
		l.setRe(i, "restart", 0)
	}
	switch kind {
	case "brawl":
		l.flag(i, 0, true)
		l.chooseF(i, 0, "aim")
		l.chooseF(i, 1, "hit")
	case "newcomer":
		if !l.memberOf(m, l.slot[i][2]) {
			l.addF(i, 2) // fresh: its pace counts from the next round (R62)
		}
		l.setPace(i, 2, "12")
	case "paced":
		l.setPace(i, 0, "8")
	case "capped":
		l.setPace(i, 1, "99")
		l.tick(7) // a round passes: the floor is looked at again and cut to the cap
	case "cap": // not slot 1, and a pace just over the cap
		l.setPace(i, 2, "20.5")
		l.tick(7)
	case "fraction": // a pace under a second, and one that is not a whole number of seconds
		l.setPace(i, 1, "0.5")
		l.tick(7)
		l.setPace(i, 0, "7.5")
		l.tick(9)
	case "suppressed": // a pace of 8 makes both speeds 8 s, so the change is not told (R61)
		l.setPace(i, 0, "8")
		l.flag(i, 1, true)
		l.tick(10)
	case "pace2": // a pace equal to the fast length
		l.setPace(i, 0, "2")
		l.flag(i, 1, true)
		l.tick(12)
	case "pace6": // a pace equal to the slow length
		l.setPace(i, 0, "6")
		l.flag(i, 1, true)
		l.tick(14)
	case "quiet2": // melee, two quiet rounds, melee again: the count starts over
		l.flag(i, 0, true)
		l.tick(6)
		l.flag(i, 0, false)
		l.tick(4)
		l.flag(i, 0, true)
		l.tick(6)
	case "edgedestroy": // a fighter is destroyed the second before the round is due
		l.tick(5)
		l.destroy(l.slot[i][:], 0)
		l.tick(2)
	case "edgeadd":
		l.tick(5)
		l.addF(i, 2)
		l.tick(8)
	case "edgeremove":
		l.tick(5)
		l.removeF(i, 0)
		l.tick(2)
	case "badjoin": // on_join raises: the fight ends and holds nobody
		l.setFail(i, 4, true)
		l.addF(i, 2)
		l.tick(7)
	case "badspeed": // on_speed raises at the change to fast
		l.setFail(i, 5, true)
		l.flag(i, 0, true)
		l.tick(8)
	case "badop": // on_pace raises when the floor changes
		l.setFail(i, 6, true)
		l.setPace(i, 0, "8")
		l.tick(8)
	case "badend": // on_end raises: only logged, and the fight still lets go
		l.setFail(i, 7, true)
		l.finishNow(i)
		l.tick(2)
	case "badrefused": // on_refused raises while a fighter of the other fight is refused
		l.setFail(i, 8, true)
		l.addUID(1-i, l.slot[1-i][0]) // make sure the other fight holds them
		l.addUID(1-i, l.slot[1-i][1])
		l.addUID(i, l.slot[1-i][0])
		l.addUID(i, l.slot[1-i][1])
		l.destroy(l.slot[1-i][:], 2) // a destroyed fighter: refused, and nobody is told
		l.addUID(i, l.slot[1-i][2])
	case "rfinish": // on_round ends its own fight
		l.setRe(i, "finish", 0)
		l.tick(7)
	case "rremove": // act removes the actor with an even id, and the others still act
		l.setRe(i, "remove", 0)
		l.tick(14)
	case "calm1", "calm5": // the game's number of quiet rounds, one and five
		l.knob(i, "calm", map[string]int{"calm1": 0, "calm5": 2}[kind])
		l.flag(i, 0, true)
		l.tick(8)
		l.flag(i, 0, false)
		l.tick(14)
	case "rkill": // act takes another fighter out: it does not act in that round
		l.setRe(i, "kill", 0)
		l.tick(14)
	case "badrestart": // act raises and on_end starts the fight again: the round stops there
		l.setFail(i, 0, true)
		l.setRe(i, "restart", 0)
		l.tick(7)
	case "restartpace": // on_pace raises once at the start, on_end starts the fight again: one clock
		l.setPace(i, 0, "8")
		l.finishNow(i)
		for s := range 3 {
			l.addF(i, s)
		}
		m.failOP, m.opOnce = true, true
		l.ev(fmt.Sprintf("ES[%d].failop = 'once' return 1", i+1))
		l.setRe(i, "restart", 0)
		l.startF(i, "two-speed")
		l.tick(14)
	case "radd": // in_melee adds a fighter: it acts from the next round
		l.flag(i, 2, true) // not asked about in the round it joins
		l.setRe(i, "add", 2)
		l.tick(14)
	case "rrestart": // on_end starts the fight again
		l.setRe(i, "restart", 0)
		l.flag(i, 0, true)
		l.tick(5)
		l.finishNow(i)
		l.tick(7)
	case "badlength": // length raises when the next round is timed: the fight ends, no timer is left
		l.setFail(i, 9, true)
		l.tick(8)
	case "badlengthd": // length raises when melee changes the speed: differs asks for it first
		l.flag(i, 0, true)
		l.setFail(i, 9, true)
		l.tick(8)
	case "badlengthds": // length raises where differs asks for it, and on_speed would raise too
		l.flag(i, 0, true)
		l.setFail(i, 9, true)
		l.setFail(i, 5, true)
		l.tick(8)
	case "badlengthone": // length raises once where differs asks, then works: the new fight lives on
		l.flag(i, 0, true)
		l.setFail(i, 9, true)
		m.lenOnce = true
		l.ev(fmt.Sprintf("ES[%d].faill = 'once' return 1", i+1))
		l.setFail(i, 5, true)
		l.tick(8)
	case "badcapone": // pace_cap raises once: the new fight that on_end starts works
		l.setFail(i, 10, true)
		m.capOnce = true
		l.ev(fmt.Sprintf("ES[%d].failcap = 'once' return 1", i+1))
		l.tick(8)
	case "calmnil": // calm_rounds answers with no number: a fast fight never slows
		l.flag(i, 0, true)
		l.tick(7)
		l.setFail(i, 14, true)
		l.flag(i, 0, false)
		l.tick(20)
	case "rfinishadd": // on_round ends the fight and on_end starts it again: in_melee is not asked
		l.setRe(i, "finishadd", 2)
		l.setRe(i, "restart", 0)
		l.tick(14)
	case "badcap": // pace_cap raises when the paces are looked at: the fight ends
		l.setFail(i, 10, true)
		l.tick(8)
	case "badcalm": // calm_rounds is asked every round of a fast fight: it raises, the fight ends
		l.flag(i, 0, true)
		l.tick(7)
		l.setFail(i, 11, true)
		l.tick(4)
	case "baddefault": // default_action raises for a fighter who chose nothing: the fight ends
		l.setFail(i, 12, true)
		l.tick(8)
	case "diffnil": // differs answers nil: the change is not told, and the fight goes on
		l.setFail(i, 13, true)
		l.flag(i, 0, true)
		l.tick(10)
	case "plain": // the std hooks: nobody is in melee, no pace, nothing is told, nothing is done (R19, R60)
		l.st.hit("plain")
		l.flag(i, 0, true) // the game's own answers are not asked
		l.setPace(i, 1, "8")
		l.tick(7)
		l.addF(i, 2) // on_join is the std one too
		l.tick(8)
	case "deffalse", "defnil": // default_action answers false (an action) or nil (none): act is given just that
		l.knob(i, "defact", map[string]int{"deffalse": 2, "defnil": 3}[kind])
		l.chooseF(i, 1, "hit")
		l.tick(14)
	case "defaults": // the game's default action is its own, and a choice still wins
		l.knob(i, "defact", 1)
		l.chooseF(i, 1, "hit")
		l.tick(14)
	case "fraclen": // 2.5 and 7.5 seconds: the clock counts 3 and 8
		l.knob(i, "length", 4)
		l.flag(i, 0, true)
		l.tick(10)
		l.flag(i, 0, false)
		l.tick(16)
	case "tinylen": // 0.5 and 3 seconds
		l.knob(i, "length", 3)
		l.flag(i, 0, true)
		l.tick(8)
		l.flag(i, 0, false)
		l.tick(8)
	case "capexact": // a pace equal to the game's cap is kept whole
		l.knob(i, "cap", 1)
		l.setPace(i, 0, "12")
		l.tick(14)
	case "capover": // a pace just over the game's cap is cut to it
		l.knob(i, "cap", 1)
		l.setPace(i, 0, "12.5")
		l.tick(14)
	case "fastmode", "slowmode", "bogusmode", "nilmode": // melee changes nothing, and neither does calm (R32)
		l.flag(i, 0, true)
		l.setPace(i, 1, "8") // a pace in a fixed mode of the game that the PRD does not list too
		l.tick(14)
		l.flag(i, 0, false)
		l.tick(30)
	case "fastpace", "slowpace": // a pace holds in a fixed mode too (R33)
		l.flag(i, 0, true)
		l.setPace(i, 1, "8")
		l.tick(14)
		l.flag(i, 0, false)
		l.setPace(i, 1, "12")
		l.tick(26)
	case "afteradd": // added in the second the round resolved: it acts from the next one
		l.tick(6)
		l.st.hit("edge/add-after-round")
		l.addF(i, 2)
		l.tick(8)
	case "afterdestroy": // destroyed in the second the round resolved
		l.tick(6)
		l.st.hit("edge/destroy-after-round")
		l.destroy(l.slot[i][:], 0)
		l.tick(8)
	case "prestart": // a choice made before the fight starts is dropped by start
		l.chooseF(i, 0, "early")
		l.startF(i, "two-speed")
		l.tick(7)
	case "chooselost": // overwrite, lost on remove, lost on destroy, then the round
		l.chooseF(i, 0, "aim")
		l.chooseF(i, 0, "hit")
		l.chooseF(i, 1, "run")
		l.removeF(i, 1)
		l.chooseF(i, 2, "two words")
		l.destroy(l.slot[i][:], 2)
		l.tick(7)
	case "rfinishr": // on_round ends the fight and on_end starts it again: the round stops there (R80, R81)
		l.setRe(i, "finish", 0)
		l.setRe(i, "restart", 0)
		l.tick(14)
	case "rfinishm", "rfinishmr": // the first melee check ends the fight
		l.setRe(i, "finishm", 0)
		if kind == "rfinishmr" {
			l.setRe(i, "restart", 0)
		}
		l.tick(14)
	case "rfinishp", "rfinishpr": // on_pace ends the fight, though melee is seen
		l.flag(i, 1, true)
		l.setRe(i, "finishp", 0)
		if kind == "rfinishpr" {
			l.setRe(i, "restart", 0)
		}
		l.setPace(i, 0, "8")
		l.tick(14)
	case "cooldown": // melee starts a short round, then three quiet rounds slow the fight again
		l.flag(i, 0, true)
		l.tick(8)
		l.flag(i, 0, false)
		l.tick(10)
	case "held": // a pace of 8 keeps both speeds at 8 s, so the change is not told (R61)
		l.setPace(i, 1, "8")
		l.flag(i, 0, true)
		l.tick(18)
	case "badpace": // the pace hook raises: it counts as no pace and the fight goes on
		m.failP = true
		l.setPace(i, 0, "8")
		l.ev(fmt.Sprintf("ES[%d].failp = true return 1", i+1))
		l.tick(7)
	case "badact": // the game's act rule raises: the fight ends, told, not stuck (S17)
		m.failA = true
		l.ev(fmt.Sprintf("ES[%d].faila = true return 1", i+1))
		l.tick(7)
	case "badround":
		m.failR = true
		l.ev(fmt.Sprintf("ES[%d].failr = true return 1", i+1))
		l.tick(7)
	case "badmelee": // the melee hook raises at the next round: the fight ends, told, not stuck
		m.failM = true
		l.ev(fmt.Sprintf("ES[%d].failm = true return 1", i+1))
		l.tick(7)
	case "chosenraise": // everyone chose: default_action is not asked, so it raising changes nothing in round 1
		for s := range 3 {
			l.chooseF(i, s, "hit")
		}
		l.setFail(i, 12, true)
		l.tick(7)
	case "badmeleepace": // the pace changes in the round where the melee hook raises: the fight ends first, nothing is told
		l.setPace(i, 0, "8")
		l.setFail(i, 2, true)
		l.tick(7)
	case "dact": // act destroys the last fighter: it does not act, and the books keep it for now
		l.setPace(i, 2, "12") // a destroyed fighter's pace must not count
		l.setRe(i, "destroyact", 0)
		l.tick(14)
	case "dround": // on_round destroys the last fighter, round after round, until nobody is left
		l.setPace(i, 2, "12")
		l.setRe(i, "destroyround", 0)
		l.tick(20)
	case "dmelee": // in_melee destroys the last fighter while it asks about the first
		l.flag(i, 2, true)
		l.setPace(i, 2, "12")
		l.setRe(i, "destroymelee", 0)
		l.tick(14)
	case "readd": // the newcomer is taken out and put back by the first action of the round: it acts in it
		l.addF(i, 2)
		l.chooseF(i, 2, "hit") // its choice goes when it is taken out: back in, it holds
		l.setRe(i, "readd", 0)
		l.tick(14)
	case "rfinishcr": // on_round removes everyone and ends the fight, and on_end starts it again, empty
		l.setRe(i, "finishclear", 0)
		l.setRe(i, "restart", 0)
		l.tick(14)
	case "chosenfalse": // a choice of false is an action: act is given false, and default_action is not asked
		l.chooseF(i, 0, "false")
		l.chooseF(i, 1, "hit")
		l.tick(7)
	case "pacejunk": // a pace that is a string (even '5'), true, a table, below 1 or negative is no pace (R28)
		l.setPace(i, 0, "'5'")
		l.setPace(i, 1, "true")
		l.setPace(i, 2, "{}")
		l.tick(7)
		l.setPace(i, 0, "-3")
		l.setPace(i, 1, "'x'")
		l.tick(7)
	case "calm0": // calm_rounds 0 counts as 1: a fight with melee stays fast, and slows after one quiet round
		l.knob(i, "calm", 3)
		l.flag(i, 0, true)
		l.tick(8)
		l.flag(i, 0, false)
		l.tick(8)
	case "unstarted": // filled and never started, then ended: the fighters go, nobody is told (R98)
		l.finishNow(i)
		l.tick(2)
		l.startF(i, "two-speed") // and it starts again, empty
		l.tick(7)
	case "bare": // finish() with no reason: on_end is given nil
		l.tick(3)
		l.finishBare(i)
		l.tick(2)
	case "neglen": // a length of -3: a round lasts a second at least
		l.knob(i, "length", 5)
		l.flag(i, 0, true)
		l.tick(8)
		l.flag(i, 0, false)
		l.tick(8)
	case "foreignremove": // remove of a fighter that the other fight holds: the other fight keeps it (R55)
		l.removeF(i, 0)
		l.addUID(1-i, l.slot[i][0])
		l.removeF(i, 0)
		l.tick(7)
	case "capneg": // a cap below 1: every pace is cut to it, so there is no floor
		l.knob(i, "cap", 3)
		l.setPace(i, 0, "12")
		l.tick(14)
	case "lennil", "lenstr": // length answers nil or a string: the fight ends as if the hook raised
		if kind == "lenstr" { // melee: differs asks for the length first
			l.flag(i, 0, true)
		}
		l.setFail(i, map[string]int{"lennil": 15, "lenstr": 16}[kind], true)
		l.tick(8)
	case "capnil", "capstr": // pace_cap answers nil or a string, and a pace has to be cut to it
		l.setPace(i, 0, "8")
		l.setFail(i, map[string]int{"capnil": 17, "capstr": 18}[kind], true)
		l.tick(8)
	case "capjunkfree": // the same, but nobody has a pace: nothing asks the cap
		l.setFail(i, 17, true)
		l.flag(i, 0, true)
		l.tick(14)
	case "prefpace": // a saved pace holds the fight to it, and 0 takes it away (R28, R60)
		l.setPref(i, 0, "8")
		l.tick(7)
		l.setPref(i, 0, "0")
		l.tick(10)
		l.setPref(i, 0, "20")
		l.tick(22)
	case "prefmid": // a change in the middle of a round waits for the next one (R62)
		l.setPref(i, 0, "12")
		l.tick(3)
		l.setPref(i, 0, "4")
		l.tick(3)
		l.setPref(i, 0, "1")
		l.tick(8)
		l.setPref(i, 0, "7")
		l.tick(12)
	case "prefhook": // the game's own pace() answer wins over the saved one, and gives way when it has none
		l.setPref(i, 0, "12")
		l.setPace(i, 0, "3")
		l.tick(7)
		l.setPace(i, 0, "nil")
		l.tick(14)
	case "prefplain": // the std pace() reads the saved pace and nothing else
		l.setPref(i, 0, "9")
		l.setPace(i, 1, "15") // a hook answer the std pace() never sees
		l.tick(14)
	case "prefcap": // a saved pace is cut to the game's cap, like any pace
		l.knob(i, "cap", 0)
		l.setPref(i, 0, "20")
		l.tick(14)
	case "prefrange": // whole seconds from 0 to 20 and nothing else, and only a player has a pace
		for _, lit := range []string{"1", "20", "21", "0", "-1", "2.5", "'8'", "nil", "{}", "true", "100"} {
			l.setPref(i, 0, lit)
		}
		l.setPref(i, 1, "8")                                     // an NPC or a player: the model knows
		for _, junk := range []string{"nil", "'x'", "5", "{}"} { // not an object: no fighter, so no pace, and no error
			l.st.hit("pref/junk-fighter")
			l.want("set_pace "+junk, l.ev(fmt.Sprintf(
				"local ok, why = ES[%d].set_pace(%s, 8) return tostring(ok) .. ':' .. tostring(why)", i+1, junk)), "false:Only players have a pace.")
		}
		l.tick(14)
	case "awaydrop": // gone for good: it holds position three rounds, then drops out; the others are told
		l.link(i, 1, true)
		l.tick(26)
	case "awayback": // gone for a round, then back: it resumes
		l.link(i, 1, true)
		l.tick(7)
		l.link(i, 1, false)
		l.tick(14)
	case "awaypace": // the longest pace is a gone fighter's: the floor ignores it, then counts it again
		l.setPace(i, 1, "12")
		l.setPace(i, 2, "5")
		l.tick(7)
		l.link(i, 1, true)
		l.tick(14)
		l.link(i, 1, false)
		l.tick(20)
	case "awayprefpace": // the same with a saved pace
		l.setPref(i, 0, "15")
		l.tick(7)
		l.link(i, 0, true)
		l.tick(13)
		l.link(i, 0, false)
		l.tick(20)
	case "awaydestroy": // destroyed while gone: it leaves like any destroyed fighter (R82)
		l.link(i, 1, true)
		l.tick(7)
		l.destroy(l.slot[i][:], 1)
		l.tick(14)
	case "awayjoin": // added while gone: it acts from the next round, holding position
		l.link(i, 2, true)
		l.tick(2)
		l.addF(i, 2)
		l.tick(26)
	case "awaychoice": // a choice made before the link died is not used
		l.chooseF(i, 1, "hit")
		l.link(i, 1, true)
		l.tick(7)
		l.chooseF(i, 1, "run")
		l.tick(7)
		l.link(i, 1, false)
		l.chooseF(i, 1, "aim")
		l.tick(7)
	case "awayn1", "awayn0", "awayn5": // the game's number of rounds before a gone fighter drops out
		l.knob(i, "away", map[string]int{"awayn1": 0, "awayn0": 3, "awayn5": 2}[kind])
		l.link(i, 1, true)
		l.tick(40)
	case "awaynil": // absent_rounds answers nothing: a gone fighter stays for ever
		l.setFail(i, 24, true)
		l.link(i, 1, true)
		l.tick(40)
	case "awaystr": // absent_rounds answers a string: the same, and no round raises
		l.setFail(i, 24, true)
		l.ev(fmt.Sprintf("ES[%d].awaynil = 'str' return 1", i+1))
		l.link(i, 1, true)
		l.tick(40)
	case "calmfin": // calm_rounds ends the fight from inside and answers 0: the round stops, the new fight is not slowed
		l.knob(i, "calm", 3)
		l.setRe(i, "finishc", 0)
		l.setRe(i, "restart", 0)
		l.flag(i, 0, true)
		l.tick(14)
	case "speedfin": // on_speed empties and ends the fight, and on_end starts it again: the round stops, the new fight is not ended
		l.setRe(i, "finishspeed", 0)
		l.setRe(i, "restart", 0)
		l.flag(i, 0, true)
		l.tick(14)
	case "startpace": // on_pace ends the fight inside start(), on_end starts it again: the outer start stops there
		l.finishNow(i)
		for s := range 3 {
			l.addF(i, s)
		}
		l.setPace(i, 0, "8")
		l.setRe(i, "finishp1", 0)
		l.setRe(i, "restart", 0)
		m.failL, m.lenOnce, m.lenSkip = true, true, true // a second timer would ask length again, and it raises
		l.ev(fmt.Sprintf("ES[%d].faill = 'second' return 1", i+1))
		l.startF(i, "two-speed")
		l.tick(14)
	case "quietstart": // quiet rounds, the fight ends and starts again fast: the count starts over
		l.tick(25)
		l.finishNow(i)
		for s := range 3 {
			l.addF(i, s)
		}
		l.startF(i, "fast")
		l.setMode(i, "two-speed")
		l.tick(5)
	case "prefnpc": // a saved pace written on an NPC is not a pace (R60)
		for s := range 3 {
			if u := l.slot[i][s]; u%4 == 2 && l.alive[u] {
				l.st.hit("pref/npc-direct")
				l.ev(fmt.Sprintf("load_object('lode/util/prefs').set(FS[%d], 'pace', 15) return 1", u))
			}
		}
		l.tick(8)
	case "awaycross": // a gone fighter still holds its place (R55), and is free once it dropped out
		l.link(i, 1, true)
		l.addUID(1-i, l.slot[i][1])
		l.tick(26)
		l.addUID(1-i, l.slot[i][1])
		l.tick(7)
	case "awayall": // everybody is gone: all drop out, and the fight is empty
		for s := range 3 {
			l.link(i, s, true)
		}
		l.tick(26)
	case "awaytwo": // two gone together, one back before it dropped
		l.link(i, 0, true)
		l.link(i, 1, true)
		l.tick(7)
		l.link(i, 0, false)
		l.tick(26)
	case "awayrfinish": // a fight that ends and starts again forgets who was gone
		l.link(i, 1, true)
		l.setRe(i, "restart", 0)
		l.tick(7)
		l.finishNow(i)
		l.tick(14)
	case "awayremove": // taken out while gone: the count goes with it, and it can join again
		l.link(i, 1, true)
		l.tick(7)
		l.removeF(i, 1)
		l.addF(i, 1)
		l.tick(14)
	case "awayact": // a rule of the game takes the gone actor out of the fight as it acts
		l.setRe(i, "remove", 0)
		l.link(i, 1, true)
		l.link(i, 2, true)
		l.tick(26)
	case "awaynilpres": // present answers nil, 0 or a string for a dead link: only false is gone, so it is there
		l.setPace(i, 1, "12") // its pace counts in the floor while it is there
		l.link(i, 1, true)
		for _, v := range []int{1, 2, 3} {
			l.knob(i, "presodd", v)
			l.tick(7)
		}
		l.knob(i, "presodd", 0) // false again: now it is gone, and its pace stops counting
		l.tick(26)
	case "awayyes": // a link field that is not true is no dead link: there, and its pace counts
		l.setPace(i, 1, "12")
		l.linkOdd(i, 1)
		l.tick(14)
		l.link(i, 1, true)
		l.tick(14)
	case "awayactn0": // a rule takes a gone actor out as it acts and the limit is 0: no drop is told for it
		l.knob(i, "away", 3)
		l.setRe(i, "remove", 0)
		l.link(i, 1, true)
		l.link(i, 2, true)
		l.tick(14)
	case "awayhookabs": // on_absent takes the gone actor out: it does not act (R82)
		l.setRe(i, "hookabs", 0)
		l.link(i, 1, true)
		l.link(i, 2, true)
		l.tick(14)
	case "awayhookback": // on_back takes the returning actor out: it does not act
		l.setRe(i, "hookback", 0)
		l.link(i, 1, true)
		l.link(i, 2, true)
		l.tick(7)
		l.link(i, 1, false)
		l.link(i, 2, false)
		l.chooseF(i, 1, "hit") // a choice skips default_action, so only the check after on_back stops the act
		l.chooseF(i, 2, "hit")
		l.tick(14)
	case "awayhookdef": // default_action takes the actor out: it does not act
		l.setRe(i, "hookdef", 0)
		l.tick(14)
	case "awaydestroyself": // a gone actor is destroyed during its own act: it is not told as dropped
		l.knob(i, "away", 0)
		l.setRe(i, "destroyself", 0)
		l.link(i, 1, true)
		l.link(i, 2, true)
		l.tick(14)
	case "badpresstart": // present raises where the paces are first looked at
		l.setFail(i, 19, true)
		l.startF(i, "two-speed")
		l.tick(7)
	case "badpres": // present raises when the first fighter's turn comes; nothing after it may run
		l.setFail(i, 19, true)
		l.setFail(i, 12, true) // default_action would raise too, and leave a second log line
		l.chooseF(i, 0, "hit") // and a choice would be acted on
		l.tick(8)
	case "badabsent": // on_absent raises when a fighter is first noticed gone; nothing after it may run
		l.setFail(i, 21, true)
		l.setFail(i, 12, true)
		l.chooseF(i, 0, "hit") // the others chose: default_action is asked only for the gone one
		l.chooseF(i, 2, "hit")
		l.link(i, 1, true)
		l.tick(8)
	case "badback": // on_back raises when a gone fighter is back
		l.setFail(i, 22, true)
		l.link(i, 1, true)
		l.tick(7)
		l.link(i, 1, false)
		l.setFail(i, 12, true) // nothing after the hook may run: not the default action, not the choice
		l.chooseF(i, 0, "hit")
		l.chooseF(i, 1, "hit")
		l.chooseF(i, 2, "hit")
		l.tick(7)
	case "baddrop": // on_dropped raises when a gone fighter drops out
		l.setFail(i, 23, true)
		l.knob(i, "away", 0)
		l.link(i, 1, true)
		l.tick(14)
	case "badar": // absent_rounds raises when a gone fighter is asked about
		l.setFail(i, 20, true)
		l.link(i, 1, true)
		l.tick(8)
	}
	if again {
		l.addF(i, 2)
		l.tick(10)
	}
}

// encKinds weighs every kind alike: each distinct kind is in the list encKindWeight times, so the old ones
// are not crowded out by the new ones and each is reached often enough on every run.
var encKinds = func() []string {
	var out []string
	seen := map[string]bool{}
	for _, k := range slices.Concat(encOldKinds, encPresKinds) {
		if !seen[k] {
			seen[k] = true
			out = append(out, slices.Repeat([]string{k}, encKindWeight)...)
		}
	}
	// a few that the counts need more of
	for _, k := range []string{"afterdestroy", "capjunkfree", "capneg", "chosenfalse"} {
		out = append(out, slices.Repeat([]string{k}, encKindWeight-1)...)
	}
	return out
}()

const encKindWeight = 3

var encOldKinds = []string{"brawl", "newcomer", "paced", "capped", "badmelee", "cooldown", "held", "badpace", "badact", "badround",
	"suppressed", "cap", "fraction", "pace2", "pace6", "quiet2", "edgedestroy", "edgeadd", "edgeremove",
	"badjoin", "badspeed", "badop", "badend", "badrefused", "rfinish", "rremove", "rrestart", "radd", "calm1", "calm5", "rkill", "badrestart", "restartpace",
	"badlength", "badlengthd", "badcap", "badcalm", "baddefault", "diffnil", "defaults", "fraclen", "tinylen", "capexact", "capover",
	"fastmode", "slowmode", "fastpace", "slowpace", "afteradd", "afterdestroy", "prestart", "chooselost", "rfinishr",
	"rfinishm", "rfinishmr", "rfinishp", "rfinishpr", "rfinishcr", "badlengthds", "badlengthone", "badcapone", "calmnil", "rfinishadd", "badlengthds+r", "badlengthone+r", "badcapone+r",
	"badlength+r", "badlengthd+r", "badcap+r", "badcalm+r", "baddefault+r", "badspeed+r", "badop+r", "badmelee+r",
	"badround+r", "badjoin+r", "badpace+r", "badact+r", "bogusmode", "nilmode", "chosenraise", "badmeleepace", "dact", "dround", "dmelee", "readd", "dact+r", "dround+r", "dmelee+r", "readd+r",
	"plain", "deffalse", "defnil", "chosenfalse", "pacejunk", "calm0", "unstarted", "bare", "neglen", "capneg",
	"lennil", "lenstr", "capnil", "capstr", "capjunkfree", "foreignremove", "foreignremove", "lennil+r", "lenstr+r", "capnil+r", "capstr+r",
	// the ones a random run reaches too seldom to be sure of
	"readd+r", "readd+r", "rkill", "rkill", "dround+r", "dround+r", "quiet2", "plain",
	"chosenfalse", "pacejunk", "calm0", "calm0", "unstarted", "unstarted", "bare", "tinylen", "tinylen", "rfinishp", "rfinishp", "rfinishadd", "rfinishadd",
	"neglen", "capneg", "lennil", "lenstr", "capnil", "capstr", "capjunkfree",
	// more of the older ones that the new kinds would otherwise crowd out
	"badact", "badact", "badmelee", "badmelee", "badpace", "badpace", "badround", "badround", "chooselost", "chooselost",
	"prestart", "prestart", "afteradd", "afteradd", "afterdestroy", "afterdestroy", "fastmode", "fastmode", "fastmode",
	"badrefused", "badrefused", "badrefused", "capjunkfree", "capjunkfree"}

// encPresKinds are the kinds for the saved pace and the gone fighter (U3: R28, R60, R62, "Leaving or
// disconnecting"). The list is used three times over, so each is reached often enough on every run.
var encPresKinds = []string{
	"prefpace", "prefmid", "prefhook", "prefplain", "prefcap", "prefrange", "prefrange", "awaydrop", "awayback", "awaypace",
	"awayprefpace", "awaydestroy", "awayjoin", "awaychoice", "awayn1", "awayn0", "awayn5", "awaynil", "awaycross", "awayall",
	"awaytwo", "awayrfinish", "awayremove", "awayact", "awaynilpres", "awayyes", "awayactn0", "awaydestroyself", "awayhookabs", "awayhookback", "awayhookdef", "awaystr", "calmfin", "calmfin", "speedfin", "speedfin", "startpace", "startpace", "quietstart", "quietstart", "prefnpc", "prefnpc", "badpres", "badabsent", "badback", "baddrop", "badar", "badpresstart",
	"badpres+r", "badabsent+r", "badback+r", "baddrop+r", "badar+r", "awayn1+r", "awaydrop+r", "awayall+r",
	"awaydrop+r", "awayall+r", "badabsent+r", "badpresstart"}

func (l *EncounterLaw) chooseF(i, s int, a string) {
	m, uid := l.m[i], l.slot[i][s]
	want := l.memberOf(m, uid)
	lua := fmt.Sprintf("choose(FS[%d], %q)", uid, a)
	switch a {
	case "nil":
		lua = fmt.Sprintf("choose(FS[%d], nil)", uid)
	case "false": // the boolean: only nil is no choice, so it is an action and is logged as "false"
		lua = fmt.Sprintf("choose(FS[%d], false)", uid)
	}
	if want {
		if _, had := m.pend[uid]; had && a != "nil" {
			l.st.hit("choose/overwrite")
		}
		if a == "nil" {
			delete(m.pend, uid)
		} else {
			m.pend[uid] = a
		}
		l.st.hit("choose")
		if !m.running {
			l.st.hit("choose/before-start") // start drops it
		}
	} else {
		l.st.hit("choose/refused")
	}
	l.want("choose", l.call(i, lua), fmt.Sprint(want))
}

func (l *EncounterLaw) call(i int, call string) string {
	return l.ev(fmt.Sprintf("return tostring((ES[%d]:%s))", i+1, call))
}

// callR keeps both answers: "true:nil", or "false:" and the reason.
func (l *EncounterLaw) callR(i int, call string) string {
	return l.ev(fmt.Sprintf("local ok, why = ES[%d]:%s return tostring(ok) .. ':' .. tostring(why)", i+1, call))
}

func (l *EncounterLaw) want(what, got, want string) {
	if got != want {
		l.failf("%s: lib %s, model %s", what, got, want)
	}
}

func (l *EncounterLaw) memberOf(m *encM, uid int) bool {
	return slices.Contains(m.list, uid)
}

// dump is the model's one line for an encounter, in the same form as DUMP in the Lua.
func (l *EncounterLaw) dump(m *encM) string {
	ids := make([]string, len(m.list))
	for k, u := range m.list {
		ids[k] = "d"
		if l.alive[u] {
			ids[k] = strconv.Itoa(u)
		}
	}
	heard := make([]string, len(m.uids))
	for k, u := range m.uids {
		if l.alive[u] {
			h := l.heard[u]
			pt := l.ptext[u]
			if pt == "" {
				pt = "-"
			}
			w := l.words[u]
			for x := range w {
				if w[x] == "" {
					w[x] = "-"
				}
			}
			heard[k] = fmt.Sprintf("%d:%d.%d.%d.%d.%d.%d.%d.%d.%d=%s~%s", u, h[0], h[1], h[2], h[3], h[4], h[5], h[6], h[7], h[8], pt, strings.Join(w[:], "~"))
		} else {
			heard[k] = fmt.Sprintf("%d:x", u)
		}
	}
	return strings.Join([]string{fmt.Sprint(m.running), fmt.Sprint(m.round), m.speed, strings.Join(m.log, ","),
		strings.Join(ids, ","), strings.Join(heard, " "), strconv.FormatFloat(m.floor, 'g', -1, 64), "0", "true", strings.Join(m.ev, ","), l.missedOf(m)}, "|")
}

// missedOf is the model's answer to which fighters have missed rounds, in the form of MISSED.
func (l *EncounterLaw) missedOf(m *encM) string {
	var out []string
	stale := 0
	for _, u := range m.uids {
		if n, ok := m.missed[u]; ok && l.alive[u] {
			out = append(out, fmt.Sprintf("%d=%d", u, n))
		}
	}
	for u := range m.missed { // the count of a destroyed fighter, also one of the other fight's
		if !l.alive[u] {
			stale++
		}
	}
	if stale > 0 {
		out = append(out, fmt.Sprintf("stale=%d", stale))
	}
	return strings.Join(out, ",")
}

// parseHeard reads the heard field of a DUMP line: uid -> counts, destroyed fighters left out.
func parseHeard(s string) map[int][9]int {
	out := map[int][9]int{}
	for _, tok := range strings.Fields(s) {
		uid, rest, _ := strings.Cut(tok, ":")
		if rest == "x" {
			continue
		}
		rest, _, _ = strings.Cut(rest, "=") // dump compares the words of the pace message in full
		var c [9]int
		for k, n := range strings.Split(rest, ".") {
			c[k], _ = strconv.Atoi(n)
		}
		id, _ := strconv.Atoi(uid)
		out[id] = c
	}
	return out
}

// verify compares the lib with the model, and checks the rules that need no model: in one fight
// a fighter acts once per round and rounds never go back (R18, R40); a fighter is in one list
// (R55, S47); the floor is never over the cap and no round is shorter than the floor (R28, R60,
// R61); a fast round is never longer than a slow one; no fighter hears the same thing twice in
// one second; the pending choices belong to fighters in the list (R55); and the daemon's books
// hold what the model says after every second. inTick is true when a second has just passed.
func (l *EncounterLaw) verify(inTick bool) {
	all := strings.Split(l.ev("return ALL()"), "#")
	if got, want := all[0], l.owners(); got != want {
		l.failf("the registry differs after %d s:\n lib   %s\n model %s", l.now, got, want)
	}
	if got, want := all[1], strconv.Itoa(len(l.books)); got != want {
		l.failf("the books hold %s entries after %d s, the model %s", got, l.now, want)
	}
	if got, want := all[4], l.refs(); got != want {
		l.failf("on_refused was told %q after %d s, the model %q", got, l.now, want)
	}
	// Each running fight has exactly one timer and an ended one has none: a leaked timer would fire
	// into a later fight and make it act twice (R80, R81).
	running := 0
	for _, m := range l.m {
		if m.running {
			running++
		}
	}
	if got := l.h.timers() - l.baseTimer; got != running {
		l.failf("%d timers pending after %d s, %d fights running", got, l.now, running)
	}
	// Every hook that raised left one log line, and nothing else was logged: S17 and the builder's only clue.
	want := slices.Clone(l.logs)
	slices.Sort(want)
	if got, want := l.libLogs(), strings.Join(want, ","); got != want {
		l.failf("the log differs after %d s:\n lib   %s\n model %s", l.now, got, want)
	}
	lists := map[string]int{}
	for i := range 2 {
		got := all[2+i]
		f := strings.Split(got, "|")
		for _, id := range strings.Split(f[4], ",") {
			if id == "" || id == "d" {
				continue
			}
			if j, twice := lists[id]; twice { // R55, S47: read from the lists, not from the model
				l.failf("fighter %s is in encounter %d and %d at once", id, j, i+1)
			}
			lists[id] = i + 1
		}
		if want := l.dump(l.m[i]); got != want {
			l.failf("encounter %d differs after %d s:\n lib   %s\n model %s", i+1, l.now, got, want)
		}
		if f[7] != "0" || f[8] != "true" {
			l.failf("encounter %d: %s pending choices outside the list, fast round not longer than slow: %s", i+1, f[7], f[8])
		}
		l.properties(i, f, inTick)
		// Without the model: in one fight a fighter acts once per round and rounds never go back.
		m := l.m[i]
		for k, from := range m.starts {
			to := len(m.log)
			if k+1 < len(m.starts) {
				to = m.starts[k+1]
			}
			seen, last := map[string]bool{}, 0
			for _, e := range m.log[from:to] {
				p := strings.SplitN(e, ":", 3)
				r, _ := strconv.Atoi(p[0])
				if seen[p[0]+":"+p[1]] || r < last {
					l.failf("encounter %d: fighter %s acts twice in round %s, or the round went back: %v", i+1, p[1], p[0], m.log[from:to])
				}
				seen[p[0]+":"+p[1]], last = true, r
			}
		}
	}
}

// properties are the checks that read the lib's own numbers and the clock, not the model's.
func (l *EncounterLaw) properties(i int, f []string, inTick bool) {
	m, pv := l.m[i], &l.prev[i]
	running := f[0] == "true"
	round, _ := strconv.Atoi(f[1])
	floor, _ := strconv.ParseFloat(f[6], 64)
	heard := parseHeard(f[5])
	same := pv.set && pv.running && running && pv.starts == len(m.starts)
	if inTick && same && round == pv.round+1 {
		l.st.hit("property/round")
		if float64(l.now-pv.at) < pv.floor {
			l.failf("encounter %d: a round lasted %d s, the floor was %g", i+1, l.now-pv.at, pv.floor)
		}
		if floor > max(m.cap, 0) { // a cap of nothing or less gives no floor
			l.failf("encounter %d: the floor %g is over the cap %g", i+1, floor, m.cap)
		}
		pv.at = l.now
	}
	total := len(l.m[0].starts) + len(l.m[1].starts)
	if inTick && pv.set && pv.total == total {
		for uid, c := range heard {
			for _, k := range []int{hQuick, hSlow, hPace, hOver, hNoMin} {
				if c[k]-pv.heard[uid][k] > 1 {
					l.failf("encounter %d: fighter %d heard kind %d twice in one second", i+1, uid, k)
				}
			}
		}
	}
	*pv = encPrev{set: true, running: running, round: round, at: pv.at, floor: floor, starts: len(m.starts), total: total, heard: heard}
}

// refs is the model's answer to which fight each refused fighter was told holds it, in the form of REFS.
func (l *EncounterLaw) refs() string {
	var ks []int
	for u := range l.refOther {
		ks = append(ks, u)
	}
	slices.Sort(ks)
	out := make([]string, len(ks))
	for k, u := range ks {
		out[k] = fmt.Sprintf("%d:%d", u, l.refOther[u])
	}
	return strings.Join(out, ",")
}

// ghost asks the daemon about a fighter whose encounter was destroyed: it is in none. The claim it
// makes sweeps the dead fighters out of the books, as every claim does.
func (l *EncounterLaw) ghost(int) {
	for u := range l.books {
		if !l.alive[u] {
			delete(l.books, u)
		}
	}
	l.st.hit("ghost")
	l.want("a destroyed encounter", l.ev("return GHOST()"), "true:true:true")
	l.want("a builder cloning the daemon", l.ev("return CLONEPROBE()"), "false")
}

// owners is the model's answer to "which encounter is each fighter in", in the form of OWN.
func (l *EncounterLaw) owners() string {
	var out []string
	for i := range 2 {
		for _, u := range l.m[i].uids {
			k := "-"
			if o, ok := l.owner[u]; ok && l.alive[u] {
				k = strconv.Itoa(o + 1)
			}
			out = append(out, fmt.Sprintf("%d=%s", u, k))
		}
	}
	return strings.Join(out, " ")
}

func (l *EncounterLaw) Check(c *lexlegis.C) {
	c.Verify(l.bad == "", "%s", l.bad)
	l.verify(false)
	c.Verify(l.bad == "", "%s", l.bad)
}

var encFailNames = [...]string{"faila", "failr", "failm", "failp", "failj", "fails", "failop", "faile", "failrf",
	"faill", "failcap", "failcalm", "faild", "diffnil", "calmnil", "lennil", "lenstr", "capnil", "capstr",
	"failpres", "failar", "failab", "failbk", "faildr", "awaynil"}

// setFail makes a hook of the game raise, or stops it.
func (l *EncounterLaw) setFail(i, hook int, v bool) {
	m := l.m[i]
	*[...]*bool{&m.failA, &m.failR, &m.failM, &m.failP, &m.failJ, &m.failS, &m.failOP, &m.failE, &m.failRF,
		&m.failL, &m.failC, &m.failCalm, &m.failD, &m.diffNil, &m.calmNil, &m.lenNil, &m.lenStr, &m.capNil, &m.capStr,
		&m.failPres, &m.failAr, &m.failAb, &m.failBk, &m.failDr, &m.awayNil}[hook] = v
	l.failAt[[2]int{i, hook}] = l.now
	if hook == 9 {
		m.lenSkip = false // a plain failure: the "second" way is only the scenario's
	}
	l.ev(fmt.Sprintf("ES[%d].%s = %v return 1", i+1, encFailNames[hook], v))
}

// failF is the fail action: a hook that was switched on stays on for encSticky seconds.
func (l *EncounterLaw) failF(i, hook int, v bool) {
	if at, set := l.failAt[[2]int{i, hook}]; !v && set && l.now-at < encSticky {
		l.st.hit("fail/sticky")
		return
	}
	l.setFail(i, hook, v)
}

// reenterF is the reenter action: a rule stays on for encSticky seconds too.
func (l *EncounterLaw) reenterF(i int, how string, s int) {
	if how == "none" && l.reSet[i] && l.now-l.reAt[i] < encSticky {
		l.st.hit("reenter/sticky")
		return
	}
	l.reAt[i], l.reSet[i] = l.now, true
	l.setRe(i, how, s)
}

// setRe makes a rule of the game act on its own fight (see the reenter action).
func (l *EncounterLaw) setRe(i int, how string, s int) {
	m := l.m[i]
	if how == "restart" {
		m.again = true
		l.ev(fmt.Sprintf("ES[%d].again = true return 1", i+1))
		return
	}
	m.re = how
	if how == "none" {
		m.re = ""
	}
	l.ev(fmt.Sprintf("ES[%d].re = %q return 1", i+1, m.re))
	if how == "add" || how == "finishadd" { // a fighter of this fight: another fight's timer may fire in the same second
		m.nc = l.slot[i][s]
		l.ev(fmt.Sprintf("ES[%d].nc = %d return 1", i+1, m.nc))
	}
}

// encLengths are the game's fast and slow rounds in seconds: whole, equal, and not whole (the clock
// counts whole seconds, so a part of one is a whole one). A fast round is never longer than a slow one.
var encLengths = [][2]float64{{1, 4}, {3, 10}, {5, 5}, {0.5, 3}, {2.5, 7.5}, {-3, -3}}

func (l *EncounterLaw) knob(i int, k string, v int) {
	m := l.m[i]
	l.st.hit("knob/" + k)
	switch k {
	case "away":
		m.awayN = []int{1, 2, 5, 0}[v%4]
		l.ev(fmt.Sprintf("ES[%d].awayn = %d return 1", i+1, m.awayN))
	case "presodd": // present answers nil, 0 or a string where the link is dead; 0 gives false back
		m.presOdd = v % 4
		l.ev(fmt.Sprintf("ES[%d].presodd = %s return 1", i+1, map[bool]string{true: "nil", false: strconv.Itoa(m.presOdd)}[m.presOdd == 0]))
	case "calm":
		m.calm = []int{1, 2, 5, 0}[v%4]
		l.ev(fmt.Sprintf("ES[%d].calm = %d return 1", i+1, m.calm))
	case "cap":
		m.cap = []float64{8, 12, 40, -3}[v%4]
		l.ev(fmt.Sprintf("ES[%d].cap = %g return 1", i+1, m.cap))
	case "length":
		row := encLengths[v%len(encLengths)]
		m.lenF, m.lenS = row[0], row[1]
		l.ev(fmt.Sprintf("ES[%d].lenf, ES[%d].lens = %g, %g return 1", i+1, i+1, row[0], row[1]))
	case "defact": // the game's default action: one per fighter, false, nil, not the literal "hold" (R23)
		m.defK = v % 4
		l.ev(fmt.Sprintf("ES[%d].defc = %d return 1", i+1, m.defK))
	default:
		l.reset(i)
	}
}

func (l *EncounterLaw) Actions() []lexlegis.ActionDef {
	enc := lexlegis.In("enc", gen.Int(0, 1))
	slot := lexlegis.In("slot", gen.Int(0, 2))
	acts := []lexlegis.ActionDef{
		lexlegis.Action("start", lexlegis.Inputs{enc, lexlegis.In("mode", gen.Choice([]string{"two-speed", "default", "default", "default", "default", "slow", "fast", "bogus", "nil"}))}, l.startF),
		lexlegis.Action("add", lexlegis.Inputs{enc, slot}, l.addF),
		// setmode: the game changes the mode while the fight runs (the lib reads it every round, and a
		// running fight keeps the speed it has). junk: a value that is not an object is not a fighter.
		// poke: resolve called by hand on a fight that is not running does nothing.
		lexlegis.Action("setmode", lexlegis.Inputs{enc, lexlegis.In("mode", gen.Choice([]string{"two-speed", "slow", "fast", "bogus", "nil"}))}, l.setMode),
		lexlegis.Action("junk", lexlegis.Inputs{enc, lexlegis.In("v", gen.Choice([]string{"'x'", "5", "nil", "{}", "true"}))}, l.junk),
		lexlegis.Action("poke", lexlegis.Inputs{enc}, l.poke),
		lexlegis.Action("remove", lexlegis.Inputs{enc, slot}, l.removeF),
		// cross tries to add a fighter of the other encounter: as it is (refused while that
		// fight holds it), after it was removed there, or after its fight ended (R55). The
		// "end" way is also what reaches the owner map after an end.
		lexlegis.Action("cross", lexlegis.Inputs{enc, slot, lexlegis.In("how", gen.Choice([]string{"add", "add", "add", "remove", "end", "dead", "dead", "dead"}))},
			func(i, s int, how string) {
				j := 1 - i
				switch how {
				case "remove":
					l.removeF(j, s)
				case "end":
					l.finishNow(j)
				case "dead":
					l.destroy(l.slot[j][:], s)
				}
				if how != "dead" {
					l.st.hit("cross/" + how)
				}
				if !l.alive[l.slot[j][s]] {
					l.st.hit("cross/dead") // a destroyed fighter: refused, and nobody is told
				}
				l.addUID(i, l.slot[j][s])
			}),
		lexlegis.Action("finish", lexlegis.Inputs{enc}, l.finishNow),
		lexlegis.Action("finishbare", lexlegis.Inputs{enc}, l.finishBare),
		// choose, and three times in four let the round come: a choice is only checked when it is acted on.
		lexlegis.Action("choose", lexlegis.Inputs{enc, slot, lexlegis.In("a", gen.Choice([]string{"aim", "hit", "run", "two words", "nil", "false"})),
			lexlegis.In("then", gen.Choice([]bool{false, true, true, true}))},
			func(i, s int, a string, then bool) {
				l.chooseF(i, s, a)
				if m := l.m[i]; then && m.running && l.bad == "" {
					l.st.hit("choose/then-tick")
					l.tick(max(m.due-l.now, 1))
				}
			}),
		lexlegis.Action("melee", lexlegis.Inputs{enc, slot, lexlegis.In("on", gen.Choice([]bool{true, true, false}))},
			func(i, s int, v bool) { l.flag(i, s, v) }),
		lexlegis.Action("pace", lexlegis.Inputs{enc, slot,
			lexlegis.In("lit", gen.Choice([]string{"nil", "3", "8", "12", "25", "'x'", "'8'", "'5'", "-5", "-3", "0", "true", "{}", "2", "6", "20", "20.5", "7.5", "0.5"}))},
			func(i, s int, lit string) { l.setPace(i, s, lit) }),
		lexlegis.Action("destruct", lexlegis.Inputs{enc, slot}, func(i, s int) { l.destroy(l.slot[i][:], s) }),
		lexlegis.Action("respawn", lexlegis.Inputs{enc, slot}, func(i, s int) {
			if !l.alive[l.slot[i][s]] {
				l.spawn(i, s)
				l.st.hit("respawn")
			}
		}),
		// fail makes a hook of the game raise (0 to 8 are the old ones; 9 length, 10 pace_cap, 11
		// calm_rounds, 12 default_action; 13 makes differs answer nil). A hook that was switched on
		// stays on for a few seconds, so a fight lives through rounds with it broken.
		lexlegis.Action("fail", lexlegis.Inputs{enc, lexlegis.In("hook", gen.Int(0, len(encFailNames)-1)), lexlegis.In("on", gen.Choice([]bool{false, true})),
			lexlegis.In("twice", gen.Choice([]bool{false, true}))},
			func(i, hook int, v, twice bool) {
				l.failF(i, hook, v)
				if twice { // the opposite in the same second: a hook that was switched on stays on
					l.failF(i, hook, !v)
				}
			}),
		// knob overrides the game's numbers: rounds without melee before the slow-down, the
		// pace cap, the lengths of a fast and a slow round, and the default action. "default"
		// gives them all back.
		lexlegis.Action("knob", lexlegis.Inputs{enc, lexlegis.In("k", gen.Choice([]string{"calm", "cap", "length", "length", "defact", "away", "presodd", "default"})), lexlegis.In("v", gen.Int(0, 5))}, l.knob),
		// reenter makes a rule of the game act on its own fight: on_round ends it, act removes
		// an actor with an even id (or the last fighter), in_melee adds a fighter or ends it, on_pace
		// ends it, on_end starts it again. A rule stays a few seconds before it is turned off.
		lexlegis.Action("reenter", lexlegis.Inputs{enc, lexlegis.In("how", gen.Choice([]string{"none", "none", "none", "finish", "remove", "kill", "add", "restart", "finishm", "finishp", "finishclear", "finishadd", "destroyact", "destroyround", "destroymelee", "readd", "destroyself"})),
			slot, lexlegis.In("twice", gen.Choice([]bool{false, true}))}, func(i int, how string, s int, twice bool) {
			l.reenterF(i, how, s)
			if twice { // switched off in the same second: it stays on
				l.reenterF(i, "none", s)
			}
		}),
		// pref sets a player's saved pace (set_pace: whole seconds from 0 to 20, only for a player), in the middle
		// of any round. link cuts or restores a fighter's link: it holds position while it is gone.
		lexlegis.Action("pref", lexlegis.Inputs{enc, slot, lexlegis.In("lit", gen.Choice([]string{"0", "1", "3", "8", "12", "20", "21", "-1", "2.5", "'8'", "nil", "{}", "true", "100", "5", "5", "8"}))},
			func(i, s int, lit string) { l.setPref(i, s, lit) }),
		lexlegis.Action("link", lexlegis.Inputs{enc, slot, lexlegis.In("down", gen.Choice([]bool{true, true, false}))},
			func(i, s int, down bool) { l.link(i, s, down) }),
		lexlegis.Action("ghost", lexlegis.Inputs{enc}, l.ghost),
		lexlegis.Action("tick", lexlegis.Inputs{lexlegis.In("n", gen.Int(1, 20))}, l.tick),
	}
	for k := 1; k <= 24; k++ {
		acts = append(acts, lexlegis.Action(fmt.Sprintf("tour%d", k), lexlegis.Inputs{enc, lexlegis.In("kind", gen.Choice(encKinds))}, l.scenario))
	}
	return acts
}

// encSticky is how many seconds a failing hook or a rule stays on once an action turned it on.
const encSticky = 6

func (l *EncounterLaw) tick(n int) {
	for range n {
		// Two fights due in the same second run in the order the host picks, and a hook that
		// adds a fighter of the other fight (a cross) can see the difference: follow the lib.
		first := 0
		both := l.m[0].running && l.m[1].running && l.m[0].due == l.now+1 && l.m[1].due == l.now+1
		if both {
			l.ev("ORDER = {} return 1")
		}
		l.h.advance(time.Second)
		l.now++
		if both && l.ev("return ORDER[1]") == "2" {
			first = 1
		}
		due := false
		for k := range 2 {
			due = l.step(l.m[(first+k)%2]) || due
		}
		if due {
			l.verify(true)
		} else {
			l.quiet()
		}
		if l.bad != "" {
			return
		}
	}
}

func TestEncounterLaw(t *testing.T) {
	st := &arStats{n: map[string]int{}}
	run := func() { lexlegis.Run(t, func() *EncounterLaw { return &EncounterLaw{arBase: arBase{t: t, st: st}} }) }
	arNeedMin(t, st, "EncounterLaw", run, 5, map[string]int{
		// more often than the rest: the ones the PRD leans on, and the ones a random run reaches by chance
		"pace/cap": 10, "speed/suppressed": 10, "boundary/pace=length": 10,
		"fail/length": 10, "fail/cap": 10, "fail/calm": 10, "fail/default": 10, "act/default-custom": 10,
		"choose/overwrite": 10, "choose/lost-on-remove": 10, "choose/lost-on-destroy": 10, "choose/before-start": 10,
		"act/chosen": 40, "mode/fast-melee-held": 10, "mode/slow-melee-held": 10, "mode/fast-calm-held": 10,
		"mode/fast-paced": 10, "mode/slow-paced": 10, "length/fractional": 10, "edge/add-after-round": 10,
		"edge/destroy-after-round": 10, "reenter/finishm": 10,
		"reenter/destroy-act": 10, "reenter/destroy-round": 10, "reenter/destroy-melee": 10, "remove/readd-fresh": 10,
		"fail/sticky": 5, "reenter/sticky": 5,
		"scenario/readd+r": 10, "scenario/rkill": 10, "scenario/dround+r": 10, "cross/dead": 10, "scenario/quiet2": 10,
		"start/default": 10, "scenario/plain": 10, "plain": 10, "act/default-false": 10, "act/default-nil": 10,
		"add/refused/mute": 5, "reenter/finishp": 10, "mode/bogus-paced": 10, "mode/nil-paced": 10, "setmode/running": 10, "junk": 10, "poke": 10,
		"scenario/badact": 10, "scenario/badmelee": 10, "scenario/badpace": 10, "scenario/badround": 10,
		// the last pass: each is a mutant's only way to be killed, so each must be reached on every run
		"act/chosen-false": 10, "scenario/chosenfalse": 10, "pace/junk": 10, "scenario/pacejunk": 10,
		"scenario/calm0": 10, "calm0/held": 10, "scenario/unstarted": 10, "end/unstarted": 10, "end/bare": 10, "scenario/bare": 10,
		"scenario/tinylen": 10, "scenario/rfinishp": 10, "scenario/rfinishadd": 10,
		"length/junk": 10, "fail/cap-junk": 10, "cap/junk-unseen": 10, "length/clamped": 10, "pace/cap-nonpositive": 10,
		"scenario/neglen": 10, "scenario/capneg": 10, "scenario/lennil": 10, "scenario/lenstr": 10,
		"scenario/capnil": 10, "scenario/capstr": 10, "scenario/capjunkfree": 10, "choose/lost-on-readd": 10, "remove/foreign": 10, "scenario/foreignremove": 10,
		// the saved pace and the gone fighter (U3: R28, R60, R62, "Leaving or disconnecting")
		"pref/set": 10, "pref/garbage": 10, "pref/over-cap": 10, "pref/negative": 10, "pref/fraction": 10, "pref/npc": 10, "pref/edge": 10, "pref/counted": 10, "link/down": 10, "link/up": 10, "absent/round": 10, "absent/noticed": 10, "absent/back": 10, "absent/dropped": 10, "absent/dropped-at-once": 10, "absent/never-drops": 10, "absent/choice-dropped": 10, "absent/pace-skipped": 10, "absent/highest-skipped": 10, "absent/pace-resumed": 10, "fail/present": 10, "fail/present-floor": 10, "fail/on_absent": 10, "fail/on_back": 10, "fail/on_dropped": 10, "fail/absent_rounds": 10, "knob/away": 10, "present/odd": 10, "present/odd-floor": 10, "present/linkodd": 10, "pref/junk-fighter": 10, "reenter/destroy-self": 10, "scenario/calmfin": 10, "scenario/speedfin": 10, "scenario/startpace": 10, "scenario/quietstart": 10, "scenario/awaystr": 10, "scenario/prefnpc": 10, "pref/npc-direct": 10, "add/ended": 10, "reenter/finishc": 10, "reenter/finishspeed": 10, "reenter/finishp1": 10, "length/second": 10,
		"scenario/awaynilpres": 10, "scenario/awayyes": 10, "scenario/awayactn0": 10, "scenario/awaydestroyself": 10, "reenter/hook-remove": 10, "scenario/awayhookabs": 10, "scenario/awayhookback": 10, "scenario/awayhookdef": 10},
		"start/two-speed", "start/slow", "start/fast", "start/again", "add", "add/fresh",
		"add/refused", "remove", "choose", "choose/refused", "act/hold", "act/chosen", "round", "quicken", "slow",
		"scenario/brawl", "scenario/newcomer", "scenario/suppressed", "scenario/cap", "scenario/pace2", "scenario/pace6",
		"scenario/quiet2", "scenario/edgedestroy", "scenario/edgeadd", "scenario/edgeremove", "scenario/paced",
		"scenario/capped", "scenario/fraction", "scenario/badjoin", "scenario/badspeed", "scenario/badop", "scenario/badend",
		"scenario/badrefused", "scenario/rfinish", "scenario/rremove", "scenario/rrestart", "scenario/radd", "scenario/calm1", "scenario/calm5", "scenario/rkill", "scenario/badrestart", "scenario/restartpace", "reenter/kill", "pace/told", "pace/cap", "pace/lt1", "pace/frac", "speed/suppressed", "pruned",
		"fresh/skipped", "destruct", "respawn", "fail/act", "fail/round", "fail/melee", "fail/pace", "end/empty",
		"end/forced", "fail/join", "fail/speed", "fail/pace-hook", "fail/end", "fail/refused", "reenter/finish",
		"reenter/remove", "reenter/add", "reenter/restart", "knob/calm", "knob/cap", "knob/length", "knob/default",
		"boundary/quiet2", "boundary/pace=length", "property/round",
		// R55, S47
		"add/refused/other", "add/refused/told", "add/after-release", "released/end", "released/remove", "released/destroy",
		"books/swept", "cross/add", "cross/remove", "cross/end", "add/dead", "ghost",
		// the hooks that raise, a custom default, a choice that is lost, a fixed mode, the edges
		"fail/length-arm", "fail/length-differs", "scenario/badlengthd", "scenario/badlength", "scenario/badcap",
		"scenario/badcalm", "scenario/baddefault", "scenario/diffnil", "scenario/defaults", "scenario/fraclen",
		"scenario/tinylen", "scenario/capexact", "scenario/capover", "scenario/fastmode", "scenario/slowmode",
		"scenario/fastpace", "scenario/slowpace", "scenario/afteradd", "scenario/afterdestroy", "scenario/prestart",
		"scenario/chooselost", "scenario/rfinishr", "scenario/rfinishm", "scenario/rfinishmr", "scenario/rfinishp",
		"scenario/rfinishpr", "scenario/rfinishcr", "reenter/finishclear", "scenario/badlengthds", "scenario/badcapone", "scenario/calmnil",
		"scenario/rfinishadd", "scenario/badlengthds+r", "scenario/badlengthone", "scenario/badlengthone+r", "scenario/badcapone+r", "fail/cap-once", "speed/calm-nil", "scenario/badlength+r", "scenario/badlengthd+r",
		"scenario/badcap+r", "scenario/badcalm+r", "scenario/baddefault+r", "scenario/badspeed+r", "scenario/badop+r",
		"scenario/badmelee+r", "scenario/badround+r", "scenario/badjoin+r", "scenario/badpace+r", "scenario/badact+r", "speed/differs-nil", "reenter/finish-restart", "reenter/finishm-restart", "choose/then-tick",
		"knob/defact", "pace/cap-exact", "pace/cap-over",
		// destroyed in the middle of a round, taken out and put back, a mode the PRD does not list, the rest
		"scenario/dact", "scenario/dround", "scenario/dmelee", "scenario/readd", "scenario/cooldown", "scenario/held",
		"reenter/readd", "start/bogus", "start/nil", "scenario/dact+r", "scenario/dround+r", "scenario/dmelee+r", "scenario/readd+r",
		"scenario/deffalse", "scenario/defnil", "plain/act",
		"scenario/bogusmode", "scenario/nilmode", "scenario/chosenraise", "scenario/badmeleepace", "mode/bogus-melee-held", "mode/nil-melee-held",
		"act/chosen-false", "scenario/chosenfalse", "pace/junk", "scenario/pacejunk", "scenario/calm0", "calm0/held", "scenario/unstarted", "end/unstarted",
		"end/bare", "scenario/bare", "length/junk", "fail/cap-junk", "cap/junk-unseen", "length/clamped", "pace/cap-nonpositive",
		"scenario/neglen", "scenario/capneg", "scenario/lennil", "scenario/lenstr", "scenario/capnil", "scenario/capstr",
		"scenario/capjunkfree", "choose/lost-on-readd", "remove/foreign", "scenario/foreignremove",
		"pref/set", "pref/garbage", "pref/over-cap", "pref/negative", "pref/fraction", "pref/npc", "pref/edge", "pref/counted", "link/down", "link/up", "absent/round", "absent/noticed", "absent/back", "absent/dropped", "absent/dropped-at-once", "absent/never-drops", "absent/choice-dropped", "absent/pace-skipped", "absent/highest-skipped", "absent/pace-resumed", "fail/present", "fail/present-floor", "fail/on_absent", "fail/on_back", "fail/on_dropped", "fail/absent_rounds", "knob/away", "scenario/prefpace", "scenario/prefmid", "scenario/prefhook", "scenario/prefplain", "scenario/prefcap", "scenario/prefrange", "scenario/awaydrop", "scenario/awayback", "scenario/awaypace", "scenario/awayprefpace", "scenario/awaydestroy", "scenario/awayjoin", "scenario/awaychoice", "scenario/awayn1", "scenario/awayn0", "scenario/awayn5", "scenario/awaynil", "scenario/awaycross", "scenario/awayall", "scenario/awaytwo", "scenario/awayrfinish", "scenario/awayremove", "scenario/awayact", "scenario/badpres", "scenario/badabsent", "scenario/badback", "scenario/baddrop", "scenario/badar", "scenario/badpres+r", "scenario/badabsent+r", "scenario/badback+r", "scenario/baddrop+r", "scenario/badar+r", "scenario/awayn1+r", "scenario/awaydrop+r", "scenario/awayall+r", "present/odd", "present/odd-floor", "present/linkodd", "pref/junk-fighter", "reenter/destroy-self", "scenario/awaynilpres", "scenario/awayyes", "scenario/awayactn0", "scenario/awaydestroyself", "reenter/hook-remove", "scenario/awayhookabs", "scenario/awayhookback", "scenario/awayhookdef", "scenario/calmfin", "scenario/speedfin", "scenario/startpace", "scenario/quietstart", "scenario/awaystr", "scenario/prefnpc", "pref/npc-direct", "add/ended", "reenter/finishc", "reenter/finishspeed", "reenter/finishp1", "length/second")
}
