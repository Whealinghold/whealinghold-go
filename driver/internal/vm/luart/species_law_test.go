package luart

import (
	"fmt"
	"math/rand" // nosemgrep: go.lang.security.audit.crypto.math_random.math-random-used -- seeded on purpose, so a failing law replays
	"regexp"
	"sort"
	"strconv"
	"strings"
	"testing"

	"github.com/quodlex/lexlegis-go"
	"github.com/quodlex/lexlegis-go/gen"
	lua "github.com/yuin/gopher-lua"
)

// SpeciesLaw: the real lode/util/species.lua with a lib that has game species files (a base chain
// six deep, two files that loop, a file that clashes with a shipped name, a broken file, files that
// break a cap, a game table with a shared reference). Random species (a name, or an inline table with
// base, body, add, remove, tags, remove_tags, game and junk fields; bad names, bad entries, counts
// out of range, bad tags, game tables that are too deep, too big, or hold a function or an object)
// are resolved and compared with an independent Go model of doc/lib/species.md: error or success;
// the slot ids and kinds in order; the tag set; the game table. Also, resolve never raises, the
// game table is a deep copy (no table of the result is a table of the input or appears twice in
// the result), and changing a result changes neither the input nor a later resolve.
type SpeciesLaw struct {
	rt    *Runtime
	probe *lua.LTable
	stats *speciesStats
	bad   string
}

type speciesStats struct{ ok, err, games, deep int }

func (l *SpeciesLaw) Runs() int { return 70 }

func (l *SpeciesLaw) Given() error { l.bad = ""; return nil }

var speciesProbe = luaCanon + `local Species = load_object("lode/util/species")
local P = {}
local function collect(v, set, list)
  if type(v) ~= "table" then return end
  list[#list + 1] = v
  if set[v] then set[v] = set[v] + 1 else set[v] = 1 end
  for k, x in pairs(v) do if k ~= "__index" then collect(x, set, list) end end
end
local function show(r)
  local ids, tags = {}, {}
  for i, s in ipairs(r.body) do ids[i] = s.id .. ":" .. s.kind end
  for k in pairs(r.tags) do tags[#tags + 1] = k end
  table.sort(tags)
  return table.concat(ids, " ") .. "|" .. table.concat(tags, ",") .. "|" .. canon(r.game)
end
function P:run(spec)
  local before = canon(spec)
  local file = type(spec) == "string" and pcall(load_object, "game/species/" .. spec) and load_object("game/species/" .. spec) or nil
  local before_file = file and canon(file)
  local r, err = Species.resolve(spec)
  if not r then return "ERR" end
  local out = show(r)
  if r.game ~= nil then
    local inset, inlist, resset, reslist = {}, {}, {}, {}
    collect(spec, inset, inlist)
    if file then collect(file, inset, inlist) end
    collect(r.game, resset, reslist)
    for _, t in ipairs(reslist) do
      if inset[t] then return "SHARED with the input" end
      if resset[t] > 1 then return "SHARED inside the result" end
    end
    for _, t in ipairs(reslist) do t.zz_mut = 1 end
    if type(r.game) == "table" then r.game.zz_top = 2 end
  end
  if canon(spec) ~= before then return "INPUT CHANGED by editing the result" end
  if file and canon(file) ~= before_file then return "FILE TABLE CHANGED by editing the result" end
  local again = Species.resolve(spec)
  if not again or show(again) ~= out then return "LATER RESOLVE CHANGED" end
  return out
end
return P`

// ---- the library under test ----

