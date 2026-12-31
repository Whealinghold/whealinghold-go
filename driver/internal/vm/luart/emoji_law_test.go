package luart

import (
	"fmt"
	"math/rand" // nosemgrep: go.lang.security.audit.crypto.math_random.math-random-used -- seeded on purpose, so a failing law replays
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"

	"github.com/quodlex/lexlegis-go"
	"github.com/quodlex/lexlegis-go/gen"

	"github.com/Whealinghold/whealinghold-go/driver/internal/render"
	"github.com/Whealinghold/whealinghold-go/driver/internal/vm"
)

// emojiHost is the test recorder with a window width, for Text.wrap_for.
type emojiHost struct {
	*recorder
	width string
}

func (h *emojiHost) Option(_ vm.ConnID, name string) (string, error) {
	switch name {
	case "width":
		return h.width, nil
	case "reader":
		return "off", nil
	}
	return "", nil
}

// emojiLawRT starts the real lib with a test master whose input apply is src.
func emojiLawRT(dir *string, old *Runtime, host vm.Host, src string) (*Runtime, error) {
	if old != nil {
		old.Close()
		os.RemoveAll(*dir)
	}
	d, err := os.MkdirTemp("", "emojilaw")
	if err != nil {
		return nil, err
	}
	*dir = d
	if err := os.CopyFS(d, os.DirFS("../../../../lib")); err != nil {
		return nil, err
	}
	if err := os.MkdirAll(filepath.Join(d, "t"), 0o700); err != nil {
		return nil, err
	}
	master := `local Emoji = load_object("lode/util/emoji")
local Text = load_object("lode/util/text")
local Box = load_object("lode/util/box")
local M = {}
function M:create() end
function M:connect() end
function M:disconnect() end
function M:heartbeat() end
function M:input(id, line)
` + src + `
end
return M`
	if err := os.WriteFile(filepath.Join(d, "t/master.lua"), []byte(master), 0o600); err != nil {
		return nil, err
	}
	return New(Config{LibDir: d, Master: "t/master"}, host)
}

// emojiExpandModel is Emoji.expand written independently, from doc/lib/emoji.md:
// escape, then each :name: (a letter first, then letters, digits and "_", at most
// 24 characters in all) becomes {emoji:name}. Matches are taken left to right and
// never overlap; a match that is too long is left as it is and still used up.
var emojiShortcode = regexp.MustCompile(`:([a-z][a-z0-9_]*):`)

func emojiExpandModel(s string) string {
	s = strings.ReplaceAll(s, "{", "{{")
	return emojiShortcode.ReplaceAllStringFunc(s, func(m string) string {
		if n := m[1 : len(m)-1]; len(n) <= 24 {
			return "{emoji:" + n + "}"
		}
		return m
	})
}

var emojiTagRe = regexp.MustCompile(`^\{emoji:[a-z][a-z0-9_]{0,23}\}`)

// emojiOnlyOwnTags says whether every "{" of marked text is half of a "{{" or
// starts a valid {emoji:name}, reading left to right as the renderer does.
func emojiOnlyOwnTags(s string) bool {
	for i := 0; i < len(s); {
		switch {
		case s[i] != '{':
			i++
		case strings.HasPrefix(s[i:], "{{"):
			i += 2
		default:
			m := emojiTagRe.FindString(s[i:])
			if m == "" {
				return false
			}
			i += len(m)
		}
	}
	return true
}

var emojiHostileTokens = []string{
	"{red}", "{reader}", "{/reader}", "{visual}", "{/visual}", "{bold}", "{#ff0000}", "{", "}", "{{", "{{{", "{emoji:smile}", "{emoji:",
	":", "::", ":::", ":smile:", ":wave::heart:", ":wave:heart:", ":Smile:", ":SMILE:", ":a b:", ":a-b:", ": smile :",
	"12:30:45", "10:00:00:smile:", ":1up:", ":_x:", ":x_:", ":a1_b2:", ":é:", ":nope:", ":zzz:",
	":" + strings.Repeat("a", 24) + ":", ":" + strings.Repeat("a", 25) + ":", ":" + strings.Repeat("a", 30) + ":", ":a" + strings.Repeat("1", 23) + ":",
	"\xff", "\xc3", "\xe2\x82", "\u202e", "\u200b", "\u200d", "\U0001F600", "\ufe0f", "\x1b[31m", "\x00",
	"text", "hello world", " ", "  ", "\t",
}

