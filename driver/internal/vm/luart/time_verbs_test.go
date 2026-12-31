package luart

import (
	"fmt"
	"os"
	"regexp"
	"strings"
	"testing"
)

// The time and date verbs, the time and accuracy preferences and lode/util/timefmt.lua
// (doc/lib/calendar.md, "How exact the time is" and "Player preferences and verbs"). The fake
// clock is fixedNow: Tuesday 14 November 2023, 22:13:20 UTC.

func verbFiles(extra map[string]string) map[string]string {
	f := map[string]string{
		"lode/defaults/world.lua": `return { start = "game/domains/town/sq" }`,
		"game/config/clocks.lua": `return { default = "earth", worlds = { outer = "far" },
  clocks = { earth = {}, far = { calendar = "simple" }, capped = { accuracy_max = "daypart" } } }`,
		"game/domains/town/sq.lua":    `return room { name = "Square", desc = "A square." }`,
		"game/domains/ridge/area.lua": `return area { world = "outer" }`,
		"game/domains/ridge/top.lua":  `return room { name = "Top", desc = "A ridge." }`,
		"game/domains/vague/area.lua": `return area { clock = "capped" }`,
		"game/domains/vague/mist.lua": `return room { name = "Mist", desc = "Mist." }`,
	}
	for k, v := range extra {
		f[k] = v
	}
	return f
}

// verbWorld boots and logs alice in at the square.
func verbWorld(t *testing.T, extra map[string]string, pre func(*timeHost)) *timeHost {
	t.Helper()
	h := newTime(t, verbFiles(extra), pre, nil)
	h.join(1, "alice", "alice", true)
	return h
}

func (h *timeHost) goTo(room string) {
	h.t.Helper()
	arEv(h, fmt.Sprintf(`M.players[1]:move(get_object("game/domains/%s")) return "ok"`, room))
	h.take(1)
}

// say types a line and returns what came back.
func (h *timeHost) say(line string) string {
	h.t.Helper()
	h.take(1)
	h.line(1, line)
	return strings.TrimSpace(h.take(1))
}

func (h *timeHost) setPref(name, value string) {
	h.t.Helper()
	if got := h.say("/pref " + name + " " + value); !strings.Contains(got, name+" is now "+value) {
		h.t.Fatalf("pref %s %s: %q", name, value, got)
	}
}

func TestTimeVerbsShowTheClockOfTheRoom(t *testing.T) {
	h := verbWorld(t, nil, nil)
	cases := []struct{ room, line, want string }{
		{"town/sq", "time", "It is 22:13:20."},
		{"town/sq", "date", "It is Tuesday, 14 November 2023."},
		{"town/sq", "TIME", "It is 22:13:20."},
		{"town/sq", "  date  ", "It is Tuesday, 14 November 2023."},
		// the ridge is in world "outer": the far clock, the simple calendar, the same real second
		{"ridge/top", "time", "It is 22:13:20."},
		{"ridge/top", "date", "It is Saturday, 26 Eighth 55."},
		{"town/sq", "date", "It is Tuesday, 14 November 2023."},
	}
	for _, c := range cases {
		h.goTo(c.room)
		if got := h.say(c.line); got != c.want {
			t.Errorf("%s in %s: got %q, want %q", c.line, c.room, got, c.want)
		}
	}
	h.wantMetric("time_queries/time", 3)
	h.wantMetric("time_queries/date", 4)
}

func TestTimeVerbsOnlyAloneElseChat(t *testing.T) {
	h := verbWorld(t, nil, nil)
	for _, line := range []string{"time flies", "date of birth", "time  x"} {
		got := h.say(line)
		if !strings.Contains(got, "alice: "+line) || strings.Contains(got, "It is") {
			t.Errorf("%q must be chat, got %q", line, got)
		}
	}
	h.wantMetric("time_queries/time", 0)
	h.wantMetric("time_queries/date", 0)
}

