package luart

import (
	"fmt"
	"math"
	"math/rand" // nosemgrep: go.lang.security.audit.crypto.math_random.math-random-used -- seeded on purpose, so a failing law replays
	"sort"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/quodlex/lexlegis-go"
	"github.com/quodlex/lexlegis-go/gen"
	lua "github.com/yuin/gopher-lua"
)

// The calendar laws (doc/lib/calendar.md, "The calendar spec"). They compare lode/util/calendar.lua
// with the naive Go model of calendar_model_test.go (it loops over years, so it shares nothing
// with the closed-form leap counting), with Go's time package for the shipped Gregorian calendar,
// and with a Go reading of the spec's caps. This file holds the shared pieces and the two
// arithmetic laws; calendar_config_law_test.go holds the spec checker law and
// calendar_merge_law_test.go the composition and Config.get law.

// ---- a calendar with every field the spec has ----

type namedAt struct {
	name string
	at   int64
}

type lawMoon struct {
	name          string
	period, shift int64
	phases        []string
}

type lawCal struct {
	modelCal
	eras, seasons, dayparts []namedAt
	moons                   []lawMoon
}

// distinct returns n distinct whole numbers of [lo, hi], ascending.
func distinct(r *rand.Rand, n int, lo, hi int64) []int64 {
	if span := int(hi - lo + 1); n > span {
		n = span
	}
	seen := map[int64]bool{}
	out := []int64{}
	for len(out) < n {
		v := lo + r.Int63n(hi-lo+1)
		if !seen[v] {
			seen[v] = true
			out = append(out, v)
		}
	}
	sort.Slice(out, func(i, j int) bool { return out[i] < out[j] })
	return out
}

func randomLaw(r *rand.Rand) lawCal {
	c := lawCal{modelCal: randomModel(r)}
	y := int64(r.Intn(3000))
	for i, n := 0, r.Intn(4); i < n; i++ {
		y += 1 + int64(r.Intn(500))
		c.eras = append(c.eras, namedAt{fmt.Sprintf("Era%d", i+1), y})
	}
	for i, m := range distinct(r, r.Intn(5), 1, int64(len(c.months))) {
		c.seasons = append(c.seasons, namedAt{fmt.Sprintf("S%d", i+1), m})
	}
	for i, h := range distinct(r, r.Intn(6), 0, c.hours-1) {
		name := fmt.Sprintf("D%d", i+1)
		if i > 0 && r.Intn(3) == 0 {
			name = c.dayparts[0].name // names may repeat
		}
		c.dayparts = append(c.dayparts, namedAt{name, h})
	}
	for i, n := 0, r.Intn(3); i < n; i++ {
		m := lawMoon{name: fmt.Sprintf("moon%d", i+1), period: 1 + int64(r.Intn(200000)), shift: int64(r.Intn(2000001)) - 1000000}
		if r.Intn(4) == 0 {
			m.period = 1 + int64(r.Intn(5))
		}
		for j, k := 0, 1+r.Intn(8); j < k; j++ {
			m.phases = append(m.phases, fmt.Sprintf("p%d", j+1))
		}
		c.moons = append(c.moons, m)
	}
	return c
}

// shippedStandard and shippedSimple copy the data (not the logic) of lode/calendars/.
func shippedStandard() lawCal {
	c := lawCal{modelCal: standardModel(1970)}
	c.seasons = []namedAt{{"spring", 3}, {"summer", 6}, {"autumn", 9}, {"winter", 12}}
	c.dayparts = []namedAt{{"night", 0}, {"early morning", 5}, {"morning", 8}, {"afternoon", 12}, {"evening", 17}, {"night", 21}}
	return c
}

func shippedSimple() lawCal {
	c := lawCal{modelCal: modelCal{epochYear: 1, epochWeekday: 1, hours: 24, minutes: 60, seconds: 60,
		week: []string{"Monday", "Tuesday", "Wednesday", "Thursday", "Friday", "Saturday", "Sunday"}}}
	for _, n := range []string{"First", "Second", "Third", "Fourth", "Fifth", "Sixth", "Seventh", "Eighth", "Ninth", "Tenth", "Eleventh", "Twelfth"} {
		c.months = append(c.months, modelMonth{n, 30, 30})
	}
	return c
}

