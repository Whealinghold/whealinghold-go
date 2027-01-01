package luart

import (
	"fmt"
	"slices"
	"sort"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/quodlex/lexlegis-go"
	"github.com/quodlex/lexlegis-go/gen"

	"github.com/Whealinghold/whealinghold-go/driver/internal/vm"
)

// Two laws for the boundary events of the Time daemon (lode/daemons/time.lua, doc/lib/calendar.md
// "Boundary events"). Both keep ONE model written here from the contract, not from the Lua:
//
//	TimeEventLaw       the unit: Time:on, Time:off, the tick and the timer, driven by direct calls.
//	                   Hostile arguments, a subscriber that raises, one that scribbles on its fields,
//	                   destructed subscribers, events switched off and on in the config, T:reload,
//	                   and T:set, T:pause and T:resume with jumps in both directions.
//	TimeEventClockLaw  the same events through the real master: a staff client types /time set,
//	                   pause and resume, a player types the same and is refused, config edits change
//	                   a clock's rate or drop it and bring it back, the server restarts. Four clocks
//	                   at rates from 0.25 to 10000 run on two calendars.
//
// The model counts boundaries from the clock arithmetic and the calendar (Go's time package for the
// standard calendar). It keeps for every clock and kind the index of the last boundary reported, and
// replays every tick the daemon makes. A tick is seen through a hook on Time.tick that records
// whether it ran or was ignored as a stale timer (the contract lets a nearer timer outrun an older
// one); the rest is the model's: one event per kind and tick, skipped = n - 1, nothing for a clock
// that went back, subscribers pruned when destructed, the subscribers of a clock that left the
// config dropped, the metrics and the gauge. A liveness rule checks the timer: after a call that
// arms it, a wall time of 61 s must give a tick.

const evTMax = 1 << 52

var evKinds = []string{"hour", "day", "season"}

type evCfg struct {
	present bool
	cal     string
	rate    float64
	origin  int64
}

func (c *evCfg) eff() (teff, bool) {
	if !c.present || !(c.rate >= 0.001 && c.rate <= 10000) {
		return teff{}, false
	}
	return teff{cal: c.cal, rate: c.rate, origin: c.origin}, true
}

var evNames = []string{"main", "fast", "plain", "slow"}

func evStartCfg() map[string]*evCfg {
	return map[string]*evCfg{
		"main":  {true, "standard", 1, 0},
		"fast":  {true, "simple", 10000, 0},
		"plain": {true, "standard", 2, 1_000_000_000},
		"slow":  {true, "simple", 0.25, 1000},
	}
}

type evEvent struct {
	clock, kind string
	skipped     int64
	ids         []int // the live subscribers that were called
	g           int64 // the game second of the clock when it was sent
}

type evModel struct {
	t     int64
	cfg   map[string]*evCfg
	recs  map[string]*trec
	reg   map[string]teff
	off   bool           // events = false in the config
	slots []int          // slot -> id of the object in it
	behav []string       // slot -> behaviour ("rec", "throw", "mut")
	of    map[int]string // id -> behaviour
	dead  map[int]bool   // ids destructed
	next  int            // next id
	subs  map[string]map[string]map[int]bool
	last  map[string]map[string]int64
	nsubs int
	gauge bool
	armed bool // a timer is pending (set by a call that arms it, used up by a tick)
	cnt   map[string]float64
}

func newEvModel() *evModel {
	m := &evModel{
		t: fixedNow.Unix(), cfg: evStartCfg(), recs: map[string]*trec{}, off: false,
		behav: []string{"rec", "rec", "throw", "mut", "rec", "throw"},
	}
	m.reset()
	m.registry()
	for n, e := range m.reg {
		m.recs[n] = &trec{cal: e.cal, rate: e.rate, aGame: e.origin}
	}
	return m
}

// reset is what a restart does to the subscribers and the counters: they are gone.
func (m *evModel) reset() {
	m.of, m.dead, m.next = map[int]string{}, map[int]bool{}, 0
	m.subs, m.last = map[string]map[string]map[int]bool{}, map[string]map[string]int64{}
	m.nsubs, m.gauge, m.armed = 0, false, false
	m.cnt = map[string]float64{}
	m.slots = make([]int, len(m.behav))
	for i := range m.slots {
		m.slots[i] = m.newID(m.behav[i])
	}
}

func (m *evModel) newID(b string) int {
	m.next++
	m.of[m.next] = b
	return m.next
}

func (m *evModel) registry() {
	m.reg = map[string]teff{}
	for _, n := range evNames {
		if e, ok := m.cfg[n].eff(); ok {
			m.reg[n] = e
		}
	}
}

func (m *evModel) game(name string, t int64) int64 { return gameAt(m.recs[name], m.reg[name], t) }

func evSeason(cal string, g int64) int64 {
	if cal != "standard" { // the simple calendar has no seasons: the index never moves
		return 0
	}
	u := time.Unix(g, 0).UTC()
	y, mo := int64(u.Year()), int(u.Month())
	if mo < 3 { // before the first season: the last one of the year before
		return (y-1)*4 + 4
	}
	i := int64(1)
	for n, at := range []int{3, 6, 9, 12} {
		if at <= mo {
			i = int64(n + 1)
		}
	}
	return y*4 + i
}

func (m *evModel) idx(name, kind string, t int64) int64 {
	g := m.game(name, t)
	switch kind {
	case "hour":
		return g / 3600
	case "day":
		return g / 86400
	}
	return evSeason(m.reg[name].cal, g)
}

// wanted: a running clock of the registry has a subscriber set that is not empty (dead members
// count until a tick prunes them).
func (m *evModel) wanted() bool {
	for name, kinds := range m.subs {
		if _, ok := m.reg[name]; !ok || m.recs[name].paused {
			continue
		}
		for _, set := range kinds {
			if len(set) > 0 {
				return true
			}
		}
	}
	return false
}

