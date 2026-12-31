package luart

import (
	"testing"
	"time"
)

// The encounter clock (lode/std/encounter.lua, doc/prd/tactical-combat.md U3). The fake clock
// moves with advance(); a round timer set while advancing counts from the new time, so the
// tests step one second at a time, as the real loop would see it.

const encFighter = `local F = {}
function F:tell(s) self.heard = (self.heard or "") .. s end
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
