package luart

import (
	"fmt"
	"math/rand" // nosemgrep: go.lang.security.audit.crypto.math_random.math-random-used -- seeded on purpose, so a failing law replays
	"strconv"
	"strings"
	"testing"

	"github.com/quodlex/lexlegis-go"
	"github.com/quodlex/lexlegis-go/gen"
	lua "github.com/yuin/gopher-lua"
)

// CoversParseLaw: the real lode/util/covers.lua on random lists built from the pieces of the
// grammar and from hostile pieces (spaces, unicode, a 70-byte kind, counts out of range, repeated
// markers, kinds close to real ones, a vocabulary with a bad kind in it). parse_covers and
// parse_counts are compared with the independent parser of slots_law_helpers_test.go
// (doc/lib/slots.md): accept or reject, and every parsed field. Also: they never raise, and a
// rejection always has a message that starts with the field and names the entry by its index.
type CoversParseLaw struct {
	rt    *Runtime
	probe *lua.LTable
	stats *coversStats
	bad   string
}

type coversStats struct{ covers, counts, coversRejected, countsRejected, vocabRejected int }

func (l *CoversParseLaw) Runs() int { return 80 }

func (l *CoversParseLaw) Given() error { l.bad = ""; return nil }

var coversProbe = `local Covers = load_object("lode/util/covers")
local function show(parts, err, species)
  if not parts then return "E:" .. tostring(err) end
  local o = {}
  for i, p in ipairs(parts) do
    if species then o[i] = p.kind .. "*" .. p.count
    else o[i] = p.kind .. "@" .. p.layer .. "*" .. p.count .. (p.all and "A" or "") .. (p.optional and "?" or "") end
  end
  return "O:" .. table.concat(o, " ")
end
local P = {}
function P:covers(list, cfg) local a, b = Covers.parse_covers(list, cfg) return show(a, b) end
function P:counts(list, cfg) local a, b = Covers.parse_counts(list, nil, cfg) return show(a, b, true) end
-- values that are not a list of strings
local ODD = { 5, true, "head", false }
function P:odd(i)
  local v = ODD[i]
  if i == 5 then v = { 5 } elseif i == 6 then v = { {} } elseif i == 7 then v = { "head", true } elseif i == 8 then v = {} end
  local a, b = Covers.parse_covers(v) local c, d = Covers.parse_counts(v)
  return show(a, b) .. "|" .. show(c, d, true)
end
return P`

var (
	coversKindPool = []string{"head", "head", "head", "torso", "torso", "arm", "arm", "foot", "foot", "leg", "hand", "finger", "wing", "tail", "neck",
		"horn", "grip", "shoulder", "eye", "face", "back", "waist", "wrist", "ear",
		"hnd", "Head", "HEAD", "head1", "heads", " head", "head ", "he ad", "", "héad", "头", "arm_", "implant", "a_b", strings.Repeat("a", 70), "\x00", "\n", "foot1"}
	coversLayerPool = []string{"under", "base", "outer", "base", "outer", "skin", "suit", "armour", "Base", "OUTER", "oter", "outer ", "", "a@b", "é", "outer1"}
	coversCountPool = []string{"", "", "", "*1", "*2", "*3", "*16", "*17", "*0", "*all", "*all", "*ALL", "*007", "*1000", "*999", "*-1", "*1.5", "*x", "*", "**",
		"*all*2", "*2all", "*2*3", "*3?", "* 2", "*2 ", "*00", "*016", "*0016", "*+2", "*٣"}
	coversExtraKinds = []string{"implant", "a_b", strings.Repeat("a", 24), // valid
		"foot1", "Eye", "third-eye", "", strings.Repeat("a", 25), "9x", "x9", "é", "a b"} // bad
)

// cleanEntry is a well-formed entry (it may still repeat a kind and layer, or leave no required part).
func cleanEntry(r *rand.Rand, v vocab, plain bool) string {
	s := pick(r, v.kinds)
	if plain {
		if chance(r, 40) {
			s += "*" + strconv.Itoa(1+r.Intn(16))
		}
		return s
	}
	if chance(r, 40) {
		s += "@" + pick(r, v.layers)
	}
	switch {
	case chance(r, 15):
		s += "*all"
	case chance(r, 30):
		s += "*" + strconv.Itoa(1+r.Intn(16))
	}
	if chance(r, 20) {
		s += "?"
	}
	return s
}

func (l *CoversParseLaw) entry(r *rand.Rand, v vocab, hostile int, plain bool) string {
	if !chance(r, hostile) {
		return cleanEntry(r, v, plain)
	}
	if chance(r, 4) {
		return pick(r, []string{"@@", "?*", "*2", "@outer", "?", "??", "head??", "head@@outer", "head@outer@under", " ", "\t", "head\n", "HEAD", "\xff", "head?x", "head*2?x"})
	}
	kinds := append(append([]string{}, coversKindPool...), v.kinds[:6]...)
	if len(v.kinds) > len(shippedKinds) {
		kinds = append(kinds, v.kinds[len(shippedKinds)], v.kinds[len(shippedKinds)])
	}
	var b strings.Builder
	b.WriteString(pick(r, kinds))
	if chance(r, 50) {
		b.WriteString("@")
		if chance(r, 85) {
			b.WriteString(pick(r, append(append([]string{}, v.layers...), coversLayerPool...)))
		}
	}
	b.WriteString(pick(r, coversCountPool))
	if chance(r, 25) {
		b.WriteString("?")
	}
	return b.String()
}

