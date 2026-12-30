package luart

import (
	"strings"
	"testing"
	"unicode/utf8"

	lua "github.com/yuin/gopher-lua"

	"github.com/Whealinghold/whealinghold-go/driver/internal/render"
)

func probeBox(t *testing.T, call string) string {
	t.Helper()
	rt, _, _ := realRT(t, map[string]string{
		"t/probe.lua": `local Box = load_object("lode/util/box")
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

// Every line of a box is as wide as the box, in each style, with markup in the text.
func TestBoxLinesAlign(t *testing.T) {
	for _, style := range []string{"single", "double", "ascii"} {
		got := probeBox(t, `Box.draw("{red}red{/} word and {{brace}} a longer line to wrap\n\nlast", {title = "Notice", width = 20, style = "`+style+`"})`)
		shown := render.Render(got, render.Profile{UTF8: true})
		lines := strings.Split(strings.TrimRight(shown, "\r\n"), "\r\n")
		if len(lines) < 6 {
			t.Fatalf("%s: too few lines: %q", style, shown)
		}
		for _, l := range lines {
			if n := utf8.RuneCountInString(l); n != 20 {
				t.Errorf("%s: line %q is %d wide, want 20", style, l, n)
			}
		}
		if !strings.Contains(lines[0], " Notice ") {
			t.Errorf("%s: no title in %q", style, lines[0])
		}
	}
}

// No UTF-8 gives plain ASCII borders; a reader gets the title and text and no border.
func TestBoxClientModes(t *testing.T) {
	got := probeBox(t, `Box.draw("hello", {title = "Notice", width = 20})`)
	if plain := render.Render(got, render.Profile{}); strings.ContainsAny(plain, "┌│─┐└┘") ||
		!strings.HasPrefix(plain, "+- Notice -") {
		t.Errorf("ascii fallback: %q", plain)
	}
	if r := render.Render(got, render.Profile{Reader: true}); r != "Notice:\r\nhello\r\n" {
		t.Errorf("reader: %q", r)
	}
	if bare := probeBox(t, `Box.draw("hi", {width = 10})`); render.Render(bare, render.Profile{Reader: true}) != "hi\r\n" {
		t.Errorf("untitled reader box: %q", render.Render(bare, render.Profile{Reader: true}))
	}
}

// A title wider than the box widens it instead of breaking the border.
func TestBoxLongTitleWidens(t *testing.T) {
	got := render.Render(probeBox(t, `Box.draw("x", {title = "A very long title", width = 8})`), render.Profile{UTF8: true})
	for _, l := range strings.Split(strings.TrimRight(got, "\r\n"), "\r\n") {
		if n := utf8.RuneCountInString(l); n != 23 {
			t.Errorf("line %q is %d wide, want 23", l, n)
		}
	}
}

// draw_for fits the client's window (opts.width is the most), and the same box degrades by
// profile: UTF-8 borders, ASCII borders, and for a screen reader no border at all.
func TestBoxDrawForFitsAndDegrades(t *testing.T) {
	const prompt = "Account name, 'new' to register, or 'quit':"
	for _, tc := range []struct {
		window string
		wide   int
	}{{"0", 60}, {"80", 60}, {"30", 30}} {
		rt, _ := a11yRT(t, map[string]string{"width": tc.window}, [2]string{"t/box.lua", `local Box = load_object("lode/util/box")
local P = {}
function P:run(s) return Box.draw_for(1, s, {}) end
return P`})
		got, err := call(rt, mustClone(t, rt, "t/box"), "run", lua.LString(prompt))
		if err != nil {
			t.Fatal(err)
		}
		utf := strings.Split(strings.TrimRight(render.Render(got, render.Profile{UTF8: true}), "\r\n"), "\r\n")
		for _, l := range utf {
			if n := utf8.RuneCountInString(l); n != tc.wide {
				t.Errorf("window %s: %q is %d wide, want %d", tc.window, l, n, tc.wide)
			}
		}
		ascii := render.Render(got, render.Profile{})
		if strings.ContainsAny(ascii, "┌┐└┘─│") || !strings.HasPrefix(ascii, "+-") || !strings.Contains(ascii, "| Account name") {
			t.Errorf("window %s: ascii: %q", tc.window, ascii)
		}
		if r := render.Render(got, render.Profile{Reader: true}); strings.ContainsAny(r, "+-|┌│") && tc.window == "0" || !strings.Contains(strings.Join(strings.Fields(r), " "), "Account name, 'new' to register, or 'quit':") {
			t.Errorf("window %s: reader: %q", tc.window, r)
		}
	}
}

func boxRT(t *testing.T, extra map[string]string, call string) string {
	t.Helper()
	files := map[string]string{"t/probe.lua": `local Box = load_object("lode/util/box")
local P = {}
function P:run() return ` + call + ` end
return P`}
	for k, v := range extra {
		files[k] = v
	}
	rt, _, _ := realRT(t, files)
	got, err := call_(rt, t)
	if err != nil {
		t.Fatalf("%s: %v", call, err)
	}
	return got
}

// A solid colour, a gradient, and bad specs; the visible shape never changes.
func TestBoxBorderColour(t *testing.T) {
	plain := render.Render(boxRT(t, nil, `Box.draw("hi", {width = 12})`), render.Profile{UTF8: true})

	solid := boxRT(t, nil, `Box.draw("hi", {width = 12, border = "cyan"})`)
	if !strings.Contains(solid, "{cyan}┌") || render.Render(solid, render.Profile{UTF8: true}) != plain {
		t.Errorf("solid: %q", solid)
	}
	if got := render.Render(solid, render.Profile{UTF8: true, Colour: render.TrueColour}); !strings.Contains(got, "\x1b[36m") {
		t.Errorf("solid colour reaches the client: %q", got)
	}

	grad := boxRT(t, nil, `Box.draw("hi", {width = 12, border = {"#ff0000", "#0000ff"}})`)
	if !strings.Contains(grad, "{#ff0000}┌") || !strings.Contains(grad, "{#0000ff}┐") {
		t.Errorf("gradient ends: %q", grad)
	}
	if got := render.Render(grad, render.Profile{UTF8: true}); got != plain {
		t.Errorf("gradient changes the shape: %q", got)
	}
	three := boxRT(t, nil, `Box.draw("hi", {width = 11, border = {"#ff0000", "#00ff00", "#0000ff"}})`)
	if !strings.Contains(three, "{#00ff00}") {
		t.Errorf("middle stop: %q", three)
	}

	for _, bad := range []string{`"{evil}"`, `"c999"`, `"#12"`, `{"#ff0000"}`, `{"red", "blue"}`, `42`} {
		if got := boxRT(t, nil, `Box.draw("hi", {width = 12, border = `+bad+`})`); strings.Contains(got, "{c") || strings.Contains(got, "{#") || strings.Contains(got, "{evil}") {
			t.Errorf("bad border %s coloured the box: %q", bad, got)
		}
	}
}

// The reader never sees the border or its colour, and a client without colour gets none.
func TestBoxBorderColourDegrades(t *testing.T) {
	got := boxRT(t, nil, `Box.draw("hi", {title = "T", width = 12, border = {"#ff0000", "#0000ff"}})`)
	if r := render.Render(got, render.Profile{Reader: true}); r != "T:\r\nhi\r\n" {
		t.Errorf("reader: %q", r)
	}
	if n := render.Render(got, render.Profile{UTF8: true}); strings.Contains(n, "\x1b") {
		t.Errorf("no-colour client got escapes: %q", n)
	}
	if c := render.Render(got, render.Profile{UTF8: true, Colour: render.TrueColour}); !strings.Contains(c, "\x1b[38;2;255;0;0m") {
		t.Errorf("truecolor client: %q", c)
	}
}

// The game's config is the default, and a call can override it, including with false.
func TestBoxBorderGameDefault(t *testing.T) {
	cfg := map[string]string{"game/config/box.lua": `return { border = "magenta", style = "double", width = 20 }`}
	d := boxRT(t, cfg, `Box.draw("hi")`)
	if !strings.Contains(d, "{magenta}╔") {
		t.Errorf("game default colour and style: %q", d)
	}
	if got := render.Render(d, render.Profile{UTF8: true}); !strings.HasPrefix(got, "╔"+strings.Repeat("═", 18)+"╗") {
		t.Errorf("game default width: %q", got)
	}
	if o := boxRT(t, cfg, `Box.draw("hi", {border = "#00ff00", style = "single"})`); !strings.Contains(o, "{#00ff00}┌") || strings.Contains(o, "magenta") {
		t.Errorf("call overrides default: %q", o)
	}
	if o := boxRT(t, cfg, `Box.draw("hi", {border = false})`); strings.Contains(o, "magenta") || !strings.Contains(o, "╔") {
		t.Errorf("border = false turns the default off, other defaults stay: %q", o)
	}
	if got := render.Render(boxRT(t, cfg, `Box.draw_for(1, "hi", {})`), render.Profile{}); got == "" {
		t.Errorf("draw_for with no client option")
	}
}
