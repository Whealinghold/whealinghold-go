package luart

import (
	"fmt"
	"os"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/quodlex/lexlegis-go"
	"github.com/quodlex/lexlegis-go/gen"

	"github.com/Whealinghold/whealinghold-go/driver/internal/vm"
)

// TimeVerbLaw (and its two siblings that differ only in the calendar config) drives the time and
// date verbs, the time and accuracy prefs and the rooms' clocks through the real master: three
// players on the real Input, the real prefs store, a fake wall clock that moves. The model is
// written here from doc/lib/calendar.md ("How exact the time is", "Player preferences and verbs",
// "Which clock a room uses"), with Go's time package as the calendar:
//
//	TimeVerbLaw          the shipped levels and sentences
//	TimeVerbGameLaw      a game's own levels (a ceiling that is one of them) and sentences
//	TimeVerbFallbackLaw  a game file with bad levels and bad sentences: the shipped ones serve
//
// Players move between six rooms whose clock comes from the room, its area, a world, or the site
// default; set time and accuracy prefs (valid, wrong case, junk, reset); type time, date and lines
// that only start like them (chat for everyone); turn reader mode on and off; log out and in; and
// the wall clock advances. Each action compares what every client was sent, the metrics and the
// log, and nobody ever sees a finer level than their pref and the clock's ceiling allow.

type tvRoom struct{ dir, file, area, own, clock string }

// The rooms; clock is what the doc says the room uses (the site default is earth, world outer is far).
var tvRooms = []tvRoom{
	{"town", "sq", "", "", "earth"},
	{"ridge", "top", `area { world = "outer" }`, "", "far"},
	{"vague", "mist", `area { clock = "capped" }`, "", "capped"},
	{"hall", "own", `area { world = "outer" }`, "earth", "earth"},
	{"bad", "x", `area { clock = "ghost" }`, "", "earth"}, // a broken area file: the defaults
	{"ridge", "deep", "", "", "far"},
}

func (r tvRoom) path() string  { return "game/domains/" + r.dir + "/" + r.file }
func (r tvRoom) title() string { return "Room " + r.dir + " " + r.file }

type tvVariant struct {
	id, calendar string
	ceiling      string // accuracy_max of the clock "capped"
	levels       []string
	off, noTime  string
	noDate       string
	sentence     func(level, which string, d time.Time) string
}

func tvPart(d time.Time) string {
	switch h := d.Hour(); {
	case h < 5:
		return "night"
	case h < 8:
		return "early morning"
	case h < 12:
		return "morning"
	case h < 17:
		return "afternoon"
	case h < 21:
		return "evening"
	}
	return "night"
}

func tvSeason(d time.Time) string {
	switch m := d.Month(); {
	case m >= 12 || m <= 2:
		return "winter"
	case m <= 5:
		return "spring"
	case m <= 8:
		return "summer"
	}
	return "autumn"
}

func tvShipped(level, which string, d time.Time) string {
	wd, mo := d.Weekday().String(), d.Month().String()
	switch which + "/" + level {
	case "time/exact":
		return fmt.Sprintf("It is %02d:%02d:%02d.", d.Hour(), d.Minute(), d.Second())
	case "time/minute":
		return fmt.Sprintf("It is %02d:%02d.", d.Hour(), d.Minute())
	case "time/hour":
		return fmt.Sprintf("It is past %02d:00.", d.Hour())
	case "time/daypart":
		return "It is " + tvPart(d) + "."
	case "date/exact", "date/minute":
		return fmt.Sprintf("It is %s, %d %s %d.", wd, d.Day(), mo, d.Year())
	case "date/hour":
		return fmt.Sprintf("It is %s %d.", mo, d.Year())
	case "date/daypart":
		return fmt.Sprintf("It is %s, year %d.", tvSeason(d), d.Year())
	case "date/season":
		return "It is " + tvSeason(d) + "."
	}
	return "" // time at season and none, date at none: nothing to say
}

