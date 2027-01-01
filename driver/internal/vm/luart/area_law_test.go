package luart

import (
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"sort"
	"strings"
	"testing"

	"github.com/quodlex/lexlegis-go"
	"github.com/quodlex/lexlegis-go/gen"
	lua "github.com/yuin/gopher-lua"

	"github.com/Whealinghold/whealinghold-go/driver/internal/vm"
)

// Two laws for areas and the clock a place uses (lode/std/area.lua, doc/lib/areas.md, doc/lib/
// calendar.md "Which clock a room uses"). Both keep a model written here from the docs:
//
//	AreaFileLaw      the units: Area.of on random area.lua files (good, boundary and hostile fields),
//	                 files written, removed and update()d at random, bad and good directory names,
//	                 every path shape, Area.resolve_clock with known and unknown names. The model
//	                 keeps the per-directory cache, the "seen" state behind the counters and the
//	                 log-once memory with its cap.
//	ClockBindingLaw  the same through the real master: three players on the real Input move between
//	                 rooms in four areas, area files and the clock registry change under them (and
//	                 the area files are cached or not), players log out and in again, and each
//	                 player's clock, area name and screen are checked against a model of the
//	                 four-step lookup.

type arStats struct {
	n   map[string]int
	dir string
}

func (s *arStats) hit(k string) { s.n[k]++ }

// reachTries is how often a law may run to reach what its test needs. A random run can miss a rare
// branch, and a test that fails for want of luck is worse than none, so the law runs again (the
// tallies add up) until it has reached everything, and the test fails only if three runs did not.
// A rare branch that matters should also have a script (the wear law's rare cases are an example),
// so that no run depends on luck.
const reachTries = 3

// reach runs a law, and runs it again while covered says it has not reached enough. It stops at
// once when the law itself fails.
func reach(t *testing.T, run func(), covered func() bool) {
	t.Helper()
	for i := 1; i <= reachTries; i++ {
		run()
		if t.Failed() || covered() {
			return
		}
		if i < reachTries {
			t.Logf("run %d of %d did not reach every outcome: running the law again", i, reachTries)
		}
	}
}

// arMissing lists the keys hit too seldom: every key must be hit least times, and a key in rare at
// least that many. One hit in a whole run is luck, not coverage.
func arMissing(st *arStats, least int, rare map[string]int, keys []string) []string {
	var missing []string
	// a name in rare is a key too: a floor that nothing checks proves nothing
	keys = slices.Concat(keys, slices.Collect(maps.Keys(rare)))
	slices.Sort(keys)
	keys = slices.Compact(keys)
	for _, k := range keys {
		need := least
		if r, ok := rare[k]; ok {
			need = r
		}
		if st.n[k] < need {
			missing = append(missing, fmt.Sprintf("%s (%d of %d)", k, st.n[k], need))
		}
	}
	return missing
}

// arNeed runs the law (until it has reached every key, at most reachTries times) and fails if a key
// is still unreached.
func arNeed(t *testing.T, st *arStats, law string, run func(), keys ...string) {
	t.Helper()
	arNeedMin(t, st, law, run, 1, nil, keys...)
}

// arNeedMin is arNeed with a least count: every key must be hit least times, and a key in rare at
// least that many.
func arNeedMin(t *testing.T, st *arStats, law string, run func(), least int, rare map[string]int, keys ...string) {
	t.Helper()
	reach(t, run, func() bool {
		m := arMissing(st, least, rare, keys)
		if len(m) > 0 {
			t.Logf("%s unreached so far: %v", law, m)
		}
		return len(m) == 0
	})
	missing := arMissing(st, least, rare, keys)
	t.Logf("%s reached: %v", law, st.n)
	if len(missing) > 0 && !t.Failed() {
		t.Errorf("%s not reached often enough: %v", law, missing)
	}
}

// arMutate, when set (by the mutation proof of a law), breaks the copy of lib/ the runs boot from.
var arMutate func(dir string)

// arHost boots the lib in a directory shared by the runs (a copy per run is too slow). The files are
// written again each run, and the ones in remove are deleted.
func arHost(t *testing.T, st *arStats, files map[string]string, remove []string) *timeHost {
	t.Helper()
	if st.dir == "" {
		first := newTimeLaw(t, files, nil, nil)
		st.dir = first.dir
		if arMutate != nil {
			arMutate(st.dir)
		}
		_ = first.rt.Close()
	}
	for _, r := range remove {
		_ = os.Remove(filepath.Join(st.dir, r))
	}
	return newTimeLaw(t, files, nil, &timeHost{world: &world{dir: st.dir, now: fixedNow, docs: map[string]string{}}})
}

