package luart

import (
	"fmt"
	"math/rand/v2" // nosemgrep: go.lang.security.audit.crypto.math_random.math-random-used -- seeded on purpose, so a failing law replays
	"strconv"
	"strings"
	"testing"

	"github.com/quodlex/lexlegis-go"
	"github.com/quodlex/lexlegis-go/gen"
)

// AccuracyLaw: the units behind the time and date verbs (lode/util/timefmt.lua, doc/lib/calendar.md
// "How exact the time is"), against a model written here from the format grammar of the doc, not
// from the Lua:
//
//	config     the game's calendar config written (valid and hostile level lists and sentences) and
//	           read back: a bad list falls back to the shipped levels, each bad sentence to its own
//	           shipped one, and the reasons are counted
//	effective  the level shown for a pref and a ceiling (names of levels, junk, nothing): the less
//	           exact of the two, a ceiling that is not a level fails closed, a pref that is not one
//	           counts as the first, and every fallback is counted
//	validate   random formats (valid and hostile) are accepted or refused with the model's reason
//	validate_name  token names of every length around the 24 and 29 limits
//	needs_extra    (with every validate) only a valid format with an extra token needs the hook
//	render     random valid formats with random fields (hostile words, missing moons and extras):
//	           every value is escaped and a format whose tokens are all empty says nothing

var acShipped = []string{"exact", "minute", "hour", "daypart", "season", "none"}

type acLevelSet struct {
	id, src string
	ok      bool
	names   []string
}

func acSixteen(n int) string {
	var b strings.Builder
	b.WriteString("{")
	for i := range n {
		fmt.Fprintf(&b, ` { name = "l%c" },`, 'a'+i)
	}
	return b.String() + " }"
}

var acLevelSets = []acLevelSet{
	{"none", "", true, acShipped},
	{"three", `{ { name = "hi", time = "Day {day:03}.", date = "{year}" }, { name = "mid", time = "{daypart}" }, { name = "lo" } }`, true, []string{"hi", "mid", "lo"}},
	{"one", `{ { name = "only" } }`, true, []string{"only"}},
	{"sixteen", acSixteen(16), true, strings.Split("la,lb,lc,ld,le,lf,lg,lh,li,lj,lk,ll,lm,ln,lo,lp", ",")},
	{"name24", `{ { name = "` + strings.Repeat("a", 24) + `" } }`, true, []string{strings.Repeat("a", 24)}},
	{"fmt120", `{ { name = "x", time = "` + strings.Repeat("a", 120) + `" } }`, true, []string{"x"}},
	{"seventeen", acSixteen(17), false, nil},
	{"name25", `{ { name = "` + strings.Repeat("a", 25) + `" } }`, false, nil},
	{"fmt121", `{ { name = "x", time = "` + strings.Repeat("a", 121) + `" } }`, false, nil},
	{"dup", `{ { name = "x" }, { name = "x" } }`, false, nil},
	{"caps", `{ { name = "Hi" } }`, false, nil},
	{"badpad", `{ { name = "x", time = "{hour:9}" } }`, false, nil},
	{"badtoken", `{ { name = "x", time = "{Hour}" } }`, false, nil},
	{"badkey", `{ { name = "x", tim = "y" } }`, false, nil},
	{"number", `{ { name = "x", time = 5 } }`, false, nil},
	{"control", `{ { name = "x", date = "a\nb" } }`, false, nil},
	{"notlist", `5`, false, nil},
	{"empty", `{}`, false, nil},
}

var acLevelIDs = func() []string {
	var ids []string
	for _, s := range acLevelSets {
		ids = append(ids, s.id)
		if !s.ok { // the hostile ones are as likely as the good ones
			ids = append(ids, s.id)
		}
	}
	return ids
}()

type acTextSet struct {
	id, src             string
	off, noTime, noDate string // what Timefmt.text says; "" is the shipped sentence
	whys                int
}

var acTexts = [3]string{"You do not keep track of the time.", "You cannot tell the time.", "You cannot tell the date."}

