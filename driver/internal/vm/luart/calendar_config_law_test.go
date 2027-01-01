package luart

import (
	"fmt"
	"math"
	"math/rand" // nosemgrep: go.lang.security.audit.crypto.math_random.math-random-used -- seeded on purpose, so a failing law replays
	"strings"
	"testing"

	"github.com/quodlex/lexlegis-go"
	"github.com/quodlex/lexlegis-go/gen"
	lua "github.com/yuin/gopher-lua"
)

// CalendarConfigLaw: Calendar.check on specs that are valid, at a cap, or broken in one or two
// places (doc/lib/calendar.md, "The calendar spec"). The Go side knows each field's limits and
// builds the spec from a valid random calendar, so it knows the verdict without a validator of its
// own: a valid or at-the-cap spec is accepted, and a broken one is refused with a message that
// starts with the broken field's path. Nothing ever raises. An accepted spec behaves like the
// model (fields at a few seconds). A `fields` hook is accepted only from game/calendars/. A
// separate action runs the hook through cal:extras with hostile returns.

type calDefect struct {
	want  string // the message prefix after "calendar: "
	apply func(t map[string]any)
}

type calTally struct {
	valid, boundary, edges, one, two, hook, extras, wholeSpec, hookDropped, hookEmpty int
	rejected, accepted                                                                int
	seen                                                                              map[string]int
}

type CalendarConfigLaw struct {
	*calWorld
	st *calTally
}

func (l *CalendarConfigLaw) Runs() int { return 120 }

func (l *CalendarConfigLaw) Given() error { l.reset(); return nil }

// ---- the limits ----

type numField struct {
	path   string // message prefix
	lo, hi float64
	set    func(t map[string]any, v any)
}

func tcount(t map[string]any, key string) int {
	l, _ := t[key].([]any)
	return len(l)
}

func thours(t map[string]any) float64 { return t["day"].([]any)[0].(float64) }

func mkNumFields(t map[string]any, r *rand.Rand) []numField {
	nm := tcount(t, "months")
	im := 1 + r.Intn(nm)
	// a spec with its months stripped of leap lengths and its other parts left alone
	plain := func(t map[string]any) []any {
		ms := make([]any, nm)
		for i := range ms {
			ms[i] = mkMonth(fmt.Sprintf("M%d", i+1), 7.0, nil)
		}
		return ms
	}
	return []numField{
		{"epoch_year", 0, 1e9, func(t map[string]any, v any) { t["epoch_year"] = v }},
		{"day.hours", 1, 1000, func(t map[string]any, v any) { t["day"] = []any{v, 1.0, 1.0}; delete(t, "dayparts") }},
		{"day.minutes", 1, 1000, func(t map[string]any, v any) { t["day"] = []any{1.0, v, 1.0}; delete(t, "dayparts") }},
		{"day.seconds", 1, 1000, func(t map[string]any, v any) { t["day"] = []any{1.0, 1.0, v}; delete(t, "dayparts") }},
		{"epoch_weekday", 1, 3, func(t map[string]any, v any) { t["week"] = []any{"a", "b", "c"}; t["epoch_weekday"] = v }},
		{"epoch_weekday", 1, 1e6, func(t map[string]any, v any) { t["week"] = []any{}; t["epoch_weekday"] = v }}, // no week: any number
		{"leap.every", 1, 1e5, func(t map[string]any, v any) { t["leap"] = map[string]any{"every": v} }},
		{"leap.except", 1, 1e5, func(t map[string]any, v any) { t["leap"] = map[string]any{"every": 1.0, "except": v} }},
		{"leap.unless", 1, 1e5, func(t map[string]any, v any) {
			t["leap"] = map[string]any{"every": 1.0, "except": 1.0, "unless": v}
		}},
		{fmt.Sprintf("months[%d]", im), 1, 1000, func(t map[string]any, v any) {
			ms := plain(t)
			ms[im-1] = mkMonth(fmt.Sprintf("M%d", im), v, nil)
			t["months"] = ms
		}},
		{"months[1]", 1, 1000, func(t map[string]any, v any) { // a leap length
			ms := plain(t)
			ms[0] = mkMonth("M1", 1000.0, v)
			t["months"], t["leap"] = ms, map[string]any{"every": 4.0}
		}},
		{"eras[1]", 0, 1e9, func(t map[string]any, v any) { t["eras"] = []any{[]any{"e", v}} }},
		{"seasons[1]", 1, float64(nm), func(t map[string]any, v any) { t["seasons"] = []any{[]any{"s", v}} }},
		{"dayparts[1]", 0, thours(t) - 1, func(t map[string]any, v any) { t["dayparts"] = []any{[]any{"d", v}} }},
		{"moons[1]", 1, 1e9, func(t map[string]any, v any) {
			t["moons"] = []any{mixed{list: []any{"luna", v}, hash: map[string]any{"phases": []any{"a"}}}}
		}},
		{"moons[1]", -1e9, 1e9, func(t map[string]any, v any) {
			t["moons"] = []any{mixed{list: []any{"luna", 100.0}, hash: map[string]any{"phases": []any{"a"}, "shift": v}}}
		}},
	}
}