func TestTimeVerbsLevelsAndCeiling(t *testing.T) {
	h := verbWorld(t, nil, nil)
	type pair struct{ time, date string }
	want := map[string]pair{
		"exact":   {"It is 22:13:20.", "It is Tuesday, 14 November 2023."},
		"minute":  {"It is 22:13.", "It is Tuesday, 14 November 2023."},
		"hour":    {"It is past 22:00.", "It is November 2023."},
		"daypart": {"It is night.", "It is autumn, year 2023."},
		"season":  {"You cannot tell the time.", "It is autumn."},
		"none":    {"You cannot tell the time.", "You cannot tell the date."},
	}
	order := []string{"exact", "minute", "hour", "daypart", "season", "none"}
	clock := regexp.MustCompile(`\d\d:\d\d`)
	// Every pref against two rooms: the open one and the one whose clock stops at daypart. The
	// shown level is the less exact of the two, so under the ceiling no pref shows a clock time.
	for pi, pref := range order {
		h.setPref("accuracy", pref)
		for _, room := range []struct {
			dir     string
			ceiling int
		}{{"town/sq", 0}, {"vague/mist", 3}} {
			h.goTo(room.dir)
			eff := order[max(pi, room.ceiling)]
			for verb, w := range map[string]string{"time": want[eff].time, "date": want[eff].date} {
				got := h.say(verb)
				if got != w {
					t.Errorf("pref %s in %s, %s: got %q, want %q", pref, room.dir, verb, got, w)
				}
				if room.ceiling == 3 && clock.MatchString(got) {
					t.Errorf("a clock time shows under the daypart ceiling: %q", got)
				}
			}
		}
	}
	h.wantMetric("time_queries/empty", 6) // time at season and none, date at none, for both rooms
}

func TestTimePrefsOffAndHome(t *testing.T) {
	h := verbWorld(t, nil, nil)
	h.goTo("ridge/top")
	if got := h.say("date"); got != "It is Saturday, 26 Eighth 55." {
		t.Fatalf("local: %q", got)
	}
	h.setPref("time", "home") // the site default clock, wherever the player stands
	if got := h.say("date"); got != "It is Tuesday, 14 November 2023." {
		t.Errorf("home: %q", got)
	}
	h.setPref("time", "off")
	for _, v := range []string{"time", "date"} {
		if got := h.say(v); got != "You do not keep track of the time." {
			t.Errorf("off %s: %q", v, got)
		}
	}
	h.wantMetric("time_queries/off", 2)
	h.setPref("time", "local")
	if got := h.say("date"); got != "It is Saturday, 26 Eighth 55." {
		t.Errorf("local again: %q", got)
	}
	// the ceiling still applies on the home clock
	h.goTo("vague/mist")
	h.setPref("time", "home")
	if got := h.say("time"); got != "It is 22:13:20." {
		t.Errorf("home clock has no ceiling here: %q", got)
	}
}

func TestTimePrefsAreDefinedAndRejectBadValues(t *testing.T) {
	h := verbWorld(t, nil, nil)
	list := h.say("/pref")
	for _, w := range []string{"time = local", "accuracy = exact", "exact, minute, hour, daypart, season, none"} {
		if !strings.Contains(list, w) {
			t.Errorf("/pref lacks %q: %q", w, list)
		}
	}
	for _, c := range []struct{ line, want string }{
		{"/pref time sometimes", "Use one of: local, home, off."},
		{"/pref accuracy roughly", "Use one of: exact, minute, hour, daypart, season, none."},
		{"/pref accuracy MINUTE", "accuracy is now minute."}, // typed in any case
		{"/pref time HOME", "time is now home."},
		{"/pref reset time", "time is back to local."},
	} {
		if got := h.say(c.line); !strings.Contains(got, c.want) {
			t.Errorf("%s: %q", c.line, got)
		}
	}
	if got := h.say("time"); got != "It is 22:13." {
		t.Errorf("accuracy minute kept: %q", got)
	}
}

func TestTimeGameLevelsDefineThePrefValues(t *testing.T) {
	h := verbWorld(t, map[string]string{"game/config/calendar.lua": `return {
  levels = {
    { name = "precise", time = "Day {day:03} at {hour}.", date = "{month_name}" },
    { name = "vague", time = "It is {daypart}.", date = "" },
  },
  text = { no_date = "The days blur.", off = "Time means nothing to you." },
}`, "game/config/clocks.lua": `return { clocks = { main = { accuracy_max = "precise" } } }`}, nil)
	if got := h.say("time"); got != "Day 014 at 22." {
		t.Errorf("time: %q", got)
	}
	if got := h.say("/pref accuracy exact"); !strings.Contains(got, "Use one of: precise, vague.") {
		t.Errorf("a shipped level name is not a value here: %q", got)
	}
	h.setPref("accuracy", "vague")
	if got := h.say("time"); got != "It is night." {
		t.Errorf("vague time: %q", got)
	}
	if got := h.say("date"); got != "The days blur." { // the level's date is "", so its own text
		t.Errorf("vague date: %q", got)
	}
	h.setPref("time", "off")
	if got := h.say("time"); got != "Time means nothing to you." {
		t.Errorf("off text: %q", got)
	}
}