var acTextSets = []acTextSet{
	{"none", "", "", "", "", 0},
	{"all", `{ off = "A", no_time = "B", no_date = "C" }`, "A", "B", "C", 0},
	{"partial", `{ off = "Only off" }`, "Only off", "", "", 0},
	{"len120", `{ off = "` + strings.Repeat("o", 120) + `" }`, strings.Repeat("o", 120), "", "", 0},
	{"len1", `{ no_date = "x" }`, "", "", "x", 0},
	{"len0", `{ off = "" }`, "", "", "", 1},
	{"len121", `{ off = "` + strings.Repeat("o", 121) + `" }`, "", "", "", 1},
	{"control", `{ no_time = "a\tb" }`, "", "", "", 1},
	{"number", `{ no_time = 5, no_date = "ok" }`, "", "", "ok", 1},
	{"unknown", `{ no_dat = "x", off = "fine" }`, "fine", "", "", 1},
	{"notable", `5`, "", "", "", 1},
	{"mixed", `{ off = "", no_time = "ok", zzz = "x", no_date = 5 }`, "", "ok", "", 3},
}

type AccuracyLaw struct {
	arBase
	names []string // the levels now in force
	why   bool     // the shipped levels stand in for a bad list
	text  *acTextSet
	fb    float64 // time_fallbacks/level
}

func (l *AccuracyLaw) Runs() int       { return 25 }
func (l *AccuracyLaw) MaxActions() int { return 24 }

func (l *AccuracyLaw) Given() error {
	l.bad = ""
	l.h = arHost(l.t, l.st, map[string]string{"game/config/calendar.lua": "return {}"}, nil)
	l.names, l.why, l.text, l.fb = acShipped, false, &acTextSets[0], 0
	return nil
}

func (l *AccuracyLaw) AfterRun() error {
	if l.h != nil {
		_ = l.h.rt.Close()
		l.h = nil
	}
	return nil
}

const acPre = `local F = load_object("lode/util/timefmt")
`

func (l *AccuracyLaw) config(lv, tx string) {
	var ls *acLevelSet
	for i := range acLevelSets {
		if acLevelSets[i].id == lv {
			ls = &acLevelSets[i]
		}
	}
	var ts *acTextSet
	for i := range acTextSets {
		if acTextSets[i].id == tx {
			ts = &acTextSets[i]
		}
	}
	src := "return {"
	if ls.src != "" {
		src += " levels = " + ls.src + ","
	}
	if ts.src != "" {
		src += " text = " + ts.src + ","
	}
	write(l.t, l.h.dir, "game/config/calendar.lua", src+" }")
	arEv(l.h, `update("game/config/calendar") return 1`)
	l.names, l.why, l.text = ls.names, !ls.ok, ts
	if !ls.ok {
		l.names = acShipped
	}
	l.st.hit("config/levels/" + map[bool]string{true: "ok", false: "bad"}[ls.ok])
	l.st.hit("config/text/" + map[bool]string{true: "ok", false: "bad"}[ts.whys == 0])
	l.read()
}

// read compares the levels and sentences the lib gives with the model.
func (l *AccuracyLaw) read() {
	got := arEv(l.h, acPre+`local L, why = F.levels()
local n = {}
for _, v in ipairs(L) do n[#n + 1] = v.name end
return table.concat(n, ",") .. "|" .. tostring(why ~= nil)`)
	if want := strings.Join(l.names, ",") + "|" + strconv.FormatBool(l.why); got != want {
		l.failf("levels: got %q, want %q", got, want)
	}
	pick := func(v, shipped string) string {
		if v == "" {
			return shipped
		}
		return v
	}
	t := l.text
	got = arEv(l.h, acPre+`local t, w = F.text()
return t.off .. "|" .. t.no_time .. "|" .. t.no_date .. "|" .. #w`)
	if want := fmt.Sprintf("%s|%s|%s|%d", pick(t.off, acTexts[0]), pick(t.noTime, acTexts[1]), pick(t.noDate, acTexts[2]), t.whys); got != want {
		l.failf("text %s: got %q, want %q", t.id, got, want)
	}
}

