package luart

import (
	"fmt"
	"strconv"
	"strings"
	"testing"
	"time"
)

// Boundary events (doc/lib/calendar.md, "Boundary events"): Time:on and Time:off, the one timer, the
// coalescing, and the isolation of a failing subscriber. Each test runs the real Time daemon.

// evSub makes a live object S.<name> that records every call as "clock:hour:skipped" in .calls.
const evSub = `S = S or {}
function sub(name, kind)
  local o = clone_object("lode/std/item")
  o.calls = {}
  o["on_" .. kind] = function(self, c, f, k) self.calls[#self.calls + 1] = c .. ":" .. f.hour .. ":" .. k end
  S[name] = o
  return o
end
function calls(name) return table.concat(S[name].calls, ",") end
`

func evWorld(t *testing.T, files map[string]string, pre func(*timeHost)) *timeHost {
	t.Helper()
	h := newTime(t, files, pre, nil)
	h.ev(evSub + "return 1")
	return h
}

func (h *timeHost) calls(name string) string { return h.ev(fmt.Sprintf("return calls(%q)", name)) }

func (h *timeHost) timers() int {
	n := 0
	for _, tm := range h.world.timers {
		if !tm.gone {
			n++
		}
	}
	return n
}

// nextDue is the seconds until the soonest pending timer.
func (h *timeHost) nextDue() float64 {
	best := -1.0
	for _, tm := range h.world.timers {
		if d := tm.due.Sub(h.now).Seconds(); !tm.gone && (best < 0 || d < best) {
			best = d
		}
	}
	return best
}

// run advances the fake clock in steps, as the real one would.
func (h *timeHost) run(total, step time.Duration) {
	for el := time.Duration(0); el < total; el += step {
		h.advance(step)
	}
}

const evClocks = `clocks = { main = {}, fast = { rate = 10000 }, plain = { calendar = "simple" } }`

func TestTimeEventHourFiresOnce(t *testing.T) {
	h := evWorld(t, clocksFile(evClocks), nil)
	h.ev(`sub("a", "hour") assert(T:on("main", "hour", S.a)) return 1`)
	h.run(40*time.Minute, 30*time.Second) // 22:13:20 to 22:53:20: no boundary yet
	if got := h.calls("a"); got != "" {
		t.Fatalf("early: %q", got)
	}
	h.run(10*time.Minute, 30*time.Second) // crosses 23:00
	if got := h.calls("a"); got != "main:23:0" {
		t.Fatalf("calls %q, want main:23:0", got)
	}
	h.run(30*time.Minute, 30*time.Second) // 23:23, still the same hour
	if got := h.calls("a"); got != "main:23:0" {
		t.Fatalf("twice: %q", got)
	}
	h.wantMetric("time_events/hour", 1)
	h.wantMetric("time_hook_failures/event", 0)
	h.wantMetric("time_skipped/", 0)
}

func TestTimeEventTimerIsBounded(t *testing.T) {
	cases := []struct {
		name, clock string
		sub         bool
		lo, hi      float64
	}{
		{"no subscriber, no timer", "main", false, -1, -1},
		{"far boundary is capped at 60 s", "main", true, 60, 60},
		{"fast clock waits at least 1 s", "fast", true, 1, 1},
	}
	for _, c := range cases {
		h := evWorld(t, clocksFile(evClocks), nil)
		before := h.timers()
		if c.sub {
			h.ev(fmt.Sprintf(`sub("a", "hour") assert(T:on(%q, "hour", S.a)) return 1`, c.clock))
		}
		d := h.nextDue()
		if c.lo < 0 {
			if h.timers() != before {
				t.Errorf("%s: a timer was set", c.name)
			}
			continue
		}
		if h.timers() != before+1 || d < c.lo || d > c.hi {
			t.Errorf("%s: timers %d (was %d), due in %v", c.name, h.timers(), before, d)
		}
		h.ev(`sub("b", "hour") T:on(T.default, "hour", S.b) return 1`) // a second subscriber adds no timer
		if h.timers() != before+1 {
			t.Errorf("%s: more than one timer", c.name)
		}
	}
}