// arEv runs a Lua chunk with T the Time daemon and M the master.
func arEv(h *timeHost, src string) string {
	h.t.Helper()
	var out string
	err := h.rt.guard(func() error {
		L := h.rt.L
		L.SetGlobal("T", L.GetField(h.rt.master, "time"))
		L.SetGlobal("M", h.rt.master)
		if err := L.DoString(src); err != nil {
			return err
		}
		out = lua.LVAsString(L.Get(-1))
		L.Pop(1)
		return nil
	})
	if err != nil {
		h.t.Fatalf("%s: %v", src, err)
	}
	return out
}

func arLines(h *timeHost, has func(string) bool) int {
	n := 0
	for _, l := range h.sink.lines {
		if has(l) {
			n++
		}
	}
	return n
}

const arCanon = `local function canon(v)
  if type(v) ~= "table" then return type(v) == "string" and string.format("%q", v) or tostring(v) end
  local ks = {}
  for k in pairs(v) do ks[#ks + 1] = k end
  table.sort(ks, function(a, b) return tostring(a) < tostring(b) end)
  local o = {}
  for _, k in ipairs(ks) do o[#o + 1] = tostring(k) .. "=" .. canon(v[k]) end
  return "{" .. table.concat(o, ",") .. "}"
end
local function n(v) return v == nil and "nil" or tostring(v) end
`

// ---- AreaFileLaw ----

// arVar is one area.lua. A good one gives the fields in want; a broken one is logged with text.
type arVar struct {
	id, src                   string
	good                      bool
	name, world, owner, clock string // "" is nil (a good file with no name has the directory name)
	game                      string // canonical text of the game table
	text                      string // what makes two broken files log the same text
}

func arBig() string {
	keys := make([]string, 0, 64)
	for i := 1; i <= 64; i++ {
		keys = append(keys, fmt.Sprintf("k%d", i))
	}
	sort.Strings(keys)
	var parts []string
	for _, k := range keys {
		parts = append(parts, fmt.Sprintf("%s=%s", k, k[1:]))
	}
	return "{" + strings.Join(parts, ",") + "}"
}

var (
	arN40 = strings.Repeat("n", 40)
	arW32 = "a" + strings.Repeat("b", 31)
	arVs  = []arVar{
		{id: "full", good: true, name: "Alpha", world: "outer", owner: "o_a", clock: "far", game: `{b=true,n=1,s="x",t={1="p",2={q=2}}}`,
			src: `area { name = "Alpha", world = "outer", owner = "o_a", clock = "far", game = { n = 1, s = "x", t = { "p", { q = 2 } }, b = true } }`},
		{id: "min", good: true, game: "{}", src: `area {}`},
		{id: "beyond", good: true, world: "beyond", owner: "marlow", game: "{}", src: `area { world = "beyond", owner = "marlow" }`},
		{id: "outer", good: true, world: "outer", game: "{}", src: `area { world = "outer" }`},
		{id: "cnear", good: true, world: "outer", clock: "near", game: "{}", src: `area { world = "outer", clock = "near" }`},
		{id: "deep", good: true, game: `{a={b={c={d=1}}}}`, src: `area { game = { a = { b = { c = { d = 1 } } } } }`},
		{id: "edge", good: true, name: arN40, world: arW32, owner: arW32, game: arBig(),
			src: `local g = {} for i = 1, 64 do g["k" .. i] = i end return area { name = "` + arN40 + `", world = "` + arW32 + `", owner = "` + arW32 + `", game = g }`},
		{id: "typo", text: "typo", src: `area { wrld = "x" }`},
		{id: "farfield", text: "farfield", src: `area { zzzzzzzz = 1 }`},
		{id: "syntax", text: "syntax", src: `return {`},
		{id: "plain", text: "plain", src: `return {}`},
		{id: "raise", text: "raise", src: `error("boom")`},
		{id: "notable", text: "notable", src: `area("x")`},
		{id: "name0", text: "name", src: `area { name = "" }`},
		{id: "name41", text: "name", src: `area { name = "` + arN40 + `n" }`},
		{id: "worldup", text: "world", src: `area { world = "Outer" }`},
		{id: "world33", text: "world", src: `area { world = "` + arW32 + `b" }`},
		{id: "ownerbad", text: "owner", src: `area { owner = "Bob Smith" }`},
		{id: "clockbad", text: "clockbad", src: `area { clock = "Far" }`},
		{id: "clockghost", text: "clockghost", src: `area { clock = "ghots" }`},
		{id: "gamefn", text: "gamefn", src: `area { game = { f = function() end } }`},
		{id: "gamedeep", text: "gamedeep", src: `area { game = { a = { b = { c = { d = { e = 1 } } } } } }`},
		{id: "gamewide", text: "gamewide", src: `local g = {} for i = 1, 65 do g["k" .. i] = i end return area { game = g }`},
	}
	arGoodIDs = func() []string {
		var ids []string
		for _, v := range arVs {
			ids = append(ids, v.id)
			if v.good {
				ids = append(ids, v.id, v.id)
			}
		}
		return append(ids, "none", "none")
	}()
	arBadDir = "a" + strings.Repeat("b", 32)
	arDirs   = []string{"d1", "d2", "d3", "Bad", arBadDir}
	arForms  = []string{"room", "room", "room", "deep", "deep", "outside", "direct", "nonstr", "empty"}
	arRooms  = []string{"nil", "nil", "nil", "nil", "'far'", "'near'", "'earth'", "'main'", "'ghost'", "'Far'", "'near'",
		`'a\nb\1c'`, "'" + strings.Repeat("x", 300) + "'", "5"} // hostile: control bytes, a long name, a number
)