// arm is Time:arm: nothing when events are off or nobody waits; a pending timer stays.
func (m *evModel) arm() {
	if !m.off && m.wanted() {
		m.armed = true
	}
}

// countChange is the time_changes metric of one staff change: its kind, or refused.
func (m *evModel) countChange(kind string, ok bool) {
	if !ok {
		kind = "refused"
	}
	m.count("time_changes/" + kind)
}

func (m *evModel) count(k string) { m.cnt[k]++ }

func (m *evModel) setGauge() { m.gauge = true }

// on is Time:on. It gives whether it was accepted and which refusal counted.
func (m *evModel) on(clock, kind string, obj int) (bool, string) {
	k := strings.Trim(kind, "'")
	switch {
	case !strings.HasPrefix(kind, "'") || !slices.Contains(evKinds, k):
		return false, "kind"
	case !strings.HasPrefix(clock, "'") || m.regOf(clock) == "":
		return false, "clock"
	case obj < 0 || m.dead[obj]:
		return false, "object"
	case m.off:
		return false, "off"
	}
	name := m.regOf(clock)
	if m.subs[name] == nil {
		m.subs[name] = map[string]map[int]bool{}
	}
	if m.subs[name][k] == nil {
		m.subs[name][k] = map[int]bool{}
	}
	if !m.subs[name][k][obj] {
		m.nsubs++
		m.setGauge()
	}
	m.subs[name][k][obj] = true
	if m.last[name] == nil {
		m.last[name] = map[string]int64{}
	}
	if _, ok := m.last[name][k]; !ok {
		m.last[name][k] = m.idx(name, k, m.t)
	}
	m.arm()
	return true, ""
}

// regOf is the clock a Lua literal ('main') names, or "" if it is not in the registry.
func (m *evModel) regOf(lit string) string {
	if !strings.HasPrefix(lit, "'") {
		return ""
	}
	n := strings.Trim(lit, "'")
	if _, ok := m.reg[n]; ok {
		return n
	}
	return ""
}

// offCall is Time:off. A subscription is found by the raw names, whether or not the clock is in the
// registry (a dropped clock keeps its set until a tick).
func (m *evModel) offCall(clock, kind string, obj int) bool {
	if !strings.HasPrefix(clock, "'") || !strings.HasPrefix(kind, "'") || obj < 0 {
		return false
	}
	set := m.subs[strings.Trim(clock, "'")][strings.Trim(kind, "'")]
	if set == nil || !set[obj] {
		return false
	}
	delete(set, obj)
	m.nsubs = max(0, m.nsubs-1)
	m.setGauge()
	return true
}

func (m *evModel) liveIDs(set map[int]bool) []int {
	var out []int
	for id := range set {
		if !m.dead[id] {
			out = append(out, id)
		}
	}
	sort.Ints(out)
	return out
}

// tick replays one tick that ran, at wall time m.t. It returns the events it sent.
func (m *evModel) tick(st *arStats) []evEvent {
	m.armed = false
	if m.off {
		return nil
	}
	var out []evEvent
	var names []string
	for n := range m.subs {
		names = append(names, n)
	}
	sort.Strings(names)
	for _, name := range names {
		if _, ok := m.reg[name]; !ok { // the clock left the config
			delete(m.subs, name)
			delete(m.last, name)
			st.hit("tick/dropclock")
			continue
		}
		for _, kind := range evKinds {
			set := m.subs[name][kind]
			live := m.liveIDs(set)
			if len(live) != len(set) {
				st.hit("tick/prune")
			}
			for id := range set {
				if m.dead[id] {
					delete(set, id)
				}
			}
			if len(live) == 0 {
				delete(m.last[name], kind)
				continue
			}
			i := m.idx(name, kind, m.t)
			prev, had := m.last[name][kind]
			if m.last[name] == nil {
				m.last[name] = map[string]int64{}
			}
			m.last[name][kind] = i
			switch {
			case had && i > prev:
				out = append(out, evEvent{clock: name, kind: kind, skipped: i - prev - 1, ids: live, g: m.game(name, m.t)})
			case had && i < prev:
				st.hit("tick/backward")
			}
		}
	}
	n := 0
	for _, kinds := range m.subs {
		for _, set := range kinds {
			n += len(set)
		}
	}
	m.nsubs = n
	m.setGauge()
	for _, e := range out {
		m.count("time_events/" + e.kind)
		if e.skipped > 0 {
			m.cnt["time_skipped/"] += float64(e.skipped)
		}
		for _, id := range e.ids {
			if m.of[id] == "throw" {
				m.count("time_hook_failures/event")
			}
		}
	}
	m.arm()
	return out
}

// reload is Time:reload after a config edit: the registry again, a changed rate re-bases at now, a
// clock new to the registry that has no record starts at its origin, then the timer is set.
func (m *evModel) reload() {
	m.count("time_reloads/")
	m.registry()
	for _, n := range evNames {
		e, ok := m.reg[n]
		if !ok {
			continue
		}
		r := m.recs[n]
		switch {
		case r == nil:
			m.recs[n] = &trec{cal: e.cal, rate: e.rate, aGame: e.origin}
		case r.rate != e.rate:
			rebaseRec(r, m.t)
			r.rate = e.rate
		}
	}
	m.arm()
}

// change is T:set, T:pause or T:resume, and /time set, pause and resume: whether it was accepted.
func (m *evModel) change(kind, name string, secs int64, ok bool) bool {
	e, there := m.reg[name]
	if !there {
		return false
	}
	r := m.recs[name]
	switch kind {
	case "set":
		g := secs - e.offset
		if !ok || g < 0 || g > evTMax {
			return false
		}
		r.aReal, r.aGame = m.t, g
	case "pause":
		if r.paused {
			return false
		}
		rebaseRec(r, m.t)
		r.paused = true
	case "resume":
		if !r.paused {
			return false
		}
		r.aReal, r.paused = m.t, false
	}
	m.arm()
	return true
}