func (n numField) bad(r *rand.Rand) any {
	return pick(r, []any{n.lo - 1, n.hi + 1, n.lo + 0.5, math.NaN(), math.Inf(1), math.Inf(-1), "5", true, map[string]any{}, luaFn{}, 1e300, n.hi + 2})
}

func (n numField) good(r *rand.Rand) any {
	return pick(r, []any{n.lo, n.hi, math.Min(n.lo+1, n.hi), math.Max(n.hi-1, n.lo), n.lo + math.Floor((n.hi-n.lo)*r.Float64())})
}

type nameField struct {
	path string
	set  func(t map[string]any, v any)
}

func mkNameFields() []nameField {
	return []nameField{
		{"week[1]", func(t map[string]any, v any) { t["week"] = []any{v}; t["epoch_weekday"] = 1.0 }},
		{"months[1]", func(t map[string]any, v any) {
			t["months"] = []any{mkMonth(v, 5.0, nil)}
			delete(t, "seasons")
			t["leap"] = false
		}},
		{"eras[1]", func(t map[string]any, v any) { t["eras"] = []any{[]any{v, 5.0}} }},
		{"seasons[1]", func(t map[string]any, v any) { t["seasons"] = []any{[]any{v, 1.0}} }},
		{"dayparts[1]", func(t map[string]any, v any) { t["dayparts"] = []any{[]any{v, 0.0}} }},
		{"moons[1].phases[1]", func(t map[string]any, v any) {
			t["moons"] = []any{mixed{list: []any{"luna", 100.0}, hash: map[string]any{"phases": []any{v}}}}
		}},
	}
}

var (
	badNames  = []any{"", strings.Repeat("x", 25), "a\nb", "a\x00b", "a\x7fb", "\t", 5.0, true, map[string]any{}, luaFn{}, strings.Repeat("é", 13)}
	goodNames = []any{"x", strings.Repeat("x", 24), "Hello World", strings.Repeat("é", 12), "{red}~", "a b", "头"}
)

type capList struct {
	path string
	cap  int
	set  func(t map[string]any, n int)
}

func names(prefix string, n int) []any {
	out := make([]any, n)
	for i := range out {
		out[i] = fmt.Sprintf("%s%d", prefix, i+1)
	}
	return out
}