func TestTimeEventNearBoundaryShortensTimer(t *testing.T) {
	h := evWorld(t, clocksFile(evClocks), nil)
	h.advance(2760 * time.Second) // 22:59:20, forty seconds before the hour
	h.ev(`sub("a", "hour") T:on("main", "hour", S.a) return 1`)
	if d := h.nextDue(); d != 40 {
		t.Fatalf("due in %v, want 40", d)
	}
	h.advance(41 * time.Second)
	if got := h.calls("a"); got != "main:23:0" {
		t.Fatalf("calls %q", got)
	}
}

// A pending 60 s timer must not make a nearer boundary late.
func TestTimeEventNearerBoundaryReplacesPendingTimer(t *testing.T) {
	h := evWorld(t, clocksFile(evClocks), nil)
	h.ev(`sub("d", "day") T:on("main", "day", S.d) return 1`) // the day is far: 60 s timers
	h.advance(2760 * time.Second)                             // 22:59:20 by the 60 s ticks
	h.ev(`sub("a", "hour") T:on("main", "hour", S.a) return 1`)
	if d := h.nextDue(); d > 40 {
		t.Fatalf("next timer in %v, want at most 40", d)
	}
	h.advance(41 * time.Second)
	if got := h.calls("a"); got != "main:23:0" {
		t.Fatalf("calls %q", got)
	}
}

func TestTimeEventCoalesces(t *testing.T) {
	h := evWorld(t, clocksFile(evClocks), nil)
	h.ev(`sub("a", "hour") sub("d", "day") T:on("fast", "hour", S.a) T:on("fast", "day", S.d) return 1`)
	g0 := h.at("fast")
	for range 3 {
		h.advance(time.Second)
	}
	g1 := h.at("fast")
	hours := g1/3600 - g0/3600
	if hours < 5 {
		t.Fatalf("test needs several hours, got %d", hours)
	}
	// the timer runs every second: three ticks, three events, each with what it skipped
	got := strings.Split(h.calls("a"), ",")
	if len(got) != 3 {
		t.Fatalf("events %v, want one per tick", got)
	}
	sum := 0
	for _, c := range got {
		k, _ := strconv.Atoi(c[strings.LastIndex(c, ":")+1:])
		sum += k + 1
	}
	if int64(sum) != hours {
		t.Fatalf("hours covered %d, want %d (%v)", sum, hours, got)
	}
	h.wantMetric("time_events/hour", 3)
}

func TestTimeEventOnePerTickWithSkipped(t *testing.T) {
	h := evWorld(t, clocksFile(evClocks), nil)
	h.ev(`sub("a", "hour") T:on("main", "hour", S.a) return 1`)
	h.now = h.now.Add(5 * time.Hour) // a stalled timer: five boundaries pass before the next tick
	h.ev(`T:tick() return 1`)
	if got := h.calls("a"); got != "main:3:4" { // 22:13 + 5 h = 03:13, 5 boundaries crossed
		t.Fatalf("calls %q, want main:3:4", got)
	}
	h.wantMetric("time_skipped/", 4)
	h.wantMetric("time_events/hour", 1)
}

func TestTimeEventSetJump(t *testing.T) {
	h := evWorld(t, clocksFile(evClocks), nil)
	h.ev(`sub("d", "day") assert(T:on("main", "day", S.d)) return 1`)
	now := h.at("main")
	// forward five days: one event, four skipped
	h.ev(fmt.Sprintf(`assert(T:set("main", %d, "staff")) return 1`, now+5*86400))
	h.advance(61 * time.Second)
	if got := h.calls("d"); !strings.HasSuffix(got, ":4") || strings.Contains(got, ",") {
		t.Fatalf("after a jump forward: %q", got)
	}
	// back in time: nothing, then the next day boundary fires once with nothing skipped
	h.ev(fmt.Sprintf(`assert(T:set("main", %d, "staff")) return 1`, now-3*86400))
	h.advance(61 * time.Second)
	if n := strings.Count(h.calls("d"), ","); n != 0 {
		t.Fatalf("after a jump back: %q", h.calls("d"))
	}
	rest := 86400 - (h.at("main") % 86400)
	h.run(time.Duration(rest+120)*time.Second, 30*time.Second)
	got := strings.Split(h.calls("d"), ",")
	if len(got) != 2 || !strings.HasSuffix(got[1], ":0") {
		t.Fatalf("next day: %v", got)
	}
}