// evParse is the date a staff member types ("2023-3-1 12:00:00") in game seconds, by the rules of
// the two calendars.
func evParse(cal, text string) (int64, bool) {
	date, clock, _ := strings.Cut(text, " ")
	p := strings.Split(date, "-")
	if len(p) != 3 {
		return 0, false
	}
	var n [6]int64
	for i := range p {
		v, err := strconv.ParseInt(p[i], 10, 64)
		if err != nil {
			return 0, false
		}
		n[i] = v
	}
	if clock != "" {
		q := strings.Split(clock, ":")
		if len(q) < 2 || len(q) > 3 {
			return 0, false
		}
		for i := range q {
			v, err := strconv.ParseInt(q[i], 10, 64)
			if err != nil {
				return 0, false
			}
			n[3+i] = v
		}
	}
	y, mo, d, h, mi, s := n[0], n[1], n[2], n[3], n[4], n[5]
	if mo < 1 || mo > 12 || d < 1 || h < 0 || h > 23 || mi < 0 || mi > 59 || s < 0 || s > 59 {
		return 0, false
	}
	tod := h*3600 + mi*60 + s
	if cal == "simple" {
		if d > 30 || y < 1 {
			return 0, false
		}
		return (((y-1)*12+(mo-1))*30+(d-1))*86400 + tod, true
	}
	if y < 1970 || y > 9999 {
		return 0, false
	}
	dim := int64(time.Date(int(y), time.Month(mo)+1, 0, 0, 0, 0, 0, time.UTC).Day())
	if d > dim {
		return 0, false
	}
	return time.Date(int(y), time.Month(mo), int(d), 0, 0, 0, 0, time.UTC).Unix() + tod, true
}

// ---- the harness ----

const evLua = `S = {}
TK = {}
function mkSub(id, behav)
  local o = clone_object("lode/std/item")
  o.calls = {}
  local function rec(kind)
    return function(self, c, f, k)
      -- a scribble of an earlier subscriber (hour, minute or the moon table) must never be seen
      if f.hour == 99 or f.minute == 99 or (f.moon and f.moon.zz) then LEAK = true end
      self.calls[#self.calls + 1] = c .. ":" .. kind .. ":" .. k .. ":" .. f.hour .. ":" .. f.minute .. ":" .. f.second
        .. ":" .. string.format("%.0f", T:now(c))
      if behav == "mut" then f.hour = 99 f.minute = 99 f.moon.zz = 1 end
      if behav == "throw" then error("boom") end
    end
  end
  o.on_hour, o.on_day, o.on_season = rec("hour"), rec("day"), rec("season")
  S[id] = o
  return o
end
function drain()
  local out = {}
  for id, o in pairs(S) do
    if objectp(o) and #o.calls > 0 then out[#out + 1] = id .. "|" .. table.concat(o.calls, ";") o.calls = {} end
  end
  return table.concat(out, "\n")
end
function ticks() local n = 0 for _, v in ipairs(TK) do n = n + v end TK = {} return n end
local orig = T.tick
T.tick = function(self)
  local d = self.tick_due
  TK[#TK + 1] = (d and time() < d - 1) and 0 or 1
  return orig(self)
end
return 1`

type evBase struct {
	arBase
	m *evModel
}

func (b *evBase) cfgText() string {
	var sb strings.Builder
	sb.WriteString("return { default = 'main', clocks = {\n")
	for _, n := range evNames {
		c := b.m.cfg[n]
		if c.present {
			fmt.Fprintf(&sb, "  %s = { calendar = '%s', rate = %s, origin = %d },\n", n, c.cal,
				strconv.FormatFloat(c.rate, 'g', -1, 64), c.origin)
		}
	}
	sb.WriteString("} }")
	return sb.String()
}

func (b *evBase) calText() string {
	if b.m.off {
		return "return { events = false }"
	}
	return "return {}"
}

func (b *evBase) files() map[string]string {
	return map[string]string{"game/config/clocks.lua": b.cfgText(), "game/config/calendar.lua": b.calText()}
}

// install makes the subscribers and the tick hook in the (new) runtime.
func (b *evBase) install() {
	arEv(b.h, evLua)
	for slot, id := range b.m.slots {
		arEv(b.h, fmt.Sprintf("mkSub(%d, %q) return 1", id, b.m.behav[slot]))
	}
}

func (b *evBase) hit(k string) { b.st.hit(k) }

// obj is the Lua expression of an object choice: a slot, or a value that is no object.
func (b *evBase) obj(sel int) (string, int) {
	switch {
	case sel < len(b.m.slots):
		id := b.m.slots[sel]
		return fmt.Sprintf("S[%d]", id), id
	case sel == len(b.m.slots):
		return "'x'", -1
	case sel == len(b.m.slots)+1:
		return "nil", -1
	}
	return "{}", -1
}

func (b *evBase) on(clock, kind string, sel int) {
	expr, id := b.obj(sel)
	got := arEv(b.h, fmt.Sprintf("local ok = T:on(%s, %s, %s) return tostring(ok)", clock, kind, expr))
	ok, why := b.m.on(clock, kind, id)
	switch {
	case ok:
		b.hit("on/ok")
	default:
		b.m.count("time_subscribe_refused/" + why)
		b.hit("on/" + why)
	}
	if got != strconv.FormatBool(ok) {
		b.failf("T:on(%s, %s, %s) gave %s, model %v (%s)", clock, kind, expr, got, ok, why)
	}
}

// subscribe and unsubscribe are on and off with arguments that are right, so that most runs have
// subscribers to call.
func (b *evBase) subscribe(clock, kind string, slot int) { b.on("'"+clock+"'", "'"+kind+"'", slot) }

func (b *evBase) unsubscribe(clock, kind string, slot int) {
	b.offAction("'"+clock+"'", "'"+kind+"'", slot)
}

// subscribeAll puts the first slots on one clock and kind, so that a tick has several to call.
func (b *evBase) subscribeAll(clock, kind string) {
	for slot := range b.m.slots {
		b.on("'"+clock+"'", "'"+kind+"'", slot)
	}
}