func capLists() []capList {
	pairs := func(n int, first float64, name string) []any {
		out := make([]any, n)
		for i := range out {
			out[i] = []any{fmt.Sprintf("%s%d", name, i+1), first + float64(i)}
		}
		return out
	}
	return []capList{
		{"week", 32, func(t map[string]any, n int) { t["week"] = names("w", n); t["epoch_weekday"] = 1.0 }},
		{"months", 64, func(t map[string]any, n int) {
			ms := make([]any, n)
			for i := range ms {
				ms[i] = mkMonth(fmt.Sprintf("M%d", i+1), 3.0, nil)
			}
			t["months"] = ms
			delete(t, "seasons")
		}},
		{"eras", 16, func(t map[string]any, n int) { t["eras"] = pairs(n, 0, "e") }},
		{"seasons", 16, func(t map[string]any, n int) {
			ms := make([]any, 20)
			for i := range ms {
				ms[i] = mkMonth(fmt.Sprintf("M%d", i+1), 3.0, nil)
			}
			t["months"], t["seasons"] = ms, pairs(n, 1, "s")
		}},
		{"dayparts", 16, func(t map[string]any, n int) { t["day"] = []any{24.0, 60.0, 60.0}; t["dayparts"] = pairs(n, 0, "d") }},
		{"moons", 8, func(t map[string]any, n int) {
			ms := make([]any, n)
			for i := range ms {
				ms[i] = mixed{list: []any{fmt.Sprintf("m%d", i+1), 10.0}, hash: map[string]any{"phases": []any{"a"}}}
			}
			t["moons"] = ms
		}},
		{"moons[1].phases", 16, func(t map[string]any, n int) {
			t["moons"] = []any{mixed{list: []any{"luna", 10.0}, hash: map[string]any{"phases": names("p", n)}}}
		}},
		{"extra", 8, func(t map[string]any, n int) {
			ex := make([]any, n)
			for i := range ex {
				ex[i] = "a" + string(rune('a'+i))
			}
			t["extra"] = ex
		}},
	}
}