func arVarOf(id string) *arVar {
	for i := range arVs {
		if arVs[i].id == id {
			return &arVs[i]
		}
	}
	return nil
}

func arSrc(v *arVar) string {
	if strings.Contains(v.src, "return") {
		return v.src
	}
	return "return " + v.src
}

func arValid(dir string) bool { return len(dir) <= 32 && dir[0] >= 'a' && dir[0] <= 'z' }

// arArea is what a lookup must give.
type arArea struct{ name, world, owner, clock, game string }

type arBase struct {
	t   *testing.T
	st  *arStats
	h   *timeHost
	bad string
}

func (b *arBase) failf(format string, a ...any) {
	if b.bad == "" {
		b.bad = fmt.Sprintf(format, a...)
	}
}

type AreaFileLaw struct {
	arBase
	files map[string]*arVar
	cache map[string]*arVar
	seen  map[string]string
	ign   map[string]bool
	texts map[string]bool
	cnt   map[string]float64
	nArea int // log lines that start with "area: "
	nMiss int // log lines about a clock that does not exist
}

func (l *AreaFileLaw) Runs() int       { return 40 }
func (l *AreaFileLaw) MaxActions() int { return 30 }

const arClocks = `return { default = "earth", clocks = { earth = {}, far = {}, near = {} }, worlds = { outer = "near", beyond = "far" } }`

func (l *AreaFileLaw) Given() error {
	l.bad = ""
	l.files, l.cache, l.seen, l.ign, l.texts = map[string]*arVar{}, map[string]*arVar{}, map[string]string{}, map[string]bool{}, map[string]bool{}
	l.cnt, l.nArea, l.nMiss = map[string]float64{}, 0, 0
	var rm []string
	for _, d := range arDirs {
		rm = append(rm, "game/domains/"+d+"/area.lua")
	}
	l.h = arHost(l.t, l.st, map[string]string{"game/config/clocks.lua": arClocks}, rm)
	return nil
}

func (l *AreaFileLaw) AfterRun() error {
	if l.h != nil {
		_ = l.h.rt.Close()
		l.h = nil
	}
	return nil
}

func (l *AreaFileLaw) once(key string) bool {
	if l.texts[key] || len(l.texts) >= 64 {
		return false
	}
	l.texts[key] = true
	return true
}

func (l *AreaFileLaw) note(dir, state string) {
	if l.seen[dir] != state {
		l.seen[dir] = state
		l.cnt["time_area_loads/"+state]++
		if state == "broken" {
			l.cnt["time_config_errors/area"]++
		}
	}
}

func arDefault(dir string) arArea { return arArea{name: dir} }

// area is the model of Area.of for a room in dir (the same steps, the same effects).
func (l *AreaFileLaw) area(dir string) arArea {
	f := l.files[dir]
	if !arValid(dir) {
		if f != nil && l.seen[dir] != "ignored" {
			l.seen[dir] = "ignored"
			l.cnt["time_area_loads/default"]++
			l.cnt["time_config_errors/area"]++
			if l.once("ignored|" + dir) {
				l.nArea++
			}
			l.st.hit("area/ignored")
		}
		return arDefault(dir)
	}
	if f == nil {
		l.note(dir, "default")
		l.st.hit("area/nofile")
		return arDefault(dir)
	}
	v := l.cache[dir]
	if v == nil {
		v = f
		if v.good || v.id == "plain" { // a file that runs is cached, even if it is no area
			l.cache[dir] = v
			l.st.hit("area/loaded")
		}
	} else if v != f {
		l.st.hit("area/stale")
	}
	if !v.good { // "plain" stays broken until the next update
		l.note(dir, "broken")
		if l.once(dir + "|" + v.text) {
			l.nArea++
		}
		l.st.hit("area/broken")
		return arDefault(dir)
	}
	l.note(dir, "ok")
	a := arArea{name: v.name, world: v.world, owner: v.owner, clock: v.clock, game: v.game}
	if a.name == "" {
		a.name = dir
	}
	return a
}

