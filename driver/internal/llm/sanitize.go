package llm

import (
	"strings"
	"unicode"
)

// Sanitize makes a reply safe to hold and pass on as data. It drops invalid UTF-8
// (so no 0xFF telnet IAC byte survives), control characters except newline and tab
// (so no ESC, CR, NUL or DEL), the C1 range, and the bidirectional and zero-width
// formatting characters that can fake layout. It does not touch "{": the lib calls
// escape() for that (contracts/llm.md).
func Sanitize(s string) string {
	s = strings.ToValidUTF8(s, "")
	return strings.Map(func(r rune) rune {
		switch {
		case r == '\n', r == '\t':
			return r
		case r < 0x20, r == 0x7f, r >= 0x80 && r <= 0x9f:
			return -1
		case unicode.Is(unicode.Cf, r), r == 0x061c, r == 0x180e, r == 0x034f, r >= 0xfe00 && r <= 0xfe0f, r >= 0xe0100 && r <= 0xe01ef:
			return -1
		case r >= 0x200b && r <= 0x200f, r >= 0x202a && r <= 0x202e, r >= 0x2060 && r <= 0x206f, r == 0xfeff, r == 0x2028, r == 0x2029:
			return -1
		}
		return r
	}, s)
}