func TestTimeBadConfigFallsBackAndPlayContinues(t *testing.T) {
	// Bad levels: the shipped list is used, once reported, and the verbs and prefs still work.
	h := verbWorld(t, map[string]string{"game/config/calendar.lua": `return { levels = { { name = "x", time = "{hour:9}" } } }`}, nil)
	if got := h.say("time"); got != "It is 22:13:20." {
		t.Errorf("shipped levels: %q", got)
	}
	h.setPref("accuracy", "hour")
	if h.metric("time_config_errors/levels") != 1 || h.logged("bad padding") != 1 {
		t.Errorf("levels: %v %q", h.metric("time_config_errors/levels"), h.sink.lines)
	}
	// Bad text: each bad sentence is its own shipped one; the good ones stay.
	h = verbWorld(t, map[string]string{"game/config/calendar.lua": `return { text = { off = "", no_time = "No clock here.", no_dat = "x", no_date = 5 } }`}, nil)
	h.setPref("accuracy", "none")
	if a, b := h.say("time"), h.say("date"); a != "No clock here." || b != "You cannot tell the date." {
		t.Errorf("text: %q %q", a, b)
	}
	h.setPref("time", "off")
	if got := h.say("time"); got != "You do not keep track of the time." {
		t.Errorf("off: %q", got)
	}
	if h.metric("time_config_errors/levels") != 3 || h.logged("unknown field 'no_dat' (did you mean 'no_date'?)") != 1 {
		t.Errorf("text errors: %v %q", h.metric("time_config_errors/levels"), h.sink.lines)
	}
}

func TestTimeVerbsAnswerWhileTheDaemonIsStillLoading(t *testing.T) {
	// The saved document has not arrived: the clocks answer from config alone, and the verbs work.
	h := verbWorld(t, nil, func(h *timeHost) { h.mute = true })
	if h.state() != "loading" {
		t.Fatalf("state %s", h.state())
	}
	if got := h.say("time"); got != "It is 22:13:20." {
		t.Errorf("loading: %q", got)
	}
	h.release()
	if got := h.say("time"); got != "It is 22:13:20." || h.state() != "ready" {
		t.Errorf("ready: %q %s", got, h.state())
	}
}

func TestTimeVerbsInBothReaderModes(t *testing.T) {
	for _, mode := range []string{"off", "on"} {
		h := verbWorld(t, nil, func(h *timeHost) { h.opts = map[string]string{"reader": mode} })
		h.take(1)
		h.line(1, "time")
		got := h.take(1)
		if got != "It is 22:13:20.\n" {
			t.Errorf("reader %s: %q", mode, got)
		}
		h.line(1, "date")
		if got := h.take(1); got != "It is Tuesday, 14 November 2023.\n" {
			t.Errorf("reader %s date: %q", mode, got)
		}
	}
	// A narrow client gets the sentence wrapped, never cut.
	h := verbWorld(t, nil, func(h *timeHost) { h.opts = map[string]string{"width": "12"} })
	h.take(1)
	h.line(1, "date")
	if got := h.take(1); strings.Contains(got, "Tuesday, 14 November 2023") || !strings.Contains(strings.ReplaceAll(got, "\n", " "), "Tuesday, 14 November 2023.") {
		t.Errorf("wrapped: %q", got)
	}
}

func TestTimeVerbsEscapeWhatTheCalendarSays(t *testing.T) {
	h := verbWorld(t, map[string]string{
		"game/calendars/odd.lua":   `return { base = "simple", months = { { "A{red}B", 30 } }, week = { "W{b}" } }`,
		"game/config/clocks.lua":   `return { default = "odd", clocks = { odd = { calendar = "odd" } } }`,
		"game/config/calendar.lua": `return { levels = { { name = "exact", time = "{{ {month_name} }}", date = "{weekday_name}/{month_name}" } } }`,
	}, nil)
	if got := h.say("date"); got != "W{{b}/A{{red}B" { // escape doubles a {
		t.Errorf("date: %q %q", got, h.sink.lines)
	}
	if got := h.say("time"); got != "{{ A{{red}B }" {
		t.Errorf("time: %q", got)
	}
}

