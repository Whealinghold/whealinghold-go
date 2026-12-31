package luart

import (
	"fmt"
	"log/slog"
	"math/rand" // nosemgrep: go.lang.security.audit.crypto.math_random.math-random-used -- seeded on purpose, so a failing law replays
	"sort"
	"strconv"
	"strings"
	"testing"

	lua "github.com/yuin/gopher-lua"
)

// Shared pieces of the species, covers and wearing laws (covers_law_test.go,
// species_law_test.go, wear_law_test.go, worn_persist_law_test.go): a Go copy of the covers
// grammar and of the wearing rules, written from doc/lib/slots.md and doc/lib/species.md and not
// from the Lua, so a law compares the lib with a second reading of the rules.

// discardLog silences the lib's log() lines (slog) while a law runs.
func discardLog(t *testing.T) {
	t.Helper()
	old := slog.Default()
	slog.SetDefault(slog.New(slog.DiscardHandler))
	t.Cleanup(func() { slog.SetDefault(old) })
}

// ---- Lua values built from Go ----

// shared is a table that appears at several places of one value (a shared reference).
type shared struct{ v any }

// luaFn is a Lua function value and luaObj a table with a metatable (what the lib calls an object).
type (
	luaFn  struct{}
	luaObj struct{}
)

// goToLua builds a Lua value: nil, bool, float64, string, []any, map[string]any, *shared, luaFn, luaObj.
func goToLua(L *lua.LState, v any, cache map[*shared]*lua.LTable) lua.LValue {
	switch x := v.(type) {
	case nil:
		return lua.LNil
	case bool:
		return lua.LBool(x)
	case float64:
		return lua.LNumber(x)
	case string:
		return lua.LString(x)
	case []any:
		t := L.NewTable()
		for i, e := range x {
			t.RawSetInt(i+1, goToLua(L, e, cache))
		}
		return t
	case map[string]any:
		t := L.NewTable()
		for k, e := range x {
			t.RawSetString(k, goToLua(L, e, cache))
		}
		return t
	case *shared:
		if t, ok := cache[x]; ok {
			return t
		}
		t, _ := goToLua(L, x.v, cache).(*lua.LTable)
		cache[x] = t
		return t
	case luaFn:
		return L.NewFunction(func(*lua.LState) int { return 0 })
	case luaObj:
		t := L.NewTable()
		L.SetMetatable(t, L.NewTable())
		return t
	}
	panic(fmt.Sprintf("toLua: %T", v))
}

// luaSrc writes v as Lua source (a shared table is written out at each place).
func luaSrc(v any) string {
	switch x := v.(type) {
	case nil:
		return "nil"
	case bool:
		return strconv.FormatBool(x)
	case float64:
		return strconv.FormatFloat(x, 'g', -1, 64)
	case string:
		return strconv.Quote(x)
	case []any:
		parts := make([]string, len(x))
		for i, e := range x {
			parts[i] = luaSrc(e)
		}
		return "{" + strings.Join(parts, ", ") + "}"
	case map[string]any:
		keys := make([]string, 0, len(x))
		for k := range x {
			keys = append(keys, k)
		}
		sort.Strings(keys)
		parts := make([]string, len(keys))
		for i, k := range keys {
			parts[i] = "[" + strconv.Quote(k) + "] = " + luaSrc(x[k])
		}
		return "{" + strings.Join(parts, ", ") + "}"
	case *shared:
		return luaSrc(x.v)
	case luaFn:
		return "function() end"
	case luaObj:
		return "setmetatable({}, {})"
	}
	panic(fmt.Sprintf("luaSrc: %T", v))
}