func (l *CoversParseLaw) parse(seed int) {
	r := rand.New(rand.NewSource(int64(seed)))
	v := vocab{kinds: append([]string{}, shippedKinds...), layers: []string{"under", "base", "outer"}, def: "base"}
	if chance(r, 25) {
		v.layers, v.def = []string{"skin", "suit", "armour"}, "suit"
	} else if chance(r, 20) {
		v.def = "outer"
	}
	if chance(r, 25) {
		v.kinds = append(v.kinds, pick(r, coversExtraKinds))
	}
	n := pick(r, []int{0, 1, 1, 1, 2, 2, 3, 3, 4, 5, 8, 9, 10, 31, 32, 33, 34})
	hostile, plain := pick(r, []int{0, 0, 5, 30, 100}), chance(r, 40)
	list := make([]string, n)
	for i := range list {
		list[i] = l.entry(r, v, hostile, plain)
	}
	cfg := l.rt.L.NewTable()
	cfg.RawSetString("kinds", luaList(l.rt.L, v.kinds))
	cfg.RawSetString("layers", luaList(l.rt.L, v.layers))
	cfg.RawSetString("default_layer", lua.LString(v.def))
	for _, species := range []bool{false, true} {
		fn, label := "covers", "covers"
		if species {
			fn, label = "counts", "body"
		}
		got, err := call(l.rt, l.probe, fn, luaList(l.rt.L, list), cfg)
		if err != nil {
			l.fail(fmt.Sprintf("%s raised on %q: %v", fn, list, err))
			return
		}
		parts, bad, ok := modelParse(list, v, species)
		if species {
			l.stats.counts++
		} else {
			l.stats.covers++
		}
		if !ok {
			if species {
				l.stats.countsRejected++
			} else {
				l.stats.coversRejected++
			}
			if !v.valid() {
				l.stats.vocabRejected++
			}
			want := label + ": "
			if bad > 0 {
				want = fmt.Sprintf("%s[%d]: ", label, bad)
			}
			if !strings.HasPrefix(got, "E:"+want) || len(got) == len("E:"+want) || (bad == 0 && strings.HasPrefix(got, "E:"+label+"[")) {
				l.fail(fmt.Sprintf("%s(%q, %v): got %q, the model rejects entry %d (want message %q...)", fn, list, v, got, bad, want))
				return
			}
			continue
		}
		var o []string
		for _, p := range parts {
			if species {
				o = append(o, fmt.Sprintf("%s*%d", p.kind, p.count))
			} else {
				o = append(o, p.String())
			}
		}
		if want := "O:" + strings.Join(o, " "); got != want {
			l.fail(fmt.Sprintf("%s(%q, %v): got %q, want %q", fn, list, v, got, want))
			return
		}
	}
}

func (l *CoversParseLaw) fail(msg string) {
	if l.bad == "" {
		l.bad = msg
	}
}

func (l *CoversParseLaw) Actions() []lexlegis.ActionDef {
	return []lexlegis.ActionDef{
		lexlegis.Action("parse", lexlegis.Inputs{lexlegis.In("seed", gen.Int(0, 1<<30))}, l.parse),
		// A value that is not a list of strings never raises, and says so.
		lexlegis.Action("odd", lexlegis.Inputs{lexlegis.In("which", gen.Int(1, 8))}, func(which int) {
			got, err := call(l.rt, l.probe, "odd", lua.LNumber(which))
			want := map[int]string{
				1: "E:covers: must be a list of strings|E:body: must be a list of strings",
				2: "E:covers: must be a list of strings|E:body: must be a list of strings",
				3: "E:covers: must be a list of strings|E:body: must be a list of strings",
				4: "E:covers: must be a list of strings|E:body: must be a list of strings",
				5: "E:covers[1]: must be a string|E:body[1]: must be a string",
				6: "E:covers[1]: must be a string|E:body[1]: must be a string",
				7: "E:covers[2]: must be a string|E:body[2]: must be a string",
				8: "E:covers: must have at least one entry|E:body: must have at least one entry",
			}[which]
			if err != nil || got != want {
				l.fail(fmt.Sprintf("odd %d: got %q, %v; want %q", which, got, err, want))
			}
		}),
	}
}

func (l *CoversParseLaw) Check(c *lexlegis.C) { c.Verify(l.bad == "", "%s", l.bad) }

func TestCoversParseLaw(t *testing.T) {
	discardLog(t)
	rt, _, _ := realRT(t, map[string]string{"t/probe.lua": coversProbe})
	probe := mustClone(t, rt, "t/probe")
	stats := &coversStats{}
	short := func() bool {
		return stats.covers == 0 || stats.counts == 0 || stats.coversRejected == 0 || stats.countsRejected == 0 ||
			stats.coversRejected == stats.covers || stats.countsRejected == stats.counts || stats.vocabRejected == 0
	}
	reach(t, func() {
		lexlegis.Run(t, func() *CoversParseLaw { return &CoversParseLaw{rt: rt, probe: probe, stats: stats} })
	}, func() bool { return !short() })
	t.Logf("covers law: %+v", *stats)
	// The random search must have reached both outcomes, for both parsers and for a bad vocabulary.
	if short() {
		t.Errorf("the law did not reach every outcome: %+v", *stats)
	}
}
