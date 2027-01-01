package luart

import (
	"fmt"
	"strings"
	"testing"

	"github.com/Whealinghold/whealinghold-go/driver/internal/vm"
	"github.com/quodlex/lexlegis-go"
	"github.com/quodlex/lexlegis-go/gen"
)

// LinkdeadLaw (S89, R102): two characters connect, drop, quit, log in again, are put in fights and
// time goes by, on the real master and accounts. The model says where each character is: offline,
// live (one connection) or kept (link dead). After every step: a name has one object and at most
// one open connection; a kept character is flagged, in a fight and younger than the limit; a live
// one is not flagged and holds a session; a kept one that comes back is the same object and is
// present in its fight; a drop outside a fight, and any take-over, keeps nothing.

const ldLimit = 20

var ldNames = []string{"alice", "bobby"}

type LinkdeadLaw struct {
	arBase
	w     *world
	state map[string]string // offline | live | kept
	conn  map[string]vm.ConnID
	ids   map[string][]vm.ConnID
	since map[string]int // model clock when it was kept
	now   int
	next  vm.ConnID
}

func (l *LinkdeadLaw) Runs() int { return 20 }

func (l *LinkdeadLaw) Given() error {
	l.w = newWorld(l.t, fmt.Sprintf("linkdead_seconds = %d", ldLimit),
		map[string]string{"areas/t/plain.lua": encPlainClass, "areas/t/long.lua": ldLong})
	l.state, l.conn, l.ids, l.since = map[string]string{}, map[string]vm.ConnID{}, map[string][]vm.ConnID{}, map[string]int{}
	l.next = 10
	for i, n := range ldNames {
		id := vm.ConnID(i + 1)
		l.w.register(id, n, n)
		l.w.drop(id)
		l.state[n] = "offline"
	}
	return nil
}

func (l *LinkdeadLaw) hit(k string) { l.st.hit(k) }

// snap reads what the lib holds for name: live objects, kept, the fight it is in, the age kept.
func (l *LinkdeadLaw) snap(name string) (live int, kept bool, fight bool, flagged bool, age int) {
	out := l.w.ev(`local n = "` + name + `"
	  local live, p = 0, nil
	  for _, q in pairs(M.players) do if q:name() == n then live, p = live + 1, q end end
	  local k = M.linkdead[n]
	  p = k or p
	  local f = p and find_object("lode/daemons/encounters"):of(p) ~= nil
	  return live .. "," .. tostring(k ~= nil) .. "," .. tostring(f) .. "," .. tostring(p ~= nil and p.linkdead == true) .. "," .. (k and (time() - k.linkdead_since) or 0)`)
	parts := strings.Split(out, ",")
	fmt.Sscan(parts[0], &live)
	fmt.Sscan(parts[4], &age)
	return live, parts[1] == "true", parts[2] == "true", parts[3] == "true", age
}

func (l *LinkdeadLaw) login(n string) {
	id := l.next
	l.next++
	l.w.join(id, n, n, false)
	l.conn[n] = id
	l.ids[n] = append(l.ids[n], id)
}

// drop runs the drop (or quit) and checks what became of the character.
func (l *LinkdeadLaw) drop(n string, do func()) {
	_, _, fight, _, _ := l.snap(n)
	do()
	_, kept, _, _, _ := l.snap(n)
	if kept != fight {
		l.failf("%s dropped (in a fight: %v) and kept = %v", n, fight, kept)
	}
	if kept {
		l.state[n], l.since[n] = "kept", l.now
		l.hit("kept")
	} else {
		l.state[n] = "offline"
		l.hit("drop_not_in_fight")
	}
}

