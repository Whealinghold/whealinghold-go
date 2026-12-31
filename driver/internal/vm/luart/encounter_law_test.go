package luart

import (
	"fmt"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/quodlex/lexlegis-go"
	"github.com/quodlex/lexlegis-go/gen"
)

// EncounterLaw: lode/std/encounter.lua against a model written from the PRD (U3), not from the
// Lua. Two encounters run on one clock at the same time, with six fighters (three each) that
// join, leave, are destroyed and come back. Random actions: start in any mode, add, remove,
// choose (including a choice of nil), melee on and off, a pace (a number, one over the cap, a
// non-number), destruct,
// respawn, a rule that raises (in act, in on_round or in in_melee), and the passing of 1 to 30
// seconds, one second at a time. After every second the whole state must equal the model: for each
// encounter whether it runs, the round number, the speed, the ordered log of every action
// (round, fighter, action), who is in it, and how often each fighter heard "quickens", "slows",
// a new pace floor and "over". Two rules are checked on their own, without the model: no fighter acts
// twice in one round (R18, R40), and one encounter never changes the other (R24).

const encLawClass = `local Base = inherit("lode/std/encounter")
local E = setmetatable({}, { __index = Base })
function E:create() Base.create(self) self.log = {} end
function E:in_melee(f)
  if self.failm then error("melee hook") end
  return f.melee == true
end
function E:pace(f)
  if self.failp then error("pace hook") end
  return f.pace
end
function E:act(f, a)
  if self.faila then error("act hook") end
  self.log[#self.log + 1] = (self.round + 1) .. ":" .. f.id .. ":" .. a
end
function E:on_round(n) if self.failr then error("round hook") end end
return E`

const encLawFighter = `local F = {}
function F:tell(s)
  local k = s:find("quickens") and "q" or s:find("slows") and "s" or s:find("Rounds") and "p" or "o"
  self[k] = (self[k] or 0) + 1
end
return F`

const encLawSetup = `
ES = { clone_object("areas/t/lawenc"), clone_object("areas/t/lawenc") }
FS, UIDS = {}, { {}, {} }
function NEWF(i, uid)
  FS[uid] = clone_object("areas/t/lawfighter")
  FS[uid].id = uid
  UIDS[i][#UIDS[i] + 1] = uid
end
function DUMP(i)
  local E = ES[i]
  local ids, heard = {}, {}
  for _, f in ipairs(E.fighters) do ids[#ids + 1] = objectp(f) and f.id or "d" end
  for _, uid in ipairs(UIDS[i]) do
    local f = FS[uid]
    heard[#heard + 1] = objectp(f) and (uid .. ":" .. (f.q or 0) .. "." .. (f.s or 0) .. "." .. (f.p or 0) .. "." .. (f.o or 0)) or (uid .. ":x")
  end
  return table.concat({ tostring(E.running), E.round, E.speed, table.concat(E.log, ","),
    table.concat(ids, ","), table.concat(heard, " ") }, "|")
end
return 1`

// encM is the model of one encounter.
type encM struct {
	mode                string
	running             bool
	speed               string
	round, quiet, floor int
	due                 int   // second of the next timer, when running
	list                []int // uids in order, destroyed ones until the next round
	fresh               map[int]bool
	pend                map[int]string
	failA, failR, failM bool
	failP               bool // the pace hook raises: no pace counts, the fight goes on
	log                 []string
	uids                []int // every fighter ever made for it, in order
	starts              []int // where each fight begins in the log
}

type EncounterLaw struct {
	arBase
	now   int
	next  int
	m     [2]*encM
	alive map[int]bool
	melee map[int]bool
	pace  map[int]string // the Lua literal each fighter's pace was set to
	heard map[int]*[4]int
	slot  [2][3]int // slot -> uid
}

func newEncM() *encM {
	return &encM{mode: "two-speed", speed: "slow", fresh: map[int]bool{}, pend: map[int]string{}}
}

func (l *EncounterLaw) Runs() int       { return 25 }
func (l *EncounterLaw) MaxActions() int { return 60 }

func (l *EncounterLaw) Given() error {
	l.bad, l.now, l.next = "", 0, 0
	l.m = [2]*encM{newEncM(), newEncM()}
	l.alive, l.melee, l.pace, l.heard = map[int]bool{}, map[int]bool{}, map[int]string{}, map[int]*[4]int{}
	l.h = arHost(l.t, l.st, map[string]string{
		"areas/t/lawenc.lua": encLawClass, "areas/t/lawfighter.lua": encLawFighter,
	}, nil)
	l.h.ev(encLawSetup)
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
	l.h.ev(fmt.Sprintf("NEWF(%d, %d) return 1", i+1, uid))
	l.slot[i][s] = uid
	l.alive[uid], l.heard[uid] = true, &[4]int{}
	l.m[i].uids = append(l.m[i].uids, uid)
}