// effective: the less exact of the two levels, in the model's own terms.
func (l *AccuracyLaw) effective(pref, ceil string) {
	idx := func(n string) int {
		for i, v := range l.names {
			if v == n {
				return i
			}
		}
		return -1
	}
	pi, ci := idx(pref), 0
	if pi < 0 {
		pi = 0
	}
	hasCeil := ceil != "<nil>"
	if hasCeil {
		ci = idx(ceil)
		if ci < 0 {
			ci = len(l.names) - 1 // fails closed
		}
	}
	if idx(pref) < 0 || hasCeil && idx(ceil) < 0 {
		l.fb++
		l.st.hit("effective/fallback")
	}
	want := l.names[max(pi, ci)]
	cs := "nil"
	if hasCeil {
		cs = acLua(ceil)
	}
	got := arEv(l.h, acPre+`return F.effective(F.levels(), `+acLua(pref)+`, `+cs+`).name`)
	if got != want {
		l.failf("effective(%q, %q) in %v: got %q, want %q", pref, ceil, l.names, got, want)
	}
	if hasCeil && idx(ceil) >= 0 && idx(got) < idx(ceil) {
		l.failf("effective(%q, %q) = %q is finer than the ceiling", pref, ceil, got)
	}
	if got := l.h.metric("time_fallbacks/level"); got != l.fb {
		l.failf("time_fallbacks/level = %v, want %v", got, l.fb)
	}
	switch {
	case hasCeil && idx(ceil) >= 0 && ci > pi:
		l.st.hit("effective/ceiling_wins")
	case idx(pref) >= 0 && pi > ci:
		l.st.hit("effective/pref_wins")
	}
	l.st.hit("effective")
}

// needsExtra: only a format that parses and has an extra token needs the calendar's hook.
func (l *AccuracyLaw) needsExtra(f string) {
	parts, why := acParse(f)
	want := false
	for _, p := range parts {
		want = want || why == "" && p.kind == "extra"
	}
	got := arEv(l.h, acPre+fmt.Sprintf(`return tostring(F.needs_extra(%s))`, acLua(f)))
	if got != strconv.FormatBool(want) {
		l.failf("needs_extra(%q): got %s, want %v", f, got, want)
	}
	l.st.hit("needs_extra/" + strconv.FormatBool(want))
}

// validateName: the length limits of a token name (24 for an extra, 29 for a moon.<name>) at, one
// under and one over the edge, and a name the grammar says is a field already.
func (l *AccuracyLaw) validateName(n int, shape string) {
	var f string
	switch shape {
	case "extra":
		f = "{" + strings.Repeat("x", n) + "}"
	case "moon":
		f = "{moon." + strings.Repeat("x", n) + "}"
	default:
		f = "{" + strings.Repeat("x", n) + ":02}"
	}
	_, why := acParse(f)
	want := "nil"
	if why != "" {
		want = "levels: level 'a' time: " + why
	}
	got := arEv(l.h, acPre+fmt.Sprintf(`return tostring((F.validate({ { name = "a", time = %s } })))`, acLua(f)))
	if got != want {
		l.failf("validate(%q): got %q, want %q", f, got, want)
	}
	l.needsExtra(f)
	l.st.hit("name/" + shape + "/" + map[bool]string{true: "ok", false: "refused"}[why == ""])
}

func (l *AccuracyLaw) validate(seed int, hostile bool) {
	f := acFormat(rand.New(rand.NewPCG(uint64(seed), 7)), hostile)
	_, why := acParse(f)
	want := "nil"
	if why != "" {
		want = "levels: level 'a' time: " + why
	}
	got := arEv(l.h, acPre+fmt.Sprintf(`return tostring((F.validate({ { name = "a", time = %s } })))`, acLua(f)))
	if got != want {
		l.failf("validate(%q): got %q, want %q", f, got, want)
	}
	l.needsExtra(f)
	// the date format goes through the same check
	got = arEv(l.h, acPre+fmt.Sprintf(`return tostring((F.validate({ { name = "a", date = %s } })))`, acLua(f)))
	if why != "" {
		want = "levels: level 'a' date: " + why
	}
	if got != want {
		l.failf("validate date(%q): got %q, want %q", f, got, want)
	}
	if why == "" {
		l.st.hit("validate/accepted")
	} else {
		l.st.hit("validate/rejected/" + acKind(why))
	}
}

// validatePad: only a number takes :01 to :06, whatever else is written after the colon.
func (l *AccuracyLaw) validatePad(n int, token string) {
	f := fmt.Sprintf("{%s:%02d}", token, n)
	_, why := acParse(f)
	want := "nil"
	if why != "" {
		want = "levels: level 'a' time: " + why
	}
	got := arEv(l.h, acPre+fmt.Sprintf(`return tostring((F.validate({ { name = "a", time = %s } })))`, acLua(f)))
	if got != want {
		l.failf("validate(%q): got %q, want %q", f, got, want)
	}
	l.needsExtra(f)
	l.st.hit("pad/" + map[bool]string{true: "ok", false: "refused"}[why == ""])
}

