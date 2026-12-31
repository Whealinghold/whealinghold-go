package luart

import (
	"encoding/json"
	"fmt"
	"math/rand" // nosemgrep: go.lang.security.audit.crypto.math_random.math-random-used -- seeded on purpose, so a failing law replays
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"unicode/utf8"

	"testing"

	"github.com/quodlex/lexlegis-go"
	"github.com/quodlex/lexlegis-go/gen"

	"github.com/Whealinghold/whealinghold-go/driver/internal/render"
	"github.com/Whealinghold/whealinghold-go/driver/internal/vm"
)

// BoxLaw: lode/util/box.lua, for any text, width, title, style and border spec.
//
//   - Shape. Every line of the box, and so the box, is as wide as the width the call asked for
//     (a title wider than the box widens it, a floor of 6 applies, and a word wider than the
//     box may run over the right border, so that case is checked only on the top and bottom).
//   - Colour never changes the shape: the same call with border = false draws the same box.
//   - A border spec the docs allow colours the border; any other spec (a typo, one stop, a
//     number) gives no colour at all and no tag leaks into the text.
//   - Clients. Without colour or UTF-8 every character is ASCII. A screen reader gets the
//     title and then exactly the words of the text, and no border. A client with colour never
//     sees a colour tag as text.
//   - The text's markup is its own: "{{" is one brace, and a title is never empty or numeric.
type BoxLaw struct {
	rt    *Runtime
	dir   string
	h     *recorder
	drawn int
}

const boxLawMaster = `local Box = load_object("lode/util/box")
local M = {}
function M:create() end
function M:connect() end
function M:disconnect() end
function M:heartbeat() end
function M:input(id, line)
  local req = json_decode(line)
  send(id, Box.draw(req.text, req.opts))
end
return M`

func (l *BoxLaw) Runs() int { return 40 }

func (l *BoxLaw) Given() error {
	if l.rt != nil {
		l.rt.Close()
		os.RemoveAll(l.dir)
	}
	dir, err := os.MkdirTemp("", "boxlaw")
	if err != nil {
		return err
	}
	l.dir = dir
	if err := os.CopyFS(dir, os.DirFS("../../../../lib")); err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Join(dir, "t"), 0o700); err != nil {
		return err
	}
	if err := os.WriteFile(filepath.Join(dir, "t/master.lua"), []byte(boxLawMaster), 0o600); err != nil {
		return err
	}
	l.h = &recorder{sent: map[vm.ConnID]string{}}
	l.rt, err = New(Config{LibDir: dir, Master: "t/master"}, l.h)
	return err
}

// draw asks the lib for a box. opts has only the keys the call sets.
func (l *BoxLaw) draw(text string, opts map[string]any) string {
	req, err := json.Marshal(map[string]any{"text": text, "opts": opts})
	if err != nil {
		panic(err)
	}
	l.h.sent[1] = ""
	if err := l.rt.Input(1, string(req)); err != nil {
		panic(fmt.Sprintf("draw %s: %v", req, err))
	}
	return l.h.sent[1]
}

var (
	boxWords    = []string{"a", "bb", "hello", "world", "wörld", "naïve", "{{", "x-ray", "supercalifragilisticexpialidocious-and-more", "…"}
	boxTitles   = []any{nil, "", "T", "Notice", "A very long title indeed", "Ünï", 42}
	boxStyles   = []any{nil, "single", "double", "ascii", "bogus", 7}
	boxWidths   = []any{nil, 0, 3, 6, 10, 20, 40, 80}
	boxBorders  = []any{nil, false, "cyan", "white", "c33", "c255", "c007", "c256", "#33aaff", "#33AAFF", "{evil}", "", 5, true, "red}{red", []any{"#ff0000", "#0000ff"}, []any{"#ff0000", "#00ff00", "#0000ff"}, []any{"#ff0000"}, []any{"red", "blue"}, []any{"#ff0000", "bad"}, []any{}, []any{"#000000", "#ffffff", "#000000", "#ffffff"}}
	boxColour   = regexp.MustCompile(`^(?:black|red|green|yellow|blue|magenta|cyan|white|c(?:[0-9]|[1-9][0-9]|1[0-9][0-9]|2[0-4][0-9]|25[0-5])|#[0-9a-fA-F]{6})$`)
	boxHex      = regexp.MustCompile(`^#[0-9a-fA-F]{6}$`)
	boxTag      = regexp.MustCompile(`\{[^{}]*\}`)
	boxBorderRe = regexp.MustCompile(`[┌┐└┘─│═║╔╗╚╝]`)
)

