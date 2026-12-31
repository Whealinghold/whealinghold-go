package luart

import (
	"math/rand" // nosemgrep: go.lang.security.audit.crypto.math_random.math-random-used -- seeded on purpose, so a failing law replays
	"regexp"
	"strings"
	"testing"

	"github.com/quodlex/lexlegis-go"
	"github.com/quodlex/lexlegis-go/gen"
	lua "github.com/yuin/gopher-lua"

	"github.com/Whealinghold/whealinghold-go/driver/internal/render"
	"github.com/Whealinghold/whealinghold-go/driver/internal/vm"
)

// The colour laws (lode/util/colour.lua, lode/util/theme.lua, doc/lib/theme.md):
//
//   - ColourLaw: any text through Colour.parse. It is accepted exactly when the documented
//     grammar says so, an accepted value gives the tag the grammar names, every stop has a
//     #rrggbb form, a refusal is the one fixed sentence (it never echoes the input), and the
//     markup renders on every kind of client with no tag left in the text.
//   - ThemeLaw: one player's /colour commands against a model of their saved colours, with a
//     second player who must never be affected. A bad value changes nothing, a good one is what
//     /colour then shows (with the right source: yours, preset or default), and it all
//     survives leaving and coming back.
//   - ThemeCopyLaw: two accounts of two characters each. /colour copy makes a character's
//     colours equal another's exactly when both are on the same account, they differ, and the
//     source has something to copy. It never changes the source, and never reaches another account.

// ---- the shared model ----

// A pool of colour words with what the grammar says each one becomes ("" tag: not a colour).
var colourWords = []struct{ word, tag string }{
	{"red", "red"}, {"RED", "red"}, {"white", "white"}, {"bright_red", "c9"}, {"BrightCyan", "c14"},
	{"bright-black", "c8"}, {"grey", "c8"}, {"gray", "c8"}, {"c0", "c0"}, {"c33", "c33"}, {"C255", "c255"},
	{"33", "c33"}, {"0", "c0"}, {"255", "c255"}, {"#ff0000", "#ff0000"}, {"#33AAFF", "#33aaff"},
	{"orange1", "c214"}, {"Orange1", "c214"}, {"deepskyblue1", "c39"}, {"Deep_Sky_Blue1", "c39"},
	{"deep-sky-blue1", "c39"}, {"grey93", "c255"}, {"grey0", "c16"}, {"cornsilk1", "c230"},
	{"chartreuse1", "c118"}, {"c256", ""}, {"c007", ""}, {"007", ""}, {"256", ""}, {"#12345", ""},
	{"#1234567", ""}, {"#gggggg", ""}, {"ff0000", ""}, {"blorp", ""}, {"{red}", ""}, {"red}", ""},
	{"bright_", ""}, {"brightblorp", ""}, {"orange", ""}, {"c", ""}, {"-1", ""}, {"1.5", ""}, {"é", ""},
	{"c-5", ""},
}

var colourBad = "That is not a colour. Use a name such as red or bright_cyan, an xterm name such as" +
	" orange1, c0 to c255, or #rrggbb."

// colourModel is what the grammar says about one text: ok, none, bold, and the tags of its stops.
type colourModel struct {
	ok, none, bold bool
	tags           []string
}

func modelColour(text string) colourModel {
	toks := strings.Fields(strings.ToLower(text))
	if len(toks) == 0 || len(toks) > 9 {
		return colourModel{}
	}
	if len(toks) == 1 && (toks[0] == "none" || toks[0] == "default") {
		return colourModel{ok: true, none: true}
	}
	m := colourModel{ok: true}
	if toks[0] == "bold" {
		m.bold, toks = true, toks[1:]
	}
	for _, t := range toks {
		tag := ""
		for _, w := range colourWords {
			if strings.ToLower(w.word) == t && w.tag != "" {
				tag = w.tag
			}
		}
		if tag == "" {
			return colourModel{}
		}
		m.tags = append(m.tags, tag)
	}
	if len(m.tags) > 8 {
		return colourModel{}
	}
	return m
}

func (m colourModel) open() string {
	out := ""
	if m.bold {
		out += "{bold}"
	}
	if len(m.tags) > 0 {
		out += "{" + m.tags[0] + "}"
	}
	return out
}

// ---- ColourLaw ----