// shapes are single mistakes with a fixed message. game: true means they need `opts.game`.
func shapes(r *rand.Rand) []calDefect {
	m1 := func(t map[string]any) { t["months"] = []any{mkMonth("A", 10.0, nil)}; delete(t, "seasons") }
	mk := func(want string, f func(t map[string]any)) calDefect { return calDefect{want, f} }
	return []calDefect{
		mk("unknown field 'zzz'", func(t map[string]any) { t["zzz"] = 1.0 }),
		mk("unknown field 'mnths'", func(t map[string]any) { t["mnths"] = []any{} }),
		mk("unknown field '1'", func(t map[string]any) { t["__pos"] = 5.0 }),
		mk("months: must be a list", func(t map[string]any) { t["months"] = 5.0 }),
		mk("months: must be a list", func(t map[string]any) { t["months"] = map[string]any{"a": 1.0} }),
		mk("months: needs at least 1", func(t map[string]any) { t["months"] = []any{} }),
		mk("months: needs at least 1", func(t map[string]any) { delete(t, "months"); delete(t, "seasons") }),
		mk("week: must be a list", func(t map[string]any) { t["week"] = "mon" }),
		mk("week: must be a list", func(t map[string]any) { t["week"] = map[string]any{"a": "x"} }),
		mk("months[1]: must be { name", func(t map[string]any) { m1(t); t["months"] = []any{"A"} }),
		mk("months[1]: unknown field 'x'", func(t map[string]any) {
			m1(t)
			t["months"] = []any{mixed{list: []any{"A", 10.0}, hash: map[string]any{"x": 1.0}}}
		}),
		mk("months[1]: unknown field '3'", func(t map[string]any) { m1(t); t["months"] = []any{[]any{"A", 10.0, 5.0}} }),
		mk("months[2]: 'A' is listed twice", func(t map[string]any) {
			t["months"] = []any{mkMonth("A", 10.0, nil), mkMonth("A", 20.0, nil)}
			delete(t, "seasons")
		}),
		mk("months[1]: has leap but the calendar has no leap rule", func(t map[string]any) {
			t["months"] = []any{mkMonth("A", 10.0, 11.0)}
			t["leap"] = false
			delete(t, "seasons")
		}),
		mk("months[1]: has leap but the calendar has no leap rule", func(t map[string]any) {
			t["months"] = []any{mkMonth("A", 10.0, 11.0)}
			delete(t, "leap")
			delete(t, "seasons")
		}),
		mk("months: the leap extra", func(t map[string]any) {
			t["months"] = []any{mkMonth("A", 10.0, 21.0)}
			t["leap"] = map[string]any{"every": 4.0}
			delete(t, "seasons")
		}),
		mk("leap: must be {", func(t map[string]any) { t["leap"] = 4.0 }),
		mk("leap.every", func(t map[string]any) { t["leap"] = map[string]any{} }),
		mk("leap.unless: needs leap.except", func(t map[string]any) { t["leap"] = map[string]any{"every": 4.0, "unless": 400.0} }),
		mk("leap: unknown field 'evry'", func(t map[string]any) { t["leap"] = map[string]any{"every": 4.0, "evry": 5.0} }),
		mk("leap: the least common multiple", func(t map[string]any) { t["leap"] = map[string]any{"every": 99999.0, "except": 99998.0} }),
		mk("leap: the least common multiple", func(t map[string]any) {
			t["leap"] = map[string]any{"every": 99999.0, "except": 99998.0, "unless": 99997.0}
		}),
		mk("day: must be { hours, minutes, seconds }", func(t map[string]any) { t["day"] = 24.0 }),
		mk("day: must be { hours, minutes, seconds }", func(t map[string]any) { t["day"] = []any{24.0, 60.0} }),
		mk("day: unknown field 'x'", func(t map[string]any) {
			t["day"] = mixed{list: []any{24.0, 60.0, 60.0}, hash: map[string]any{"x": 1.0}}
		}),
		mk("day: at most 1000000 seconds", func(t map[string]any) { t["day"] = []any{1000.0, 1000.0, 2.0}; delete(t, "dayparts") }),
		mk("eras[2]: year must be higher", func(t map[string]any) { t["eras"] = []any{[]any{"a", 5.0}, []any{"b", 5.0}} }),
		mk("eras[2]: year must be higher", func(t map[string]any) { t["eras"] = []any{[]any{"a", 5.0}, []any{"b", 4.0}} }),
		mk("eras[1]: must be { name, year }", func(t map[string]any) { t["eras"] = []any{"x"} }),
		mk("seasons[2]: month must be higher", func(t map[string]any) {
			m1(t)
			t["months"] = []any{mkMonth("A", 10.0, nil), mkMonth("B", 10.0, nil)}
			t["seasons"] = []any{[]any{"s", 2.0}, []any{"t", 1.0}}
		}),
		mk("dayparts[2]: hour must be higher", func(t map[string]any) {
			t["day"] = []any{24.0, 60.0, 60.0}
			t["dayparts"] = []any{[]any{"a", 5.0}, []any{"a", 5.0}}
		}),
		mk("moons[1]: name must match", func(t map[string]any) {
			t["moons"] = []any{mixed{list: []any{pick(r, []any{"Luna", strings.Repeat("x", 25), 5.0, "a b", "1a"}), 100.0}, hash: map[string]any{"phases": []any{"a"}}}}
		}),
		mk("moons[2]: 'a' is listed twice", func(t map[string]any) {
			mo := func() any { return mixed{list: []any{"a", 100.0}, hash: map[string]any{"phases": []any{"a"}}} }
			t["moons"] = []any{mo(), mo()}
		}),
		mk("moons[1].phases: needs at least 1", func(t map[string]any) {
			t["moons"] = []any{mixed{list: []any{"luna", 100.0}, hash: map[string]any{"phases": []any{}}}}
		}),
		mk("moons[1].phases: needs at least 1", func(t map[string]any) { t["moons"] = []any{[]any{"luna", 100.0}} }),
		mk("moons[1]: unknown field 'x'", func(t map[string]any) {
			t["moons"] = []any{mixed{list: []any{"luna", 100.0}, hash: map[string]any{"phases": []any{"a"}, "x": 1.0}}}
		}),
		mk("moons[1]: must be {", func(t map[string]any) { t["moons"] = []any{"luna"} }),
		mk("extra[1]: '", func(t map[string]any) {
			t["extra"] = []any{pick(r, []any{"year", "moon", "season", "daypart", "weekday_name", "era_year"})}
		}),
		mk("extra[2]: 'a' is listed twice", func(t map[string]any) { t["extra"] = []any{"a", "a"} }),
		mk("extra[1]: must match", func(t map[string]any) {
			t["extra"] = []any{pick(r, []any{"A", "a1", 5.0, strings.Repeat("x", 25), "a-b", ""})}
		}),
		mk("fields: must be a function", func(t map[string]any) { t["fields"] = 5.0 }),
		mk("base: unknown calendar", func(t map[string]any) { t["base"] = "nonesuch" }),
		mk("base: bad calendar name", func(t map[string]any) {
			t["base"] = pick(r, []any{"Bad Name", "", strings.Repeat("a", 33), "a/b", "../x", "1a"})
		}),
		mk("add: must be a table of lists", func(t map[string]any) { t["add"] = 5.0 }),
		mk("remove: must be a table of lists", func(t map[string]any) { t["remove"] = "x" }),
		mk("add: unknown field 'mnths'", func(t map[string]any) { t["add"] = map[string]any{"mnths": []any{}} }),
		mk("add.months: must be a list", func(t map[string]any) { t["add"] = map[string]any{"months": 5.0} }),
		mk("remove.months: must be a list of names", func(t map[string]any) { t["remove"] = map[string]any{"months": 5.0} }),
		mk("remove.months[1]: no 'Nothing' to remove", func(t map[string]any) { t["remove"] = map[string]any{"months": []any{"Nothing"}} }),
		mk("remove.week[1]: no", func(t map[string]any) { t["remove"] = map[string]any{"week": []any{5.0}} }),
	}
}