// members are the subscriptions the model holds, in a fixed order.
func (b *evBase) members() (out [][3]string) {
	for n, kinds := range b.m.subs {
		for k, set := range kinds {
			for id := range set {
				out = append(out, [3]string{n, k, strconv.Itoa(id)})
			}
		}
	}
	sort.Slice(out, func(i, j int) bool { return strings.Join(out[i][:], "/") < strings.Join(out[j][:], "/") })
	return out
}

// retire takes the n-th existing subscription away with Time:off.
func (b *evBase) retire(n int) {
	ms := b.members()
	mb := ms[n%len(ms)]
	id, _ := strconv.Atoi(mb[2])
	slot := slices.Index(b.m.slots, id)
	if slot < 0 { // an object of an earlier slot value: call off with its id directly
		got := arEv(b.h, fmt.Sprintf("return tostring(T:off('%s', '%s', S[%s]))", mb[0], mb[1], mb[2]))
		if ok := b.m.offCall("'"+mb[0]+"'", "'"+mb[1]+"'", id); got != strconv.FormatBool(ok) {
			b.failf("T:off of an old object gave %s, model %v", got, ok)
		}
		b.hit("off/true")
		return
	}
	b.offAction("'"+mb[0]+"'", "'"+mb[1]+"'", slot)
}

func (b *evBase) hasMembers() bool { return len(b.members()) > 0 }

// pauseCycle pauses a clock, lets the timer run out with nothing to wait for, and resumes it: the
// resume must set the timer again.
func (b *evBase) pauseCycle(clock string, pause, resume func()) {
	pause()
	b.advance(61)
	resume()
	b.advance(61)
	b.hit("cycle/pause")
}

// eventsCycle switches events off, lets the timer run out, switches them on and reloads: the reload
// must set the timer again.
// jumpCycle subscribes, jumps the clock forward past boundaries nobody has ticked yet, and subscribes
// a second object to the same kind: the second must not move the baseline, so the next tick still
// sends the jump to both with the right skipped count.
func (b *evBase) jumpCycle(clock string, jump func()) {
	b.subscribe(clock, "hour", 0)
	jump()
	b.subscribe(clock, "hour", 1)
	b.advance(61)
	b.hit("cycle/jump")
}

// resubCycle empties a kind, lets a tick notice, waits a day, and subscribes again: the baseline must
// be fresh, so the next tick does not report the empty time as skipped boundaries.
func (b *evBase) resubCycle(clock string) {
	b.subscribe(clock, "hour", 0)
	b.unsubscribe(clock, "hour", 0)
	b.advance(61)
	b.advance(86400)
	b.subscribe(clock, "hour", 0)
	b.advance(61)
	b.hit("cycle/resub")
}

func (b *evBase) eventsCycle() {
	b.toggle("false")
	b.advance(61)
	b.toggle("true")
	b.reload()
	b.advance(61)
	b.hit("cycle/events")
}

func (b *evBase) offAction(clock, kind string, sel int) {
	expr, id := b.obj(sel)
	got := arEv(b.h, fmt.Sprintf("return tostring(T:off(%s, %s, %s))", clock, kind, expr))
	ok := b.m.offCall(clock, kind, id)
	b.hit("off/" + strconv.FormatBool(ok))
	if got != strconv.FormatBool(ok) {
		b.failf("T:off(%s, %s, %s) gave %s, model %v", clock, kind, expr, got, ok)
	}
}

func (b *evBase) destruct(slot int) {
	id := b.m.slots[slot]
	if b.m.dead[id] {
		b.hit("destruct/again")
		return
	}
	arEv(b.h, fmt.Sprintf("destruct(S[%d]) return 1", id))
	b.m.dead[id] = true
	b.hit("destruct/" + b.m.behav[slot])
}

func (b *evBase) revive(slot int) {
	if !b.m.dead[b.m.slots[slot]] {
		b.hit("revive/alive")
		return
	}
	id := b.m.newID(b.m.behav[slot])
	b.m.slots[slot] = id
	arEv(b.h, fmt.Sprintf("mkSub(%d, %q) return 1", id, b.m.behav[slot]))
	b.hit("revive/new")
}

// toggle writes events = <val> in game/config/calendar.lua and update()s it; only false turns it off.
func (b *evBase) toggle(val string) {
	b.m.off = val == "false"
	write(b.t, b.h.dir, "game/config/calendar.lua", "return { events = "+val+" }")
	arEv(b.h, "update('game/config/calendar') return 1")
	b.hit("toggle/" + strconv.FormatBool(b.m.off))
}

func (b *evBase) reload() {
	arEv(b.h, "T:reload() return 1")
	b.m.reload()
	b.hit("reload")
}

// rewrite changes the clock config, then update()s it and calls T:reload().
func (b *evBase) rewrite(change func()) {
	change()
	write(b.t, b.h.dir, "game/config/clocks.lua", b.cfgText())
	arEv(b.h, "update('game/config/clocks') T:reload() return 1")
	b.m.reload()
}

