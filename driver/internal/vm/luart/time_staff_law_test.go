package luart

import (
	"cmp"
	"fmt"
	"regexp"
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

// The staff command /time (doc/lib/calendar.md, "Staff commands" and "The clock"), at two levels.
// Both keep one model, written here from the doc with Go's time package as the calendar and a
// naive 12 x 30 day loop for the "simple" calendar (so it shares no logic with the Lua):
//
//	TimeCommandParseLaw  the unit: what /time set, pause and resume do with any argument text. Date
//	                     pieces at their boundaries (leap days, the epoch, the 2^52 second limit,
//	                     digit counts, month names in any case), hostile strings (markup, ESC,
//	                     very long), unknown and odd clock names. A bad line is one plain message
//	                     with markup escaped, never a Lua error, and changes no clock, no saved
//	                     record, no save and no audit line.
//	TimeStaffLaw         the same through the real accounts and master: a cast with one character
//	                     per role (the shipped roles, then a game's own role table, one per run)
//	                     typing /time, set, pause and resume on the real Input; promotions by the
//	                     site owner, characters walking between a room on each clock, the
//	                     wall clock moving, server restarts. Each action compares exactly what
//	                     the actor and everyone else was sent, the permission matrix, the saved
//	                     document, the metrics and the audit log, and players' time and date
//	                     verbs show the staff-set time.

const tsMax = 1 << 52

var tsStdMonths = []string{"January", "February", "March", "April", "May", "June", "July", "August",
	"September", "October", "November", "December"}
var tsSimpleMonths = []string{"First", "Second", "Third", "Fourth", "Fifth", "Sixth", "Seventh", "Eighth",
	"Ninth", "Tenth", "Eleventh", "Twelfth"}
var tsSimpleWeek = []string{"Monday", "Tuesday", "Wednesday", "Thursday", "Friday", "Saturday", "Sunday"}

// tsClock is one clock of the model: the anchor, as the doc's "Clocks" section says.
type tsClock struct {
	name, cal  string
	simple     bool
	rate       int64
	real, game int64 // anchor_real, anchor_game
	paused     bool
	ceil       string // accuracy_max; empty is the finest level (exact)
}

type tsModel struct {
	now    int64
	clocks map[string]*tsClock
	cnt    map[string]float64 // metrics
}

func newTsModel(now time.Time) *tsModel {
	m := &tsModel{now: now.Unix(), clocks: map[string]*tsClock{}, cnt: map[string]float64{}}
	for _, c := range []*tsClock{
		{name: "earth", cal: "standard", rate: 1},
		{name: "far", cal: "simple", simple: true, rate: 24},
		{name: "main", cal: "standard", rate: 1}, // the clock that always exists
	} {
		m.clocks[c.name] = c
	}
	return m
}

func (m *tsModel) names() []string {
	var n []string
	for k := range m.clocks {
		n = append(n, k)
	}
	sort.Strings(n)
	return n
}

// at is the game second now: the anchor plus the real seconds since it times the rate, held at 2^52.
func (m *tsModel) at(c *tsClock) int64 {
	g := c.game
	if !c.paused {
		g += max(0, m.now-c.real) * c.rate
	}
	return min(g, tsMax)
}

type tsFields struct {
	y, mo, d, h, mi, s int64
	month, weekday     string
}

func (c *tsClock) fields(g int64) tsFields {
	if !c.simple {
		t := time.Unix(g, 0).UTC()
		return tsFields{int64(t.Year()), int64(t.Month()), int64(t.Day()), int64(t.Hour()), int64(t.Minute()), int64(t.Second()),
			t.Month().String(), t.Weekday().String()}
	}
	days, rem := g/86400, g%86400
	mo := (days%360)/30 + 1
	return tsFields{1 + days/360, mo, days%30 + 1, rem / 3600, rem % 3600 / 60, rem % 60,
		tsSimpleMonths[mo-1], tsSimpleWeek[days%7]}
}

func (f tsFields) plain() string {
	return fmt.Sprintf("%d-%d-%d %d:%d:%d", f.y, f.mo, f.d, f.h, f.mi, f.s)
}

func (m *tsModel) plain(name string) string {
	c := m.clocks[name]
	return c.fields(m.at(c)).plain()
}

// The grammar of the date and time (calendar.md, "Staff commands"), as regular expressions.
var (
	tsDateRE  = regexp.MustCompile(`(?s)^(\d+)-([^-\s]+)-(\d+)\s*(.*)$`)
	tsTime3RE = regexp.MustCompile(`(?s)^(\d+):(\d+):(\d+)$`)
	tsTime2RE = regexp.MustCompile(`(?s)^(\d+):(\d+)$`)
	tsDigitRE = regexp.MustCompile(`^\d+$`)
	tsArgsRE  = regexp.MustCompile(`(?s)^(\S+)\s*(.*)$`)
)

func tsLeap(y int64) bool { return y%4 == 0 && (y%100 != 0 || y%400 == 0) }

func (c *tsClock) monthDays(y, mo int64) int64 {
	if c.simple {
		return 30
	}
	switch mo {
	case 2:
		if tsLeap(y) {
			return 29
		}
		return 28
	case 4, 6, 9, 11:
		return 30
	}
	return 31
}

// parse gives the game second of a date text and a class: ok, date (the shape is wrong), month
// (no such month name), time (the shape of the clock time is wrong), invalid (a part is out of
// range) or beyond (the second is over 2^52).
func (c *tsClock) parse(text string) (int64, string) {
	g := tsDateRE.FindStringSubmatch(text)
	if g == nil || len(g[1]) > 16 || len(g[3]) > 16 {
		return 0, "date"
	}
	y, _ := strconv.ParseInt(g[1], 10, 64)
	d, _ := strconv.ParseInt(g[3], 10, 64)
	var mo int64
	if tsDigitRE.MatchString(g[2]) && len(g[2]) <= 16 {
		mo, _ = strconv.ParseInt(g[2], 10, 64)
	} else {
		names := tsStdMonths
		if c.simple {
			names = tsSimpleMonths
		}
		i := slices.IndexFunc(names, func(n string) bool { return strings.EqualFold(n, g[2]) })
		if i < 0 {
			return 0, "month"
		}
		mo = int64(i + 1)
	}
	var h, mi, s int64
	if g[4] != "" {
		t := tsTime3RE.FindStringSubmatch(g[4])
		if t == nil {
			t = tsTime2RE.FindStringSubmatch(g[4])
		}
		if t == nil || len(t[1]) > 9 || len(t[2]) > 9 || (len(t) > 3 && len(t[3]) > 9) {
			return 0, "time"
		}
		h, _ = strconv.ParseInt(t[1], 10, 64)
		mi, _ = strconv.ParseInt(t[2], 10, 64)
		if len(t) > 3 {
			s, _ = strconv.ParseInt(t[3], 10, 64)
		}
	}
	first := int64(1970)
	if c.simple {
		first = 1
	}
	if y < first || y > 1e15 || mo < 1 || mo > 12 || d < 1 || d > c.monthDays(y, mo) || h > 23 || mi > 59 || s > 59 {
		return 0, "invalid"
	}
	var secs int64
	if c.simple {
		if y > 1e10 {
			return 0, "beyond"
		}
		secs = (((y-1)*360+(mo-1)*30+d-1)*86400 + h*3600 + mi*60 + s)
	} else {
		if y > 3e8 {
			return 0, "beyond"
		}
		secs = time.Date(int(y), time.Month(mo), int(d), int(h), int(mi), int(s), 0, time.UTC).Unix()
	}
	if secs > tsMax {
		return 0, "beyond"
	}
	return secs, "ok"
}

var tsMsg = map[string]string{
	"date":    "Give the date as",
	"month":   "There is no month '",
	"time":    "Give the time as",
	"invalid": "That date is not valid on this calendar: ",
	"beyond":  "beyond what a clock can count",
	"noclock": "There is no clock '",
	"usage":   "Usage: /time",
}

// change models "/time <sub> <args>" typed by someone with build and time.set: it applies the
// change to the model and gives the class of the answer ("done" or a tsMsg key or "paused"...).
func (m *tsModel) change(sub, args string) string {
	g := tsArgsRE.FindStringSubmatch(args)
	if g == nil {
		return "usage"
	}
	name, text := g[1], g[2]
	c := m.clocks[name]
	refuse := func(class string) string { m.cnt["time_changes/refused"]++; return class }
	switch sub {
	case "set":
		if text == "" {
			return "usage"
		}
		if c == nil {
			return refuse("noclock")
		}
		secs, class := c.parse(text)
		if class != "ok" {
			return refuse(class)
		}
		c.real, c.game = m.now, secs
		m.cnt["time_changes/set"]++
		return "done"
	case "pause":
		if c == nil {
			return refuse("noclock")
		}
		if c.paused {
			return refuse("already")
		}
		c.game, c.real, c.paused = min(tsMax, c.game+max(0, m.now-c.real)*c.rate), m.now, true
		m.cnt["time_changes/pause"]++
		return "done"
	}
	if c == nil {
		return refuse("noclock")
	}
	if !c.paused {
		return refuse("notpaused")
	}
	c.real, c.paused = m.now, false
	m.cnt["time_changes/resume"]++
	return "done"
}

var tsMsg2 = map[string]string{"already": "That clock is already paused.", "notpaused": "That clock is not paused."}

// tsCheckAnswer compares the text a client was sent to the class the model gave.
func tsCheckAnswer(sub, args, class, out string) string {
	got := strings.TrimRight(out, "\n")
	if strings.Count(out, "\n") != 1 {
		return fmt.Sprintf("/time %s %q: want one line, got %q", sub, args, out)
	}
	for _, bad := range []string{"attempt to", "stack traceback", ".lua:"} {
		if strings.Contains(out, bad) {
			return fmt.Sprintf("/time %s %q: %q in %q", sub, args, bad, out)
		}
	}
	// every { a player could type must come back doubled
	if strings.Contains(strings.ReplaceAll(out, "{{", ""), "{") {
		return fmt.Sprintf("/time %s %q: markup not escaped in %q", sub, args, out)
	}
	var want string
	switch class {
	case "done":
		g := tsArgsRE.FindStringSubmatch(args)
		if got != "Done: "+sub+" "+g[1]+"." {
			return fmt.Sprintf("/time %s %q: got %q", sub, args, got)
		}
		return ""
	case "already", "notpaused":
		want = tsMsg2[class]
	default:
		want = tsMsg[class]
	}
	if !strings.Contains(got, want) {
		return fmt.Sprintf("/time %s %q: got %q, want %q (class %s)", sub, args, got, want, class)
	}
	if strings.HasPrefix(got, "Done") || (class != "beyond" && strings.Contains(got, "beyond what a clock")) {
		return fmt.Sprintf("/time %s %q: wrong message %q for class %s", sub, args, got, class)
	}
	return ""
}

// The pools. They are written to reach every class, so most runs do not stop at the first check.
var tsYearsEarth, tsYearsFar = tsBoundaryYears()

func tsBoundaryYears() ([]string, []string) {
	// the last earth year that starts at or before 2^52 seconds, by bisection on Go's own calendar
	lo, hi := 1970, 300_000_000
	for lo < hi-1 {
		mid := (lo + hi) / 2
		if time.Date(mid, 1, 1, 0, 0, 0, 0, time.UTC).Unix() <= tsMax {
			lo = mid
		} else {
			hi = mid
		}
	}
	far := int(tsMax/(360*86400)) + 1
	f := func(v ...int) []string {
		var o []string
		for _, i := range v {
			o = append(o, strconv.Itoa(i))
		}
		return o
	}
	return f(lo-1, lo, lo+1), f(far-1, far, far+1)
}

var tsYears = append(append([]string{"2030", "2030", "2030", "2024", "2024", "2023", "2000", "2100", "1970", "1970", "1971", "1969", "1", "1",
	"0", "12", "55", "1000", "9999", "99999", "999999999999999", "1000000000000000", "1000000000000001",
	"10000000000000000", "99999999999999999", "0000002030", "400000000", "100000000000"}, tsYearsEarth...), tsYearsFar...)

var tsLimitYears = append(append(append([]string{}, tsYearsEarth...), tsYearsFar...), "400000000", "100000000000", "999999999999999", "1000000000000000")

var tsMonths = []string{"3", "3", "3", "2", "2", "1", "12", "12", "13", "0", "00", "02", "march", "March", "MARCH", "january", "February",
	"feb", "first", "Second", "TWELFTH", "twelfth", "Eighth", "Sept", "x{b}", "{red}", "\x1b[31m", "0000000000000012",
	"00000000000000012", "1e1", "_", "ä", "march_", "%s"}

var tsDays = []string{"5", "5", "5", "1", "28", "29", "29", "30", "30", "31", "32", "0", "00", "15", "07", "99",
	"9999999999999999", "99999999999999999"}

var tsTimes = []string{"", "", "", " 06:30", " 06:30", " 06:30:15", " 23:59:59", " 00:00", " 12:00:00", " 24:00", " 12:60", " 12:00:60",
	" 6", " 6:30:", " :30", " 6:3:4:5", " junk", "  06:30  ", " 9:5", " 1234567890:00", " 0000000009:05", " 06:30:15 ", "06:30",
	" 06:30 extra", "  "}

var tsNames = []string{"earth", "earth", "far", "far", "main", "Earth", "FAR", "eart", "fra", "mian", "", "nowhere", "ear{th", "ear<b>th",
	"{red}", "\x01", "\x1bx", strings.Repeat("x", 500), "earth;", "%s", "__index", "ä"}

var tsGoodNames = append(tsNames, "earth", "earth", "earth", "earth", "far", "far", "far", "far", "main", "main", "earth", "far")

var tsRaw = []string{"", " ", "-", "--", "---", "1-1", "2030-3", "2030-3-", "-3-5", "a-b-c", "2030-3-5-1", "2030 - 3 - 5", "{red}2030-3-5",
	"2030-{red}-5", "2030-ear<b>th-5", "2030-\x1b[31m-5", "2030-%s-5", "2030-3-5 %d", strings.Repeat("9", 500), "2030-" + strings.Repeat("x", 500) + "-5",
	"２０３０-3-5", "2030-märz-5", "2030-3-5 6:30 extra", "2030-3-5\t6:30", "2030-3-5 06:30\x01", "2030-3-5 {b}", "{{2030-3-5}}", "-2030-3-5"}

var tsFrags = []string{"2030", "-", "-", "3", "5", ":", " ", "06", "30", "x", "{", "}", "%", "\x1b", "é", "99999999999999999", "0", "march", "1970", "12"}

var tsSubs = []string{"set", "set", "SET", "Set", "pause", "resume"}

// tsLine is the text after "/time ": the parts are glued with single spaces, empty parts dropped,
// as a person would type it.
func tsLine(parts ...string) string {
	var o []string
	for _, p := range parts {
		if p != "" {
			o = append(o, p)
		}
	}
	return strings.Join(o, " ")
}

const tsClocksFile = `return { default = "earth", worlds = { outer = "far" }, clocks = { earth = {}, far = { calendar = "simple", rate = 24 } } }`

func tsRoomFiles() map[string]string {
	return map[string]string{
		"game/config/clocks.lua":      tsClocksFile,
		"game/config/world.lua":       `return { start = "game/domains/town/sq" }`,
		"game/domains/town/sq.lua":    `return room { name = "Town square", desc = "d", exits = { ridge = "/game/domains/ridge/top" } }`,
		"game/domains/ridge/area.lua": `return area { world = "outer" }`,
		"game/domains/ridge/top.lua":  `return room { name = "Ridge top", desc = "d", exits = { town = "/game/domains/town/sq" } }`,
	}
}

// checkClocks compares every clock now and its saved record with the model.
func tsCheckClocks(h *timeHost, m *tsModel) string {
	for _, n := range m.names() {
		c := m.clocks[n]
		if got, want := h.date(n), m.plain(n); got != want {
			return fmt.Sprintf("clock %s is %s, model %s", n, got, want)
		}
		rec := h.record(n)
		if rec == nil {
			return fmt.Sprintf("no saved record for %s", n)
		}
		if rec["anchor_real"] != float64(c.real) || rec["anchor_game"] != float64(c.game) || rec["paused"] != c.paused ||
			rec["rate"] != float64(c.rate) || rec["calendar"] != c.cal {
			return fmt.Sprintf("saved %s = %v, model real=%d game=%d paused=%v", n, rec, c.real, c.game, c.paused)
		}
	}
	return ""
}

func tsCheckMetrics(h *timeHost, m *tsModel) string {
	for _, k := range []string{"time_changes/set", "time_changes/pause", "time_changes/resume", "time_changes/refused", "time_changes/denied",
		"time_queries/time", "time_queries/date", "time_queries/error", "time_queries/empty"} {
		if got := h.metric(k); got != m.cnt[k] {
			return fmt.Sprintf("metric %s = %v, model %v", k, got, m.cnt[k])
		}
	}
	return ""
}

// tsCheckAudit compares the audit lines (time: <who> set|pause|resume <clock>, and the refusals).
func tsCheckAudit(h *timeHost, want map[string]int) string {
	got := map[string]int{}
	for _, l := range h.sink.lines {
		if strings.HasPrefix(l, "time: ") && !strings.HasPrefix(l, "time: loaded") {
			f := strings.Fields(l)
			if len(f) >= 4 && (f[2] == "set" || f[2] == "pause" || f[2] == "resume") {
				got[strings.Join(f[:4], " ")]++
			} else if len(f) >= 5 && f[2] == "refused" {
				got[strings.Join(f[:5], " ")]++
			}
		}
	}
	if fmt.Sprint(got) != fmt.Sprint(want) {
		return fmt.Sprintf("audit lines %v, model %v", got, want)
	}
	return ""
}

// ---- the unit law

type TimeCommandParseLaw struct {
	arBase
	m      *tsModel
	w      *world
	saves0 int
	saves  int // accepted changes
	audit  map[string]int
}

func (l *TimeCommandParseLaw) Runs() int       { return 40 } // a clamp at the calendar limit is rare
func (l *TimeCommandParseLaw) MaxActions() int { return 40 }

func (l *TimeCommandParseLaw) Given() error {
	l.bad, l.saves, l.audit = "", 0, map[string]int{}
	l.h = arHost(l.t, l.st, tsRoomFiles(), nil)
	l.w = l.h.world
	l.w.opts = map[string]string{}
	l.w.register(1, "root", "root")
	l.w.take(1)
	l.m = newTsModel(l.w.now)
	l.saves0 = l.h.saveCall
	return nil
}

func (l *TimeCommandParseLaw) AfterRun() error {
	if l.h != nil {
		_ = l.h.rt.Close()
		l.h = nil
	}
	return nil
}

// run types "/time <sub> <args>" and compares the answer and the effects with the model.
func (l *TimeCommandParseLaw) run(sub, args string) {
	args = tsTrim(args)
	l.w.take(1)
	l.w.line(1, "/time "+tsLine(sub, args))
	out := l.w.take(1)
	class := l.m.change(strings.ToLower(sub), args)
	if msg := tsCheckAnswer(strings.ToLower(sub), args, class, out); msg != "" {
		l.failf("%s", msg)
	}
	l.st.hit(strings.ToLower(sub) + "/" + class)
	if class == "done" {
		l.saves++
		g := tsArgsRE.FindStringSubmatch(args)
		l.audit[strings.Join([]string{"time:", "root", strings.ToLower(sub), g[1]}, " ")]++
		if l.m.clocks[g[1]].game > tsMax-400*86400 {
			l.st.hit("set/near_limit")
		}
	}
	if l.h.saveCall-l.saves0 != l.saves {
		l.failf("%d saves after %d accepted changes (last /time %s %q: %s)", l.h.saveCall-l.saves0, l.saves, sub, args, class)
	}
}

func (l *TimeCommandParseLaw) Actions() []lexlegis.ActionDef {
	clock := gen.Choice([]string{"earth", "earth", "earth", "far", "far", "main"})
	return []lexlegis.ActionDef{
		lexlegis.Action("set_date", lexlegis.Inputs{
			lexlegis.In("clock", clock), lexlegis.In("y", gen.Choice(tsYears)), lexlegis.In("mo", gen.Choice(tsMonths)),
			lexlegis.In("d", gen.Choice(tsDays)), lexlegis.In("t", gen.Choice(tsTimes)),
		}, func(c, y, mo, d, t string) { l.run("set", c+" "+y+"-"+mo+"-"+d+t) }),
		lexlegis.Action("set_limit", lexlegis.Inputs{
			lexlegis.In("clock", gen.Choice([]string{"earth", "far", "main"})), lexlegis.In("y", gen.Choice(tsLimitYears)),
			lexlegis.In("mo", gen.Choice([]string{"1", "6", "12", "january", "Twelfth"})), lexlegis.In("d", gen.Choice([]string{"1", "28", "30", "31"})),
			lexlegis.In("t", gen.Choice([]string{"", " 23:59:59", " 12:00"})),
		}, func(c, y, mo, d, t string) { l.run("set", c+" "+y+"-"+mo+"-"+d+t) }),
		lexlegis.Action("set_raw", lexlegis.Inputs{lexlegis.In("clock", gen.Choice(tsGoodNames)), lexlegis.In("text", gen.Choice(tsRaw)),
			lexlegis.In("sub", gen.Choice(tsSubs[:3]))}, func(c, text, sub string) { l.run(sub, c+" "+text) }),
		lexlegis.Action("set_frags", lexlegis.Inputs{
			lexlegis.In("clock", gen.Choice([]string{"earth", "far"})), lexlegis.In("a", gen.Choice(tsFrags)), lexlegis.In("b", gen.Choice(tsFrags)),
			lexlegis.In("c", gen.Choice(tsFrags)), lexlegis.In("d", gen.Choice(tsFrags)), lexlegis.In("e", gen.Choice(tsFrags)),
			lexlegis.In("f", gen.Choice(tsFrags)), lexlegis.In("g", gen.Choice(tsFrags)),
		}, func(c, a, b, cc, d, e, f, g string) { l.run("set", c+" "+a+b+cc+d+e+f+g) }),
		lexlegis.Action("set_name", lexlegis.Inputs{lexlegis.In("name", gen.Choice(tsNames)),
			lexlegis.In("text", gen.Choice([]string{"", "2030-3-5", "2030-3-5 06:30", "12-1-1", "junk"}))},
			func(n, text string) { l.run("set", n+" "+text) }),
		lexlegis.Action("pause", lexlegis.Inputs{lexlegis.In("clock", gen.Choice(append(tsNames[:6:6], "earth", "far", "far", "main", "earth now", "far {x}", ""))),
			lexlegis.In("sub", gen.Choice([]string{"pause", "PAUSE", "pause"}))}, func(c, sub string) { l.run(sub, c) }),
		lexlegis.Action("resume", lexlegis.Inputs{lexlegis.In("clock", gen.Choice(append(tsNames[:6:6], "earth", "far", "far", "main", "far later", ""))),
			lexlegis.In("sub", gen.Choice([]string{"resume", "Resume", "resume"}))}, func(c, sub string) { l.run(sub, c) }),
		lexlegis.Action("show", lexlegis.Inputs{lexlegis.In("arg", gen.Choice([]string{"", " ", "bogus", "SET", "setx", "clocks"}))}, func(arg string) {
			l.w.take(1)
			l.w.line(1, "/time "+arg)
			out := l.w.take(1)
			if strings.TrimSpace(arg) == "" {
				l.st.hit("show/overview")
				if msg := tsOverview(l.m, out); msg != "" {
					l.failf("%s", msg)
				}
			} else if strings.ToLower(strings.TrimSpace(arg)) == "set" {
				if !strings.HasPrefix(out, "Usage: /time") {
					l.failf("/time set alone: %q", out)
				}
				l.st.hit("set/usage")
			} else {
				if !strings.HasPrefix(out, "Usage: /time") {
					l.failf("/time %s: %q", arg, out)
				}
				l.st.hit("show/usage")
			}
		}),
		lexlegis.Action("advance", lexlegis.Inputs{lexlegis.In("secs", gen.Choice([]int{1, 59, 3600, 86400, 86400 * 400, 1 << 30, 100}))}, func(s int) {
			l.w.advance(time.Duration(s) * time.Second)
			l.w.take(1)
			l.m.now = l.w.now.Unix()
			l.st.hit("advance")
			for _, c := range l.m.clocks {
				if l.m.at(c) == tsMax {
					l.st.hit("advance/clamped")
				}
			}
		}),
	}
}

func (l *TimeCommandParseLaw) Check(c *lexlegis.C) {
	c.Verify(l.bad == "", "%s (log %q)", l.bad, l.h.sink.lines)
	if l.bad != "" {
		return
	}
	c.Verify(l.m.now == l.w.now.Unix(), "model now %d, world %d", l.m.now, l.w.now.Unix())
	for _, f := range []func() string{
		func() string { return tsCheckClocks(l.h, l.m) },
		func() string { return tsCheckMetrics(l.h, l.m) },
		func() string { return tsCheckAudit(l.h, l.audit) },
	} {
		msg := f()
		c.Verify(msg == "", "%s", msg)
	}
}

// tsOverview compares the text of a bare /time.
func tsOverview(m *tsModel, out string) string {
	want := []string{"Clocks: ready", "Events: on, 0 subscribers"}
	for _, n := range m.names() {
		c := m.clocks[n]
		f := c.fields(m.at(c))
		state := "running"
		if c.paused {
			state = "paused"
		}
		ceil := cmp.Or(c.ceil, "exact")
		want = append(want, fmt.Sprintf("  %s: calendar %s, rate %d, %s, ceiling %s, now %d-%s-%d %02d:%02d:%02d",
			n, c.cal, c.rate, state, ceil, f.y, f.month, f.d, f.h, f.mi, f.s))
	}
	if got := strings.TrimRight(out, "\n"); got != strings.Join(want, "\n") {
		return fmt.Sprintf("/time shows %q, model %q", got, strings.Join(want, "\n"))
	}
	return ""
}

func TestTimeCommandParseLaw(t *testing.T) {
	st := &arStats{n: map[string]int{}}
	arNeed(t, st, t.Name(), func() {
		lexlegis.Run(t, func() *TimeCommandParseLaw { return &TimeCommandParseLaw{arBase: arBase{t: t, st: st}} })
	}, "set/done", "set/date", "set/month", "set/time", "set/invalid", "set/beyond", "set/noclock", "set/usage",
		"pause/done", "pause/already", "pause/noclock", "pause/usage", "resume/done", "resume/notpaused", "resume/noclock", "resume/usage",
		"show/overview", "show/usage", "advance", "set/near_limit", "advance/clamped")
}

// The model itself is checked against a few dates worked out by hand, so a wrong model cannot make
// both sides agree on the same mistake.
func TestTimeStaffModelKnownDates(t *testing.T) {
	earth, far := &tsClock{name: "earth", cal: "standard", rate: 1}, &tsClock{name: "far", cal: "simple", simple: true, rate: 24}
	for _, c := range []struct {
		clock *tsClock
		text  string
		secs  int64
		class string
	}{
		{earth, "1970-1-1", 0, "ok"},
		{earth, "1970-1-2 00:00:01", 86401, "ok"},
		{earth, "2000-3-1", 951868800, "ok"}, // 2000 is a leap year
		{earth, "2100-2-29", 0, "invalid"},   // 2100 is not
		{earth, "1969-12-31 23:59:59", 0, "invalid"},
		{earth, "2024-February-29 12:00", 1709208000, "ok"},
		{earth, "2030-3-5x", 0, "time"},
		{earth, "2030-foo-5", 0, "month"},
		{far, "1-1-1", 0, "ok"},
		{far, "1-12-30 23:59:59", 31104000 - 1, "ok"},
		{far, "2-first-1", 31104000, "ok"},
		{far, "2-1-31", 0, "invalid"},
	} {
		if secs, class := c.clock.parse(c.text); secs != c.secs || class != c.class {
			t.Errorf("%s %q: %d %s, want %d %s", c.clock.name, c.text, secs, class, c.secs, c.class)
		}
	}
	if len(tsYearsEarth) != 3 || tsYearsEarth[1] != "142715360" {
		t.Errorf("last earth year: %v", tsYearsEarth)
	}
}

// ---- the high-level law

type tsRole struct{ name, role string }

type tsVariant2 struct {
	id      string
	files   map[string]string
	cast    []tsRole
	build   []string
	timeset []string
	roles   []string // the roles /promote may give
}

var tsVariants = map[string]*tsVariant2{
	"shipped": {
		id:      "shipped",
		cast:    []tsRole{{"root", "site_owner"}, {"pat", "player"}, {"mod", "moderator"}, {"wiz", "wizard"}, {"arc", "arch_wizard"}, {"adm", "admin"}},
		build:   []string{"wizard", "arch_wizard", "admin", "site_owner"},
		timeset: []string{"admin", "site_owner"},
		roles:   []string{"player", "moderator", "wizard", "arch_wizard", "admin", "site_owner"},
	},
	"custom": {
		id: "custom",
		files: map[string]string{"game/config/accounts.lua": `return {
  roles = { player = {}, viewer = {}, builder = { "build" }, setter = { "build", "time.set" }, boss = { "build", "time.set", "role.set" } },
  role_order = { "player", "viewer", "builder", "setter", "boss" }, first_account_role = "boss", reset_limit = 100000 }`},
		cast:    []tsRole{{"root", "boss"}, {"pat", "player"}, {"vic", "viewer"}, {"bld", "builder"}, {"sty", "setter"}},
		build:   []string{"builder", "setter", "boss"},
		timeset: []string{"setter", "boss"},
		roles:   []string{"player", "viewer", "builder", "setter", "boss"},
	},
}

type tsStaff struct {
	arBase
	variant string
	v       *tsVariant2
	m       *tsModel
	w       *world
	role    map[string]string // the model: character -> role
	room    []int             // 0 town (the earth clock), 1 ridge (far)
	audit   map[string]int
	askHook func(who int, verb string) // set by a law that models prefs: it answers time and date
}

func (l *tsStaff) has(who int, perm []string) bool {
	return slices.Contains(perm, l.role[l.v.cast[who].name])
}

func (l *tsStaff) conn(i int) vm.ConnID { return vm.ConnID(i + 1) }

func (l *tsStaff) drain() []string {
	out := make([]string, len(l.v.cast))
	for i := range out {
		out[i] = l.w.take(l.conn(i))
	}
	return out
}

func (l *tsStaff) quiet(outs []string, except ...int) {
	for i, o := range outs {
		if !slices.Contains(except, i) && o != "" {
			l.failf("%s was sent %q though the action was not theirs", l.v.cast[i].name, o)
		}
	}
}

func (l *tsStaff) Runs() int       { return 9 }
func (l *tsStaff) MaxActions() int { return 36 }

// promoteAll gives each character their role through /promote by the first (the site owner).
func (l *tsStaff) setup() {
	files := tsRoomFiles()
	var rm []string
	files["game/config/accounts.lua"] = "return { reset_limit = 100000 }" // /promote shares the /reset rate limit
	for k, v := range l.v.files {
		files[k] = v
	}
	l.h = arHost(l.t, l.st, files, rm)
	l.boot()
	for i, c := range l.v.cast {
		l.w.register(l.conn(i), c.name, c.name)
		l.w.take(l.conn(i))
		l.room[i] = 0
	}
	for i, c := range l.v.cast[1:] {
		if c.role == "player" {
			continue
		}
		l.give(i+1, c.role, false)
	}
}

// give changes a role. The shipped variant uses /promote by the site owner (the real path); a
// game's own role table has no admin folder for it, so there the stored record is edited, as an
// operator would, with the character logged out.
func (l *tsStaff) give(who int, role string, viaCommand bool) {
	name := l.v.cast[who].name
	if viaCommand && l.variant == "shipped" {
		l.w.line(l.conn(0), "/promote "+name+" "+role)
		l.drain()
	} else {
		l.w.drop(l.conn(who))
		l.w.setRole(name, name, role)
	}
	l.role[name] = role
	if !l.w.open[l.conn(who)] {
		l.w.enter(l.conn(who), name, name)
		l.w.take(l.conn(who))
	}
}

func (l *tsStaff) boot() {
	l.w = l.h.world
	l.w.opts = map[string]string{}
}

func (l *tsStaff) Given() error {
	l.bad = ""
	l.v = tsVariants[l.variant]
	l.role = map[string]string{}
	l.room = make([]int, len(l.v.cast))
	l.audit = map[string]int{}
	for _, c := range l.v.cast {
		l.role[c.name] = c.role
	}
	l.setup()
	l.m = newTsModel(l.w.now)
	return nil
}

func (l *tsStaff) AfterRun() error {
	if l.h != nil {
		_ = l.h.rt.Close()
		l.h = nil
	}
	return nil
}

func (l *tsStaff) type_(who int, line string) (string, []string) {
	l.drain()
	l.w.line(l.conn(who), line)
	outs := l.drain()
	return outs[who], outs
}

// staff is "/time <sub> <args>" typed by a character: the permission matrix, then the model.
func (l *tsStaff) staff(who int, sub, args string) {
	name := l.v.cast[who].name
	args = tsTrim(args)
	out, outs := l.type_(who, "/time "+tsLine(sub, args))
	l.quiet(outs, who)
	lower := strings.ToLower(sub)
	switch {
	case !l.has(who, l.v.build):
		l.st.hit("nobuild/" + lower)
		if strings.TrimSpace(out) != "You may not do that." {
			l.failf("%s (%s, no build) typed /time %s %q: %q", name, l.role[name], sub, args, out)
		}
		return
	case lower == "":
		l.st.hit("overview/" + l.role[name])
		if msg := tsOverview(l.m, out); msg != "" {
			l.failf("%s: %s", name, msg)
		}
		return
	case lower != "set" && lower != "pause" && lower != "resume":
		l.st.hit("usage/bogus")
		if !strings.HasPrefix(out, "Usage: /time") || strings.Count(out, "\n") != 1 {
			l.failf("%s typed /time %s: %q", name, sub, out)
		}
		return
	case !l.has(who, l.v.timeset):
		l.st.hit("denied/" + lower)
		if strings.TrimSpace(out) != "You may not do that." {
			l.failf("%s (%s, build only) typed /time %s %q: %q", name, l.role[name], sub, args, out)
		}
		l.m.cnt["time_changes/denied"]++
		l.audit["time: "+name+" refused /time "+lower+":"]++
		return
	}
	class := l.m.change(lower, args)
	if msg := tsCheckAnswer(lower, args, class, out); msg != "" {
		l.failf("%s: %s", name, msg)
	}
	if class == "done" {
		g := tsArgsRE.FindStringSubmatch(args)
		l.audit["time: "+name+" "+lower+" "+g[1]]++
	}
	l.st.hit(lower + "/" + class)
	if class == "done" {
		l.st.hit("done/" + l.role[name])
	}
}

// ask is the player verb time or date: what the room's clock says now, at the exact level.
func (l *tsStaff) ask(who int, verb string) {
	if l.askHook != nil {
		l.askHook(who, verb)
		return
	}
	out, outs := l.type_(who, verb)
	l.quiet(outs, who)
	cname := "earth"
	if l.room[who] == 1 {
		cname = "far"
	}
	c := l.m.clocks[cname]
	f := c.fields(l.m.at(c))
	want := fmt.Sprintf("It is %02d:%02d:%02d.", f.h, f.mi, f.s)
	if strings.ToLower(verb) == "date" {
		want = fmt.Sprintf("It is %s, %d %s %d.", f.weekday, f.d, f.month, f.y)
	}
	if strings.TrimSpace(out) != want {
		l.failf("%s in room %d typed %q: %q, model %q", l.v.cast[who].name, l.room[who], verb, out, want)
	}
	l.m.cnt["time_queries/"+strings.ToLower(verb)]++
	l.st.hit("ask/" + strings.ToLower(verb) + "/" + cname)
	if c.paused {
		l.st.hit("ask/paused")
	}
}

func (l *tsStaff) travel(who int) {
	exit := []string{"ridge", "town"}[l.room[who]]
	out, outs := l.type_(who, "go "+exit)
	if !strings.Contains(out, []string{"Ridge top", "Town square"}[l.room[who]]) {
		l.failf("%s went %s: %q", l.v.cast[who].name, exit, out)
	}
	_ = outs // the others may see someone come or go
	l.room[who] = 1 - l.room[who]
	l.st.hit("travel")
}

func (l *tsStaff) advance(secs int) {
	l.w.advance(time.Duration(secs) * time.Second)
	l.drain()
	l.m.now = l.w.now.Unix()
	l.st.hit("advance")
}

// restart stops the server and boots it again on the same store. The clocks ran while it was down.
func (l *tsStaff) restart(down int) {
	if down < 0 { // most of the time the server stays up: a restart costs a whole boot
		return
	}
	old := l.h
	for i := range l.v.cast { // a clean logout saves where each character stands
		l.w.drop(l.conn(i))
	}
	old.now = old.now.Add(time.Duration(down) * time.Second)
	l.h = newTimeLaw(l.t, nil, nil, old)
	_ = old.rt.Close()
	l.boot()
	l.m.now = l.w.now.Unix()
	l.m.cnt, l.audit = map[string]float64{}, map[string]int{}
	for i, c := range l.v.cast {
		l.w.enter(l.conn(i), c.name, c.name)
		l.w.take(l.conn(i))
	}
	l.st.hit("restart")
}

// promote: the site owner gives someone a new role. Whoever is promoted is logged out and has it
// from the next login (the time permissions follow the role, not the old session).
func (l *tsStaff) promote(who int, role string) {
	name := l.v.cast[who].name
	l.give(who, role, true)
	if got := l.w.role(name, name); got != role {
		l.failf("%s has role %q after /promote %s, model %q", name, got, role, role)
	}
	l.st.hit("promote/" + role)
}

func (l *tsStaff) Actions() []lexlegis.ActionDef {
	n := len(l.v.cast)
	idx := make([]int, 0, 2*n)
	for i := range n { // the staff who may change a clock are typed more often than the rest
		idx = append(idx, i)
		if l.v.cast[i].role != "player" {
			idx = append(idx, i)
		}
	}
	who := gen.Choice(idx)
	chg := append([]int{}, idx...) // the ones who may change a clock are three times as likely
	for i := range n {
		if l.has(i, l.v.timeset) {
			chg = append(chg, i, i, i)
		}
	}
	whoChg := gen.Choice(chg)
	clocks := gen.Choice([]string{"earth", "earth", "far", "far", "main", "nowhere", "erth", "Earth", ""})
	subs := gen.Choice([]string{"set", "SET", "set", "set"})
	return []lexlegis.ActionDef{
		lexlegis.Action("overview", lexlegis.Inputs{lexlegis.In("who", who)}, func(w int) { l.staff(w, "", "") }),
		lexlegis.Action("other", lexlegis.Inputs{lexlegis.In("who", who), lexlegis.In("arg", gen.Choice([]string{"bogus", "sets", "clocks 1", "SETT"}))},
			func(w int, a string) { l.staff(w, a, "") }),
		lexlegis.Action("set", lexlegis.Inputs{lexlegis.In("who", whoChg), lexlegis.In("sub", subs), lexlegis.In("clock", clocks),
			lexlegis.In("y", gen.Choice(tsYears)), lexlegis.In("mo", gen.Choice(tsMonths)), lexlegis.In("d", gen.Choice(tsDays)),
			lexlegis.In("t", gen.Choice(tsTimes))},
			func(w int, sub, c, y, mo, d, t string) { l.staff(w, sub, c+" "+y+"-"+mo+"-"+d+t) }),
		lexlegis.Action("set_good", lexlegis.Inputs{lexlegis.In("who", whoChg), lexlegis.In("clock", gen.Choice([]string{"earth", "far", "main"})),
			lexlegis.In("text", gen.Choice([]string{"2030-3-5", "2030-3-5 06:30:15", "1970-1-1", "5000-12-30 23:59:59", "1971-6-15 1:2:3", "2024-2-29 12:00"}))},
			func(w int, c, text string) { l.staff(w, "set", c+" "+text) }),
		lexlegis.Action("set_short", lexlegis.Inputs{lexlegis.In("who", who), lexlegis.In("args", gen.Choice([]string{"", "earth", "far ", "nowhere 2030-1-1", "earth 2030-3-5 06:30"}))},
			func(w int, a string) { l.staff(w, "set", a) }),
		lexlegis.Action("pause", lexlegis.Inputs{lexlegis.In("who", whoChg), lexlegis.In("clock", clocks)},
			func(w int, c string) { l.staff(w, "pause", c) }),
		lexlegis.Action("resume", lexlegis.Inputs{lexlegis.In("who", whoChg), lexlegis.In("clock", clocks)},
			func(w int, c string) { l.staff(w, "resume", c) }),
		lexlegis.Action("pause_resume", lexlegis.Inputs{lexlegis.In("who", whoChg), lexlegis.In("clock", gen.Choice([]string{"earth", "far", "main", "far"}))},
			func(w int, c string) { l.staff(w, "pause", c); l.staff(w, "resume", c) }),
		lexlegis.Action("ask_on_ridge", lexlegis.Inputs{lexlegis.In("who", gen.Choice(idx)), lexlegis.In("verb", gen.Choice([]string{"date", "time"}))},
			func(w int, verb string) {
				if l.room[w] == 0 {
					l.travel(w)
				}
				l.ask(w, verb)
			}),
		lexlegis.Action("ask", lexlegis.Inputs{lexlegis.In("who", gen.Choice(idx)), lexlegis.In("verb", gen.Choice([]string{"time", "date", "date", "Date"}))}, l.ask),
		lexlegis.Action("travel", lexlegis.Inputs{lexlegis.In("who", gen.Choice(idx))}, l.travel),
		lexlegis.Action("advance", lexlegis.Inputs{lexlegis.In("secs", gen.Choice([]int{1, 59, 3601, 86400 * 3, 86400 * 400, 1 << 30}))}, l.advance),
		lexlegis.Action("restart", lexlegis.Inputs{lexlegis.In("down", gen.Choice([]int{-1, -1, -1, -1, -1, -1, -1, -1, 0, 5, 3600, 86400 * 30}))}, l.restart),
		lexlegis.Action("promote", lexlegis.Inputs{lexlegis.In("who", gen.Choice(idx[2:])), lexlegis.In("role", gen.Choice(l.v.roles))}, l.promote),
	}
}

func (l *tsStaff) Check(c *lexlegis.C) {
	c.Verify(l.bad == "", "%s (log %q)", l.bad, l.h.sink.lines)
	if l.bad != "" {
		return
	}
	c.Verify(l.m.now == l.w.now.Unix(), "model now %d, world %d", l.m.now, l.w.now.Unix())
	for _, f := range []func() string{
		func() string { return tsCheckClocks(l.h, l.m) },
		func() string { return tsCheckMetrics(l.h, l.m) },
		func() string { return tsCheckAudit(l.h, l.audit) },
	} {
		msg := f()
		c.Verify(msg == "", "%s", msg)
	}
	for _, ch := range l.v.cast {
		c.Verify(l.w.role(ch.name, ch.name) == l.role[ch.name], "%s is %q, model %q", ch.name, l.w.role(ch.name, ch.name), l.role[ch.name])
	}
}

type TimeStaffLaw struct{ tsStaff }
type TimeStaffCustomLaw struct{ tsStaff }

func (l *TimeStaffLaw) Given() error       { l.variant = "shipped"; return l.tsStaff.Given() }
func (l *TimeStaffCustomLaw) Given() error { l.variant = "custom"; return l.tsStaff.Given() }

func tsStaffRun[L lexlegis.Law](t *testing.T, mk func(arBase) L, need ...string) {
	st := &arStats{n: map[string]int{}}
	// only what a run reaches every time: the rarer outcomes (an unknown clock, a promotion to one
	// role) are counted in the log line above and checked by every run of TestTimeCommandParseLaw
	arNeed(t, st, t.Name(), func() { lexlegis.Run(t, func() L { return mk(arBase{t: t, st: st}) }) }, append([]string{"set/done", "set/usage", "pause/done", "resume/done", "nobuild/set", "denied/set", "usage/bogus",
		"ask/date/earth", "ask/date/far", "travel", "advance", "restart"}, need...)...)
}

func TestTimeStaffLaw(t *testing.T) {
	tsStaffRun(t, func(b arBase) *TimeStaffLaw { return &TimeStaffLaw{tsStaff{arBase: b}} },
		"done/admin", "done/site_owner")
}

func TestTimeStaffCustomLaw(t *testing.T) {
	tsStaffRun(t, func(b arBase) *TimeStaffCustomLaw { return &TimeStaffCustomLaw{tsStaff{arBase: b}} },
		"done/setter", "done/boss")
}

// tsTrim is what the command runner (doc/lib/commands.md) hands a command: the rest of the line
// without the blanks at either end.
func tsTrim(s string) string { return strings.Trim(s, " \t\r\n\f") }