// extras is the era, season, daypart and moon part of the rendered fields: the same text the
// probe's fmt() prints.
func (c lawCal) extras(f modelFields, s int64) string {
	era, eraYear := "", f.year
	for _, e := range c.eras {
		if e.at <= f.year {
			era, eraYear = e.name, f.year-e.at+1
		}
	}
	last := func(list []namedAt, v int64) string {
		if len(list) == 0 {
			return ""
		}
		name := list[len(list)-1].name // the list wraps
		for _, e := range list {
			if e.at <= v {
				name = e.name
			}
		}
		return name
	}
	byName := append([]lawMoon{}, c.moons...)
	sort.Slice(byName, func(i, j int) bool { return byName[i].name < byName[j].name }) // by name, as the probe does
	moons := make([]string, 0, len(byName))
	for _, m := range byName {
		x := ((s-m.shift)%m.period + m.period) % m.period
		moons = append(moons, fmt.Sprintf("%s=%s", m.name, m.phases[x*int64(len(m.phases))/m.period]))
	}
	return fmt.Sprintf("%d|%s|%s|%s|%s", eraYear, era, c.months[f.month-1].name, last(c.seasons, f.month)+"|"+last(c.dayparts, f.hour), strings.Join(moons, ","))
}

func (c lawCal) weekdayName(wd int64) string {
	if wd == 0 {
		return ""
	}
	return c.week[wd-1]
}

// render is what the probe prints for fields(s).
func (c lawCal) render(f modelFields, s int64) string {
	return fmt.Sprintf("%d %d %d %d %d %d %d|%s|%s", f.year, f.month, f.day, f.hour, f.minute, f.second, f.weekday, c.weekdayName(f.weekday), c.extras(f, s))
}

func (c lawCal) fieldsStr(s int64) string { return c.render(c.fields(s), s) }

// ---- the spec as a Lua value ----

// mixed is a table with a list part and named keys, such as { "A", 10, leap = 11 }.
type mixed struct {
	list []any
	hash map[string]any
}

func calLua(L *lua.LState, v any) lua.LValue {
	switch x := v.(type) {
	case mixed:
		t := L.NewTable()
		for i, e := range x.list {
			t.RawSetInt(i+1, calLua(L, e))
		}
		for k, e := range x.hash {
			t.RawSetString(k, calLua(L, e))
		}
		return t
	case []any:
		t := L.NewTable()
		for i, e := range x {
			t.RawSetInt(i+1, calLua(L, e))
		}
		return t
	case map[string]any:
		t := L.NewTable()
		for k, e := range x {
			if k == "__pos" { // a stray positional entry
				t.RawSetInt(1, calLua(L, e))
				continue
			}
			t.RawSetString(k, calLua(L, e))
		}
		return t
	}
	return goToLua(L, v, nil)
}

func strs(list []string) []any {
	out := make([]any, len(list))
	for i, s := range list {
		out[i] = s
	}
	return out
}

func mkMonth(name any, days any, leap any) any {
	if leap == nil {
		return []any{name, days}
	}
	return mixed{list: []any{name, days}, hash: map[string]any{"leap": leap}}
}

func pairsOf(list []namedAt) []any {
	out := make([]any, len(list))
	for i, e := range list {
		out[i] = []any{e.name, float64(e.at)}
	}
	return out
}

func (c lawCal) tree() map[string]any {
	t := map[string]any{
		"epoch_year": float64(c.epochYear), "epoch_weekday": float64(c.epochWeekday),
		"day":  []any{float64(c.hours), float64(c.minutes), float64(c.seconds)},
		"week": strs(c.week),
	}
	months := make([]any, len(c.months))
	for i, m := range c.months {
		if c.every != 0 && (m.leap != m.days || i%3 == 0) {
			months[i] = mkMonth(m.name, float64(m.days), float64(m.leap))
		} else {
			months[i] = mkMonth(m.name, float64(m.days), nil)
		}
	}
	t["months"] = months
	if c.every == 0 {
		t["leap"] = false
	} else {
		rule := map[string]any{"every": float64(c.every)}
		if c.except != 0 {
			rule["except"] = float64(c.except)
			if c.unless != 0 {
				rule["unless"] = float64(c.unless)
			}
		}
		t["leap"] = rule
	}
	if len(c.eras) > 0 {
		t["eras"] = pairsOf(c.eras)
	}
	if len(c.seasons) > 0 {
		t["seasons"] = pairsOf(c.seasons)
	}
	if len(c.dayparts) > 0 {
		t["dayparts"] = pairsOf(c.dayparts)
	}
	if len(c.moons) > 0 {
		moons := make([]any, len(c.moons))
		for i, m := range c.moons {
			moons[i] = mixed{list: []any{m.name, float64(m.period)}, hash: map[string]any{"phases": strs(m.phases), "shift": float64(m.shift)}}
		}
		t["moons"] = moons
	}
	return t
}

