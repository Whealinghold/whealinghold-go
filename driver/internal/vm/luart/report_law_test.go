package luart

import (
	"encoding/json"
	"fmt"
	"math"
	"math/rand" // nosemgrep: go.lang.security.audit.crypto.math_random.math-random-used -- seeded on purpose, so a failing law replays
	"os"
	"path/filepath"
	"slices"
	"sort"
	"strconv"
	"strings"
	"testing"
	"unicode/utf8"

	"github.com/quodlex/lexlegis-go"
	"github.com/quodlex/lexlegis-go/gen"

	"github.com/Whealinghold/whealinghold-go/driver/internal/vm"
)

// ReportLaw (S54, S60, R63 to R66, R71): random events, round lengths, report-length settings, client
// widths and reader modes go through lode/util/report.lua, and a model written here from the PRD says
// what the listener must hear. After every report:
//   - the words of the text are the model's, in its order: the header, the kept events in report order
//     (the listener's first, then group, row, nearest, as added) and the tail with the exact count, so
//     nothing is lost or moved, and a report that fits has no tail;
//   - the spoken words never go over the budget (the header and the tail count; the floor of 12 holds);
//   - no event left out outranks one that was kept (the listener's, then priority, then report order);
//   - under 60 columns every kept event and the tail begin a line; the header is a line of its own; and
//     no line is wider than the client, unless it is a single word.
type ReportLaw struct {
	t     *testing.T
	st    *arStats
	rt    *Runtime
	dir   string
	h     *recorder
	drawn int
}

const repLawFighter = `local F = {}
function F:name() return "fighter" .. tostring(self.id) end
return F`

const repLawMaster = `local Report = load_object("lode/util/report")
local Prefs = load_object("lode/util/prefs")
local M = {}
function M:create()
  Prefs.define("report_length", { type = "enum", values = { "short", "normal", "long" }, default = "normal", help = "x" })
  self.F = {}
  for i = 1, 3 do
    self.F[i] = clone_object("t/fighter")
    self.F[i].id, self.F[i].is_player = i, true
  end
end
function M:connect() end
function M:disconnect() end
function M:heartbeat() end
function M:input(id, line)
  local req = json_decode(line)
  local r = Report.new{ round = req.round, secs = req.secs }
  for _, e in ipairs(req.events) do
    local about = {}
    for _, i in ipairs(e.about or {}) do about[#about + 1] = self.F[i] end
    if e.single and #about == 1 then about = about[1] end
    r:add{ fmt = e.fmt, prio = e.prio, group = e.group, row = e.row, near = e.near, about = about }
  end
  local who = req.who > 0 and self.F[req.who] or nil
  if who then Prefs.set(who, "report_length", req.len) end
  send(id, (r:text(who, { reader = req.reader, width = req.width })))
end
return M`

func (l *ReportLaw) Runs() int { return 60 }

func (l *ReportLaw) Given() error {
	if l.rt != nil {
		l.rt.Close()
		os.RemoveAll(l.dir)
	}
	dir, err := os.MkdirTemp("", "reportlaw")
	if err != nil {
		return err
	}
	l.dir = dir
	if err := os.CopyFS(dir, os.DirFS("../../../../lib")); err != nil {
		return err
	}
	if arMutate != nil { // a mutation proof breaks this copy of lib/ (encounter_mutants_test.go)
		arMutate(dir)
	}
	if err := os.MkdirAll(filepath.Join(dir, "t"), 0o700); err != nil {
		return err
	}
	for n, src := range map[string]string{"t/master.lua": repLawMaster, "t/fighter.lua": repLawFighter} {
		if err := os.WriteFile(filepath.Join(dir, n), []byte(src), 0o600); err != nil {
			return err
		}
	}
	l.h = &recorder{sent: map[vm.ConnID]string{}}
	l.rt, err = New(Config{LibDir: dir, Master: "t/master"}, l.h)
	return err
}

type repEv struct {
	Fmt   string `json:"fmt"`
	Prio  int    `json:"prio"`
	Group string `json:"group"`
	Row   int    `json:"row"`
	Near  int    `json:"near"`
	About []int  `json:"about,omitempty"`
	Sing  bool   `json:"single,omitempty"`
	vis   []string
	rd    []string
}