// luaCanon is Lua source for canon(v), and canon below is the same text for a Go value:
// "s<len>:<text>", "n<number>", true/false, and {key=value;...} with numbers first.
const luaCanon = `local function canon(v)
  local t = type(v)
  if t == "string" then return "s" .. #v .. ":" .. v end
  if t == "number" then return "n" .. tostring(v) end
  if t == "boolean" then return tostring(v) end
  if t ~= "table" then return t end
  local keys = {}
  for k in pairs(v) do if k ~= "__index" then keys[#keys + 1] = k end end -- the driver sets __index on a file's table
  table.sort(keys, function(a, b)
    if type(a) ~= type(b) then return type(a) == "number" end
    return a < b
  end)
  local o = {}
  for _, k in ipairs(keys) do o[#o + 1] = (type(k) == "number" and "#" .. k or k) .. "=" .. canon(v[k]) end
  return "{" .. table.concat(o, ";") .. "}"
end
`

func canon(v any) string {
	switch x := v.(type) {
	case nil:
		return "nil"
	case bool:
		return strconv.FormatBool(x)
	case float64:
		return "n" + strconv.FormatFloat(x, 'g', -1, 64)
	case string:
		return "s" + strconv.Itoa(len(x)) + ":" + x
	case []any:
		parts := make([]string, len(x))
		for i, e := range x {
			parts[i] = "#" + strconv.Itoa(i+1) + "=" + canon(e)
		}
		return "{" + strings.Join(parts, ";") + "}"
	case map[string]any:
		keys := make([]string, 0, len(x))
		for k := range x {
			if k != "__index" {
				keys = append(keys, k)
			}
		}
		sort.Strings(keys)
		parts := make([]string, len(keys))
		for i, k := range keys {
			parts[i] = k + "=" + canon(x[k])
		}
		return "{" + strings.Join(parts, ";") + "}"
	case *shared:
		return canon(x.v)
	case luaFn:
		return "function"
	case luaObj:
		return "{}"
	}
	panic(fmt.Sprintf("canon: %T", v))
}

// luaList is a Lua list of strings.
func luaList(L *lua.LState, list []string) *lua.LTable {
	t := L.NewTable()
	for i, s := range list {
		t.RawSetInt(i+1, lua.LString(s))
	}
	return t
}

// ---- the covers grammar: kind[@layer][*N|*all][?] ----

type vocab struct {
	kinds  []string
	layers []string
	def    string
}

var shippedKinds = []string{"head", "face", "eye", "ear", "horn", "neck", "torso", "back", "shoulder", "waist",
	"wing", "tail", "arm", "wrist", "hand", "finger", "leg", "foot", "grip"}

var shippedVocab = vocab{kinds: shippedKinds, layers: []string{"under", "base", "outer"}, def: "base"}

func (v vocab) has(list []string, s string) bool {
	for _, x := range list {
		if x == s {
			return true
		}
	}
	return false
}

// validKind: a short lower-case word that does not end in a digit (a slot id is kind + number).
func validKind(k string) bool {
	if len(k) < 1 || len(k) > 24 || k[0] < 'a' || k[0] > 'z' {
		return false
	}
	for i := range len(k) {
		c := k[i]
		if (c < 'a' || c > 'z') && (c < '0' || c > '9') && c != '_' {
			return false
		}
	}
	return k[len(k)-1] < '0' || k[len(k)-1] > '9'
}

func (v vocab) valid() bool {
	for _, k := range v.kinds {
		if !validKind(k) {
			return false
		}
	}
	return true
}

type part struct {
	kind, layer string
	count       int
	all, opt    bool
}

func (p part) String() string {
	s := p.kind + "@" + p.layer + "*" + strconv.Itoa(p.count)
	if p.all {
		s += "A"
	}
	if p.opt {
		s += "?"
	}
	return s
}

