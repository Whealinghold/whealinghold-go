package luart

import (
	"strings"
	"testing"
	"time"
)

// The encounter clock (lode/std/encounter.lua, doc/prd/tactical-combat.md U3). The fake clock
// moves with advance(); a round timer set while advancing counts from the new time, so the
// tests step one second at a time, as the real loop would see it.

const encFighter = `local F = {}
function F:tell(s) -- a round report is kept apart, so the tests of the other lines read as before
  if s:find("^Round %d") then self.rep = (self.rep or "") .. s self.nrep = (self.nrep or 0) + 1 return end
  self.heard = (self.heard or "") .. s
end
return F`

const encClass = `local Base = inherit("lode/std/encounter")
local E = setmetatable({}, { __index = Base })
function E:create() Base.create(self) self.log = {} end
function E:in_melee(f) return f.melee == true end
function E:pace(f) return f.pace end
function E:act(f, a)
  if self.fail then error("rule broke") end
  self.log[#self.log + 1] = f.id .. ":" .. a
end
return E`

func encHost(t *testing.T) *timeHost {
	t.Helper()
	return newTime(t, map[string]string{"areas/t/fighter.lua": encFighter, "areas/t/enc.lua": encClass}, nil, nil)
}

// secs moves the world on n seconds, one at a time.
func (h *timeHost) secs(n int) {
	h.t.Helper()
	for range n {
		h.advance(time.Second)
	}
}

// encNew makes encounter name (a global) with fighters a, b ... and starts it.
func (h *timeHost) encNew(name, mode string, ids ...string) {
	h.t.Helper()
	src := name + ` = clone_object("areas/t/enc") ` + name + `.mode = "` + mode + `"`
	for _, id := range ids {
		src += ` ` + id + ` = clone_object("areas/t/fighter") ` + id + `.id = "` + id + `" ` + name + `:add(` + id + `)`
	}
	h.ev(src + ` ` + name + `:start() return 1`)
}

func (h *timeHost) want(src, want string) {
	h.t.Helper()
	if got := h.ev(src); got != want {
		h.t.Errorf("%s = %q, want %q", src, got, want)
	}
}

func TestEncounterTwoSpeed(t *testing.T) { // S6, S8
	h := encHost(t)
	h.encNew("E", "two-speed", "a", "b")
	h.secs(5)
	h.want("return E.round", "0")
	h.secs(1) // round 1 at 6s, no melee
	h.want("return E.round .. E.speed", "1slow")
	h.ev("a.melee = true return 1")
	h.secs(6) // round 2 at 12s sees melee: the next round is short
	h.want("return E.round .. E.speed", "2fast")
	h.secs(1)
	h.want("return E.round", "2")
	h.secs(1)
	h.want("return E.round", "3") // 2 seconds
	h.want("return tostring(tostring(a.heard):find('quickens') ~= nil and tostring(b.heard):find('quickens') ~= nil)", "true")
	h.ev("a.melee = false return 1")
	h.secs(4) // quiet rounds 1, 2: still fast
	h.want("return E.round .. E.speed", "5fast")
	h.secs(2) // quiet round 3: slows, everyone told
	h.want("return E.round .. E.speed", "6slow")
	h.want("return tostring(tostring(b.heard):find('slows') ~= nil)", "true")
	h.secs(5)
	h.want("return E.round", "6")
	h.secs(1)
	h.want("return E.round", "7") // long again
}

func TestEncounterModes(t *testing.T) { // S20, S21, S22
	h := encHost(t)
	h.encNew("S", "slow", "a")
	h.encNew("F", "fast", "b")
	h.ev("a.melee = true b.melee = false return 1")
	h.secs(12)
	h.want("return S.round .. S.speed .. tostring(a.heard)", "2slownil") // never quickens, nobody told
	h.want("return F.round .. F.speed", "6fast")                         // no melee, still short
	h.want("return clone_object('areas/t/enc').mode", "two-speed")       // the default
}

func TestEncounterIndependent(t *testing.T) { // S9
	h := encHost(t)
	h.encNew("A", "two-speed", "a")
	h.encNew("B", "two-speed", "b")
	h.ev("a.melee = true return 1")
	h.secs(12)
	h.want("return A.speed .. B.speed", "fastslow")
}

func TestEncounterOneActionEach(t *testing.T) { // S14, S27, S37
	h := encHost(t)
	h.encNew("E", "two-speed", "a", "b")
	h.secs(2)
	h.ev(`E:choose(a, "shoot") E:choose(b, "punch") return 1`)
	h.secs(3)
	h.want("return #E.log", "0") // all chose early, the round still lasts its length
	h.secs(1)
	h.want("return table.concat(E.log, ',')", "a:shoot,b:punch")
	h.secs(6) // nobody chose: both hold, once each
	h.want("return table.concat(E.log, ',')", "a:shoot,b:punch,a:hold,b:hold")
	h.want("return tostring(E:choose(clone_object('areas/t/fighter'), 'x'))", "false") // not a fighter
}

func TestEncounterOneSecondPace(t *testing.T) { // a listener hears "1 second", not "1 seconds"
	h := encHost(t)
	h.ev(`E = clone_object("areas/t/enc")
	  a = clone_object("areas/t/fighter") a.id = "a" a.pace = 1 E:add(a)
	  E:start() return 1`)
	h.want("return a.heard", "Rounds now last at least 1 second.\n")
}