func tvGame(level, which string, d time.Time) string {
	switch which + "/" + level {
	case "time/precise":
		return fmt.Sprintf("Day %03d of %s, %d:%02d.", d.Day(), d.Month().String(), d.Hour(), d.Minute())
	case "date/precise":
		return fmt.Sprintf("%s %02d/%02d/%d.", d.Weekday().String(), d.Day(), int(d.Month()), d.Year())
	case "time/blur":
		return "It is " + tvPart(d) + "."
	}
	return ""
}

var tvVariants = map[string]*tvVariant{
	"shipped": {id: "shipped", calendar: `return {}`, ceiling: "daypart", levels: acShipped,
		off: acTexts[0], noTime: acTexts[1], noDate: acTexts[2], sentence: tvShipped},
	"game": {id: "game", ceiling: "blur", levels: []string{"precise", "blur", "gone"},
		off: "Time means nothing to you.", noTime: acTexts[1], noDate: "The days blur.", sentence: tvGame,
		calendar: `return {
  levels = {
    { name = "precise", time = "Day {day:03} of {month_name}, {hour}:{minute:02}.", date = "{weekday_name} {day:02}/{month:02}/{year}." },
    { name = "blur", time = "It is {daypart}.", date = "" },
    { name = "gone" },
  },
  text = { off = "Time means nothing to you.", no_date = "The days blur." },
}`},
	"fallback": {id: "fallback", ceiling: "daypart", levels: acShipped,
		off: acTexts[0], noTime: acTexts[1], noDate: acTexts[2], sentence: tvShipped,
		calendar: `return { levels = { { name = "x", time = "{hour:9}" } }, text = { off = "", no_time = 5, zzz = "q" } }`},
}

var tvExits = []string{"alpha", "beta", "gamma", "delta", "epsilon", "zeta"}

type tvPlayer struct {
	room           int
	time, accuracy string
	conn           vm.ConnID
	name           string
}

type tvBase struct {
	arBase
	variant string
	v       *tvVariant
	w       *world
	pl      [3]*tvPlayer
	cnt     map[string]float64
	broken  bool // the earth clock's calendar cannot answer any more
}

var tvPoolLines = []string{"time", "date", "TIME", "  date  ", "Date", "time", "date", "time flies", "date of birth", "time  x", "time now", "'time", "'date", "daytime"}

func (l *tvBase) Given() error {
	l.bad = ""
	l.v = tvVariants[l.variant]
	l.cnt, l.broken = map[string]float64{}, false
	files := map[string]string{
		"game/config/calendar.lua": l.v.calendar,
		"game/config/clocks.lua": fmt.Sprintf(`return { default = "earth", worlds = { outer = "far" },
  clocks = { earth = {}, far = { rate = 24 }, capped = { accuracy_max = %q, offset = 18000 } } }`, l.v.ceiling),
	}
	for i, r := range tvRooms {
		var ex []string
		for j, o := range tvRooms {
			if j != i {
				ex = append(ex, fmt.Sprintf("%s = %q", tvExits[j], "/"+o.path()))
			}
		}
		own := ""
		if r.own != "" {
			own = fmt.Sprintf(", clock = %q", r.own)
		}
		files[r.path()+".lua"] = fmt.Sprintf("return room { name = %q, desc = \"d\", exits = { %s }%s }", r.title(), strings.Join(ex, ", "), own)
		if r.area != "" {
			files["game/domains/"+r.dir+"/area.lua"] = "return " + r.area
		}
	}
	files["game/config/world.lua"] = fmt.Sprintf("return { start = %q }", tvRooms[0].path())
	l.h = arHost(l.t, l.st, files, nil)
	l.w = l.h.world
	l.w.opts = map[string]string{}
	for i, n := range cbCast {
		id := vm.ConnID(i + 1)
		l.w.register(id, n, n)
		l.w.take(id)
		l.pl[i] = &tvPlayer{room: 0, time: "local", accuracy: l.v.levels[0], conn: id, name: n}
	}
	return nil
}

