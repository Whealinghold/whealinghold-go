package luart

import (
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"math"
	"os"
	"reflect"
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

// Two laws for the Time daemon (lode/daemons/time.lua, doc/lib/calendar.md "The clock", "The saved
// document"), both against ONE model written here from the contract, not from the Lua:
//
//	ClockLaw        the arithmetic of the clocks and the staff changes: set, pause, resume, a config
//	                edit with update() and Time:reload(), wall clocks that stand still or step back,
//	                the calendar fields a clock gives. Nothing goes wrong in the store.
//	TimeServiceLaw  the same through the real master, plus what happens around the store: restarts
//	                across downtime, a saved document that is late, missing, damaged, newer or
//	                unreadable, a save that fails (at once or later) and is retried, a builder file
//	                that tries to reach the saved key.
//
// The model keeps the live document S, the clocks' records E (the same records when live, throwaways
// while loading or held) and what the store holds. After every action the law compares what a caller
// sees (T:now of every clock, T:status, the state, the saved document, the gauges and the counters).

const tMax = 1 << 52

var tNames = []string{"main", "fast", "slow", "neg"}

// A Lua value as written in a config file: number, string, nil or a table.
type tv struct {
	kind byte // 'n' 's' 'z' 't'
	n    float64
	s    string
}

func parseTv(src string) tv {
	switch {
	case src == "nil":
		return tv{kind: 'z'}
	case src == "{}":
		return tv{kind: 't'}
	case strings.HasPrefix(src, "'"):
		return tv{kind: 's', s: strings.Trim(src, "'")}
	}
	n, err := strconv.ParseFloat(src, 64)
	if err != nil {
		panic("bad literal " + src)
	}
	return tv{kind: 'n', n: n}
}

type tcfg struct {
	present, bogus bool
	f              map[string]tv
}

type teff struct {
	cal    string
	rate   float64
	origin int64
	offset int64
	ceil   string
}

// tLevelsShipped are the accuracy levels lode/defaults/calendar.lua ships; the law can swap them.
var tLevelsShipped = []string{"exact", "minute", "hour", "daypart", "season", "none"}

func (c *tcfg) eff(levels []string) (teff, bool) {
	if !c.present || c.bogus {
		return teff{}, false
	}
	get := func(k string, def tv) tv {
		if v, ok := c.f[k]; ok {
			return v
		}
		return def
	}
	isInt := func(v tv, lo, hi float64) bool {
		return v.kind == 'n' && v.n == math.Floor(v.n) && v.n >= lo && v.n <= hi
	}
	rate, origin, offset := get("rate", tv{kind: 'n', n: 1}), get("origin", tv{kind: 'n'}), get("offset", tv{kind: 'n'})
	cal := get("calendar", tv{kind: 's', s: "standard"})
	ceil := levels[0]
	if v, ok := c.f["accuracy_max"]; ok {
		if v.kind != 's' || !slices.Contains(levels, v.s) {
			return teff{}, false
		}
		ceil = v.s
	}
	if rate.kind != 'n' || !(rate.n >= 0.001 && rate.n <= 10000) || !isInt(origin, 0, tMax) ||
		!isInt(offset, -tMax, tMax) || cal.kind != 's' || (cal.s != "standard" && cal.s != "simple") {
		return teff{}, false
	}
	return teff{cal: cal.s, rate: rate.n, origin: int64(origin.n), offset: int64(offset.n), ceil: ceil}, true
}

func lit(v tv) string {
	switch v.kind {
	case 's':
		return "'" + v.s + "'"
	case 't':
		return "{}"
	case 'z':
		return "nil"
	}
	return strconv.FormatFloat(v.n, 'g', -1, 64)
}

// One saved record. bad is a record that fails the checks (a number for the calendar).
type trec struct {
	cal          string
	rate         float64
	aReal, aGame int64
	paused, bad  bool
}

func (r *trec) clone() *trec { c := *r; return &c }

func cloneRecs(in map[string]*trec) map[string]*trec {
	out := map[string]*trec{}
	for k, v := range in {
		out[k] = v.clone()
	}
	return out
}

// The game second at wall time t: the anchor, the seconds since at the rate (none if paused), the
// offset, held within 0 and 2^52. A wall clock behind the anchor adds nothing.
func gameAt(r *trec, e teff, t int64) int64 {
	g := r.aGame
	if !r.paused {
		g += int64(math.Floor(math.Max(0, float64(t-r.aReal)) * r.rate))
	}
	return min(tMax, max(0, g+e.offset))
}

func rebaseRec(r *trec, t int64) {
	if !r.paused {
		r.aGame = min(tMax, r.aGame+int64(math.Floor(math.Max(0, float64(t-r.aReal))*r.rate)))
	}
	r.aReal = t
}

func encodeRecs(recs map[string]*trec) string {
	out := map[string]any{}
	for k, r := range recs {
		if r.bad {
			out[k] = map[string]any{"calendar": 5}
			continue
		}
		out[k] = map[string]any{"calendar": r.cal, "rate": r.rate, "anchor_real": r.aReal,
			"anchor_game": r.aGame, "paused": r.paused}
	}
	b, _ := json.Marshal(map[string]any{"v": 1, "clocks": out})
	return string(b)
}

const (
	msgLoading = "The clocks are still loading."
	msgHold    = "The saved clock state is unavailable."
	msgNoClock = "There is no clock '"
	msgBadDate = "That date cannot be set on this clock."
	msgIsPause = "That clock is already paused."
	msgNotPaus = "That clock is not paused."
)

type tmodel struct {
	cfg                  map[string]*tcfg
	eff                  map[string]teff
	S, E, stored, good   map[string]*trec
	docKind, rawText     string // recs missing junk v2 noclocks toomany
	state                string // loading ready degraded
	hold, unsaved        bool
	pending              bool   // the read waits (a late document)
	fault                string // "" error raise: a read that fails until heal
	pumpOn, retryOn      bool
	retryDue, retryDelay int64
	pumpDue, t           int64
	saveErr              bool
	chg                  map[string]float64
	last                 map[string]int64
	cnt                  map[string]float64 // the lib's counters (reloads, rebases, saves, loads)
	def                  tv                 // default = ... in the clocks file (z: not written)
	worlds               map[string]tv
	worldsBad            bool // worlds = 5
	levels               []string
	levelsSrc            string
	dName                string
	wmap                 map[string]string
}

func newTModel() *tmodel {
	f := func(kv ...any) map[string]tv {
		out := map[string]tv{}
		for i := 0; i < len(kv); i += 2 {
			out[kv[i].(string)] = parseTv(kv[i+1].(string))
		}
		return out
	}
	return &tmodel{
		cfg: map[string]*tcfg{
			"main": {present: true, f: f()},
			"fast": {present: true, f: f("rate", "10000")},
			"slow": {present: true, f: f("rate", "0.001", "offset", "100")},
			"neg":  {present: true, f: f("rate", "2", "calendar", "'simple'", "offset", "-4000000000")},
		},
		def: tv{kind: 's', s: "main"}, worlds: map[string]tv{}, levels: tLevelsShipped, levelsSrc: "return {}",
		stored: map[string]*trec{}, good: map[string]*trec{}, docKind: "missing",
		t: fixedNow.Unix(), saveErr: false, last: map[string]int64{},
	}
}

// luaText is the clocks file for the model's config.
func (m *tmodel) luaText() string {
	var b strings.Builder
	b.WriteString("return { ")
	if m.def.kind != 'z' {
		b.WriteString("default = " + lit(m.def) + ", ")
	}
	if m.worldsBad {
		b.WriteString("worlds = 5, ")
	} else {
		b.WriteString("worlds = {")
		for _, w := range []string{"w1", "w2", "Bad"} {
			if v, ok := m.worlds[w]; ok {
				fmt.Fprintf(&b, " %s = %s,", w, lit(v))
			}
		}
		b.WriteString(" }, ")
	}
	b.WriteString("clocks = {\n")
	for _, n := range tNames {
		c := m.cfg[n]
		if !c.present {
			continue
		}
		fmt.Fprintf(&b, "  %s = {", n)
		keys := make([]string, 0, len(c.f))
		for k := range c.f {
			keys = append(keys, k)
		}
		sort.Strings(keys)
		for _, k := range keys {
			fmt.Fprintf(&b, " %s = %s,", k, lit(c.f[k]))
		}
		if c.bogus {
			b.WriteString(" bogus = 1,")
		}
		b.WriteString(" },\n")
	}
	b.WriteString("} }")
	return b.String()
}

// registry is the clocks the config gives, and sets the default clock and the world map. A default
// that is not a name, or a worlds that is not a table, makes the whole file unusable: the shipped
// clocks are used.
func (m *tmodel) registry() map[string]teff {
	shipped := teff{cal: "standard", rate: 1, ceil: m.levels[0]}
	r := map[string]teff{}
	m.dName, m.wmap = "main", map[string]string{}
	if (m.def.kind != 'z' && m.def.kind != 's') || m.worldsBad {
		r["main"] = shipped
		return r
	}
	for _, n := range tNames {
		if e, ok := m.cfg[n].eff(m.levels); ok {
			r[n] = e
		}
	}
	if _, ok := r["main"]; !ok {
		r["main"] = shipped
	}
	if _, ok := r[m.def.s]; m.def.kind == 's' && ok {
		m.dName = m.def.s
	}
	for w, v := range m.worlds {
		if _, ok := r[v.s]; ok && v.kind == 's' && w != "Bad" {
			m.wmap[w] = v.s
		}
	}
	return r
}

func (m *tmodel) count(k string) { m.cnt[k]++ }

func (m *tmodel) sortedEff() []string {
	var out []string
	for n := range m.eff {
		out = append(out, n)
	}
	sort.Strings(out)
	return out
}

// bind gives every clock its record. Not live: throwaways. Live: the rules of "Who owns what on
// restart". Returns true if the live document changed.
func (m *tmodel) bind(live bool) bool {
	changed := false
	m.E = map[string]*trec{}
	for n, e := range m.eff {
		fresh := func() *trec { return &trec{cal: e.cal, rate: e.rate, aGame: e.origin} }
		if !live {
			m.E[n] = fresh()
			continue
		}
		r := m.S[n]
		if r != nil && r.bad {
			delete(m.S, n)
			r = nil
		}
		if r == nil {
			r = fresh()
			m.S[n] = r
			changed = true
			m.count("time_rebases/new")
		} else {
			if r.rate != e.rate {
				rebaseRec(r, m.t)
				r.rate = e.rate
				changed = true
				m.count("time_rebases/rate")
			}
			if r.cal != e.cal {
				r.cal = e.cal
				changed = true
				m.count("time_rebases/calendar")
			}
		}
		m.E[n] = r
	}
	return changed
}

func (m *tmodel) boot() {
	m.eff = m.registry()
	m.S, m.E = map[string]*trec{}, nil
	m.state, m.hold, m.unsaved, m.pumpOn, m.pending = "loading", false, false, false, false
	m.retryOn, m.retryDelay = false, 30
	m.chg, m.last, m.cnt = map[string]float64{}, map[string]int64{}, map[string]float64{}
	m.bind(false)
}

// loadFailed: writes stop, the read is retried 30 s, 60 s ... 300 s later (one timer at a time).
func (m *tmodel) loadFailed(kind string) {
	m.count("time_state_loads/" + kind)
	m.hold, m.state = true, "degraded"
	if !m.retryOn {
		m.retryOn, m.retryDue = true, m.t+m.retryDelay
	}
	m.retryDelay = min(m.retryDelay*2, 300)
}

// gotClocks is the read arriving, whenever it does.
func (m *tmodel) gotClocks() {
	replaced := false
	S := map[string]*trec{}
	switch m.docKind {
	case "junk":
		replaced = true
	case "v2", "noclocks", "toomany":
		m.loadFailed("bad")
		return
	case "recs":
		if len(m.stored) > 64 {
			m.loadFailed("bad")
			return
		}
		S = cloneRecs(m.stored)
	}
	m.count("time_state_loads/" + map[string]string{"missing": "empty", "junk": "bad", "recs": "ok"}[m.docKind])
	m.S, m.hold, m.state, m.retryDelay = S, false, "ready", 30
	if replaced {
		m.state = "degraded"
	}
	if m.bind(true) || m.unsaved || replaced {
		m.save()
	}
}

func (m *tmodel) markUnsaved() {
	m.unsaved = true
	if !m.pumpOn {
		m.pumpOn, m.pumpDue = true, m.t+10
	}
}

func (m *tmodel) save() {
	if m.state == "loading" || m.hold {
		return
	}
	if m.saveErr {
		m.count("time_saves/refused")
		m.markUnsaved()
		return
	}
	m.count("time_saves/queued")
	m.stored, m.docKind, m.rawText = cloneRecs(m.S), "recs", ""
	m.unsaved = false
	if m.state == "degraded" {
		m.state = "ready"
	}
}

// fire runs the timers that are due, the earlier first: the pump and the retry of a read.
func (m *tmodel) fire() {
	for {
		pump, retry := m.pumpOn && m.pumpDue <= m.t, m.retryOn && m.retryDue <= m.t
		switch {
		case pump && (!retry || m.pumpDue <= m.retryDue):
			m.pumpOn = false
			if m.unsaved {
				m.save()
			}
		case retry:
			m.retryOn = false
			if m.hold {
				if m.fault != "" {
					m.loadFailed("error")
				} else {
					m.gotClocks()
				}
			}
		default:
			return
		}
	}
}

func (m *tmodel) now(n string) int64 {
	e, ok := m.eff[n]
	if !ok {
		return -1
	}
	return gameAt(m.E[n], e, m.t)
}

func (m *tmodel) reload() {
	m.count("time_reloads/")
	m.eff = m.registry()
	if m.state == "loading" || m.hold {
		m.bind(false)
	} else if m.bind(true) {
		m.save()
	}
}

// change is T:set, T:pause or T:resume: the answer a caller sees.
func (m *tmodel) change(kind, name string, apply func(r *trec, e teff) string) string {
	refuse := func(msg string) string { m.chg["refused"]++; return "nil|" + msg }
	switch {
	case m.state == "loading":
		return refuse(msgLoading)
	case m.hold:
		return refuse(msgHold)
	}
	e, ok := m.eff[name]
	if !ok {
		return refuse(msgNoClock)
	}
	if msg := apply(m.E[name], e); msg != "" {
		return refuse(msg)
	}
	m.chg[kind]++
	m.save()
	return "true|nil"
}

func (m *tmodel) set(name string, v tv) string {
	return m.change("set", name, func(r *trec, e teff) string {
		g := v.n - float64(e.offset)
		if v.kind != 'n' || v.n != math.Floor(v.n) || v.n < 0 || v.n > tMax || g < 0 || g > tMax {
			return msgBadDate
		}
		r.aReal, r.aGame = m.t, int64(g)
		return ""
	})
}

func (m *tmodel) pause(name string) string {
	return m.change("pause", name, func(r *trec, _ teff) string {
		if r.paused {
			return msgIsPause
		}
		rebaseRec(r, m.t)
		r.paused = true
		return ""
	})
}

func (m *tmodel) resume(name string) string {
	return m.change("resume", name, func(r *trec, _ teff) string {
		if !r.paused {
			return msgNotPaus
		}
		r.aReal, r.paused = m.t, false
		return ""
	})
}

// ---- the harness ----

type tStats struct {
	n   map[string]int
	dir string // the lib copy, made once and shared by the runs
}

func (s *tStats) hit(k string) { s.n[k]++ }

type tBase struct {
	t   *testing.T
	h   *timeHost
	m   *tmodel
	st  *tStats
	bad string
}

func (b *tBase) failf(format string, a ...any) {
	if b.bad == "" {
		b.bad = fmt.Sprintf(format, a...)
	}
}

func (b *tBase) boot() error {
	b.m, b.bad = newTModel(), ""
	b.m.boot()
	files := map[string]string{"game/config/clocks.lua": b.m.luaText(), "game/config/calendar.lua": b.m.levelsSrc}
	if b.st.dir == "" {
		first := newTimeLaw(b.t, files, nil, nil)
		b.st.dir = first.dir
		_ = first.rt.Close()
	}
	b.h = newTimeLaw(b.t, files, nil, &timeHost{world: &world{dir: b.st.dir, now: fixedNow, docs: map[string]string{}}})
	b.m.gotClocks()
	return nil
}

func (b *tBase) AfterRun() error {
	if b.h != nil {
		_ = b.h.rt.Close()
		b.h = nil
	}
	return nil
}

// newTimeLaw is newTime without the cleanup that closes the runtime: a law makes many hosts and
// closes each one itself, or the process runs out of heap.
func newTimeLaw(t *testing.T, files map[string]string, pre func(*timeHost), old *timeHost) *timeHost {
	t.Helper()
	w := &world{
		t: t, now: fixedNow, docs: map[string]string{}, sent: map[vm.ConnID]string{},
		secrets: map[vm.ConnID]*secretWait{}, prompts: map[vm.ConnID][]string{},
		kicked: map[vm.ConnID][]string{}, open: map[vm.ConnID]bool{},
	}
	if old != nil {
		w.dir, w.now = old.dir, old.now
		for k, v := range old.docs {
			w.docs[k] = v
		}
	} else {
		w.dir = t.TempDir()
		if err := os.CopyFS(w.dir, os.DirFS("../../../../lib")); err != nil {
			t.Fatal(err)
		}
		write(t, w.dir, "lode/defaults/accounts.lua", "return {}")
		write(t, w.dir, "game/config/prefs.lua", "return { prompt = false }") // the shipped default is a prompt line
		write(t, w.dir, "areas/t/probe.lua", timeProbe)
	}
	for n, src := range files {
		write(t, w.dir, n, src)
	}
	h := &timeHost{world: w, m: map[string]float64{}, sink: &logSink{}}
	if pre != nil {
		pre(h)
	}
	oldLog := slog.Default()
	slog.SetDefault(slog.New(h.sink))
	t.Cleanup(func() { slog.SetDefault(oldLog) })
	rt, err := New(Config{LibDir: w.dir, Master: "game/master", Argon2: cheap, Now: func() time.Time { return w.now }}, h)
	if err != nil {
		t.Fatal(err)
	}
	w.rt = rt
	w.pump()
	return h
}

func code(want string) string {
	switch {
	case want == "true|nil":
		return "ok"
	case strings.HasSuffix(want, msgLoading):
		return "loading"
	case strings.HasSuffix(want, msgHold):
		return "hold"
	case strings.HasSuffix(want, msgNoClock):
		return "noclock"
	case strings.HasSuffix(want, msgBadDate):
		return "baddate"
	case strings.HasSuffix(want, msgIsPause):
		return "already"
	}
	return "notpaused"
}

func (b *tBase) change(kind, call, want string) {
	got := b.h.ev("local ok, m = " + call + " return tostring(ok) .. '|' .. tostring(m)")
	if got != want && (want != "nil|"+msgNoClock || !strings.HasPrefix(got, want)) {
		b.failf("%s: got %q, want %q", call, got, want)
	}
	b.st.hit(kind + "/" + code(want))
	b.m.last = map[string]int64{}
}

func (b *tBase) advance(d int) {
	b.st.hit("advance")
	was := b.m.unsaved
	b.m.t += int64(d)
	b.h.advance(time.Duration(d) * time.Second)
	b.m.fire()
	if was && !b.m.unsaved {
		b.st.hit("pump/saved")
	}
}

func (b *tBase) wallBack(d int) {
	b.m.t -= int64(d)
	b.h.now = b.h.now.Add(-time.Duration(d) * time.Second)
	b.m.last = map[string]int64{}
	b.st.hit("wallback")
}

func (b *tBase) set(name, tgt string) {
	b.change("set", fmt.Sprintf("T:set(%q, %s, 'law', 'x')", name, tgt), b.m.set(name, parseTv(tgt)))
}

// setEdge sets a clock to the first and last game second it can hold, and one outside each, by
// way of its offset: the target is what the offset puts on that second.
func (b *tBase) setEdge(name, edge string) {
	var off int64
	if e, ok := b.m.eff[name]; ok {
		off = e.offset
	}
	g := map[string]int64{"lo-1": -1, "lo": 0, "lo+1": 1, "hi-1": tMax - 1, "hi": tMax, "hi+1": tMax + 1}[edge]
	tgt := strconv.FormatInt(g+off, 10)
	b.st.hit("set_edge/" + edge)
	b.change("set", fmt.Sprintf("T:set(%q, %s, 'law', 'x')", name, tgt), b.m.set(name, parseTv(tgt)))
}

func (b *tBase) pause(name string) {
	b.change("pause", fmt.Sprintf("T:pause(%q, 'law')", name), b.m.pause(name))
}

func (b *tBase) resume(name string) {
	b.change("resume", fmt.Sprintf("T:resume(%q, 'law')", name), b.m.resume(name))
}

// rewrite puts the model's config in the two files, tells the lib (update, T:reload) and the model.
// A new offset is a jump on purpose, so the "never goes back" check starts again for that clock.
func (b *tBase) rewrite(change func()) {
	m := b.m
	before := map[string]teff{}
	for n, e := range m.eff {
		before[n] = e
	}
	change()
	write(b.t, b.h.dir, "game/config/clocks.lua", m.luaText())
	write(b.t, b.h.dir, "game/config/calendar.lua", m.levelsSrc)
	b.h.ev("update('game/config/clocks') update('game/config/calendar') T:reload() return 1")
	m.reload()
	if m.state == "loading" || m.hold {
		m.last = map[string]int64{}
	}
	for n, e := range m.eff {
		if o, ok := before[n]; ok && o.offset != e.offset {
			delete(m.last, n)
		}
	}
}

// edit_top changes what is not a clock: the default clock and the world map.
func (b *tBase) editTop(what, val string) {
	v := parseTv(val)
	b.rewrite(func() {
		switch what {
		case "default":
			b.m.def = v
		case "worlds_bad":
			b.m.worldsBad = v.kind != 'z'
		default:
			if v.kind == 'z' {
				delete(b.m.worlds, what)
			} else {
				b.m.worlds[what] = v
			}
		}
	})
	b.st.hit("edit_top/" + what)
}

// edit_levels swaps the accuracy levels in the calendar config, which decide what accuracy_max may be.
func (b *tBase) editLevels(kind string) {
	b.rewrite(func() {
		lv := func(names ...string) string {
			var sb strings.Builder
			for _, n := range names {
				fmt.Fprintf(&sb, "{ name = '%s', time = '', date = '' }, ", n)
			}
			return "return { levels = { " + sb.String() + "} }"
		}
		b.m.levels, b.m.levelsSrc = tLevelsShipped, "return {}"
		switch kind {
		case "custom": // the model's levels are the names
			b.m.levels, b.m.levelsSrc = []string{"low", "high"}, lv("low", "high")
		case "empty": // not a usable list: the shipped levels are used
			b.m.levelsSrc = "return { levels = {} }"
		case "dup":
			b.m.levelsSrc = lv("low", "low")
		}
	})
	b.st.hit("levels/" + kind)
}

func (b *tBase) edit(name, field, val string) {
	m, v := b.m, parseTv(val)
	c := m.cfg[name]
	b.rewrite(func() { b.editCfg(c, field, v) })
	if _, ok := m.cfg[name].eff(m.levels); ok {
		b.st.hit("edit/valid")
	} else {
		b.st.hit("edit/invalid")
	}
	if field == "drop" {
		b.st.hit("edit/drop")
	}
}

// edit_edge writes a value on the edge of what a field accepts ("offset=-4503599627370496").
func (b *tBase) editEdge(name, pair string) {
	field, val, _ := strings.Cut(pair, "=")
	b.edit(name, field, val)
	b.st.hit("edit_edge")
}

func (b *tBase) editCfg(c *tcfg, field string, v tv) {
	switch field {
	case "drop":
		c.present = false
	case "add":
		c.present = true
	case "bogus":
		c.present, c.bogus = true, v.kind != 'z'
	default:
		c.present = true
		if v.kind == 'z' {
			delete(c.f, field)
		} else {
			c.f[field] = v
		}
	}
}

func (b *tBase) date(name string) {
	got := b.h.ev(fmt.Sprintf(`local f, m = T:fields(%q)
if not f then return 'ERR ' .. m end
return f.year .. '-' .. f.month .. '-' .. f.day .. ' ' .. f.hour .. ':' .. f.minute .. ':' .. f.second`, name))
	e, ok := b.m.eff[name]
	if !ok {
		if got != "ERR There is no such clock." {
			b.failf("fields of %q: %q", name, got)
		}
		b.st.hit("date/none")
		return
	}
	s := b.m.now(name)
	var want string
	switch {
	case e.cal == "simple":
		d := s / 86400
		r := s % 86400
		want = fmt.Sprintf("%d-%d-%d %d:%d:%d", d/360+1, d%360/30+1, d%30+1, r/3600, r%3600/60, r%60)
	case s < 1e11:
		u := time.Unix(s, 0).UTC()
		want = fmt.Sprintf("%d-%d-%d %d:%d:%d", u.Year(), int(u.Month()), u.Day(), u.Hour(), u.Minute(), u.Second())
	default:
		return
	}
	if got != want {
		b.failf("fields of %s at %d (%s): got %q, want %q", name, s, e.cal, got, want)
	}
	b.st.hit("date/" + e.cal)
}

// ---- service actions ----

var tDamage = []string{"none", "none", "full64", "missing", "missing", "junk", "junk", "v2", "v2", "noclocks", "toomany",
	"badrec_main", "badrec_fast", "badrec_slow", "badrec_neg"}

func (b *tBase) restart(down int, damage, fault string) {
	m, old := b.m, b.h
	m.t += int64(down)
	defer func() { _ = old.rt.Close() }()
	old.now = old.now.Add(time.Duration(down) * time.Second)
	if m.docKind == "recs" || m.docKind == "missing" {
		m.good = cloneRecs(m.stored)
	}
	if m.docKind == "recs" || m.docKind == "missing" {
		switch {
		case damage == "missing":
			m.docKind, m.rawText = "missing", ""
			delete(old.docs, clocksKey)
		case damage == "junk":
			m.docKind, m.rawText = "junk", `"junk"`
		case damage == "full64": // 64 records is the most a document may hold; with ours it grows past that
			m.stored = map[string]*trec{}
			for i := range 64 {
				m.stored[fmt.Sprintf("k%d", i)] = &trec{bad: true}
			}
			m.docKind, m.rawText = "recs", ""
			old.docs[clocksKey] = encodeRecs(m.stored)
		case damage == "v2":
			m.docKind, m.rawText = "v2", `{"v":2,"clocks":{}}`
		case damage == "noclocks":
			m.docKind, m.rawText = "noclocks", `{"v":1}`
		case damage == "toomany":
			var sb strings.Builder
			for i := range 65 {
				fmt.Fprintf(&sb, `"k%d":{},`, i)
			}
			m.docKind, m.rawText = "toomany", `{"v":1,"clocks":{`+strings.TrimSuffix(sb.String(), ",")+`}}`
		case strings.HasPrefix(damage, "badrec_"):
			if m.docKind == "recs" {
				n := strings.TrimPrefix(damage, "badrec_")
				m.stored[n] = &trec{bad: true}
				old.docs[clocksKey] = encodeRecs(m.stored)
			}
		}
		if m.rawText != "" {
			old.docs[clocksKey] = m.rawText
		}
	}
	b.st.hit("restart/" + damage)
	m.fault = ""
	if fault == "error" || fault == "raise" {
		m.fault = fault
	}
	b.h = newTimeLaw(b.t, nil, func(h *timeHost) {
		if m.saveErr {
			h.saveErr = errors.New("busy")
		}
		h.mute, h.loadErr, h.raise = fault == "late", nil, fault == "raise"
		if fault == "error" {
			h.loadErr = errors.New("database error")
		}
	}, old)
	m.boot()
	switch {
	case fault == "late":
		m.pending = true
		b.st.hit("restart/late")
	case m.fault != "":
		m.loadFailed("error")
		b.st.hit("restart/" + fault)
	default:
		m.gotClocks()
	}
	if m.hold {
		b.st.hit("restart/hold")
	}
}

func (b *tBase) release() {
	b.h.release()
	b.m.pending = false
	b.m.gotClocks()
	b.m.last = map[string]int64{}
	b.st.hit("release")
}

func (b *tBase) heal() {
	m := b.m
	b.h.loadErr, b.h.raise = nil, false
	m.fault = ""
	if m.docKind == "v2" || m.docKind == "noclocks" || m.docKind == "toomany" {
		m.stored, m.docKind, m.rawText = cloneRecs(m.good), "recs", ""
		b.h.docs[clocksKey] = encodeRecs(m.stored)
	}
	b.advance(int(max(0, m.retryDue-m.t))) // until the retry is due
	m.last = map[string]int64{}
	b.st.hit("heal")
}

func (b *tBase) store(fail bool) {
	b.m.saveErr = fail
	b.h.saveErr = nil
	if fail {
		b.h.saveErr = errors.New("busy")
	}
	b.st.hit(fmt.Sprintf("store/%v", fail))
}

func (b *tBase) saveFailed() {
	if err := b.h.rt.SaveFailed(clocksKey, "boom"); err != nil {
		b.failf("SaveFailed: %v", err)
	}
	b.m.count("time_saves/failed")
	b.m.markUnsaved()
	b.st.hit("savefailed")
}

func (b *tBase) poke(fn string) {
	n := b.h.saveCall
	if _, err := b.h.probe(fn); err == nil || !strings.Contains(err.Error(), "denied") {
		b.failf("a builder file was allowed to %s the clocks: %v", fn, err)
	}
	if b.h.saveCall != n {
		b.failf("a builder file wrote the clocks")
	}
	b.st.hit("poke/" + fn)
}

// ---- the check ----

func (b *tBase) verify(c *lexlegis.C) {
	c.Verify(b.bad == "", "%s", b.bad)
	if b.bad != "" {
		return
	}
	m, h := b.m, b.h
	var want strings.Builder
	want.WriteString(m.state + " " + strconv.FormatBool(m.unsaved) + " " + strconv.FormatBool(m.hold))
	for _, n := range append(append([]string{}, tNames...), "ghost") {
		fmt.Fprintf(&want, " %s=%d", n, m.now(n))
	}
	for _, n := range m.sortedEff() {
		e := m.eff[n]
		fmt.Fprintf(&want, " %s:%s:%v:%s:%s", n, e.cal, m.E[n].paused, strconv.FormatFloat(e.rate, 'g', 6, 64), e.ceil)
	}
	fmt.Fprintf(&want, " def=%s now=%d", m.dName, m.now(m.dName))
	for _, w := range []string{"w1", "w2", "Bad", "ghost"} {
		v, ok := m.wmap[w]
		if !ok {
			v = "nil"
		}
		fmt.Fprintf(&want, " %s>%s", w, v)
	}
	got := h.ev(`local o = { T.state, tostring(T.unsaved), tostring(T.hold ~= nil) }
for _, n in ipairs { 'main', 'fast', 'slow', 'neg', 'ghost' } do o[#o + 1] = n .. '=' .. string.format('%.0f', T:now(n) or -1) end
for _, k in ipairs(T:status().clocks) do o[#o + 1] = k.name .. ':' .. k.calendar .. ':' .. tostring(k.paused) .. ':' .. string.format('%.6g', k.rate) .. ':' .. k.accuracy_max end
o[#o + 1] = 'def=' .. T:default_name() .. ' now=' .. string.format('%.0f', T:now() or -1)
for _, w in ipairs { 'w1', 'w2', 'Bad', 'ghost' } do o[#o + 1] = w .. '>' .. tostring(T:world_clock(w)) end
return table.concat(o, ' ')`)
	c.Verify(got == want.String(), "caller sees %q, model %q", got, want.String())
	if got != want.String() {
		return
	}
	// A running clock never goes back unless something moved it on purpose (a set, a wall clock that
	// stepped back, a new offset, a read that arrived). Readings above 2^51 are left out: at that
	// ceiling a re-base clamps the anchor before the offset is added, so a clock with a negative
	// offset can drop by the offset (years of 140 million; see the report on this law).
	for _, n := range tNames {
		v := m.now(n)
		if v < 0 {
			delete(m.last, n)
			continue
		}
		if p, ok := m.last[n]; ok && v < p && p < tMax/2 {
			c.Verify(false, "clock %s went back from %d to %d", n, p, v)
		}
		m.last[n] = v
	}
	b.st.hit("state/" + m.state)
	if m.unsaved {
		b.st.hit("unsaved")
	}
	if m.now("fast") == tMax {
		b.st.hit("clamp/max")
	}
	if m.now("neg") == 0 && m.eff["neg"].offset < 0 {
		b.st.hit("clamp/zero")
	}
	gauge := map[string]float64{"loading": 0, "ready": 1, "degraded": 2}[m.state]
	c.Verify(h.m["time_state/"] == gauge, "time_state gauge %v, state %s", h.m["time_state/"], m.state)
	c.Verify(h.m["time_unsaved/"] == map[bool]float64{true: 1}[m.unsaved], "time_unsaved gauge %v, unsaved %v", h.m["time_unsaved/"], m.unsaved)
	c.Verify(h.m["time_clocks/"] == float64(len(m.eff)), "time_clocks gauge %v, %d clocks", h.m["time_clocks/"], len(m.eff))
	for _, k := range []string{"set", "pause", "resume", "refused"} {
		c.Verify(h.m["time_changes/"+k] == m.chg[k], "time_changes/%s = %v, model %v", k, h.m["time_changes/"+k], m.chg[k])
	}
	for _, k := range []string{"time_reloads/", "time_rebases/new", "time_rebases/rate", "time_rebases/calendar",
		"time_saves/queued", "time_saves/refused", "time_saves/failed", "time_state_loads/empty",
		"time_state_loads/ok", "time_state_loads/bad", "time_state_loads/error"} {
		c.Verify(h.m[k] == m.cnt[k], "counter %s = %v, model %v", k, h.m[k], m.cnt[k])
		if m.cnt[k] > 0 {
			b.st.hit("cnt/" + k)
		}
	}
	if m.dName != "main" {
		b.st.hit("config/default_other")
	}
	if len(m.wmap) > 0 {
		b.st.hit("config/world_mapped")
	}
	if len(m.levels) == 2 && m.eff["main"].ceil == "high" {
		b.st.hit("config/ceiling_custom")
	}
	if e := m.eff["fast"]; e.ceil != m.levels[0] {
		b.st.hit("config/ceiling_set")
	}
	if (m.def.kind != 'z' && m.def.kind != 's') || m.worldsBad {
		b.st.hit("config/shipped_fallback")
	}
	// The saved document is exactly what the model says, and a document that could not be read is
	// never overwritten.
	txt, present := h.docs[clocksKey]
	switch m.docKind {
	case "missing":
		c.Verify(!present, "a document appeared: %q", txt)
	case "recs":
		var a, e any
		err1, err2 := json.Unmarshal([]byte(txt), &a), json.Unmarshal([]byte(encodeRecs(m.stored)), &e)
		c.Verify(err1 == nil && err2 == nil && reflect.DeepEqual(a, e), "saved document %q, model %q", txt, encodeRecs(m.stored))
	default:
		c.Verify(txt == m.rawText, "a damaged document was overwritten: %q (was %q)", txt, m.rawText)
	}
	c.Verify(h.unix() == m.t, "wall clock %d, model %d", h.unix(), m.t)
}

// ---- generators ----

var (
	tSecs  = []int{0, 1, 2, 5, 9, 10, 11, 29, 30, 31, 60, 301, 3600, 86400, 400 * 86400, 400_000_000}
	tPicks = []string{"main", "fast", "slow", "neg", "main", "fast", "slow", "neg", "mian", "", "{red}", "ghost"}
	tDates = []string{"0", "1", "99", "100", "500", "3600", "1700000000", "1e12", "4000000000", "4000000100",
		"4503599627370496", "4503599627370497", "4503595627370496", "-1", "1.5", "'x'", "nil"}
	tFields = []string{"rate", "rate", "rate", "offset", "origin", "calendar", "calendar", "calendar", "accuracy_max", "accuracy_max", "bogus", "drop", "add"}
	tVals   = []string{"1", "2", "0.5", "3", "10000", "0.001", "2.5", "0", "-1", "20000", "100", "3600",
		"-4000000000", "0.5", "5000", "4503599627370000", "4503599627370497", "'standard'", "'simple'", "'nope'",
		"4503599627370496", "-4503599627370496", "nil", "'x'", "{}", "'simple'", "'standard'", "'simple'", "'hour'", "'season'", "'low'", "'high'"}
	tTops   = []string{"default", "default", "w1", "w2", "Bad", "worlds_bad"}
	tTopVal = []string{"'main'", "'fast'", "'slow'", "'neg'", "'mian'", "'main'", "nil", "5", "{}"}
	tEdges  = []string{"origin=0", "origin=4503599627370496", "origin=4503599627370497", "offset=4503599627370496",
		"offset=-4503599627370496", "offset=4503599627370497", "offset=-4503599627370497", "rate=0.001",
		"rate=10000", "rate=0.0009", "rate=10001", "calendar='simple'", "calendar='standard'", "calendar='simple'", "calendar='standard'"}
	// set_edge: the target that gives game second 0 or 2^52 on the clock, and one either side
	tSetEdges = []string{"lo-1", "lo", "lo+1", "hi-1", "hi", "hi+1"}
	tLevels   = []string{"shipped", "custom", "custom", "empty", "dup"}
	tFaults   = []string{"none", "late", "late", "error", "raise"}
	tPokes    = []string{"restore", "save", "list", "clone"}
)

func tName() gen.Generator { return gen.Choice(tPicks) }

func tCommon(b *tBase) []lexlegis.ActionDef {
	return []lexlegis.ActionDef{
		lexlegis.Action("advance", lexlegis.Inputs{lexlegis.In("secs", gen.Choice(tSecs))}, b.advance),
		lexlegis.Action("wall_back", lexlegis.Inputs{lexlegis.In("secs", gen.Choice(tSecs))}, b.wallBack),
		lexlegis.Action("set", lexlegis.Inputs{lexlegis.In("clock", tName()), lexlegis.In("target", gen.Choice(tDates))}, b.set),
		lexlegis.Action("set_edge", lexlegis.Inputs{lexlegis.In("clock", tName()), lexlegis.In("edge", gen.Choice(tSetEdges))}, b.setEdge),
		lexlegis.Action("pause", lexlegis.Inputs{lexlegis.In("clock", tName())}, b.pause),
		lexlegis.Action("resume", lexlegis.Inputs{lexlegis.In("clock", tName())}, b.resume),
		lexlegis.Action("edit_config", lexlegis.Inputs{lexlegis.In("clock", gen.Choice(tNames)),
			lexlegis.In("field", gen.Choice(tFields)), lexlegis.In("value", gen.Choice(tVals))}, b.edit),
		lexlegis.Action("edit_top", lexlegis.Inputs{lexlegis.In("what", gen.Choice(tTops)),
			lexlegis.In("value", gen.Choice(tTopVal))}, b.editTop),
		lexlegis.Action("edit_edge", lexlegis.Inputs{lexlegis.In("clock", gen.Choice(tNames)),
			lexlegis.In("pair", gen.Choice(tEdges))}, b.editEdge),
		lexlegis.Action("edit_levels", lexlegis.Inputs{lexlegis.In("kind", gen.Choice(tLevels))}, b.editLevels),
		lexlegis.Action("date", lexlegis.Inputs{lexlegis.In("clock", tName())}, b.date),
	}
}

func tStart(b *tBase, t *testing.T, st *tStats) { b.t, b.st = t, st }

// ---- ClockLaw ----

type ClockLaw struct{ tBase }

func (l *ClockLaw) Runs() int                     { return 45 }
func (l *ClockLaw) MaxActions() int               { return 30 }
func (l *ClockLaw) Given() error                  { return l.boot() }
func (l *ClockLaw) Actions() []lexlegis.ActionDef { return tCommon(&l.tBase) }
func (l *ClockLaw) Check(c *lexlegis.C)           { l.verify(c) }

func TestClockLaw(t *testing.T) {
	st := &tStats{n: map[string]int{}}
	tNeed(t, st, "ClockLaw", func() { lexlegis.Run(t, func() *ClockLaw { l := &ClockLaw{}; tStart(&l.tBase, t, st); return l }) }, "advance", "wallback", "set_edge/lo-1", "set_edge/lo", "set_edge/hi-1", "set_edge/hi", "set_edge/hi+1", "set/ok", "set/baddate", "set/noclock", "pause/ok", "pause/already",
		"resume/ok", "resume/notpaused", "resume/noclock", "pause/noclock", "edit/valid", "edit/invalid", "edit/drop",
		"date/standard", "date/simple", "date/none", "clamp/zero", "state/ready",
		"edit_top/default", "edit_top/w1", "edit_top/Bad", "edit_top/worlds_bad", "levels/custom", "levels/empty",
		"levels/dup", "config/default_other", "config/world_mapped", "config/ceiling_set", "config/shipped_fallback",
		"cnt/time_reloads/", "cnt/time_rebases/new", "cnt/time_rebases/rate", "cnt/time_rebases/calendar",
		"cnt/time_saves/queued", "cnt/time_state_loads/empty")
}

// ---- TimeServiceLaw ----

type TimeServiceLaw struct{ tBase }

func (l *TimeServiceLaw) Runs() int           { return 40 }
func (l *TimeServiceLaw) MaxActions() int     { return 28 }
func (l *TimeServiceLaw) Given() error        { return l.boot() }
func (l *TimeServiceLaw) Check(c *lexlegis.C) { l.verify(c) }
func (l *TimeServiceLaw) Actions() []lexlegis.ActionDef {
	return append(tCommon(&l.tBase),
		lexlegis.Action("restart", lexlegis.Inputs{lexlegis.In("downtime", gen.Choice(tSecs)),
			lexlegis.In("damage", gen.Choice(tDamage)), lexlegis.In("fault", gen.Choice(tFaults))}, l.restart),
		lexlegis.Action("release_read", lexlegis.Inputs{}, l.release).When(func() bool { return l.m.pending }),
		lexlegis.Action("heal", lexlegis.Inputs{}, l.heal).When(func() bool { return l.m.hold }),
		lexlegis.Action("store_fails", lexlegis.Inputs{lexlegis.In("fail", gen.Bool())}, l.store),
		lexlegis.Action("save_failed", lexlegis.Inputs{}, l.saveFailed),
		lexlegis.Action("builder_pokes", lexlegis.Inputs{lexlegis.In("call", gen.Choice(tPokes))}, l.poke),
	)
}

func TestTimeServiceLaw(t *testing.T) {
	st := &tStats{n: map[string]int{}}
	tNeed(t, st, "TimeServiceLaw", func() {
		lexlegis.Run(t, func() *TimeServiceLaw { l := &TimeServiceLaw{}; tStart(&l.tBase, t, st); return l })
	}, "advance", "set/ok", "set/loading", "set/hold", "pause/ok", "pause/loading",
		"resume/hold", "edit/valid", "edit/invalid", "restart/none", "restart/missing", "restart/junk",
		"restart/v2", "restart/full64", "edit_edge", "restart/badrec_main", "restart/late", "restart/error",
		"restart/raise", "restart/hold", "release", "heal", "store/true", "store/false", "savefailed",
		"poke/restore", "poke/save", "poke/list", "poke/clone", "date/standard", "pump/saved", "unsaved",
		"state/loading", "state/degraded", "state/ready",
		"edit_top/default", "edit_top/w1", "levels/custom", "config/world_mapped",
		"cnt/time_reloads/", "cnt/time_rebases/new", "cnt/time_rebases/rate", "cnt/time_saves/queued",
		"cnt/time_saves/refused", "cnt/time_saves/failed", "cnt/time_state_loads/empty", "cnt/time_state_loads/ok",
		"cnt/time_state_loads/bad", "cnt/time_state_loads/error")
}

// tNeed runs the law (until it has reached every key, at most reachTries times: see reach) and
// fails if a key is still unreached.
func tNeed(t *testing.T, st *tStats, law string, run func(), keys ...string) {
	t.Helper()
	miss := func() []string {
		var m []string
		for _, k := range keys {
			if st.n[k] == 0 {
				m = append(m, k)
			}
		}
		return m
	}
	reach(t, run, func() bool { return len(miss()) == 0 })
	missing := miss()
	t.Logf("%s reached: %v", law, st.n)
	if len(missing) > 0 && !t.Failed() {
		t.Errorf("%s never reached: %v", law, missing)
	}
}