func TestEncounterPaceFloor(t *testing.T) { // S18, S19, S49 to S51, R28, R60 to R62
	h := encHost(t)
	h.ev(`E = clone_object("areas/t/enc")
	  a = clone_object("areas/t/fighter") a.id = "a" a.pace = 8 E:add(a)
	  b = clone_object("areas/t/fighter") b.id = "b" E:add(b)
	  E:start() return 1`)
	h.want("return tostring(tostring(b.heard):find('at least 8 seconds') ~= nil)", "true") // told at the start, no name
	h.want("return b.heard", "Rounds now last at least 8 seconds.\n")                      // and no name
	h.secs(7)
	h.want("return E.round", "0") // 8 seconds, not 6
	h.secs(1)
	h.want("return E.round .. table.concat(E.log, ',')", "1a:hold,b:hold") // once each, whatever the pace
	h.ev("b.melee = true return 1")
	h.secs(8) // melee: the next round would be 2 s, but the floor keeps it at 8, and nobody is told
	h.want("return E.round .. E.speed", "2fast")
	h.want("return tostring(tostring(a.heard):find('quickens') == nil)", "true")
	h.secs(7)
	h.want("return E.round", "2")
	h.secs(1)
	h.want("return E.round", "3")
	// A longer pace joins at 24 s, just after a round: that round ends on time, and the floor
	// is looked at again then. The round after it is the long one.
	h.ev(`c = clone_object("areas/t/fighter") c.id = "c" c.pace = 12 E:add(c) return 1`)
	h.secs(8)
	h.want("return E.round .. tostring(tostring(a.heard):find('at least 12 seconds') ~= nil)", "4true")
	h.secs(11)
	h.want("return E.round", "4")
	h.secs(1)
	h.want("return E.round", "5") // 12 s after round 4
	// It leaves; the floor drops at the next round and everyone is told.
	h.ev("E:remove(c) return 1")
	h.secs(12)
	h.want("return E.round .. select(2, a.heard:gsub('at least 8 seconds', ''))", "62")
	h.secs(7)
	h.want("return E.round", "6")
	h.secs(1)
	h.want("return E.round", "7") // back to 8 s
}

func TestEncounterPaceCap(t *testing.T) {
	h := encHost(t)
	h.ev(`E = clone_object("areas/t/enc") a = clone_object("areas/t/fighter") a.id = "a" a.pace = 100
	  E:add(a) E:start() return 1`)
	h.secs(19)
	h.want("return E.round", "0") // cut to 20 s
	h.secs(1)
	h.want("return E.round", "1")
	for _, p := range []string{`"x"`, `-5`, `0`, `true`, `nil`} { // not a pace: the clock's own 6 s
		h.ev(`E = clone_object("areas/t/enc") a = clone_object("areas/t/fighter") a.id = "a" a.pace = ` + p + `
		  E:add(a) E:start() return 1`)
		h.secs(6)
		h.want("return E.round", "1")
	}
}

func TestEncounterBrokenRule(t *testing.T) { // S17
	h := encHost(t)
	h.encNew("E", "two-speed", "a", "b")
	h.ev("E.fail = true return 1")
	h.secs(6)
	h.want("return tostring(E.running) .. tostring(tostring(a.heard):find('over') ~= nil)", "falsetrue") // told, not stuck
	h.secs(30)
	h.want("return E.round", "0")
}

func TestEncounterJoinAndLeave(t *testing.T) { // S15
	h := encHost(t)
	h.encNew("E", "two-speed", "a")
	h.secs(3)
	h.ev(`c = clone_object("areas/t/fighter") c.id = "c" E:add(c) return 1`)
	h.want("return tostring(E:add(c))", "false") // no twice
	h.secs(3)
	h.want("return table.concat(E.log, ',')", "a:hold") // the newcomer waits a round
	h.secs(6)
	h.want("return table.concat(E.log, ',')", "a:hold,a:hold,c:hold")
	h.ev("destruct(a) return 1") // a fighter that is gone drops out
	h.secs(6)
	h.want("return table.concat(E.log, ',')", "a:hold,a:hold,c:hold,c:hold")
	h.ev("destruct(c) return 1")
	h.secs(6)
	h.want("return tostring(E.running)", "false")
}

func TestEncounterOneAtATime(t *testing.T) { // S47, R55
	h := encHost(t)
	h.encNew("A", "two-speed", "a")
	h.encNew("B", "two-speed", "b")
	h.want("return tostring(B:add(a))", "false")              // a is in A
	h.want("return a.heard", "You are already in a fight.\n") // a is told, in plain text
	h.want("return tostring(b.heard)", "nil")                 // nobody else is
	h.want("return #A.fighters .. #B.fighters", "11")         // nothing moved
	h.want("return select(2, B:add(a))", "busy")              // the reason; told again
	h.want("return select(2, A:add(a))", "already here")      // same fight: no tell
	h.want("return select(2, a.heard:gsub('already', ''))", "2")
	h.want("return select(2, A:add(5))", "not a fighter")
	h.want("return tostring(find_object('lode/daemons/encounters'):of(a) == A)", "true")
}

