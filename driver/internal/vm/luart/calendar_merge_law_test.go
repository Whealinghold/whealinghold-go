package luart

import (
	"fmt"
	"log/slog"
	"math/rand" // nosemgrep: go.lang.security.audit.crypto.math_random.math-random-used -- seeded on purpose, so a failing law replays
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"testing"

	"github.com/quodlex/lexlegis-go"
	"github.com/quodlex/lexlegis-go/gen"
	lua "github.com/yuin/gopher-lua"

	"github.com/Whealinghold/whealinghold-go/driver/internal/vm"
)

// CalendarMergeLaw is the high-level calendar law. It runs the real lib from files on disk, the way
// a game uses it, and compares what the lib answers with a Go model of the documented rules
// (doc/lib/calendar.md, "Composition" and doc/lib/layout.md):
//
//   - Config.get("calendar") is lode/defaults/calendar.lua with game/config/calendar.lua laid over
//     it key by key (a key replaces the whole value). A missing file means the defaults; a file
//     that raises, does not parse, loads a missing file or returns a non-table is an error and
//     never "no overrides".
//   - Calendar.load of game/calendars/ files with `base`, replaced keys, `add` and `remove` over the
//     shipped calendars and over each other (chains of up to 4) gives the calendar the model builds
//     by the same edits: fields() agree at random seconds and seconds() agrees on random dates.
//   - Every refusal is one counted `time_config_errors{calendar}` (and a success counts nothing),
//     a game file named like a shipped calendar is refused and works again when removed, a loop and
//     a chain over 4 are refused, and a failure never breaks the loads that follow.
//
// Each run builds its own runtime, so the classes the lib caches never leak from one run to the next.

type known struct {
	cal   lawCal
	depth int
}

type mergeTally struct {
	configs, configOK, configErr, configBase, composed, composeErr, shadow, loop, broken, badName, again int
	depth4, withBase, noBase, removed, added, replaced, hooks, hookRefused                               int
}

// mergeHold keeps the runtime of the run in progress, to close it when the next run starts.
type mergeHold struct{ rt *Runtime }

type CalendarMergeLaw struct {
	t     *testing.T
	hold  *mergeHold
	st    *mergeTally
	rt    *Runtime
	probe *lua.LTable
	h     *obsHost
	dir   string
	bad   string

	base    map[string]string // key -> canon of the shipped defaults
	known   map[string]known
	order   []string
	n       int
	cfgUsed bool
	errs    float64 // time_config_errors{calendar} the model expects
}

func (l *CalendarMergeLaw) Runs() int { return 40 }

func (l *CalendarMergeLaw) fail(format string, a ...any) {
	if l.bad == "" {
		l.bad = fmt.Sprintf(format, a...)
	}
}

const mergeProbe = `local Calendar = load_object("lode/util/calendar")
local Config = load_object("lode/util/config")
local function lines(t)
  local keys = {}
  for k in pairs(t) do if k ~= "__index" then keys[#keys + 1] = k end end
  table.sort(keys)
  local o = {}
  for i, k in ipairs(keys) do o[i] = k .. "\t" .. canon(t[k]) end
  return table.concat(o, "\n")
end
local P = { cals = {} }
function P:base() return lines(load_object("lode/defaults/calendar")) end
function P:effective(name)
  local ok, v = pcall(Config.get, name)
  if not ok then return "ERR " .. tostring(v) end
  return "OK\n" .. lines(v)
end
function P:load(name)
  local c, why = Calendar.load(name)
  self.cals[name] = c
  if c then return "OK" end
  return "ERR " .. tostring(why)
end
function P:fields(name, s)
  local f, why = self.cals[name]:fields(s)
  if not f then return "ERR " .. why end
  local mo = {}
  for k in pairs(f.moon) do mo[#mo + 1] = k end
  table.sort(mo)
  for i, k in ipairs(mo) do mo[i] = k .. "=" .. f.moon[k] end
  return string.format("%d %d %d %d %d %d %d|%s|%d|%s|%s|%s|%s|%s", f.year, f.month, f.day, f.hour, f.minute, f.second,
    f.weekday, f.weekday_name, f.era_year, f.era, f.month_name, f.season, f.daypart, table.concat(mo, ","))
end
function P:extras(name, s)
  local c = self.cals[name]
  if not c then return "ERR not loaded" end
  return canon(c:extras(c:fields(s)))
end
function P:seconds(name, spec)
  local s, why = self.cals[name]:seconds(spec)
  if s == nil then return "ERR " .. tostring(why) end
  return string.format("%.0f", s)
end
return P`