func (l *tvBase) AfterRun() error {
	if l.h != nil {
		_ = l.h.rt.Close()
		l.h = nil
	}
	return nil
}

// clockOf is the game second of a clock now, as the doc gives it: the real second times the rate,
// plus the origin and the offset (no anchor yet, nothing paused).
func (l *tvBase) game(clock string) time.Time {
	s := l.w.now.Unix()
	switch clock {
	case "far":
		s *= 24
	case "capped":
		s += 18000
	}
	return time.Unix(s, 0).UTC()
}

func (l *tvBase) drain() [3]string {
	var out [3]string
	for i, p := range l.pl {
		out[i] = l.w.take(p.conn)
	}
	return out
}

func (l *tvBase) quiet(outs [3]string, except ...int) {
	for i, o := range outs {
		if !slices.Contains(except, i) && o != "" {
			l.failf("%s was sent %q though the action was not theirs (room %d)", l.pl[i].name, o, l.pl[i].room)
		}
	}
}

func (l *tvBase) typeLine(p int, line string) {
	l.drain()
	l.w.line(l.pl[p].conn, line)
	outs := l.drain()
	pl := l.pl[p]
	cmd := strings.ToLower(strings.TrimSpace(line))
	if cmd != "time" && cmd != "date" {
		// anything else is chat: everyone is sent the line, said by the speaker
		say := strings.TrimPrefix(line, "'")
		want := pl.name + ": " + say + "\n"
		for i, o := range outs {
			if o != want {
				l.failf("%s typed %q: %s was sent %q, want chat %q", pl.name, line, l.pl[i].name, o, want)
			}
		}
		l.st.hit("type/chat")
		return
	}
	l.quiet(outs, p)
	got := strings.TrimSpace(outs[p])
	clock := tvRooms[pl.room].clock
	if pl.time == "home" {
		clock = "earth"
	}
	label := cmd
	var want string
	switch pl.time {
	case "off":
		want, label = l.v.off, "off"
		l.st.hit("type/off")
	default:
		ceil := 0
		if clock == "capped" {
			ceil = slices.Index(l.v.levels, l.v.ceiling)
		}
		pi := slices.Index(l.v.levels, pl.accuracy)
		level := l.v.levels[max(pi, ceil)]
		if ceil > pi {
			l.st.hit("type/ceiling_clamped")
		}
		// the point of a ceiling: under a daypart ceiling no pref shows a clock time
		if clock == "capped" && cmd == "time" && l.v.id != "game" && strings.ContainsAny(got, "0123456789") {
			l.failf("%s sees a clock time %q under the ceiling", pl.name, got)
		}
		want = l.v.sentence(level, cmd, l.game(clock))
		if want != "" && l.broken && clock == "earth" { // a clock that cannot answer is an error, not an empty level
			want, label = l.v.noTime, "error"
			if cmd == "date" {
				want = l.v.noDate
			}
			l.st.hit("type/error")
		} else if want == "" {
			label = "empty"
			want = l.v.noTime
			if cmd == "date" {
				want = l.v.noDate
			}
			l.st.hit("type/empty")
		} else {
			l.st.hit("type/" + level + "/" + cmd)
		}
		l.st.hit("clock/" + clock)
		if pl.time == "home" {
			l.st.hit("type/home")
		}
	}
	if got != want {
		l.failf("%s in %s (time=%s accuracy=%s) typed %q: got %q, want %q", pl.name, tvRooms[pl.room].title(), pl.time, pl.accuracy, line, got, want)
	}
	if strings.Count(outs[p], "\n") != 1 {
		l.failf("%s typed %q: more than one line: %q", pl.name, line, outs[p])
	}
	l.cnt["time_queries/"+label]++
}