func (l *AreaFileLaw) write(dir, id string) {
	p := "game/domains/" + dir + "/area.lua"
	if id == "none" {
		_ = os.Remove(filepath.Join(l.h.dir, p))
		l.files[dir] = nil
		l.st.hit("write/none")
		return
	}
	v := arVarOf(id)
	write(l.t, l.h.dir, p, arSrc(v))
	l.files[dir] = v
	l.st.hit("write/file")
}

func (l *AreaFileLaw) update(dir string) {
	arEv(l.h, fmt.Sprintf(`pcall(update, "game/domains/%s/area") return 1`, dir))
	// The contract: a file that runs replaces the loaded one in place; a missing one or one that raises
	// leaves the old one (doc/contracts/efuns.md, update). Only "plain" runs without being an area.
	if f := l.files[dir]; arValid(dir) && f != nil && (f.good || f.id == "plain") {
		l.cache[dir] = f
		l.st.hit("update/applied")
	} else {
		l.st.hit("update/refused")
	}
}

func (l *AreaFileLaw) lookup(dir, form string) {
	var arg string
	want := arArea{}
	switch form {
	case "room":
		arg = fmt.Sprintf("%q", "game/domains/"+dir+"/r")
		want = l.area(dir)
	case "deep":
		arg = fmt.Sprintf("%q", "game/domains/"+dir+"/x/y/r")
		want = l.area(dir)
	case "outside":
		arg = `"lode/examples/start/square"`
	case "direct":
		arg = `"game/domains/r"`
	case "nonstr":
		arg = "5"
	default:
		arg = `""`
	}
	if want.game == "" {
		want.game = "{}"
	}
	got := arEv(l.h, `local Area = load_object("lode/std/area")
`+arCanon+`local a = Area.of(`+arg+`)
local g = a:game()
local c1 = canon(g)
local ts = {}
for _, v in pairs(g) do if type(v) == "table" then ts[#ts + 1] = v end end
for _, v in ipairs(ts) do v.zz = 1 end
g.zz = 1
local c2 = canon(a:game())
return table.concat({ a:name(), n(a:world()), n(a:owner()), n(a:clock()), c1, tostring(c1 == c2), tostring(a.is_area) }, "|")`)
	nz := func(s string) string {
		if s == "" {
			return "nil"
		}
		return s
	}
	exp := strings.Join([]string{want.name, nz(want.world), nz(want.owner), nz(want.clock), want.game, "true", "true"}, "|")
	if got != exp {
		l.failf("Area.of(%s) [file %v]: got %q, want %q", arg, l.files[dir] != nil, got, exp)
	}
	l.st.hit("lookup/" + form)
}

func (l *AreaFileLaw) resolve(dir, rc string) {
	a := l.area(dir)
	want := "earth"
	known := map[string]bool{"main": true, "earth": true, "far": true, "near": true}
	name := strings.Trim(rc, "'")
	switch {
	case rc != "nil" && known[name]:
		want = name
		l.st.hit("resolve/room")
	default:
		if rc != "nil" {
			l.cnt["time_fallbacks/clock"]++
			if l.once("miss|" + name) {
				l.nMiss++
			}
			l.st.hit("resolve/unknown")
		}
		switch w := a.world; {
		case a.clock != "":
			want = a.clock
			l.st.hit("resolve/area")
		case w == "outer":
			want = "near"
			l.st.hit("resolve/world")
		case w == "beyond":
			want = "far"
			l.st.hit("resolve/world")
		default:
			l.st.hit("resolve/default")
		}
	}
	got := arEv(l.h, fmt.Sprintf(`local Area = load_object("lode/std/area")
return Area.resolve_clock(%s, Area.of("game/domains/%s/r"), "wh")`, rc, dir))
	if got != want {
		l.failf("resolve_clock(%s, area of %s): got %q, want %q", rc, dir, got, want)
	}
}

// flood asks for n distinct unknown clock names: the log keeps the first 64 texts of a run and the
// counter still counts every one.
func (l *AreaFileLaw) flood(n int) {
	l.cnt["time_fallbacks/clock"] += float64(n)
	for i := 1; i <= n; i++ {
		if l.once(fmt.Sprintf("miss|g%d", i)) {
			l.nMiss++
		} else if len(l.texts) >= 64 {
			l.st.hit("flood/capped")
		}
	}
	arEv(l.h, fmt.Sprintf(`local Area = load_object("lode/std/area")
for i = 1, %d do Area.resolve_clock("g" .. i, Area.default("x"), "wh") end return 1`, n))
	l.st.hit("flood")
}