var colourProbe struct {
	rt     *Runtime
	probe  *lua.LTable
	ok, no int
}

type ColourLaw struct{ t *testing.T }

func (l *ColourLaw) Runs() int { return 40 }

func (l *ColourLaw) Given() error {
	if colourProbe.rt == nil { // one runtime for all runs: the probe holds no state
		colourProbe.rt, _ = a11yRT(l.t, nil, [2]string{"t/colourprobe.lua", `local Colour = load_object("lode/util/colour")
local P = {}
function P:run(s)
  local spec, why = Colour.parse(s)
  if not spec then return "ERR " .. why end
  if spec.none then return "OK none" end
  local hexes = {}
  for _, tag in ipairs(spec.stops) do hexes[#hexes + 1] = tostring(Colour.hex(tag)) end
  return "OK " .. (Colour.open(spec) or "") .. " " .. table.concat(hexes, ",")
end
return P`})
		colourProbe.probe = mustClone(l.t, colourProbe.rt, "t/colourprobe")
	}
	return nil
}

// text builds a value from a seed: an optional "bold", 0 to 10 words, odd case and spacing.
func colourText(seed int) string {
	r := rand.New(rand.NewSource(int64(seed)))
	var parts []string
	switch r.Intn(10) {
	case 0:
		parts = append(parts, "bold")
	case 1:
		parts = append(parts, []string{"none", "default", "NONE", "bold bold", "none red"}[r.Intn(5)])
	}
	n := r.Intn(11)
	if r.Intn(3) > 0 {
		n = 1 + r.Intn(3)
	}
	for range n {
		parts = append(parts, colourWords[r.Intn(len(colourWords))].word)
	}
	var b strings.Builder
	for i, p := range parts {
		if i > 0 {
			b.WriteString([]string{" ", "  ", "\t", " \t "}[r.Intn(4)])
		}
		b.WriteString(p)
	}
	if r.Intn(4) == 0 {
		return " " + b.String() + " "
	}
	return b.String()
}

var hexRE = regexp.MustCompile(`^#[0-9a-f]{6}$`)

func (l *ColourLaw) Actions() []lexlegis.ActionDef {
	return []lexlegis.ActionDef{
		lexlegis.Action("parse", lexlegis.Inputs{lexlegis.In("seed", gen.Int(0, 1<<30))}, func(seed int) {
			text := colourText(seed)
			got, err := call(colourProbe.rt, colourProbe.probe, "run", lua.LString(text))
			if err != nil {
				panic(err)
			}
			m := modelColour(text)
			switch {
			case !m.ok:
				colourProbe.no++
				if got != "ERR "+colourBad {
					panic("refusal for " + text + ": " + got)
				}
			case m.none:
				colourProbe.ok++
				if got != "OK none" {
					panic("none for " + text + ": " + got)
				}
			default:
				colourProbe.ok++
				open, hexes, found := strings.Cut(strings.TrimPrefix(got, "OK "), " ")
				if !strings.HasPrefix(got, "OK ") || !found || open != m.open() {
					panic("open tag for " + text + ": " + got + ", model " + m.open())
				}
				list := strings.Split(hexes, ",")
				if hexes == "" {
					list = nil
				}
				if len(list) != len(m.tags) {
					panic("stops for " + text + ": " + got)
				}
				for _, h := range list {
					if !hexRE.MatchString(h) {
						panic("hex for " + text + ": " + got)
					}
				}
				// the markup draws on every client, and no tag is left as text
				for _, c := range []render.Colour{render.None, render.ANSI16, render.ANSI256, render.TrueColour} {
					out := render.Render(open+"x{/}", render.Profile{Colour: c, UTF8: true})
					if strings.Contains(out, "{") || !strings.Contains(out, "x") {
						panic("render of " + open + " at colour " + string(rune('0'+c)) + ": " + out)
					}
				}
			}
		}),
	}
}

func (l *ColourLaw) Check(c *lexlegis.C) {
	c.Verify(colourProbe.ok+colourProbe.no >= 0, "parsed %d", colourProbe.ok+colourProbe.no) // every check panics inside the action
}

func TestColourLaw(t *testing.T) {
	colourProbe.rt, colourProbe.ok, colourProbe.no = nil, 0, 0
	lexlegis.Run(t, func() *ColourLaw { return &ColourLaw{t: t} })
	if colourProbe.ok == 0 || colourProbe.no == 0 {
		t.Errorf("the law saw %d accepted and %d refused texts: it needs both", colourProbe.ok, colourProbe.no)
	}
}

