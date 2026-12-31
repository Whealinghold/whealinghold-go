// Package render turns lib output (text with semantic markup) into the bytes
// one client can display. It is pure: no I/O, no goroutines, no state.
// See doc/driver/output.md for the markup and the rules.
package render

import (
	"fmt"
	"strconv"
	"strings"
	"unicode/utf8"
)

// Colour is the richest colour mode a client supports.
type Colour int

const (
	None Colour = iota
	ANSI16
	ANSI256
	TrueColour
)

// Profile describes one client. The zero value is the most conservative
// client: no colour, ASCII only, no screen reader.
type Profile struct {
	Colour Colour
	UTF8   bool
	Reader bool // screen-reader mode: no colour, drop {visual}, keep {reader}
	// NoEmoji draws the ASCII stand-in for {emoji:NAME} even on a UTF-8 client.
	NoEmoji bool
}

// Escape makes s safe to embed in markup: it renders as the literal text s.
// The lib must pass player-written text through it.
func Escape(s string) string { return strings.ReplaceAll(s, "{", "{{") }

// Render converts markup to client bytes. Block tags and colour never leak out
// of one call: open blocks end at the end of s, and active colour is reset.
func Render(s string, p Profile) string {
	r := renderer{p: p}
	r.b.Grow(len(s) + 16)
	for i := 0; i < len(s); {
		if s[i] == '{' {
			if strings.HasPrefix(s[i:], "{{") {
				r.text('{')
				i += 2
				continue
			}
			if j := strings.IndexByte(s[i:], '}'); j > 0 && r.tag(s[i+1:i+j]) {
				i += j + 1
				continue
			}
			r.text('{') // not a known tag: show it, so typos are visible
			i++
			continue
		}
		if !r.p.UTF8 {
			if n := emojiRun(s[i:]); n > 0 { // one glyph, not one "?" per rune
				r.str("[emoji]")
				i += n
				continue
			}
		}
		c, n := utf8.DecodeRuneInString(s[i:])
		if c == utf8.RuneError && n == 1 {
			c = '\uFFFD'
		}
		r.text(c)
		i += n
	}
	if r.styled {
		r.b.WriteString("\x1b[0m")
	}
	return r.b.String()
}

type renderer struct {
	p              Profile
	b              strings.Builder
	visual, reader bool // inside {visual} / {reader}
	styled         bool // an SGR sequence is active
	emojis         int  // {emoji:NAME} tags drawn so far, for the cap
}

func (r *renderer) hidden() bool {
	return (r.visual && r.p.Reader) || (r.reader && !r.p.Reader)
}

func (r *renderer) colourOn() bool { return r.p.Colour > None && !r.p.Reader && !r.hidden() }

// text writes one rune of content after sanitising it.
func (r *renderer) text(c rune) {
	if r.hidden() {
		return
	}
	switch {
	case c == '\n':
		r.b.WriteString("\r\n")
	case c == '\t':
		r.b.WriteByte('\t')
	case c < 0x20, c == 0x7f, c >= 0x80 && c <= 0x9f: // C0, DEL, C1: terminal control
	case c < 0x80 || r.p.UTF8:
		r.b.WriteRune(c)
	default:
		r.b.WriteString(ascii(c))
	}
}

// tag applies a tag and reports whether name was one.
func (r *renderer) tag(name string) bool {
	if after, ok := strings.CutPrefix(name, "emoji:"); ok && validEmojiName(after) {
		r.emoji(after)
		return true
	}
	switch name {
	case "visual":
		r.visual = true
	case "/visual":
		r.visual = false
	case "reader":
		r.reader = true
	case "/reader":
		r.reader = false
	case "/", "reset":
		if r.styled && r.colourOn() {
			r.b.WriteString("\x1b[0m")
		}
		r.styled = r.styled && !r.colourOn()
	case "bold":
		r.sgr("1")
	default:
		idx, ok := namedColours[name]
		if !ok {
			if len(name) > 1 && name[0] == 'c' {
				n, err := strconv.Atoi(name[1:])
				idx, ok = n, err == nil && n >= 0 && n < 256
			}
		}
		if ok {
			r.sgr(indexed(idx, r.p.Colour))
			return true
		}
		if len(name) == 7 && name[0] == '#' {
			v, err := strconv.ParseUint(name[1:], 16, 32)
			if err != nil {
				return false
			}
			r.sgr(rgb(uint8(v>>16&0xff), uint8(v>>8&0xff), uint8(v&0xff), r.p.Colour))
			return true
		}
		return false
	}
	return true
}

func (r *renderer) sgr(params string) {
	if !r.colourOn() {
		return
	}
	r.b.WriteString("\x1b[" + params + "m")
	r.styled = true
}

var namedColours = map[string]int{
	"black": 0, "red": 1, "green": 2, "yellow": 3,
	"blue": 4, "magenta": 5, "cyan": 6, "white": 7,
}

// indexed returns SGR parameters for palette entry n at colour level lv.
// The first 16 entries use the classic codes, which every colour terminal has.
func indexed(n int, lv Colour) string {
	switch {
	case n < 8:
		return strconv.Itoa(30 + n)
	case n < 16:
		return strconv.Itoa(90 + n - 8)
	case lv == ANSI16:
		return indexed(nearest16(paletteRGB(n)), lv)
	}
	return "38;5;" + strconv.Itoa(n)
}