func TestEncounterReleased(t *testing.T) { // R55: removed, ended and destroyed fighters are free
	h := encHost(t)
	h.encNew("A", "two-speed", "a", "b", "c")
	h.encNew("B", "two-speed")
	h.ev("A:remove(a) return 1")
	h.want("return tostring(find_object('lode/daemons/encounters'):of(a))", "nil")
	h.want("return tostring(B:add(a))", "true") // removed: free to join another fight
	h.ev("destruct(b) return 1")
	h.want("return tostring(find_object('lode/daemons/encounters'):of(b))", "nil") // no dead object kept
	h.ev("A:finish('done') return 1")
	h.want("return #A.fighters .. tostring(A.running)", "0false") // an ended fight holds nobody
	h.want("return tostring(find_object('lode/daemons/encounters'):of(c))", "nil")
	h.ev("B:remove(a) return 1")
	h.want("return tostring(A:add(c)) .. tostring(B:add(c))", "truefalse") // c may join A again, but only one fight
	h.want("return tostring(find_object('lode/daemons/encounters'):of(c) == A)", "true")
}

func TestEncounterRefusedHook(t *testing.T) { // a game words the refusal; a broken hook is only logged
	h := encHost(t)
	h.encNew("A", "two-speed", "a")
	h.ev(`B = clone_object("areas/t/enc")
	  function B:on_refused(f, other) f:tell("busy with " .. tostring(other == A)) end
	  return 1`)
	h.want("return tostring(B:add(a)) .. a.heard", "falsebusy with true")
	h.ev(`B.on_refused = function() error("boom") end
	  B:start() return 1`)
	h.want("return tostring(B:add(a)) .. tostring(B.running)", "falsetrue") // the fight goes on
}

func TestEncounterDeadAndLeaks(t *testing.T) { // the books hold no dead object
	h := encHost(t)
	reg := "find_object('lode/daemons/encounters')"
	h.encNew("A", "two-speed", "a", "b")
	h.encNew("B", "two-speed")
	h.ev(`B.refused = 0 function B:on_refused(f) self.refused = self.refused + 1 end return 1`)
	h.ev("destruct(b) return 1")
	h.want("return tostring(B:add(b))", "false") // a destroyed fighter is not a fight's business
	h.want("return B.refused", "0")              // and nobody is told or asked
	h.want("return "+reg+":size()", "2")         // dead entries wait for the next claim
	h.ev(`d = clone_object("areas/t/fighter") d.id = "d" B:add(d) return 1`)
	h.want("return "+reg+":size()", "2") // a and d: b is dropped
	h.ev("destruct(A) return 1")         // the fight itself is gone
	h.want("return tostring("+reg+":of(a))", "nil")
	h.want("return tostring(B:add(a))", "true")
}

func TestEncounterNoDaemon(t *testing.T) { // std skips the books when the daemon is missing
	h := encHost(t)
	h.ev(`local real = find_object
	  find_object = function(p) if p ~= "lode/daemons/encounters" then return real(p) end end
	  E = clone_object("areas/t/enc") F = clone_object("areas/t/enc")
	  a = clone_object("areas/t/fighter") a.id = "a"
	  return 1`)
	h.want("return tostring(E:add(a)) .. tostring(F:add(a))", "truetrue") // nobody keeps the books
	h.ev("E:start() return 1")
	h.ev("E:remove(a) return 1")
	h.want("return #E.fighters", "0")
	h.ev("E:add(a) E:finish('x') return 1")
	h.want("return #E.fighters .. tostring(E.running)", "0false")
}

func TestEncounterHookOverrides(t *testing.T) { // length, calm_rounds and pace_cap are the game's
	h := encHost(t)
	h.ev(`E = clone_object("areas/t/enc")
	  function E:length(s) return s == "fast" and 1 or 3 end
	  function E:calm_rounds() return 1 end
	  function E:pace_cap() return 5 end
	  a = clone_object("areas/t/fighter") a.id = "a" a.pace = 50 E:add(a) E:start() return 1`)
	h.secs(4)
	h.want("return E.round", "0") // the pace is cut to 5, not 20, and not the 3 s length
	h.secs(1)
	h.want("return E.round .. tostring(a.heard):match('at least %d+')", "1at least 5")
	h.ev(`a.pace = nil a.melee = true return 1`)
	h.secs(5)
	h.want("return E.round .. E.speed", "2fast") // pace gone, melee seen: the next round is 1 s
	h.ev(`a.melee = false return 1`)
	h.secs(1)
	h.want("return E.round .. E.speed", "3slow") // one calm round is enough
	h.secs(3)
	h.want("return E.round", "4") // 3 s again
}

func TestEncounterJoinHook(t *testing.T) { // on_join: once per real add, and a failure ends the fight
	h := encHost(t)
	h.encNew("A", "two-speed")
	h.ev(`A.joined = 0 function A:on_join(f) self.joined = self.joined + 1 end
	  B = clone_object("areas/t/enc")
	  a = clone_object("areas/t/fighter") a.id = "a" A:add(a) A:add(a) B:add(a) A:add(5) return 1`)
	h.want("return A.joined", "1") // not for a duplicate, a refusal or a non-fighter
	h.ev(`function A:on_join(f) error("join broke") end
	  b = clone_object("areas/t/fighter") b.id = "b" return 1`)
	h.want("return select(2, A:add(b))", "ended") // the fight ended on the way: b is not in it
	h.want("return tostring(A.running) .. #A.fighters .. tostring(tostring(a.heard):find('over') ~= nil)", "false0true")
	h.want("return tostring(find_object('lode/daemons/encounters'):of(b))", "nil")
	if h.logged("on_join failed") == 0 {
		t.Errorf("not logged: %q", h.sink.lines)
	}
}