// ---- seconds and field tables, from the model ----

const maxSec = int64(1) << 52

// maxModelYears keeps the naive model fast.
const maxModelYears = 30000

// secsOf picks a game second the model can convert. kind: 0 zero, 1 end of day 0, 2 random,
// 3 first second of a year (a leap year when there is a rule), 4 the second before, 5 last second
// of a month, 6 first second of a month, 8 and 9 the first second of an era and the second before.
func (c lawCal) secsOf(r *rand.Rand, kind int) int64 {
	year := func() int64 {
		y := c.epochYear + int64(r.Intn(3000))
		if c.every != 0 {
			for i := 0; i < 400 && !c.isLeap(y); i++ {
				y++
			}
		}
		return y
	}
	switch kind {
	case 0:
		return 0
	case 1:
		return c.daySecs() - 1
	case 3, 4:
		s := c.toSeconds(modelFields{year: year(), month: 1, day: 1})
		if kind == 4 && s > 0 {
			s--
		}
		return s
	case 8, 9: // the first second of an era's first year, and the second before it
		if len(c.eras) == 0 {
			return c.secsOf(r, kind-5)
		}
		s := c.toSeconds(modelFields{year: c.eras[r.Intn(len(c.eras))].at, month: 1, day: 1})
		if kind == 9 && s > 0 {
			s--
		}
		return s
	case 5, 6:
		y, m := year(), r.Intn(len(c.months))
		d := int64(1)
		if kind == 5 {
			d = c.monthDays(y, m)
		}
		f := modelFields{year: y, month: int64(m + 1), day: d}
		if kind == 5 {
			f.hour, f.minute, f.second = c.hours-1, c.minutes-1, c.seconds-1
		}
		return c.toSeconds(f)
	}
	return r.Int63n(maxModelYears * 560 * c.daySecs() / 40)
}

// validFields is a random date the calendar has, as a Lua table plus its game second.
// kind picks edges (last day of a month of a leap year, the first day of the epoch year).
func (c lawCal) validFields(r *rand.Rand, kind int) (modelFields, map[string]any) {
	y := c.epochYear + int64(r.Intn(3000))
	if kind == 0 {
		y = c.epochYear
	}
	if kind == 1 && c.every != 0 {
		for i := 0; i < 400 && !c.isLeap(y); i++ {
			y++
		}
	}
	m := r.Intn(len(c.months))
	d := 1 + r.Int63n(c.monthDays(y, m))
	if kind == 1 {
		d = c.monthDays(y, m)
	}
	f := modelFields{year: y, month: int64(m + 1), day: d, hour: r.Int63n(c.hours), minute: r.Int63n(c.minutes), second: r.Int63n(c.seconds)}
	t := map[string]any{"year": float64(f.year), "month": float64(f.month), "day": float64(f.day)}
	// hour, minute and second default to 0
	for _, part := range []struct {
		key string
		v   int64
		p   *int64
	}{{"hour", f.hour, &f.hour}, {"minute", f.minute, &f.minute}, {"second", f.second, &f.second}} {
		if kind == 2 && r.Intn(2) == 0 {
			*part.p = 0
			continue
		}
		t[part.key] = float64(part.v)
	}
	return f, t
}

// ---- the world: one runtime, a probe and five calendar slots ----

