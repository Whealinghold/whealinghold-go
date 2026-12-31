package render

import (
	"fmt"
	"math/rand" // nosemgrep: go.lang.security.audit.crypto.math_random.math-random-used -- seeded on purpose, so a failing law replays
	"regexp"
	"strings"
	"testing"
	"unicode/utf8"

	"github.com/quodlex/lexlegis-go"
	"github.com/quodlex/lexlegis-go/gen"
)

// EmojiRenderLaw: Render for the {emoji:NAME} tag, raw emoji glyphs and
// hostile bytes, under any profile (UTF-8, reader, NoEmoji, colour level).
// The input is a random list of pieces. The pieces whose output is known, taken
// alone, render (SGR sequences removed) to a model of doc/driver/output.md,
// exactly (the table is unexported, so the law lives
// in the package). For every sequence these hold:
//   - a client without UTF-8 gets pure ASCII; a UTF-8 client gets valid UTF-8;
//   - a reader gets no table emoji for a tag (the glyph pieces are left out of
//     that check, they are raw text) and a tag never leaves a stand-in;
//   - at most 10 tags are drawn (the 11th and later valid ones are ":NAME:");
//   - an unknown name comes out as ":NAME:", and NoEmoji on UTF-8 gives the
//     2-character stand-in;
//   - no data is lost: an ASCII sentinel appended to any input is still the
//     end of the output (this found a real bug: invalid bytes followed by
//     U+FE0F swallowed the text after them);
//   - output is at most 4 bytes per input byte plus a constant;
//   - colour never leaks: every escape sequence is an SGR and the last one,
//     if there is any, is the reset.
type EmojiRenderLaw struct {
	pieces []pieceDef
	p      Profile
	seen   int
}

type pieceKind int

const (
	pText     pieceKind = iota // ASCII words, newline, tab
	pTag                       // a table name
	pUnknown                   // a valid name that is not in the table
	pLiteral                   // looks like a tag but is not: shown as typed
	pBrace                     // "{{"
	pOpenV                     // {visual}
	pCloseV                    // {/visual}
	pOpenR                     // {reader}
	pCloseR                    // {/reader}
	pColour                    // a colour tag: writes nothing but an SGR
	pGlyph                     // a whole raw emoji glyph
	pInvalid                   // invalid UTF-8, one replacement per byte
	pControl                   // ESC and other control runes: dropped
	pNonASCII                  // a letter or symbol that is not an emoji
	pHostile                   // bare joiners, selectors and the like: properties only
)

type pieceDef struct {
	kind pieceKind
	s    string // what goes into the input
	arg  string // the name, for a tag; the ASCII fallback, for pNonASCII
}

var emojiPieces = func() []pieceDef {
	var out []pieceDef
	add := func(k pieceKind, arg string, ss ...string) {
		for _, s := range ss {
			out = append(out, pieceDef{k, s, arg})
		}
	}
	add(pText, "", "alpha", "beta gamma", "line\nbreak", "tab\there", "x", "12:30:45", ":smile:")
	for _, e := range emojiTable {
		out = append(out, pieceDef{pTag, "{emoji:" + e.name + "}", e.name})
	}
	add(pUnknown, "", "{emoji:zzz}", "{emoji:nope}", "{emoji:a_1}", "{emoji:"+strings.Repeat("q", 24)+"}")
	add(pLiteral, "", "{emoji:Bad}", "{emoji:}", "{emoji:a b}", "{emoji:"+strings.Repeat("a", 25)+"}",
		"{emoji}", "{bogus}", "{emoji:smile }", "{ emoji:smile}", "{EMOJI:smile}", "}")
	add(pBrace, "", "{{", "{{{{")
	add(pOpenV, "", "{visual}")
	add(pCloseV, "", "{/visual}")
	add(pOpenR, "", "{reader}")
	add(pCloseR, "", "{/reader}")
	add(pColour, "", "{red}", "{bold}", "{c200}", "{#ff8800}", "{/}", "{reset}")
	add(pGlyph, "", "\U0001F600", "\U0001F44D\U0001F3FD", "\U0001F468\u200D\U0001F469\u200D\U0001F467",
		"\U0001F1EF\U0001F1F5", "\u2764\uFE0F", "\U0001F3F3\uFE0F\u200D\U0001F308", "\u2600\uFE0F")
	add(pInvalid, "", "\xff", "\xc3", "\xe2\x82", "\xf0\x9f\x98")
	add(pControl, "", "\x1b", "\x1b[31m", "\x00", "\x07", "\x7f", "\u0085", "\r")
	out = append(out, pieceDef{pNonASCII, "\u00e9", "?"}, pieceDef{pNonASCII, "\u2500", "-"},
		pieceDef{pNonASCII, "\u2026", "..."}, pieceDef{pNonASCII, "\u4e2d", "?"})
	add(pHostile, "", "\uFE0F", "\u200D", "\U0001F3FD", "\U0001F1EF", "\xff\uFE0F", "\xc3\uFE0F\xe2", "\u202e",
		"\u200b", "\u00e9\uFE0F", "\u2b50", "\u2705", "\u2640", "\u200D\u2642", "\U0001F600\u200D", "{emoji:smile")
	return out
}()