func TestEncounterBrokenHooks(t *testing.T) { // on_speed, on_pace and on_end raise
	h := encHost(t)
	h.encNew("S", "two-speed", "a")
	h.ev(`function S:on_speed() error("speed broke") end a.melee = true return 1`)
	h.secs(6)
	h.want("return tostring(S.running) .. #S.fighters", "false0")
	h.encNew("P", "two-speed", "b")
	h.ev(`function P:on_pace() error("pace broke") end b.pace = 8 return 1`)
	h.secs(6)
	h.want("return tostring(P.running) .. #P.fighters", "false0")
	h.encNew("D", "two-speed", "c", "d")
	h.ev(`function D:on_end() error("end broke") end return 1`)
	h.ev(`D:finish("x") return 1`)
	h.want("return tostring(D.running) .. #D.fighters", "false0") // still let go
	h.want("return tostring(find_object('lode/daemons/encounters'):of(c))", "nil")
	h.want("return tostring(clone_object('areas/t/enc'):add(c))", "true")
	for _, w := range []string{"on_speed failed", "on_pace failed", "on_end failed"} {
		if h.logged(w) == 0 {
			t.Errorf("%q not logged: %q", w, h.sink.lines)
		}
	}
}

func TestEncounterPaceTexts(t *testing.T) { // R31
	h := encHost(t)
	h.ev(`E = clone_object("areas/t/enc")
	  a = clone_object("areas/t/fighter") a.id = "a" a.pace = 0.5 E:add(a) E:start() return 1`)
	h.want("return a.heard", "Rounds now last at least 0.5 seconds.\n")
	h.ev(`a.heard = "" a.pace = 7.5 return 1`)
	h.secs(6)
	h.want("return a.heard", "Rounds now last at least 7.5 seconds.\n")
	h.ev(`a.heard = "" a.pace = nil return 1`)
	h.secs(8)
	h.want("return a.heard", "Rounds no longer have a minimum length.\n")
}

func TestEncounterOwnFight(t *testing.T) { // a hook may act on its own fight
	h := encHost(t)
	h.ev(`E = clone_object("areas/t/enc")
	  function E:act(f, a) self.log[#self.log + 1] = f.id if f.id ~= "b" then self:remove(f) end end
	  for _, id in ipairs({"a", "b", "c"}) do
	    _G[id] = clone_object("areas/t/fighter") _G[id].id = id E:add(_G[id])
	  end
	  E:start() return 1`)
	h.secs(6)
	h.want("return table.concat(E.log, ',') .. #E.fighters", "a,b,c1") // removing the actor skips nobody
	h.want("return tostring(find_object('lode/daemons/encounters'):of(a))", "nil")
	// on_round ends the fight; the rest of the round does not run.
	h.ev(`F = clone_object("areas/t/enc") function F:on_round(n) self:finish("rule") end
	  d = clone_object("areas/t/fighter") d.id = "d" F:add(d) F:start() return 1`)
	h.secs(6)
	h.want("return tostring(F.running) .. #F.fighters", "false0")
	h.secs(12)
	h.want("return F.round", "1")
	// on_round adds a fighter: it acts from the next round, not the one after.
	h.ev(`G = clone_object("areas/t/enc") G.log = {}
	  function G:act(f, a) self.log[#self.log + 1] = self.round + 1 .. f.id end
	  function G:on_round(n) if n == 1 then self:add(e) end end
	  e = clone_object("areas/t/fighter") e.id = "e"
	  g = clone_object("areas/t/fighter") g.id = "g" G:add(g) G:start() return 1`)
	h.secs(12)
	h.want("return table.concat(G.log, ',')", "1g,2g,2e")
	// on_end starts the fight again: it keeps its fighters.
	h.ev(`H = clone_object("areas/t/enc") H.again = true
	  function H:on_end(r) if self.again then self.again = false self:start() end end
	  k = clone_object("areas/t/fighter") k.id = "k" H:add(k) H:start() H:finish("x") return 1`)
	h.want("return tostring(H.running) .. #H.fighters .. H.round", "true10")
	h.secs(6)
	h.want("return H.round", "1")
}

func TestEncounterDefaultAction(t *testing.T) { // R23: the game's default, and a default that raises ends the fight
	h := encHost(t)
	base := h.timers() // the lib has timers of its own
	h.ev(`E = clone_object("areas/t/enc")
	  function E:default_action(f) return "wait-" .. f.id end
	  a = clone_object("areas/t/fighter") a.id = "a" b = clone_object("areas/t/fighter") b.id = "b"
	  E:add(a) E:add(b) E:start() E:choose(b, "shoot") return 1`)
	h.secs(6)
	h.want("return table.concat(E.log, ',')", "a:wait-a,b:shoot") // a choice still wins
	h.ev(`function E:default_action() error("default broke") end return 1`)
	h.secs(6)
	h.want("return tostring(E.running) .. #E.fighters", "false0") // told, not stuck
	h.want("return tostring(tostring(a.heard):find('over') ~= nil)", "true")
	if h.logged("default_action failed") == 0 {
		t.Errorf("not logged: %q", h.sink.lines)
	}
	h.secs(30)
	h.want("return E.round", "1")
	if n := h.timers() - base; n != 0 {
		t.Errorf("%d timers left", n)
	}
}