type repReq struct {
	Round  int     `json:"round"`
	Secs   float64 `json:"secs"`
	Events []repEv `json:"events"`
	Who    int     `json:"who"`
	Len    string  `json:"len"`
	Reader bool    `json:"reader"`
	Width  *int    `json:"width,omitempty"`
}

func (l *ReportLaw) Actions() []lexlegis.ActionDef {
	return []lexlegis.ActionDef{
		lexlegis.Action("report", lexlegis.Inputs{
			lexlegis.In("seed", gen.Int(0, 1<<30)), lexlegis.In("kind", gen.Int(0, 6)),
		}, func(seed, kind int) {
			l.check(seed, kind)
			l.drawn++
		}),
	}
}

func (l *ReportLaw) Check(c *lexlegis.C) { c.Verify(l.drawn >= 0, "drawn %d", l.drawn) }

// repWords makes n distinct words for event i, the last ending a sentence.
func repWords(i, from, n int) []string {
	w := make([]string, n)
	for j := range w {
		w[j] = fmt.Sprintf("e%dw%d", i, from+j)
	}
	w[n-1] += "."
	return w
}

var (
	repLens   = map[string]float64{"short": 0.5, "normal": 1, "long": 2}
	repNames  = []string{"short", "normal", "long"}
	repGroups = []string{"", "a", "b", "c"}
	repWidths = []int{0, 20, 24, 30, 40, 59, 60, 61, 80, 120}
)

// build makes the events of a case. kind 1 has its words add up to the budget exactly, kind 2 makes the
// last (lowest ranked) event the only one cut, kind 3 has only ties, kind 4 only the listener, kind 5 none, kind 6 the listener's
// event alone in a report of the floor's size.
func (l *ReportLaw) build(r *rand.Rand, kind int, target int) []repEv {
	n := 1 + r.Intn(12)
	lens := make([]int, 0, 20)
	switch kind {
	case 1, 2:
		want := target - 2 // the header is 2 words
		last := 0
		if kind == 2 {
			want++
			last = 3 + r.Intn(3) // at most 5 words: an event must fit beside the hint
			want -= last
		}
		for want > 0 {
			w := min(want, 1+r.Intn(5))
			lens, want = append(lens, w), want-w
		}
		if kind == 2 {
			lens = append(lens, last)
		}
	case 5:
	case 6: // the listener's event takes the whole budget of a short report
		for range 2 + r.Intn(5) {
			lens = append(lens, 5)
		}
	default:
		for range n {
			lens = append(lens, 1+r.Intn(5))
		}
	}
	evs := make([]repEv, len(lens))
	for i, n := range lens {
		e := repEv{Prio: 1 + r.Intn(9), Group: repGroups[r.Intn(len(repGroups))], Row: r.Intn(3), Near: r.Intn(3)}
		if r.Intn(4) == 0 { // a number with a maximum: the screen and the reader get different words
			v, rd := 1+r.Intn(5), 1+r.Intn(5)
			e.vis, e.rd = repWords(i, 0, v), repWords(i, 10, rd)
			e.Fmt = "{visual}" + strings.Join(e.vis, " ") + "{/visual}{reader}" + strings.Join(e.rd, " ") + "{/reader}"
		} else {
			e.vis = repWords(i, 0, n)
			e.rd = e.vis
			e.Fmt = strings.Join(e.vis, " ")
		}
		if kind == 3 || kind == 2 || kind == 1 { // equal on everything but the order added, or nearly so
			e.Prio, e.Group, e.Row, e.Near = 5, "a", 1, 1
		}
		if kind == 3 && r.Intn(2) == 0 {
			e.Prio = 1 + r.Intn(2)
		}
		for who := 1; who <= 3; who++ {
			if r.Intn(4) == 0 || kind == 4 && who == 1 {
				e.About = append(e.About, who)
			}
		}
		e.Sing = len(e.About) == 1 && r.Intn(2) == 0
		evs[i] = e
	}
	if kind == 6 {
		for i := range evs {
			evs[i].About, evs[i].Sing = nil, false
		}
		evs[0].About = []int{1}
	}
	if kind == 2 {
		for i := range evs { // nobody is the listener: the tie is the order added
			evs[i].About = nil
			evs[i].Sing = false
		}
	}
	return evs
}

// The shipped hint in the tail of a cut report (lode/defaults/report.lua), so its words count (R65, R66).
var hintWords = []string{"Type", "/report."}