func (l *tvBase) pref(p int, name, value string) {
	l.drain()
	pl := l.pl[p]
	vals := []string{"local", "home", "off"}
	if name == "accuracy" {
		vals = l.v.levels
	}
	l.w.line(pl.conn, "/pref "+name+" "+value)
	outs := l.drain()
	l.quiet(outs, p)
	lv := strings.ToLower(value)
	if slices.Contains(vals, lv) {
		if want := name + " is now " + lv + "."; !strings.Contains(outs[p], want) {
			l.failf("/pref %s %s: got %q, want %q", name, value, outs[p], want)
		}
		if name == "time" {
			pl.time = lv
		} else {
			pl.accuracy = lv
		}
		l.st.hit("pref/accepted")
		return
	}
	if want := "Use one of: " + strings.Join(vals, ", ") + "."; !strings.Contains(outs[p], want) {
		l.failf("/pref %s %s: got %q, want %q", name, value, outs[p], want)
	}
	l.st.hit("pref/rejected")
}

func (l *tvBase) reset(p int, name string) {
	l.drain()
	pl := l.pl[p]
	l.w.line(pl.conn, "/pref reset "+name)
	outs := l.drain()
	l.quiet(outs, p)
	def := "local"
	if name == "accuracy" {
		def = l.v.levels[0]
	}
	if want := name + " is back to " + def + "."; !strings.Contains(outs[p], want) {
		l.failf("/pref reset %s: got %q, want %q", name, outs[p], want)
	}
	if name == "time" {
		pl.time = def
	} else {
		pl.accuracy = def
	}
	l.st.hit("pref/reset")
}

func (l *tvBase) move(p, to int) {
	l.drain()
	pl := l.pl[p]
	src := pl.room
	l.w.line(pl.conn, "go "+tvExits[to])
	outs := l.drain()
	if to == src { // no such exit here
		if !strings.Contains(outs[p], "You can't go that way.") {
			l.failf("%s tried a missing exit: %q", pl.name, outs[p])
		}
		l.quiet(outs, p)
		l.st.hit("move/blocked")
		return
	}
	pl.room = to
	if !strings.Contains(outs[p], tvRooms[to].title()) {
		l.failf("%s went to %s and was sent %q", pl.name, tvRooms[to].title(), outs[p])
	}
	for i, q := range l.pl {
		if i != p && q.room != src && q.room != to && outs[i] != "" {
			l.failf("%s in %s was sent %q when %s moved", q.name, tvRooms[q.room].title(), outs[i], pl.name)
		}
	}
	l.st.hit("move/ok")
}

func (l *tvBase) advance(secs int) {
	l.w.advance(time.Duration(secs) * time.Second)
	l.drain() // heartbeats say "tick" to everyone
	l.st.hit("advance")
}

func (l *tvBase) breakEarth() {
	arEv(l.h, `T.clocks.earth.cal = { fields = function() return nil, "boom" end } return "ok"`)
	l.broken = true
	l.st.hit("break")
}

func (l *tvBase) reader(on bool) {
	l.w.opts["reader"] = map[bool]string{true: "on", false: "off"}[on]
	l.st.hit("reader/" + l.w.opts["reader"])
}

func (l *tvBase) relog(p int) {
	pl := l.pl[p]
	l.w.drop(pl.conn)
	l.drain()
	l.w.enter(pl.conn, pl.name, pl.name)
	l.drain()
	// the prefs are kept: a reconnect shows the same sentence as before
	l.st.hit("relog")
}