var calLawProbe = luaCanon + `local Calendar = load_object("lode/util/calendar")
local function fmt(f)
  local mo = {}
  for k in pairs(f.moon) do mo[#mo + 1] = k end
  table.sort(mo)
  for i, k in ipairs(mo) do mo[i] = k .. "=" .. f.moon[k] end
  return string.format("%d %d %d %d %d %d %d|%s|%d|%s|%s|%s|%s|%s", f.year, f.month, f.day, f.hour, f.minute, f.second,
    f.weekday, f.weekday_name, f.era_year, f.era, f.month_name, f.season, f.daypart, table.concat(mo, ","))
end
local P = { cals = {} }
function P:set(slot, spec, game)
  local c, why = Calendar.check(spec, nil, { game = game == true })
  self.cals[slot] = c
  if c then return "OK" end
  return "ERR " .. tostring(why)
end
function P:load(slot, name)
  local c, why = Calendar.load(name)
  self.cals[slot] = c
  if c then return "OK" end
  return "ERR " .. tostring(why)
end
function P:fields(slot, s)
  local f, why = self.cals[slot]:fields(s)
  if not f then return "ERR " .. why end
  return fmt(f)
end
function P:seconds(slot, spec)
  local s, why = self.cals[slot]:seconds(spec)
  if s == nil then return "ERR " .. tostring(why) end
  return string.format("%.0f", s)
end
function P:extras(slot, s)
  local c = self.cals[slot]
  local f = c:fields(s)
  local before = canon(f)
  local ex = c:extras(f)
  return canon(ex) .. "|" .. (canon(f) == before and "ok" or "MUTATED")
end
-- the date of the last second, some years later
function P:past(slot, k)
  local f = self.cals[slot]:fields(2^52)
  f.year = f.year + k
  local s, why = self.cals[slot]:seconds(f)
  if s == nil then return "ERR " .. tostring(why) end
  return string.format("%.0f", s)
end
-- fields then seconds
function P:rt1(slot, s)
  local f, why = self.cals[slot]:fields(s)
  if not f then return "ERR " .. why end
  local back, why2 = self.cals[slot]:seconds(f)
  if back == nil then return "ERR " .. tostring(why2) end
  return string.format("%.0f", back)
end
-- seconds then fields: the date part only
function P:rt2(slot, spec)
  local s, why = self.cals[slot]:seconds(spec)
  if s == nil then return "ERR " .. tostring(why) end
  local f, why2 = self.cals[slot]:fields(s)
  if not f then return "ERR " .. why2 end
  return string.format("%.0f|%d %d %d %d %d %d", s, f.year, f.month, f.day, f.hour, f.minute, f.second)
end
return P`

type calWorld struct {
	rt    *Runtime
	h     *obsHost
	probe *lua.LTable
	cals  [6]lawCal // slots 1 to 5 (1 to 3 random, 4 standard, 5 simple); index 0 is unused
	bad   string
}

func (w *calWorld) fail(format string, a ...any) {
	if w.bad == "" {
		w.bad = fmt.Sprintf(format, a...)
	}
}

func (w *calWorld) call(method string, args ...lua.LValue) string {
	got, err := call(w.rt, w.probe, method, args...)
	if err != nil {
		w.fail("%s raised: %v", method, err)
	}
	return got
}

func (w *calWorld) setSlot(slot int, c lawCal) {
	if got := w.call("set", lua.LNumber(slot), calLua(w.rt.L, c.tree()), lua.LFalse); got != "OK" {
		w.fail("slot %d: the calendar %v was refused: %s", slot, c.tree(), got)
	}
	w.cals[slot] = c
}

// reset puts the same five calendars into every run.
func (w *calWorld) reset() {
	w.bad = ""
	for i := 1; i <= 3; i++ {
		w.setSlot(i, randomLaw(rand.New(rand.NewSource(int64(i)*977))))
	}
	for i, name := range []string{"standard", "simple"} {
		if got := w.call("load", lua.LNumber(4+i), lua.LString(name)); got != "OK" {
			w.fail("load %s: %s", name, got)
		}
	}
	w.cals[4], w.cals[5] = shippedStandard(), shippedSimple()
}

// expect runs fields(s) on a slot and compares it with the model (Go's time for the standard
// calendar when asked, as an independent second opinion).
func (w *calWorld) fieldsCheck(slot int, s int64, st *calStats) {
	c := w.cals[slot]
	got := w.call("fields", lua.LNumber(slot), lua.LNumber(s))
	var want string
	if slot == 4 && s > 1<<35 {
		u := time.Unix(s, 0).UTC() // far dates: Go's time package, not the naive model
		f := modelFields{year: int64(u.Year()), month: int64(u.Month()), day: int64(u.Day()), hour: int64(u.Hour()), minute: int64(u.Minute()), second: int64(u.Second()), weekday: int64((int(u.Weekday())+6)%7 + 1)}
		want = c.render(f, s)
		st.timePkg++
	} else {
		want = c.fieldsStr(s)
	}
	if got != want {
		w.fail("slot %d fields(%d): got %q, want %q", slot, s, got, want)
	}
	st.fields++
}

