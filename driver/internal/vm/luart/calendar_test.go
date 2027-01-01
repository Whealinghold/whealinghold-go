package luart

import (
	"fmt"
	"math/rand" // nosemgrep: go.lang.security.audit.crypto.math_random.math-random-used -- seeded on purpose, so a failing law replays
	"strings"
	"testing"
	"time"
)

const calHeader = `local Calendar = load_object("lode/util/calendar")
local function ymd(f)
  if not f then return "nil" end
  return string.format("%d-%02d-%02d %s %02d:%02d:%02d", f.year, f.month, f.day, f.weekday_name, f.hour, f.minute, f.second)
end
local function err(a, b) if a ~= nil then return "OK" end return "ERR " .. tostring(b) end
local STD
local function std() STD = STD or assert(Calendar.load("standard")); return STD end
local function F(cal, s) return ymd(cal:fields(s)) end
local function chk(spec, opts) return err(Calendar.check(spec, nil, opts)) end
`

// calEval evaluates each Lua expression (a string result) in one runtime, with calHeader in scope.
// An expression that raises comes back as "RAISED ...": nothing in the calendar may raise.
func calEval(t *testing.T, files map[string]string, exprs []string) []string {
	t.Helper()
	var b strings.Builder
	b.WriteString(calHeader)
	b.WriteString("local P = {}\nfunction P:run()\n  local R = {}\n")
	for _, e := range exprs {
		fmt.Fprintf(&b, "  do local ok, v = pcall(function() return %s end); R[#R+1] = (ok and tostring(v) or ('RAISED ' .. tostring(v))):gsub('\\n', ' / ') end\n", e)
	}
	b.WriteString("  return table.concat(R, '\\n')\nend\nreturn P")
	if files == nil {
		files = map[string]string{}
	}
	files["t/probe.lua"] = b.String()
	rt, _, _ := realRTTimeout(t, files, 30*time.Second) // TestCalendarMatchesModel does 1700 conversions in one apply
	got, err := call_(rt, t)
	if err != nil {
		t.Fatal(err)
	}
	return strings.Split(got, "\n")
}

func calTable(t *testing.T, files map[string]string, cases [][2]string) {
	t.Helper()
	exprs := make([]string, len(cases))
	for i, c := range cases {
		exprs[i] = c[0]
	}
	got := calEval(t, files, exprs)
	if len(got) != len(cases) {
		t.Fatalf("got %d results for %d cases: %q", len(got), len(cases), got)
	}
	for i, c := range cases {
		if got[i] != c[1] {
			t.Errorf("%s\n  got  %q\n  want %q", c[0], got[i], c[1])
		}
	}
}

func TestStandardKnownDates(t *testing.T) {
	calTable(t, nil, [][2]string{
		{`F(std(), 0)`, "1970-01-01 Thursday 00:00:00"},
		{`F(std(), 86399)`, "1970-01-01 Thursday 23:59:59"},
		{`F(std(), 86400)`, "1970-01-02 Friday 00:00:00"},
		{`F(std(), 951782400)`, "2000-02-29 Tuesday 00:00:00"},
		{`F(std(), 951868800)`, "2000-03-01 Wednesday 00:00:00"},
		{`F(std(), 1709164800)`, "2024-02-29 Thursday 00:00:00"},
		{`F(std(), 1735689599)`, "2024-12-31 Tuesday 23:59:59"},
		{`F(std(), 1735689600)`, "2025-01-01 Wednesday 00:00:00"},
		{`F(std(), 68169600)`, "1972-02-29 Tuesday 00:00:00"}, // 1972: the first leap year after the epoch
		{`F(std(), 63072000)`, "1972-01-01 Saturday 00:00:00"},
		{`F(std(), 31536000)`, "1971-01-01 Friday 00:00:00"},
		{`std():fields(0).era .. '|' .. std():fields(0).era_year`, "|1970"},
		{`std():fields(0).season .. '|' .. std():fields(0).daypart`, "winter|night"},
		{`std():fields(5*3600).daypart`, "early morning"},
		{`std():fields(21*3600).daypart`, "night"},
		{`std():fields(0).weekday .. '|' .. std():fields(0).month_name`, "4|January"},
		{`std():seconds({year=1970, month=1, day=1})`, "0"},
		{`std():seconds({year=2000, month=2, day=29, hour=0})`, "951782400"},
		{`std():seconds({year=2024, month=12, day=31, hour=23, minute=59, second=59})`, "1735689599"},
	})
}

func TestStandardAgainstGoTime(t *testing.T) {
	r := rand.New(rand.NewSource(7))
	secs := []int64{0, 1, 59, 60, 3599, 3600, 86399, 86400, 1 << 31, 1<<32 - 1, 1 << 40, 1 << 52, 1<<52 - 1}
	for range 400 {
		secs = append(secs, r.Int63n(1<<35))
	}
	var exprs, want []string
	for _, s := range secs {
		exprs = append(exprs, fmt.Sprintf("F(std(), %d)", s))
		u := time.Unix(s, 0).UTC()
		want = append(want, fmt.Sprintf("%d-%02d-%02d %s %02d:%02d:%02d", u.Year(), int(u.Month()), u.Day(), u.Weekday(), u.Hour(), u.Minute(), u.Second()))
		exprs = append(exprs, fmt.Sprintf("std():seconds(std():fields(%d))", s))
		want = append(want, fmt.Sprint(s))
	}
	got := calEval(t, nil, exprs)
	for i := range exprs {
		if got[i] != want[i] {
			t.Errorf("%s: got %q, want %q", exprs[i], got[i], want[i])
		}
	}
}