func (l *tvBase) Actions() []lexlegis.ActionDef {
	who := gen.Choice([]int{0, 1, 2})
	rooms := gen.Choice([]int{0, 1, 2, 3, 4, 5, 1, 2, 5, 2, 2, 2})
	timeVals := []string{"local", "home", "home", "home", "off", "HOME", "Off", "local", "sometimes", "x"}
	var accVals []string
	for _, v := range tvVariants["shipped"].levels {
		accVals = append(accVals, v, strings.ToUpper(v))
	}
	accVals = append(accVals, "roughly", "exact now", "precise", "blur")
	return []lexlegis.ActionDef{
		lexlegis.Action("type", lexlegis.Inputs{lexlegis.In("who", who), lexlegis.In("line", gen.Choice(tvPoolLines))}, l.typeLine),
		lexlegis.Action("ask", lexlegis.Inputs{lexlegis.In("who", who), lexlegis.In("verb", gen.Choice([]string{"time", "date"}))}, l.typeLine),
		lexlegis.Action("ask_again", lexlegis.Inputs{lexlegis.In("who", who), lexlegis.In("verb", gen.Choice([]string{"time", "date", "TIME", "Date"}))}, l.typeLine),
		lexlegis.Action("pref_time", lexlegis.Inputs{lexlegis.In("who", who), lexlegis.In("value", gen.Choice(timeVals))},
			func(p int, v string) { l.pref(p, "time", v) }),
		lexlegis.Action("pref_accuracy", lexlegis.Inputs{lexlegis.In("who", who), lexlegis.In("value", gen.Choice(append(accVals, l.v.levels...)))},
			func(p int, v string) { l.pref(p, "accuracy", v) }),
		lexlegis.Action("reset", lexlegis.Inputs{lexlegis.In("who", who), lexlegis.In("name", gen.Choice([]string{"time", "accuracy"}))}, l.reset),
		lexlegis.Action("pref_accuracy_again", lexlegis.Inputs{lexlegis.In("who", who), lexlegis.In("value", gen.Choice(l.v.levels[1:]))},
			func(p int, v string) { l.pref(p, "accuracy", v) }),
		lexlegis.Action("move", lexlegis.Inputs{lexlegis.In("who", who), lexlegis.In("to", rooms)}, l.move),
		lexlegis.Action("advance", lexlegis.Inputs{lexlegis.In("secs", gen.Choice([]int{1, 59, 3601, 25200, 86400 * 40, 86400 * 400, 3600 * 5}))}, l.advance),
		lexlegis.Action("break_earth", lexlegis.Inputs{lexlegis.In("later", gen.Choice([]bool{true, false, false, false, false, false}))},
			func(later bool) {
				if !later || l.broken {
					return
				}
				l.breakEarth()
			}),
		lexlegis.Action("reader", lexlegis.Inputs{lexlegis.In("on", gen.Choice([]bool{true, false}))}, l.reader),
		lexlegis.Action("relog", lexlegis.Inputs{lexlegis.In("who", who)}, l.relog),
	}
}

func (l *tvBase) Check(c *lexlegis.C) {
	c.Verify(l.bad == "", "%s (log %q)", l.bad, l.h.sink.lines)
	if l.bad != "" {
		return
	}
	for _, k := range []string{"time_queries/time", "time_queries/date", "time_queries/off", "time_queries/empty", "time_queries/error"} {
		c.Verify(l.h.metric(k) == l.cnt[k], "metric %s = %v, want %v", k, l.h.metric(k), l.cnt[k])
	}
	c.Verify(l.h.metric("time_fallbacks/level") == 0, "a level fell back: %v", l.h.metric("time_fallbacks/level"))
}

type TimeVerbLaw struct{ tvBase }
type TimeVerbGameLaw struct{ tvBase }
type TimeVerbFallbackLaw struct{ tvBase }

func (l *TimeVerbLaw) Runs() int       { return 20 }
func (l *TimeVerbLaw) MaxActions() int { return 40 }
func (l *TimeVerbLaw) Given() error    { l.variant = "shipped"; return l.tvBase.Given() }

func (l *TimeVerbGameLaw) Runs() int       { return 14 }
func (l *TimeVerbGameLaw) MaxActions() int { return 40 }
func (l *TimeVerbGameLaw) Given() error    { l.variant = "game"; return l.tvBase.Given() }

func (l *TimeVerbFallbackLaw) Runs() int       { return 10 }
func (l *TimeVerbFallbackLaw) MaxActions() int { return 40 }
func (l *TimeVerbFallbackLaw) Given() error    { l.variant = "fallback"; return l.tvBase.Given() }