func (l *AreaFileLaw) Actions() []lexlegis.ActionDef {
	return []lexlegis.ActionDef{
		lexlegis.Action("flood", lexlegis.Inputs{lexlegis.In("n", gen.Choice([]int{1, 5, 30, 64, 70}))}, l.flood),
		lexlegis.Action("write", lexlegis.Inputs{lexlegis.In("dir", gen.Choice(arDirs)), lexlegis.In("file", gen.Choice(arGoodIDs))}, l.write),
		lexlegis.Action("update", lexlegis.Inputs{lexlegis.In("dir", gen.Choice(arDirs))}, l.update),
		lexlegis.Action("lookup", lexlegis.Inputs{lexlegis.In("dir", gen.Choice(arDirs)), lexlegis.In("form", gen.Choice(arForms))}, l.lookup),
		lexlegis.Action("resolve", lexlegis.Inputs{lexlegis.In("dir", gen.Choice(arDirs)), lexlegis.In("room", gen.Choice(arRooms))}, l.resolve),
	}
}

func (l *AreaFileLaw) Check(c *lexlegis.C) {
	c.Verify(l.bad == "", "%s", l.bad)
	if l.bad != "" {
		return
	}
	for _, k := range []string{"time_area_loads/ok", "time_area_loads/default", "time_area_loads/broken", "time_config_errors/area", "time_fallbacks/clock"} {
		c.Verify(l.h.metric(k) == l.cnt[k], "metric %s = %v, want %v", k, l.h.metric(k), l.cnt[k])
	}
	got := arLines(l.h, func(s string) bool { return strings.HasPrefix(s, "area: ") })
	c.Verify(got == l.nArea, "area log lines %d, want %d: %q", got, l.nArea, l.h.sink.lines)
	got = arLines(l.h, func(s string) bool { return strings.Contains(s, "which does not exist") })
	c.Verify(got == l.nMiss, "missing-clock log lines %d, want %d: %q", got, l.nMiss, l.h.sink.lines)
	// A hostile name cannot put a control byte in the log or make a line longer than the cap allows.
	for _, s := range l.h.sink.lines {
		c.Verify(len(s) < 500 && !strings.ContainsFunc(s, func(r rune) bool { return r < ' ' }), "log line is unsafe: %q", s)
	}
}

func TestAreaFileLaw(t *testing.T) {
	st := &arStats{n: map[string]int{}}
	arNeed(t, st, "AreaFileLaw", func() { lexlegis.Run(t, func() *AreaFileLaw { return &AreaFileLaw{arBase: arBase{t: t, st: st}} }) }, "write/none", "write/file", "lookup/room", "lookup/deep", "lookup/outside",
		"lookup/direct", "lookup/nonstr", "lookup/empty", "area/ignored", "area/nofile", "area/broken", "area/loaded",
		"update/applied", "update/refused", "resolve/room", "resolve/unknown", "resolve/area", "resolve/world", "resolve/default", "flood", "flood/capped")
}

// ---- ClockBindingLaw ----

// A room of the model: its path, its clock (own) and its place in the ring.
type cbRoom struct{ dir, file, own string }

var cbRs = []cbRoom{
	{"ash", "sq", ""}, {"ash", "own", "far"}, {"ridge", "top", ""}, {"ridge", "own", "near"},
	{"keep", "hall", ""}, {"keep", "own", "earth"}, {"plain", "r", ""}, {"plain", "own", "near"},
}

const cbHub = 6

func (r cbRoom) path() string  { return "game/domains/" + r.dir + "/" + r.file }
func (r cbRoom) title() string { return "Room " + r.dir + " " + r.file }

// A registry the clocks file can give, and what the daemon makes of it.
type cbReg struct {
	id, src string
	set     map[string]bool
	def     string
	worlds  map[string]string
}

func cbSet(names ...string) map[string]bool {
	s := map[string]bool{"main": true}
	for _, n := range names {
		s[n] = true
	}
	return s
}

const cbThree = `earth = {}, far = {}, near = {}`

var cbRegs = []cbReg{
	{"full", `default = "earth", clocks = { ` + cbThree + ` }, worlds = { outer = "near", beyond = "far" }`, cbSet("earth", "far", "near"), "earth", map[string]string{"outer": "near", "beyond": "far"}},
	{"nofar", `default = "earth", clocks = { earth = {}, near = {} }, worlds = { outer = "near", beyond = "far" }`, cbSet("earth", "near"), "earth", map[string]string{"outer": "near"}},
	{"onlymain", `default = "earth", clocks = {}, worlds = { outer = "near" }`, cbSet(), "main", map[string]string{}},
	{"deffar", `default = "far", clocks = { ` + cbThree + ` }, worlds = { outer = "earth" }`, cbSet("earth", "far", "near"), "far", map[string]string{"outer": "earth"}},
	{"broken", `default = 5, clocks = { ` + cbThree + ` }`, cbSet(), "main", map[string]string{}},
	{"farrate0", `default = "earth", clocks = { earth = {}, far = { rate = 0 }, near = {} }, worlds = { outer = "near", beyond = "far" }`, cbSet("earth", "near"), "earth", map[string]string{"outer": "near"}},
}