type calStats struct {
	fields, seconds, timePkg, hostile, rejected, roundtrip, far, overflow int
}

// ---- CalendarModelLaw ----

// CalendarModelLaw: fields() and seconds() of lode/util/calendar.lua equal the naive model for
// random calendars (odd months, leap rules, eras, seasons, dayparts, moons, no week), the two
// shipped ones (the Gregorian one also against Go's time package, out to 2^52 seconds), and every
// bad argument is refused with the exact message the doc gives, never raised.
type CalendarModelLaw struct {
	*calWorld
	st *calStats
}

func (l *CalendarModelLaw) Runs() int { return 60 }

func (l *CalendarModelLaw) Given() error { l.reset(); return nil }

func (l *CalendarModelLaw) Actions() []lexlegis.ActionDef {
	slot := lexlegis.In("slot", gen.Int(1, 5))
	seed := lexlegis.In("seed", gen.Int(0, 1<<30))
	kind := lexlegis.In("kind", gen.Int(0, 9))
	return []lexlegis.ActionDef{
		// A new random calendar replaces one of the first three slots; every valid one is accepted.
		lexlegis.Action("new_calendar", lexlegis.Inputs{lexlegis.In("slot", gen.Int(1, 3)), seed}, func(slot, seed int) {
			l.setSlot(slot, randomLaw(rand.New(rand.NewSource(int64(seed)))))
		}),
		lexlegis.Action("fields", lexlegis.Inputs{slot, kind, seed}, func(slot, kind, seed int) {
			r := rand.New(rand.NewSource(int64(seed)))
			c := l.cals[slot]
			if slot == 4 && kind == 7 { // anywhere out to 2^52, as Go's time package says
				l.fieldsCheck(slot, r.Int63n(maxSec+1), l.st)
				return
			}
			l.fieldsCheck(slot, c.secsOf(r, kind), l.st)
		}),
		lexlegis.Action("seconds", lexlegis.Inputs{slot, kind, seed}, func(slot, kind, seed int) {
			r := rand.New(rand.NewSource(int64(seed)))
			c := l.cals[slot]
			f, tbl := c.validFields(r, kind%3)
			want := fmt.Sprint(c.toSeconds(f))
			if got := l.call("seconds", lua.LNumber(slot), calLua(l.rt.L, tbl)); got != want {
				l.fail("slot %d seconds(%s): got %q, want %q", slot, luaSrc(tbl), got, want)
			}
			l.st.seconds++
		}),
		lexlegis.Action("bad_seconds_argument", lexlegis.Inputs{slot, lexlegis.In("which", gen.Int(0, 11))}, func(slot, which int) {
			vals := []any{-1.0, 1.5, float64(maxSec) + 1, math.NaN(), math.Inf(1), math.Inf(-1), "7", nil, true, map[string]any{}, 1e300, -0.5}
			got := l.call("fields", lua.LNumber(slot), goToLua(l.rt.L, vals[which], nil))
			if want := "ERR game seconds must be a whole number 0 to 2^52"; got != want {
				l.fail("fields(%v): got %q, want %q", vals[which], got, want)
			}
			l.st.hostile++
		}),
		lexlegis.Action("year_at_limit", lexlegis.Inputs{slot}, l.yearAtLimit),
		lexlegis.Action("bad_fields_argument", lexlegis.Inputs{slot, lexlegis.In("which", gen.Int(0, 47)), seed}, func(slot, which, seed int) {
			l.badFields(slot, which, rand.New(rand.NewSource(int64(seed))))
		}),
	}
}

// minYearSecs is the shortest year of the calendar, in seconds.
func (c lawCal) minYearSecs() int64 {
	ord, leap := int64(0), int64(0)
	for _, m := range c.months {
		ord += int64(m.days)
		leap += int64(m.leap)
	}
	return min(ord, leap) * c.daySecs()
}

// farLimit is the last second whose year still fits `seconds` (a year is at most 10^15).
func (c lawCal) farLimit() int64 {
	return int64(math.Min(float64(maxSec), (1e15-100-float64(c.epochYear))*float64(c.minYearSecs())))
}