func tvRun[L lexlegis.Law](t *testing.T, mk func(arBase) L, common bool, need ...string) {
	st := &arStats{n: map[string]int{}}
	base := []string{"move/ok", "move/blocked", "pref/accepted", "pref/rejected", "pref/reset", "type/chat",
		"type/home", "advance", "reader/on", "reader/off", "relog", "clock/earth", "clock/capped"}
	if common {
		base = append(base, "type/off", "type/empty", "clock/far", "break")
	}
	arNeed(t, st, t.Name(), func() { lexlegis.Run(t, func() L { return mk(arBase{t: t, st: st}) }) }, append(base, need...)...)
}

func TestTimeVerbLaw(t *testing.T) {
	tvRun(t, func(b arBase) *TimeVerbLaw { return &TimeVerbLaw{tvBase{arBase: b}} }, true,
		"type/error", "type/ceiling_clamped", "type/exact/time", "type/exact/date", "type/hour/date", "type/daypart/date")
}

func TestTimeVerbGameLaw(t *testing.T) {
	tvRun(t, func(b arBase) *TimeVerbGameLaw { return &TimeVerbGameLaw{tvBase{arBase: b}} }, true,
		"type/ceiling_clamped", "type/precise/time", "type/precise/date", "type/blur/time")
}

func TestTimeVerbFallbackLaw(t *testing.T) {
	tvRun(t, func(b arBase) *TimeVerbFallbackLaw { return &TimeVerbFallbackLaw{tvBase{arBase: b}} }, false, "type/exact/time")
}

// A plain companion: the three variants differ only in files, so make sure the variants are the
// ones their names say (a typo would let a law pass on the wrong config).
func TestTimeVerbVariantsAreWhatTheyClaim(t *testing.T) {
	for id, v := range tvVariants {
		if !strings.Contains(v.calendar, "return") || len(v.levels) == 0 || !slices.Contains(v.levels, v.ceiling) {
			t.Errorf("variant %s: %+v", id, v)
		}
	}
	if _, err := os.Stat("../../../../lib/lode/defaults/calendar.lua"); err != nil {
		t.Fatal(err)
	}
}