// defects lists every way to break the spec t (a valid random one) with its message prefix.
func defects(t map[string]any, r *rand.Rand) []calDefect {
	var out []calDefect
	for _, n := range mkNumFields(t, r) {
		out = append(out, calDefect{n.path + ":", func(t map[string]any) { n.set(t, n.bad(r)) }})
	}
	for _, n := range mkNameFields() {
		out = append(out, calDefect{n.path + ": name must be", func(t map[string]any) { n.set(t, pick(r, badNames)) }})
	}
	for _, c := range capLists() {
		out = append(out, calDefect{c.path + ": at most", func(t map[string]any) { c.set(t, c.cap+1) }})
	}
	return append(out, shapes(r)...)
}

// boundaries are changes that keep the spec valid, at a limit.
func boundaries(t map[string]any, r *rand.Rand) []func(t map[string]any) {
	var out []func(t map[string]any)
	for _, n := range mkNumFields(t, r) {
		out = append(out, func(t map[string]any) { n.set(t, n.good(r)) })
	}
	for _, n := range mkNameFields() {
		out = append(out, func(t map[string]any) { n.set(t, pick(r, goodNames)) })
	}
	for _, c := range capLists() {
		out = append(out, func(t map[string]any) { c.set(t, c.cap-r.Intn(2)) })
	}
	return append(out,
		func(t map[string]any) {
			t["leap"] = map[string]any{"every": 100000.0, "except": 100000.0, "unless": 100000.0}
		},
		func(t map[string]any) { t["day"] = []any{1000.0, 1000.0, 1.0}; delete(t, "dayparts") },
		func(t map[string]any) {
			t["leap"] = map[string]any{"every": 4.0}
			t["months"] = []any{mkMonth("A", 10.0, 20.0)}
			delete(t, "seasons")
		},
		func(t map[string]any) {
			t["leap"] = map[string]any{"every": 4.0}
			t["months"] = []any{mkMonth("A", 10.0, 5.0)}
			delete(t, "seasons")
		},
		func(t map[string]any) {
			t["leap"] = map[string]any{"every": 4.0}
			t["months"] = []any{mkMonth("A", 10.0, nil)}
			delete(t, "seasons")
		},
		func(t map[string]any) {
			t["dayparts"] = []any{[]any{"a", 5.0}, []any{"a", 6.0}}
			t["day"] = []any{24.0, 60.0, 60.0}
		},
		func(t map[string]any) { t["extra"] = []any{"holy_day", "a_b"} },
	)
}