func TestTimeEventSeason(t *testing.T) {
	h := evWorld(t, clocksFile(evClocks), nil)
	h.ev(`sub("s", "season") sub("p", "season") assert(T:on("main", "season", S.s))
assert(T:on("plain", "season", S.p)) return 1`)
	set := func(clock string, y, m, d int) {
		h.ev(fmt.Sprintf(`local c = T:clock(%q)
assert(T:set(%q, c.cal:seconds({year=%d, month=%d, day=%d}), "staff")) return 1`, clock, clock, y, m, d))
	}
	set("main", 2023, 11, 30) // still autumn
	h.advance(61 * time.Second)
	set("main", 2023, 12, 1) // winter
	h.advance(61 * time.Second)
	if got := h.calls("s"); got != "main:0:0" {
		t.Fatalf("winter: %q", got)
	}
	set("main", 2024, 1, 5) // still winter, new year
	h.advance(61 * time.Second)
	set("main", 2024, 3, 1) // spring: skipped nothing
	h.advance(61 * time.Second)
	set("main", 2024, 12, 1) // spring, summer, autumn, winter in one jump: one event
	h.advance(61 * time.Second)
	if got := h.calls("s"); got != "main:0:0,main:0:0,main:0:2" { // winter, spring, then spring to winter
		t.Fatalf("seasons: %q", got)
	}
	// a calendar with no seasons never fires
	set("plain", 5, 2, 3)
	h.advance(61 * time.Second)
	if got := h.calls("p"); got != "" {
		t.Fatalf("no seasons: %q", got)
	}
}

func TestTimeEventSeasonWrapBeforeFirst(t *testing.T) {
	// A calendar whose first season starts in month 3: months 1 and 2 are the last season of last year.
	cal := `return { base = "standard", seasons = { {"a", 3}, {"b", 7} } }`
	files := clocksFile(`clocks = { main = { calendar = "twoseasons" } }`)
	files["game/calendars/twoseasons.lua"] = cal
	h := evWorld(t, files, nil)
	h.ev(`sub("s", "season") assert(T:on("main", "season", S.s)) return 1`)
	set := func(y, m int) {
		h.ev(fmt.Sprintf(`assert(T:set("main", T:clock("main").cal:seconds({year=%d, month=%d, day=1}), "staff")) return 1`, y, m))
		h.advance(61 * time.Second)
	}
	set(2023, 8) // b (already there at the start: nothing yet to compare, so one event or none)
	n0 := strings.Count(h.calls("s"), "main")
	set(2024, 1) // still b, from last year: none
	set(2024, 2) // still b: none
	if strings.Count(h.calls("s"), "main") != n0 {
		t.Fatalf("a season changed in Jan-Feb: %q", h.calls("s"))
	}
	set(2024, 3) // a
	if got := h.calls("s"); strings.Count(got, "main") != n0+1 || !strings.HasSuffix(got, ":0") {
		t.Fatalf("a: %q", got)
	}
}