// TestTimeVerbExtrasAndMoons: the verbs through a game calendar with a moon and a fields hook. A
// level with an {feast} token runs the hook (and shows its value); a level without one never does,
// and a hook that raises is logged, counted once per query and leaves its tokens empty.
func TestTimeVerbExtrasAndMoons(t *testing.T) {
	run := func(hook string) (*world, *timeHost) {
		files := map[string]string{
			"game/calendars/hooked.lua": `return { base = "standard", extra = { "feast" }, moons = { { "red", 1000000, phases = { "new" } } }, fields = ` + hook + ` }`,
			"game/config/clocks.lua":    `return { default = "earth", clocks = { earth = { calendar = "hooked" } } }`,
			"game/config/calendar.lua": `return { levels = {
  { name = "x", time = "{moon.red}/{feast}/{day}", date = "{feast}" },
  { name = "y", time = "{day} {moon.red}", date = "{moon.red} {moon.blue}" },
  { name = "z", time = "{feast}", date = "{moon.blue}" } } }`,
			"game/domains/town/sq.lua": `return room { name = "R", desc = "d", exits = {} }`,
			"game/config/world.lua":    `return { start = "game/domains/town/sq" }`,
		}
		h := arHost(t, &arStats{n: map[string]int{}}, files, nil)
		t.Cleanup(func() { _ = h.rt.Close() })
		h.opts = map[string]string{}
		h.register(1, "ann", "ann")
		h.take(1)
		return h.world, h
	}
	ask := func(w *world, line string) string {
		w.take(1)
		w.line(1, line)
		return strings.TrimSpace(w.take(1))
	}
	w, h := run(`function(f) return { feast = "F" .. f.day } end`)
	day := w.now.UTC().Day()
	if got, want := ask(w, "time"), fmt.Sprintf("new/F%d/%d", day, day); got != want {
		t.Errorf("time: got %q, want %q", got, want)
	}
	if got, want := ask(w, "date"), fmt.Sprintf("F%d", day); got != want {
		t.Errorf("date: got %q, want %q", got, want)
	}
	ask(w, "/pref accuracy y")
	if got, want := ask(w, "time"), fmt.Sprintf("%d new", day); got != want {
		t.Errorf("time at y: got %q, want %q", got, want)
	}
	// a moon the calendar lacks makes the whole token empty: the level has nothing to say
	if got := ask(w, "date"); got != "new" {
		t.Errorf("date at y (an unknown moon is empty, a real one is not): got %q, want %q", got, "new")
	}
	ask(w, "/pref accuracy z")
	if got := ask(w, "date"); got != acTexts[2] {
		t.Errorf("date at z: got %q, want %q", got, acTexts[2])
	}
	h.wantMetric("time_hook_failures/fields", 0)
	h.wantMetric("time_queries/empty", 1)

	w, h = run(`function() error("boom") end`)
	if got, want := ask(w, "time"), fmt.Sprintf("new//%d", w.now.UTC().Day()); got != want {
		t.Errorf("a failing hook is ignored (its tokens are empty): got %q, want %q", got, want)
	}
	h.wantMetric("time_hook_failures/fields", 1)
	ask(w, "/pref accuracy y")
	if got, want := ask(w, "time"), fmt.Sprintf("%d new", w.now.UTC().Day()); got != want {
		t.Errorf("a level with no extra token must not run the hook: got %q, want %q", got, want)
	}
	h.wantMetric("time_hook_failures/fields", 1)
}

// TestTimeVerbPrefSurvivesLevelChange: a saved accuracy pref and a clock ceiling that name a level
// the game later drops fail closed (and are counted); when the level comes back the pref works again.
func TestTimeVerbPrefSurvivesLevelChange(t *testing.T) {
	files := map[string]string{
		"game/config/calendar.lua": `return {}`,
		"game/config/clocks.lua":   `return { default = "earth", clocks = { earth = {} } }`,
		"game/domains/town/sq.lua": `return room { name = "R", desc = "d", exits = {} }`,
		"game/config/world.lua":    `return { start = "game/domains/town/sq" }`,
	}
	h := arHost(t, &arStats{n: map[string]int{}}, files, nil)
	t.Cleanup(func() { _ = h.rt.Close() })
	w := h.world
	w.opts = map[string]string{}
	w.register(1, "ann", "ann")
	w.take(1)
	ask := func(line string) string { w.take(1); w.line(1, line); return strings.TrimSpace(w.take(1)) }
	reload := func(src string) {
		write(t, h.dir, "game/config/calendar.lua", src)
		arEv(h, `update("game/config/calendar") return 1`)
	}
	d := w.now.UTC()
	ask("/pref accuracy hour")
	if got, want := ask("time"), fmt.Sprintf("It is past %02d:00.", d.Hour()); got != want {
		t.Fatalf("before: got %q, want %q", got, want)
	}
	reload(`return { levels = { { name = "a", time = "A{hour}" }, { name = "b", time = "B" } } }`)
	// the clock's own ceiling ("exact", fixed when the clocks were built) is gone too, so it fails
	// closed to the least exact level
	if got, want := ask("time"), "B"; got != want {
		t.Errorf("the pref and the ceiling name dropped levels: got %q, want %q", got, want)
	}
	h.wantMetric("time_fallbacks/level", 1)
	reload(`return {}`)
	if got, want := ask("time"), fmt.Sprintf("It is past %02d:00.", d.Hour()); got != want {
		t.Errorf("after the level came back: got %q, want %q", got, want)
	}
	h.wantMetric("time_fallbacks/level", 1)
}