// ---- the player model, shared by ThemeLaw and ThemeCopyLaw ----

var themeRoles = []string{"room_title", "room_desc", "exits", "room_items", "room_npcs", "room_players", "box_border"}

var themeDefaults = map[string]string{"room_title": "bold", "exits": "cyan"} // the rest: no colour

// The shipped presets as the docs list them.
var themePresets = map[string]map[string]string{
	"ice": {"room_title": "bold lightskyblue1", "room_desc": "lightsteelblue1", "exits": "deepskyblue1",
		"room_items": "lightskyblue3", "room_npcs": "steelblue1", "room_players": "bright_cyan", "box_border": "#bfe9ff #2a6fdb"},
	"fire": {"room_title": "bold orangered1", "room_desc": "navajowhite1", "exits": "orange1",
		"room_items": "gold3", "room_npcs": "bright_red", "room_players": "#ff8c00", "box_border": "#ff3d00 #ffb300"},
	"poison": {"room_title": "bold chartreuse1", "room_desc": "palegreen1", "exits": "springgreen2",
		"room_items": "darkolivegreen3", "room_npcs": "bright_green", "room_players": "#9cff00", "box_border": "#39ff14 #0b6623"},
	"lode": {"room_title": "bold #e6b450", "room_desc": "#c8c8c8", "exits": "#5ccfe6",
		"room_items": "#bae67e", "room_npcs": "#ffa759", "room_players": "#d4bfff", "box_border": "#e6b450 #5ccfe6"},
}

// Values a player may type for a role, and what the lib answers: "single" (one colour), "gradient"
// (two or more, only box_border takes them), "none", or "bad" (not a colour).
var themeValues = map[string]string{
	"red": "single", "RED": "single", "bold cyan": "single", "c33": "single", "orange1": "single",
	"#ff0000": "single", "bold": "single", "bright_green": "single", "none": "none", "default": "none",
	"#ff0000 #0000ff": "gradient", "red c33 #00ff00": "gradient", "bold red blue": "gradient",
	"blorp": "bad", "c256": "bad", "red bold": "bad", "{red}": "bad", "none red": "bad", "#12345": "bad",
}

var themeValueKeys = func() []string {
	var k []string
	for v := range themeValues {
		k = append(k, v)
	}
	return k
}()

// colourStore is one character's saved colours: the raw text per role, and the preset (lower case).
type colourStore struct {
	vals   map[string]string
	preset string
}

func newColourStore() *colourStore { return &colourStore{vals: map[string]string{}} }

func (s *colourStore) clone() *colourStore {
	c := newColourStore()
	for k, v := range s.vals {
		c.vals[k] = v
	}
	c.preset = s.preset
	return c
}

func (s *colourStore) empty() bool { return len(s.vals) == 0 && s.preset == "" }

// accepts says whether /colour <role> <value> is taken, and the refusal text if not.
func themeAccepts(role, value string) (bool, string) {
	switch themeValues[value] {
	case "single", "none":
		return true, ""
	case "gradient":
		if role == "box_border" {
			return true, ""
		}
		return false, "That one takes a single colour."
	}
	return false, colourBad
}

// line is what "/colour <role>" must say.
func (s *colourStore) line(role string) string {
	def, hasDef := themeDefaults[role]
	text, source := def, "default"
	if v, ok := s.vals[role]; ok && themeValues[v] != "none" {
		return role + " is " + v + " (yours)."
	} else if !ok && s.preset != "" && s.preset != "none" {
		if t, in := themePresets[s.preset][role]; in {
			text, source, hasDef = t, "preset", true
		}
	}
	if !hasDef {
		text = "no colour"
	}
	return role + " is " + text + " (" + source + ")."
}

func (s *colourStore) set(role, value string) { s.vals[role] = value }

// ---- ThemeLaw ----

type ThemeLaw struct {
	t     *testing.T
	w     *world
	model *colourStore
}

func (l *ThemeLaw) Runs() int { return 25 }

// Conn 1 is alice, whose colours the law drives; conn 2 is bob, who must never be affected.
func (l *ThemeLaw) Given() error {
	l.w = newWorld(l.t, `first_account_role = "player"`, nil)
	l.w.register(1, "alice", "alice")
	l.w.register(2, "bob", "bob")
	l.w.drain()
	l.model = newColourStore()
	return nil
}