func TestTimeEventFailingSubscriber(t *testing.T) {
	h := evWorld(t, clocksFile(evClocks), nil)
	h.ev(`sub("bad", "hour") S.bad.on_hour = function() error("boom") end
sub("ok1", "hour") sub("ok2", "hour")
for _, n in ipairs({"bad", "ok1", "ok2"}) do assert(T:on("main", "hour", S[n])) end return 1`)
	h.run(50*time.Minute, 30*time.Second)
	if h.calls("ok1") != "main:23:0" || h.calls("ok2") != "main:23:0" {
		t.Fatalf("the others must run: %q %q", h.calls("ok1"), h.calls("ok2"))
	}
	h.wantMetric("time_hook_failures/event", 1)
	if h.logged("on_hour failed") != 1 || h.logged("boom") != 1 {
		t.Errorf("log: %v", h.sink.lines)
	}
}

func TestTimeEventSubscriberMayChangeSubscriptions(t *testing.T) {
	h := evWorld(t, clocksFile(evClocks), nil)
	h.ev(`sub("a", "hour") sub("b", "hour")
S.a.on_hour = function(self, c, f, k) self.n = (self.n or 0) + 1 T:off("main", "hour", self) T:on("main", "hour", S.b) end
T:on("main", "hour", S.a) T:on("main", "hour", S.b) return 1`)
	h.run(50*time.Minute, 30*time.Second)
	h.run(60*time.Minute, 30*time.Second)
	if got := h.ev(`return S.a.n`); got != "1" {
		t.Errorf("a heard %s times, want once (it left)", got)
	}
	if got := h.calls("b"); got != "main:23:0,main:0:0" {
		t.Errorf("b: %q", got)
	}
}

func TestTimeEventFieldsAreCopies(t *testing.T) {
	h := evWorld(t, clocksFile(evClocks), nil)
	h.ev(`sub("a", "hour") sub("b", "hour")
S.a.on_hour = function(self, c, f) f.hour = 99 f.moon.x = "y" end
T:on("main", "hour", S.a) T:on("main", "hour", S.b) return 1`)
	h.run(50*time.Minute, 30*time.Second)
	if got := h.calls("b"); got != "main:23:0" {
		t.Fatalf("b saw %q", got)
	}
}

func TestTimeEventDestructedDrops(t *testing.T) {
	h := evWorld(t, clocksFile(evClocks), nil)
	base := h.timers()
	h.ev(`sub("a", "hour") sub("b", "hour") T:on("main", "hour", S.a) T:on("main", "hour", S.b) return 1`)
	h.wantMetric("time_subscribers/", 2)
	h.ev(`destruct(S.a) return 1`)
	h.run(50*time.Minute, 30*time.Second)
	if got := h.calls("b"); got != "main:23:0" {
		t.Fatalf("b: %q", got)
	}
	h.wantMetric("time_subscribers/", 1)
	h.wantMetric("time_hook_failures/event", 0)
	// nobody left: the timer stops after the last tick
	h.ev(`destruct(S.b) return 1`)
	h.run(2*time.Minute, 30*time.Second)
	if h.timers() != base {
		t.Errorf("a timer is left with no subscriber")
	}
	h.wantMetric("time_subscribers/", 0)
}

func TestTimeEventOnRefusals(t *testing.T) {
	cases := []struct {
		name, call, want string
	}{
		{"bad kind", `T:on("main", "minute", S.a)`, "hour, day or season"},
		{"nil kind", `T:on("main", nil, S.a)`, "hour, day or season"},
		{"unknown clock", `T:on("mars", "hour", S.a)`, "no such clock"},
		{"nil clock", `T:on(nil, "hour", S.a)`, "no such clock"},
		{"nil object", `T:on("main", "hour", nil)`, "live object"},
		{"a string", `T:on("main", "hour", "x")`, "live object"},
		{"a class table", `T:on("main", "hour", {})`, "live object"},
		{"a destructed object", `T:on("main", "hour", S.dead)`, "live object"},
	}
	for _, c := range cases {
		h := evWorld(t, clocksFile(evClocks), nil)
		before := h.timers()
		got := h.ev(`sub("a", "hour") sub("dead", "hour") destruct(S.dead)
local ok, why = ` + c.call + ` return tostring(ok) .. "|" .. tostring(why)`)
		if !strings.HasPrefix(got, "false|") || !strings.Contains(got, c.want) {
			t.Errorf("%s: %q", c.name, got)
		}
		if h.timers() != before {
			t.Errorf("%s: a refusal set a timer", c.name)
		}
	}
}