// shippedBorder is the default in lode/defaults/box.lua.
var shippedBorder = []any{"#3b82f6", "#a855f7"}

// validBorder says whether a border spec colours the box, and the colours of its stops.
func validBorder(spec any) (stops []string, ok bool) {
	switch v := spec.(type) {
	case string:
		if boxColour.MatchString(v) {
			return []string{v}, true
		}
	case []any:
		if len(v) < 2 {
			return nil, false
		}
		for _, s := range v {
			str, isStr := s.(string)
			if !isStr || !boxHex.MatchString(str) {
				return nil, false
			}
			stops = append(stops, str)
		}
		return stops, true
	}
	return nil, false
}

func visibleWidth(word string) int {
	return utf8.RuneCountInString(strings.ReplaceAll(word, "{{", "{"))
}

func (l *BoxLaw) Actions() []lexlegis.ActionDef {
	return []lexlegis.ActionDef{
		lexlegis.Action("draw", lexlegis.Inputs{
			lexlegis.In("seed", gen.Int(0, 1<<30)), lexlegis.In("words", gen.Int(0, 30)),
			lexlegis.In("title", gen.Choice(boxTitles)), lexlegis.In("style", gen.Choice(boxStyles)),
			lexlegis.In("width", gen.Choice(boxWidths)), lexlegis.In("border", gen.Choice(boxBorders)),
		}, func(seed, words int, title, style, width, border any) {
			l.check(seed, words, title, style, width, border)
			l.drawn++
		}),
	}
}

func (l *BoxLaw) Check(c *lexlegis.C) {
	c.Verify(l.drawn >= 0, "drawn %d", l.drawn) // every check panics inside the action
}