// advance moves the wall clock, lets the daemon's timer fire, and checks what the subscribers got.
func (b *evBase) advance(d int) {
	m := b.m
	must := m.armed && d >= 61
	m.t += int64(d)
	b.h.advance(time.Duration(d) * time.Second)
	b.hit("advance")
	ran := arEv(b.h, "return ticks()")
	calls := b.drain()
	var evs []evEvent
	if ran != "0" {
		b.hit("advance/tick")
		evs = m.tick(b.st)
	} else if must {
		b.failf("a timer was armed but no tick ran in %d s", d)
	} else if len(calls) > 0 {
		b.failf("subscribers were called without a tick: %v", calls)
	}
	if must {
		b.hit("live/checked")
	}
	want := map[int][]string{}
	for _, e := range evs {
		b.hit("event/" + e.kind)
		if e.skipped > 0 {
			b.hit("event/skipped")
		}
		if len(e.ids) > 1 {
			b.hit("event/many")
		}
		for _, id := range e.ids {
			switch m.of[id] {
			case "throw":
				b.hit("event/throw")
			case "mut":
				b.hit("event/mut")
			}
			g := e.g
			want[id] = append(want[id], fmt.Sprintf("%s:%s:%d:%d:%d:%d:%d", e.clock, e.kind, e.skipped,
				g%86400/3600, g%3600/60, g%60, g))
		}
	}
	for id := range calls {
		sort.Strings(calls[id])
	}
	for id := range want {
		sort.Strings(want[id])
	}
	for id, w := range want {
		if !slices.Equal(calls[id], w) {
			b.failf("subscriber %d (%s) heard %v, want %v", id, m.of[id], calls[id], w)
		}
	}
	for id, c := range calls {
		if _, ok := want[id]; !ok {
			b.failf("subscriber %d heard %v, want nothing", id, c)
		}
	}
}

func (b *evBase) drain() map[int][]string {
	out := map[int][]string{}
	if arEv(b.h, "return tostring(LEAK)") == "true" && b.bad == "" {
		b.bad = "a subscriber saw what an earlier one wrote into its copy of the fields"
	}
	for _, line := range strings.Split(arEv(b.h, "return drain()"), "\n") {
		if line == "" {
			continue
		}
		id, rest, _ := strings.Cut(line, "|")
		n, _ := strconv.Atoi(id)
		out[n] = strings.Split(rest, ";")
	}
	return out
}

// api is T:set, T:pause or T:resume called directly.
func (b *evBase) api(kind, clock string, date string) {
	secs, okd := int64(0), true
	args := ""
	if kind == "set" {
		var err error
		secs, err = strconv.ParseInt(date, 10, 64)
		okd = err == nil
		args = ", " + date
	}
	got := arEv(b.h, fmt.Sprintf("return tostring(T:%s(%s%s, 'law', 'x') == true)", kind, clock, args))
	name := b.m.regOf(clock)
	ok := name != "" && b.m.change(kind, name, secs, okd)
	b.apiTally(kind, ok, name)
	b.m.countChange(kind, ok)
	if got != strconv.FormatBool(ok) {
		b.failf("T:%s(%s%s) gave %s, model %v", kind, clock, args, got, ok)
	}
}

func (b *evBase) apiTally(kind string, ok bool, name string) {
	switch {
	case ok:
		b.hit(kind + "/ok")
	case name == "":
		b.hit(kind + "/noclock")
	default:
		b.hit(kind + "/refused")
	}
}

// verify is the check after every action: the model against what a caller can see.
func (b *evBase) verify(c *lexlegis.C) {
	c.Verify(b.bad == "", "%s (log %q)", b.bad, b.h.sink.lines)
	if b.bad != "" {
		return
	}
	m := b.m
	var names []string
	for n := range m.reg {
		names = append(names, n)
	}
	sort.Strings(names)
	c.Verify(arEv(b.h, "return table.concat(T:names(), ',')") == strings.Join(names, ","), "names %s vs %v",
		arEv(b.h, "return table.concat(T:names(), ',')"), names)
	for _, n := range names {
		got := arEv(b.h, fmt.Sprintf("return string.format('%%.0f', T:now(%q))", n))
		c.Verify(got == strconv.FormatInt(m.game(n, m.t), 10), "%s is at %s, model %d", n, got, m.game(n, m.t))
		pa := arEv(b.h, fmt.Sprintf("return tostring(T.clocks[%q].rec.paused)", n))
		c.Verify(pa == strconv.FormatBool(m.recs[n].paused), "%s paused %s, model %v", n, pa, m.recs[n].paused)
	}
	st := arEv(b.h, "local s = T:status() return s.subscribers .. '|' .. tostring(s.events)")
	c.Verify(st == fmt.Sprintf("%d|%v", m.nsubs, !m.off), "status %s, model %d|%v", st, m.nsubs, !m.off)
	if m.gauge {
		c.Verify(b.h.m["time_subscribers/"] == float64(m.nsubs), "gauge %v, model %d", b.h.m["time_subscribers/"], m.nsubs)
	}
	for _, k := range []string{"time_events/hour", "time_events/day", "time_events/season", "time_skipped/",
		"time_hook_failures/event", "time_subscribe_refused/kind", "time_subscribe_refused/clock",
		"time_subscribe_refused/object", "time_subscribe_refused/off", "time_changes/set", "time_changes/pause",
		"time_changes/resume", "time_changes/refused", "time_reloads/"} {
		c.Verify(b.h.m[k] == m.cnt[k], "metric %s = %v, model %v", k, b.h.m[k], m.cnt[k])
	}
}

// ---- generators ----

var (
	evSubClocks   = []string{"main", "fast", "fast", "plain", "slow"}
	evStaffClocks = []string{"main", "fast", "fast", "main", "slow", "mars"}
	evClockLits   = []string{"'main'", "'fast'", "'plain'", "'slow'", "'main'", "'fast'", "'mars'", "''", "nil", "5"}
	evKindLits    = []string{"'hour'", "'day'", "'season'", "'hour'", "'day'", "'season'", "'minute'", "''", "nil", "'HOUR'"}
	evSecs        = []int{0, 1, 30, 59, 60, 61, 61, 300, 3599, 3601, 7200, 86400, 3 * 86400, 40 * 86400, 400 * 86400}
	evSecsBig     = []int{61, 61, 3601, 86400, 86400 * 40, 86400 * 400}
	evSlots       = []int{0, 1, 2, 3, 4, 5, 6, 7, 8}
	evToggles     = []string{"false", "true", "false", "nil", "'no'", "{}"}
	// where a clock is set: a second in the game calendar it is on, or text for /time set
	evTargets = []string{"0", "3599", "3600", "86399", "86400", "3456000", "1677628799", "1677628800", "1677542400",
		"1685577600", "1701388800", "1704067200", "1700000000", "1e999", "-5", "x"}
	evDates = []string{"2023-2-28 23:59:59", "2023-3-1", "2023-3-1 00:00:00", "2023-6-1 12:30:00", "2023-12-1",
		"2024-1-1 00:00:00", "1970-1-1", "1969-12-31 23:59:59", "2023-2-29", "2023-1-31", "5-2-3 4:5:6",
		"2023-13-1", "2023-1-1 24:00:00", "2023-9-1 1:00", "2022-12-31 23:59:59", "1-1-1", "junk", "9999-12-31 23:59:59"}
)