func (l *ThemeLaw) line(id vm.ConnID, s string) string { return l.w.say(id, s) }

func (l *ThemeLaw) Actions() []lexlegis.ActionDef {
	return []lexlegis.ActionDef{
		lexlegis.Action("set", lexlegis.Inputs{
			lexlegis.In("role", gen.Choice(themeRoles)), lexlegis.In("value", gen.Choice(themeValueKeys)),
		}, func(role, value string) {
			got := l.line(1, "/colour "+role+" "+value)
			ok, why := themeAccepts(role, value)
			if ok {
				l.model.set(role, value)
				if !strings.HasPrefix(got, role+" is now ") {
					panic("/colour " + role + " " + value + " answered " + got)
				}
				return
			}
			refusedSets++
			if got != why+"\n" {
				panic("/colour " + role + " " + value + " answered " + got + ", want " + why)
			}
		}),
		lexlegis.Action("reset_role", lexlegis.Inputs{lexlegis.In("role", gen.Choice(themeRoles))}, func(role string) {
			l.line(1, "/colour reset "+role)
			delete(l.model.vals, role)
		}),
		lexlegis.Action("preset", lexlegis.Inputs{
			lexlegis.In("name", gen.Choice([]string{"ice", "fire", "poison", "lode", "ICE", "none", "bogus", "reset", "ice fire"})),
		}, func(name string) {
			got := l.line(1, "/colour preset "+name)
			lower := strings.ToLower(name)
			switch {
			case lower == "reset":
				l.model.preset = ""
			case themePresets[lower] != nil || lower == "none":
				l.model.preset = lower
				if got != "Preset is now "+lower+".\n" {
					panic("preset " + name + " answered " + got)
				}
			default:
				if !strings.HasPrefix(got, "No such preset.") {
					panic("preset " + name + " answered " + got)
				}
			}
		}),
		lexlegis.Action("reset_all", lexlegis.Inputs{}, func() {
			l.line(1, "/colour reset")
			l.model = newColourStore()
		}),
		lexlegis.Action("relog", lexlegis.Inputs{}, func() {
			l.w.drop(1)
			l.w.enter(1, "alice", "alice")
		}),
	}
}

func (l *ThemeLaw) Check(c *lexlegis.C) {
	for _, role := range themeRoles {
		want := l.model.line(role) + "\n"
		got := l.line(1, "/colour "+role)
		c.Verify(got == want, "/colour %s: got %q, model %q", role, got, want)
		other := l.line(2, "/colour "+role)
		c.Verify(other == newColourStore().line(role)+"\n", "another player's %s changed: %q", role, other)
	}
	c.Verify(!strings.Contains(l.line(1, "/pref"), "colour_"), "/pref lists a colour option")
}

func TestThemeLaw(t *testing.T) {
	refusedSets = 0
	lexlegis.Run(t, func() *ThemeLaw { return &ThemeLaw{t: t} })
	if refusedSets == 0 {
		t.Error("the law never saw a refused value")
	}
}

// ---- ThemeCopyLaw ----

var copyChars = []string{"carol", "carol2", "dan", "dan2"}

// What the runs together reached: the laws fail if they never saw both outcomes.
var copied, refusedCopies, refusedSets int

type ThemeCopyLaw struct {
	t     *testing.T
	w     *world
	chars []string
	conn  map[string]vm.ConnID
	acct  map[string]string
	model map[string]*colourStore
}

func (l *ThemeCopyLaw) Runs() int { return 25 }

func (l *ThemeCopyLaw) Given() error {
	l.w = newWorld(l.t, `first_account_role = "player"`, nil)
	w := l.w
	l.chars = copyChars
	l.conn = map[string]vm.ConnID{"carol": 1, "carol2": 2, "dan": 3, "dan2": 4}
	l.acct = map[string]string{"carol": "carol", "carol2": "carol", "dan": "dan", "dan2": "dan"}
	l.model = map[string]*colourStore{}
	for _, n := range l.chars {
		l.model[n] = newColourStore()
	}
	// Each account gets its second character, then both characters play.
	for _, a := range []struct {
		login, second string
		first, again  vm.ConnID
	}{{"carol", "carol2", 1, 2}, {"dan", "dan2", 3, 4}} {
		w.register(a.first, a.login, a.login)
		w.drop(a.first)
		w.connect(a.again)
		w.line(a.again, a.login)
		w.pass(a.again, pw)
		w.line(a.again, "new")
		w.line(a.again, a.second)
		w.drop(a.again)
		w.enter(a.first, a.login, a.login)
		w.enter(a.again, a.login, a.second)
	}
	w.drain()
	return nil
}