func (l *EncounterLaw) tellAll(m *encM, kind int) {
	for _, u := range m.list {
		if l.alive[u] {
			l.heard[u][kind]++
		}
	}
}

func (l *EncounterLaw) finish(m *encM) {
	if m.running {
		m.running = false
		l.tellAll(m, 3)
	}
}

// step is the second `now` arriving.
func (l *EncounterLaw) step(m *encM) {
	if m.running && m.due == l.now {
		l.resolve(m)
	}
}

const paceCap = 20

// paceOf is what a pace literal means: a positive number, cut to the cap; anything else none.
func paceOf(lit string) int {
	n, err := strconv.Atoi(lit)
	if err != nil || n <= 0 {
		return 0
	}
	return min(n, paceCap)
}

// refloor is the model of looking at the paces again: the longest one in the fight, told to
// everyone when it changes (R31, R60). It takes effect with the next round (R62).
func (l *EncounterLaw) refloor(m *encM) {
	floor := 0
	for _, u := range m.list {
		if l.alive[u] && !m.failP {
			floor = max(floor, paceOf(l.pace[u]))
		} else if l.alive[u] {
			l.st.hit("fail/pace")
		}
	}
	if floor != m.floor {
		m.floor = floor
		l.tellAll(m, 2)
		l.st.hit("pace/told")
		if floor == paceCap {
			l.st.hit("pace/cap")
		}
	}
}

func (m *encM) roundLen(speed string) int {
	n := 6
	if speed == "fast" {
		n = 2
	}
	return max(n, m.floor)
}

func (l *EncounterLaw) resolve(m *encM) {
	live := m.list[:0:0]
	for _, u := range m.list {
		if l.alive[u] {
			live = append(live, u)
		} else {
			l.st.hit("pruned")
		}
	}
	m.list = live
	for _, u := range live {
		if m.fresh[u] {
			l.st.hit("fresh/skipped")
			continue
		}
		if m.failA {
			l.st.hit("fail/act")
			l.finish(m)
			return
		}
		a, ok := m.pend[u]
		if !ok {
			a = "hold"
			l.st.hit("act/hold")
		} else {
			l.st.hit("act/chosen")
		}
		m.log = append(m.log, fmt.Sprintf("%d:%d:%s", m.round+1, u, a))
	}
	m.pend, m.fresh = map[int]string{}, map[int]bool{}
	m.round++
	l.st.hit("round")
	if m.failR {
		l.st.hit("fail/round")
		l.finish(m)
		return
	}
	if len(live) > 0 && m.failM {
		l.st.hit("fail/melee")
		l.finish(m)
		return
	}
	melee := false
	for _, u := range live {
		if l.melee[u] {
			melee = true
		}
	}
	if melee {
		m.quiet = 0
	} else {
		m.quiet++
	}
	l.refloor(m)
	if m.mode == "two-speed" {
		from, to := m.speed, ""
		if from == "slow" && melee {
			to = "fast"
		} else if from == "fast" && m.quiet >= 3 {
			to = "slow"
		}
		if to != "" {
			m.speed = to
			if m.roundLen(from) != m.roundLen(to) { // a pace floor can make them the same (R61)
				l.tellAll(m, map[string]int{"fast": 0, "slow": 1}[to])
				l.st.hit(map[string]string{"fast": "quicken", "slow": "slow"}[to])
			} else {
				l.st.hit("speed/suppressed")
			}
		}
	}
	if len(live) == 0 {
		l.st.hit("end/empty")
		l.finish(m)
		return
	}
	m.due = l.now + m.roundLen(m.speed)
}

func (l *EncounterLaw) startF(i int, mode string) {
	m := l.m[i]
	want := "false"
	if !m.running { // the mode is set by the game before start; a running fight keeps its own
		want = "true"
		m.mode, m.running, m.round, m.quiet, m.floor = mode, true, 0, 0, 0
		m.speed = "slow"
		if mode == "fast" {
			m.speed = "fast"
		}
		m.pend, m.fresh = map[int]string{}, map[int]bool{}
		l.refloor(m)
		m.due = l.now + m.roundLen(m.speed)
		m.starts = append(m.starts, len(m.log))
		l.st.hit("start/" + mode)
		l.h.ev(fmt.Sprintf("ES[%d].mode = %q return 1", i+1, mode))
	} else {
		l.st.hit("start/again")
	}
	l.want("start", l.call(i, "start()"), want)
}