// The game's species files. Each value is the file's table; "broken" is source text.
var speciesCatalogue = map[string]any{
	"c0":      map[string]any{"body": []any{"head", "arm*2"}, "tags": []any{"t0"}, "game": map[string]any{"lvl": 0.0}},
	"c1":      map[string]any{"base": "c0", "add": []any{"leg"}, "tags": []any{"t1"}, "game": map[string]any{"lvl": 1.0, "deep": map[string]any{"a": map[string]any{"b": 1.0}}}},
	"c2":      map[string]any{"base": "c1", "remove": []any{"arm"}, "remove_tags": []any{"t0"}},
	"c3":      map[string]any{"base": "c2", "add": []any{"wing*2"}},
	"c4":      map[string]any{"base": "c3", "tags": []any{"t4"}},
	"c5":      map[string]any{"base": "c4"},
	"c6":      map[string]any{"base": "c5"},
	"cyca":    map[string]any{"base": "cycb"},
	"cycb":    map[string]any{"base": "cyca"},
	"selfy":   map[string]any{"base": "selfy"},
	"avian":   map[string]any{"body": []any{"head"}},
	"neg":     map[string]any{"base": "quadruped", "remove": []any{"head*2"}},
	"big":     map[string]any{"body": []any{"arm*16", "leg*16", "hand*16", "foot*16"}, "add": []any{"head*16"}},
	"taggy":   map[string]any{"tags": tagList(17)},
	"fnsp":    map[string]any{"game": map[string]any{"f": luaFn{}}},
	"typo":    map[string]any{"bsae": "humanoid"},
	"nohands": map[string]any{"base": "humanoid", "remove": []any{"hand*2"}},
	"noarms":  map[string]any{"base": "humanoid", "remove": []any{"arm*2"}},
	"nolegs":  map[string]any{"base": "quadruped", "remove": []any{"leg*4"}, "tags": []any{"legless"}},
	"tailed":  map[string]any{"base": "humanoid", "add": []any{"tail*2"}, "tags": []any{"tailed"}, "game": map[string]any{"size": "big"}},
	"gsh":     map[string]any{"body": []any{"head"}, "game": map[string]any{"a": speciesShared, "b": speciesShared}},
	"gdeep":   map[string]any{"game": map[string]any{"a": map[string]any{"b": map[string]any{"c": map[string]any{"d": map[string]any{"e": 1.0}}}}}},
	"ok4":     map[string]any{"game": map[string]any{"a": map[string]any{"b": map[string]any{"c": 1.0}}}},
	"broken":  "return {",
}

var speciesShared = &shared{map[string]any{"x": 1.0, "y": map[string]any{"z": 2.0}}}

func tagList(n int) []any {
	out := make([]any, n)
	for i := range out {
		out[i] = "z" + strconv.Itoa(i)
	}
	return out
}

func speciesFilesForLaw() map[string]string {
	files := map[string]string{"t/probe.lua": speciesProbe}
	for name, v := range speciesCatalogue {
		src := "return " + luaSrc(v)
		if s, ok := v.(string); ok {
			src = s
		}
		files["game/species/"+name+".lua"] = src
	}
	return files
}

// ---- the model ----

type specState struct {
	order  []string // kinds with a count, in the order they were added
	counts map[string]int
	total  int
	tags   map[string]bool
	game   any
}

func (s *specState) clone() *specState {
	c := &specState{counts: map[string]int{}, tags: map[string]bool{}, total: s.total, game: s.game}
	c.order = append(c.order, s.order...)
	for k, v := range s.counts {
		c.counts[k] = v
	}
	for k := range s.tags {
		c.tags[k] = true
	}
	return c
}

var (
	speciesNameRe = regexp.MustCompile(`^[a-z][a-z0-9_]*$`)
	speciesTagRe  = regexp.MustCompile(`^[a-z][a-z0-9_ -]*$`)
	speciesFields = map[string]bool{"base": true, "body": true, "add": true, "remove": true, "tags": true, "remove_tags": true, "game": true}
)

// lodeSpecies are the shipped files, as lists of entries.
func lodeSpecies(name string) ([]any, bool) {
	b, ok := shippedBodies[name]
	if !ok {
		return nil, false
	}
	var list []any
	for _, e := range b {
		if e.n == 1 {
			list = append(list, e.kind)
		} else {
			list = append(list, fmt.Sprintf("%s*%d", e.kind, e.n))
		}
	}
	return list, true
}