func TestEncounterCalmHookRaises(t *testing.T) { // calm_rounds is asked while the fight is fast
	h := encHost(t)
	base := h.timers() // the lib has timers of its own
	h.encNew("E", "two-speed", "a")
	h.ev(`a.melee = true return 1`)
	h.secs(6)
	h.want("return E.speed", "fast")
	h.ev(`function E:calm_rounds() error("calm broke") end return 1`)
	h.secs(2)
	h.want("return tostring(E.running) .. #E.fighters", "false0")
	h.want("return tostring(tostring(a.heard):find('over') ~= nil)", "true")
	if h.logged("calm_rounds failed") == 0 {
		t.Errorf("not logged: %q", h.sink.lines)
	}
	if n := h.timers() - base; n != 0 {
		t.Errorf("%d timers left", n)
	}
}

func TestEncounterResolveIdle(t *testing.T) { // a round called on a fight that is not running does nothing
	h := encHost(t)
	base := h.timers() // the lib has timers of its own
	h.encNew("E", "two-speed", "a")
	h.ev(`E:finish("x") E:resolve() return 1`)
	h.want("return E.round .. #E.log", "00")
	if n := h.timers() - base; n != 0 {
		t.Errorf("%d timers left", n)
	}
}

func TestEncounterResolveRunning(t *testing.T) { // a round called by hand on a running fight leaves one timer
	h := encHost(t)
	base := h.timers()
	h.encNew("E", "slow", "a")
	h.ev(`E:resolve() return 1`)
	if n := h.timers() - base; n != 1 {
		t.Errorf("%d timers, want 1", n)
	}
}

func TestEncounterChosenFalse(t *testing.T) { // false is an action: act is given it, and default_action is not asked
	h := encHost(t)
	h.ev(`E = clone_object("areas/t/enc")
	  function E:default_action(f) return "dflt" end
	  function E:act(f, a) self.log[#self.log + 1] = f.id .. ":" .. tostring(a) end
	  a = clone_object("areas/t/fighter") a.id = "a" b = clone_object("areas/t/fighter") b.id = "b"
	  E:add(a) E:add(b) E:start() E:choose(a, false) return 1`)
	h.secs(6)
	h.want("return table.concat(E.log, ',')", "a:false,b:dflt")
}

func TestEncounterFinishNoReason(t *testing.T) { // on_end is given the reason, and nil when finish() has none
	h := encHost(t)
	h.encNew("E", "two-speed", "a")
	h.ev(`function E:on_end(r) self.got = tostring(r) end E:finish() return 1`)
	h.want("return E.got", "nil")
	h.ev(`E:start() E:finish("x") return 1`)
	h.want("return E.got", "x")
}

func TestEncounterLogNamesHook(t *testing.T) { // the only clue a builder has: the hook, the encounter and the error
	h := encHost(t)
	h.encNew("E", "two-speed", "a")
	h.ev(`function E:on_round() error("round broke") end return 1`)
	h.secs(6)
	name := h.ev("return object_name(E)")
	for _, line := range h.sink.lines {
		if strings.HasPrefix(line, "encounter on_round failed in "+name+": ") && strings.HasSuffix(line, "round broke") {
			return
		}
	}
	t.Errorf("no log line names the hook, %s and the error: %q", name, h.sink.lines)
}

func TestEncounterJunkHooks(t *testing.T) { // answers of the wrong type, and a length of nothing
	h := encHost(t)
	h.ev(`E = clone_object("areas/t/enc") a = clone_object("areas/t/fighter") a.id = "a" E:add(a)
	  function E:length() return -3 end E:start() return 1`)
	h.secs(2)
	h.want("return E.round", "2")                                     // a round lasts a second at least, however short the game says
	for _, pace := range []string{"'5'", "true", "{}", "-3", "'x'"} { // no pace: not a positive number (R28)
		h.ev(`E:finish("x") a.pace = ` + pace + ` E:add(a) E:start() return 1`)
		h.secs(2)
		h.want("return E.floor .. tostring(E.running)", "0true")
	}
	for _, cap := range []string{"nil", "'x'"} { // a cap that is no number is noticed when a pace needs it
		h.ev(`E:finish("x") function E:pace_cap() return ` + cap + ` end a.pace = nil E:add(a) E:start() return 1`)
		h.secs(2)
		h.want("return tostring(E.running)", "true")
		h.ev(`a.pace = 8 return 1`)
		h.secs(2)
		h.want("return tostring(E.running)", "false")
		if h.logged("pace_floor failed") == 0 {
			t.Errorf("not logged: %q", h.sink.lines)
		}
	}
	h.ev(`E:finish("x") function E:pace_cap() return -3 end a.pace = 8 E:add(a) E:start() return 1`)
	h.secs(2)
	h.want("return E.floor .. tostring(E.running)", "0true") // every pace is cut to the cap: nothing
}

func TestEncounterCalmZero(t *testing.T) { // R97: calm_rounds under 1 counts as 1, so a fight cannot flip every round
	for _, calm := range []string{"0", "0.5", "-3"} {
		h := encHost(t)
		h.ev(`E = clone_object("areas/t/enc") a = clone_object("areas/t/fighter") a.id = "a" a.melee = true
		  function E:calm_rounds() return ` + calm + ` end E:add(a) E:start() return 1`)
		h.secs(6)
		h.want("return E.round .. E.speed", "1fast")
		h.secs(20) // melee every round: it stays fast, and is told once
		h.want("return E.speed", "fast")
		h.want("return select(2, a.heard:gsub('quickens', ''))", "1")
		h.want("return tostring(a.heard:find('slows'))", "nil")
		h.ev("a.melee = false return 1")
		h.secs(2) // one quiet round is enough
		h.want("return E.speed", "slow")
		h.want("return select(2, a.heard:gsub('slows', ''))", "1")
	}
}