func cbRegOf(id string) *cbReg {
	for i := range cbRegs {
		if cbRegs[i].id == id {
			return &cbRegs[i]
		}
	}
	return nil
}

// An area file: ok if it is good and its clock (if any) is in the registry when it is read.
type cbAV struct {
	id, src            string
	ok                 bool
	name, world, clock string
}

var cbAVs = []cbAV{
	{"none", "", false, "", "", ""},
	{"w_outer", `area { name = "Ash", world = "outer" }`, true, "Ash", "outer", ""},
	{"w_beyond", `area { world = "beyond" }`, true, "", "beyond", ""},
	{"w_lonely", `area { world = "lonely" }`, true, "", "lonely", ""},
	{"c_far", `area { clock = "far" }`, true, "", "", "far"},
	{"c_near", `area { world = "beyond", clock = "near" }`, true, "", "beyond", "near"},
	{"c_earth", `area { world = "outer", clock = "earth" }`, true, "", "outer", "earth"},
	{"c_ghost", `area { clock = "ghost" }`, false, "", "", ""},
	{"named", `area { name = "Plain Name" }`, true, "Plain Name", "", ""},
	{"typo", `area { wrld = "x" }`, false, "", "", ""},
	{"syntax", `return {`, false, "", "", ""},
}

var (
	cbDirs  = []string{"ash", "ridge", "keep", "plain"}
	cbAVIDs = func() []string {
		var ids []string
		for _, v := range cbAVs {
			ids = append(ids, v.id)
			if v.ok {
				ids = append(ids, v.id)
			}
		}
		return ids
	}()
	cbRegIDs = []string{"full", "full", "nofar", "onlymain", "deffar", "broken", "farrate0"}
	cbMoves  = []string{"north", "north", "south", "south", "up", "east"}
	cbInit   = map[string]string{"ash": "w_outer", "ridge": "w_beyond", "keep": "c_far", "plain": "none"}
	cbCast   = []string{"ann", "bob", "cyd"}
)

func cbAVOf(id string) *cbAV {
	for i := range cbAVs {
		if cbAVs[i].id == id {
			return &cbAVs[i]
		}
	}
	return nil
}

type ClockBindingLaw struct {
	arBase
	w     *world
	reg   *cbReg
	files map[string]*cbAV
	cache map[string]*cbAV
	seen  map[string]string
	pos   [3]int
	miss  map[string]bool
	cnt   map[string]float64
	nMiss int
}

func (l *ClockBindingLaw) Runs() int       { return 20 }
func (l *ClockBindingLaw) MaxActions() int { return 28 }

func (l *ClockBindingLaw) Given() error {
	l.bad = ""
	l.reg = cbRegOf("full")
	l.files, l.cache, l.seen, l.miss, l.cnt, l.nMiss = map[string]*cbAV{}, map[string]*cbAV{}, map[string]string{}, map[string]bool{}, map[string]float64{}, 0
	files := map[string]string{"game/config/clocks.lua": "return { " + l.reg.src + " }"}
	var rm, pre []string
	for i, r := range cbRs {
		pre = append(pre, fmt.Sprintf("%q", r.path()))
		own := ""
		if r.own != "" {
			own = fmt.Sprintf(", clock = %q", r.own)
		}
		next, prev := cbRs[(i+1)%8], cbRs[(i+7)%8]
		exits := fmt.Sprintf("north = %q, south = %q", "/"+next.path(), "/"+prev.path())
		if i != cbHub {
			exits += fmt.Sprintf(", up = %q", "/"+cbRs[cbHub].path())
		}
		files[r.path()+".lua"] = fmt.Sprintf("return room { name = %q, desc = \"d\", exits = { %s }%s }", r.title(), exits, own)
	}
	files["game/config/world.lua"] = fmt.Sprintf("return { start = %q, preload = { %s } }", cbRs[cbHub].path(), strings.Join(pre, ", "))
	for _, d := range cbDirs {
		l.files[d] = cbAVOf(cbInit[d])
		p := "game/domains/" + d + "/area.lua"
		if l.files[d].src == "" {
			rm = append(rm, p)
		} else {
			files[p] = "return " + l.files[d].src
		}
	}
	l.h = arHost(l.t, l.st, files, rm)
	l.w = l.h.world
	for i, n := range cbCast {
		l.w.register(vm.ConnID(i+1), n, n)
		l.w.take(vm.ConnID(i + 1))
		l.pos[i] = cbHub
	}
	return nil
}

func (l *ClockBindingLaw) AfterRun() error {
	if l.h != nil {
		_ = l.h.rt.Close()
		l.h = nil
	}
	return nil
}

func (l *ClockBindingLaw) note(dir, state string) {
	if l.seen[dir] != state {
		l.seen[dir] = state
		l.cnt["time_area_loads/"+state]++
		if state == "broken" {
			l.cnt["time_config_errors/area"]++
		}
	}
}