// speciesModel resolves spec: the state, or an error text.
func speciesModel(spec any, depth int, seen map[string]bool) (*specState, string) {
	if name, ok := spec.(string); ok {
		if depth > 4 {
			return nil, "base chain is deeper than 4"
		}
		if len(name) > 32 || !speciesNameRe.MatchString(name) {
			return nil, "bad species name"
		}
		body, inLode := lodeSpecies(name)
		file, inGame := speciesCatalogue[name]
		if inLode && inGame {
			return nil, "clash"
		}
		var table any
		switch {
		case inLode:
			table = map[string]any{"body": body}
		case inGame:
			if _, isSrc := file.(string); isSrc {
				return nil, "broken"
			}
			table = file
		default:
			return nil, "unknown species"
		}
		if seen[name] {
			return nil, "loop"
		}
		seen[name] = true
		return speciesModel(table, depth, seen)
	}
	tab, ok := spec.(map[string]any)
	if !ok {
		return nil, "not a table"
	}
	for k, v := range tab {
		if k == "__index" {
			continue
		}
		if !speciesFields[k] {
			return nil, "unknown field " + k
		}
		switch k {
		case "base":
			if _, ok := v.(string); !ok {
				return nil, "base must be a name"
			}
		case "game":
			if why := speciesPlain(v, 1, new(int)); why != "" {
				return nil, "game: " + why
			}
		case "tags", "remove_tags":
			list, ok := v.([]any)
			if !ok {
				return nil, k + ": must be a list"
			}
			if len(list) > 16 {
				return nil, k + ": at most 16"
			}
			for _, t := range list {
				s, ok := t.(string)
				if !ok || len(s) > 24 || !speciesTagRe.MatchString(s) {
					return nil, k + ": bad tag"
				}
			}
		default:
			list, ok := v.([]any)
			if !ok {
				return nil, k + ": must be a list"
			}
			if len(list) > 0 {
				if _, bad, ok := modelParse(anyStrings(list), shippedVocab, true); !ok {
					return nil, fmt.Sprintf("%s[%d]: bad entry", k, bad)
				}
			}
		}
	}
	st := &specState{counts: map[string]int{}, tags: map[string]bool{}, game: tab["game"]}
	if base, ok := tab["base"].(string); ok {
		b, why := speciesModel(base, depth+1, seen)
		if b == nil {
			return nil, why
		}
		st = b.clone()
		st.game = tab["game"]
	}
	apply := func(key string, sign int) string {
		list, _ := tab[key].([]any)
		if len(list) == 0 {
			return ""
		}
		parts, _, _ := modelParse(anyStrings(list), shippedVocab, true)
		for _, p := range parts {
			have := st.counts[p.kind]
			n := have + sign*p.count
			if n < 0 {
				return key + ": takes more than the body has"
			}
			if have == 0 && n > 0 {
				st.order = append(st.order, p.kind)
			}
			st.counts[p.kind] = n
			st.total += sign * p.count
		}
		if st.total > 64 {
			return key + ": more than 64 parts"
		}
		return ""
	}
	if _, has := tab["body"]; has {
		st.order, st.counts, st.total = nil, map[string]int{}, 0
		if why := apply("body", 1); why != "" {
			return nil, why
		}
	}
	for _, step := range []struct {
		key  string
		sign int
	}{{"add", 1}, {"remove", -1}} {
		if why := apply(step.key, step.sign); why != "" {
			return nil, why
		}
	}
	var order []string
	for _, k := range st.order {
		if st.counts[k] > 0 {
			order = append(order, k)
		}
	}
	st.order = order
	if list, ok := tab["tags"].([]any); ok {
		for _, t := range list {
			st.tags[t.(string)] = true
		}
	}
	if list, ok := tab["remove_tags"].([]any); ok {
		for _, t := range list {
			delete(st.tags, t.(string))
		}
	}
	if len(st.tags) > 16 {
		return nil, "more than 16 tags"
	}
	return st, ""
}

func anyStrings(list []any) []string {
	out := make([]string, len(list))
	for i, e := range list {
		out[i], _ = e.(string)
	}
	return out
}

// speciesPlain: "" when v is plain data: strings, numbers and booleans, and tables of them, nested
// at most 4 deep, with at most 64 entries in all. A table that is used twice counts twice.
func speciesPlain(v any, depth int, n *int) string {
	switch x := v.(type) {
	case string, float64, bool:
		return ""
	case luaFn, luaObj:
		return "holds a function or an object"
	case *shared:
		return speciesPlain(x.v, depth, n)
	case []any:
		if depth > 4 {
			return "too deep"
		}
		for _, e := range x {
			*n++
			if *n > 64 {
				return "too many entries"
			}
			if why := speciesPlain(e, depth+1, n); why != "" {
				return why
			}
		}
	case map[string]any:
		if depth > 4 {
			return "too deep"
		}
		for _, e := range x {
			*n++
			if *n > 64 {
				return "too many entries"
			}
			if why := speciesPlain(e, depth+1, n); why != "" {
				return why
			}
		}
	}
	return ""
}