type acVal struct {
	s    string
	n    float64
	kind byte // 's' 'n' 0 (missing)
}

func (l *AccuracyLaw) render(seed int) {
	rng := rand.New(rand.NewPCG(uint64(seed), 11))
	f := acFormat(rng, false)
	parts, why := acParse(f)
	if why != "" {
		l.failf("the generator made a bad format %q: %s", f, why)
		return
	}
	nums := map[string]float64{"year": 0, "era_year": 0, "month": 0, "day": 0, "weekday": 0, "hour": 0, "minute": 0, "second": 0}
	var src strings.Builder
	src.WriteString("local f = {")
	for _, k := range []string{"year", "era_year", "month", "day", "weekday", "hour", "minute", "second"} {
		nums[k] = float64(rng.IntN(100000))
		if rng.IntN(5) == 0 {
			nums[k] = float64(rng.IntN(10))
		}
		fmt.Fprintf(&src, " %s = %v,", k, nums[k])
	}
	words := map[string]string{}
	pool := []string{"", "plain", "a{b", "{red}", "x}y", "{{", "{reader}hi{/reader}", "é", "{"}
	for _, k := range []string{"era", "month_name", "weekday_name", "daypart", "season"} {
		words[k] = pool[rng.IntN(len(pool))]
		fmt.Fprintf(&src, " %s = %s,", k, acLua(words[k]))
	}
	moon := map[string]acVal{}
	haveMoon := rng.IntN(3) > 0
	if haveMoon {
		src.WriteString(" moon = {")
		for _, k := range []string{"red", "a1"} {
			if rng.IntN(3) > 0 {
				moon[k] = acVal{s: pool[rng.IntN(len(pool))], kind: 's'}
				fmt.Fprintf(&src, " %s = %s,", k, acLua(moon[k].s))
			}
		}
		src.WriteString(" },")
	}
	src.WriteString(" }\nlocal e = ")
	extra := map[string]acVal{}
	haveExtra := rng.IntN(3) > 0
	if haveExtra {
		src.WriteString("{")
		for _, k := range []string{"feast", "x_y"} {
			switch rng.IntN(3) {
			case 0:
				extra[k] = acVal{s: pool[rng.IntN(len(pool))], kind: 's'}
				fmt.Fprintf(&src, " %s = %s,", k, acLua(extra[k].s))
			case 1:
				extra[k] = acVal{n: float64(rng.IntN(1000)), kind: 'n'}
				fmt.Fprintf(&src, " %s = %v,", k, extra[k].n)
			}
		}
		src.WriteString(" }")
	} else {
		src.WriteString("nil")
	}
	got := arEv(l.h, acPre+src.String()+"\nreturn F.render("+acLua(f)+", f, e)")
	// the model
	var out strings.Builder
	tokens, filled := 0, 0
	for _, p := range parts {
		if p.name == "" {
			out.WriteString(strings.ReplaceAll(p.lit, "{", "{{"))
			continue
		}
		tokens++
		var v string
		switch p.kind {
		case "number":
			v = fmt.Sprintf("%0*d", max(p.pad, 1), int64(nums[p.name]))
		case "word":
			v = words[p.name]
		case "moon":
			v = acShow(moon[p.name[5:]])
		default:
			v = acShow(extra[p.name])
		}
		if v != "" {
			filled++
		}
		out.WriteString(strings.ReplaceAll(v, "{", "{{"))
	}
	want := out.String()
	if len(parts) == 0 || tokens > 0 && filled == 0 {
		want = ""
		l.st.hit("render/empty")
	} else if tokens > 0 {
		l.st.hit("render/filled")
	}
	if got != want {
		l.failf("render(%q): got %q, want %q (fields %s)", f, got, want, src.String())
	}
	if strings.Contains(want, "{red}") && !strings.Contains(want, "{{red}") {
		l.failf("render(%q) lets markup through: %q", f, got)
	}
}

func acShow(v acVal) string {
	switch v.kind {
	case 's':
		return v.s
	case 'n':
		return strconv.FormatFloat(v.n, 'f', 0, 64)
	}
	return ""
}

