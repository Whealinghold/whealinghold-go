package luart

import (
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"math"
	"os"
	"strconv"
	"strings"
	"testing"
	"time"

	lua "github.com/yuin/gopher-lua"

	"github.com/Whealinghold/whealinghold-go/driver/internal/vm"
)

// These tests run the real Time daemon (lode/daemons/time.lua, doc/lib/calendar.md "The clock",
// "The saved document") in the world of accounts_lib_test.go. The fake clock is world.now: the
// efun time() reads it, advance() moves it and fires call_outs. timeHost adds what the plain
// world cannot do: a store that fails or answers late, and the lib's metrics and log lines.

const clocksKey = "time/clocks"

type timeHost struct {
	*world
	m        map[string]float64
	sink     *logSink
	saveErr  error // Save of time/clocks fails with this (the efun raises)
	loadErr  error // the read of time/clocks answers with this error
	raise    bool  // restore_object itself raises (the store is not up)
	mute     bool  // reads of time/clocks wait in held until release()
	held     []func() error
	saveCall int // Save calls for time/clocks
	loadCall int
}

func (h *timeHost) Metric(kind, name, label string, v float64) error {
	if kind == "gauge" {
		h.m[name+"/"+label] = v
	} else {
		h.m[name+"/"+label] += v
	}
	return nil
}

func (h *timeHost) Save(key string, data []byte) error {
	if key == clocksKey {
		h.saveCall++
		if h.saveErr != nil {
			return h.saveErr
		}
	}
	return h.world.Save(key, data)
}

func (h *timeHost) Load(key string, fn func([]byte, bool, error) error) error {
	if key != clocksKey {
		return h.world.Load(key, fn)
	}
	h.loadCall++
	if h.raise {
		return errors.New("store: not ready")
	}
	job := func() error {
		if h.loadErr != nil {
			return fn(nil, false, h.loadErr)
		}
		d, ok := h.docs[key]
		return fn([]byte(d), ok, nil)
	}
	if h.mute {
		h.held = append(h.held, job)
	} else {
		h.jobs = append(h.jobs, job)
	}
	return nil
}

func (h *timeHost) release() {
	h.t.Helper()
	h.mute = false
	h.jobs = append(h.jobs, h.held...)
	h.held = nil
	h.pump()
}

