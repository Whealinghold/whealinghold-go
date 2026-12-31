package luart

import (
	"context"
	"fmt"
	"log/slog"
	"os"
	"strings"
	"sync"
	"testing"

	"github.com/Whealinghold/whealinghold-go/driver/internal/vm"
)

// obsHost is a recorder that also takes the lib's metrics ("kind name/label" -> total).
type obsHost struct {
	*recorder
	mu sync.Mutex
	m  map[string]float64
}

func (h *obsHost) Metric(kind, name, label string, v float64) error {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.m[name+"/"+label] += v
	return nil
}

// logSink collects the lib's log lines (the `log` efun writes them with slog).
type logSink struct {
	mu    sync.Mutex
	lines []string
}

func (s *logSink) Enabled(context.Context, slog.Level) bool { return true }
func (s *logSink) WithAttrs([]slog.Attr) slog.Handler       { return s }
func (s *logSink) WithGroup(string) slog.Handler            { return s }
func (s *logSink) Handle(_ context.Context, r slog.Record) error {
	r.Attrs(func(a slog.Attr) bool {
		if a.Key == "text" {
			s.mu.Lock()
			s.lines = append(s.lines, a.Value.String())
			s.mu.Unlock()
		}
		return true
	})
	return nil
}

// obsRun runs the Lua `body` (a function body returning a string) with the lib files in `files`
// and reports the lib's log lines and metrics. It must not run in parallel (it swaps slog's default).
func obsRun(t *testing.T, files map[string]string, body string) (string, []string, map[string]float64) {
	t.Helper()
	dir := t.TempDir()
	if err := os.CopyFS(dir, os.DirFS("../../../../lib")); err != nil {
		t.Fatal(err)
	}
	files["t/probe.lua"] = "local Calendar = load_object(\"lode/util/calendar\")\nlocal P = {}\nfunction P:run()\n" + body + "\nend\nreturn P"
	for name, src := range files {
		write(t, dir, name, src)
	}
	h := &obsHost{recorder: &recorder{sent: map[vm.ConnID]string{}}, m: map[string]float64{}}
	sink := &logSink{}
	old := slog.Default()
	slog.SetDefault(slog.New(sink))
	t.Cleanup(func() { slog.SetDefault(old) })
	rt, err := New(Config{LibDir: dir, Master: "game/master"}, h)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { rt.Close() })
	got, err := call_(rt, t)
	if err != nil {
		t.Fatal(err)
	}
	return got, sink.lines, h.m
}

// A bad calendar file and a failing hook are logged once (with the name) and counted: never
// silent (doc/lib/calendar.md, "Metrics" and "Failure handling").
func TestCalendarObservability(t *testing.T) {
	files := map[string]string{
		"game/calendars/brokenfile.lua": `return { base = `,
		"game/calendars/badspec.lua":    `return { months = {} }`,
		"game/calendars/hookfail.lua":   `return { base = "simple", extra = { "holy" }, fields = function(f) error("boom") end }`,
		"game/calendars/hooked.lua":     `return { base = "simple", extra = { "holy" }, fields = function(f) return { holy = "x", bogus = "y", other = "z" } end }`,
	}
	_, lines, m := obsRun(t, files, `
    Calendar.load("nope"); Calendar.load("nope"); Calendar.load("badspec"); Calendar.load("brokenfile")
    local c = assert(Calendar.load("hookfail"))
    for i = 1, 3 do c:extras(c:fields(0)) end
    local d = assert(Calendar.load("hooked"))
    d:extras(d:fields(0)); d:extras(d:fields(0))
    assert(Calendar.check({ months = {} }, "x") == nil) -- check() is the silent validator
    return "done"`)
	want := []string{"calendar 'nope' not loaded", "calendar 'badspec' not loaded", "calendar 'brokenfile' not loaded",
		"fields hook failed", "dropped 2 bad or unlisted fields"}
	if len(lines) != len(want) {
		t.Fatalf("want %d log lines (one per distinct text), got %d: %q", len(want), len(lines), lines)
	}
	for i, w := range want {
		if !strings.Contains(lines[i], w) {
			t.Errorf("line %d = %q, want it to contain %q", i, lines[i], w)
		}
	}
	for k, v := range map[string]float64{"time_config_errors/calendar": 4, "time_hook_failures/fields": 3, "time_hook_failures/dropped": 4} {
		if m[k] != v {
			t.Errorf("%s = %v, want %v (all: %v)", k, m[k], v, fmt.Sprint(m))
		}
	}
}

// The module remembers at most 64 distinct log texts: past that a new text is still logged, but
// is not remembered, so it is logged again each time (doc/lib/calendar.md, "Failure handling").
func TestCalendarLogMemoryCap(t *testing.T) {
	_, lines, m := obsRun(t, map[string]string{}, `
    for round = 1, 2 do
      for i = 1, 70 do Calendar.load("nope" .. i) end
    end
    return "done"`)
	if want := 70 + 6; len(lines) != want { // round 2 logs only the 6 texts past the cap
		t.Errorf("want %d log lines, got %d", want, len(lines))
	}
	if m["time_config_errors/calendar"] != 140 {
		t.Errorf("time_config_errors/calendar = %v, want 140 (every refusal, logged or not)", m["time_config_errors/calendar"])
	}
}