func rgb(r, g, b uint8, lv Colour) string {
	switch lv {
	case TrueColour:
		return "38;2;" + strconv.Itoa(int(r)) + ";" + strconv.Itoa(int(g)) + ";" + strconv.Itoa(int(b))
	case ANSI256:
		return indexed(nearest256(r, g, b), lv)
	}
	return indexed(nearest16(r, g, b), lv)
}

var ansi16 = [16][3]uint8{
	{0, 0, 0}, {205, 0, 0}, {0, 205, 0}, {205, 205, 0},
	{0, 0, 238}, {205, 0, 205}, {0, 205, 205}, {229, 229, 229},
	{127, 127, 127}, {255, 0, 0}, {0, 255, 0}, {255, 255, 0},
	{92, 92, 255}, {255, 0, 255}, {0, 255, 255}, {255, 255, 255},
}

var cubeLevels = [6]uint8{0, 95, 135, 175, 215, 255}

func paletteRGB(n int) (red, green, blue uint8) {
	switch {
	case n < 16:
		c := ansi16[n]
		return c[0], c[1], c[2]
	case n < 232:
		n -= 16
		return cubeLevels[n/36], cubeLevels[n/6%6], cubeLevels[n%6]
	}
	g := uint8(8 + 10*(n-232)) //nolint:gosec // G115: n is a palette index 232..255, so this is 8..238
	return g, g, g
}

func dist(r1, g1, b1, r2, g2, b2 uint8) int {
	dr, dg, db := int(r1)-int(r2), int(g1)-int(g2), int(b1)-int(b2)
	return dr*dr + dg*dg + db*db
}

func nearest16(r, g, b uint8) int {
	best, bestD := 0, 1<<30
	for i, c := range ansi16 {
		if d := dist(r, g, b, c[0], c[1], c[2]); d < bestD {
			best, bestD = i, d
		}
	}
	return best
}

// nearest256 picks the closest of the 6x6x6 cube and the 24-step grey ramp.
func nearest256(r, g, b uint8) int {
	level := func(v uint8) int { // nearest cube level index
		best, bestD := 0, 1<<30
		for i, l := range cubeLevels {
			d := int(v) - int(l)
			if d*d < bestD {
				best, bestD = i, d*d
			}
		}
		return best
	}
	cube := 16 + 36*level(r) + 6*level(g) + level(b)
	grey := 232 + min(23, max(0, (int(r)+int(g)+int(b))/3-8+5)/10)
	cr, cg, cb := paletteRGB(cube)
	gr, gg, gb := paletteRGB(grey)
	if dist(r, g, b, gr, gg, gb) < dist(r, g, b, cr, cg, cb) {
		return grey
	}
	return cube
}

// asciiMap holds the common non-ASCII characters lib authors use.
var asciiMap = map[rune]string{
	'─': "-", '━': "-", '│': "|", '┃': "|",
	'┌': "+", '┐': "+", '└': "+", '┘': "+", '├': "+", '┤': "+", '┬': "+", '┴': "+", '┼': "+",
	'╔': "+", '╗': "+", '╚': "+", '╝': "+", '═': "=", '║': "|",
	'“': `"`, '”': `"`, '‘': "'", '’': "'",
	'–': "-", '—': "-", '…': "...", '•': "*", '·': ".", '×': "x", '\u00a0': " ",
}

func ascii(c rune) string {
	if s, ok := asciiMap[c]; ok {
		return s
	}
	return "?"
}

// Options are the names Get and Set accept.
var Options = []string{"colour", "utf8", "reader", "emoji"}

var colourNames = [...]string{None: "none", ANSI16: "16", ANSI256: "256", TrueColour: "truecolor"}

// Get returns the value of option name ("colour", "utf8", "reader" or "emoji").
func (p Profile) Get(name string) (string, error) {
	switch name {
	case "colour":
		return colourNames[p.Colour], nil
	case "utf8":
		return onOff(p.UTF8), nil
	case "reader":
		return onOff(p.Reader), nil
	case "emoji":
		return onOff(!p.NoEmoji), nil
	}
	return "", fmt.Errorf("unknown option %q", name)
}

// Set changes option name to value. On error p is unchanged.
func (p *Profile) Set(name, value string) error {
	switch name {
	case "colour":
		for c, n := range colourNames {
			if n == value {
				p.Colour = Colour(c)
				return nil
			}
		}
		return fmt.Errorf("colour must be one of none, 16, 256, truecolor")
	case "utf8", "reader", "emoji":
		if value != "on" && value != "off" {
			return fmt.Errorf("%s must be on or off", name)
		}
		switch name {
		case "utf8":
			p.UTF8 = value == "on"
		case "reader":
			p.Reader = value == "on"
		default:
			p.NoEmoji = value == "off"
		}
		return nil
	}
	return fmt.Errorf("unknown option %q", name)
}

func onOff(b bool) string {
	if b {
		return "on"
	}
	return "off"
}