// badFields breaks one part of a valid date and checks the exact message.
func (l *CalendarModelLaw) badFields(slot, which int, r *rand.Rand) {
	c := l.cals[slot]
	f, tbl := c.validFields(r, 2)
	tbl["hour"], tbl["minute"], tbl["second"] = float64(f.hour), float64(f.minute), float64(f.second)
	hostile := func(lo, hi int64) []any {
		return []any{float64(lo - 1), float64(hi + 1), float64(lo) + 0.5, math.NaN(), math.Inf(1), "3", true, map[string]any{}}
	}
	msg := func(key string, lo, hi int64) string {
		return fmt.Sprintf("ERR %s: must be a whole number %d to %d", key, lo, hi)
	}
	var want string
	var arg any = tbl
	part := which % 8
	switch which / 8 {
	case 0: // not a table
		arg = []any{nil, 5.0, "x", true, math.NaN(), luaFn{}, nil, 0.0}[part]
		want = "ERR expected a table of year, month, day, hour, minute, second"
	case 1:
		tbl["year"] = hostile(c.epochYear, 1e15)[part]
		want = msg("year", c.epochYear, 1e15)
	case 2:
		tbl["month"] = hostile(1, int64(len(c.months)))[part]
		want = msg("month", 1, int64(len(c.months)))
	case 3:
		dim := c.monthDays(f.year, int(f.month-1))
		tbl["day"] = hostile(1, dim)[part]
		want = msg("day", 1, dim)
	case 4:
		tbl["hour"] = hostile(0, c.hours-1)[part]
		want = msg("hour", 0, c.hours-1)
	default: // minute or second, on alternate runs
		if part%2 == 0 {
			tbl["minute"] = hostile(0, c.minutes-1)[part]
			want = msg("minute", 0, c.minutes-1)
		} else {
			tbl["second"] = hostile(0, c.seconds-1)[part]
			want = msg("second", 0, c.seconds-1)
		}
	}
	got := l.call("seconds", lua.LNumber(slot), calLua(l.rt.L, arg))
	if got != want {
		l.fail("slot %d seconds(%v): got %q, want %q", slot, luaSrc(tbl), got, want)
	}
	l.st.hostile++
}

// yearAtLimit: the last year `seconds` takes is refused when it needs more than 2^52 seconds
// (when the calendar's years are so short that it does not, any answer is fine, but no raise).
func (l *CalendarModelLaw) yearAtLimit(slot int) {
	c := l.cals[slot]
	tbl := map[string]any{"year": 1e15, "month": 1.0, "day": 1.0}
	got := l.call("seconds", lua.LNumber(slot), calLua(l.rt.L, tbl))
	if lb := (1e15 - float64(c.epochYear)) * float64(c.minYearSecs()); lb > float64(maxSec) && got != "ERR that date is beyond what a clock can count" {
		l.fail("slot %d: year 1e15 gave %q", slot, got)
	}
	l.st.overflow++
}

func (l *CalendarModelLaw) Check(c *lexlegis.C) { c.Verify(l.bad == "", "%s", l.bad) }

func newCalWorld(t *testing.T) *calWorld {
	t.Helper()
	discardLog(t)
	rt, h, _ := obsRT(t, map[string]string{"t/probe.lua": calLawProbe})
	t.Cleanup(func() { rt.Close() })
	return &calWorld{rt: rt, h: h, probe: mustClone(t, rt, "t/probe")}
}

func TestCalendarModelLaw(t *testing.T) {
	w := newCalWorld(t)
	st := &calStats{}
	short := func() bool {
		return st.fields < 100 || st.seconds < 100 || st.timePkg < 3 || st.hostile < 100 || st.overflow == 0
	}
	reach(t, func() { lexlegis.Run(t, func() *CalendarModelLaw { return &CalendarModelLaw{calWorld: w, st: st} }) }, func() bool { return !short() })
	t.Logf("calendar model law: %+v", *st)
	if short() {
		t.Errorf("the law did not reach every action often enough: %+v", *st)
	}
}

// ---- CalendarRoundTripLaw ----

// CalendarRoundTripLaw: fields then seconds is the identity for every whole second of any
// calendar (to the very last one, 2^52), seconds then fields gives back the date, and one second
// past the end is refused, on random calendars and both shipped ones.
type CalendarRoundTripLaw struct {
	*calWorld
	st *calStats
}

func (l *CalendarRoundTripLaw) Runs() int { return 60 }

func (l *CalendarRoundTripLaw) Given() error { l.reset(); return nil }