// 1900 is not a leap year, 2000 is, 2100 is not: the epoch is moved to year 1 so they can be reached.
func TestLeapYearBoundaries(t *testing.T) {
	cal := `Calendar.check({ base = "standard", epoch_year = 1 })`
	feb := func(y int) string {
		return fmt.Sprintf("(function() local c = %s; return (c:seconds({year=%d, month=3, day=1}) - c:seconds({year=%d, month=2, day=1})) / 86400 end)()", cal, y, y)
	}
	calTable(t, nil, [][2]string{
		{feb(1900), "28"}, {feb(2000), "29"}, {feb(2100), "28"}, {feb(2004), "29"}, {feb(2001), "28"},
		{feb(1600), "29"}, {feb(400), "29"}, {feb(100), "28"}, {feb(4), "29"}, {feb(1), "28"},
		{fmt.Sprintf("(function() local c = %s; local f = c:fields(c:seconds({year=1900, month=2, day=28}) + 86400); return f.year .. '-' .. f.month .. '-' .. f.day end)()", cal), "1900-3-1"},
		{fmt.Sprintf("(function() local c = %s; return err(c:seconds({year=1900, month=2, day=29})) end)()", cal), "ERR day: must be a whole number 1 to 28"},
		{fmt.Sprintf("(function() local c = %s; return err(c:seconds({year=2000, month=2, day=29})) end)()", cal), "OK"},
	})
}

func TestSimpleCalendar(t *testing.T) {
	calTable(t, nil, [][2]string{
		{`ymd(assert(Calendar.load("simple")):fields(0))`, "1-01-01 Monday 00:00:00"},
		{`ymd(assert(Calendar.load("simple")):fields(30*86400))`, "1-02-01 Wednesday 00:00:00"},
		{`ymd(assert(Calendar.load("simple")):fields(360*86400))`, "2-01-01 Thursday 00:00:00"},
		{`assert(Calendar.load("simple")):seconds({year=3, month=12, day=30, hour=23, minute=59, second=59})`, "93311999"},
		{`assert(Calendar.load("simple")):fields(0).season .. '|' .. assert(Calendar.load("simple")):fields(0).daypart .. '|' .. assert(Calendar.load("simple")):fields(0).era`, "||"},
		{`err(assert(Calendar.load("simple")):seconds({year=1, month=1, day=31}))`, "ERR day: must be a whole number 1 to 30"},
	})
}

// Random calendars with random leap rules and odd months: fields and seconds agree with the model,
// and fields then seconds is the identity. One expression per calendar keeps the runtime quick.
func TestCalendarMatchesModel(t *testing.T) {
	r := rand.New(rand.NewSource(42))
	var exprs, want []string
	for range 60 {
		c := randomModel(r)
		secs := []int64{0, c.daySecs() - 1, c.daySecs()}
		for range 25 {
			secs = append(secs, r.Int63n(150000*c.daySecs()))
		}
		var list, exp []string
		for _, s := range secs {
			list = append(list, fmt.Sprint(s))
			f := c.fields(s)
			exp = append(exp, fmt.Sprintf("%d-%d-%d %d:%d:%d %d true %d", f.year, f.month, f.day, f.hour, f.minute, f.second, f.weekday, c.toSeconds(f)))
		}
		exprs = append(exprs, fmt.Sprintf(`(function() local c = assert(Calendar.check(%s)); local out = {}
  for _, s in ipairs({ %s }) do
    local f = c:fields(s)
    local back = c:seconds(f)
    out[#out+1] = string.format("%%d-%%d-%%d %%d:%%d:%%d %%d %%s %%d", f.year, f.month, f.day, f.hour, f.minute, f.second, f.weekday, tostring(back == s), back)
  end
  return table.concat(out, ";") end)()`, c.lua(), strings.Join(list, ", ")))
		want = append(want, strings.Join(exp, ";"))
	}
	got := calEval(t, nil, exprs)
	bad := 0
	for i := range exprs {
		if got[i] != want[i] && bad < 3 {
			bad++
			t.Errorf("calendar %d: %s\n  got  %q\n  want %q", i, exprs[i][:200], got[i], want[i])
		}
	}
}

// The closed-form leap count must stay exact at the far end (year over 100 million).
func TestFarFuture(t *testing.T) {
	m := standardModel(1970)
	f := m.fields(1 << 52)
	want := fmt.Sprintf("%d-%02d-%02d", f.year, f.month, f.day)
	calTable(t, nil, [][2]string{
		{`(function() local f = std():fields(2^52); return string.format("%d-%02d-%02d", f.year, f.month, f.day) end)()`, want},
		{`std():seconds(std():fields(2^52)) == 2^52`, "true"},
		{`std():seconds(std():fields(2^52 - 1)) == 2^52 - 1`, "true"},
		{`err(std():fields(2^52 + 1))`, "ERR game seconds must be a whole number 0 to 2^52"},
	})
}

func TestFieldsRejectBadSeconds(t *testing.T) {
	want := "ERR game seconds must be a whole number 0 to 2^52"
	calTable(t, nil, [][2]string{
		{`err(std():fields(-1))`, want},
		{`err(std():fields(1.5))`, want},
		{`err(std():fields('x'))`, want},
		{`err(std():fields(nil))`, want},
		{`err(std():fields(0/0))`, want},
		{`err(std():fields(1/0))`, want},
	})
}

func TestSecondsRejections(t *testing.T) {
	ok := "{year=2000, month=2, day=3}"
	calTable(t, nil, [][2]string{
		{`err(std():seconds(nil))`, "ERR expected a table of year, month, day, hour, minute, second"},
		{`err(std():seconds({month=1, day=1}))`, "ERR year: must be a whole number 1970 to 1000000000000000"},
		{`err(std():seconds({year=1969, month=1, day=1}))`, "ERR year: must be a whole number 1970 to 1000000000000000"},
		{`err(std():seconds({year=1e16, month=1, day=1}))`, "ERR year: must be a whole number 1970 to 1000000000000000"},
		{`err(std():seconds({year=2000.5, month=1, day=1}))`, "ERR year: must be a whole number 1970 to 1000000000000000"},
		{`err(std():seconds({year=2000, month=0, day=1}))`, "ERR month: must be a whole number 1 to 12"},
		{`err(std():seconds({year=2000, month=13, day=1}))`, "ERR month: must be a whole number 1 to 12"},
		{`err(std():seconds({year=2000, month='a', day=1}))`, "ERR month: must be a whole number 1 to 12"},
		{`err(std():seconds({year=2000, month=4, day=31}))`, "ERR day: must be a whole number 1 to 30"},
		{`err(std():seconds({year=2000, month=4, day=0}))`, "ERR day: must be a whole number 1 to 30"},
		{`err(std():seconds({year=2000, month=4}))`, "ERR day: must be a whole number 1 to 30"},
		{`err(std():seconds({year=2000, month=2, day=3, hour=24}))`, "ERR hour: must be a whole number 0 to 23"},
		{`err(std():seconds({year=2000, month=2, day=3, hour=-1}))`, "ERR hour: must be a whole number 0 to 23"},
		{`err(std():seconds({year=2000, month=2, day=3, minute=60}))`, "ERR minute: must be a whole number 0 to 59"},
		{`err(std():seconds({year=2000, month=2, day=3, second=60}))`, "ERR second: must be a whole number 0 to 59"},
		{`err(std():seconds({year=2000, month=2, day=3, second=1.5}))`, "ERR second: must be a whole number 0 to 59"},
		{`err(std():seconds({year=4e14, month=2, day=3}))`, "ERR that date is beyond what a clock can count"},
		{`err(std():seconds(` + ok + `))`, "OK"},
	})
}