// emojiTagAt is where the table's tag pieces start in emojiPieces.
var emojiTagAt = func() int {
	for i, pc := range emojiPieces {
		if pc.kind == pTag {
			return i
		}
	}
	panic("no tag piece")
}()

func (l *EmojiRenderLaw) Runs() int       { return 400 }
func (l *EmojiRenderLaw) MaxActions() int { return 3 }

func (l *EmojiRenderLaw) Given() error {
	l.pieces, l.p, l.seen = nil, Profile{}, 0
	return nil
}

var emojiProfileChoices = func() []Profile {
	var out []Profile
	for _, c := range []Colour{None, ANSI16, ANSI256, TrueColour} {
		for mask := range 8 {
			out = append(out, Profile{Colour: c, UTF8: mask&1 != 0, Reader: mask&2 != 0, NoEmoji: mask&4 != 0})
		}
	}
	return out
}()

func (l *EmojiRenderLaw) Actions() []lexlegis.ActionDef {
	return []lexlegis.ActionDef{
		lexlegis.Action("render", lexlegis.Inputs{
			lexlegis.In("seed", gen.Int(0, 1<<30)), lexlegis.In("n", gen.Int(0, 40)),
			lexlegis.In("profile", gen.Int(0, len(emojiProfileChoices)-1)),
			lexlegis.In("burst", gen.Int(0, 14)),
		}, func(seed, n, prof, burst int) {
			r := rand.New(rand.NewSource(int64(seed)))
			var ps []pieceDef
			for range n {
				ps = append(ps, emojiPieces[r.Intn(len(emojiPieces))])
			}
			for range burst { // a run of tags, to pass the cap of 10
				ps = append(ps, emojiPieces[emojiTagAt+r.Intn(len(emojiTable))])
			}
			l.run(ps, emojiProfileChoices[prof])
			l.seen++
		}),
	}
}

func (l *EmojiRenderLaw) Check(c *lexlegis.C) {
	c.Verify(l.seen >= 0, "seen %d", l.seen) // the checks panic inside the action
}

var sgrRe = regexp.MustCompile("\x1b\\[[0-9;]*m")

// model is the expected output (without SGR sequences) for a list of exact
// pieces, written from the rules in doc/driver/output.md.
func emojiModel(ps []pieceDef, p Profile) string {
	var b strings.Builder
	var visual, reader bool
	drawn := 0
	for _, pc := range ps {
		hidden := (visual && p.Reader) || (reader && !p.Reader)
		switch pc.kind {
		case pOpenV:
			visual = true
		case pCloseV:
			visual = false
		case pOpenR:
			reader = true
		case pCloseR:
			reader = false
		}
		if hidden {
			continue
		}
		switch pc.kind {
		case pText:
			b.WriteString(strings.ReplaceAll(pc.s, "\n", "\r\n"))
		case pTag, pUnknown:
			name := strings.TrimSuffix(strings.TrimPrefix(pc.s, "{emoji:"), "}")
			var e emojiEntry
			ok := false
			for _, x := range emojiTable {
				if x.name == name {
					e, ok = x, true
				}
			}
			if !ok || drawn >= 10 {
				b.WriteString(":" + name + ":")
				continue
			}
			drawn++
			switch {
			case p.Reader:
				b.WriteString(e.word)
			case !p.UTF8 || p.NoEmoji:
				b.WriteString(e.ascii)
			default:
				b.WriteString(e.emoji)
			}
		case pLiteral:
			b.WriteString(pc.s)
		case pBrace:
			b.WriteString(strings.Repeat("{", len(pc.s)/2))
		case pGlyph:
			if p.UTF8 {
				b.WriteString(pc.s)
			} else {
				b.WriteString("[emoji]")
			}
		case pInvalid:
			rep := "?"
			if p.UTF8 {
				rep = "\uFFFD"
			}
			b.WriteString(strings.Repeat(rep, len(pc.s)))
		case pControl:
			b.WriteString(strings.Map(func(r rune) rune {
				if r < 0x20 || r == 0x7f || (r >= 0x80 && r <= 0x9f) {
					return -1
				}
				return r
			}, strings.ReplaceAll(strings.ReplaceAll(pc.s, "\x1b", ""), "\r", "")))
		case pNonASCII:
			if p.UTF8 {
				b.WriteString(pc.s)
			} else {
				b.WriteString(pc.arg)
			}
		}
	}
	return b.String()
}