func TestTimeEventLimit(t *testing.T) {
	h := evWorld(t, clocksFile(evClocks), nil)
	got := h.ev(`local n, first = 0, nil
for i = 1, 1000 do
  local o = clone_object("lode/std/item")
  first = first or o
  if T:on(i % 2 == 0 and "main" or "fast", i % 3 == 0 and "day" or "hour", o) then n = n + 1 end
end
local extra = clone_object("lode/std/item")
local ok, why = T:on("main", "season", extra)
local again = T:on("fast", "hour", first)  -- already there: allowed
destruct(first)
local after = T:on("main", "season", extra) -- a place was freed
return n .. "|" .. tostring(ok) .. "|" .. why .. "|" .. tostring(again) .. "|" .. tostring(after)`)
	want := "1000|false|There are already 1000 subscribers.|true|true"
	if got != want {
		t.Fatalf("got %q want %q", got, want)
	}
	h.wantMetric("time_subscribers/", 1000)
}

func TestTimeEventOff(t *testing.T) {
	h := evWorld(t, clocksFile(evClocks), nil)
	got := h.ev(`sub("a", "hour") sub("b", "hour")
T:on("main", "hour", S.a) T:on("main", "hour", S.a) T:on("main", "hour", S.b)
return tostring(T:off("main", "hour", S.a)) .. tostring(T:off("main", "hour", S.a)) ..
  tostring(T:off("mars", "hour", S.a)) .. tostring(T:off("main", "day", S.b)) .. tostring(T:off(nil, nil, nil))`)
	if got != "truefalsefalsefalsefalse" {
		t.Fatalf("off: %q", got)
	}
	h.run(50*time.Minute, 30*time.Second)
	if h.calls("a") != "" || h.calls("b") != "main:23:0" {
		t.Fatalf("a %q b %q", h.calls("a"), h.calls("b"))
	}
	h.wantMetric("time_subscribers/", 1)
}

func TestTimeEventsOffByConfig(t *testing.T) {
	files := clocksFile(evClocks)
	files["game/config/calendar.lua"] = "return { events = false }"
	h := evWorld(t, files, nil)
	before := h.timers()
	got := h.ev(`sub("a", "hour") local ok, why = T:on("main", "hour", S.a) return tostring(ok) .. "|" .. why`)
	if got != "false|Boundary events are off." || h.timers() != before {
		t.Fatalf("got %q, timers %d (was %d)", got, h.timers(), before)
	}
	h.run(2*time.Hour, 30*time.Second)
	if h.calls("a") != "" {
		t.Fatal("an event was sent")
	}
	// the Object defaults still exist and do nothing
	if got := h.ev(`local o = clone_object("lode/std/item") o:on_hour("main", {}, 0) o:on_day() o:on_season() return "ok"`); got != "ok" {
		t.Fatal(got)
	}
}

func TestTimeEventsSwitchedOffLater(t *testing.T) {
	// subscribed while on; the config then turns events off: the next tick sends nothing and sets no timer
	h := evWorld(t, clocksFile(evClocks), nil)
	base := h.timers()
	h.ev(`sub("a", "hour") assert(T:on("main", "hour", S.a)) return 1`)
	write(t, h.dir, "game/config/calendar.lua", "return { events = false }")
	h.ev(`update("game/config/calendar") return 1`)
	h.run(2*time.Hour, 30*time.Second)
	if h.calls("a") != "" || h.timers() != base {
		t.Fatalf("calls %q timers %d (was %d)", h.calls("a"), h.timers(), base)
	}
}