func (l *CalendarRoundTripLaw) Actions() []lexlegis.ActionDef {
	slot := lexlegis.In("slot", gen.Int(1, 5))
	seed := lexlegis.In("seed", gen.Int(0, 1<<30))
	return []lexlegis.ActionDef{
		lexlegis.Action("new_calendar", lexlegis.Inputs{lexlegis.In("slot", gen.Int(1, 3)), seed}, func(slot, seed int) {
			l.setSlot(slot, randomLaw(rand.New(rand.NewSource(int64(seed)))))
		}),
		lexlegis.Action("seconds_to_fields_to_seconds", lexlegis.Inputs{slot, lexlegis.In("kind", gen.Int(0, 6)), seed}, func(slot, kind, seed int) {
			r := rand.New(rand.NewSource(int64(seed)))
			s := l.cals[slot].secsOf(r, kind)
			if got := l.call("rt1", lua.LNumber(slot), lua.LNumber(s)); got != fmt.Sprint(s) {
				l.fail("slot %d: fields then seconds of %d gave %q", slot, s, got)
			}
			l.st.roundtrip++
		}),
		// far away: no naive model, but the identity must still hold, and so must the limit
		lexlegis.Action("far_seconds", lexlegis.Inputs{slot, lexlegis.In("back", gen.Int(0, 1<<20)), lexlegis.In("edge", gen.Int(0, 2))}, func(slot, back, edge int) {
			limit := l.cals[slot].farLimit()
			s := limit - int64(back)
			if edge == 0 {
				s = limit / int64(1+back%7) // a spread of large values, not only the last ones
			}
			if edge == 1 {
				s = limit
			}
			if got := l.call("rt1", lua.LNumber(slot), lua.LNumber(s)); got != fmt.Sprint(s) {
				l.fail("slot %d: far fields then seconds of %d gave %q", slot, s, got)
			}
			l.st.far++
		}),
		lexlegis.Action("fields_to_seconds_to_fields", lexlegis.Inputs{slot, lexlegis.In("kind", gen.Int(0, 2)), seed}, func(slot, kind, seed int) {
			r := rand.New(rand.NewSource(int64(seed)))
			c := l.cals[slot]
			f, tbl := c.validFields(r, kind)
			want := fmt.Sprintf("%d|%d %d %d %d %d %d", c.toSeconds(f), f.year, f.month, f.day, f.hour, f.minute, f.second)
			if got := l.call("rt2", lua.LNumber(slot), calLua(l.rt.L, tbl)); got != want {
				l.fail("slot %d: seconds then fields of %s gave %q, want %q", slot, luaSrc(tbl), got, want)
			}
			l.st.roundtrip++
		}),
		// a date after the last second is refused (or is not later than it), never counted
		lexlegis.Action("date_past_the_end", lexlegis.Inputs{slot, lexlegis.In("years", gen.Int(1, 5))}, func(slot, years int) {
			got := l.call("past", lua.LNumber(slot), lua.LNumber(years))
			if v, err := strconv.ParseFloat(got, 64); err == nil && v > float64(maxSec) {
				l.fail("slot %d: the date %d years after the last second gave %s", slot, years, got)
			}
			if strings.HasPrefix(got, "ERR") {
				l.st.rejected++
			}
		}),
		lexlegis.Action("past_the_end", lexlegis.Inputs{slot, lexlegis.In("over", gen.Int(1, 1000))}, func(slot, over int) {
			got := l.call("fields", lua.LNumber(slot), lua.LNumber(float64(maxSec)+float64(over)))
			if want := "ERR game seconds must be a whole number 0 to 2^52"; got != want {
				l.fail("fields(2^52 + %d): got %q", over, got)
			}
			l.st.overflow++
		}),
	}
}

func (l *CalendarRoundTripLaw) Check(c *lexlegis.C) { c.Verify(l.bad == "", "%s", l.bad) }

func TestCalendarRoundTripLaw(t *testing.T) {
	w := newCalWorld(t)
	st := &calStats{}
	short := func() bool { return st.roundtrip < 150 || st.far < 30 || st.overflow < 15 || st.rejected < 15 }
	reach(t, func() {
		lexlegis.Run(t, func() *CalendarRoundTripLaw { return &CalendarRoundTripLaw{calWorld: w, st: st} })
	}, func() bool { return !short() })
	t.Logf("calendar round trip law: %+v", *st)
	if short() {
		t.Errorf("the law did not reach every action often enough: %+v", *st)
	}
}