func speciesExpected(spec any) string {
	st, _ := speciesModel(spec, 0, map[string]bool{})
	if st == nil {
		return "ERR"
	}
	var ids []string
	for _, k := range st.order {
		for i := 1; i <= st.counts[k]; i++ {
			ids = append(ids, k+strconv.Itoa(i)+":"+k)
		}
	}
	var tags []string
	for t := range st.tags {
		tags = append(tags, t)
	}
	sort.Strings(tags)
	return strings.Join(ids, " ") + "|" + strings.Join(tags, ",") + "|" + canon(st.game)
}

// ---- the generator ----

var (
	speciesNamePool = []string{"humanoid", "humanoid", "quadruped", "serpentine", "avian", "insectoid", "c0", "c1", "c2", "c3", "c4", "c5", "c6", "cyca", "selfy",
		"neg", "big", "taggy", "fnsp", "typo", "tailed", "gsh", "gdeep", "ok4", "broken", "nohands", "noarms", "nolegs",
		"", "Humanoid", "a b", "../x", strings.Repeat("a", 33), strings.Repeat("a", 32), "a-b", "1abc", "_x", "héad", "ghost", "humanod", "c7"}
	speciesKindPool = []string{"head", "torso", "arm", "arm", "leg", "foot", "wing", "tail", "hand", "hand", "neck", "finger"}
	speciesTagPool  = []string{"a", "b", "c", "t0", "t1", "t4", "tailed", "big thing", "x-y", "z1", "Bad", "1x", "", strings.Repeat("a", 24), strings.Repeat("a", 25), "a b-c_d"}
)

func genEntries(r *rand.Rand) []any {
	n := pick(r, []int{0, 1, 1, 2, 2, 3, 4, 33})
	out := make([]any, n)
	for i := range out {
		e := pick(r, speciesKindPool)
		switch {
		case chance(r, 4):
			e = pick(r, []string{"@outer", "head@outer", "head?", "head*all", "hnd", "head*0", "head*17", ""})
		case chance(r, 40):
			e += "*" + strconv.Itoa(pick(r, []int{1, 2, 2, 3, 4, 8, 16, 16}))
		}
		out[i] = e
	}
	return out
}

func genTags(r *rand.Rand) []any {
	if chance(r, 5) {
		return tagList(pick(r, []int{16, 17}))
	}
	n := pick(r, []int{0, 1, 2, 3})
	out := make([]any, n)
	for i := range out {
		if chance(r, 3) {
			out[i] = 5.0
		} else {
			out[i] = pick(r, speciesTagPool)
		}
	}
	return out
}

func genGameValue(r *rand.Rand, depth int, shares []*shared) any {
	switch k := r.Intn(12); {
	case k < 3:
		return float64(r.Intn(100))
	case k < 5:
		return pick(r, []string{"x", "", "big", "two words"})
	case k < 6:
		return r.Intn(2) == 0
	case k < 7 && chance(r, 30):
		return luaFn{}
	case k < 8 && chance(r, 30):
		return luaObj{}
	case k < 9 && len(shares) > 0:
		return pick(r, shares)
	default:
		if chance(r, 50) {
			return genGame(r, depth+1, shares)
		}
		return float64(r.Intn(9))
	}
}

func genGame(r *rand.Rand, depth int, shares []*shared) any {
	n := pick(r, []int{0, 1, 2, 3, 4})
	if chance(r, 40) {
		out := make([]any, n)
		for i := range out {
			out[i] = genGameValue(r, depth, shares)
		}
		return out
	}
	out := map[string]any{}
	for i := range n {
		out[string(rune('a'+i%26))+strconv.Itoa(i/26)] = genGameValue(r, depth, shares)
	}
	return out
}

// capGame is a game table of one level, around the cap of 64 entries.
func capGame(r *rand.Rand) map[string]any {
	out := map[string]any{}
	for i, size := 0, pick(r, []int{20, 63, 64, 64, 65, 65}); i < size; i++ {
		out["k"+strconv.Itoa(i)] = float64(i)
	}
	return out
}