func (l *EmojiRenderLaw) run(ps []pieceDef, p Profile) {
	var in, tagsOnly strings.Builder
	var clean []pieceDef // the pieces whose output is known
	for _, pc := range ps {
		in.WriteString(pc.s)
		if pc.kind != pGlyph && pc.kind != pHostile {
			tagsOnly.WriteString(pc.s)
		}
		if pc.kind != pHostile {
			clean = append(clean, pc)
		}
	}
	desc := fmt.Sprintf("profile %+v, input %q", p, in.String())
	fail := func(f string, a ...any) { panic(fmt.Sprintf(f, a...) + "\n" + desc) }

	out := Render(in.String(), p)
	plain := sgrRe.ReplaceAllString(out, "")
	if strings.Contains(plain, "\x1b") {
		fail("an escape that is not an SGR in %q", out)
	}
	if p.Colour == None || p.Reader {
		if out != plain {
			fail("colour written for a client with none: %q", out)
		}
	} else if all := sgrRe.FindAllString(out, -1); len(all) > 0 && all[len(all)-1] != "\x1b[0m" {
		fail("colour leaks: the last SGR is %q in %q", all[len(all)-1], out)
	}
	if !p.UTF8 {
		for i := range len(out) {
			if out[i] >= 0x80 {
				fail("non-ASCII byte %#x for a client without UTF-8: %q", out[i], out)
			}
		}
	} else if !utf8.ValidString(out) {
		fail("invalid UTF-8 for a UTF-8 client: %q", out)
	}
	if len(out) > 4*len(in.String())+16 {
		fail("output of %d bytes for %d bytes of input", len(out), in.Len())
	}

	// No data loss: a sentinel after anything. The leading space keeps a lone
	// "{" from joining the closing tags; the closers end any open block.
	const sentinel = "~END~"
	end := Render(in.String()+" {/visual}{/reader}"+sentinel, p)
	if !strings.HasSuffix(sgrRe.ReplaceAllString(end, ""), sentinel) {
		fail("the sentinel was lost: %q", end)
	}

	// The same with nothing between the input and the sentinel, so a run that
	// takes too many bytes eats the sentinel itself. Only when no block is open
	// at the end (the model tracks that), as an open one hides the sentinel.
	var visual, reader bool
	for _, pc := range ps {
		switch pc.kind {
		case pOpenV:
			visual = true
		case pCloseV:
			visual = false
		case pOpenR:
			reader = true
		case pCloseR:
			reader = false
		}
	}
	if (!visual || !p.Reader) && (!reader || p.Reader) {
		if end := Render(in.String()+sentinel, p); !strings.HasSuffix(sgrRe.ReplaceAllString(end, ""), sentinel) {
			fail("the sentinel right after the input was lost: %q", end)
		}
	}

	if p.Reader {
		got := Render(tagsOnly.String(), p)
		for _, e := range emojiTable {
			if strings.Contains(got, e.emoji) {
				fail("a reader got the emoji %q: %q", e.name, got)
			}
		}
	}

	// The known pieces alone, exactly. They stay known in any order.
	var cin strings.Builder
	for _, pc := range clean {
		cin.WriteString(pc.s)
	}
	if got, want := sgrRe.ReplaceAllString(Render(cin.String(), p), ""), emojiModel(clean, p); got != want {
		fail("clean input %q\ngot  %q\nwant %q", cin.String(), got, want)
	}
}

func TestEmojiRenderLaw(t *testing.T) {
	lexlegis.Run(t, func() *EmojiRenderLaw { return &EmojiRenderLaw{} })
}