func TestCalendarCheckRejections(t *testing.T) {
	long := strings.Repeat("x", 25)
	months := func(n int) string {
		var b strings.Builder
		b.WriteString("{")
		for i := 1; i <= n; i++ {
			fmt.Fprintf(&b, ` { "m%d", 10 },`, i)
		}
		return b.String() + " }"
	}
	names := func(n int) string {
		var b strings.Builder
		b.WriteString("{")
		for i := 1; i <= n; i++ {
			fmt.Fprintf(&b, ` "n%d",`, i)
		}
		return b.String() + " }"
	}
	pairs := func(n int, num string) string {
		var b strings.Builder
		b.WriteString("{")
		for i := 1; i <= n; i++ {
			fmt.Fprintf(&b, ` { "n%d", %s },`, i, strings.ReplaceAll(num, "#", fmt.Sprint(i)))
		}
		return b.String() + " }"
	}
	m1 := `months = { { "A", 10 } }`
	cases := [][2]string{
		// shape
		{`chk(nil)`, "ERR calendar: expected a table, got nil"},
		{`chk(5)`, "ERR calendar: expected a table, got number"},
		{`chk({})`, "ERR calendar: months: needs at least 1 entry"},
		{`chk({ mnths = {} })`, "ERR calendar: unknown field 'mnths' (did you mean 'months'?)"},
		{`chk({ [1] = 5, ` + m1 + ` })`, "ERR calendar: unknown field '1'"},
		{`chk({ ` + m1 + `, epoch_yeer = 5 })`, "ERR calendar: unknown field 'epoch_yeer' (did you mean 'epoch_year'?)"},
		{`err(Calendar.check({ months = 5 }, 'mine'))`, "ERR mine: months: must be a list"},
		// epoch
		{`chk({ ` + m1 + `, epoch_year = -1 })`, "ERR calendar: epoch_year: must be a whole number 0 to 1000000000"},
		{`chk({ ` + m1 + `, epoch_year = 1000000001 })`, "ERR calendar: epoch_year: must be a whole number 0 to 1000000000"},
		{`chk({ ` + m1 + `, epoch_year = 1.5 })`, "ERR calendar: epoch_year: must be a whole number 0 to 1000000000"},
		{`chk({ ` + m1 + `, epoch_year = 0 })`, "OK"},
		{`chk({ ` + m1 + `, epoch_year = 1000000000 })`, "OK"},
		{`chk({ ` + m1 + `, week = {"a","b"}, epoch_weekday = 3 })`, "ERR calendar: epoch_weekday: must be 1 to 2 (the length of week)"},
		{`chk({ ` + m1 + `, epoch_weekday = 0 })`, "ERR calendar: epoch_weekday: must be a whole number 1 or more"},
		{`chk({ ` + m1 + `, epoch_weekday = 'x' })`, "ERR calendar: epoch_weekday: must be a whole number 1 or more"},
		// day
		{`chk({ ` + m1 + `, day = 24 })`, "ERR calendar: day: must be { hours, minutes, seconds }"},
		{`chk({ ` + m1 + `, day = {24, 60} })`, "ERR calendar: day: must be { hours, minutes, seconds }"},
		{`chk({ ` + m1 + `, day = {24, 60, 60, x = 1} })`, "ERR calendar: day: unknown field 'x'"},
		{`chk({ ` + m1 + `, day = {0, 60, 60} })`, "ERR calendar: day.hours: must be a whole number 1 to 1000"},
		{`chk({ ` + m1 + `, day = {24, 1001, 60} })`, "ERR calendar: day.minutes: must be a whole number 1 to 1000"},
		{`chk({ ` + m1 + `, day = {24, 60, 0.5} })`, "ERR calendar: day.seconds: must be a whole number 1 to 1000"},
		{`chk({ ` + m1 + `, day = {1000, 1000, 2} })`, "ERR calendar: day: at most 1000000 seconds"},
		{`chk({ ` + m1 + `, day = {1000, 1000, 1} })`, "OK"},
		// week
		{`chk({ ` + m1 + `, week = ` + names(32) + ` })`, "OK"},
		{`chk({ ` + m1 + `, week = ` + names(33) + ` })`, "ERR calendar: week: at most 32 entries"},
		{`chk({ ` + m1 + `, week = "mon" })`, "ERR calendar: week: must be a list"},
		{`chk({ ` + m1 + `, week = { a = "x" } })`, "ERR calendar: week: must be a list"},
		{`chk({ ` + m1 + `, week = { 5 } })`, "ERR calendar: week[1]: name must be 1 to 24 characters with no control characters"},
		{`chk({ ` + m1 + `, week = { "" } })`, "ERR calendar: week[1]: name must be 1 to 24 characters with no control characters"},
		{`chk({ ` + m1 + `, week = { "` + long + `" } })`, "ERR calendar: week[1]: name must be 1 to 24 characters with no control characters"},
		{`chk({ ` + m1 + `, week = { "a\nb" } })`, "ERR calendar: week[1]: name must be 1 to 24 characters with no control characters"},
		{`chk({ ` + m1 + `, week = { "` + strings.Repeat("x", 24) + `" } })`, "OK"},
		// months
		{`chk({ months = {} })`, "ERR calendar: months: needs at least 1 entry"},
		{`chk({ months = ` + months(64) + ` })`, "OK"},
		{`chk({ months = ` + months(65) + ` })`, "ERR calendar: months: at most 64 entries"},
		{`chk({ months = { "A" } })`, "ERR calendar: months[1]: must be { name, days } or { name, days, leap = n }"},
		{`chk({ months = { { "A", 10, x = 1 } } })`, "ERR calendar: months[1]: unknown field 'x'"},
		{`chk({ months = { { "A", 10, 5 } } })`, "ERR calendar: months[1]: unknown field '3'"},
		{`chk({ months = { { "", 10 } } })`, "ERR calendar: months[1]: name must be 1 to 24 characters with no control characters"},
		{`chk({ months = { { "A", 0 } } })`, "ERR calendar: months[1]: days must be a whole number 1 to 1000"},
		{`chk({ months = { { "A", 1001 } } })`, "ERR calendar: months[1]: days must be a whole number 1 to 1000"},
		{`chk({ months = { { "A", 1000 } } })`, "OK"},
		{`chk({ months = { { "A", 'x' } } })`, "ERR calendar: months[1]: days must be a whole number 1 to 1000"},
		{`chk({ months = { { "A", 10 }, { "A", 20 } } })`, "ERR calendar: months[2]: 'A' is listed twice"},
		{`chk({ months = { { "A", 10, leap = 11 } } })`, "ERR calendar: months[1]: has leap but the calendar has no leap rule"},
		{`chk({ leap = false, months = { { "A", 10, leap = 11 } } })`, "ERR calendar: months[1]: has leap but the calendar has no leap rule"},
		{`chk({ leap = { every = 4 }, months = { { "A", 10, leap = 0 } } })`, "ERR calendar: months[1]: leap must be a whole number 1 to 1000"},
		{`chk({ leap = { every = 4 }, months = { { "A", 10, leap = 1001 } } })`, "ERR calendar: months[1]: leap must be a whole number 1 to 1000"},
		{`chk({ leap = { every = 4 }, months = { { "A", 10, leap = 20 } } })`, "OK"},
		{`chk({ leap = { every = 4 }, months = { { "A", 10, leap = 21 } } })`, "ERR calendar: months: the leap extra (11 days) is more than an ordinary year"},
		{`chk({ leap = { every = 4 }, months = { { "A", 10, leap = 5 } } })`, "OK"}, // a shorter leap year is allowed
		{`chk({ leap = { every = 4 }, months = { { "A", 10 } } })`, "OK"},           // a rule with no leap month changes nothing
		// leap rule
		{`chk({ ` + m1 + `, leap = 4 })`, "ERR calendar: leap: must be { every = n, except = n, unless = n } or false"},
		{`chk({ ` + m1 + `, leap = {} })`, "ERR calendar: leap.every: must be a whole number 1 to 100000"},
		{`chk({ ` + m1 + `, leap = { every = 0 } })`, "ERR calendar: leap.every: must be a whole number 1 to 100000"},
		{`chk({ ` + m1 + `, leap = { every = 100001 } })`, "ERR calendar: leap.every: must be a whole number 1 to 100000"},
		{`chk({ ` + m1 + `, leap = { every = 4, except = 0 } })`, "ERR calendar: leap.except: must be a whole number 1 to 100000"},
		{`chk({ ` + m1 + `, leap = { every = 4, unless = 400 } })`, "ERR calendar: leap.unless: needs leap.except"},
		{`chk({ ` + m1 + `, leap = { every = 4, except = 100, unless = 0 } })`, "ERR calendar: leap.unless: must be a whole number 1 to 100000"},
		{`chk({ ` + m1 + `, leap = { every = 4, evry = 5 } })`, "ERR calendar: leap: unknown field 'evry' (did you mean 'every'?)"},
		{`chk({ ` + m1 + `, leap = { every = 99999, except = 99998 } })`, "ERR calendar: leap: the least common multiple of the numbers is over 1000000000"},
		{`chk({ ` + m1 + `, leap = { every = 99999, except = 99998, unless = 99997 } })`, "ERR calendar: leap: the least common multiple of the numbers is over 1000000000"},
		{`chk({ ` + m1 + `, leap = { every = 100000, except = 100000, unless = 100000 } })`, "OK"},
		// eras, seasons, dayparts
		{`chk({ ` + m1 + `, eras = ` + pairs(16, "#") + ` })`, "OK"},
		{`chk({ ` + m1 + `, eras = ` + pairs(17, "#") + ` })`, "ERR calendar: eras: at most 16 entries"},
		{`chk({ ` + m1 + `, eras = { "x" } })`, "ERR calendar: eras[1]: must be { name, year }"},
		{`chk({ ` + m1 + `, eras = { { "a", 5, 6 } } })`, "ERR calendar: eras[1]: unknown field '3'"},
		{`chk({ ` + m1 + `, eras = { { "", 5 } } })`, "ERR calendar: eras[1]: name must be 1 to 24 characters with no control characters"},
		{`chk({ ` + m1 + `, eras = { { "a", -1 } } })`, "ERR calendar: eras[1]: year must be a whole number 0 to 1000000000"},
		{`chk({ ` + m1 + `, eras = { { "a", 5 }, { "b", 5 } } })`, "ERR calendar: eras[2]: year must be higher than the one before"},
		{`chk({ ` + m1 + `, eras = { { "a", 5 }, { "b", 4 } } })`, "ERR calendar: eras[2]: year must be higher than the one before"},
		{`chk({ months = { { "A", 10 }, { "B", 10 } }, seasons = { { "s", 3 } } })`, "ERR calendar: seasons[1]: month must be a whole number 1 to 2"},
		{`chk({ months = { { "A", 10 }, { "B", 10 } }, seasons = { { "s", 0 } } })`, "ERR calendar: seasons[1]: month must be a whole number 1 to 2"},
		{`chk({ months = { { "A", 10 }, { "B", 10 } }, seasons = { { "s", 2 }, { "t", 1 } } })`, "ERR calendar: seasons[2]: month must be higher than the one before"},
		{`chk({ months = { { "A", 10 }, { "B", 10 } }, seasons = { { "s", 1 }, { "t", 2 } } })`, "OK"},
		{`chk({ months = ` + months(64) + `, seasons = ` + pairs(17, "#") + ` })`, "ERR calendar: seasons: at most 16 entries"},
		{`chk({ ` + m1 + `, day = {10, 1, 1}, dayparts = { { "a", 10 } } })`, "ERR calendar: dayparts[1]: hour must be a whole number 0 to 9"},
		{`chk({ ` + m1 + `, day = {10, 1, 1}, dayparts = { { "a", 0 }, { "b", 9 } } })`, "OK"},
		{`chk({ ` + m1 + `, dayparts = { { "a", 5 }, { "a", 5 } } })`, "ERR calendar: dayparts[2]: hour must be higher than the one before"},
		{`chk({ ` + m1 + `, dayparts = { { "a", 5 }, { "a", 6 } } })`, "OK"}, // names may repeat
		{`chk({ ` + m1 + `, dayparts = ` + pairs(17, "#-1") + ` })`, "ERR calendar: dayparts: at most 16 entries"},
		// moons
		{`chk({ ` + m1 + `, moons = { { "luna", 100, phases = {"full"} } } })`, "OK"},
		{`chk({ ` + m1 + `, moons = { "luna" } })`, "ERR calendar: moons[1]: must be { name, period, phases = {...} }"},
		{`chk({ ` + m1 + `, moons = { { "luna", 100, phases = {"a"}, x = 1 } } })`, "ERR calendar: moons[1]: unknown field 'x'"},
		{`chk({ ` + m1 + `, moons = { { "Luna", 100, phases = {"a"} } } })`, "ERR calendar: moons[1]: name must match ^[a-z][a-z0-9_]{0,23}$"},
		{`chk({ ` + m1 + `, moons = { { "` + long + `", 100, phases = {"a"} } } })`, "ERR calendar: moons[1]: name must match ^[a-z][a-z0-9_]{0,23}$"},
		{`chk({ ` + m1 + `, moons = { { 5, 100, phases = {"a"} } } })`, "ERR calendar: moons[1]: name must match ^[a-z][a-z0-9_]{0,23}$"},
		{`chk({ ` + m1 + `, moons = { { "a", 100, phases = {"a"} }, { "a", 100, phases = {"a"} } } })`, "ERR calendar: moons[2]: 'a' is listed twice"},
		{`chk({ ` + m1 + `, moons = { { "a", 0, phases = {"a"} } } })`, "ERR calendar: moons[1]: period must be a whole number of seconds 1 to 1000000000"},
		{`chk({ ` + m1 + `, moons = { { "a", 1e9 + 1, phases = {"a"} } } })`, "ERR calendar: moons[1]: period must be a whole number of seconds 1 to 1000000000"},
		{`chk({ ` + m1 + `, moons = { { "a", 100 } } })`, "ERR calendar: moons[1].phases: needs at least 1 entry"},
		{`chk({ ` + m1 + `, moons = { { "a", 100, phases = {} } } })`, "ERR calendar: moons[1].phases: needs at least 1 entry"},
		{`chk({ ` + m1 + `, moons = { { "a", 100, phases = ` + names(17) + ` } } })`, "ERR calendar: moons[1].phases: at most 16 entries"},
		{`chk({ ` + m1 + `, moons = { { "a", 100, phases = { "" } } } })`, "ERR calendar: moons[1].phases[1]: name must be 1 to 24 characters with no control characters"},
		{`chk({ ` + m1 + `, moons = { { "a", 100, phases = {"a"}, shift = 1.5 } } })`, "ERR calendar: moons[1]: shift must be a whole number -1000000000 to 1000000000"},
		{`chk({ ` + m1 + `, moons = { { "a", 100, phases = {"a"}, shift = -5 } } })`, "OK"},
		{`chk({ ` + m1 + `, moons = { { "m1", 1, phases = {"a"} }, { "m2", 1, phases = {"a"} }, { "m3", 1, phases = {"a"} }, { "m4", 1, phases = {"a"} }, { "m5", 1, phases = {"a"} }, { "m6", 1, phases = {"a"} }, { "m7", 1, phases = {"a"} }, { "m8", 1, phases = {"a"} }, { "m9", 1, phases = {"a"} } } })`, "ERR calendar: moons: at most 8 entries"},
		// extra and fields
		{`chk({ ` + m1 + `, extra = { "holy_day" } })`, "OK"},
		{`chk({ ` + m1 + `, extra = { "year" } })`, "ERR calendar: extra[1]: 'year' is a built-in field"},
		{`chk({ ` + m1 + `, extra = { "a", "a" } })`, "ERR calendar: extra[2]: 'a' is listed twice"},
		{`chk({ ` + m1 + `, extra = { "A" } })`, "ERR calendar: extra[1]: must match ^[a-z][a-z_]{0,23}$"},
		{`chk({ ` + m1 + `, extra = { "a1" } })`, "ERR calendar: extra[1]: must match ^[a-z][a-z_]{0,23}$"},
		{`chk({ ` + m1 + `, extra = { 5 } })`, "ERR calendar: extra[1]: must match ^[a-z][a-z_]{0,23}$"},
		{`chk({ ` + m1 + `, extra = { "` + long + `" } })`, "ERR calendar: extra[1]: must match ^[a-z][a-z_]{0,23}$"},
		{`chk({ ` + m1 + `, extra = { "a","b","c","d","e","f","g","h","i" } })`, "ERR calendar: extra: at most 8 entries"},
		{`chk({ ` + m1 + `, fields = function() end })`, "ERR calendar: fields: only a calendar in game/calendars/ may have a hook"},
		{`chk({ ` + m1 + `, fields = function() end }, { game = true })`, "OK"},
		{`chk({ ` + m1 + `, fields = 5 }, { game = true })`, "ERR calendar: fields: must be a function"},
		// add and remove shapes
		{`chk({ ` + m1 + `, add = 5 })`, "ERR calendar: add: must be a table of lists"},
		{`chk({ ` + m1 + `, remove = 5 })`, "ERR calendar: remove: must be a table of lists"},
		{`chk({ ` + m1 + `, add = { mnths = {} } })`, "ERR calendar: add: unknown field 'mnths' (did you mean 'months'?)"},
		{`chk({ ` + m1 + `, remove = { years = {} } })`, "ERR calendar: remove: unknown field 'years'"},
		{`chk({ ` + m1 + `, add = { months = 5 } })`, "ERR calendar: add.months: must be a list"},
		{`chk({ ` + m1 + `, remove = { months = 5 } })`, "ERR calendar: remove.months: must be a list of names"},
	}
	calTable(t, nil, cases)
}

