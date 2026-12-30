package luart

import (
	"regexp"
	"strings"
	"testing"

	"github.com/quodlex/lexlegis-go"
	"github.com/quodlex/lexlegis-go/gen"
	lua "github.com/yuin/gopher-lua"
)

// PrefsLaw drives /pref (and a reconnect) against a model of one player's saved options. A bad
// value changes nothing; a good one is what /pref then shows; a new format turns the prompt on;
// a reset returns the game default; and everything survives leaving and coming back.
type PrefsLaw struct {
	t      *testing.T
	rt     *Runtime
	h      *recorder
	m      *lua.LTable
	vals   map[string]string // the model: option -> shown value, for what the player set
	relogs int
}

var prefsNames = []string{"brief", "prompt", "prompt_format", "nonesuch", "BRIEF"}
var prefsValues = []string{"on", "off", "yes", "no", "TRUE", "0", "maybe", "{name}>", "{room} {role}>", "{{x}", "{bad}",
	"{", "a}", "HP>", "é", strings.Repeat("z", 41), strings.Repeat("z", 40), "two words"}

var prefsDefault = map[string]string{"brief": "off", "prompt": "off", "prompt_format": ">"}

func (l *PrefsLaw) Runs() int { return 25 }

func (l *PrefsLaw) Given() error {
	l.rt, l.h = a11yRT(l.t, nil)
	l.m = mustClone(l.t, l.rt, "t/m")
	l.vals = map[string]string{}
	l.enter()
	return nil
}

func (l *PrefsLaw) settle() {
	for i := 0; i < 10 && len(l.h.loads)+len(l.h.works) > 0; i++ {
		if err := l.h.flush(); err != nil {
			panic(err)
		}
	}
}

func (l *PrefsLaw) enter() {
	if _, err := call(l.rt, l.m, "enter", lua.LNumber(1), lua.LString("zed"), lua.LString("player")); err != nil {
		panic(err)
	}
	l.settle()
	l.h.sent[1] = ""
}

func (l *PrefsLaw) line(s string) string {
	if _, err := call(l.rt, l.m, "input", lua.LNumber(1), lua.LString(s)); err != nil {
		panic(err)
	}
	l.settle()
	out := l.h.sent[1]
	l.h.sent[1] = ""
	return out
}

var prefsField = regexp.MustCompile(`^\{(name|room|role)\}`)

func prefsTemplateOK(s string) bool {
	for i := 0; i < len(s); {
		switch {
		case strings.HasPrefix(s[i:], "{{"):
			i += 2
		case s[i] == '{':
			m := prefsField.FindString(s[i:])
			if m == "" {
				return false
			}
			i += len(m)
		default:
			i++
		}
	}
	return true
}

func prefsEsc(s string) string { return strings.ReplaceAll(s, "{", "{{") }

func (l *PrefsLaw) Actions() []lexlegis.ActionDef {
	return []lexlegis.ActionDef{
		lexlegis.Action("set", lexlegis.Inputs{
			lexlegis.In("name", gen.Choice(prefsNames)), lexlegis.In("value", gen.Choice(prefsValues)),
		}, func(name, value string) {
			l.line("/pref " + name + " " + value)
			name = strings.ToLower(name) // option names are not case-sensitive
			_, known := prefsDefault[name]
			if !known {
				return
			}
			switch name {
			case "prompt_format":
				if len(value) <= 40 && regexp.MustCompile(`^[\x20-\x7e]+$`).MatchString(value) && prefsTemplateOK(value) {
					l.vals[name], l.vals["prompt"] = value, "on"
				}
			default:
				on := map[string]string{"on": "on", "yes": "on", "true": "on", "1": "on", "off": "off", "no": "off", "false": "off", "0": "off"}[strings.ToLower(value)]
				if on != "" {
					l.vals[name] = on
				}
			}
		}),
		lexlegis.Action("reset", lexlegis.Inputs{lexlegis.In("name", gen.Choice(prefsNames))}, func(name string) {
			l.line("/pref reset " + name)
			name = strings.ToLower(name)
			if _, known := prefsDefault[name]; known {
				delete(l.vals, name)
			}
		}),
		lexlegis.Action("relog", lexlegis.Inputs{}, func() {
			l.relogs++
			if _, err := call(l.rt, l.m, "disconnect", lua.LNumber(1)); err != nil {
				panic(err)
			}
			l.m = mustClone(l.t, l.rt, "t/m")
			l.enter()
		}),
	}
}

func (l *PrefsLaw) Check(c *lexlegis.C) {
	for _, name := range []string{"brief", "prompt", "prompt_format"} {
		want := prefsDefault[name]
		if v, ok := l.vals[name]; ok {
			want = v
		}
		got := l.line("/pref " + name)
		c.Verify(strings.HasPrefix(got, name+" = "+prefsEsc(want)+"  (game default "), "%s shows %q, model %q", name, got, want)
	}
}

func TestPrefsLaw(t *testing.T) {
	lexlegis.Run(t, func() *PrefsLaw { return &PrefsLaw{t: t} })
}