func genSpec(r *rand.Rand) any {
	if chance(r, 6) {
		return map[string]any{"game": capGame(r)}
	}
	if chance(r, 40) {
		return pick(r, speciesNamePool)
	}
	t := map[string]any{}
	if chance(r, 35) {
		if chance(r, 6) {
			t["base"] = pick(r, []any{5.0, []any{}})
		} else if chance(r, 40) {
			t["base"] = pick(r, []string{"nohands", "noarms", "nolegs", "c2", "c3", "humanoid", "quadruped"})
		} else {
			t["base"] = pick(r, speciesNamePool)
		}
	}
	if chance(r, 6) { // 64 parts, and one more or not
		t["body"] = []any{"arm*16", "leg*16", "hand*16", "foot*16"}
		t["add"] = pick(r, [][]any{{}, {"head"}, {"tail"}, {"head*2"}, {"head*16"}})
		if chance(r, 30) {
			t["remove"] = []any{"arm"}
		}
	}
	for _, key := range []string{"body", "add", "remove"} {
		if _, done := t[key]; done {
			continue
		}
		if chance(r, map[string]int{"body": 20, "add": 35, "remove": 30}[key]) {
			if chance(r, 3) {
				t[key] = 7.0
			} else {
				t[key] = genEntries(r)
			}
		}
	}
	for _, key := range []string{"tags", "remove_tags"} {
		if chance(r, map[string]int{"tags": 30, "remove_tags": 20}[key]) {
			if chance(r, 3) {
				t[key] = "x"
			} else {
				t[key] = genTags(r)
			}
		}
	}
	if chance(r, 35) {
		shares := []*shared{{map[string]any{"x": 1.0, "y": map[string]any{"z": 2.0}}}, {[]any{"p", "q"}}}
		g := genGame(r, 1, shares)
		if chance(r, 25) {
			g = map[string]any{"a": shares[0], "b": shares[0], "c": shares[1]}
		}
		t["game"] = g
	}
	if chance(r, 6) {
		t[pick(r, []string{"bsae", "Base", "body_", "__index", "game2"})] = "humanoid"
	}
	return t
}

func (l *SpeciesLaw) resolve(seed int) {
	r := rand.New(rand.NewSource(int64(seed)))
	spec := genSpec(r)
	want := speciesExpected(spec)
	got, err := call(l.rt, l.probe, "run", goToLua(l.rt.L, spec, map[*shared]*lua.LTable{}))
	if l.bad != "" {
		return
	}
	if err != nil {
		l.bad = fmt.Sprintf("resolve raised for %s: %v", luaSrc(spec), err)
		return
	}
	if got != want {
		l.bad = fmt.Sprintf("species %s\n got  %q\n want %q", luaSrc(spec), got, want)
		return
	}
	if want == "ERR" {
		l.stats.err++
		return
	}
	l.stats.ok++
	if !strings.HasSuffix(want, "|nil") {
		l.stats.games++
	}
	if strings.Contains(luaSrc(spec), "c4") || strings.Contains(luaSrc(spec), "c3") {
		l.stats.deep++
	}
}

func (l *SpeciesLaw) Actions() []lexlegis.ActionDef {
	return []lexlegis.ActionDef{
		lexlegis.Action("resolve", lexlegis.Inputs{lexlegis.In("seed", gen.Int(0, 1<<30))}, l.resolve),
	}
}

func (l *SpeciesLaw) Check(c *lexlegis.C) { c.Verify(l.bad == "", "%s", l.bad) }

func TestSpeciesLaw(t *testing.T) {
	discardLog(t)
	rt, _, _ := realRT(t, speciesFilesForLaw())
	probe := mustClone(t, rt, "t/probe")
	stats := &speciesStats{}
	reach(t, func() { lexlegis.Run(t, func() *SpeciesLaw { return &SpeciesLaw{rt: rt, probe: probe, stats: stats} }) },
		func() bool { return stats.ok >= 10 && stats.err >= 10 && stats.games >= 3 && stats.deep >= 1 })
	t.Logf("species law: %+v", *stats)
	if stats.ok < 10 || stats.err < 10 || stats.games < 3 || stats.deep < 1 {
		t.Errorf("the law did not reach every outcome: %+v", *stats)
	}
}

// The catalogue the law relies on: the fixed files behave as the model says for each name.
func TestSpeciesLawCatalogueNames(t *testing.T) {
	discardLog(t)
	rt, _, _ := realRT(t, speciesFilesForLaw())
	probe := mustClone(t, rt, "t/probe")
	for name := range speciesCatalogue {
		got, err := call(rt, probe, "run", lua.LString(name))
		if err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		if want := speciesExpected(name); got != want {
			t.Errorf("%s: got %q, want %q", name, got, want)
		}
	}
	// c6 is six deep, c4 four links: the cap lies between them.
	if speciesExpected("c4") == "ERR" || speciesExpected("c5") != "ERR" {
		t.Errorf("model depth cap: c4 %q, c5 %q", speciesExpected("c4"), speciesExpected("c5"))
	}
}