func TestCalendarComposition(t *testing.T) {
	files := map[string]string{
		"game/calendars/far.lua":        `return { base = "standard", epoch_year = 1, months = { { "First", 120 }, { "Second", 120 } }, leap = false, seasons = { { "thaw", 1 } } }`,
		"game/calendars/far2.lua":       `return { base = "far", add = { months = { { "Third", 100 } } } }`,
		"game/calendars/c1.lua":         `return { base = "c2" }`,
		"game/calendars/c2.lua":         `return { base = "c3" }`,
		"game/calendars/c3.lua":         `return { base = "c4" }`,
		"game/calendars/c4.lua":         `return { base = "c5" }`,
		"game/calendars/c5.lua":         `return { base = "simple" }`,
		"game/calendars/d3.lua":         `return { base = "d4" }`,
		"game/calendars/d4.lua":         `return { base = "simple" }`,
		"game/calendars/d2.lua":         `return { base = "d3" }`,
		"game/calendars/d1.lua":         `return { base = "d2" }`,
		"game/calendars/loop_a.lua":     `return { base = "loop_b" }`,
		"game/calendars/loop_b.lua":     `return { base = "loop_a" }`,
		"game/calendars/self.lua":       `return { base = "self" }`,
		"game/calendars/hooked.lua":     `return { base = "simple", extra = { "holy" }, fields = function(f) return { holy = "day " .. f.day, bogus = "x", holy2 = 5 } end }`,
		"game/calendars/hookfail.lua":   `return { base = "simple", extra = { "holy" }, fields = function(f) error("boom") end }`,
		"game/calendars/hookbad.lua":    `return { base = "simple", extra = { "holy" }, fields = function(f) return 5 end }`,
		"game/calendars/inherit.lua":    `return { base = "hooked", extra = { "holy" } }`,
		"game/calendars/brokenfile.lua": `return { base = `,
		"game/calendars/notatable.lua":  `return 5`,
	}
	f := func(name string) string { return `Calendar.load("` + name + `")` }
	calTable(t, files, [][2]string{
		// a base, replaced keys and the whole result is checked
		{`(function() local c = assert(` + f("far") + `); return #c.months .. '|' .. c.len .. '|' .. tostring(c.any_leap) .. '|' .. c.epoch_year end)()`, "2|240|false|1"},
		{`ymd(assert(` + f("far") + `):fields(0))`, "1-01-01 Thursday 00:00:00"},
		{`ymd(assert(` + f("far") + `):fields(240*86400))`, "2-01-01 Saturday 00:00:00"}, // a long year, and no leap day
		{`(function() local c = assert(` + f("far") + `); return c:fields(121*86400).season .. '|' .. c:fields(121*86400).month_name end)()`, "thaw|Second"},
		// add
		{`(function() local c = assert(` + f("far2") + `); return #c.months .. '|' .. c.months[3].name .. '|' .. c.len end)()`, "3|Third|340"},
		{`err(` + f("far2") + `)`, "OK"},
		// remove
		{`(function() local c = assert(Calendar.check({ base = "standard", remove = { months = { "December", "November", "February" } }, leap = false, seasons = { { "x", 3 } } })); return #c.months end)()`, "9"},
		{`(function() local c = assert(Calendar.check({ base = "simple", remove = { week = { "Sunday" } } })); return #c.week end)()`, "6"},
		{`(function() local c = assert(Calendar.check({ base = "standard", remove = { dayparts = { "night" } } })); return #c.dayparts end)()`, "4"}, // every entry of that name
		{`chk({ base = "simple", remove = { months = { "Frist" } } })`, "ERR calendar: remove.months[1]: no 'Frist' to remove (did you mean 'First'?)"},
		{`chk({ base = "simple", remove = { months = { "Nothing-near" } } })`, "ERR calendar: remove.months[1]: no 'Nothing-near' to remove"},
		{`chk({ base = "simple", remove = { months = { 5 } } })`, "ERR calendar: remove.months[1]: no '5' to remove"},
		{`chk({ base = "simple", remove = { moons = { "x" } } })`, "ERR calendar: remove.moons[1]: no 'x' to remove"},
		{`chk({ months = { { "A", 1 } }, add = { moons = { { "m", 5, phases = { "a" } } } } })`, "OK"},
		// the ordering rule holds after add
		{`chk({ base = "simple", add = { seasons = { { "x", 5 } } } })`, "OK"},
		{`chk({ base = "simple", seasons = { { "x", 5 } }, add = { seasons = { { "y", 4 } } } })`, "ERR calendar: seasons[2]: month must be higher than the one before"},
		{`chk({ base = "simple", seasons = { { "x", 12 } }, remove = { months = { "Twelfth" } } })`, "ERR calendar: seasons[1]: month must be a whole number 1 to 11"},
		// the base chain
		{`err(` + f("c5") + `)`, "OK"}, // c5 -> simple: two
		{`err(` + f("c1") + `)`, "ERR calendar 'c1': base 'c2': base 'c3': base 'c4': base 'c5': base chain is longer than 4 calendars"},
		{`err(` + f("d1") + `)`, "ERR calendar 'd1': base 'd2': base 'd3': base 'd4': base 'simple': base chain is longer than 4 calendars"}, // five calendars
		{`err(` + f("d2") + `)`, "OK"}, // four: the longest allowed
		{`err(` + f("loop_a") + `)`, "ERR calendar 'loop_a': base 'loop_b': base chain loops back to 'loop_a'"},
		{`err(` + f("self") + `)`, "ERR calendar 'self': base chain loops back to 'self'"},
		{`chk({ base = "nope" })`, "ERR calendar: base: unknown calendar 'nope'"},
		{`chk({ base = "standar" })`, "ERR calendar: base: unknown calendar 'standar' (did you mean 'standard'?)"},
		{`chk({ base = 5 })`, "ERR calendar: base: bad calendar name (a-z, 0-9 and _, at most 32)"},
		{`chk({ base = "../x" })`, "ERR calendar: base: bad calendar name (a-z, 0-9 and _, at most 32)"},
		{`chk({ base = "` + strings.Repeat("a", 33) + `" })`, "ERR calendar: base: bad calendar name (a-z, 0-9 and _, at most 32)"},
		{`chk({ base = "brokenfile" }):sub(1, 55)`, "ERR calendar: base: calendar 'brokenfile' is broken: lo"},
		{`chk({ base = "notatable" }):sub(1, 56)`, "ERR calendar: base: calendar 'notatable' is broken: lode"},
		// load
		{`err(Calendar.load("nope"))`, "ERR calendar: unknown calendar 'nope'"},
		{`err(Calendar.load("Bad"))`, "ERR calendar: bad calendar name (a-z, 0-9 and _, at most 32)"},
		{`err(Calendar.load(nil))`, "ERR calendar: bad calendar name (a-z, 0-9 and _, at most 32)"},
		{`err(Calendar.load("notatable")):sub(1, 48)`, "ERR calendar: calendar 'notatable' is broken: lo"},
		{`err(Calendar.load("simple"))`, "OK"},
	})
}