// ---- TimeEventLaw ----

type TimeEventLaw struct{ evBase }

func (l *TimeEventLaw) Runs() int       { return 45 }
func (l *TimeEventLaw) MaxActions() int { return 30 }

func (l *TimeEventLaw) Given() error {
	l.bad, l.m = "", newEvModel()
	l.h = arHost(l.t, l.st, l.files(), nil)
	l.install()
	return nil
}

func (l *TimeEventLaw) AfterRun() error {
	if l.h != nil {
		_ = l.h.rt.Close()
		l.h = nil
	}
	return nil
}

func (l *TimeEventLaw) Check(c *lexlegis.C) { l.verify(c) }

func (l *TimeEventLaw) Actions() []lexlegis.ActionDef {
	clock, kind, slot := gen.Choice(evClockLits), gen.Choice(evKindLits), gen.Choice(evSlots)
	return []lexlegis.ActionDef{
		lexlegis.Action("on", lexlegis.Inputs{lexlegis.In("clock", clock), lexlegis.In("kind", kind), lexlegis.In("obj", slot)}, l.on),
		lexlegis.Action("off", lexlegis.Inputs{lexlegis.In("clock", clock), lexlegis.In("kind", kind), lexlegis.In("obj", slot)}, l.offAction),
		lexlegis.Action("subscribe", lexlegis.Inputs{lexlegis.In("clock", gen.Choice(evSubClocks)), lexlegis.In("kind", gen.Choice(evKinds)),
			lexlegis.In("slot", gen.Choice(evSlots[:4]))}, l.subscribe),
		lexlegis.Action("unsubscribe", lexlegis.Inputs{lexlegis.In("clock", gen.Choice(evSubClocks)), lexlegis.In("kind", gen.Choice(evKinds)),
			lexlegis.In("slot", gen.Choice(evSlots[:4]))}, l.unsubscribe),
		lexlegis.Action("subscribe_all", lexlegis.Inputs{lexlegis.In("clock", gen.Choice(evSubClocks)), lexlegis.In("kind", gen.Choice(evKinds))}, l.subscribeAll),
		lexlegis.Action("retire", lexlegis.Inputs{lexlegis.In("n", gen.Choice([]int{0, 1, 2, 3, 4, 5, 6, 7}))}, l.retire).When(l.hasMembers),
		lexlegis.Action("advance", lexlegis.Inputs{lexlegis.In("secs", gen.Choice(evSecs))}, l.advance),
		lexlegis.Action("settle", lexlegis.Inputs{lexlegis.In("secs", gen.Choice(evSecsBig))}, l.advance),
		lexlegis.Action("destruct", lexlegis.Inputs{lexlegis.In("slot", gen.Choice(evSlots[:6]))}, l.destruct),
		lexlegis.Action("revive", lexlegis.Inputs{lexlegis.In("slot", gen.Choice(evSlots[:6]))}, l.revive),
		lexlegis.Action("toggle_events", lexlegis.Inputs{lexlegis.In("val", gen.Choice(evToggles))}, l.toggle),
		lexlegis.Action("reload", lexlegis.Inputs{}, l.reload),
		lexlegis.Action("pause_cycle", lexlegis.Inputs{lexlegis.In("clock", gen.Choice(evSubClocks))}, func(c string) {
			l.pauseCycle(c, func() { l.api("pause", "'"+c+"'", "") }, func() { l.api("resume", "'"+c+"'", "") })
		}),
		lexlegis.Action("events_cycle", lexlegis.Inputs{}, l.eventsCycle),
		lexlegis.Action("resub_cycle", lexlegis.Inputs{lexlegis.In("clock", gen.Choice(evSubClocks))}, l.resubCycle),
		lexlegis.Action("jump_cycle", lexlegis.Inputs{lexlegis.In("clock", gen.Choice(evSubClocks))}, func(c string) {
			l.jumpCycle(c, func() { l.api("set", "'"+c+"'", "4000000000") })
		}),
		lexlegis.Action("season_cycle", lexlegis.Inputs{lexlegis.In("clock", gen.Choice([]string{"main", "plain"}))}, func(c string) {
			l.subscribeAll(c, "season")
			l.api("set", "'"+c+"'", "1677628799") // the last second of February: spring begins with the next
			l.advance(2)
			l.hit("cycle/season")
		}),
		lexlegis.Action("set", lexlegis.Inputs{lexlegis.In("clock", clock), lexlegis.In("target", gen.Choice(evTargets))},
			func(c, t string) { l.api("set", c, t) }),
		lexlegis.Action("pause", lexlegis.Inputs{lexlegis.In("clock", clock)}, func(c string) { l.api("pause", c, "") }),
		lexlegis.Action("resume", lexlegis.Inputs{lexlegis.In("clock", clock)}, func(c string) { l.api("resume", c, "") }),
	}
}

func TestTimeEventLaw(t *testing.T) {
	st := &arStats{n: map[string]int{}}
	arNeed(t, st, "TimeEventLaw", func() {
		lexlegis.Run(t, func() *TimeEventLaw { return &TimeEventLaw{evBase{arBase: arBase{t: t, st: st}}} })
	}, "advance", "advance/tick", "live/checked", "on/ok", "on/kind", "on/clock", "on/object",
		"on/off", "off/true", "off/false", "destruct/rec", "destruct/throw", "destruct/mut", "destruct/again",
		"revive/new", "revive/alive", "toggle/true", "toggle/false", "reload", "set/ok", "set/refused", "set/noclock",
		"pause/ok", "pause/refused", "pause/noclock", "resume/ok", "resume/refused", "resume/noclock",
		"event/hour", "event/day", "event/season", "event/skipped", "event/many", "event/throw", "event/mut",
		"tick/prune", "tick/backward", "cycle/jump", "cycle/resub", "cycle/pause", "cycle/events", "cycle/season")
}