// obsRT is realRT with a host that also takes metrics.
func obsRT(t *testing.T, extra map[string]string) (*Runtime, *obsHost, string) {
	t.Helper()
	dir := t.TempDir()
	if err := os.CopyFS(dir, os.DirFS("../../../../lib")); err != nil {
		t.Fatal(err)
	}
	for name, src := range extra {
		write(t, dir, name, src)
	}
	h := &obsHost{recorder: &recorder{sent: map[vm.ConnID]string{}}, m: map[string]float64{}}
	rt, err := New(Config{LibDir: dir, Master: "game/master"}, h)
	if err != nil {
		t.Fatal(err)
	}
	return rt, h, dir
}

func (l *CalendarMergeLaw) Given() error {
	if l.hold.rt != nil {
		l.hold.rt.Close()
	}
	l.bad, l.n, l.cfgUsed, l.errs = "", 0, false, 0
	l.rt, l.h, l.dir = obsRT(l.t, map[string]string{"t/probe.lua": luaCanon + mergeProbe})
	l.hold.rt = l.rt
	l.probe = mustClone(l.t, l.rt, "t/probe")
	l.base = map[string]string{}
	for _, line := range strings.Split(l.call("base"), "\n") {
		k, v, _ := strings.Cut(line, "\t")
		l.base[k] = v
	}
	l.known = map[string]known{"standard": {shippedStandard(), 1}, "simple": {shippedSimple(), 1}}
	l.order = []string{"standard", "simple"}
	return nil
}

func (l *CalendarMergeLaw) call(method string, args ...lua.LValue) string {
	got, err := call(l.rt, l.probe, method, args...)
	if err != nil {
		l.fail("%s raised: %v", method, err)
	}
	return got
}

func (l *CalendarMergeLaw) put(path, src string) {
	full := filepath.Join(l.dir, path)
	if err := os.MkdirAll(filepath.Dir(full), 0o755); err != nil {
		l.t.Fatal(err)
	}
	if err := os.WriteFile(full, []byte(src), 0o644); err != nil {
		l.t.Fatal(err)
	}
}

func (l *CalendarMergeLaw) metric() float64 { return l.h.m["time_config_errors/calendar"] }

// ---- Lua source for specs ----

func srcOf(v any) string {
	switch x := v.(type) {
	case mixed:
		parts := []string{}
		for _, e := range x.list {
			parts = append(parts, srcOf(e))
		}
		keys := make([]string, 0, len(x.hash))
		for k := range x.hash {
			keys = append(keys, k)
		}
		sort.Strings(keys)
		for _, k := range keys {
			parts = append(parts, k+" = "+srcOf(x.hash[k]))
		}
		return "{ " + strings.Join(parts, ", ") + " }"
	case []any:
		parts := make([]string, len(x))
		for i, e := range x {
			parts[i] = srcOf(e)
		}
		return "{ " + strings.Join(parts, ", ") + " }"
	case map[string]any:
		keys := make([]string, 0, len(x))
		for k := range x {
			keys = append(keys, k)
		}
		sort.Strings(keys)
		parts := make([]string, len(keys))
		for i, k := range keys {
			parts[i] = k + " = " + srcOf(x[k])
		}
		return "{ " + strings.Join(parts, ", ") + " }"
	case float64:
		return strconv.FormatFloat(x, 'f', -1, 64)
	}
	return luaSrc(v)
}