// A raise inside a calendar file or a hook never escapes, and the message names the problem.
func TestCalendarFileFailures(t *testing.T) {
	files := map[string]string{
		"game/calendars/brokenfile.lua": `return { base = `,
		"game/calendars/hookfail.lua":   `return { base = "simple", extra = { "holy" }, fields = function(f) error("boom") end }`,
	}
	got := calEval(t, files, []string{`err(Calendar.load("brokenfile"))`, `err(Calendar.load("hookfail"))`})
	if !strings.HasPrefix(got[0], "ERR calendar: calendar 'brokenfile' is broken") && !strings.HasPrefix(got[0], "ERR calendar: unknown calendar") {
		t.Errorf("broken file: %q", got[0])
	}
	if got[1] != "OK" {
		t.Errorf("a hook that raises only when it runs: %q", got[1])
	}
}

func TestFieldsHook(t *testing.T) {
	files := map[string]string{
		"game/calendars/hooked.lua":   `return { base = "simple", extra = { "holy" }, fields = function(f) return { holy = "day " .. f.day, bogus = "x", other = 5 } end }`,
		"game/calendars/hookfail.lua": `return { base = "simple", extra = { "holy" }, fields = function(f) error("boom") end }`,
		"game/calendars/hookbad.lua":  `return { base = "simple", extra = { "holy" }, fields = function(f) return 5 end }`,
		"game/calendars/hooklong.lua": `return { base = "simple", extra = { "holy" }, fields = function(f) return { holy = string.rep("x", 65) } end }`,
		"game/calendars/hookmut.lua":  `return { base = "simple", extra = { "holy" }, fields = function(f) f.year = 99; f.moon.x = "y"; return { holy = "ok" } end }`,
		"game/calendars/inherit.lua":  `return { base = "hooked" }`,
	}
	ex := func(name string) string {
		return `(function() local c = assert(Calendar.load("` + name + `")); local f = c:fields(0); local e = c:extras(f); local n = 0; for _ in pairs(e) do n = n + 1 end; return tostring(e.holy) .. '|' .. n .. '|' .. f.year .. '|' .. tostring(f.moon.x) end)()`
	}
	calTable(t, files, [][2]string{
		{ex("hooked"), "day 1|1|1|nil"},  // unlisted and non-string names are dropped
		{ex("hookfail"), "nil|0|1|nil"},  // a raise is logged and changes nothing
		{ex("hookbad"), "nil|0|1|nil"},   // not a table
		{ex("hooklong"), "nil|0|1|nil"},  // over 64 characters
		{ex("hookmut"), "ok|1|1|nil"},    // the hook gets a copy
		{ex("inherit"), "day 1|1|1|nil"}, // a hook is inherited from a game base
		{`#assert(Calendar.load("simple")).extra .. '|' .. tostring(next(assert(Calendar.load("simple")):extras({ moon = {} })))`, "0|nil"},
	})
}