// ---- TimeEventClockLaw ----

type TimeEventClockLaw struct {
	evBase
	w *world
}

func (l *TimeEventClockLaw) Runs() int       { return 20 }
func (l *TimeEventClockLaw) MaxActions() int { return 32 }

func (l *TimeEventClockLaw) files() map[string]string {
	f := tsRoomFiles()
	f["game/config/clocks.lua"] = l.cfgText()
	f["game/config/calendar.lua"] = l.calText()
	f["game/config/accounts.lua"] = tsVariants["custom"].files["game/config/accounts.lua"]
	return f
}

func (l *TimeEventClockLaw) boot(h *timeHost) {
	l.h, l.w = h, h.world
	l.w.opts = map[string]string{}
}

func (l *TimeEventClockLaw) Given() error {
	l.bad, l.m = "", newEvModel()
	l.boot(arHost(l.t, l.st, l.files(), nil))
	l.w.register(1, "root", "root") // the first account is the boss: build and time.set
	l.w.take(1)
	l.w.register(2, "pat", "pat") // a player
	l.w.take(2)
	l.install()
	return nil
}

func (l *TimeEventClockLaw) AfterRun() error {
	if l.h != nil {
		_ = l.h.rt.Close()
		l.h = nil
	}
	return nil
}

// typed is what a connection is sent after it types a line.
func (l *TimeEventClockLaw) typed(conn int, line string) string {
	l.w.take(1)
	l.w.take(2)
	l.w.line(vm.ConnID(conn), line)
	out := l.w.take(vm.ConnID(conn))
	if o := l.w.take(vm.ConnID(3 - conn)); o != "" {
		l.failf("the other client was sent %q", o)
	}
	return out
}

func (l *TimeEventClockLaw) staff(kind, clock, date string) {
	line := "/time " + kind + " " + clock
	if kind == "set" {
		line += " " + date
	}
	out := l.typed(1, line)
	name := l.m.regOf("'" + clock + "'")
	var secs int64
	okd := true
	if kind == "set" && name != "" {
		secs, okd = evParse(l.m.reg[name].cal, date)
	}
	ok := name != "" && l.m.change(kind, name, secs, okd)
	l.apiTally(kind, ok, name)
	l.m.countChange(kind, ok)
	l.hit("staff/" + kind)
	if done := strings.HasPrefix(strings.TrimSpace(out), "Done: "+kind+" "+clock+"."); done != ok {
		l.failf("%q gave %q, model accepted %v", line, out, ok)
	}
}

// player: someone without build is refused and nothing changes.
func (l *TimeEventClockLaw) player(kind, clock string) {
	out := l.typed(2, "/time "+kind+" "+clock)
	if strings.TrimSpace(strings.TrimSuffix(strings.TrimSpace(out), ">")) != "You may not do that." { // the prompt may follow
		l.failf("a player typed /time %s %s and got %q", kind, clock, out)
	}
	l.hit("player/refused")
}

// overview: /time shows the events flag, the subscriber count, and each clock running or paused.
func (l *TimeEventClockLaw) overview() {
	out := l.typed(1, "/time")
	want := fmt.Sprintf("Events: %s, %d subscribers", map[bool]string{true: "off", false: "on"}[l.m.off], l.m.nsubs)
	if !strings.Contains(out, want) {
		l.failf("/time shows %q, want %q", out, want)
	}
	for n, e := range l.m.reg {
		state := "running"
		if l.m.recs[n].paused {
			state = "paused"
		}
		if !strings.Contains(out, fmt.Sprintf("  %s: calendar %s, rate ", n, e.cal)) || !strings.Contains(out, ", "+state+",") {
			l.failf("/time does not show %s as %s: %q", n, state, out)
		}
	}
	l.hit("overview")
}

var evRates = map[string][]float64{"standard": {1, 2, 3, 7, 0.5}, "simple": {10000, 3600, 0.25, 1, 24, 0.001}}

// editClock rewrites one clock's config: a rate (a bad one drops the clock from the registry), a
// removal, or a return of a removed clock. The main clock is never made bad: the daemon would
// invent one.
func (l *TimeEventClockLaw) editClock(name string, pick int) {
	c := l.m.cfg[name]
	l.rewrite(func() {
		switch {
		case pick < 0 && name != "main":
			c.present = false
			l.hit("edit/drop")
		case pick < 0 && name == "main":
			c.present = true
		case pick == 99 && name != "main":
			c.present, c.rate = true, 10001 // out of range: the clock is dropped, with a log line
			l.hit("edit/badrate")
		default:
			rates := evRates[c.cal]
			c.present, c.rate = true, rates[pick%len(rates)]
			l.hit("edit/rate")
		}
	})
}

// dropCycle subscribes to a clock, takes it out of the config, lets a tick find it gone, and brings
// it back: its subscribers must be dropped, and the clock must come back where its record puts it.
func (l *TimeEventClockLaw) dropCycle(name string, how int) {
	l.subscribe(name, "hour", 0)
	l.editClock(name, how)
	l.advance(61)
	l.editClock(name, 0)
	l.hit("cycle/drop")
}

// restart stops the server and boots it again on the same store; the subscribers are gone.
func (l *TimeEventClockLaw) restart(down int) {
	if down < 0 { // a restart costs a whole boot: most runs skip it
		return
	}
	l.advance(11) // the daemon saves ten seconds after a change
	old := l.h
	l.w.drop(1)
	l.w.drop(2)
	old.now = old.now.Add(time.Duration(down) * time.Second)
	l.m.t += int64(down)
	l.boot(newTimeLaw(l.t, nil, nil, old))
	_ = old.rt.Close()
	l.m.reset()
	l.w.enter(1, "root", "root")
	l.w.take(1)
	l.w.enter(2, "pat", "pat")
	l.w.take(2)
	l.install()
	l.hit("restart")
}