// EmojiExpandLaw: lode/util/emoji.lua, the real file in the real Lua runtime, for
// hostile player text (markup, braces, colons, times, upper case, a space inside,
// digit-first and 25-character names, shortcodes side by side, invalid UTF-8, bidi
// and zero-width characters).
//   - The result equals an independent Go model of the rule (escape, then each
//     :name: with a letter first and 24 characters at most becomes {emoji:name}).
//   - Every "{" in the result is half of "{{" or starts a valid {emoji:name}, so a
//     player can never write another tag; a colour client sees no colour from it.
type EmojiExpandLaw struct {
	rt    *Runtime
	dir   string
	h     *recorder
	drawn int
}

func (l *EmojiExpandLaw) Runs() int { return 60 }

func (l *EmojiExpandLaw) Given() error {
	l.h = &recorder{sent: map[vm.ConnID]string{}}
	rt, err := emojiLawRT(&l.dir, l.rt, l.h, `send(id, Emoji.expand(line))`)
	l.rt = rt
	return err
}

func (l *EmojiExpandLaw) AfterRun() error {
	if l.rt != nil {
		l.rt.Close()
		os.RemoveAll(l.dir)
		l.rt = nil
	}
	return nil
}

func (l *EmojiExpandLaw) Actions() []lexlegis.ActionDef {
	return []lexlegis.ActionDef{
		lexlegis.Action("expand", lexlegis.Inputs{
			lexlegis.In("seed", gen.Int(0, 1<<30)), lexlegis.In("n", gen.Int(0, 14)),
		}, func(seed, n int) {
			r := rand.New(rand.NewSource(int64(seed)))
			var b strings.Builder
			for range n {
				b.WriteString(emojiHostileTokens[r.Intn(len(emojiHostileTokens))])
				if r.Intn(3) == 0 {
					b.WriteString(" ")
				}
			}
			l.check(b.String())
			l.drawn++
		}),
	}
}

func (l *EmojiExpandLaw) Check(c *lexlegis.C) {
	c.Verify(l.drawn >= 0, "drawn %d", l.drawn) // the checks panic inside the action
}

func (l *EmojiExpandLaw) check(text string) {
	l.h.sent[1] = ""
	if err := l.rt.Input(1, text); err != nil {
		panic(fmt.Sprintf("expand %q: %v", text, err))
	}
	got := l.h.sent[1]
	if want := emojiExpandModel(text); got != want {
		panic(fmt.Sprintf("expand(%q)\n got  %q\n want %q", text, got, want))
	}
	if !emojiOnlyOwnTags(got) {
		panic(fmt.Sprintf("expand(%q) = %q holds a tag that is not an emoji tag", text, got))
	}
	for _, p := range []render.Profile{{UTF8: true, Colour: render.TrueColour}, {UTF8: true, Reader: true}} {
		out := render.Render(got, p)
		if strings.Contains(out, "\x1b") {
			panic(fmt.Sprintf("expand(%q) drew colour: %q", text, out))
		}
		// A typed {reader} stays text, also for a screen reader.
		if p.Reader && strings.Contains(text, "{reader}") && !strings.Contains(out, "{reader}") {
			panic(fmt.Sprintf("a typed {reader} acted as markup: %q -> %q", text, out))
		}
	}
}

func TestEmojiExpandLaw(t *testing.T) {
	lexlegis.Run(t, func() *EmojiExpandLaw { return &EmojiExpandLaw{} })
}