func TestMoonsErasAndFields(t *testing.T) {
	spec := `{ base = "simple", eras = { { "Old", 0 }, { "New", 5 } }, moons = {
	  { "luna", 1000, phases = { "new", "half", "full", "half again" } },
	  { "shifted", 100, phases = { "a", "b" }, shift = 50 },
	  { "one", 7, phases = { "only" } } } }`
	c := `assert(Calendar.check(` + spec + `))`
	moon := func(name string, s int) string {
		return fmt.Sprintf("%s:fields(%d).moon.%s", c, s, name)
	}
	calTable(t, nil, [][2]string{
		{moon("luna", 0), "new"}, {moon("luna", 249), "new"}, {moon("luna", 250), "half"}, {moon("luna", 500), "full"},
		{moon("luna", 999), "half again"}, {moon("luna", 1000), "new"}, {moon("luna", 123456789), "half again"},
		{moon("shifted", 50), "a"}, {moon("shifted", 99), "a"}, {moon("shifted", 100), "b"}, {moon("shifted", 149), "b"},
		{moon("shifted", 150), "a"},
		{moon("shifted", 0), "b"}, // before the shift: (0 - 50) mod 100 = 50
		{moon("one", 12345), "only"},
		// eras: the last era that has started, counted from its own first year
		{c + `:fields(0).era .. '|' .. ` + c + `:fields(0).era_year`, "Old|2"},
		{c + `:fields(4*360*86400).era .. '|' .. ` + c + `:fields(4*360*86400).era_year`, "New|1"}, // four years after year 1 is year 5, the first of "New"
		{`Calendar.check({ base = "simple", epoch_year = 3, eras = { { "Late", 10 } } }):fields(0).era .. '|' .. Calendar.check({ base = "simple", epoch_year = 3, eras = { { "Late", 10 } } }):fields(0).era_year`, "|3"},
	})
}