func TestEncounterFinishUnstarted(t *testing.T) { // R98: a fight that never started lets its fighters go, and says nothing
	h := encPresence(t)
	h.ev(`E = clone_object("areas/t/plain")
	  a = clone_object("areas/t/fighter") a.id = "a" b = clone_object("areas/t/fighter") b.id = "b"
	  E:add(a) E:add(b) return 1`)
	h.want("return tostring(find_object('lode/daemons/encounters'):of(a) == E)", "true")
	h.ev(`E:finish("x") E:finish() return 1`) // twice is harmless
	h.want("return #E.fighters .. tostring(E.running) .. E.gen", "0false0")
	h.want("return tostring(find_object('lode/daemons/encounters'):of(a)) .. tostring(find_object('lode/daemons/encounters'):of(b))", "nilnil")
	h.want("return tostring(a.heard) .. tostring(b.heard)", "nilnil")
	h.ev(`F = clone_object("areas/t/plain") return tostring(F:add(a)) .. tostring(F:add(b))`)
	h.want("return #F.fighters", "2")
	if got := h.m["encounter_ended/"] + h.m["encounter_ended/error"] + h.m["encounter_ended/empty"] + h.m["encounter_ended/other"]; got != 0 {
		t.Errorf("an unstarted fight counted as ended: %v", h.m)
	}
	// Ended, then filled again: the fighters go too. A running fight is told once, as before.
	h.ev(`G = clone_object("areas/t/plain") c = clone_object("areas/t/fighter") c.id = "c" G:add(c) G:start()
	  function G:on_end(r) self.told = (self.told or 0) + 1 end G:finish("x") G:add(c) G:finish("x") return 1`)
	h.want("return G.told .. #G.fighters .. tostring(find_object('lode/daemons/encounters'):of(c))", "10nil")
}

func TestEncounterBrokenRound(t *testing.T) { // R99: a round that breaks ends the fight, frees the fighters, and leaves no timer
	h := encHost(t)
	base := h.timers()
	h.encNew("E", "slow", "a", "b")
	h.secs(6)
	h.want("return E.round", "1")
	if n := h.timers() - base; n != 1 { // a round that came back leaves no guard behind
		t.Errorf("%d timers after a healthy round, want 1", n)
	}
	h.ev(`E.pending = 5 return 1`)  // breaks play outside try
	h.advanceLoose(6 * time.Second) // the round dies; the guard then ends the fight
	h.want("return tostring(E.running) .. #E.fighters .. tostring(E.resolving)", "false0false")
	h.want("return tostring(find_object('lode/daemons/encounters'):of(a))", "nil")
	h.want("return select(2, a.heard:gsub('The fight is over', '')) .. select(2, b.heard:gsub('The fight is over', ''))", "11")
	if h.logged("encounter round failed in") != 1 {
		t.Errorf("want one log line: %q", h.sink.lines)
	}
	h.wantMetric("encounter_hook_errors/round", 1)
	h.wantMetric("encounter_ended/error", 1)
	h.advanceLoose(30 * time.Second)
	if n := h.timers() - base; n != 0 {
		t.Errorf("%d timers left", n)
	}
	h.ev(`E.on_round = nil E:add(a) E:start() return 1`) // it can start again
	h.want("return tostring(E.running)", "true")
}

func TestEncounterTimedOutRound(t *testing.T) { // R99: the real case, a hook that runs out of the apply time
	h := encHost(t)
	h.rt.timeout = 150 * time.Millisecond
	h.encNew("E", "slow", "a")
	h.ev(`function E:act() while true do end end return 1`)
	h.advanceLoose(6 * time.Second) // the round runs out of time: the apply dies
	h.advanceLoose(time.Second)
	h.want("return tostring(E.running) .. #E.fighters", "false0")
	h.want("return select(2, a.heard:gsub('The fight is over', ''))", "1")
	h.wantMetric("encounter_ended/error", 1)
}

// advanceLoose moves the clock like the real loop: an apply that fails is logged, not fatal.
func (h *timeHost) advanceLoose(d time.Duration) {
	h.t.Helper()
	w := h.world
	w.now = w.now.Add(d)
	for {
		var next *timer
		for _, tm := range w.timers {
			if !tm.gone && !tm.due.After(w.now) && (next == nil || tm.due.Before(next.due)) {
				next = tm
			}
		}
		if next == nil {
			return
		}
		next.gone = true
		_ = next.fn()
		w.pump()
	}
}

func TestEncounterPaceLimitRaised(t *testing.T) { // R84, R100: the limit is 20 with the cap, and a game raises both
	h := encPresence(t)
	h.ev(`E = clone_object("areas/t/plain") p = clone_object("areas/t/player") p.id = 1 E:add(p) E:start() return 1`)
	h.want("return E:pace_cap()", "20")
	h.want("return tostring(E.set_pace(p, 20)) .. tostring(E.set_pace(p, 21))", "truefalse")
	h.ev(`Prefs = load_object("lode/util/prefs")
	  Prefs.define("pace", { type = "int", min = 0, max = 60, default = 0, help = "Shortest round, in seconds." })
	  function E:pace_cap() return 60 end return 1`)
	h.want("return tostring(E.set_pace(p, 45))", "true")
	h.want("return E:pace_floor()", "45")
	h.ev(`E.pace_cap = nil return 1`) // the default cap cuts it
	h.want("return E:pace_floor()", "20")
}

