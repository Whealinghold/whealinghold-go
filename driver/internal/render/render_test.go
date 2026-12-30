package render

import (
	"regexp"
	"testing"
	"unicode/utf8"
)

var (
	plain  = Profile{}
	c16    = Profile{Colour: ANSI16, UTF8: true}
	c256   = Profile{Colour: ANSI256, UTF8: true}
	c24    = Profile{Colour: TrueColour, UTF8: true}
	reader = Profile{Colour: TrueColour, UTF8: true, Reader: true}
)

func TestRender(t *testing.T) {
	tests := []struct {
		name string
		in   string
		p    Profile
		want string
	}{
		{"newline becomes CRLF", "a\nb", plain, "a\r\nb"},
		{"CR dropped", "a\r\nb", plain, "a\r\nb"},
		{"ESC and controls stripped", "a\x1b[31mb\x07\x7f\u0085c", c24, "a[31mbc"},
		{"escaped brace", Escape("{red}hi"), c24, "{red}hi"},
		{"unknown tag shown", "{bogus} {", plain, "{bogus} {"},
		{"unclosed brace", "{red", c24, "{red"},

		{"no colour strips tags", "{red}hi{/}", plain, "hi"},
		{"16 colour auto reset", "{red}hi", c16, "\x1b[31mhi\x1b[0m"},
		{"explicit reset, no double", "{red}hi{/} there", c16, "\x1b[31mhi\x1b[0m there"},
		{"bold", "{bold}{green}x", c16, "\x1b[1m\x1b[32mx\x1b[0m"},
		{"index 196 at 16", "{c196}x", c16, "\x1b[91mx\x1b[0m"},
		{"index 196 at 256", "{c196}x", c256, "\x1b[38;5;196mx\x1b[0m"},
		{"index 9 everywhere", "{c9}x", c16, "\x1b[91mx\x1b[0m"},
		{"rgb at truecolour", "{#ff0000}x", c24, "\x1b[38;2;255;0;0mx\x1b[0m"},
		{"rgb at 256", "{#ff0000}x", c256, "\x1b[38;5;196mx\x1b[0m"},
		{"rgb grey at 256", "{#808080}x", c256, "\x1b[38;5;244mx\x1b[0m"},
		{"rgb at 16", "{#ff0000}x", c16, "\x1b[91mx\x1b[0m"},
		{"bad index is literal", "{c256}", c24, "{c256}"},
		{"bad hex is literal", "{#gggggg}", c24, "{#gggggg}"},

		{"visual shown normally", "{visual}map{/visual}", c24, "map"},
		{"reader hidden normally", "{reader}text{/reader}", c24, ""},
		{"visual hidden for reader", "a{visual}map{/visual}b", reader, "ab"},
		{"reader shown for reader", "{reader}text{/reader}", reader, "text"},
		{"reader mode strips colour", "{red}hi", reader, "hi"},
		{"unclosed visual ends at the end", "a{visual}map", reader, "a"},
		{"colour in hidden block is dropped", "{visual}{red}x{/visual}y", reader, "y"},

		{"ascii fallback", "┌─┐ “hi” …", plain, `+-+ "hi" ...`},
		{"unknown rune", "é", plain, "?"},
		{"utf8 kept", "é┌", c16, "é┌"},
		{"bad utf8 ascii", "\xff", plain, "?"},
		{"bad utf8 utf8", "\xff", c16, "\uFFFD"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := Render(tt.in, tt.p); got != tt.want {
				t.Errorf("Render(%q) = %q, want %q", tt.in, got, tt.want)
			}
		})
	}
}

var sgrSeq = regexp.MustCompile("\x1b\\[[0-9;]*m")

// FuzzRender checks the safety rules for any input: nothing but our own SGR
// sequences may carry a control byte, and the charset rule holds.
func FuzzRender(f *testing.F) {
	for _, s := range []string{"", "{red}x", "\x1b[2J", "{{", "{#12345", "{visual}a", "é\xff{c9}", "{c1}{/}{/}", "{emoji:smile}\U0001F600\u200d\U0001F600", "{emoji:", "x\u2764\ufe0f"} {
		f.Add(s, uint8(2), true, false, false)
	}
	f.Fuzz(func(t *testing.T, s string, colour uint8, utf, rd, noEmoji bool) {
		p := Profile{Colour: Colour(colour % 4), UTF8: utf, Reader: rd, NoEmoji: noEmoji}
		out := Render(s, p)
		if p.Colour == None || p.Reader {
			for i := range len(out) {
				if out[i] == 0x1b {
					t.Fatalf("ESC in output without colour: %q", out)
				}
			}
		}
		rest := sgrSeq.ReplaceAllString(out, "")
		for i := range len(rest) {
			if c := rest[i]; (c < 0x20 && c != '\r' && c != '\n' && c != '\t') || c == 0x7f {
				t.Fatalf("control byte %#x in %q (input %q)", c, out, s)
			}
			if !p.UTF8 && rest[i] >= 0x80 {
				t.Fatalf("non-ASCII in ASCII output %q", out)
			}
		}
		if p.UTF8 && !utf8.ValidString(out) {
			t.Fatalf("invalid UTF-8 output %q", out)
		}
	})
}

func TestEscapeRoundTrip(t *testing.T) {
	in := "{red}{{x} {visual}"
	if got := Render(Escape(in), Profile{Colour: TrueColour, UTF8: true}); got != in {
		t.Errorf("got %q, want %q", got, in)
	}
}

func TestOptions(t *testing.T) {
	var p Profile
	for _, o := range [][2]string{{"colour", "256"}, {"utf8", "on"}, {"reader", "on"}, {"emoji", "off"}} {
		if err := p.Set(o[0], o[1]); err != nil {
			t.Fatal(err)
		}
		if got, _ := p.Get(o[0]); got != o[1] {
			t.Errorf("Get(%s) = %q, want %q", o[0], got, o[1])
		}
	}
	want := Profile{Colour: ANSI256, UTF8: true, Reader: true, NoEmoji: true}
	if p != want {
		t.Errorf("got %+v, want %+v", p, want)
	}
	for _, o := range [][2]string{{"colour", "pink"}, {"utf8", "yes"}, {"emoji", "maybe"}, {"bogus", "on"}} {
		before := p
		if p.Set(o[0], o[1]) == nil || p != before {
			t.Errorf("Set(%q, %q) should fail and leave p unchanged", o[0], o[1])
		}
	}
	if _, err := p.Get("bogus"); err == nil {
		t.Error("Get(bogus) should fail")
	}
}