// ---- Config.get ----

var cfgStrings = []string{"It is {hour:02}:{minute:02}.", "", `say "hi"`, `back\slash`, "tab\there", "line\nbreak", "{{braces}}", "é头", "x", "]]"}

func cfgValue(r *rand.Rand, key string) any {
	switch key {
	case "levels":
		out := []any{}
		for i, n := 0, r.Intn(4); i < n; i++ {
			out = append(out, map[string]any{"name": fmt.Sprintf("lvl%d", i), "time": pick(r, cfgStrings), "date": pick(r, cfgStrings)})
		}
		return out
	case "events":
		return r.Intn(2) == 0
	case "text":
		m := map[string]any{}
		for _, k := range []string{"off", "no_time", "no_date", "zzz"} {
			if chance(r, 50) {
				m[k] = pick(r, cfgStrings)
			}
		}
		return m
	case "extra_key":
		return float64(r.Intn(1000))
	}
	return []any{pick(r, cfgStrings), float64(r.Intn(9))}
}

// config writes game/config/<name>.lua in one of several shapes and compares Config.get.
func (l *CalendarMergeLaw) config(seed int) {
	r := rand.New(rand.NewSource(int64(seed)))
	name := "calendar" // the real file the first time, a stand-in with the same defaults after that
	if l.cfgUsed {
		name = fmt.Sprintf("zzcfg%d", l.n)
		l.n++
		l.put("lode/defaults/"+name+".lua", `local t = {}
for k, v in pairs(load_object("lode/defaults/calendar")) do t[k] = v end
return t`)
	}
	l.cfgUsed = true
	path := "game/config/" + name + ".lua"
	mode := r.Intn(10)
	if seed%7 == 0 { // no file: the shipped defaults alone, often enough to be seen in every run
		mode = 0
	}
	want := map[string]string{}
	for k, v := range l.base {
		want[k] = v
	}
	wantErr := ""
	switch {
	case mode == 0: // no file
		l.st.configBase++
	case mode <= 4: // a table with some keys, maybe none, maybe keys the defaults do not have
		tree := map[string]any{}
		for _, k := range []string{"levels", "events", "text", "extra_key", "list_key"} {
			if chance(r, 45) {
				tree[k] = cfgValue(r, k)
				want[k] = canon(tree[k])
			}
		}
		l.put(path, "return "+srcOf(tree))
	case mode == 5:
		l.put(path, pick(r, []string{"return 5", "return 'text'", "return true", "return nil", "return function() end"}))
		wantErr = "must return a"
	case mode == 6:
		l.put(path, "return { levels = ")
		wantErr = "ERR"
	case mode == 7:
		l.put(path, `error("boom from the game config")`)
		wantErr = "boom from the game config"
	case mode == 8: // a file it loads is missing: a broken config, not "no overrides"
		l.put(path, `return load_object("game/config/"..`+strconv.Quote(name)+`.."_missing")`)
		wantErr = "ERR"
	default: // a file it loads raises
		l.put("game/config/"+name+"_part.lua", `error("part boom")`)
		l.put(path, `return load_object("game/config/`+name+`_part")`)
		wantErr = "part boom"
	}
	got := l.call("effective", lua.LString(name))
	l.st.configs++
	if wantErr != "" {
		l.st.configErr++
		if !strings.HasPrefix(got, "ERR") || !strings.Contains(got, wantErr) {
			l.fail("config mode %d: got %q, want an error with %q (not the defaults)", mode, got, wantErr)
		}
		return
	}
	keys := make([]string, 0, len(want))
	for k := range want {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	exp := make([]string, len(keys))
	for i, k := range keys {
		exp[i] = k + "\t" + want[k]
	}
	if got != "OK\n"+strings.Join(exp, "\n") {
		l.fail("config mode %d: got\n%s\nwant\n%s", mode, got, strings.Join(exp, "\n"))
	}
	l.st.configOK++
}

// ---- compositions ----

func cloneCal(c lawCal) lawCal {
	c.week = append([]string{}, c.week...)
	c.months = append([]modelMonth{}, c.months...)
	c.eras = append([]namedAt{}, c.eras...)
	c.seasons = append([]namedAt{}, c.seasons...)
	c.dayparts = append([]namedAt{}, c.dayparts...)
	c.moons = append([]lawMoon{}, c.moons...)
	return c
}

func (l *CalendarMergeLaw) verify(name string, c lawCal, r *rand.Rand) {
	if got := l.call("load", lua.LString(name)); got != "OK" {
		l.fail("load %s: %s", name, got)
		return
	}
	for _, kind := range []int{0, 1, 2, 3, 4, 5, 6, 2, 2} {
		s := c.secsOf(r, kind)
		if got, want := l.call("fields", lua.LString(name), lua.LNumber(s)), c.fieldsStr(s); got != want {
			l.fail("%s fields(%d): got %q, want %q", name, s, got, want)
			return
		}
	}
	f, tbl := c.validFields(r, 2)
	if got, want := l.call("seconds", lua.LString(name), calLua(l.rt.L, tbl)), fmt.Sprint(c.toSeconds(f)); got != want {
		l.fail("%s seconds(%v): got %q, want %q", name, tbl, got, want)
	}
}

func (l *CalendarMergeLaw) expectErr(name, want string) {
	before := l.metric()
	l.errs++
	got := l.call("load", lua.LString(name))
	if !strings.HasPrefix(got, "ERR") || !strings.Contains(got, want) {
		l.fail("load %s: got %q, want an error with %q", name, got, want)
	}
	if after := l.metric(); after != before+1 {
		l.fail("load %s: time_config_errors{calendar} went %v -> %v, want one more", name, before, after)
	}
}

func (l *CalendarMergeLaw) compose(seed int) {
	r := rand.New(rand.NewSource(int64(seed)))
	l.n++
	name := fmt.Sprintf("w%d", l.n)
	spec := map[string]any{}
	add, remove := map[string]any{}, map[string]any{}
	var c lawCal
	depth := 1
	if chance(r, 85) {
		bn := pick(r, l.order)
		if chance(r, 80) { // the newest one, so that chains get long
			bn = l.order[len(l.order)-1]
		}
		spec["base"] = bn
		c, depth = cloneCal(l.known[bn].cal), l.known[bn].depth+1
		l.st.withBase++
	} else {
		c = randomLaw(r)
		spec = c.tree()
		l.st.noBase++
	}
	based := spec["base"] != nil
	clearSeasons := false
	setMonths := func(ms []modelMonth) {
		c.months = ms
		clearSeasons = true
		list := make([]any, len(ms))
		for i, m := range ms {
			list[i] = mkMonth(m.name, float64(m.days), nil)
		}
		spec["months"] = list
	}
	bad, removedMonth := "", ""
	if based {
		if chance(r, 35) {
			c.epochYear = int64(r.Intn(3000))
			spec["epoch_year"] = float64(c.epochYear)
		}
		if chance(r, 25) {
			var ms []modelMonth
			for i, n := 0, 1+r.Intn(5); i < n; i++ {
				d := 1 + r.Intn(40)
				ms = append(ms, modelMonth{fmt.Sprintf("R%d", i+1), d, d})
			}
			setMonths(ms)
		}
		switch {
		case chance(r, 12): // no leap years: the months must not carry leap lengths
			ms := make([]modelMonth, len(c.months))
			for i, m := range c.months {
				ms[i] = modelMonth{m.name, m.days, m.days}
			}
			setMonths(ms)
			c.every, c.except, c.unless = 0, 0, 0
			spec["leap"] = false
		case chance(r, 25):
			rule := map[string]any{}
			c.every, c.except, c.unless = int64(1+r.Intn(8)), 0, 0
			rule["every"] = float64(c.every)
			if chance(r, 60) {
				c.except = int64(1 + r.Intn(30))
				rule["except"] = float64(c.except)
				if chance(r, 60) {
					c.unless = int64(1 + r.Intn(60))
					rule["unless"] = float64(c.unless)
				}
			}
			spec["leap"] = rule
		}
		if chance(r, 25) && len(c.months) >= 2 {
			i := r.Intn(len(c.months))
			remove["months"] = []any{c.months[i].name}
			removedMonth = c.months[i].name
			c.months = append(append([]modelMonth{}, c.months[:i]...), c.months[i+1:]...)
			clearSeasons = true
			l.st.removed++
		}
		if chance(r, 25) || (removedMonth != "" && chance(r, 85)) {
			nm := fmt.Sprintf("A%d", l.n)
			if removedMonth != "" && chance(r, 70) {
				nm = removedMonth // replaced: removed, then added back at the end with new days
				l.st.replaced++
			}
			d := 1 + r.Intn(40)
			add["months"] = []any{mkMonth(nm, float64(d), nil)}
			c.months = append(c.months, modelMonth{nm, d, d})
			l.st.added++
		}
		if chance(r, 20) && len(c.week) >= 1 {
			i := r.Intn(len(c.week))
			remove["week"] = []any{c.week[i]}
			c.week = append(append([]string{}, c.week[:i]...), c.week[i+1:]...)
			c.epochWeekday = 1
			spec["epoch_weekday"] = 1.0
		}
		if chance(r, 20) {
			nm := fmt.Sprintf("Day%d", l.n)
			add["week"] = []any{nm}
			c.week = append(c.week, nm)
		}
		if chance(r, 20) {
			c.eras = nil
			for i, y := range distinct(r, r.Intn(3), 0, 5000) {
				c.eras = append(c.eras, namedAt{fmt.Sprintf("E%d", i+1), y})
			}
			spec["eras"] = pairsOf(c.eras)
		}
		if chance(r, 20) {
			c.dayparts = nil
			for i, h := range distinct(r, r.Intn(5), 0, c.hours-1) {
				c.dayparts = append(c.dayparts, namedAt{fmt.Sprintf("P%d", i+1), h})
			}
			spec["dayparts"] = pairsOf(c.dayparts)
		}
		if chance(r, 20) {
			nm := fmt.Sprintf("moon%d", l.n)
			add["moons"] = []any{mixed{list: []any{nm, 500.0}, hash: map[string]any{"phases": []any{"new", "full"}}}}
			c.moons = append(c.moons, lawMoon{nm, 500, 0, []string{"new", "full"}})
		}
		if chance(r, 12) && len(c.moons) > 0 {
			i := r.Intn(len(c.moons))
			if _, added := add["moons"]; !added || i < len(c.moons)-1 {
				remove["moons"] = []any{c.moons[i].name}
				c.moons = append(append([]lawMoon{}, c.moons[:i]...), c.moons[i+1:]...)
			}
		}
		if chance(r, 30) { // seasons replaced: months of the final list
			c.seasons = nil
			for i, m := range distinct(r, r.Intn(4), 1, int64(len(c.months))) {
				c.seasons = append(c.seasons, namedAt{fmt.Sprintf("T%d", i+1), m})
			}
			spec["seasons"] = pairsOf(c.seasons)
		} else if clearSeasons {
			c.seasons = nil
			spec["seasons"] = []any{}
		}
		if len(add) > 0 {
			spec["add"] = add
		}
		if len(remove) > 0 {
			spec["remove"] = remove
		}
		if chance(r, 12) {
			bad = "no 'Nothing"
			spec["remove"] = map[string]any{"months": []any{"Nothing"}}
		}
	}
	l.put("game/calendars/"+name+".lua", "return "+srcOf(spec))
	switch {
	case depth > 4: // the chain is walked before the file's own edits are applied
		l.expectErr(name, "base chain is longer than 4 calendars")
		l.st.composeErr++
		l.st.depth4++
	case bad != "":
		l.expectErr(name, bad)
		l.st.composeErr++
	default:
		before := l.metric()
		l.verify(name, c, r)
		if l.metric() != before {
			l.fail("%s: a good calendar was counted as an error", name)
		}
		l.known[name] = known{c, depth}
		l.order = append(l.order, name)
		l.st.composed++
	}
}

func (l *CalendarMergeLaw) shadow() {
	l.put("game/calendars/standard.lua", `return { months = { { "A", 1 } } }`)
	l.expectErr("standard", "is in both lode/ and game/")
	l.expectErr("w_user_of_shadow", "unknown calendar") // nothing else is damaged: a plain unknown name
	if err := os.Remove(filepath.Join(l.dir, "game/calendars/standard.lua")); err != nil {
		l.t.Fatal(err)
	}
	if got := l.call("load", lua.LString("standard")); got != "OK" {
		l.fail("standard after the shadow file was removed: %s", got)
	}
	l.st.shadow++
}

func (l *CalendarMergeLaw) loop() {
	l.n++
	a, b := fmt.Sprintf("la%d", l.n), fmt.Sprintf("lb%d", l.n)
	l.put("game/calendars/"+a+".lua", fmt.Sprintf(`return { base = %q }`, b))
	l.put("game/calendars/"+b+".lua", fmt.Sprintf(`return { base = %q }`, a))
	l.expectErr(a, "loops back")
	l.st.loop++
}

func (l *CalendarMergeLaw) broken(kind int) {
	l.n++
	name := fmt.Sprintf("bk%d", l.n)
	src, want := []string{`return { base = `, `return 5`, `error("calendar file boom")`, `return { months = {} }`, `return { base = "simple", unknown_thing = 1 }`}[kind], []string{"is broken", "must return a", "boom", "months: needs at least 1", "unknown field 'unknown_thing'"}[kind]
	l.put("game/calendars/"+name+".lua", src)
	l.expectErr(name, want)
	l.st.broken++
}

func (l *CalendarMergeLaw) badName(which int) {
	names := []string{"Bad Name", "", strings.Repeat("a", 33), "a/b", "../etc", "nonesuch", "simplee", "1abc"}
	want := "bad calendar name"
	if which == 5 || which == 6 {
		want = "unknown calendar"
	}
	l.expectErr(names[which], want)
	l.st.badName++
}

func (l *CalendarMergeLaw) again(seed int) {
	r := rand.New(rand.NewSource(int64(seed)))
	name := pick(r, l.order)
	l.verify(name, l.known[name].cal, r) // loading it again changes nothing
	l.st.again++
}

// hook: the `fields` hook of calendar files. A game file may have one and a game file based on it
// inherits it; a file under lode/ may not, and neither may a game file that is based on one.
func (l *CalendarMergeLaw) hook(seed int) {
	r := rand.New(rand.NewSource(int64(seed)))
	l.n++
	h, child, bad, lode, lchild := fmt.Sprintf("hk%d", l.n), fmt.Sprintf("hc%d", l.n), fmt.Sprintf("hb%d", l.n), fmt.Sprintf("hl%d", l.n), fmt.Sprintf("hd%d", l.n)
	l.put("game/calendars/"+h+".lua", `return { base = "simple", extra = { "holy" }, fields = function(f) return { holy = "d" .. f.day, bogus = "x" } end }`)
	l.put("game/calendars/"+child+".lua", fmt.Sprintf(`return { base = %q }`, h))
	l.put("game/calendars/"+bad+".lua", `return { base = "simple", extra = { "holy" }, fields = function(f) error("boom") end }`)
	l.put("lode/calendars/"+lode+".lua", `return { base = "simple", fields = function(f) return {} end }`)
	l.put("game/calendars/"+lchild+".lua", fmt.Sprintf(`return { base = %q }`, lode))
	simple := l.known["simple"].cal
	extras := func(name string, wantHook, wantBad bool) {
		l.call("load", lua.LString(name))
		s := r.Int63n(86400 * 3000)
		fails, drops := l.h.m["time_hook_failures/fields"], l.h.m["time_hook_failures/dropped"]
		got := l.call("extras", lua.LString(name), lua.LNumber(s))
		want, wf, wd := canon(map[string]any{}), 0.0, 0.0
		if wantHook {
			want, wd = canon(map[string]any{"holy": fmt.Sprintf("d%d", simple.fields(s).day)}), 1
		}
		if wantBad {
			wf = 1
		}
		if got != want || l.h.m["time_hook_failures/fields"]-fails != wf || l.h.m["time_hook_failures/dropped"]-drops != wd {
			l.fail("extras of %s at %d: got %q, want %q (failures +%v want %v, dropped +%v want %v)", name, s, got, want,
				l.h.m["time_hook_failures/fields"]-fails, wf, l.h.m["time_hook_failures/dropped"]-drops, wd)
		}
	}
	extras(h, true, false)
	extras(child, true, false) // inherited
	extras(bad, false, true)   // raises: nothing added, one failure
	extras("simple", false, false)
	l.expectErr(lode, "only a calendar in game/calendars/ may have a hook")
	l.expectErr(lchild, "only a calendar in game/calendars/ may have a hook")
	l.st.hooks++
	l.st.hookRefused += 2
}

func (l *CalendarMergeLaw) Actions() []lexlegis.ActionDef {
	seed := lexlegis.In("seed", gen.Int(0, 1<<30))
	return []lexlegis.ActionDef{
		lexlegis.Action("config", lexlegis.Inputs{seed}, l.config),
		lexlegis.Action("compose", lexlegis.Inputs{seed}, l.compose),
		lexlegis.Action("shadow_a_shipped_name", lexlegis.Inputs{}, l.shadow),
		lexlegis.Action("base_loop", lexlegis.Inputs{}, l.loop),
		lexlegis.Action("broken_file", lexlegis.Inputs{lexlegis.In("kind", gen.Int(0, 4))}, l.broken),
		lexlegis.Action("bad_name", lexlegis.Inputs{lexlegis.In("which", gen.Int(0, 7))}, l.badName),
		lexlegis.Action("load_again", lexlegis.Inputs{seed}, l.again),
		lexlegis.Action("hook_file", lexlegis.Inputs{seed}, l.hook),
	}
}

func (l *CalendarMergeLaw) Check(c *lexlegis.C) {
	c.Verify(l.bad == "", "%s", l.bad)
	// every failure was counted once, and nothing else was
	c.Verify(l.metric() == l.errs, "time_config_errors{calendar} = %v, want %v", l.metric(), l.errs)
}

func TestCalendarMergeLaw(t *testing.T) {
	old := slog.Default()
	slog.SetDefault(slog.New(slog.DiscardHandler))
	t.Cleanup(func() { slog.SetDefault(old) })
	st, hold := &mergeTally{}, &mergeHold{}
	short := func() bool {
		return st.configOK < 20 || st.configErr < 15 || st.configBase < 3 || st.composed < 40 || st.composeErr < 5 || st.depth4 < 1 || st.shadow < 3 ||
			st.loop < 3 || st.broken < 10 || st.badName < 10 || st.again < 10 || st.withBase < 40 || st.noBase < 3 || st.removed < 5 || st.added < 5 || st.replaced < 3 || st.hooks < 3
	}
	reach(t, func() {
		lexlegis.Run(t, func() *CalendarMergeLaw { return &CalendarMergeLaw{t: t, st: st, hold: hold} })
	}, func() bool { return !short() })
	if hold.rt != nil {
		hold.rt.Close()
	}
	t.Logf("calendar merge law: %+v", *st)
	if short() {
		t.Errorf("the law did not reach every action often enough: %+v", *st)
	}
}
