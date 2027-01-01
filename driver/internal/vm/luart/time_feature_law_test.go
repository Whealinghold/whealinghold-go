package luart

import (
	"cmp"
	"fmt"
	"slices"
	"strings"
	"testing"

	"github.com/quodlex/lexlegis-go"
	"github.com/quodlex/lexlegis-go/gen"
)

// TimeFeatureLaw is the one end-to-end law of the calendar feature (doc/lib/calendar.md). The
// per-phase laws each own a layer; this one runs them together on the real accounts, master and
// store: a cast with one character per shipped role, two clocks on two calendars (the far one
// with a ceiling of "minute"), two areas, staff changes through /time, players' time and accuracy
// prefs, the time and date verbs, walks, the wall clock moving and full restarts. The model is
// the staff law's (Go's time package and a naive 12 x 30 loop) plus the prefs; after each step a
// player sees exactly the sentence that the room's clock (or home), the pref and the ceiling give.

type tfLaw struct {
	tsStaff
	time, acc map[string]string // the prefs of each character (the model)
}

func init() {
	v := *tsVariants["shipped"]
	v.id = "feature"
	v.files = map[string]string{"game/config/clocks.lua": `return { default = "earth", worlds = { outer = "far" },
  clocks = { earth = {}, far = { calendar = "simple", rate = 24, accuracy_max = "minute" } } }`}
	tsVariants["feature"] = &v
}

type TimeFeatureLaw struct{ tfLaw }

func (l *TimeFeatureLaw) Runs() int       { return 30 } // the rare asks (an hour-level far clock) need many runs
func (l *TimeFeatureLaw) MaxActions() int { return 40 }

func (l *TimeFeatureLaw) Given() error {
	l.variant = "feature"
	if err := l.tsStaff.Given(); err != nil {
		return err
	}
	l.m.clocks["far"].ceil = "minute"
	l.askHook = l.askModel
	l.time, l.acc = map[string]string{}, map[string]string{}
	return nil
}

var tfLevels = []string{"exact", "minute", "hour"}

// sentence is what the doc gives for the three levels the law uses (the coarser ones depend on the calendar, and TimeVerbLaw owns them).
func tfSentence(level, verb string, f tsFields) string {
	switch verb + "/" + level {
	case "time/exact":
		return fmt.Sprintf("It is %02d:%02d:%02d.", f.h, f.mi, f.s)
	case "time/minute":
		return fmt.Sprintf("It is %02d:%02d.", f.h, f.mi)
	case "time/hour":
		return fmt.Sprintf("It is past %02d:00.", f.h)
	case "date/hour":
		return fmt.Sprintf("It is %s %d.", f.month, f.y)
	}
	return fmt.Sprintf("It is %s, %d %s %d.", f.weekday, f.d, f.month, f.y)
}

func (l *TimeFeatureLaw) pref(who int, name, value string) {
	out, outs := l.type_(who, "/pref "+name+" "+value)
	l.quiet(outs, who)
	vals := []string{"local", "home", "off"}
	if name == "accuracy" {
		vals = acShipped
	}
	lv := strings.ToLower(value)
	char := l.v.cast[who].name
	if !slices.Contains(vals, lv) {
		if want := "Use one of: " + strings.Join(vals, ", ") + "."; !strings.Contains(out, want) {
			l.failf("%s /pref %s %s: %q, want %q", char, name, value, out, want)
		}
		l.st.hit("pref/rejected")
		return
	}
	if want := name + " is now " + lv + "."; !strings.Contains(out, want) {
		l.failf("%s /pref %s %s: %q, want %q", char, name, value, out, want)
	}
	if name == "time" {
		l.time[char] = lv
	} else {
		l.acc[char] = lv
	}
	l.st.hit("pref/" + name + "/" + lv)
}

func (l *TimeFeatureLaw) askModel(who int, verb string) {
	char := l.v.cast[who].name
	out, outs := l.type_(who, verb)
	l.quiet(outs, who)
	verb = strings.ToLower(verb)
	if l.time[char] == "off" {
		if got := strings.TrimSpace(out); got != acTexts[0] {
			l.failf("%s has time off and typed %q: %q", char, verb, got)
		}
		l.m.cnt["time_queries/off"]++
		l.st.hit("ask/off")
		return
	}
	cname := []string{"earth", "far"}[l.room[who]]
	if l.time[char] == "home" {
		cname = "earth"
	}
	c := l.m.clocks[cname]
	pref := cmp.Or(l.acc[char], "exact")
	level := tfLevels[max(slices.Index(tfLevels, pref), slices.Index(tfLevels, cmp.Or(c.ceil, "exact")))]
	want := tfSentence(level, verb, c.fields(l.m.at(c)))
	if got := strings.TrimSpace(out); got != want {
		l.failf("%s (room %d, time=%s accuracy=%s) typed %q: %q, model %q", char, l.room[who], l.time[char], pref, verb, got, want)
	}
	l.st.hit("ask/" + level + "/" + cname)
	l.m.cnt["time_queries/"+verb]++
}

func (l *TimeFeatureLaw) Actions() []lexlegis.ActionDef {
	who := gen.Choice([]int{0, 1, 2, 3, 4, 5})
	return append(l.tsStaff.Actions(),
		lexlegis.Action("ask_far", lexlegis.Inputs{lexlegis.In("who", who), lexlegis.In("verb", gen.Choice([]string{"time", "date"}))},
			func(w int, verb string) {
				if l.room[w] == 0 {
					l.travel(w)
				}
				l.askModel(w, verb)
			}),
		lexlegis.Action("pref_time", lexlegis.Inputs{lexlegis.In("who", who),
			lexlegis.In("value", gen.Choice([]string{"local", "home", "home", "off", "HOME", "sometimes"}))},
			func(w int, v string) { l.pref(w, "time", v) }),
		lexlegis.Action("pref_accuracy", lexlegis.Inputs{lexlegis.In("who", who),
			lexlegis.In("value", gen.Choice([]string{"exact", "minute", "hour", "hour", "minute", "Hour", "roughly"}))},
			func(w int, v string) { l.pref(w, "accuracy", v) }),
	)
}

func (l *TimeFeatureLaw) Check(c *lexlegis.C) { l.tsStaff.Check(c) }

func TestTimeFeatureLaw(t *testing.T) {
	st := &arStats{n: map[string]int{}}
	arNeed(t, st, t.Name(), func() {
		lexlegis.Run(t, func() *TimeFeatureLaw {
			return &TimeFeatureLaw{tfLaw{tsStaff: tsStaff{arBase: arBase{t: t, st: st}}}}
		})
	}, "set/done", "pause/done", "resume/done", "nobuild/set", "denied/set", "travel", "advance", "restart",
		"pref/time/home", "pref/accuracy/hour", "pref/accuracy/minute", "pref/rejected",
		"ask/exact/earth", "ask/minute/far", "ask/hour/far")
}
