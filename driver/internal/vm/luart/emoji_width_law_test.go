package luart

import (
	"encoding/json"
	"fmt"
	"math/rand" // nosemgrep: go.lang.security.audit.crypto.math_random.math-random-used -- seeded on purpose, so a failing law replays
	"os"
	"strconv"
	"strings"
	"testing"

	"github.com/quodlex/lexlegis-go"
	"github.com/quodlex/lexlegis-go/gen"

	"github.com/Whealinghold/whealinghold-go/driver/internal/render"
	"github.com/Whealinghold/whealinghold-go/driver/internal/vm"
)

// displayWidth is how many terminal columns s takes, counted without looking at
// the lib: a glyph is 2 (a base from U+1F300, a rune followed by U+FE0F, or a
// pair of regional indicators), a selector, joiner or skin tone adds nothing,
// and the glyph a joiner pulls in adds nothing. Everything else is 1.
func displayWidth(s string) int {
	rs := []rune(s)
	n := 0
	joined := false // the next glyph is part of the one before
	for i := 0; i < len(rs); i++ {
		r := rs[i]
		switch {
		case r == 0xFE0F || (r >= 0x1F3FB && r <= 0x1F3FF):
		case r == 0x200D:
			joined = true
		case r >= 0x1F1E6 && r <= 0x1F1FF:
			if i+1 < len(rs) && rs[i+1] >= 0x1F1E6 && rs[i+1] <= 0x1F1FF {
				i++
			}
			if !joined {
				n += 2
			}
			joined = false
		case r >= 0x1F300 && r <= 0x1FAFF, i+1 < len(rs) && rs[i+1] == 0xFE0F:
			if !joined {
				n += 2
			}
			joined = false
		default:
			n++
			joined = false
		}
	}
	return n
}

// Raw glyphs the Go rule (emojiRun in the renderer) and the Lua rule (Text.width_of)
// both take as one glyph: no bare U+2B50, U+2705, U+274C, U+2753, no lone U+2640 or
// U+2642 after a joiner.
var emojiWidthGlyphs = []string{
	"\U0001F600", "\U0001F44D\U0001F3FD", "\U0001F468\u200D\U0001F469\u200D\U0001F467",
	"\U0001F1EF\U0001F1F5", "\u2764\uFE0F", "\U0001F3F3\uFE0F\u200D\U0001F308",
	"\U0001F469\u200D\U0001F4BB", "\u2600\uFE0F", "\U0001F44B\U0001F3FF",
}

// Tags whose emoji is a whole glyph in both rules. Not star, check, cross or
// question: those are bare BMP symbols (see the law).
var emojiWidthTags = []string{"smile", "heart", "party", "wave", "fire", "sun", "rain", "grin", "moon", "snow"}

// EmojiWidthLaw: the width rule of doc/driver/output.md ("Width") in the real
// lode/util/text.lua and lode/util/box.lua, for text made of ASCII, "ï", known
// {emoji:NAME} tags, raw glyphs (skin tone, joiner, flag, selector) and spacing
// of several widths. For any such text, and a width, a style and an optional title:
//   - Text.width_of equals the columns the rendered text takes (a Go count that
//     does not look at the lib);
//   - every row of Box.draw, for a UTF-8 client, is exactly the box's width, and
//     for an ASCII client (when the text has no raw glyph) is as many characters;
//   - every row of Text.wrap_for is at most the window width.
//
// Known, accepted exceptions, kept out of the generator:
//   - more than 10 tags in one Render call: the 11th and later are ":NAME:", wider
//     or narrower than 2 (the generator makes at most 10 per box or wrap);
//   - an unknown name, which is drawn as ":NAME:" but counts 2;
//   - the bare symbols U+2B50 (star), U+2705 (check), U+274C (cross) and U+2753
//     (question) with no U+FE0F: they are 2 columns in a terminal and 1 in a
//     rune count, so a client counts them its own way;
//   - a bare U+2640 or U+2642 after a joiner, which the Go rule joins and the Lua
//     rule does not;
//   - a reader's spoken word, which may be longer than 2 columns.
type EmojiWidthLaw struct {
	rt    *Runtime
	dir   string
	h     *emojiHost
	drawn int
}

func (l *EmojiWidthLaw) Runs() int { return 40 }

func (l *EmojiWidthLaw) Given() error {
	l.h = &emojiHost{recorder: &recorder{sent: map[vm.ConnID]string{}}}
	rt, err := emojiLawRT(&l.dir, l.rt, l.h, `local req = json_decode(line)
  if req.op == "width" then send(id, tostring(Text.width_of(req.text)))
  elseif req.op == "box" then send(id, Box.draw(req.text, req.opts))
  else send(id, Text.wrap_for(id, req.text)) end`)
	l.rt = rt
	return err
}

func (l *EmojiWidthLaw) AfterRun() error {
	if l.rt != nil {
		l.rt.Close()
		os.RemoveAll(l.dir)
		l.rt = nil
	}
	return nil
}

