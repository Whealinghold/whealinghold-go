package luart

import (
	"strings"
	"testing"
	"time"
)

// Observability of the boundary events: a refused subscription, the full table, a clock that leaves
// the config, a late timer, and what /time shows (doc/lib/calendar.md, "Metrics").

func TestTimeEventRefusalsAreCounted(t *testing.T) {
	h := evWorld(t, clocksFile(evClocks), nil)
	h.ev(`sub("a", "hour") sub("dead", "hour") destruct(S.dead)
T:on("main", "minute", S.a) T:on("mars", "hour", S.a) T:on("main", "hour", "x") T:on("main", "hour", S.dead)
return 1`)
	for k, want := range map[string]float64{"kind": 1, "clock": 1, "object": 2} {
		h.wantMetric("time_subscribe_refused/"+k, want)
	}
	write(t, h.dir, "game/config/calendar.lua", `return { events = false }`)
	h.ev(`update("game/config/calendar") return tostring(T:on("main", "hour", S.a))`)
	h.wantMetric("time_subscribe_refused/off", 1)
}

func TestTimeEventLimitIsLoggedOnce(t *testing.T) {
	h := evWorld(t, clocksFile(evClocks), nil)
	h.ev(`for i = 1, 1000 do assert(T:on("main", "hour", clone_object("lode/std/item"))) end
for i = 1, 3 do T:on("main", "hour", clone_object("lode/std/item")) end return 1`)
	h.wantMetric("time_subscribe_refused/limit", 3)
	if n := h.logged("limit of 1000 event subscribers"); n != 1 {
		t.Errorf("limit logged %d times, want 1", n)
	}
}

func TestTimeEventClockLeavingConfigIsReported(t *testing.T) {
	h := evWorld(t, clocksFile(evClocks), nil)
	h.ev(`sub("a", "hour") assert(T:on("fast", "hour", S.a)) return 1`)
	write(t, h.dir, "game/config/clocks.lua", `return { clocks = { main = {} } }`)
	h.ev(`update("game/config/clocks") T:reload() return 1`)
	h.advance(2 * time.Second)
	if h.logged("clock 'fast' left the config") != 1 {
		t.Errorf("log: %v", h.sink.lines)
	}
	if h.metric("time_config_errors/clocks") < 1 {
		t.Error("not counted as a config error")
	}
}

func TestTimeEventTickLagIsObserved(t *testing.T) {
	h := evWorld(t, clocksFile(evClocks), nil)
	h.ev(`sub("a", "hour") assert(T:on("main", "hour", S.a)) return 1`)
	if _, ok := h.m["time_tick_lag/"]; ok {
		t.Fatal("observed before any tick")
	}
	h.run(2*time.Minute, 5*time.Second)
	if _, ok := h.m["time_tick_lag/"]; !ok {
		t.Error("a tick ran and its lag was not observed")
	}
}

func TestTimeEventsShowInStaffStatus(t *testing.T) {
	h := staffWorld(t, nil, nil)
	h.become("admin")
	if got := h.bob("/time"); !strings.Contains(got, "Events: on, 0 subscribers") {
		t.Errorf("/time = %q", got)
	}
	write(t, h.dir, "game/config/calendar.lua", `return { events = false }`)
	h.ev(`update("game/config/calendar") return 1`)
	if got := h.bob("/time"); !strings.Contains(got, "Events: off") {
		t.Errorf("/time = %q", got)
	}
}

func TestTimeEventWithoutFieldsIsNotCountedAsSent(t *testing.T) {
	h := evWorld(t, clocksFile(evClocks), nil)
	h.ev(`sub("a", "hour") assert(T:on("main", "hour", S.a))
T.clocks.main.cal.fields = function() return nil, "boom" end return 1`)
	h.run(40*time.Minute, 30*time.Second)
	h.run(10*time.Minute, 30*time.Second) // crosses the hour
	if h.logged("cannot give its fields") != 1 || h.metric("time_config_errors/state") < 1 {
		t.Errorf("log %v metrics %v", h.sink.lines, h.m)
	}
	h.wantMetric("time_events/hour", 0)
	if got := h.calls("a"); got != "" {
		t.Errorf("calls %q", got)
	}
}