func (l *CalendarConfigLaw) Actions() []lexlegis.ActionDef {
	seed := lexlegis.In("seed", gen.Int(0, 1<<30))
	return []lexlegis.ActionDef{
		lexlegis.Action("valid", lexlegis.Inputs{seed}, func(seed int) {
			r := rand.New(rand.NewSource(int64(seed)))
			c := randomLaw(r)
			l.setSlot(1, c) // accepted
			for _, s := range []int64{0, c.secsOf(r, 2), c.secsOf(r, 3), c.secsOf(r, 5)} {
				if got, want := l.call("fields", lua.LNumber(1), lua.LNumber(s)), c.fieldsStr(s); got != want {
					l.fail("accepted calendar, fields(%d): got %q, want %q", s, got, want)
				}
			}
			l.st.valid++
		}),
		lexlegis.Action("at_a_limit", lexlegis.Inputs{seed, lexlegis.In("game", gen.Int(0, 1))}, func(seed, game int) {
			r := rand.New(rand.NewSource(int64(seed)))
			t := randomLaw(r).tree()
			b := boundaries(t, r)
			b[r.Intn(len(b))](t)
			if game == 1 {
				t["fields"] = luaFn{}
			}
			l.verdict(t, game == 1, nil)
			l.st.boundary++
		}),
		lexlegis.Action("one_mistake", lexlegis.Inputs{seed, lexlegis.In("game", gen.Int(0, 1))}, func(seed, game int) {
			r := rand.New(rand.NewSource(int64(seed)))
			t := randomLaw(r).tree()
			d := defects(t, r)
			x := d[r.Intn(len(d))]
			x.apply(t)
			l.verdict(t, game == 1, []string{x.want})
			l.st.one++
		}),
		// the two sides of every limit, one field at a time: the limit itself is accepted and one past it is refused
		lexlegis.Action("both_sides_of_a_limit", lexlegis.Inputs{seed, lexlegis.In("field", gen.Int(0, 29))}, func(seed, field int) {
			r := rand.New(rand.NewSource(int64(seed)))
			l.edges(randomLaw(r).tree(), r, field)
			l.st.edges++
		}),
		lexlegis.Action("two_mistakes", lexlegis.Inputs{seed, lexlegis.In("game", gen.Int(0, 1))}, func(seed, game int) {
			r := rand.New(rand.NewSource(int64(seed)))
			t := randomLaw(r).tree()
			d := defects(t, r)
			a, b := d[r.Intn(len(d))], d[r.Intn(len(d))]
			a.apply(t)
			// a limit that depends on another field (a season month on the month count, a daypart on the day
			// length, leap on months) can be made valid again by the second mistake: then only the first counts.
			if !ccLinked(a.want, b.want) {
				b.apply(t)
				l.verdict(t, game == 1, []string{a.want, b.want})
			} else {
				l.verdict(t, game == 1, []string{a.want})
			}
			l.st.two++
		}),
		lexlegis.Action("hook_outside_game", lexlegis.Inputs{seed, lexlegis.In("game", gen.Int(0, 1))}, func(seed, game int) {
			r := rand.New(rand.NewSource(int64(seed)))
			t := randomLaw(r).tree()
			t["fields"] = luaFn{}
			if game == 1 {
				l.verdict(t, true, nil)
			} else {
				l.verdict(t, false, nil)
			}
			l.st.hook++
		}),
		lexlegis.Action("not_a_table", lexlegis.Inputs{lexlegis.In("which", gen.Int(0, 6))}, func(which int) {
			vals := []any{nil, 5.0, "x", true, luaFn{}, math.NaN(), ""}
			got := l.call("set", lua.LNumber(1), goToLua(l.rt.L, vals[which], nil), lua.LFalse)
			want := fmt.Sprintf("ERR calendar: expected a table, got %s", map[int]string{0: "nil", 1: "number", 2: "string", 3: "boolean", 4: "function", 5: "number", 6: "string"}[which])
			if got != want {
				l.fail("check(%v): got %q, want %q", vals[which], got, want)
			}
			l.st.wholeSpec++
		}),
		lexlegis.Action("extras_hook", lexlegis.Inputs{seed}, func(seed int) { l.extras(rand.New(rand.NewSource(int64(seed)))) }),
	}
}