// area is the model of the area of a room in dir under the registry as it is now.
func (l *ClockBindingLaw) area(dir string) (name, world, clock string) {
	f := l.files[dir]
	if f.id == "none" {
		l.note(dir, "default")
		return dir, "", ""
	}
	v := l.cache[dir]
	if v == nil {
		if !f.ok || f.clock != "" && !l.reg.set[f.clock] {
			l.note(dir, "broken")
			l.st.hit("bind/area_broken")
			return dir, "", ""
		}
		v = f
		l.cache[dir] = v
	} else if v != f {
		l.st.hit("bind/area_cached")
	}
	l.note(dir, "ok")
	if v.name == "" {
		return dir, v.world, v.clock
	}
	return v.name, v.world, v.clock
}

// clock is the model of Room:clock(): the four steps, an unknown name counted and logged once.
func (l *ClockBindingLaw) clock(i int) (string, string) {
	r := cbRs[i]
	name, world, aclock := l.area(r.dir)
	pick := func(who, n string) bool {
		if n == "" {
			return false
		}
		if l.reg.set[n] {
			return true
		}
		l.cnt["time_fallbacks/clock"]++
		if !l.miss[who+"|"+n] {
			l.miss[who+"|"+n] = true
			l.nMiss++
		}
		l.st.hit("bind/unknown_name")
		return false
	}
	switch {
	case pick("room "+r.path(), r.own):
		l.st.hit("bind/step1")
		return r.own, name
	case pick("area "+name, aclock):
		l.st.hit("bind/step2")
		return aclock, name
	}
	if w, ok := l.reg.worlds[world]; world != "" && ok {
		l.st.hit("bind/step3")
		return w, name
	}
	l.st.hit("bind/step4")
	return l.reg.def, name
}

func (l *ClockBindingLaw) writeArea(dir, id string, upd bool) {
	v := cbAVOf(id)
	p := "game/domains/" + dir + "/area.lua"
	if v.src == "" {
		_ = os.Remove(filepath.Join(l.h.dir, p))
	} else {
		write(l.t, l.h.dir, p, "return "+v.src)
	}
	l.files[dir] = v
	if upd {
		arEv(l.h, fmt.Sprintf(`pcall(update, "game/domains/%s/area") return 1`, dir))
		if f := l.files[dir]; f.ok && (f.clock == "" || l.reg.set[f.clock]) {
			l.cache[dir] = f
			l.st.hit("update/applied")
		} else {
			l.st.hit("update/refused")
		}
	}
	l.st.hit("write_area")
}

func (l *ClockBindingLaw) setRegistry(id string) {
	l.reg = cbRegOf(id)
	write(l.t, l.h.dir, "game/config/clocks.lua", "return { "+l.reg.src+" }")
	arEv(l.h, `update("game/config/clocks") T:reload() return 1`)
	l.st.hit("registry/" + id)
}

func (l *ClockBindingLaw) move(p int, dir string) {
	var outs [3]string
	for i := range outs {
		l.w.take(vm.ConnID(i + 1))
	}
	l.w.line(vm.ConnID(p+1), dir)
	for i := range outs {
		outs[i] = l.w.take(vm.ConnID(i + 1))
	}
	src, dst := l.pos[p], -1
	switch {
	case dir == "north":
		dst = (src + 1) % 8
	case dir == "south":
		dst = (src + 7) % 8
	case dir == "up" && src != cbHub:
		dst = cbHub
	}
	if dst >= 0 {
		l.pos[p] = dst
		if !strings.Contains(outs[p], cbRs[dst].title()) {
			l.failf("%s went %s to %s and was sent %q (log %q)", cbCast[p], dir, cbRs[dst].title(), outs[p], l.h.sink.lines)
		}
		l.st.hit("move/ok")
	} else {
		if !strings.Contains(outs[p], "You can't go that way.") {
			l.failf("%s tried %s from %s and was sent %q", cbCast[p], dir, cbRs[src].title(), outs[p])
		}
		dst = src
		l.st.hit("move/blocked")
	}
	for q := range outs {
		if q != p && l.pos[q] != src && l.pos[q] != dst && outs[q] != "" {
			l.failf("%s is in %s and was sent %q when %s moved", cbCast[q], cbRs[l.pos[q]].title(), outs[q], cbCast[p])
		}
	}
}

func (l *ClockBindingLaw) ask(p int) {
	c, name := l.clock(l.pos[p])
	l.area(cbRs[l.pos[p]].dir)
	got := arEv(l.h, fmt.Sprintf(`local p = M.players[%d] return p:clock() .. "|" .. p:area():name()`, p+1))
	if want := c + "|" + name; got != want {
		l.failf("%s in %s: got %q, want %q", cbCast[p], cbRs[l.pos[p]].title(), got, want)
	}
	l.st.hit("ask")
}