func (l *LinkdeadLaw) Actions() []lexlegis.ActionDef {
	who := gen.Choice(ldNames)
	return []lexlegis.ActionDef{
		lexlegis.Action("connect", lexlegis.Inputs{lexlegis.In("who", who)}, l.connect),
		// a player who was kept comes back: the return the law leans on
		lexlegis.Action("return", lexlegis.Inputs{lexlegis.In("who", who)}, func(n string) {
			if l.state[n] == "kept" {
				l.connect(n)
			}
		}),
		lexlegis.Action("drop", lexlegis.Inputs{lexlegis.In("who", who)}, func(n string) {
			if l.state[n] == "live" {
				l.drop(n, func() { l.w.drop(l.conn[n]) })
			}
		}),
		lexlegis.Action("quit", lexlegis.Inputs{lexlegis.In("who", who)}, func(n string) {
			if l.state[n] == "live" {
				l.drop(n, func() { l.w.line(l.conn[n], "/quit") })
				if l.state[n] == "kept" {
					l.hit("quit_kept")
				}
			}
		}),
		lexlegis.Action("fight", lexlegis.Inputs{lexlegis.In("class", gen.Choice([]string{"plain", "long"}))}, func(class string) {
			if l.w.ev(`return tostring(E ~= nil and E.running == true)`) == "true" {
				return
			}
			l.startFight(class)
		}),
		// linger is the script behind the time limit: a long fight, its player gone, and the clock past the limit.
		lexlegis.Action("linger", lexlegis.Inputs{lexlegis.In("who", who)}, func(n string) {
			l.w.ev(`if E and E.running then E:finish() end return 1`)
			if l.state[n] == "offline" {
				l.login(n)
				l.state[n] = "live"
			}
			l.startFight("long")
			if l.state[n] == "live" {
				l.drop(n, func() { l.w.drop(l.conn[n]) })
			}
			l.beat(ldLimit + 2)
		}),
		// flicker: dropped in a fight and back at once. flee: dropped, and the fight ends under it.
		lexlegis.Action("flicker", lexlegis.Inputs{lexlegis.In("who", who)}, func(n string) {
			l.dropInFight(n)
			if l.state[n] == "kept" {
				l.connect(n)
			}
		}),
		lexlegis.Action("flee", lexlegis.Inputs{lexlegis.In("who", who)}, func(n string) {
			l.dropInFight(n)
			l.w.ev(`if E and E.running then E:finish() end return 1`)
			l.beat(2)
		}),
		lexlegis.Action("end", lexlegis.Inputs{}, func() {
			l.w.ev(`if E and E.running then E:finish() end return 1`)
			l.beat(2)
		}),
		lexlegis.Action("wait", lexlegis.Inputs{lexlegis.In("secs", gen.Choice([]int{2, 6, 14, 30}))}, func(n int) {
			l.beat(n)
		}),
	}
}

func (l *LinkdeadLaw) connect(n string) {
	switch l.state[n] {
	case "offline":
		l.login(n)
		l.state[n] = "live"
		l.hit("connect")
	case "live": // a second login takes over: the old connection closes, nothing is kept
		l.w.ev(`OLD = M.players[` + fmt.Sprint(l.conn[n]) + `] return 1`)
		l.login(n)
		l.w.pump()
		l.hit("double_login")
		if _, kept, _, _, _ := l.snap(n); kept {
			l.failf("a take-over kept %s", n)
		}
		l.hit("takeover_not_kept")
	case "kept":
		l.w.ev(`OLD = M.linkdead["` + n + `"] return 1`)
		l.login(n)
		if l.w.ev(`return tostring(M.players[`+fmt.Sprint(l.conn[n])+`] == OLD)`) != "true" {
			l.failf("%s came back as a new object", n)
		}
		if l.w.ev(`return tostring(OLD.linkdead)`) != "nil" {
			l.failf("%s still flagged after coming back", n)
		}
		if l.w.ev(`local e = find_object("lode/daemons/encounters"):of(OLD) return tostring(e == nil or e:present(OLD))`) != "true" {
			l.failf("%s is not present in its fight after coming back", n)
		}
		l.state[n] = "live"
		l.hit("resumed")
	}
}