func TestTimeVerbsMoonsAndTheFieldsHook(t *testing.T) {
	h := verbWorld(t, map[string]string{
		"game/calendars/lunar.lua": `return { base = "standard", extra = { "feast", "bad" },
  moons = { { "red", 691200, phases = { "new", "full" } } },
  fields = function(f) return { feast = f.day == 14 and "Harvest" or "", bad = 5 } end }`,
		"game/calendars/broken.lua": `return { base = "standard", extra = { "x" }, fields = function() error("boom") end }`,
		"game/config/clocks.lua":    `return { default = "lunar", clocks = { lunar = { calendar = "lunar" }, broken = { calendar = "broken" } } }`,
		"game/domains/town/sq.lua":  `return room { name = "Square", desc = "A square.", clock = "lunar" }`,
		"game/domains/town/bk.lua":  `return room { name = "Bk", desc = "x", clock = "broken" }`,
		"game/config/calendar.lua": `return { levels = {
  { name = "exact", time = "Moon {moon.red}, feast {feast}.", date = "{moon.blue}{nothing}" },
  { name = "minute", time = "Day {day} {x}.", date = "{x}" },
} }`,
	}, nil)
	if got := h.say("time"); got != "Moon new, feast Harvest." {
		t.Errorf("time: %q %q", got, h.sink.lines)
	}
	if got := h.say("date"); got != "You cannot tell the date." { // a moon this calendar lacks, an extra it never set
		t.Errorf("date: %q", got)
	}
	h.wantMetric("time_hook_failures/dropped", 2) // `bad` is listed but not a string: once for each query that needs extras
	// A failing hook: counted per query that needs it, the sentence still comes out.
	h.goTo("town/bk")
	if got := h.say("time"); got != "You cannot tell the time." { // no moon, and the hook failed: every token is empty
		t.Errorf("broken at exact: %q", got)
	}
	h.setPref("accuracy", "minute")
	h.wantMetric("time_hook_failures/fields", 1) // the exact-level format asks for extras: one failure so far
	if got := h.say("time"); got != "Day 14 ." {
		t.Errorf("broken at minute: %q", got)
	}
	h.wantMetric("time_hook_failures/fields", 2)
}

func TestTimefmtValidateAndRender(t *testing.T) {
	h := newTime(t, nil, nil, nil)
	bad := []struct{ fmt, why string }{
		{"{", "a bad { at 1"},
		{"a {hour", "a bad { at 3"},
		{"}", "a lone } at 1"},
		{"x } y", "a lone } at 3"},
		{"{}", "a bad { at 1"},
		{"{Hour}", "unknown field 'Hour'"},
		{"{hours}{day", "unknown field 'hours'"}, // an extra name is any lower case word: so this is a bad { instead
		{"{moon}", "unknown field 'moon'"},
		{"{moon.}", "unknown field 'moon.'"},
		{"{moon.Red}", "unknown field 'moon.Red'"},
		{"{hour:2}", "bad padding ':2'"},
		{"{hour:07}", "bad padding ':07'"},
		{"{hour:00}", "bad padding ':00'"},
		{"{hour:}", "bad padding ':'"},
		{"{month_name:02}", "bad padding ':02'"},
		{"{moon.red:02}", "bad padding"},
		{"{feast:02}", "bad padding"},
		{"a\nb", "has a control character"},
		{strings.Repeat("a", 121), "longer than 120 characters"},
	}
	for _, c := range bad {
		src := fmt.Sprintf(`local F = load_object("lode/util/timefmt") return tostring((F.validate({ { name = "a", time = %q } })))`, c.fmt)
		got := h.ev(src)
		if c.fmt == "{hours}{day" {
			c.why = "a bad { at 8"
		}
		if !strings.Contains(got, "levels: level 'a' time: "+c.why) {
			t.Errorf("%q: got %q, want %q", c.fmt, got, c.why)
		}
	}
	good := []string{"", "plain", "{{", "}}", "{{{hour}}}", "{hour:06}", "{year:01}", "{moon.red}", "{feast}", "{weekday_name} {era} {era_year:02}", strings.Repeat("a", 120)}
	for _, f := range good {
		src := fmt.Sprintf(`local F = load_object("lode/util/timefmt") return tostring((F.validate({ { name = "a", time = %q, date = %q } })))`, f, f)
		if got := h.ev(src); got != "nil" {
			t.Errorf("%q: %q", f, got)
		}
	}
	levels := []struct{ name, src, want string }{
		{"not a list", `5`, "levels: expected a list of 1 to 16 levels"},
		{"empty", `{}`, "levels: expected a list of 1 to 16 levels"},
		{"bad name", `{ { name = "A" } }`, "levels: level 1 has a missing, bad or repeated name"},
		{"unknown key", `{ { name = "a", tim = "x" } }`, "levels: level 'a' has an unknown field 'tim' (did you mean 'time'?)"},
		{"date bad", `{ { name = "a" }, { name = "b", date = "{" } }`, "levels: level 'b' date: a bad { at 1 (write {{ for a brace)"},
		{"time number", `{ { name = "a", time = 5 } }`, "levels: level 'a' time: expected text, got number"},
		{"only names", `{ { name = "a" } }`, "nil"},
	}
	for _, c := range levels {
		if got := h.ev(`local F = load_object("lode/util/timefmt") return tostring((F.validate(` + c.src + `)))`); got != c.want {
			t.Errorf("%s: %q", c.name, got)
		}
	}
	render := []struct{ name, fmt, want string }{
		{"pad", "{hour:03}|{minute:02}|{second}", "022|13|20"},
		{"words", "{weekday_name}, {month_name}", "Tuesday, November"},
		{"braces", "{{{day}}}", "{{14}"}, // a literal { is doubled by escape, a } is not
		{"all empty", "It is {moon.red}.", ""},
		{"no tokens", "Nothing changes.", "Nothing changes."},
		{"empty format", "", ""},
		{"partly empty", "{day} {moon.red}", "14 "},
		{"era", "{era}|{era_year}", "|2023"},
	}
	for _, c := range render {
		src := fmt.Sprintf(`local F = load_object("lode/util/timefmt")
local f = load_object("lode/util/calendar").load("standard"):fields(1700000000)
return F.render(%q, f, nil)`, c.fmt)
		if got := h.ev(src); got != c.want {
			t.Errorf("%s: got %q, want %q", c.name, got, c.want)
		}
	}
	// effective: the less exact of the two; a name that is not a level counts as the first.
	eff := h.ev(`local F = load_object("lode/util/timefmt")
local L = F.levels()
local out = {}
for _, c in ipairs({ { "exact", "exact" }, { "exact", "hour" }, { "hour", "exact" }, { "none", "minute" }, { "gone", "minute" }, { "hour", "gone" }, { "gone", nil }, { "exact", "gone" } }) do
  out[#out + 1] = F.effective(L, c[1], c[2]).name
end
return table.concat(out, ",")`)
	if eff != "exact,hour,hour,none,minute,none,exact,none" {
		t.Errorf("effective: %q", eff)
	}
	// A pref or ceiling that is not a level is a fallback worth counting: four of the cases above.
	h.wantMetric("time_fallbacks/level", 4)
}