type repItem struct {
	ev   *repEv
	seq  int
	mine bool
	w    int
	keep bool
}

func (l *ReportLaw) check(seed, kind int) {
	r := rand.New(rand.NewSource(int64(seed)))
	req := repReq{Round: 1 + r.Intn(999), Secs: float64(1+r.Intn(40)) / 2, Who: r.Intn(4), Reader: r.Intn(2) == 0}
	req.Len = repNames[r.Intn(3)]
	width := repWidths[r.Intn(len(repWidths))]
	if r.Intn(3) == 0 { // S60: the whole range a client may send, not only the edges in repWidths
		width = 20 + r.Intn(101)
	}
	if width > 0 {
		req.Width = &width
	}
	scale := 1.0
	if req.Who > 0 {
		scale = repLens[req.Len]
	}
	budget := max(12, int(math.Ceil(3*scale*req.Secs)))
	req.Events = l.build(r, kind, budget)
	if kind == 4 {
		req.Who = 1
		scale = repLens[req.Len]
		budget = max(12, int(math.Ceil(3*scale*req.Secs)))
	}
	if kind == 1 || kind == 2 { // built to a budget: the listener must match the scale that made it
		req.Who = 0
		req.Len = "normal"
		budget = max(12, int(math.Ceil(3*req.Secs)))
		req.Events = l.build(r, kind, budget)
	}
	if kind == 6 { // a budget of 12: the one event about the listener fits, the rest cannot
		req.Who, req.Len, req.Secs = 1, "normal", float64(1+r.Intn(8))/2
		budget = 12
	}
	body, err := json.Marshal(req)
	if err != nil {
		panic(err)
	}
	l.h.sent[1] = ""
	if err := l.rt.Input(1, string(body)); err != nil {
		panic(fmt.Sprintf("report %s: %v", body, err))
	}
	got := l.h.sent[1]
	l.verify(req, budget, got, string(body))
}

