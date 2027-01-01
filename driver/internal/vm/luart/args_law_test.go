package luart

import (
	"fmt"
	"math/rand" // nosemgrep: go.lang.security.audit.crypto.math_random.math-random-used -- seeded on purpose, so a failing law replays
	"sort"
	"strings"
	"testing"

	"github.com/quodlex/lexlegis-go"
	"github.com/quodlex/lexlegis-go/gen"
	lua "github.com/yuin/gopher-lua"
)

// ArgsLaw: the real lode/util/args.lua with the syntax of a "cast" command
// (first = spell, at = target, with = extra, spell needed). Random lines are built from parts
// (0 to 3 words each, so a part may be empty or missing), with the markers in either order, in any
// case, with extra spaces, and sometimes a marker twice. Each is compared with an independent Go
// model of doc/lib/commands.md ("Arguments"): the parts, joined by single spaces, or the first
// error in reading order (empty part, marker twice). Also: no input raises, a line of more than 40
// words is refused, and random junk either parses to non-empty parts or gives a message.
type ArgsLaw struct {
	rt    *Runtime
	probe *lua.LTable
	stats *argsStats
	bad   string
}

type argsStats struct{ ok, usage, empty, twice, long, junk int }

const argsUsage = "Usage: cast <spell> [at <target>] [with <extra>]"

var argsProbe = `local Args = load_object("lode/util/args")
local SYN = { first = "spell", words = { at = "target", with = "extra" }, need = { "spell" } }
local P = {}
function P:parse(line)
  local ok, a, why = pcall(Args.parse, line, SYN, "cast")
  if not ok then return "RAISED:" .. tostring(a) end
  if not a then return "ERR:" .. tostring(why) end
  local keys = {}
  for k in pairs(a) do keys[#keys + 1] = k end
  table.sort(keys)
  local out = {}
  for _, k in ipairs(keys) do out[#out + 1] = k .. "=" .. a[k] end
  return "OK:" .. table.concat(out, ";")
end
-- junk: the answer's shape only. A part must never be empty.
function P:shape(line)
  local ok, a, why = pcall(Args.parse, line, SYN, "cast")
  if not ok then return "RAISED:" .. tostring(a) end
  if not a then return "ERR:" .. tostring(why) end
  for _, v in pairs(a) do
    if type(v) ~= "string" or v == "" or v:find("^%s") or v:find("%s$") then return "BADPART" end
  end
  return "OK"
end
return P`

// Words with no marker in them, in any case. Some hold markup, quotes and digits.
var argsWords = []string{"enchant", "armour", "heavy", "belt", "Shield", "{red}", "o'er", "2", "of", "fire", "ATOM", "within", "attack"}

func (l *ArgsLaw) Runs() int { return 80 }

func (l *ArgsLaw) Given() error { l.bad = ""; return nil }

type argsSeg struct {
	marker string // "" for the spell
	words  []string
	typed  string // how the marker was typed
}

func argsCase(rng *rand.Rand, s string) string {
	switch rng.Intn(3) {
	case 0:
		return strings.ToUpper(s)
	case 1:
		return strings.ToUpper(s[:1]) + s[1:]
	}
	return s
}