// The saved pace and the gone fighter (doc/lib/encounter.md). These use an encounter that overrides
// no hook of the std, so each answer below is a default.

const encPlayerFighter = `local F = {}
function F:tell(s) if not s:find("^Round %d") then self.heard = (self.heard or "") .. s end end -- not the round report
function F:name() return "pl" .. self.id end
F.is_player = true
return F`

const encPlainClass = `local E = inherit("lode/std/encounter")
return E`

func encPresence(t *testing.T) *timeHost {
	t.Helper()
	return newTime(t, map[string]string{"areas/t/fighter.lua": encFighter, "areas/t/player.lua": encPlayerFighter,
		"areas/t/plain.lua": encPlainClass}, nil, nil)
}

func TestEncounterSavedPace(t *testing.T) { // R28, R60, R62: the std pace() reads the saved setting
	h := encPresence(t)
	h.ev(`E = clone_object("areas/t/plain") E:start()
	  p = clone_object("areas/t/player") p.id = 1 E:add(p)
	  n = clone_object("areas/t/fighter") n.id = 2 E:add(n)
	  return 1`)
	h.want("return tostring(E.set_pace(p, 8))", "true")
	h.want("return select(2, E.set_pace(p, 8))", "pace is now 8.")
	h.want("return tostring(E.set_pace(n, 8))", "false") // an NPC has no pace
	h.want("return select(2, E.set_pace(n, 8))", "Only players have a pace.")
	for _, junk := range []string{"nil", "'x'"} { // not an object: refused with the same words, no error
		h.want("return tostring(E.set_pace("+junk+", 8))", "false")
		h.want("return select(2, E.set_pace("+junk+", 8))", "Only players have a pace.")
	}
	for _, bad := range []string{"21", "-1", "2.5", "'8'", "nil", "{}"} {
		h.want("return tostring(E.set_pace(p, "+bad+"))", "false")
	}
	h.want("return select(2, E.set_pace(p, 21))", "Use a whole number from 0 to 20.")
	h.secs(6) // round 1 sees the new pace and tells everyone; the change is for the next round
	h.want("return E.round .. ':' .. E.floor", "1:8")
	h.want("return p.heard", "Rounds now last at least 8 seconds.\n")
	h.secs(7)
	h.want("return E.round", "1")
	h.secs(1)
	h.want("return E.round", "2")
	h.ev("E.set_pace(p, 0) return 1") // none again: the next round is back to the clock
	h.secs(8)
	h.want("return E.round .. ':' .. E.floor", "3:0")
	h.want("return tostring(E:pace(n)) .. tostring(E:pace(p))", "nilnil") // the defaults: no pace
}

func TestEncounterGoneFighter(t *testing.T) { // a gone fighter holds position, then drops out; back in time it resumes
	h := encPresence(t)
	h.ev(`E = clone_object("areas/t/plain") E:start()
	  p = clone_object("areas/t/player") p.id = 1 E:add(p)
	  q = clone_object("areas/t/player") q.id = 3 E:add(q)
	  E.set_pace(p, 15)
	  return 1`)
	h.want("return tostring(E:present(p)) .. tostring(E:absent_rounds())", "true3") // the defaults
	h.secs(6)
	h.want("return E.floor", "15")
	h.ev("p.linkdead = true return 1")
	h.secs(15) // round 2 sees p gone: held, told once, and its pace no longer counts
	h.want("return E.round .. ':' .. E.floor .. ':' .. E.missed[p]", "2:0:1")
	h.want("return q.heard:match('gone quiet') .. tostring(p.heard:find('gone quiet'))", "gone quietnil")
	h.secs(6)
	h.ev("p.linkdead = false return 1") // back before it dropped out
	h.secs(6)
	h.want("return tostring(E:has(p)) .. tostring(E.missed[p]) .. E.floor", "truenil15")
	h.want("return q.heard", "Rounds now last at least 15 seconds.\nA fighter has gone quiet.\nRounds no longer have a minimum length.\nA fighter is back.\nRounds now last at least 15 seconds.\n")
	h.ev("p.linkdead = true return 1")
	h.secs(60)
	h.want("return tostring(E:has(p)) .. #E.fighters", "false1")
	h.want("return q.heard:match('A fighter has left the fight.\\n$')", "A fighter has left the fight.\n")
	h.want("return tostring(find_object('lode/daemons/encounters'):of(p))", "nil") // let go (R55)
}