func (l *EmojiWidthLaw) ask(req map[string]any) string {
	b, err := json.Marshal(req)
	if err != nil {
		panic(err)
	}
	l.h.sent[1] = ""
	if err := l.rt.Input(1, string(b)); err != nil {
		panic(fmt.Sprintf("%s: %v", b, err))
	}
	return l.h.sent[1]
}

var (
	emojiWidthWords  = []string{"a", "bb", "hello", "ab-cd", "na\u00efve", "x1"}
	emojiWidthGaps   = []string{" ", " ", "  ", "   ", "\n", "\n\n"}
	emojiWidthBoxes  = []int{20, 24, 30, 40, 80}
	emojiWidthWraps  = []int{20, 24, 30, 40}
	emojiWidthStyles = []any{nil, "single", "double", "ascii"}
	emojiWidthTitles = []any{nil, "", "Hi", "Party time"}
)

func (l *EmojiWidthLaw) Actions() []lexlegis.ActionDef {
	return []lexlegis.ActionDef{
		lexlegis.Action("measure", lexlegis.Inputs{
			lexlegis.In("seed", gen.Int(0, 1<<30)), lexlegis.In("n", gen.Int(0, 24)),
			lexlegis.In("box", gen.Choice(emojiWidthBoxes)), lexlegis.In("wrap", gen.Choice(emojiWidthWraps)),
			lexlegis.In("style", gen.Choice(emojiWidthStyles)), lexlegis.In("title", gen.Choice(emojiWidthTitles)),
		}, func(seed, n, box, wrap int, style, title any) {
			l.check(seed, n, box, wrap, style, title)
			l.drawn++
		}),
	}
}

func (l *EmojiWidthLaw) Check(c *lexlegis.C) {
	c.Verify(l.drawn >= 0, "drawn %d", l.drawn) // the checks panic inside the action
}

func (l *EmojiWidthLaw) check(seed, n, boxW, wrapW int, style, title any) {
	r := rand.New(rand.NewSource(int64(seed)))
	var b strings.Builder
	tags, glyphs := 0, 0
	part := func() string {
		switch k := r.Intn(4); {
		case k == 0 && tags < 10:
			tags++
			return "{emoji:" + emojiWidthTags[r.Intn(len(emojiWidthTags))] + "}"
		case k == 1:
			glyphs++
			return emojiWidthGlyphs[r.Intn(len(emojiWidthGlyphs))]
		default:
			return emojiWidthWords[r.Intn(len(emojiWidthWords))]
		}
	}
	for i := range n {
		if i > 0 {
			b.WriteString(emojiWidthGaps[r.Intn(len(emojiWidthGaps))])
		}
		for range 1 + r.Intn(2) { // two parts at most: a token is at most 10 columns
			b.WriteString(part())
		}
	}
	text := b.String()
	desc := fmt.Sprintf("text %q, box %d, wrap %d, style %v, title %v", text, boxW, wrapW, style, title)
	utf := render.Profile{UTF8: true}

	// width_of, on one line.
	oneLine := strings.NewReplacer("\n", " ").Replace(text)
	got, _ := strconv.Atoi(l.ask(map[string]any{"op": "width", "text": oneLine}))
	if want := displayWidth(render.Render(oneLine, utf)); got != want {
		panic(fmt.Sprintf("width_of is %d, the text takes %d columns\n%s", got, want, desc))
	}

	// Box.draw.
	opts := map[string]any{"width": boxW, "border": false}
	if style != nil {
		opts["style"] = style
	}
	eff := boxW
	if t, ok := title.(string); ok && t != "" {
		opts["title"] = t
		eff = max(eff, len(t)+6)
	}
	box := l.ask(map[string]any{"op": "box", "text": text, "opts": opts})
	for _, row := range strings.Split(strings.TrimRight(render.Render(box, utf), "\r\n"), "\r\n") {
		if w := displayWidth(row); w != eff {
			panic(fmt.Sprintf("a box row is %d columns, want %d: %q\n%s", w, eff, row, desc))
		}
	}
	if glyphs == 0 { // an ASCII client: a tag is its 2-character stand-in
		for _, row := range strings.Split(strings.TrimRight(render.Render(box, render.Profile{}), "\r\n"), "\r\n") {
			if w := len([]rune(row)); w != eff {
				panic(fmt.Sprintf("an ASCII box row is %d characters, want %d: %q\n%s", w, eff, row, desc))
			}
		}
	}

	// Text.wrap_for.
	l.h.width = strconv.Itoa(wrapW)
	wrapped := l.ask(map[string]any{"op": "wrap", "text": text})
	for _, row := range strings.Split(render.Render(wrapped, utf), "\r\n") {
		if w := displayWidth(row); w > wrapW {
			panic(fmt.Sprintf("a wrapped row is %d columns, window is %d: %q\n%s", w, wrapW, row, desc))
		}
	}
}

func TestEmojiWidthLaw(t *testing.T) {
	lexlegis.Run(t, func() *EmojiWidthLaw { return &EmojiWidthLaw{} })
}
