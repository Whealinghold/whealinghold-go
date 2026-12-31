package luart

import (
	"math/rand" // nosemgrep: go.lang.security.audit.crypto.math_random.math-random-used -- seeded on purpose, so a failing law replays
	"regexp"
	"strings"
	"testing"

	lua "github.com/yuin/gopher-lua"
)

var tagRE = regexp.MustCompile(`\{[^{}]*\}`)

// visible is what the player sees of s: tags removed, "{{" a single "{".
func visible(s string) string {
	return tagRE.ReplaceAllString(strings.ReplaceAll(s, "{{", "\x01"), "")
}

// probeText returns text.<fn>(args...) as a string, via a probe class.
func probeText(t *testing.T, call string) string {
	t.Helper()
	rt, _, _ := realRT(t, map[string]string{
		"t/probe.lua": `local Text = load_object("lode/util/text")
local P = {}
function P:run() return ` + call + ` end
return P`,
	})
	got, err := call_(rt, t)
	if err != nil {
		t.Fatalf("%s: %v", call, err)
	}
	return got
}

func call_(rt *Runtime, t *testing.T) (string, error) {
	t.Helper()
	return call(rt, mustClone(t, rt, "t/probe"), "run")
}

func TestWrapKeepsTagsWholeAndCountsVisibleWidth(t *testing.T) {
	got := probeText(t, `Text.wrap("{red}aaa{/} bbb ccc {{x}} dd", 7)`)
	want := "{red}aaa{/} bbb\nccc\n{{x}} dd"
	if got != want {
		t.Fatalf("got %q, want %q", got, want)
	}
	if got := probeText(t, `Text.wrap("one two\n\n  indented text here", 10)`); got != "one two\n\n  indented\n  text\n  here" {
		t.Fatalf("newlines and indent: %q", got)
	}
	if got := probeText(t, `Text.wrap("a b c", 0)`); got != "a b c" {
		t.Fatalf("width 0 must not wrap: %q", got)
	}
	if got := probeText(t, `Text.wrap("supercalifragilistic is long", 5)`); got != "supercalifragilistic\nis\nlong" {
		t.Fatalf("long word: %q", got)
	}
}

func TestWrapKeepsInteriorSpacing(t *testing.T) {
	if got := probeText(t, `Text.wrap("Name    Level   Class\nbob     5       mage  \nA.  B\tC", 80)`); got != "Name    Level   Class\nbob     5       mage  \nA.  B\tC" {
		t.Fatalf("short lines changed: %q", got)
	}
	if got := probeText(t, `Text.wrap("aa  bb   cc dd", 7)`); got != "aa  bb\ncc dd" {
		t.Fatalf("wrapped line: %q", got)
	}
}

func TestPairAndOf(t *testing.T) {
	if got := probeText(t, `Text.pair("HP", 20, 30)`); got != "{visual}HP 20/30{/visual}{reader}HP 20 of 30{/reader}" {
		t.Fatalf("pair: %q", got)
	}
	if got := probeText(t, `Text.of(1, 2)`); got != "1 of 2" {
		t.Fatalf("of: %q", got)
	}
}

// Random text: every wrapped line fits unless it is a single word, and no word is lost or changed.
func TestWrapRandom(t *testing.T) {
	rng := rand.New(rand.NewSource(7))
	pieces := []string{"a", "bb", "hello", "{red}x{/}", "{{", "world!", "{#ff0000}tt{/}", "é", "longerword"}
	rt, _, _ := realRT(t, map[string]string{
		"t/wrap.lua": `local Text = load_object("lode/util/text")
local P = {}
function P:run(s, w) return Text.wrap(s, w) end
return P`,
	})
	obj := mustClone(t, rt, "t/wrap")
	for range 300 {
		var words []string
		for n := rng.Intn(30) + 1; n > 0; n-- {
			words = append(words, pieces[rng.Intn(len(pieces))])
		}
		width := rng.Intn(20) + 1
		in := strings.Join(words, " ")
		got, err := wrapCall(rt, obj, in, width)
		if err != nil {
			t.Fatal(err)
		}
		if strings.Join(strings.Fields(got), " ") != in {
			t.Fatalf("words changed: %q -> %q", in, got)
		}
		for _, l := range strings.Split(got, "\n") {
			if n := len([]rune(visible(l))); n > width && len(strings.Fields(l)) > 1 {
				t.Fatalf("width %d: line %q is %d wide, in %q", width, l, n, in)
			}
		}
	}
}

func wrapCall(rt *Runtime, obj *lua.LTable, s string, w int) (string, error) {
	return call(rt, obj, "run", lua.LString(s), lua.LNumber(w))
}