func (l *ClockBindingLaw) survey() {
	var want []string
	for i := range cbRs {
		c, name := l.clock(i)
		want = append(want, c+"|"+name)
	}
	var paths []string
	for _, r := range cbRs {
		paths = append(paths, fmt.Sprintf("%q", r.path()))
	}
	got := arEv(l.h, `local W = find_object("lode/daemons/world")
local o = {}
for _, p in ipairs({ `+strings.Join(paths, ", ")+` }) do
  local r = W:room(p)
  o[#o + 1] = r:clock() .. "|" .. r:area():name()
end
return table.concat(o, ";")`)
	if exp := strings.Join(want, ";"); got != exp {
		l.failf("survey: got %q, want %q", got, exp)
	}
	l.st.hit("survey")
}

// void asks a living with no environment, and one inside an item (no room), for its place: the
// default area and the site default clock of the registry as it is now, with no area load counted.
func (l *ClockBindingLaw) void(inItem bool) {
	move := ""
	if inItem {
		move = `move_object(n, clone_object("lode/std/item"))`
	}
	got := arEv(l.h, `local n = clone_object("lode/std/npc")
`+move+`
return "[" .. n:area():name() .. "]" .. n:clock()`)
	if want := "[]" + l.reg.def; got != want {
		l.failf("a living in the void (item %v): got %q, want %q", inItem, got, want)
	}
	l.st.hit("void")
}

func (l *ClockBindingLaw) relog(p int) {
	id := vm.ConnID(p + 1)
	l.w.drop(id)
	l.w.take(id)
	l.w.enter(id, cbCast[p], cbCast[p])
	if got := l.w.take(id); !strings.Contains(got, cbRs[l.pos[p]].title()) && got != "" {
		l.failf("%s came back to %q, want %s", cbCast[p], got, cbRs[l.pos[p]].title())
	}
	l.st.hit("relog")
}

func (l *ClockBindingLaw) Actions() []lexlegis.ActionDef {
	who := gen.Choice([]int{0, 1, 2})
	return []lexlegis.ActionDef{
		lexlegis.Action("move", lexlegis.Inputs{lexlegis.In("who", who), lexlegis.In("dir", gen.Choice(cbMoves))}, l.move),
		lexlegis.Action("write_area", lexlegis.Inputs{lexlegis.In("dir", gen.Choice(cbDirs)), lexlegis.In("file", gen.Choice(cbAVIDs)),
			lexlegis.In("update", gen.Choice([]bool{true, true, false}))}, l.writeArea),
		lexlegis.Action("set_registry", lexlegis.Inputs{lexlegis.In("reg", gen.Choice(cbRegIDs))}, l.setRegistry),
		lexlegis.Action("ask", lexlegis.Inputs{lexlegis.In("who", who)}, l.ask),
		lexlegis.Action("survey", lexlegis.Inputs{}, l.survey),
		lexlegis.Action("void", lexlegis.Inputs{lexlegis.In("item", gen.Choice([]bool{true, false}))}, l.void),
		lexlegis.Action("relog", lexlegis.Inputs{lexlegis.In("who", who)}, l.relog),
	}
}

func (l *ClockBindingLaw) Check(c *lexlegis.C) {
	c.Verify(l.bad == "", "%s", l.bad)
	if l.bad != "" {
		return
	}
	for _, k := range []string{"time_area_loads/ok", "time_area_loads/default", "time_area_loads/broken", "time_config_errors/area", "time_fallbacks/clock"} {
		c.Verify(l.h.metric(k) == l.cnt[k], "metric %s = %v, want %v", k, l.h.metric(k), l.cnt[k])
	}
	got := arLines(l.h, func(s string) bool { return strings.Contains(s, "which does not exist") })
	c.Verify(got == l.nMiss, "missing-clock log lines %d, want %d: %q", got, l.nMiss, l.h.sink.lines)
	for p := range cbCast {
		c.Verify(slices.Contains([]bool{true}, l.w.open[vm.ConnID(p+1)]), "%s is offline", cbCast[p])
	}
}

func TestClockBindingLaw(t *testing.T) {
	st := &arStats{n: map[string]int{}}
	arNeed(t, st, "ClockBindingLaw", func() {
		lexlegis.Run(t, func() *ClockBindingLaw { return &ClockBindingLaw{arBase: arBase{t: t, st: st}} })
	}, "move/ok", "move/blocked", "write_area", "registry/nofar", "registry/onlymain",
		"registry/broken", "ask", "survey", "relog", "void", "bind/step1", "bind/step2", "bind/step3", "bind/step4",
		"bind/unknown_name", "bind/area_broken", "bind/area_cached", "update/applied", "update/refused")
}