func (l *EncounterLaw) addF(i, s int) {
	m, uid := l.m[i], l.slot[i][s]
	want := l.alive[uid] && !l.memberOf(m, uid)
	if want {
		m.list = append(m.list, uid)
		if m.running {
			m.fresh[uid] = true
			l.st.hit("add/fresh")
		}
		l.st.hit("add")
	} else {
		l.st.hit("add/refused")
	}
	l.want("add", l.call(i, fmt.Sprintf("add(FS[%d])", uid)), fmt.Sprint(want))
}

func (l *EncounterLaw) flag(i, s int, v bool) {
	if uid := l.slot[i][s]; l.alive[uid] {
		l.melee[uid] = v
		l.h.ev(fmt.Sprintf("FS[%d].melee = %v return 1", uid, v))
	}
}

// setPace gives a fighter's player a pace, as a Lua literal: a number, or anything that is not.
func (l *EncounterLaw) setPace(i, s int, lit string) {
	if uid := l.slot[i][s]; l.alive[uid] {
		l.pace[uid] = lit
		l.h.ev(fmt.Sprintf("FS[%d].pace = %s return 1", uid, lit))
	}
}

func (l *EncounterLaw) scenario(i int, kind string) {
	l.st.hit("scenario/" + kind)
	m := l.m[i]
	for s := range 3 { // everyone alive, in it, and a calm start
		if uid := l.slot[i][s]; !l.alive[uid] {
			l.spawn(i, s)
		}
		if kind == "newcomer" && s == 2 {
			continue
		}
		if !l.memberOf(m, l.slot[i][s]) {
			l.addF(i, s)
		}
		l.flag(i, s, false)
		l.setPace(i, s, "nil")
	}
	if !m.running {
		l.startF(i, "two-speed")
	}
	switch kind {
	case "brawl":
		l.flag(i, 0, true)
	case "newcomer":
		if !l.memberOf(m, l.slot[i][2]) {
			l.addF(i, 2) // fresh: its pace counts from the next round (R62)
		}
		l.setPace(i, 2, "12")
	case "paced":
		l.setPace(i, 0, "8")
	case "capped":
		l.setPace(i, 1, "99")
	}
}

func (l *EncounterLaw) call(i int, call string) string {
	return l.h.ev(fmt.Sprintf("return tostring((ES[%d]:%s))", i+1, call))
}

func (l *EncounterLaw) want(what, got, want string) {
	if got != want {
		l.failf("%s: lib %s, model %s", what, got, want)
	}
}

func (l *EncounterLaw) memberOf(m *encM, uid int) bool {
	for _, u := range m.list {
		if u == uid {
			return true
		}
	}
	return false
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
			heard[k] = fmt.Sprintf("%d:%d.%d.%d.%d", u, h[0], h[1], h[2], h[3])
		} else {
			heard[k] = fmt.Sprintf("%d:x", u)
		}
	}
	return strings.Join([]string{fmt.Sprint(m.running), fmt.Sprint(m.round), m.speed, strings.Join(m.log, ","),
		strings.Join(ids, ","), strings.Join(heard, " ")}, "|")
}