// The accuracy of the dayparts and seasons wrap: before the first one, the last one applies.
func TestDaypartAndSeasonWrap(t *testing.T) {
	c := `assert(Calendar.check({ base = "simple", dayparts = { { "day", 6 }, { "dusk", 18 } }, seasons = { { "wet", 4 }, { "dry", 9 } } }))`
	calTable(t, nil, [][2]string{
		{c + `:fields(0).daypart`, "dusk"},
		{c + `:fields(5*3600).daypart`, "dusk"},
		{c + `:fields(6*3600).daypart`, "day"},
		{c + `:fields(18*3600).daypart`, "dusk"},
		{c + `:fields(23*3600).daypart`, "dusk"},
		{c + `:fields(0).season`, "dry"},          // month 1: before the first, the last
		{c + `:fields(2*30*86400).season`, "dry"}, // month 4 is "wet"... month index 4 starts at 90 days
		{c + `:fields(4*30*86400).season`, "wet"}, // month 5
		{c + `:fields(9*30*86400).season`, "dry"}, // month 10
		{`assert(Calendar.check({ base = "simple", seasons = {}, dayparts = {} })):fields(0).season .. '|'`, "|"},
	})
}

// Odd but valid shapes: no week, one-second days, one month, a leap rule with a bare `every`.
func TestOddCalendars(t *testing.T) {
	calTable(t, nil, [][2]string{
		{`(function() local c = assert(Calendar.check({ months = { { "Only", 1 } }, day = { 1, 1, 1 } })); local f = c:fields(5); return f.year .. '|' .. f.month .. '|' .. f.day .. '|' .. f.weekday .. '|' .. f.weekday_name .. '|' .. f.hour .. f.minute .. f.second end)()`, "6|1|1|0||000"},
		{`(function() local c = assert(Calendar.check({ months = { { "Only", 1 } }, day = { 1, 1, 1 } })); return c:seconds({ year = 1000, month = 1, day = 1 }) end)()`, "999"},
		{`(function() local c = assert(Calendar.check({ months = { { "A", 3, leap = 4 } }, leap = { every = 2 }, epoch_year = 0 })); return c:fields(3*86400).year .. '|' .. c:fields(7*86400).year .. '|' .. c:fields(7*86400-1).day end)()`, "0|2|3"}, // year 0 leap (4 days), year 1 (3), year 2 leap
		{`(function() local c = assert(Calendar.check({ months = { { "A", 3 } }, day = { 2, 2, 2 }, week = { "x" } })); local f = c:fields(7); return f.hour .. f.minute .. f.second end)()`, "111"},
		{`assert(Calendar.check({ months = { { "A", 3 } }, week = { "x", "y" }, epoch_weekday = 2 })):fields(0).weekday_name`, "y"},
		{`assert(Calendar.check({ months = { { "A", 3 } }, week = { "x", "y" }, epoch_weekday = 2 })):fields(86400).weekday_name`, "x"},
		{`assert(Calendar.check({ months = { { "A", 3 } }, __index = {} })) ~= nil`, "true"}, // the driver adds __index to a file's table
	})
}