// A clock that cannot answer is an "error", not an "empty" level: the operator sees it on /metrics.
func TestTimeVerbCountsAClockThatCannotAnswer(t *testing.T) {
	h := verbWorld(t, nil, nil)
	h.ev(`T.clocks.earth.cal = { fields = function() return nil, "boom" end }; return "ok"`)
	if got := h.say("time"); got != "You cannot tell the time." {
		t.Errorf("time: %q", got)
	}
	h.say("date")
	h.wantMetric("time_queries/error", 2)
	h.wantMetric("time_queries/empty", 0)
	h.wantMetric("time_queries/time", 0)
}

// O2: a game that already has a time or date verb. A command file loses to the shipped one (and
// says so in the log); Cmd.add raises, which is the documented upgrade break.
func TestTimeVerbsAreShippedVerbsGamesCannotTake(t *testing.T) {
	h := verbWorld(t, map[string]string{"game/cmds/players/date.lua": `local Command = inherit("lode/cmds/command")
local C = setmetatable({}, { __index = Command })
function C:run(who) who:show("MINE\n") end
return C`}, nil)
	if got := h.say("date"); got != "It is Tuesday, 14 November 2023." || h.logged("game/cmds/players/date not loaded for date") != 1 {
		t.Errorf("date: %q %q", got, h.sink.lines)
	}
	for _, v := range []string{"time", "date"} {
		got := arEv(h, fmt.Sprintf(`local ok, err = pcall(load_object("lode/cmds/cmd").add, %q, function() end) return tostring(ok) .. "|" .. tostring(err)`, v))
		if !strings.Contains(got, "false|") || !strings.Contains(got, "Cmd.add: "+v+" is a shipped verb") {
			t.Errorf("Cmd.add %s: %q", v, got)
		}
	}
}

// The docs and help once told authors to write `return calendar { ... }`; no such constructor
// exists, so a file written that way fails. Keep the examples plain tables.
func TestCalendarDocsShowPlainTables(t *testing.T) {
	for _, p := range []string{"../../../../doc/lib/calendar.md", "../../../../lib/lode/help/builder/calendar.md"} {
		b, err := os.ReadFile(p)
		if err != nil {
			t.Fatal(err)
		}
		if strings.Contains(string(b), "calendar {") {
			t.Errorf("%s shows a calendar { } constructor, which does not exist", p)
		}
	}
}