func (l *ThemeCopyLaw) doc(name string) string { return l.w.docs["state/lode/util/prefstore/"+name] }

func (l *ThemeCopyLaw) Actions() []lexlegis.ActionDef {
	single := []string{"red", "c33", "bold cyan", "orange1", "#ff0000", "none"}
	return []lexlegis.ActionDef{
		lexlegis.Action("set", lexlegis.Inputs{
			lexlegis.In("who", gen.Choice(copyChars)), lexlegis.In("role", gen.Choice(themeRoles)),
			lexlegis.In("value", gen.Choice(append(append([]string{}, single...), "#ff0000 #0000ff"))),
		}, func(who, role, value string) {
			if ok, _ := themeAccepts(role, value); !ok {
				return
			}
			l.w.want(l.conn[who], "/colour "+role+" "+value, role+" is now ")
			l.model[who].set(role, value)
		}),
		lexlegis.Action("preset", lexlegis.Inputs{
			lexlegis.In("who", gen.Choice(copyChars)), lexlegis.In("name", gen.Choice([]string{"ice", "fire", "poison", "lode", "none"})),
		}, func(who, name string) {
			l.w.want(l.conn[who], "/colour preset "+name, "Preset is now "+name+".")
			l.model[who].preset = name
		}),
		lexlegis.Action("reset", lexlegis.Inputs{lexlegis.In("who", gen.Choice(copyChars))}, func(who string) {
			l.w.want(l.conn[who], "/colour reset", "All your colour settings are cleared.")
			l.model[who] = newColourStore()
		}),
		lexlegis.Action("copy", lexlegis.Inputs{
			lexlegis.In("dst", gen.Choice(copyChars)),
			lexlegis.In("src", gen.Choice(append(append([]string{}, copyChars...), "CAROL", "Dan2", "ghost", "carol "))),
		}, func(dst, src string) {
			key := strings.ToLower(strings.TrimSpace(src))
			before := map[string]string{}
			for _, n := range l.chars {
				before[n] = l.doc(n)
			}
			l.w.say(l.conn[dst], "/colour copy "+src)
			known := l.model[key] != nil
			if known && key != dst && l.acct[key] == l.acct[dst] && !l.model[key].empty() {
				l.model[dst] = l.model[key].clone()
				copied++
			} else {
				refusedCopies++
			}
			if known && l.doc(key) != before[key] {
				panic("copying changed the source's document: " + key)
			}
			for _, n := range l.chars {
				if n != dst && l.doc(n) != before[n] {
					panic("copying into " + dst + " changed the document of " + n)
				}
			}
		}),
		lexlegis.Action("relog", lexlegis.Inputs{lexlegis.In("who", gen.Choice(copyChars))}, func(who string) {
			l.w.drop(l.conn[who])
			l.w.enter(l.conn[who], l.acct[who], who)
		}),
	}
}

func (l *ThemeCopyLaw) Check(c *lexlegis.C) {
	for _, n := range l.chars {
		for _, role := range themeRoles {
			want := l.model[n].line(role) + "\n"
			got := l.w.say(l.conn[n], "/colour "+role)
			c.Verify(got == want, "%s /colour %s: got %q, model %q", n, role, got, want)
		}
		got := l.w.say(l.conn[n], "/colour preset")
		p := l.model[n].preset
		if p == "" {
			p = "none"
		}
		c.Verify(got == "Your preset is "+p+". Type /colour presets to list them.\n", "%s preset: %q, model %q", n, got, p)
	}
}

func TestThemeCopyLaw(t *testing.T) {
	copied, refusedCopies = 0, 0
	lexlegis.Run(t, func() *ThemeCopyLaw { return &ThemeCopyLaw{t: t} })
	if copied == 0 || refusedCopies == 0 {
		t.Errorf("the law saw %d copies and %d refused copies: it needs both", copied, refusedCopies)
	}
}