func (l *CalendarConfigLaw) edges(base map[string]any, r *rand.Rand, field int) {
	copyTree := func() map[string]any {
		t := map[string]any{}
		for k, v := range base {
			t[k] = v
		}
		return t
	}
	type try struct {
		set  func(t map[string]any)
		want string // "" accepted
	}
	var tries []try
	nums, names, caps := mkNumFields(base, r), mkNameFields(), capLists()
	switch {
	case field < len(nums):
		n := nums[field]
		for _, v := range []float64{n.lo - 1, n.lo, n.hi, n.hi + 1} {
			want := ""
			if v < n.lo || v > n.hi {
				want = n.path + ":"
			}
			tries = append(tries, try{func(t map[string]any) { n.set(t, v) }, want})
		}
	case field < len(nums)+len(names):
		n := names[field-len(nums)]
		for _, v := range []string{"", "x", strings.Repeat("x", 24), strings.Repeat("x", 25)} {
			want := ""
			if len(v) == 0 || len(v) > 24 {
				want = n.path + ": name must be"
			}
			tries = append(tries, try{func(t map[string]any) { n.set(t, v) }, want})
		}
	default:
		c := caps[(field-len(nums)-len(names))%len(caps)]
		for _, k := range []int{c.cap - 1, c.cap, c.cap + 1} {
			want := ""
			if k > c.cap {
				want = c.path + ": at most"
			}
			tries = append(tries, try{func(t map[string]any) { c.set(t, k) }, want})
		}
	}
	for _, x := range tries {
		t := copyTree()
		x.set(t)
		var wants []string
		if x.want != "" {
			wants = []string{x.want}
		}
		l.verdict(t, false, wants)
	}
}

// verdict runs the spec and compares: no wants means accepted, else a message starting with one
// of the prefixes. A hook outside game/ is always a refusal as well.
func (l *CalendarConfigLaw) verdict(t map[string]any, game bool, wants []string) {
	if t["fields"] != nil && !game {
		wants = append(wants, "fields: only")
	}
	before := l.h.m["time_config_errors/calendar"]
	got := l.call("set", lua.LNumber(1), calLua(l.rt.L, t), map[bool]lua.LValue{true: lua.LTrue, false: lua.LFalse}[game])
	if l.h.m["time_config_errors/calendar"] != before { // check() is the silent validator
		l.fail("Calendar.check counted an error (it must stay silent): %s", got)
	}
	if len(wants) == 0 {
		if got != "OK" {
			l.fail("a valid spec was refused: %s\n  %v", got, t)
		}
		l.st.accepted++
		return
	}
	l.st.rejected++
	for _, w := range wants {
		if strings.HasPrefix(got, "ERR calendar: "+w) {
			l.st.seen[w]++
			return
		}
	}
	l.fail("expected a refusal starting %q, got %q\n  %v", wants, got, t)
}