func TestEncounterMetrics(t *testing.T) { // hook errors, ends, rounds, presence, refusals and the books
	h := encPresence(t)
	h.ev(`E = clone_object("areas/t/plain") E:start()
	  p = clone_object("areas/t/player") p.id = 1 E:add(p)
	  q = clone_object("areas/t/player") q.id = 2 E:add(q)
	  F = clone_object("areas/t/plain") F:add(q) -- q is busy
	  return 1`)
	h.wantMetric("encounter_started/", 1)
	h.wantMetric("encounter_join_refused/", 1)
	h.wantMetric("encounter_fighters/", 2)
	h.ev("p.linkdead = true return 1")
	h.secs(12) // fighters added to a running fight act from its next round
	h.wantMetric("encounter_presence/absent", 1)
	h.ev("p.linkdead = false return 1")
	h.secs(6)
	h.wantMetric("encounter_presence/back", 1)
	h.ev("p.linkdead = true return 1")
	h.secs(30)
	h.wantMetric("encounter_presence/dropped", 1)
	h.wantMetric("encounter_fighters/", 1)
	h.ev("destruct(q) return 1")
	h.secs(12)
	h.wantMetric("encounter_presence/destroyed", 1)
	h.wantMetric("encounter_ended/empty", 1)
	h.ev(`G = clone_object("areas/t/plain")
	  function G:on_round() error("round broke") end
	  r = clone_object("areas/t/fighter") G:add(r) G:start() return 1`)
	h.secs(6)
	h.wantMetric("encounter_hook_errors/on_round", 1)
	h.wantMetric("encounter_ended/error", 1)
	h.ev(`G:finish("victory") G:start() G:finish("victory") return 1`)
	h.wantMetric("encounter_ended/other", 1) // the first finish found it already over
	if got := h.m["encounter_rounds/"]; got == 0 {
		t.Errorf("encounter_rounds not observed")
	}
}

func TestChooseAnswers(t *testing.T) { // S57, R22, R68: one line each, and a refusal keeps the earlier choice
	h := encHost(t)
	h.encNew("E", "slow", "a", "b")
	h.ev(`function E:check_choice(f, a) if a == "fly" then return false, "You cannot fly.\n" end return a ~= "" end return 1`)
	h.want(`return tostring(E:answer_choice(a, "shoot")) .. a.heard`, "trueYou will shoot this round.\n")
	h.ev(`a.heard = "" return 1`)
	h.want(`return tostring(E:answer_choice(a, "hide")) .. a.heard`, "trueYou change your choice. You will hide this round.\n")
	h.ev(`a.heard = "" return 1`)
	h.want(`return tostring(E:answer_choice(a, "fly")) .. a.heard`, "falseYou cannot fly.\n") // says why
	h.ev(`a.heard = "" return 1`)
	h.want(`return tostring(E:answer_choice(a, "")) .. a.heard`, "falseYou cannot do that now.\n") // no reason given
	h.want("return E.pending[a]", "hide")                                                          // the earlier choice stands
	h.want(`return tostring(E:answer_choice(b, false)) .. b.heard .. tostring(E.pending[b])`, "trueYour choice is set.\nfalse")
	h.ev(`E.pending[b] = "wait" return 1`)                                                    // the test's act cannot join a boolean
	h.want(`return tostring(E:answer_choice(clone_object("areas/t/fighter"), "x"))`, "false") // not in the fight: no line
	h.ev(`b.heard = "" return 1`)
	h.want(`E:answer_choice(b, "{red}x") local s = b.heard E.pending[b] = "wait" return s`, "You change your choice. You will "+"{{red}x this round.\n") // player text is escaped
	h.ev(`a.heard = "" function E:choice_line(f, x) return "Noted.\n" end return 1`)
	h.want(`return tostring(E:answer_choice(a, "run")) .. a.heard`, "trueYou change your choice. Noted.\n")
	h.secs(6)
	h.want("return table.concat(E.log, ',')", "a:run,b:wait")
	h.ev(`function E:check_choice() error("check broke") end return 1`)
	h.want(`return tostring(E:answer_choice(a, "x")) .. tostring(E.running)`, "falsefalse") // a raised hook ends the fight (R99)
}

func TestKeptReports(t *testing.T) { // R67: the last 10 texts of a player, and nothing for a fighter that is not one
	h := encHost(t)
	h.encNew("E", "slow", "a", "b")
	h.want(`local K = load_object("lode/std/encounter")
	  a.is_player = true for i = 1, 12 do K.keep(a, "r" .. i, "f" .. i) end
	  local k = K.kept(a) return #k.list .. k.list[1] .. k.full`, "10r3f12")
	h.want(`local K = load_object("lode/std/encounter") local c = clone_object("areas/t/fighter") c.is_player = false
	  K.keep(c, "x", "x") return tostring(K.kept(c))`, "nil")
}

func TestTimeLeft(t *testing.T) { // S58, R69: time is told on request, in one coarse sentence, and nowhere else
	h := encHost(t)
	h.want(`E = clone_object("areas/t/enc") return tostring(E:time_left())`, "nil") // not running
	h.want(`return E:left_line()`, "No round is running.\n")
	h.encNew("E", "slow", "a", "b") // a 6 second round
	h.want(`return E:time_left()`, "6")
	h.want(`return E:left_line()`, "About 6 seconds are left in this round.\n")
	h.secs(2)
	h.want(`return E:time_left()`, "4")
	h.want(`return E:left_line()`, "About 4 seconds are left in this round.\n")
	h.secs(3)
	h.want(`return E:left_line()`, "The round ends very soon.\n")
	h.secs(1) // the round ended and the next one is armed
	h.want(`return E:time_left()`, "6")
	h.want(`return E.rep == nil and "" or E.rep`, "")
	// Nothing the fight sent has a countdown, and the shipped check would flag one.
	h.want(`local R = load_object("lode/util/report") local bad = {}
	  for _, s in ipairs({ a.rep, b.rep }) do
	    if s:find("left in this round", 1, true) or #R.check(s, 6) > 0 then bad[#bad + 1] = s end
	  end
	  return #bad .. ":" .. #R.check("Round 1.\nAbout 4 seconds are left in this round.", 6)`, "0:1")
	h.ev(`E:finish("x") return 1`)
	h.want(`return tostring(E:time_left())`, "nil") // an ended fight has no round
}