// modelEntry reads one entry. species: only kind or kind*N.
func modelEntry(s string, v vocab, species bool) (part, bool) {
	var p part
	if len(s) > 64 {
		return p, false
	}
	rest := s
	if strings.HasSuffix(rest, "?") {
		p.opt, rest = true, rest[:len(rest)-1]
	}
	if strings.Contains(rest, "?") {
		return p, false
	}
	i := strings.IndexAny(rest, "@*")
	kind, tail := rest, ""
	if i >= 0 {
		kind, tail = rest[:i], rest[i:]
	}
	if kind == "" {
		return p, false
	}
	layer, hasLayer := "", false
	if strings.HasPrefix(tail, "@") {
		hasLayer = true
		if j := strings.Index(tail, "*"); j < 0 {
			layer, tail = tail[1:], ""
		} else {
			layer, tail = tail[1:j], tail[j:]
		}
		if layer == "" {
			return p, false
		}
	}
	if !v.has(v.kinds, kind) {
		return p, false
	}
	p.kind, p.count = kind, 1
	if tail != "" {
		if !strings.HasPrefix(tail, "*") {
			return p, false
		}
		n := tail[1:]
		if n == "all" {
			p.all = true
		} else {
			if n == "" || len(n) > 3 || strings.Trim(n, "0123456789") != "" {
				return p, false
			}
			c, _ := strconv.Atoi(n)
			if c < 1 || c > 16 {
				return p, false
			}
			p.count = c
		}
	}
	if species {
		if hasLayer || p.all || p.opt {
			return p, false
		}
		return p, true
	}
	if !hasLayer {
		layer = v.def
	}
	if !v.has(v.layers, layer) {
		return p, false
	}
	p.layer = layer
	return p, true
}

// modelParse reads a list. It returns the parts, or the 1-based index of the entry that fails
// (0 for a fault of the whole list) with ok false.
func modelParse(list []string, v vocab, species bool) (parts []part, bad int, ok bool) {
	limit := 8
	if species {
		limit = 32
	}
	if len(list) == 0 || len(list) > limit || !v.valid() {
		return nil, 0, false
	}
	seen, required := map[string]bool{}, false
	for i, s := range list {
		p, good := modelEntry(s, v, species)
		if !good {
			return nil, i + 1, false
		}
		if !species {
			key := p.kind + "@" + p.layer
			if seen[key] {
				return nil, i + 1, false
			}
			seen[key] = true
			required = required || !p.opt
		}
		parts = append(parts, p)
	}
	if !species && !required {
		return nil, 0, false
	}
	return parts, 0, true
}

func mustParse(list ...string) []part {
	p, _, ok := modelParse(list, shippedVocab, false)
	if !ok {
		panic("mustParse: " + strings.Join(list, ","))
	}
	return p
}

// ---- bodies ----

type slot struct{ id, kind string }

type kc struct {
	kind string
	n    int
}

func mkBody(list ...kc) []slot {
	var out []slot
	for _, e := range list {
		for i := 1; i <= e.n; i++ {
			out = append(out, slot{e.kind + strconv.Itoa(i), e.kind})
		}
	}
	return out
}

// The shipped bases, as the species doc lists them.
var shippedBodies = map[string][]kc{
	"humanoid":   {{"head", 1}, {"torso", 1}, {"arm", 2}, {"hand", 2}, {"leg", 2}, {"foot", 2}},
	"quadruped":  {{"head", 1}, {"neck", 1}, {"torso", 1}, {"leg", 4}, {"foot", 4}, {"tail", 1}},
	"serpentine": {{"head", 1}, {"neck", 1}, {"torso", 1}, {"tail", 1}},
	"avian":      {{"head", 1}, {"neck", 1}, {"torso", 1}, {"wing", 2}, {"leg", 2}, {"foot", 2}, {"tail", 1}},
	"insectoid":  {{"head", 1}, {"torso", 1}, {"leg", 6}, {"wing", 2}},
}

// ---- the wearing model ----

// raw is what item.worn holds: nothing, a list of slot ids, or something that is not a table.
type raw struct {
	kind int // 0 nil, 1 list, 2 not a list
	ids  []string
}

func rawList(ids ...string) raw { return raw{1, ids} }

func (r raw) String() string {
	switch r.kind {
	case 0:
		return "-"
	case 1:
		return "L:" + strings.Join(r.ids, ",")
	}
	return "T:x"
}

type cover struct{ id, layer string }

type witem struct {
	name  string
	parts []part
	raw   raw
}

type wentry struct {
	item  int
	cover []cover
}

// wmodel is one wearer: its body, the items it carries (in arrival order) and what they claim.
type wmodel struct {
	body    []slot
	items   []*witem
	pack    []int // indexes into items, in arrival order
	cleared []int // items whose claim a scan with notice dropped, in order (on_remove runs for each)
}

