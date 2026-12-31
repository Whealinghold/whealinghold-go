package llm

import (
	"strings"
	"testing"
	"unicode"
	"unicode/utf8"
)

func allowed(s string) bool {
	if !utf8.ValidString(s) {
		return false
	}
	for _, r := range s {
		if r != '\n' && r != '\t' && (r < 0x20 || r == 0x7f || (r >= 0x80 && r <= 0x9f) || (r >= 0x202a && r <= 0x202e) || (r >= 0x2066 && r <= 0x2069) || r == 0x200b || unicode.Is(unicode.Cf, r) || r == 0x061c || r == 0x180e || r == 0x034f || (r >= 0xfe00 && r <= 0xfe0f) || (r >= 0xe0100 && r <= 0xe01ef) || r == 0xfeff) {
			return false
		}
	}
	return true
}

func TestSanitize(t *testing.T) {
	cases := map[string]string{
		"plain {red} text\n\tok": "plain {red} text\n\tok", // markup is the lib's job
		"a\x1b[31mb":             "a[31mb",
		"a\xffb\xc0\xafc":        "abc",
		"a\r\nb\x00c\x7fd":       "a\nbcd",
		"a\u0085b\u009bc":        "abc",
		"a\u202eb\u2066c\u200bd": "abcd",
		"a\U000E0041b\u061cc\u180ed\u00ade\u034ff\ufe0fg\U000E0100h\ufff9i": "abcdefghi",
		"héllo \U0001F600": "héllo \U0001F600",
	}
	for in, want := range cases {
		if got := Sanitize(in); got != want {
			t.Errorf("Sanitize(%q) = %q, want %q", in, got, want)
		}
	}
}

func FuzzSanitize(f *testing.F) {
	for _, s := range []string{"", "a\x1b[0m", "\xff\xfe", "\u202e", strings.Repeat("x", 100)} {
		f.Add(s)
	}
	f.Fuzz(func(t *testing.T, s string) {
		if got := Sanitize(s); !allowed(got) {
			t.Fatalf("Sanitize(%q) = %q", s, got)
		}
	})
}