func (l *AccuracyLaw) Actions() []lexlegis.ActionDef {
	// the names in force are likelier than junk, so the pref and the ceiling often are real levels
	pool := func() []string {
		p := append([]string{}, l.names...)
		p = append(p, l.names...)
		return append(p, "junk", "", "Exact", "<nil>", "exact", "none")
	}
	ceil := func() []string { return append(pool(), "<nil>", "<nil>") }
	return []lexlegis.ActionDef{
		lexlegis.Action("config", lexlegis.Inputs{lexlegis.In("levels", gen.Choice(acLevelIDs)),
			lexlegis.In("text", gen.Choice(func() []string {
				var ids []string
				for _, t := range acTextSets {
					ids = append(ids, t.id)
				}
				return ids
			}()))}, l.config),
		lexlegis.Action("effective", lexlegis.Inputs{lexlegis.In("pref", gen.Choice(pool)), lexlegis.In("ceiling", gen.Choice(ceil))}, l.effective),
		lexlegis.Action("validate", lexlegis.Inputs{lexlegis.In("seed", gen.Int(0, 1<<30)), lexlegis.In("hostile", gen.Choice([]bool{true, true, true, false}))}, l.validate),
		lexlegis.Action("validate_pad", lexlegis.Inputs{lexlegis.In("n", gen.Int(0, 12)), lexlegis.In("token", gen.Choice([]string{"hour", "year", "month_name", "feast", "moon.red"}))}, l.validatePad),
		lexlegis.Action("validate_name", lexlegis.Inputs{lexlegis.In("n", gen.Int(1, 32)), lexlegis.In("shape", gen.Choice([]string{"extra", "moon", "padded"}))}, l.validateName),
		lexlegis.Action("render", lexlegis.Inputs{lexlegis.In("seed", gen.Int(0, 1<<30))}, l.render),
	}
}

func (l *AccuracyLaw) Check(c *lexlegis.C) {
	c.Verify(l.bad == "", "%s (log %q)", l.bad, l.h.sink.lines)
}

func TestAccuracyLaw(t *testing.T) {
	st := &arStats{n: map[string]int{}}
	arNeed(t, st, "AccuracyLaw", func() { lexlegis.Run(t, func() *AccuracyLaw { return &AccuracyLaw{arBase: arBase{t: t, st: st}} }) }, "config/levels/ok", "config/levels/bad", "config/text/ok", "config/text/bad",
		"effective", "effective/fallback", "effective/ceiling_wins", "effective/pref_wins",
		"validate/accepted", "validate/rejected/bad", "validate/rejected/padding", "validate/rejected/unknown", "validate/rejected/lone",
		"validate/rejected/control", "validate/rejected/longer", "render/empty", "render/filled", "pad/ok", "pad/refused",
		"needs_extra/true", "needs_extra/false", "name/extra/ok", "name/extra/refused", "name/moon/ok", "name/moon/refused")
}

// ---- the model of the format grammar ----

type acPart struct {
	lit, name, kind string
	pad             int
}

var (
	acNumber = map[string]bool{"year": true, "era_year": true, "month": true, "day": true, "weekday": true, "hour": true, "minute": true, "second": true}
	acWord   = map[string]bool{"era": true, "month_name": true, "weekday_name": true, "daypart": true, "season": true}
)

func acAlnum(c byte) bool {
	return c >= '0' && c <= '9' || c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z'
}

func acLower(s string, extra func(byte) bool) bool {
	if s == "" || s[0] < 'a' || s[0] > 'z' {
		return false
	}
	for i := 1; i < len(s); i++ {
		if (s[i] < 'a' || s[i] > 'z') && s[i] != '_' && !extra(s[i]) {
			return false
		}
	}
	return true
}

func acShort(s string) string {
	if len(s) > 40 {
		return s[:40]
	}
	return s
}