func TestCheckNeverRaisesOnHostileInput(t *testing.T) {
	cases := []string{
		`Calendar.check(nil)`, `Calendar.check(true)`, `Calendar.check(function() end)`, `Calendar.check({ months = { { "A", 0/0 } } })`,
		`Calendar.check({ months = { { "A", 1/0 } } })`, `Calendar.check({ months = { { {}, 1 } } })`, `Calendar.check({ months = { { "A", {} } } })`,
		`Calendar.check({ months = { [2] = { "A", 1 } } })`, `Calendar.check({ months = { { "A", 1 } }, week = { [1.5] = "x" } })`,
		`Calendar.check({ months = { { "A", 1 } }, leap = { every = 0/0 } })`, `Calendar.check({ months = { { "A", 1 } }, day = { 0/0, 1, 1 } })`,
		`Calendar.check({ months = { { "A", 1 } }, epoch_year = 1/0 })`, `Calendar.check({ months = { { "A", 1 } }, add = { months = { 5 } } })`,
		`Calendar.check({ months = { { "A", 1 } }, remove = { months = { {} } } })`, `Calendar.check({ [{}] = 1 })`,
		`Calendar.check({ months = { { "A", 1 } }, eras = { { "a", "b" } } })`, `Calendar.check({ months = { { "A", 1 } }, seasons = "x" })`,
		`Calendar.check({ months = { { "A", 1 } }, extra = "x" })`, `Calendar.check({ months = { { "A", 1 } }, moons = { { "a", 1, phases = "x" } } })`,
		`Calendar.check({ months = { { "A", 1 } }, moons = { { "a", 1, phases = { {} } } } })`, `Calendar.load({})`, `Calendar.load("a/b")`,
	}
	for i, got := range calEval(t, nil, wrapNoRaise(cases)) {
		if strings.HasPrefix(got, "RAISED") {
			t.Errorf("%s: %s", cases[i], got)
		}
	}
}

func wrapNoRaise(cases []string) []string {
	out := make([]string, len(cases))
	for i, c := range cases {
		out[i] = "(function() local a, b = " + c + "; return tostring(a ~= nil) .. ' ' .. tostring(b) end)()"
	}
	return out
}

// A game file with the name of a shipped calendar is refused, for the file and for a base.
func TestGameCannotShadowShippedCalendar(t *testing.T) {
	files := map[string]string{"game/calendars/standard.lua": `return { months = { { "A", 1 } } }`}
	want := "ERR calendar: calendar 'standard' is in both lode/ and game/ (a game cannot shadow Lode)"
	calTable(t, files, [][2]string{
		{`err(Calendar.load("standard"))`, want},
		{`chk({ base = "standard" })`, "ERR calendar: base: calendar 'standard' is in both lode/ and game/ (a game cannot shadow Lode)"},
		{`err(Calendar.load("simple"))`, "OK"},
	})
}

// The model is checked against Go's own calendar first, so a mistake in it cannot hide one in Lua.
func TestModelMatchesGoTime(t *testing.T) {
	m := standardModel(1970)
	r := rand.New(rand.NewSource(3))
	for range 2000 {
		s := r.Int63n(1 << 33)
		f, u := m.fields(s), time.Unix(s, 0).UTC()
		if int(f.year) != u.Year() || int(f.month) != int(u.Month()) || int(f.day) != u.Day() || int(f.hour) != u.Hour() ||
			int(f.minute) != u.Minute() || int(f.second) != u.Second() || int(f.weekday) != (int(u.Weekday())+6)%7+1 {
			t.Fatalf("second %d: model %+v, Go %v", s, f, u)
		}
		if m.toSeconds(f) != s {
			t.Fatalf("second %d: model round trip gave %d", s, m.toSeconds(f))
		}
	}
}