func (l *BoxLaw) check(seed, nwords int, title, style, width, border any) {
	r := rand.New(rand.NewSource(int64(seed)))
	var b strings.Builder
	hasBrace := false
	for range nwords {
		switch r.Intn(8) {
		case 0:
			b.WriteString("\n")
		case 1:
			b.WriteString("\n\n  ")
		default:
			w := boxWords[r.Intn(len(boxWords))]
			hasBrace = hasBrace || strings.Contains(w, "{{")
			b.WriteString(w + " ")
		}
	}
	text := b.String()

	opts := map[string]any{}
	for k, v := range map[string]any{"title": title, "style": style, "width": width, "border": border} {
		if v != nil {
			opts[k] = v
		}
	}
	raw := l.draw(text, opts)
	desc := fmt.Sprintf("text %q opts %v", text, opts)

	// The numbers the call implies.
	eff := 60
	if w, ok := width.(int); ok {
		eff = w
	}
	titleStr, hasTitle := title.(string)
	hasTitle = hasTitle && titleStr != "" // an empty or non-string title means no title
	if hasTitle {
		eff = max(eff, visibleWidth(titleStr)+6)
	}
	eff = max(eff, 6)

	// 1. Shape.
	plain := render.Render(raw, render.Profile{UTF8: true})
	lines := strings.Split(strings.TrimRight(plain, "\r\n"), "\r\n")
	overflow := false
	// A line's leading spaces repeat on its wrapped lines (Text.wrap), so they count with a word.
	for _, ln := range strings.Split(text, "\n") {
		indent := len(ln) - len(strings.TrimLeft(ln, " "))
		for _, w := range strings.Fields(ln) {
			overflow = overflow || indent+visibleWidth(w) > eff-4
		}
	}
	for i, ln := range lines {
		n := utf8.RuneCountInString(ln)
		edge := i == 0 || i == len(lines)-1
		if n != eff && (edge || !overflow) {
			panic(fmt.Sprintf("line %d is %d wide, want %d: %q\n%s", i, n, eff, ln, desc))
		}
	}
	tl := map[string]string{"double": "╔"}[fmt.Sprint(style)]
	if tl == "" {
		tl = "┌"
	}
	if fmt.Sprint(style) == "ascii" {
		tl = "+"
	}
	if !strings.HasPrefix(lines[0], tl) {
		panic(fmt.Sprintf("top line %q does not start with %q\n%s", lines[0], tl, desc))
	}

	// 2. Colour never changes the shape.
	bare := map[string]any{}
	for k, v := range opts {
		bare[k] = v
	}
	bare["border"] = false
	if got := render.Render(l.draw(text, bare), render.Profile{UTF8: true}); got != plain {
		panic(fmt.Sprintf("border changed the shape:\n%q\n%q\n%s", plain, got, desc))
	}

	// 3. Which colour, if any. An absent border is the shipped gradient; false is none.
	spec := border
	if border == nil {
		spec = shippedBorder
	}
	stops, coloured := validBorder(spec)
	var colourTags []string
	for _, tag := range boxTag.FindAllString(strings.ReplaceAll(raw, "{{", ""), -1) {
		switch tag {
		case "{visual}", "{/visual}", "{reader}", "{/reader}", "{/}":
		default:
			colourTags = append(colourTags, tag)
		}
	}
	if !coloured && len(colourTags) != 0 {
		panic(fmt.Sprintf("no colour was asked for, but the box has %v\n%s", colourTags[:min(3, len(colourTags))], desc))
	}
	if coloured {
		if len(colourTags) == 0 {
			panic("a valid border has no colour: " + desc)
		}
		if first := colourTags[0]; first != "{"+stops[0]+"}" {
			panic(fmt.Sprintf("the first border glyph is %s, want {%s}\n%s", first, stops[0], desc))
		}
		if len(stops) == 1 {
			for _, t := range colourTags {
				if t != colourTags[0] {
					panic(fmt.Sprintf("a solid colour changes: %v\n%s", colourTags[:min(4, len(colourTags))], desc))
				}
			}
		}
		for _, t := range colourTags {
			if !boxColour.MatchString(strings.Trim(t, "{}")) {
				panic(fmt.Sprintf("tag %s is not a colour\n%s", t, desc))
			}
		}
		// The top line ends on the last stop (the corner is the last glyph).
		if len(stops) > 1 {
			top := strings.SplitN(raw, "\n", 2)[0]
			tags := boxTag.FindAllString(top, -1)
			var last string
			for _, t := range tags {
				if strings.HasPrefix(t, "{#") {
					last = t
				}
			}
			if last != "{"+strings.ToLower(stops[len(stops)-1])+"}" && last != "{"+stops[len(stops)-1]+"}" {
				panic(fmt.Sprintf("the top line ends on %s, want the last stop %s\n%s", last, stops[len(stops)-1], desc))
			}
		}
	}

	// 4. A client with colour never sees a tag as text (unless the text has "{{").
	if !hasBrace {
		if got := render.Render(raw, render.Profile{UTF8: true, Colour: render.TrueColour}); strings.Contains(got, "{") {
			panic(fmt.Sprintf("a tag shows as text: %q\n%s", got, desc))
		}
	}

	// 5. No UTF-8 and no colour: ASCII only.
	for _, ch := range render.Render(raw, render.Profile{}) {
		if ch > 127 {
			panic(fmt.Sprintf("non-ASCII %q for a client without UTF-8\n%s", ch, desc))
		}
	}

	// 6. A screen reader: the title, then the words of the text, and no border.
	reader := render.Render(raw, render.Profile{Reader: true})
	want := strings.Fields(render.Render(text, render.Profile{Reader: true}))
	if hasTitle {
		want = append(strings.Fields(render.Render(titleStr+":", render.Profile{Reader: true})), want...)
	}
	if got := strings.Fields(reader); strings.Join(got, " ") != strings.Join(want, " ") {
		panic(fmt.Sprintf("reader hears %q, want %q\n%s", got, want, desc))
	}
	if boxBorderRe.MatchString(reader) {
		panic(fmt.Sprintf("a reader got a border: %q\n%s", reader, desc))
	}
}

func TestBoxLaw(t *testing.T) {
	lexlegis.Run(t, func() *BoxLaw { return &BoxLaw{} })
}