var layerRank = map[string]int{"under": 0, "base": 1, "outer": 2}

func (m *wmodel) ids(kind string) []string {
	var out []string
	for _, s := range m.body {
		if s.kind == kind {
			out = append(out, s.id)
		}
	}
	return out
}

func (m *wmodel) kindOf(id string) string {
	for _, s := range m.body {
		if s.id == id {
			return s.kind
		}
	}
	return ""
}

// assign matches a claimed list against the parts of an item: per part in order, N distinct
// slots of its kind (every slot for *all). An optional part the body cannot hold takes none.
func (m *wmodel) assign(it *witem) ([]cover, bool) {
	r := it.raw
	if r.kind != 1 || len(r.ids) == 0 || len(r.ids) > 512 {
		return nil, false
	}
	var out []cover
	i := 0
	for _, p := range it.parts {
		have := len(m.ids(p.kind))
		n := p.count
		if p.all {
			n = have
		}
		if have == 0 && p.opt {
			continue
		}
		if n == 0 {
			return nil, false
		}
		seen := map[string]bool{}
		for range n {
			if i >= len(r.ids) || m.kindOf(r.ids[i]) != p.kind || seen[r.ids[i]] {
				return nil, false
			}
			seen[r.ids[i]] = true
			out = append(out, cover{r.ids[i], p.layer})
			i++
		}
	}
	return out, i == len(r.ids)
}

// scan keeps the claims that fit the body and do not clash with an earlier item (arrival
// order), and drops the rest. With notice, each dropped claim is remembered in cleared.
func (m *wmodel) scan(notice bool) (entries []wentry, occ map[string]map[string]int) {
	occ = map[string]map[string]int{}
	for _, idx := range m.pack {
		it := m.items[idx]
		if it.raw.kind == 0 {
			continue
		}
		cv, ok := m.assign(it)
		for _, c := range cv {
			if _, taken := occ[c.id][c.layer]; taken {
				ok = false
			}
		}
		if !ok {
			it.raw = raw{}
			if notice {
				m.cleared = append(m.cleared, idx)
			}
			continue
		}
		for _, c := range cv {
			if occ[c.id] == nil {
				occ[c.id] = map[string]int{}
			}
			occ[c.id][c.layer] = idx
		}
		entries = append(entries, wentry{idx, cv})
	}
	return entries, occ
}

// plan: the first free (slot, layer) in body order for each required part, all or nothing.
func (m *wmodel) plan(idx int) ([]string, bool) {
	_, occ := m.scan(false)
	var out []string
	for _, p := range m.items[idx].parts {
		ids := m.ids(p.kind)
		want := p.count
		if p.all {
			want = len(ids)
		}
		if len(ids) == 0 && p.opt {
			continue
		}
		if len(ids) == 0 || len(ids) < want {
			return nil, false
		}
		var free []string
		for _, id := range ids {
			if _, taken := occ[id][p.layer]; !taken {
				free = append(free, id)
			}
		}
		if len(free) < want {
			return nil, false
		}
		out = append(out, free[:want]...)
	}
	return out, true
}

// removable is the default can_remove: refused while a higher layer covers a slot of the item.
func (m *wmodel) removable(idx int) bool {
	entries, occ := m.scan(false)
	for _, e := range entries {
		if e.item != idx {
			continue
		}
		for _, c := range e.cover {
			for layer, by := range occ[c.id] {
				if by != idx && layerRank[layer] > layerRank[c.layer] {
					return false
				}
			}
		}
	}
	return true
}

func (m *wmodel) dropFromPack(idx int) {
	for i, p := range m.pack {
		if p == idx {
			m.pack = append(m.pack[:i:i], m.pack[i+1:]...)
			return
		}
	}
}

// ---- small random helpers ----

func pick[T any](r *rand.Rand, list []T) T { return list[r.Intn(len(list))] }

func chance(r *rand.Rand, percent int) bool { return r.Intn(100) < percent }