func (l *ReportLaw) verify(req repReq, budget int, got, body string) {
	fail := func(format string, a ...any) {
		panic(fmt.Sprintf(format, a...) + "\nrequest: " + body + "\ntext: " + strconv.Quote(got))
	}
	hit := l.st.hit
	spoken := func(e *repEv) []string {
		if req.Reader {
			return e.rd
		}
		return e.vis
	}
	items := make([]*repItem, len(req.Events))
	var mine, rest []*repItem
	for i := range req.Events {
		e := &req.Events[i]
		it := &repItem{ev: e, seq: i, w: len(spoken(e)), mine: req.Who > 0 && slices.Contains(e.About, req.Who)}
		items[i] = it
		if it.mine {
			mine = append(mine, it)
		} else {
			rest = append(rest, it)
		}
	}
	sort.SliceStable(rest, func(a, b int) bool {
		x, y := rest[a].ev, rest[b].ev
		if x.Group != y.Group {
			return x.Group < y.Group
		}
		if x.Row != y.Row {
			return x.Row < y.Row
		}
		return x.Near < y.Near
	})
	ordered := slices.Concat(mine, rest)
	sum := 0
	for _, it := range ordered {
		sum += it.w
	}
	header := []string{"Round", fmt.Sprintf("%d.", req.Round)}
	var want []string
	cut := 0
	switch {
	case len(items) == 0:
		want = append(header, "No", "actions.")
		hit("empty")
	case 2+sum <= budget:
		for _, it := range ordered {
			it.keep = true
		}
		hit("cut/none")
		if 2+sum == budget {
			hit("exact-budget")
		}
	default:
		rank := slices.Clone(ordered)
		pos := map[*repItem]int{}
		for i, it := range ordered {
			pos[it] = i
		}
		sort.SliceStable(rank, func(a, b int) bool {
			x, y := rank[a], rank[b]
			if x.mine != y.mine {
				return x.mine
			}
			if x.ev.Prio != y.ev.Prio {
				return x.ev.Prio > y.ev.Prio
			}
			return pos[x] < pos[y]
		})
		left := budget - 5 - len(hintWords) // the tail carries the shipped hint
		for _, it := range rank {
			if it.w > left {
				break
			}
			left -= it.w
			it.keep = true
		}
		for _, it := range ordered {
			if !it.keep {
				cut++
			}
		}
		hit("cut/some")
		if slices.ContainsFunc(ordered, func(it *repItem) bool { return it.mine && it.keep }) && !slices.ContainsFunc(rest, func(it *repItem) bool { return it.keep }) && len(rest) > 0 {
			hit("cut/all-others")
		}
		if len(mine) > 0 && len(mine) == len(ordered) {
			hit("listener-only")
		}
		if cut == 1 {
			hit("singular-tail")
		} else {
			hit("plural-tail")
		}
	}
	if len(items) > 0 {
		want = slices.Clone(header)
		for _, it := range ordered {
			if it.keep {
				want = append(want, spoken(it.ev)...)
			}
		}
		if cut > 0 {
			noun := "events."
			if cut == 1 {
				noun = "event."
			}
			want = append(want, strconv.Itoa(cut), "more", noun)
			want = append(want, hintWords...)
		}
	}
	if fields := strings.Fields(got); !slices.Equal(fields, want) {
		fail("the words differ:\n want %q\n  got %q", want, fields)
	}
	if spokenN := len(want); len(items) > 0 && spokenN > budget {
		fail("the report has %d spoken words, the budget is %d", spokenN, budget)
	}
	for _, it := range ordered {
		if it.keep || cut == 0 {
			continue
		}
		for _, k := range ordered { // no event left out outranks a kept one
			if k.keep && (it.mine && !k.mine || it.mine == k.mine && it.ev.Prio > k.ev.Prio) {
				fail("event %d (prio %d, mine %v) was left out, event %d (prio %d, mine %v) kept", it.seq, it.ev.Prio, it.mine, k.seq, k.ev.Prio, k.mine)
			}
		}
	}

	// the layout
	lines := strings.Split(strings.TrimRight(got, "\n"), "\n")
	width := 0
	if req.Width != nil {
		width = *req.Width
	}
	starts := map[int]bool{} // word index -> begins a line
	n := 0
	for _, ln := range lines {
		if f := strings.Fields(ln); len(f) > 0 {
			starts[n] = true
			n += len(f)
		}
		if width > 0 && utf8.RuneCountInString(ln) > width && len(strings.Fields(ln)) > 1 {
			fail("a line is wider than %d columns: %q", width, ln)
		}
	}
	if len(items) > 0 {
		if strings.Fields(lines[0])[1] != header[1] || len(strings.Fields(lines[0])) != 2 {
			fail("the header is not a line of its own: %q", lines[0])
		}
		if width == 0 && len(lines) != 2 {
			fail("without a width the report is the header and a paragraph, got %d lines", len(lines))
		}
		if width > 0 && width < 60 {
			at := 2
			for _, it := range ordered {
				if it.keep {
					if !starts[at] {
						fail("an event does not begin a line under 60 columns: word %d", at)
					}
					at += it.w
				}
			}
			if cut > 0 && !starts[at] {
				fail("the tail does not begin a line under 60 columns")
			}
		}
	}

	// what was reached
	hit(map[bool]string{true: "reader", false: "screen"}[req.Reader])
	switch {
	case width == 0:
		hit("width-none")
	case width < 60:
		hit("width-narrow")
		if width <= 24 {
			hit("width-20")
		}
	default:
		hit("width-wide")
	}
	if req.Who > 0 {
		hit("scale-" + req.Len)
	}
	if budget == 12 {
		hit("floor-binds")
	} else {
		hit("rate-binds")
	}
	for i := 1; i < len(ordered); i++ {
		a, b := ordered[i-1].ev, ordered[i].ev
		if !ordered[i].mine && !ordered[i-1].mine && a.Group == b.Group && a.Row == b.Row && a.Near == b.Near {
			hit("tie-order")
			break
		}
	}
}

func TestReportLaw(t *testing.T) {
	st := &arStats{n: map[string]int{}}
	run := func() { lexlegis.Run(t, func() *ReportLaw { return &ReportLaw{t: t, st: st} }) }
	// "singular-tail" is not asked for: with the shipped hint a lone event left out cannot happen (the
	// kept ones leave under 6 words, an event is at most 5), so TestReportOrderAndCut covers it with no hint.
	arNeedMin(t, st, "ReportLaw", run, 10, nil,
		"empty", "cut/none", "cut/some", "cut/all-others", "listener-only", "plural-tail",
		"exact-budget", "reader", "screen", "width-none", "width-narrow", "width-wide", "width-20",
		"scale-short", "scale-normal", "scale-long", "floor-binds", "rate-binds", "tie-order")
}