// acParse reads a format by the grammar of doc/lib/calendar.md; why is the reason it is refused.
func acParse(f string) ([]acPart, string) {
	if len(f) > 120 {
		return nil, "longer than 120 characters"
	}
	for i := range len(f) {
		if f[i] < 32 || f[i] == 127 {
			return nil, "has a control character"
		}
	}
	var parts []acPart
	var lit strings.Builder
	flush := func() {
		if lit.Len() > 0 {
			parts = append(parts, acPart{lit: lit.String()})
			lit.Reset()
		}
	}
	for i := 0; i < len(f); {
		c := f[i]
		switch {
		case strings.HasPrefix(f[i:], "{{") || strings.HasPrefix(f[i:], "}}"):
			lit.WriteByte(c)
			i += 2
		case c == '}':
			return nil, fmt.Sprintf("a lone } at %d (write }} for a brace)", i+1)
		case c == '{':
			j := i + 1
			for j < len(f) && (acAlnum(f[j]) || f[j] == '_' || f[j] == '.') {
				j++
			}
			name, pad, hasPad := f[i+1:j], "", false
			if j < len(f) && f[j] == ':' && j > i+1 {
				k := j + 1
				for k < len(f) && acAlnum(f[k]) {
					k++
				}
				pad, hasPad, j = f[j+1:k], true, k
			}
			if name == "" || j >= len(f) || f[j] != '}' {
				return nil, fmt.Sprintf("a bad { at %d (write {{ for a brace)", i+1)
			}
			var kind string
			switch {
			case acNumber[name]:
				kind = "number"
			case acWord[name]:
				kind = "word"
			case strings.HasPrefix(name, "moon.") && len(name) <= 29 && acLower(name[5:], func(c byte) bool { return c >= '0' && c <= '9' }):
				kind = "moon"
			case len(name) <= 24 && name != "moon" && acLower(name, func(byte) bool { return false }):
				kind = "extra"
			default:
				return nil, "unknown field '" + acShort(name) + "'"
			}
			p := acPart{name: name, kind: kind}
			if hasPad {
				if kind != "number" || len(pad) != 2 || pad[0] != '0' || pad[1] < '1' || pad[1] > '6' {
					return nil, "bad padding ':" + acShort(pad) + "' (only a number takes :01 to :06)"
				}
				p.pad = int(pad[1] - '0')
			}
			flush()
			parts = append(parts, p)
			i = j + 1
		default:
			lit.WriteByte(c)
			i++
		}
	}
	flush()
	return parts, ""
}

var (
	acGoodPieces = []string{"a", " ", "It is ", "{{", "}}", "é", "-", ".", "x{{y", ":", "{hour}", "{hour:02}", "{year:06}", "{day:01}",
		"{minute:03}", "{month}", "{era_year:04}", "{month_name}", "{daypart}", "{season}", "{era}", "{weekday_name}", "{moon.red}",
		"{moon.a1}", "{feast}", "{x_y}", "{{{day}}}"}
	acBadPieces = []string{"{", "}", "{}", "{Hour}", "{hour:7}", "{hour:}", "{hour:00}", "{hour:07}", "{month_name:02}", "{moon}", "{moon.}",
		"{moon.Red}", "{moon.1x}", "{feast:02}", "{a b}", "\x01", "\x7f", "{hour:0a}", "{hour:+2}", "{hour", "}x", "a}", "}{hour}", "x } y", "{" + strings.Repeat("x", 41) + "}",
		"{" + strings.Repeat("x", 25) + "}", "{moon." + strings.Repeat("x", 25) + "}", "{hours}", "{Day}", "{hour:ab}", "{:02}", "{day:02:03}", "\x01", "\x1f", "\x7f", "a\x02b", "\x01"}
)

func acFormat(rng *rand.Rand, hostile bool) string {
	var b strings.Builder
	for range rng.IntN(7) {
		if hostile && rng.IntN(3) == 0 {
			b.WriteString(acBadPieces[rng.IntN(len(acBadPieces))])
		} else {
			b.WriteString(acGoodPieces[rng.IntN(len(acGoodPieces))])
		}
	}
	if hostile && rng.IntN(10) == 0 {
		b.WriteString(strings.Repeat("a", 121))
	}
	return b.String()
}

// acLua writes s as a Lua 5.1 string literal.
func acLua(s string) string {
	var b strings.Builder
	b.WriteByte('"')
	for i := range len(s) {
		c := s[i]
		if c < 32 || c > 126 || c == '"' || c == '\\' {
			fmt.Fprintf(&b, "\\%03d", c)
		} else {
			b.WriteByte(c)
		}
	}
	b.WriteByte('"')
	return b.String()
}

func acKind(why string) string {
	for _, k := range []string{"padding", "lone", "unknown", "control", "longer", "bad {"} {
		if strings.Contains(why, k) {
			return strings.Fields(k)[0]
		}
	}
	return "other"
}