// newTime boots the lib with extra files (name -> source). pre sets the host's faults before the
// first read. old, if set, is the database, the lib directory and the clock to restart on.
func newTime(t *testing.T, files map[string]string, pre func(*timeHost), old *timeHost) *timeHost {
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
		if arMutate != nil { // a mutation proof breaks this copy of lib/ (encounter_mutants_test.go)
			arMutate(w.dir)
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
	t.Cleanup(func() { rt.Close() })
	w.rt = rt
	w.pump()
	return h
}

// A builder file: it must not reach the clocks' saved state or their service.
const timeProbe = `local P = {}
function P:restore() return restore_object("time/clocks", self, "nope") end
function P:save() return save_object("time/clocks", {v = 1, clocks = {}}) end
function P:list() return list_objects("time/", self, "nope") end
function P:clone() return clone_object("lode/daemons/time") end
function P:nope() end
return P`

// ev runs a Lua chunk (it must return a value) with T the Time daemon, and gives tostring of it.
func (h *timeHost) ev(src string) string {
	h.t.Helper()
	var out string
	err := h.rt.guard(func() error {
		L := h.rt.L
		L.SetGlobal("T", L.GetField(h.rt.master, "time"))
		if err := L.DoString(src); err != nil {
			return err
		}
		out = lua.LVAsString(L.Get(-1))
		L.Pop(1)
		return nil
	})
	if err != nil {
		h.t.Fatalf("%s: %v", src, err)
	}
	return out
}

func (h *timeHost) at(clock string) int64 {
	h.t.Helper()
	arg := fmt.Sprintf("%q", clock)
	if clock == "" {
		arg = "nil"
	}
	s := h.ev("return string.format('%.0f', T:now(" + arg + ") or -1)")
	n, err := strconv.ParseInt(s, 10, 64)
	if err != nil {
		h.t.Fatal(err)
	}
	return n
}

func (h *timeHost) date(clock string) string {
	h.t.Helper()
	return h.ev(fmt.Sprintf(`local f = T:fields(%q)
return f.year .. '-' .. f.month .. '-' .. f.day .. ' ' .. f.hour .. ':' .. f.minute .. ':' .. f.second`, clock))
}

func (h *timeHost) state() string { return h.ev("return T.state") }

func (h *timeHost) unix() int64 { return h.now.Unix() }

func (h *timeHost) names() string { return h.ev("return table.concat(T:names(), ',')") }

func (h *timeHost) record(name string) map[string]any {
	h.t.Helper()
	var doc struct {
		V      int                       `json:"v"`
		Clocks map[string]map[string]any `json:"clocks"`
	}
	if err := json.Unmarshal([]byte(h.docs[clocksKey]), &doc); err != nil || doc.V != 1 {
		h.t.Fatalf("saved document: %v %q", err, h.docs[clocksKey])
	}
	return doc.Clocks[name]
}

func (h *timeHost) logged(sub string) int {
	n := 0
	for _, l := range h.sink.lines {
		if strings.Contains(l, sub) {
			n++
		}
	}
	return n
}

func (h *timeHost) metric(k string) float64 { return h.m[k] }

func (h *timeHost) wantMetric(k string, want float64) {
	h.t.Helper()
	if got := h.m[k]; got != want {
		h.t.Errorf("metric %s = %v, want %v", k, got, want)
	}
}

func clocksFile(body string) map[string]string {
	return map[string]string{"game/config/clocks.lua": "return {" + body + "}"}
}

func TestTimeDefaultClock(t *testing.T) {
	h := newTime(t, nil, nil, nil)
	if h.state() != "ready" || h.names() != "main" {
		t.Fatalf("state %s names %s", h.state(), h.names())
	}
	if got := h.at("main"); got != h.unix() {
		t.Errorf("now %d, want the wall clock %d", got, h.unix())
	}
	if got, want := h.date("main"), "2023-11-14 22:13:20"; got != want {
		t.Errorf("date %q, want %q", got, want)
	}
	h.advance(10 * time.Second)
	if got := h.at("main"); got != h.unix() {
		t.Errorf("after 10 s: %d, want %d", got, h.unix())
	}
	r := h.record("main")
	want := map[string]any{"calendar": "standard", "rate": 1.0, "anchor_real": 0.0, "anchor_game": 0.0, "paused": false}
	for k, v := range want {
		if r[k] != v {
			t.Errorf("record %s = %v, want %v", k, r[k], v)
		}
	}
	for k, v := range map[string]float64{
		"time_rebases/new": 1, "time_saves/queued": 1, "time_state_loads/empty": 1,
		"time_state/": 1, "time_clocks/": 1, "time_unsaved/": 0,
	} {
		h.wantMetric(k, v)
	}
	// No clocks.lua: the default is main, and nothing in the log.
	if h.ev("return T:default_name()") != "main" || len(h.sink.lines) != 0 {
		t.Errorf("default %s, log %q", h.ev("return T:default_name()"), h.sink.lines)
	}
	// Nothing is written per tick.
	n := h.saveCall
	h.advance(time.Hour)
	if h.saveCall != n {
		t.Error("the daemon wrote without a change")
	}
}

func TestTimeRates(t *testing.T) {
	for _, tc := range []struct {
		rate string
		mult float64
	}{{"1", 1}, {"2", 2}, {"0.5", 0.5}, {"10000", 10000}, {"0.001", 0.001}} {
		t.Run(tc.rate, func(t *testing.T) {
			h := newTime(t, clocksFile("clocks = { main = { rate = "+tc.rate+" } }"), nil, nil)
			base := h.at("main")
			if want := int64(math.Floor(float64(h.unix()) * tc.mult)); base != want {
				t.Fatalf("now %d, want %d", base, want)
			}
			h.advance(1000 * time.Second)
			if want := int64(math.Floor(float64(h.unix()) * tc.mult)); h.at("main") != want {
				t.Errorf("after 1000 s: %d, want %d", h.at("main"), want)
			}
		})
	}
}

func TestTimeOriginOffsetAndClamps(t *testing.T) {
	for name, tc := range map[string]struct {
		body string
		want func(unix int64) int64
	}{
		"origin":                          {"origin = 5000", func(u int64) int64 { return 5000 + u }},
		"offset":                          {"offset = 3600", func(u int64) int64 { return u + 3600 }},
		"offset below zero holds at zero": {"offset = -4000000000", func(int64) int64 { return 0 }},
		"above 2^52 holds at 2^52":        {"origin = 4503599627370000, rate = 10000", func(int64) int64 { return 1 << 52 }},
	} {
		t.Run(name, func(t *testing.T) {
			h := newTime(t, clocksFile("clocks = { main = { "+tc.body+" } }"), nil, nil)
			if got, want := h.at("main"), tc.want(h.unix()); got != want {
				t.Errorf("now %d, want %d", got, want)
			}
		})
	}
}

func TestTimeLoadingAnswersFromConfigAndRefusesChanges(t *testing.T) {
	h := newTime(t, nil, func(h *timeHost) { h.mute = true }, nil)
	if h.state() != "loading" {
		t.Fatalf("state %s", h.state())
	}
	h.wantMetric("time_state/", 0)
	if got := h.at("main"); got != h.unix() { // the new-clock rule: origin 0, rate 1
		t.Errorf("loading now %d", got)
	}
	for _, call := range []string{"T:set('main', 100, 'carol')", "T:pause('main', 'carol')", "T:resume('main', 'carol')"} {
		if got := h.ev("local ok, m = " + call + " return tostring(ok) .. '|' .. tostring(m)"); got != "nil|The clocks are still loading." {
			t.Errorf("%s: %q", call, got)
		}
	}
	h.wantMetric("time_changes/refused", 3)
	if h.saveCall != 0 {
		t.Error("wrote while loading")
	}
	// The saved document arrives late: the anchor in it wins from then on.
	h.docs[clocksKey] = fmt.Sprintf(`{"v":1,"clocks":{"main":{"calendar":"standard","rate":1,"anchor_real":%d,"anchor_game":777,"paused":false}}}`, h.unix())
	h.release()
	if h.state() != "ready" || h.at("main") != 777 {
		t.Errorf("after the load: %s %d", h.state(), h.at("main"))
	}
	h.wantMetric("time_state_loads/ok", 1)
	if h.saveCall != 0 {
		t.Error("an unchanged document was written back")
	}
}

func TestTimeRestartKeepsAnchorAndRunsThroughDowntime(t *testing.T) {
	h := newTime(t, nil, nil, nil)
	if got := h.ev("return tostring(T:set('main', 1000, 'carol', '0-1-1'))"); got != "true" {
		t.Fatal(got)
	}
	h.advance(50 * time.Second)
	if h.at("main") != 1050 {
		t.Fatalf("now %d", h.at("main"))
	}
	h.now = h.now.Add(2 * time.Hour) // the server is down
	h2 := newTime(t, nil, nil, h)
	if got := h2.at("main"); got != 1050+7200 {
		t.Errorf("after the downtime: %d, want %d", got, 1050+7200)
	}
	if h2.saveCall != 0 {
		t.Error("an unchanged document was written on restart")
	}
	// Pause survives a restart, and the downtime does not count.
	h2.ev("return tostring(T:pause('main', 'carol'))")
	frozen := h2.at("main")
	h2.now = h2.now.Add(time.Hour)
	h3 := newTime(t, nil, nil, h2)
	if h3.at("main") != frozen || h3.ev("return tostring(T:status().clocks[1].paused)") != "true" {
		t.Errorf("paused clock: %d, want %d", h3.at("main"), frozen)
	}
}

func TestTimeConfigChangeRebasesInsteadOfRewritingThePast(t *testing.T) {
	h := newTime(t, clocksFile("clocks = { main = { rate = 1 } }"), nil, nil)
	h.advance(100 * time.Second)
	before := h.at("main")
	h2 := newTime(t, clocksFile("clocks = { main = { rate = 2 } }"), nil, h)
	if got := h2.at("main"); got != before {
		t.Errorf("a rate change moved the clock: %d, want %d", got, before)
	}
	h2.advance(10 * time.Second)
	if got := h2.at("main"); got != before+20 {
		t.Errorf("new rate: %d, want %d", got, before+20)
	}
	h2.wantMetric("time_rebases/rate", 1)
	if r := h2.record("main"); r["rate"] != 2.0 || r["anchor_real"] != float64(h.unix()) {
		t.Errorf("record not re-based: %v", r)
	}
	// A changed calendar keeps the anchor and updates the record.
	h3 := newTime(t, clocksFile("clocks = { main = { rate = 2, calendar = 'simple' } }"), nil, h2)
	if h3.at("main") != h2.at("main") {
		t.Error("a calendar change moved the clock")
	}
	h3.wantMetric("time_rebases/calendar", 1)
	if h3.record("main")["calendar"] != "simple" {
		t.Errorf("record: %v", h3.record("main"))
	}
	// An unchanged config writes nothing.
	h4 := newTime(t, nil, nil, h3)
	if h4.saveCall != 0 {
		t.Error("an unchanged config wrote")
	}
}

func TestTimeReloadAtRuntime(t *testing.T) {
	h := newTime(t, clocksFile("clocks = { main = { rate = 1 }, b = {} }"), nil, nil)
	h.advance(100 * time.Second)
	before := h.at("main")
	write(t, h.dir, "game/config/clocks.lua", "return { clocks = { main = { rate = 4 } } }")
	h.ev("update('game/config/clocks') T:reload() return 1")
	if h.at("main") != before || h.names() != "main" {
		t.Errorf("after reload: %d (want %d) %s", h.at("main"), before, h.names())
	}
	h.advance(10 * time.Second)
	if h.at("main") != before+40 {
		t.Errorf("rate 4 after the reload: %d, want %d", h.at("main"), before+40)
	}
	if r := h.record("main"); r["rate"] != 4.0 {
		t.Errorf("record: %v", r)
	}
	if h.record("b") == nil {
		t.Error("the record of a clock removed from config was thrown away")
	}
	// A reload while the store is down does not write.
	h.saveErr = errors.New("busy")
	write(t, h.dir, "game/config/clocks.lua", "return { clocks = { main = { rate = 5 } } }")
	h.ev("update('game/config/clocks') T:reload() return 1")
	if h.ev("return tostring(T.unsaved)") != "true" {
		t.Error("a failed save after a reload was not kept to retry")
	}
}

func TestTimePauseResume(t *testing.T) {
	h := newTime(t, clocksFile("clocks = { main = { rate = 2 } }"), nil, nil)
	start := h.at("main")
	h.advance(10 * time.Second)
	if got := h.ev("return tostring(T:pause('main', 'carol'))"); got != "true" {
		t.Fatal(got)
	}
	frozen := h.at("main")
	if frozen != start+20 {
		t.Errorf("paused at %d, want %d", frozen, start+20)
	}
	h.advance(time.Hour)
	if h.at("main") != frozen {
		t.Error("a paused clock moved")
	}
	if got := h.ev("local ok, m = T:pause('main', 'carol') return tostring(ok) .. '|' .. m"); got != "nil|That clock is already paused." {
		t.Errorf("double pause: %q", got)
	}
	if got := h.ev("return tostring(T:resume('main', 'carol'))"); got != "true" {
		t.Fatal(got)
	}
	h.advance(5 * time.Second)
	if h.at("main") != frozen+10 {
		t.Errorf("resumed: %d, want %d", h.at("main"), frozen+10)
	}
	if got := h.ev("local ok, m = T:resume('main', 'carol') return tostring(ok) .. '|' .. m"); got != "nil|That clock is not paused." {
		t.Errorf("resume of a running clock: %q", got)
	}
	for k, v := range map[string]float64{"time_changes/pause": 1, "time_changes/resume": 1, "time_changes/refused": 2} {
		h.wantMetric(k, v)
	}
	if h.logged("time: carol pause main") != 1 || h.logged("time: carol resume main") != 1 {
		t.Errorf("log: %q", h.sink.lines)
	}
	if h.record("main")["paused"] != false {
		t.Errorf("record: %v", h.record("main"))
	}
}

func TestTimeSet(t *testing.T) {
	h := newTime(t, clocksFile("clocks = { main = { offset = 100, rate = 3 } }"), nil, nil)
	for _, tc := range []struct{ call, want string }{
		{"T:set('main', 500, 'carol', '2000-01-01')", "true"},
		{"T:set('main', 50, 'carol')", "nil|That date cannot be set on this clock."},           // 50 - offset < 0
		{"T:set('main', 2 ^ 52 + 200, 'carol')", "nil|That date cannot be set on this clock."}, // above 2^52
		{"T:set('main', 1.5, 'carol')", "nil|That date cannot be set on this clock."},
		{"T:set('main', 'x', 'carol')", "nil|That date cannot be set on this clock."},
		{"T:set('mian', 500, 'carol')", "nil|There is no clock 'mian'. (did you mean 'main'?)"},
		{"T:set('{red}', 500, 'carol')", ""}, // checked below: escaped
	} {
		got := h.ev("local ok, m = " + tc.call + " return tostring(ok) .. '|' .. tostring(m)")
		if tc.want == "" {
			if got != "nil|There is no clock '{{red}'." {
				t.Errorf("%s: %q", tc.call, got)
			}
			continue
		}
		if got != tc.want && (tc.want != "true" || got != "true|nil") {
			t.Errorf("%s: %q, want %q", tc.call, got, tc.want)
		}
	}
	if h.at("main") != 500 {
		t.Errorf("now %d, want 500", h.at("main"))
	}
	h.advance(10 * time.Second)
	if h.at("main") != 530 {
		t.Errorf("rate 3: %d, want 530", h.at("main"))
	}
	if r := h.record("main"); r["anchor_game"] != 400.0 || r["anchor_real"] != float64(h.unix()-10) {
		t.Errorf("record %v (anchor_game is target minus offset)", r)
	}
	if h.logged("time: carol set main 2000-01-01") != 1 {
		t.Errorf("log: %q", h.sink.lines)
	}
	h.wantMetric("time_changes/set", 1)
	h.wantMetric("time_changes/refused", 6)
	// Setting a paused clock keeps it paused at the new time.
	h.ev("return tostring(T:pause('main', 'carol'))")
	h.ev("return tostring(T:set('main', 900, 'carol'))")
	h.advance(time.Hour)
	if h.at("main") != 900 {
		t.Errorf("set while paused: %d", h.at("main"))
	}
}

func TestTimeBackwardsWallClockHoldsTheClock(t *testing.T) {
	h := newTime(t, nil, func(h *timeHost) {
		h.docs[clocksKey] = fmt.Sprintf(`{"v":1,"clocks":{"main":{"calendar":"standard","rate":1,"anchor_real":%d,"anchor_game":4242,"paused":false}}}`, fixedNow.Unix()+5000)
	}, nil)
	if h.at("main") != 4242 {
		t.Errorf("now %d: a wall clock behind the anchor must not move the clock back", h.at("main"))
	}
}

func TestTimeTwoClocksDifferentCalendarsAndRates(t *testing.T) {
	files := clocksFile(`clocks = { earth = { calendar = "standard" }, far = { calendar = "simple", rate = 2 } },
  default = "earth", worlds = { outer = "far" }`)
	h := newTime(t, files, nil, nil)
	if h.ev("return T:default_name()") != "earth" || h.ev("return tostring(T:world_clock('outer'))") != "far" ||
		h.ev("return tostring(T:world_clock('nope'))") != "nil" || h.names() != "earth,far,main" {
		t.Fatalf("registry: %s", h.names())
	}
	// Independent arithmetic: 30-day months, 12 to a year, year 1 at second 0.
	check := func(h *timeHost) {
		t.Helper()
		g := 2 * h.unix()
		days := g / 86400
		want := fmt.Sprintf("%d-%d-%d %d:%d:%d", 1+days/360, 1+days%360/30, 1+days%30, g%86400/3600, g%3600/60, g%60)
		if got := h.date("far"); got != want {
			t.Errorf("far: %q, want %q", got, want)
		}
		u := time.Unix(h.unix(), 0).UTC()
		if got, want := h.date("earth"), fmt.Sprintf("%d-%d-%d %d:%d:%d", u.Year(), u.Month(), u.Day(), u.Hour(), u.Minute(), u.Second()); got != want {
			t.Errorf("earth: %q, want %q", got, want)
		}
	}
	check(h)
	h.advance(37 * time.Hour)
	check(h)
	h2 := newTime(t, files, nil, h)
	check(h2)
	if h2.saveCall != 0 {
		t.Error("restart wrote")
	}
	if got := h2.ev("local f, m = T:fields('none') return tostring(f) .. '|' .. m"); got != "nil|There is no such clock." {
		t.Errorf("unknown clock: %q", got)
	}
	if h2.ev("return tostring(T:now('none'))") != "nil" {
		t.Error("now of an unknown clock")
	}
}

func TestTimeAccuracyCeilingNamesComeFromTheLevels(t *testing.T) {
	// A game with its own levels: its names are the ones a ceiling may use.
	files := clocksFile("clocks = { main = { accuracy_max = 'vague' } }")
	files["game/config/calendar.lua"] = `return { levels = { { name = "precise" }, { name = "vague" }, { name = "none" } } }`
	h := newTime(t, files, nil, nil)
	if got := h.ev("return T:status().clocks[1].accuracy_max"); got != "vague" {
		t.Errorf("ceiling %q", got)
	}
	// The default ceiling is the first level of the list.
	files["game/config/clocks.lua"] = "return {}"
	h = newTime(t, files, nil, nil)
	if got := h.ev("return T:status().clocks[1].accuracy_max"); got != "precise" {
		t.Errorf("default ceiling %q", got)
	}
	// 'exact' is not a level of this game.
	files["game/config/clocks.lua"] = "return { clocks = { main = { accuracy_max = 'exact' } } }"
	h = newTime(t, files, nil, nil)
	if h.logged("accuracy_max 'exact' is not an accuracy level") != 1 || h.ev("return T:status().clocks[1].accuracy_max") != "precise" {
		t.Errorf("log: %q", h.sink.lines)
	}
	// Bad levels: reported, and the shipped list is used.
	for name, body := range map[string]string{
		"not a list":  `levels = 5`,
		"empty":       `levels = {}`,
		"bad name":    `levels = { { name = "Exact" } }`,
		"repeat":      `levels = { { name = "a" }, { name = "a" } }`,
		"not a table": `levels = { "a" }`,
		"too many":    `levels = { {name="a"},{name="b"},{name="c"},{name="d"},{name="e"},{name="f"},{name="g"},{name="h"},{name="i"},{name="j"},{name="k"},{name="l"},{name="m"},{name="n"},{name="o"},{name="p"},{name="q"} }`,
	} {
		h := newTime(t, map[string]string{"game/config/calendar.lua": "return { " + body + " }", "game/config/clocks.lua": "return { clocks = { main = { accuracy_max = 'minute' } } }"}, nil, nil)
		if h.metric("time_config_errors/levels") != 1 || h.logged("using the shipped levels") != 1 ||
			h.ev("return T:status().clocks[1].accuracy_max") != "minute" {
			t.Errorf("%s: log %q", name, h.sink.lines)
		}
	}
	// A calendar config that raises counts as bad levels too.
	h = newTime(t, map[string]string{"game/config/calendar.lua": "return {"}, nil, nil)
	if h.metric("time_config_errors/levels") != 1 || h.logged("calendar config not loaded") != 1 {
		t.Errorf("log: %q", h.sink.lines)
	}
}

func TestTimeConfigErrorsFallBackAndLogOnce(t *testing.T) {
	long := make([]string, 0, 40)
	for i := range 40 {
		long = append(long, fmt.Sprintf("c%02d = {}", i))
	}
	for name, tc := range map[string]struct {
		body, names, log string
		metric           string
	}{
		"syntax error":        {"clocks = {", "main", "clocks config not loaded", "time_config_errors/clocks"},
		"clocks not a table":  {"clocks = 5", "main", "clocks: expected a table", "time_config_errors/clocks"},
		"worlds not a table":  {"worlds = 5", "main", "worlds: expected a table", "time_config_errors/clocks"},
		"default not a name":  {"default = 5", "main", "default: expected a clock name", "time_config_errors/clocks"},
		"rate too small":      {"clocks = { main = { rate = 0 }, a = {} }", "a,main", "clock 'main': rate must be", "time_config_errors/clocks"},
		"rate too big":        {"clocks = { a = { rate = 10001 } }", "main", "clock 'a': rate must be", "time_config_errors/clocks"},
		"rate not a number":   {"clocks = { a = { rate = 'x' } }", "main", "rate must be", "time_config_errors/clocks"},
		"rate NaN":            {"clocks = { a = { rate = 0 / 0 } }", "main", "rate must be", "time_config_errors/clocks"},
		"origin fraction":     {"clocks = { a = { origin = 1.5 } }", "main", "origin must be", "time_config_errors/clocks"},
		"origin negative":     {"clocks = { a = { origin = -1 } }", "main", "origin must be", "time_config_errors/clocks"},
		"offset too big":      {"clocks = { a = { offset = 2 ^ 53 } }", "main", "offset must be", "time_config_errors/clocks"},
		"unknown field":       {"clocks = { a = { ratee = 2 } }", "main", "unknown field 'ratee' (did you mean 'rate'?)", "time_config_errors/clocks"},
		"unknown calendar":    {"clocks = { a = { calendar = 'nope' } }", "main", "calendar 'nope' is not available", "time_config_errors/calendar"},
		"calendar not a name": {"clocks = { a = { calendar = 5 } }", "main", "calendar must be a name", "time_config_errors/clocks"},
		"bad ceiling":         {"clocks = { a = { accuracy_max = 'fuzzy' } }", "main", "accuracy_max 'fuzzy' is not an accuracy level", "time_config_errors/clocks"},
		"ceiling not string":  {"clocks = { a = { accuracy_max = 5 } }", "main", "is not an accuracy level", "time_config_errors/clocks"},
		"entry not a table":   {"clocks = { a = 5 }", "main", "expected a table, got number", "time_config_errors/clocks"},
		"bad name":            {"clocks = { Bad = {} }", "main", "the name must be lower case", "time_config_errors/clocks"},
		"name not a string":   {"clocks = { [1] = {} }", "main", "a clock name must be a string", "time_config_errors/clocks"},
		"too many clocks":     {"clocks = { " + strings.Join(long, ", ") + " }", "", "more than 32 clocks", "time_config_errors/clocks"},
		"default is missing":  {"default = 'zz'", "main", "default: 'zz' is not a clock; using 'main'", "time_config_errors/clocks"},
		"world to no clock":   {"worlds = { w = 'zz' }", "main", "worlds: 'w' does not name a world and a clock", "time_config_errors/clocks"},
		"bad world name":      {"worlds = { ['W W'] = 'main' }", "main", "does not name a world and a clock", "time_config_errors/clocks"},
	} {
		t.Run(name, func(t *testing.T) {
			h := newTime(t, clocksFile(tc.body), nil, nil)
			if h.state() != "ready" || h.ev("return tostring(T:clock('main') ~= nil)") != "true" {
				t.Fatalf("the clock did not start: %s", h.state())
			}
			if tc.names != "" && h.names() != tc.names {
				t.Errorf("names %q, want %q", h.names(), tc.names)
			}
			if tc.names == "" {
				if n := len(strings.Split(h.names(), ",")); n != 32 {
					t.Errorf("%d clocks, want 32 (31 and main)", n)
				}
			}
			if h.logged(tc.log) < 1 || h.metric(tc.metric) < 1 {
				t.Errorf("log %q metric %v", h.sink.lines, h.m)
			}
			if got := h.ev("return T:status().last_error"); !strings.Contains(got, tc.log[:min(len(tc.log), 20)]) && tc.metric != "time_config_errors/calendar" {
				t.Errorf("last_error %q", got)
			}
			// The same problem again is counted but not logged twice.
			lines, count := len(h.sink.lines), h.metric(tc.metric)
			h.ev("T:reload() return 1")
			if len(h.sink.lines) != lines || h.metric(tc.metric) <= count {
				t.Errorf("reload: %d lines (was %d), metric %v (was %v)", len(h.sink.lines), lines, h.metric(tc.metric), count)
			}
		})
	}
}

func TestTimeGameMainReplacesTheShippedOne(t *testing.T) {
	h := newTime(t, clocksFile("default = 'far', clocks = { main = { calendar = 'simple' }, far = { rate = 2 } }"), nil, nil)
	if h.ev("return T:clock('main').calendar") != "simple" || h.ev("return T:default_name()") != "far" || len(h.sink.lines) != 0 {
		t.Errorf("main %s default %s log %q", h.ev("return T:clock('main').calendar"), h.ev("return T:default_name()"), h.sink.lines)
	}
	if h.at("") != h.at("far") { // the default clock answers for no name
		t.Errorf("default now %d", h.at(""))
	}
}

func TestTimeBadCalendarFileIsLoggedOnceAndTheClockDropped(t *testing.T) {
	files := clocksFile("clocks = { far = { calendar = 'broken' } }")
	files["game/calendars/broken.lua"] = `return { mnths = {} }`
	h := newTime(t, files, nil, nil)
	if h.names() != "main" || h.logged("calendar 'broken' not loaded") != 1 || h.metric("time_config_errors/calendar") != 1 {
		t.Errorf("names %s log %q", h.names(), h.sink.lines)
	}
	if !strings.Contains(h.ev("return T:status().last_error"), "mnths") {
		t.Errorf("last_error %q", h.ev("return T:status().last_error"))
	}
}

func TestTimeFailedSaveIsKeptAndRetried(t *testing.T) {
	h := newTime(t, nil, nil, nil)
	h.saveErr = errors.New("store: queue full, try again later")
	before := h.saveCall
	if got := h.ev("return tostring(T:set('main', 5000, 'carol'))"); got != "true" {
		t.Fatalf("a failed save lost the change: %s", got)
	}
	if h.at("main") != 5000 || h.ev("return tostring(T:status().unsaved)") != "true" {
		t.Errorf("now %d", h.at("main"))
	}
	h.wantMetric("time_unsaved/", 1)
	h.wantMetric("time_saves/refused", 1)
	h.advance(10 * time.Second) // the pump retries, and fails again
	h.advance(10 * time.Second)
	if h.saveCall != before+3 || h.metric("time_saves/refused") != 3 {
		t.Errorf("tries %d, refused %v", h.saveCall-before, h.metric("time_saves/refused"))
	}
	h.saveErr = nil
	h.advance(10 * time.Second)
	if h.ev("return tostring(T.unsaved)") != "false" || h.record("main")["anchor_game"] == 0.0 {
		t.Errorf("not saved: %v", h.record("main"))
	}
	h.wantMetric("time_unsaved/", 0)
	if r := h.record("main"); r["anchor_game"] != 5000.0 {
		t.Errorf("record %v", r)
	}
	n := h.saveCall
	h.advance(time.Minute)
	if h.saveCall != n {
		t.Error("the pump kept writing after a save was accepted")
	}
}

func TestTimeSaveFailedFromTheDriver(t *testing.T) {
	h := newTime(t, nil, nil, nil)
	if err := h.rt.SaveFailed("player/ann", "database error"); err != nil || h.ev("return tostring(T.unsaved)") != "false" {
		t.Fatalf("another key: %v", err)
	}
	h.ev("return tostring(T:set('main', 777, 'carol'))")
	if err := h.rt.SaveFailed(clocksKey, "database error"); err != nil {
		t.Fatal(err)
	}
	if h.ev("return tostring(T.unsaved)") != "true" || h.metric("time_saves/failed") != 1 || h.logged("time: save failed for time/clocks") != 1 {
		t.Errorf("unsaved %s log %q", h.ev("return tostring(T.unsaved)"), h.sink.lines)
	}
	n := h.saveCall
	h.advance(10 * time.Second)
	if h.saveCall != n+1 || h.ev("return tostring(T.unsaved)") != "false" {
		t.Errorf("not retried: %d tries", h.saveCall-n)
	}
	if h.record("main")["anchor_game"] != 777.0 {
		t.Errorf("record %v", h.record("main"))
	}
}

func TestTimeUnreadableStateIsRetriedAndNeverOverwritten(t *testing.T) {
	good := fmt.Sprintf(`{"v":1,"clocks":{"main":{"calendar":"standard","rate":1,"anchor_real":%d,"anchor_game":900,"paused":false}}}`, fixedNow.Unix())
	for name, tc := range map[string]struct {
		pre   func(*timeHost)
		heal  func(*timeHost)
		kind  string
		count float64
	}{
		"read answers an error": {func(h *timeHost) { h.loadErr = errors.New("database error") }, func(h *timeHost) { h.loadErr = nil }, "error", 1},
		"restore_object raises": {func(h *timeHost) { h.raise = true }, func(h *timeHost) { h.raise = false }, "error", 1},
		"newer version":         {func(h *timeHost) { h.docs[clocksKey] = `{"v":2,"clocks":{}}` }, func(h *timeHost) { h.docs[clocksKey] = good }, "bad", 1},
		"no clock list":         {func(h *timeHost) { h.docs[clocksKey] = `{"v":1}` }, func(h *timeHost) { h.docs[clocksKey] = good }, "bad", 1},
		"clocks not a table":    {func(h *timeHost) { h.docs[clocksKey] = `{"v":1,"clocks":5}` }, func(h *timeHost) { h.docs[clocksKey] = good }, "bad", 1},
		"too many records": {func(h *timeHost) {
			var b strings.Builder
			for i := range 65 {
				fmt.Fprintf(&b, `"k%d":{},`, i)
			}
			h.docs[clocksKey] = `{"v":1,"clocks":{` + strings.TrimSuffix(b.String(), ",") + `}}`
		}, func(h *timeHost) { h.docs[clocksKey] = good }, "bad", 1},
	} {
		t.Run(name, func(t *testing.T) {
			h := newTime(t, nil, func(h *timeHost) {
				h.docs[clocksKey] = good
				tc.pre(h)
			}, nil)
			orig := h.docs[clocksKey]
			if h.state() != "degraded" || h.ev("return tostring(T.hold ~= nil)") != "true" {
				t.Fatalf("state %s", h.state())
			}
			h.wantMetric("time_state/", 2)
			h.wantMetric("time_state_loads/"+tc.kind, 1)
			if got := h.at("main"); got != h.unix() { // answers from config alone
				t.Errorf("degraded now %d", got)
			}
			for _, call := range []string{"T:set('main', 1, 'c')", "T:pause('main', 'c')", "T:resume('main', 'c')"} {
				if got := h.ev("local ok, m = " + call + " return tostring(ok) .. '|' .. tostring(m)"); got != "nil|The saved clock state is unavailable." {
					t.Errorf("%s: %q", call, got)
				}
			}
			// Retries after 30 s, 60 s, 120 s, 240 s, then every 300 s (the reads fail again).
			loads := h.loadCall
			for i, gap := range []int{30, 60, 120, 240, 300, 300} {
				h.advance(time.Duration(gap-1) * time.Second)
				if h.loadCall != loads {
					t.Fatalf("retry %d came early", i)
				}
				h.advance(time.Second)
				loads++
				if h.loadCall != loads {
					t.Fatalf("retry %d: %d reads, want %d", i, h.loadCall, loads)
				}
			}
			if h.saveCall != 0 || h.docs[clocksKey] != orig {
				t.Errorf("a document that could not be read was written: %d saves", h.saveCall)
			}
			if h.logged("the saved clock") > 7 || h.logged("cannot be read yet")+h.logged("could not be read")+h.logged("version")+h.logged("no clock list")+h.logged("records") < 1 {
				t.Errorf("log: %q", h.sink.lines)
			}
			tc.heal(h)
			h.advance(300 * time.Second)
			if h.state() != "ready" || h.ev("return tostring(T.hold)") != "nil" {
				t.Fatalf("after the store came back: %s", h.state())
			}
			if got := h.at("main"); got != 900+h.unix()-fixedNow.Unix() {
				t.Errorf("the saved anchor was not used: %d", got)
			}
			h.wantMetric("time_state/", 1)
			if n := h.logged("writes resume"); n != 1 {
				t.Errorf("recovery is logged once, got %d: %q", n, h.sink.lines)
			}
			if got := h.ev("return tostring(T:pause('main', 'c'))"); got != "true" {
				t.Errorf("changes stay refused: %s", got)
			}
			// The next read will not retry again.
			loads = h.loadCall
			h.advance(time.Hour)
			if h.loadCall != loads {
				t.Error("kept retrying after success")
			}
		})
	}
}

func TestTimeDocumentThatIsNotATableIsReplaced(t *testing.T) {
	h := newTime(t, nil, func(h *timeHost) { h.docs[clocksKey] = `"junk"` }, nil)
	if h.state() != "ready" {
		t.Fatalf("state %s", h.state())
	}
	h.wantMetric("time_state_loads/bad", 1)
	if h.logged("not a table") != 1 || h.record("main") == nil || h.saveCall != 1 {
		t.Errorf("log %q saves %d", h.sink.lines, h.saveCall)
	}
	if h.at("main") != h.unix() {
		t.Error("now")
	}
	if got := h.ev("return tostring(T:pause('main', 'c'))"); got != "true" {
		t.Errorf("staff changes: %s", got)
	}
}

func TestTimeBadAndUnknownRecords(t *testing.T) {
	doc := fmt.Sprintf(`{"v":1,"clocks":{
	  "main":{"calendar":"standard","rate":0,"anchor_real":1,"anchor_game":2,"paused":false},
	  "b":{"calendar":"standard","rate":1,"anchor_real":%d,"anchor_game":60,"paused":true},
	  "gone":{"calendar":"standard","rate":3,"anchor_real":5,"anchor_game":6,"paused":false},
	  "junk":5}}`, fixedNow.Unix())
	h := newTime(t, clocksFile("clocks = { b = {} }"), func(h *timeHost) { h.docs[clocksKey] = doc }, nil)
	if h.state() != "ready" {
		t.Fatalf("state %s", h.state())
	}
	if h.logged("saved record of clock 'main' is bad") != 1 || h.metric("time_config_errors/state") != 1 {
		t.Errorf("log %q", h.sink.lines)
	}
	if h.at("main") != h.unix() { // started as a new clock
		t.Errorf("main now %d", h.at("main"))
	}
	if h.at("b") != 60 { // a good record next to a bad one is used (and it is paused)
		t.Errorf("b now %d", h.at("b"))
	}
	h.wantMetric("time_rebases/new", 1)
	// The write replaced the bad record and kept the one of a clock that is not in config.
	if r := h.record("main"); r["rate"] != 1.0 || r["anchor_game"] != 0.0 {
		t.Errorf("main %v", r)
	}
	if g := h.record("gone"); g == nil || g["rate"] != 3.0 {
		t.Errorf("a record of a clock not in config was not kept: %v", g)
	}
	if h.record("junk") != nil {
		t.Error("a record that is not a table was kept")
	}
	// A clock added to config later takes up the kept record.
	write(t, h.dir, "game/config/clocks.lua", "return { clocks = { b = {}, gone = { rate = 3 } } }")
	h.ev("update('game/config/clocks') T:reload() return 1")
	if h.at("gone") != 6+(h.unix()-5)*3 {
		t.Errorf("gone now %d", h.at("gone"))
	}
}

func TestTimeKeptRecordThatIsInvalidIsReportedWhenItsClockAppears(t *testing.T) {
	doc := `{"v":1,"clocks":{"late":{"rate":"fast"}}}`
	h := newTime(t, nil, func(h *timeHost) { h.docs[clocksKey] = doc }, nil)
	if h.names() != "main" {
		t.Fatal(h.names())
	}
	write(t, h.dir, "game/config/clocks.lua", "return { clocks = { late = {} } }")
	h.ev("update('game/config/clocks') T:reload() return 1")
	if h.logged("saved record of clock 'late' is bad") != 1 || h.at("late") != h.unix() {
		t.Errorf("log %q now %d", h.sink.lines, h.at("late"))
	}
}

func TestTimeStatus(t *testing.T) {
	h := newTime(t, clocksFile("clocks = { a = { calendar = 'simple', rate = 2 } }"), nil, nil)
	h.ev("return tostring(T:pause('a', 'c'))")
	got := h.ev(`local s = T:status()
local out = { s.state, tostring(s.unsaved), tostring(s.hold), tostring(#s.clocks) }
for _, c in ipairs(s.clocks) do out[#out + 1] = c.name .. ':' .. c.calendar .. ':' .. c.rate .. ':' .. tostring(c.paused) .. ':' .. c.accuracy_max end
return table.concat(out, ' ')`)
	if want := "ready false nil 2 a:simple:2:true:exact main:standard:1:false:exact"; got != want {
		t.Errorf("status %q, want %q", got, want)
	}
}

func TestTimeBuilderCannotTouchTheClocksOrTheDaemon(t *testing.T) {
	h := newTime(t, nil, nil, nil)
	for _, fn := range []string{"restore", "save", "list", "clone"} {
		if _, err := h.probe(fn); err == nil || !strings.Contains(err.Error(), "denied") {
			t.Errorf("%s was allowed: %v", fn, err)
		}
	}
	if h.saveCall != 1 { // only the daemon's own first write
		t.Errorf("%d saves", h.saveCall)
	}
	h.wantMetric("time_saves/failed", 0)
}

func TestTimeMasterBootsWhenTheShippedClockIsBroken(t *testing.T) {
	// A broken Lode file must still not stop the boot (time is not essential to play).
	files := map[string]string{"lode/defaults/clocks.lua": "return { clocks = { main = { calendar = 'nope' } } }"}
	h := newTime(t, files, nil, nil)
	if h.ev("return tostring(T ~= nil)") != "true" || h.names() != "" || h.logged("calendar 'nope' not loaded") != 1 {
		t.Errorf("names %q log %q", h.names(), h.sink.lines)
	}
	if h.ev("return tostring(T:now('main'))") != "nil" || h.state() != "ready" {
		t.Error("a missing clock must answer nil")
	}
}

func TestTimeReloadIsCountedAndATimerThatCannotBeSetIsReported(t *testing.T) {
	h := newTime(t, nil, nil, nil)
	h.ev("T:reload() return 1")
	h.wantMetric("time_reloads/", 1)
	// No timer can be set: the retry would never come, so it is counted and logged once.
	h.ev("call_out = function() error('no timers') end return 1")
	h.saveErr = errors.New("store: queue full")
	h.ev("return tostring(T:set('main', 5000, 'carol'))")
	h.ev("T:save() T:save() return 1")
	if h.logged("cannot set the timer for pump") != 1 || h.metric("time_config_errors/state") < 2 {
		t.Errorf("log %q metrics %v", h.sink.lines, h.m)
	}
	if h.ev("return tostring(T.pump_set)") == "true" {
		t.Error("a flag was set for a timer that does not exist")
	}
}

func TestTimeRefusedSaveIsLoggedAndAnAnswerWithNoReadIsCounted(t *testing.T) {
	h := newTime(t, nil, nil, nil)
	h.saveErr = errors.New("store: queue full, try again later")
	h.ev("return tostring(T:set('main', 5000, 'carol'))")
	h.advance(10 * time.Second)
	if n := h.logged("the clocks cannot be saved yet"); n != 1 {
		t.Errorf("logged %d times: %q", n, h.sink.lines)
	}
	if h.metric("time_config_errors/state") < 2 || !strings.Contains(h.ev("return T:status().last_error"), "cannot be saved") {
		t.Errorf("metrics %v", h.m)
	}
	h.ev("T:got_clocks(nil, nil) return ''")
	h.wantMetric("time_state_loads/ignored", 1)
}