// dropInFight puts n in a fight (a new long one when none runs) and drops its connection.
func (l *LinkdeadLaw) dropInFight(n string) {
	if l.state[n] == "offline" {
		l.login(n)
		l.state[n] = "live"
	}
	if l.w.ev(`return tostring(E ~= nil and E.running == true)`) != "true" {
		l.startFight("long")
	} else if l.w.ev(`return tostring(E:has(M.players[`+fmt.Sprint(l.conn[n])+`]))`) != "true" {
		l.w.ev(`E:add(M.players[` + fmt.Sprint(l.conn[n]) + `]) return 1`)
	}
	if l.state[n] == "live" {
		l.drop(n, func() { l.w.drop(l.conn[n]) })
	}
}

func (l *LinkdeadLaw) startFight(class string) {
	src := `E = clone_object("areas/t/` + class + `") E:start()`
	for _, n := range ldNames {
		src += ` do local p = M.linkdead["` + n + `"]`
		for _, id := range l.ids[n] {
			src += ` p = p or M.players[` + fmt.Sprint(id) + `]`
		}
		src += ` if p then E:add(p) end end`
	}
	l.w.ev(src + ` return 1`)
	l.hit("fight/" + class)
}

// beat lets n seconds pass (n is even: the last second has its heartbeat).
func (l *LinkdeadLaw) beat(n int) {
	l.w.beat(n)
	l.now += n
}

func (l *LinkdeadLaw) Check(c *lexlegis.C) {
	if l.bad != "" {
		c.Verify(false, "%s", l.bad)
	}
	live := 0
	for _, n := range ldNames {
		cnt, kept, fight, flagged, age := l.snap(n)
		c.Verify(cnt+b2i(kept) <= 1, "%s has %d live objects and kept = %v", n, cnt, kept)
		open := 0
		for _, id := range l.ids[n] {
			if l.w.open[id] {
				open++
			}
		}
		c.Verify(open <= 1, "%s has %d open connections", n, open)
		switch {
		case kept:
			c.Verify(l.state[n] == "kept", "%s is kept but the model has it %s", n, l.state[n])
			c.Verify(flagged, "%s is kept and not flagged", n)
			c.Verify(fight, "%s is kept and in no fight", n)
			c.Verify(age < ldLimit, "%s is kept for %d seconds", n, age)
		case cnt == 1:
			live++
			c.Verify(l.state[n] == "live", "%s is live but the model has it %s", n, l.state[n])
			c.Verify(!flagged, "%s is live and flagged", n)
		default:
			if l.state[n] == "kept" { // let go: by the clock or by the end of its fight
				if l.now-l.since[n] >= ldLimit {
					l.hit("reaped_time")
				} else {
					l.hit("reaped_fight")
				}
			}
			c.Verify(l.state[n] != "live", "%s was live and has gone", n)
			l.state[n] = "offline"
		}
	}
	c.Verify(l.w.size(l.w.accounts(), "sessions") == live && l.w.size(l.w.accounts(), "online") == live,
		"sessions %d, online %d, live %d", l.w.size(l.w.accounts(), "sessions"), l.w.size(l.w.accounts(), "online"), live)
}

func b2i(b bool) int {
	if b {
		return 1
	}
	return 0
}

func TestLinkdeadLaw(t *testing.T) {
	st := &arStats{n: map[string]int{}}
	run := func() { lexlegis.Run(t, func() *LinkdeadLaw { return &LinkdeadLaw{arBase: arBase{t: t, st: st}} }) }
	arNeedMin(t, st, "LinkdeadLaw", run, 5, map[string]int{"reaped_time": 3, "reaped_fight": 3},
		"kept", "resumed", "reaped_time", "reaped_fight", "takeover_not_kept", "quit_kept", "double_login",
		"drop_not_in_fight", "connect", "fight/plain", "fight/long")
}