func (l *TimeEventClockLaw) Check(c *lexlegis.C) { l.verify(c) }

func (l *TimeEventClockLaw) Actions() []lexlegis.ActionDef {
	clock, kind, slot := gen.Choice(evClockLits), gen.Choice(evKindLits), gen.Choice(evSlots)
	names := gen.Choice(evStaffClocks)
	subs := gen.Choice([]string{"set", "pause", "resume", "pause", "resume"})
	return []lexlegis.ActionDef{
		lexlegis.Action("on", lexlegis.Inputs{lexlegis.In("clock", clock), lexlegis.In("kind", kind), lexlegis.In("obj", slot)}, l.on),
		lexlegis.Action("off", lexlegis.Inputs{lexlegis.In("clock", clock), lexlegis.In("kind", kind), lexlegis.In("obj", slot)}, l.offAction),
		lexlegis.Action("subscribe", lexlegis.Inputs{lexlegis.In("clock", gen.Choice(evSubClocks)), lexlegis.In("kind", gen.Choice(evKinds)),
			lexlegis.In("slot", gen.Choice(evSlots[:4]))}, l.subscribe),
		lexlegis.Action("unsubscribe", lexlegis.Inputs{lexlegis.In("clock", gen.Choice(evSubClocks)), lexlegis.In("kind", gen.Choice(evKinds)),
			lexlegis.In("slot", gen.Choice(evSlots[:4]))}, l.unsubscribe),
		lexlegis.Action("subscribe_all", lexlegis.Inputs{lexlegis.In("clock", gen.Choice(evSubClocks)), lexlegis.In("kind", gen.Choice(evKinds))}, l.subscribeAll),
		lexlegis.Action("retire", lexlegis.Inputs{lexlegis.In("n", gen.Choice([]int{0, 1, 2, 3, 4, 5, 6, 7}))}, l.retire).When(l.hasMembers),
		lexlegis.Action("advance", lexlegis.Inputs{lexlegis.In("secs", gen.Choice(evSecs))}, l.advance),
		lexlegis.Action("settle", lexlegis.Inputs{lexlegis.In("secs", gen.Choice(evSecsBig))}, l.advance),
		lexlegis.Action("destruct", lexlegis.Inputs{lexlegis.In("slot", gen.Choice(evSlots[:6]))}, l.destruct),
		lexlegis.Action("revive", lexlegis.Inputs{lexlegis.In("slot", gen.Choice(evSlots[:6]))}, l.revive),
		lexlegis.Action("toggle_events", lexlegis.Inputs{lexlegis.In("val", gen.Choice(evToggles))}, l.toggle),
		lexlegis.Action("staff", lexlegis.Inputs{lexlegis.In("sub", subs), lexlegis.In("clock", names),
			lexlegis.In("date", gen.Choice(evDates))}, l.staff),
		lexlegis.Action("player", lexlegis.Inputs{lexlegis.In("sub", subs), lexlegis.In("clock", names)}, l.player),
		lexlegis.Action("overview", lexlegis.Inputs{}, l.overview),
		lexlegis.Action("pause_cycle", lexlegis.Inputs{lexlegis.In("clock", gen.Choice(evSubClocks))}, func(c string) {
			l.pauseCycle(c, func() { l.staff("pause", c, "") }, func() { l.staff("resume", c, "") })
		}),
		lexlegis.Action("events_cycle", lexlegis.Inputs{}, l.eventsCycle),
		lexlegis.Action("resub_cycle", lexlegis.Inputs{lexlegis.In("clock", gen.Choice(evSubClocks))}, l.resubCycle),
		lexlegis.Action("jump_cycle", lexlegis.Inputs{lexlegis.In("clock", gen.Choice(evSubClocks))}, func(c string) {
			l.jumpCycle(c, func() { l.staff("set", c, "2500-1-1") })
		}),
		lexlegis.Action("drop_cycle", lexlegis.Inputs{lexlegis.In("clock", gen.Choice([]string{"fast", "plain", "slow"})),
			lexlegis.In("how", gen.Choice([]int{-1, 99}))}, l.dropCycle),
		lexlegis.Action("edit_clock", lexlegis.Inputs{lexlegis.In("clock", names), lexlegis.In("pick", gen.Choice([]int{-1, 0, 1, 2, 3, 4, 5, 99}))},
			func(n string, p int) {
				if n == "mars" {
					n = "slow"
				}
				l.editClock(n, p)
			}),
		lexlegis.Action("restart", lexlegis.Inputs{lexlegis.In("down", gen.Choice([]int{-1, -1, -1, -1, -1, -1, 0, 5, 3600, 86400 * 30}))}, l.restart),
	}
}

func TestTimeEventClockLaw(t *testing.T) {
	st := &arStats{n: map[string]int{}}
	arNeed(t, st, "TimeEventClockLaw", func() {
		lexlegis.Run(t, func() *TimeEventClockLaw {
			return &TimeEventClockLaw{evBase: evBase{arBase: arBase{t: t, st: st}}}
		})
	}, "advance", "advance/tick", "live/checked", "on/ok", "on/kind", "on/clock",
		"on/object", "on/off", "off/true", "off/false", "destruct/rec", "toggle/true", "toggle/false",
		"staff/set", "staff/pause", "staff/resume", "set/ok", "pause/ok",
		"resume/ok", "resume/refused", "player/refused", "overview", "edit/drop", "edit/rate",
		"edit/badrate", "restart", "event/hour", "event/day", "event/skipped", "event/many",
		"event/throw", "event/mut", "tick/prune", "tick/dropclock", "cycle/jump", "cycle/resub", "cycle/pause", "cycle/events", "cycle/drop")
}