func (l *ArgsLaw) parse(seed, spellN, targetN, extraN int, hasT, hasE, swap, dup bool) {
	rng := rand.New(rand.NewSource(int64(seed)))
	words := func(n int) []string {
		var out []string
		for range n {
			out = append(out, argsWords[rng.Intn(len(argsWords))])
		}
		return out
	}
	segs := []argsSeg{{words: words(spellN)}}
	t := argsSeg{marker: "at", words: words(targetN), typed: argsCase(rng, "at")}
	e := argsSeg{marker: "with", words: words(extraN), typed: argsCase(rng, "with")}
	var rest []argsSeg
	if hasT {
		rest = append(rest, t)
	}
	if hasE {
		rest = append(rest, e)
	}
	if swap && len(rest) == 2 {
		rest[0], rest[1] = rest[1], rest[0]
	}
	segs = append(segs, rest...)
	if dup && hasT {
		segs = append(segs, argsSeg{marker: "at", words: words(1), typed: "AT"})
	}

	var line strings.Builder
	line.WriteString(strings.Repeat(" ", rng.Intn(3)))
	sp := func() string { return strings.Repeat(" ", 1+rng.Intn(3)) }
	for i, s := range segs {
		if s.marker != "" {
			if i > 0 {
				line.WriteString(sp())
			}
			line.WriteString(s.typed)
		}
		for _, w := range s.words {
			line.WriteString(sp())
			line.WriteString(w)
		}
	}
	line.WriteString(strings.Repeat(" ", rng.Intn(3)))

	// The model: the error nearest the start of the line wins.
	want := ""
	seen := map[string]bool{}
	validate := func(s argsSeg) string {
		if len(s.words) > 0 {
			return ""
		}
		if s.marker == "" {
			l.stats.usage++
			return "ERR:" + argsUsage
		}
		l.stats.empty++
		return "ERR:Nothing after '" + s.marker + "'."
	}
	for i, s := range segs {
		if i > 0 {
			if want = validate(segs[i-1]); want != "" {
				break
			}
		}
		if s.marker != "" && seen[s.marker] {
			l.stats.twice++
			want = "ERR:'" + s.marker + "' twice."
			break
		}
		seen[s.marker] = true
	}
	if want == "" {
		want = validate(segs[len(segs)-1])
	}
	if want == "" {
		parts := map[string]string{}
		for _, s := range segs {
			key := map[string]string{"": "spell", "at": "target", "with": "extra"}[s.marker]
			parts[key] = strings.Join(s.words, " ")
		}
		var keys []string
		for k := range parts {
			keys = append(keys, k)
		}
		sort.Strings(keys)
		var out []string
		for _, k := range keys {
			out = append(out, k+"="+parts[k])
		}
		want = "OK:" + strings.Join(out, ";")
		l.stats.ok++
	}
	got, err := call(l.rt, l.probe, "parse", lua.LString(line.String()))
	if err != nil {
		l.bad = fmt.Sprintf("parse(%q): %v", line.String(), err)
	} else if got != want && l.bad == "" {
		l.bad = fmt.Sprintf("parse(%q) = %q, want %q", line.String(), got, want)
	}
}

// Over 40 words is not a command line. At 40 it still parses.
func (l *ArgsLaw) long(n int) {
	line := strings.TrimSpace(strings.Repeat("heavy ", n))
	got, err := call(l.rt, l.probe, "parse", lua.LString(line))
	want := "ERR:That is too long."
	if n <= 40 {
		want = "OK:spell=" + line
	}
	if err != nil || got != want {
		l.bad = fmt.Sprintf("%d words: %q %v, want %q", n, got, err, want)
	}
	l.stats.long++
}

// Whatever a player types, the parser answers: never raises, and an answer has non-empty parts.
func (l *ArgsLaw) junk(s string) {
	got, err := call(l.rt, l.probe, "shape", lua.LString(s))
	l.stats.junk++
	if err != nil || (got != "OK" && (!strings.HasPrefix(got, "ERR:") || len(got) <= 4)) {
		l.bad = fmt.Sprintf("junk %q gave %q %v", s, got, err)
	}
}

func (l *ArgsLaw) Actions() []lexlegis.ActionDef {
	return []lexlegis.ActionDef{
		lexlegis.Action("parse", lexlegis.Inputs{
			lexlegis.In("seed", gen.Int(0, 1<<30)), lexlegis.In("spell", gen.Int(0, 3)),
			lexlegis.In("target", gen.Int(0, 3)), lexlegis.In("extra", gen.Int(0, 3)),
			lexlegis.In("hasT", gen.Bool()), lexlegis.In("hasE", gen.Bool()),
			lexlegis.In("swap", gen.Bool()), lexlegis.In("dup", gen.Bool()),
		}, l.parse),
		lexlegis.Action("long", lexlegis.Inputs{lexlegis.In("n", gen.Choice([]int{39, 40, 41, 80}))}, l.long),
		lexlegis.Action("junk", lexlegis.Inputs{lexlegis.In("s", gen.String())}, l.junk),
	}
}

func (l *ArgsLaw) Check(c *lexlegis.C) { c.Verify(l.bad == "", "%s", l.bad) }

func TestArgsLaw(t *testing.T) {
	discardLog(t)
	rt, _, _ := realRT(t, map[string]string{"t/probe.lua": argsProbe})
	probe := mustClone(t, rt, "t/probe")
	stats := &argsStats{}
	short := func() bool {
		return stats.ok < 10 || stats.usage < 3 || stats.empty < 3 || stats.twice < 3 || stats.long < 3 || stats.junk < 3
	}
	reach(t, func() { lexlegis.Run(t, func() *ArgsLaw { return &ArgsLaw{rt: rt, probe: probe, stats: stats} }) }, func() bool { return !short() })
	t.Logf("args law: %+v", *stats)
	if short() {
		t.Errorf("the law did not reach every outcome: %+v", *stats)
	}
}