func TestTimeEventPauseAndResume(t *testing.T) {
	h := evWorld(t, clocksFile(evClocks), nil)
	base := h.timers()
	h.ev(`sub("a", "hour") assert(T:on("main", "hour", S.a)) assert(T:pause("main", "staff")) return 1`)
	h.run(3*time.Hour, 30*time.Second) // the first tick after the pause finds no timer to set
	if h.calls("a") != "" || h.timers() != base {
		t.Fatalf("paused: calls %q timers %d (was %d)", h.calls("a"), h.timers(), base)
	}
	h.ev(`assert(T:resume("main", "staff")) return 1`)
	if h.timers() != base+1 {
		t.Fatalf("resume must set the timer: %d", h.timers())
	}
	h.run(50*time.Minute, 30*time.Second)
	if got := h.calls("a"); got != "main:23:0" {
		t.Fatalf("after resume: %q", got)
	}
}

func TestTimeEventWaitsWhileLoading(t *testing.T) {
	h := evWorld(t, clocksFile(evClocks), func(h *timeHost) { h.mute = true })
	if h.state() != "loading" {
		t.Fatal(h.state())
	}
	h.ev(`sub("a", "hour") assert(T:on("main", "hour", S.a)) return 1`)
	h.run(2*time.Hour, 30*time.Second)
	if h.calls("a") != "" {
		t.Fatalf("an event while loading: %q", h.calls("a"))
	}
	h.release()
	h.run(70*time.Minute, 30*time.Second)
	if n := strings.Count(h.calls("a"), "main"); n < 1 || h.state() != "ready" {
		t.Fatalf("after loading: %q (%s)", h.calls("a"), h.state())
	}
}

func TestTimeEventReloadFollowsConfig(t *testing.T) {
	h := evWorld(t, clocksFile(evClocks), nil)
	base := h.timers()
	h.ev(`sub("a", "hour") sub("b", "hour") assert(T:on("fast", "hour", S.a)) assert(T:on("plain", "hour", S.b)) return 1`)
	// the clock "fast" leaves the config: its subscribers are dropped at the next tick, the rest go on
	write(t, h.dir, "game/config/clocks.lua", `return { clocks = { main = {}, plain = { calendar = "simple" } } }`)
	h.ev(`update("game/config/clocks") T:reload() return 1`)
	h.advance(2 * time.Second)
	if h.calls("a") != "" {
		t.Fatalf("a removed clock sent: %q", h.calls("a"))
	}
	if h.timers() != base+1 {
		t.Fatalf("the timer must go on for plain: %d (was %d)", h.timers(), base)
	}
	// a rate change is followed at once: plain runs 10000 times faster
	write(t, h.dir, "game/config/clocks.lua", `return { clocks = { main = {}, plain = { calendar = "simple", rate = 10000 } } }`)
	h.ev(`update("game/config/clocks") T:reload() return 1`)
	h.advance(61 * time.Second)
	if h.calls("b") == "" {
		t.Fatal("no event after a faster rate")
	}
}

func TestTimeEventStoreFailureDoesNotSendTwice(t *testing.T) {
	// a failing save must not change what is reported: the index lives in memory only
	h := evWorld(t, clocksFile(evClocks), func(h *timeHost) { h.saveErr = fmt.Errorf("disk full") })
	h.ev(`sub("a", "hour") assert(T:on("main", "hour", S.a)) return 1`)
	h.run(190*time.Minute, 30*time.Second)
	if got := h.calls("a"); got != "main:23:0,main:0:0,main:1:0" {
		t.Fatalf("calls %q", got)
	}
}

func TestTimeEventClocksView(t *testing.T) {
	h := evWorld(t, clocksFile(evClocks), nil)
	got := h.ev(`sub("a", "hour") local V = get_object("lode/daemons/clocks")
local a = V:on("main", "hour", S.a)
local b, why = V:on("mars", "hour", S.a)
local c = V:off("main", "hour", S.a)
local d = V:off("main", "hour", S.a)
return tostring(a) .. tostring(b) .. why .. tostring(c) .. tostring(d)`)
	if got != "truefalseThere is no such clock.truefalse" {
		t.Fatalf("view: %q", got)
	}
}