// extras: the hook of a game calendar returns hostile tables and cal:extras keeps exactly the
// string values of at most 64 bytes under names listed in `extra`, and never changes the fields.
func (l *CalendarConfigLaw) extras(r *rand.Rand) {
	t := shippedSimple().tree()
	listed := []string{"holy_day", "tide", "x"}
	t["extra"] = strs(listed[:1+r.Intn(3)])
	ret := map[string]any{}
	want := map[string]string{}
	allowed := map[string]bool{}
	for _, n := range t["extra"].([]any) {
		allowed[n.(string)] = true
	}
	for i, n := 0, r.Intn(7); i < n; i++ {
		name := pick(r, []string{"holy_day", "tide", "x", "year", "other", "moon", "holy_day2"})
		var v any
		var ok bool
		switch r.Intn(5) {
		case 0:
			v, ok = "ok", true
		case 1:
			v, ok = strings.Repeat("v", 64), true
		case 2:
			v = strings.Repeat("v", 65)
		case 3:
			v = 5.0
		default:
			v = pick(r, []any{true, map[string]any{}, luaFn{}})
		}
		ret[name] = v
		if s, isStr := v.(string); isStr && ok && allowed[name] && len(s) <= 64 {
			want[name] = s
		} else {
			delete(want, name)
		}
	}
	mode := r.Intn(6) // 0..3 return the table, 4 returns a non-table, 5 raises
	hook := l.rt.L.NewFunction(func(L *lua.LState) int {
		f := L.CheckTable(1)
		f.RawSetString("year", lua.LNumber(-1)) // a hook may scribble on its copy
		if m, ok := f.RawGetString("moon").(*lua.LTable); ok {
			m.RawSetString("zz", lua.LString("scribble"))
		}
		switch mode {
		case 5:
			L.RaiseError("boom")
		case 4:
			L.Push(lua.LString("not a table"))
		default:
			L.Push(calLua(L, ret))
		}
		return 1
	})
	spec := calLua(l.rt.L, t).(*lua.LTable)
	spec.RawSetString("fields", hook)
	if got := l.call("set", lua.LNumber(1), spec, lua.LTrue); got != "OK" {
		l.fail("hook calendar refused: %s", got)
		return
	}
	failed, dropped := l.h.m["time_hook_failures/fields"], l.h.m["time_hook_failures/dropped"]
	got := l.call("extras", lua.LNumber(1), lua.LNumber(86400*int64(1+r.Intn(500))))
	// metrics: a hook that raises or returns a non-table is one failure; dropped names are counted
	wantFailed, wantDropped := 0.0, 0.0
	if mode >= 4 {
		wantFailed = 1
	} else {
		wantDropped = float64(len(ret) - len(want))
	}
	if gf, gd := l.h.m["time_hook_failures/fields"]-failed, l.h.m["time_hook_failures/dropped"]-dropped; gf != wantFailed || gd != wantDropped {
		l.fail("hook metrics: failures +%v (want %v), dropped +%v (want %v)", gf, wantFailed, gd, wantDropped)
	}
	if mode >= 4 {
		want = map[string]string{}
		l.st.hookEmpty++
	}
	exp := canon(func() any {
		m := map[string]any{}
		for k, v := range want {
			m[k] = v
		}
		return m
	}())
	if got != exp+"|ok" {
		l.fail("extras: got %q, want %q (hook returned %v, mode %d)", got, exp+"|ok", ret, mode)
	}
	l.st.extras++
	if len(ret) > len(want) && mode < 4 {
		l.st.hookDropped++
	}
}

func (l *CalendarConfigLaw) Check(c *lexlegis.C) { c.Verify(l.bad == "", "%s", l.bad) }

func TestCalendarConfigLaw(t *testing.T) {
	w := newCalWorld(t)
	st := &calTally{seen: map[string]int{}}
	short := func() bool {
		return st.valid < 20 || st.edges < 30 || st.boundary < 40 || st.one < 60 || st.two < 20 || st.hook < 10 || st.extras < 20 || st.wholeSpec < 10 ||
			st.rejected < 80 || st.accepted < 50 || st.hookDropped < 5 || st.hookEmpty < 3 || len(st.seen) < 55
	}
	reach(t, func() { lexlegis.Run(t, func() *CalendarConfigLaw { return &CalendarConfigLaw{calWorld: w, st: st} }) }, func() bool { return !short() })
	t.Logf("calendar config law: %+v", *st)
	if st.valid < 20 || st.edges < 30 || st.boundary < 40 || st.one < 60 || st.two < 20 || st.hook < 10 || st.extras < 20 || st.wholeSpec < 10 ||
		st.rejected < 80 || st.accepted < 50 || st.hookDropped < 5 || st.hookEmpty < 3 {
		t.Errorf("the law did not reach every action often enough: %+v", *st)
	}
	// many different refusals were reached, not one over and over
	if len(st.seen) < 55 {
		t.Errorf("only %d kinds of refusal were reached: %v", len(st.seen), st.seen)
	}
}

// ccLinked says whether the two defects touch fields that limit each other.
func ccLinked(a, b string) bool {
	root := func(w string) string {
		if i := strings.IndexAny(w, "[.:"); i >= 0 {
			w = w[:i]
		}
		return w
	}
	dep := map[string]bool{"months": true, "seasons": true, "day": true, "dayparts": true, "leap": true}
	ra, rb := root(a), root(b)
	return ra != rb && dep[ra] && dep[rb] || ra == rb && dep[ra]
}