func (l *EncounterLaw) verify() {
	for i := range 2 {
		got := l.h.ev(fmt.Sprintf("return DUMP(%d)", i+1))
		if want := l.dump(l.m[i]); got != want {
			l.failf("encounter %d differs after %d s:\n lib   %s\n model %s", i+1, l.now, got, want)
		}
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

func (l *EncounterLaw) Check(c *lexlegis.C) {
	c.Verify(l.bad == "", "%s", l.bad)
	l.verify()
	c.Verify(l.bad == "", "%s", l.bad)
}

func (l *EncounterLaw) Actions() []lexlegis.ActionDef {
	enc := lexlegis.In("enc", gen.Int(0, 1))
	slot := lexlegis.In("slot", gen.Int(0, 2))
	return []lexlegis.ActionDef{
		lexlegis.Action("start", lexlegis.Inputs{enc, lexlegis.In("mode", gen.Choice([]string{"two-speed", "two-speed", "slow", "fast"}))}, l.startF),
		lexlegis.Action("add", lexlegis.Inputs{enc, slot}, l.addF),
		// scenario goes straight to the states the core logic needs, which random calls reach
		// too seldom: a brawl (melee, then calm), a newcomer with a long pace, a fighter with a
		// pace, and one with a pace over the cap.
		lexlegis.Action("scenario", lexlegis.Inputs{enc, lexlegis.In("kind", gen.Choice([]string{"brawl", "newcomer", "paced", "capped"}))},
			l.scenario),
		lexlegis.Action("remove", lexlegis.Inputs{enc, slot}, func(i, s int) {
			m, uid := l.m[i], l.slot[i][s]
			for k, u := range m.list {
				if u == uid {
					m.list = append(m.list[:k:k], m.list[k+1:]...)
					break
				}
			}
			delete(m.pend, uid)
			delete(m.fresh, uid)
			l.st.hit("remove")
			l.call(i, fmt.Sprintf("remove(FS[%d])", uid))
		}),
		lexlegis.Action("choose", lexlegis.Inputs{enc, slot, lexlegis.In("a", gen.Choice([]string{"aim", "hit", "run", "two words", "nil"}))},
			func(i, s int, a string) {
				m, uid := l.m[i], l.slot[i][s]
				want := l.memberOf(m, uid)
				lua := fmt.Sprintf("choose(FS[%d], %q)", uid, a)
				if a == "nil" {
					lua = fmt.Sprintf("choose(FS[%d], nil)", uid)
				}
				if want {
					if a == "nil" {
						delete(m.pend, uid)
					} else {
						m.pend[uid] = a
					}
					l.st.hit("choose")
				} else {
					l.st.hit("choose/refused")
				}
				l.want("choose", l.call(i, lua), fmt.Sprint(want))
			}),
		lexlegis.Action("melee", lexlegis.Inputs{enc, slot, lexlegis.In("on", gen.Choice([]bool{true, true, false}))},
			func(i, s int, v bool) { l.flag(i, s, v) }),
		lexlegis.Action("pace", lexlegis.Inputs{enc, slot,
			lexlegis.In("lit", gen.Choice([]string{"nil", "3", "8", "12", "25", "'x'", "'8'", "-5", "0", "true"}))},
			func(i, s int, lit string) { l.setPace(i, s, lit) }),
		// calm ends all melee and every pace in one encounter, so a fast fight can slow again.
		lexlegis.Action("calm", lexlegis.Inputs{enc}, func(i int) {
			for _, uid := range l.slot[i] {
				if l.alive[uid] {
					l.melee[uid], l.pace[uid] = false, "nil"
					l.h.ev(fmt.Sprintf("FS[%d].melee, FS[%d].pace = false, nil return 1", uid, uid))
				}
			}
			l.st.hit("calm")
		}),
		lexlegis.Action("destruct", lexlegis.Inputs{enc, slot}, func(i, s int) {
			if uid := l.slot[i][s]; l.alive[uid] {
				l.alive[uid] = false
				l.h.ev(fmt.Sprintf("destruct(FS[%d]) return 1", uid))
				l.st.hit("destruct")
			}
		}),
		lexlegis.Action("respawn", lexlegis.Inputs{enc, slot}, func(i, s int) {
			if !l.alive[l.slot[i][s]] {
				l.spawn(i, s)
				l.st.hit("respawn")
			}
		}),
		lexlegis.Action("fail", lexlegis.Inputs{enc, lexlegis.In("hook", gen.Int(0, 3)), lexlegis.In("on", gen.Choice([]bool{false, false, false, true}))}, func(i, hook int, v bool) {
			m := l.m[i]
			name := [...]string{"faila", "failr", "failm", "failp"}[hook]
			*[...]*bool{&m.failA, &m.failR, &m.failM, &m.failP}[hook] = v
			l.h.ev(fmt.Sprintf("ES[%d].%s = %v return 1", i+1, name, v))
		}),
		lexlegis.Action("tick", lexlegis.Inputs{lexlegis.In("n", gen.Int(1, 12))}, l.tick),
		lexlegis.Action("run", lexlegis.Inputs{lexlegis.In("n", gen.Int(12, 30))}, l.tick),
	}
}

func (l *EncounterLaw) tick(n int) {
	for range n {
		l.h.advance(time.Second)
		l.now++
		for i := range 2 {
			l.step(l.m[i])
		}
		l.verify()
		if l.bad != "" {
			return
		}
	}
}

func TestEncounterLaw(t *testing.T) {
	st := &arStats{n: map[string]int{}}
	lexlegis.Run(t, func() *EncounterLaw { return &EncounterLaw{arBase: arBase{t: t, st: st}} })
	arNeed(t, st, "EncounterLaw", "start/two-speed", "start/slow", "start/fast", "start/again", "add", "add/fresh",
		"add/refused", "remove", "choose", "choose/refused", "act/hold", "act/chosen", "round", "quicken", "slow", "scenario/brawl", "scenario/newcomer",
		"pace/told", "pace/cap", "speed/suppressed", "scenario/paced", "scenario/capped", "calm", "pruned", "fresh/skipped", "destruct", "respawn", "fail/act", "fail/round",
		"fail/melee", "fail/pace", "end/empty")
}
