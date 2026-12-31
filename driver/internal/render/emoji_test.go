package render

import (
	"math/rand" // nosemgrep: go.lang.security.audit.crypto.math_random.math-random-used -- seeded on purpose, so a failing law replays
	"regexp"
	"strings"
	"testing"
	"unicode/utf8"
)

func TestEmojiTable(t *testing.T) {
	seen := map[string]bool{}
	for _, e := range emojiTable {
		if e.name == "" || e.emoji == "" || e.ascii == "" || e.word == "" {
			t.Errorf("entry %q has an empty field: %+v", e.name, e)
		}
		if !validEmojiName(e.name) {
			t.Errorf("name %q is not a valid NAME", e.name)
		}
		if seen[e.name] {
			t.Errorf("duplicate name %q", e.name)
		}
		seen[e.name] = true
		if len(e.ascii) != 2 {
			t.Errorf("%s: ascii %q must be 2 characters", e.name, e.ascii)
		}
	}
}

func TestRenderEmoji(t *testing.T) {
	utf := Profile{UTF8: true}
	off := Profile{UTF8: true, NoEmoji: true}
	rd := Profile{UTF8: true, Reader: true}
	over := strings.Repeat("{emoji:fire}", 12)
	tests := []struct {
		name, in string
		p        Profile
		want     string
	}{
		{"utf8", "a{emoji:smile}b", utf, "a\U0001F642b"},
		{"heart keeps selector", "{emoji:heart}", utf, "\u2764\uFE0F"},
		{"ascii client", "a{emoji:smile}b", plain, "a:)b"},
		{"option off", "{emoji:smile}", off, ":)"},
		{"reader word", "{emoji:smile}", rd, "smiling face"},
		{"reader ascii client", "{emoji:fire}", Profile{Reader: true}, "fire"},
		{"reader beats option off", "{emoji:smile}", Profile{UTF8: true, Reader: true, NoEmoji: true}, "smiling face"},
		{"unknown name", "{emoji:nope}", utf, ":nope:"},
		{"bad name is literal", "{emoji:Bad Name} {emoji:} {emoji:A}", utf, "{emoji:Bad Name} {emoji:} {emoji:A}"},
		{"name too long", "{emoji:" + strings.Repeat("a", 25) + "}", utf, "{emoji:" + strings.Repeat("a", 25) + "}"},
		{"escaped is text", Escape("{emoji:smile}"), utf, "{emoji:smile}"},
		{"hidden visual in reader", "{visual}{emoji:smile}{/visual}x", rd, "x"},
		{"hidden reader normally", "{reader}{emoji:smile}{/reader}x", utf, "x"},
		{"cap of 10", over, plain, strings.Repeat("/\\", 10) + ":fire::fire:"},
		{"unknown does not count", strings.Repeat("{emoji:zzz}", 5) + over[:10*len("{emoji:fire}")], plain, strings.Repeat(":zzz:", 5) + strings.Repeat("/\\", 10)},
		{"colour kept", "{red}{emoji:fire}", c16, "\x1b[31m\U0001F525\x1b[0m"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := Render(tt.in, tt.p); got != tt.want {
				t.Errorf("Render(%q) = %q, want %q", tt.in, got, tt.want)
			}
		})
	}
	for _, e := range emojiTable { // every entry renders four ways
		in := "{emoji:" + e.name + "}"
		for p, want := range map[Profile]string{utf: e.emoji, off: e.ascii, plain: e.ascii, rd: e.word} {
			if got := Render(in, p); got != want {
				t.Errorf("%s %+v = %q, want %q", e.name, p, got, want)
			}
		}
	}
}

func TestRawEmojiFallback(t *testing.T) {
	tests := []struct{ name, in, want string }{
		{"single", "hi \U0001F600!", "hi [emoji]!"},
		{"heart with selector", "\u2764\uFE0F", "[emoji]"},
		{"zwj family", "\U0001F468\u200D\U0001F469\u200D\U0001F467", "[emoji]"},
		{"skin tone", "\U0001F44D\U0001F3FD", "[emoji]"},
		{"flag", "\U0001F1EB\U0001F1F7", "[emoji]"},
		{"two glyphs", "\U0001F600\U0001F600", "[emoji][emoji]"},
		{"lone regional", "\U0001F1EB", "?"},
		{"plain accent", "é", "?"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := Render(tt.in, plain); got != tt.want {
				t.Errorf("Render(%q) = %q, want %q", tt.in, got, tt.want)
			}
			if got := Render(tt.in, c16); got != tt.in {
				t.Errorf("UTF-8 client changed %q to %q", tt.in, got)
			}
		})
	}
}

// TestEmojiRandomSoup throws shuffled tags, emoji runes and junk at Render.
func TestEmojiRandomSoup(t *testing.T) {
	pieces := []string{"{emoji:smile}", "{emoji:", "{emoji:x y}", "}", "{", "{{", "\U0001F600", "\u200D", "\uFE0F",
		"\U0001F3FD", "\U0001F1EB", "\xff", "a", "\n", "{reader}", "{/reader}", "{visual}", "{/visual}", "{red}", "é"}
	nonASCII := regexp.MustCompile(`[^\x00-\x7f]`)
	rng := rand.New(rand.NewSource(1))
	profiles := []Profile{plain, c16, {UTF8: true, NoEmoji: true}, reader, {Reader: true}}
	for range 2000 {
		var b strings.Builder
		for range rng.Intn(30) {
			b.WriteString(pieces[rng.Intn(len(pieces))])
		}
		for _, p := range profiles {
			out := Render(b.String(), p)
			if p.UTF8 && !utf8.ValidString(out) {
				t.Fatalf("invalid UTF-8 for %q: %q", b.String(), out)
			}
			if !p.UTF8 && nonASCII.MatchString(out) {
				t.Fatalf("non-ASCII for %q: %q", b.String(), out)
			}
		}
	}
}

// Invalid UTF-8 before U+FE0F must not make the run swallow later text.
func TestRawEmojiInvalidBytes(t *testing.T) {
	if got := Render("a\x80\xEF\xB8\x8Fb", plain); got != "a??b" {
		t.Errorf("got %q, want %q", got, "a??b")
	}
}
