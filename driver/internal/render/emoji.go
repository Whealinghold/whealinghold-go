package render

import "unicode/utf8"

// maxEmoji is how many {emoji:NAME} tags one Render call draws.
// Later valid tags render as :NAME:. See doc/driver/output.md, "Emoji".
const maxEmoji = 10

// emojiEntry is one row of the fixed, genre-neutral emoji table.
type emojiEntry struct{ name, emoji, ascii, word string }

// emojiTable is the whole vocabulary. Every ascii is exactly 2 characters so
// a tag is 2 columns in the emoji and the ASCII renderings.
var emojiTable = []emojiEntry{
	{"smile", "\U0001F642", ":)", "smiling face"},
	{"grin", "\U0001F600", ":D", "grinning face"},
	{"laugh", "\U0001F602", "XD", "laughing face"},
	{"wink", "\U0001F609", ";)", "winking face"},
	{"sad", "\U0001F641", ":(", "sad face"},
	{"cry", "\U0001F622", ";(", "crying face"},
	{"angry", "\U0001F620", ":@", "angry face"},
	{"surprised", "\U0001F62E", ":O", "surprised face"},
	{"thinking", "\U0001F914", ":?", "thinking face"},
	{"heart", "\u2764\uFE0F", "<3", "heart"},
	{"thumbsup", "\U0001F44D", "+1", "thumbs up"},
	{"thumbsdown", "\U0001F44E", "-1", "thumbs down"},
	{"clap", "\U0001F44F", "^^", "clapping hands"},
	{"wave", "\U0001F44B", "o/", "waving hand"},
	{"fire", "\U0001F525", `/\`, "fire"},
	{"star", "\u2B50", "**", "star"},
	{"sun", "\u2600\uFE0F", "(o", "sun"},
	{"moon", "\U0001F319", "C)", "moon"},
	{"rain", "\U0001F327\uFE0F", "//", "rain"},
	{"snow", "\u2744\uFE0F", "*.", "snow"},
	{"check", "\u2705", "OK", "check mark"},
	{"cross", "\u274C", "NO", "cross mark"},
	{"warning", "\u26A0\uFE0F", "/!", "warning"},
	{"question", "\u2753", "??", "question mark"},
	{"party", "\U0001F389", "*!", "party popper"},
}

var emojiByName = func() map[string]emojiEntry {
	m := make(map[string]emojiEntry, len(emojiTable))
	for _, e := range emojiTable {
		m[e.name] = e
	}
	return m
}()

// validEmojiName reports whether s matches ^[a-z0-9_]{1,24}$.
func validEmojiName(s string) bool {
	if len(s) < 1 || len(s) > 24 {
		return false
	}
	for i := range len(s) {
		c := s[i]
		if (c < 'a' || c > 'z') && (c < '0' || c > '9') && c != '_' {
			return false
		}
	}
	return true
}

// emoji draws one {emoji:NAME} tag for the profile and the cap.
func (r *renderer) emoji(name string) {
	if r.hidden() {
		return
	}
	e, ok := emojiByName[name]
	if !ok || r.emojis >= maxEmoji {
		r.str(":" + name + ":")
		return
	}
	r.emojis++
	switch {
	case r.p.Reader:
		r.str(e.word)
	case !r.p.UTF8 || r.p.NoEmoji:
		r.str(e.ascii)
	default:
		r.str(e.emoji)
	}
}

func (r *renderer) str(s string) {
	for _, c := range s {
		r.text(c)
	}
}

func isSkinTone(c rune) bool { return c >= 0x1F3FB && c <= 0x1F3FF }

func isEmojiBase(c rune) bool { return c >= 0x1F300 && c <= 0x1FAFF }

func isRegional(c rune) bool { return c >= 0x1F1E6 && c <= 0x1F1FF }

// emojiRun returns the byte length of the emoji glyph run at the start of s,
// or 0. A run is a base (U+1F300..U+1FAFF, or any non-ASCII rune followed by
// U+FE0F, or a pair of regional indicators) plus joiners U+200D, U+FE0F and
// skin tones, each ZWJ pulling in the next base. See "Width" in output.md.
func emojiRun(s string) int {
	// Every run starts with a non-ASCII rune, so ASCII (most text) exits at once.
	// Only the first 64 runes (at most 4 bytes each) are decoded: Render calls this
	// at every position, so decoding all of s would make big outputs quadratic.
	if s == "" || s[0] < 0x80 {
		return 0
	}
	if len(s) > 64*4 {
		s = s[:64*4]
	}
	// ends[k] is the byte offset after rune k; an invalid byte ends the decode.
	rs := make([]rune, 0, 64)
	ends := make([]int, 0, 64)
	for off := 0; off < len(s) && len(rs) < 64; {
		r, n := utf8.DecodeRuneInString(s[off:])
		if r == utf8.RuneError && n <= 1 {
			break
		}
		off += n
		rs = append(rs, r)
		ends = append(ends, off)
	}
	var i int
	switch {
	case len(rs) == 0:
		return 0
	case isRegional(rs[0]):
		if len(rs) < 2 || !isRegional(rs[1]) {
			return 0
		}
		i = 2
	case isEmojiBase(rs[0]) || (rs[0] >= 0x80 && len(rs) > 1 && rs[1] == 0xFE0F):
		i = 1
	default:
		return 0
	}
	for i < len(rs) {
		switch {
		case rs[i] == 0xFE0F || isSkinTone(rs[i]):
			i++
		case rs[i] == 0x200D && i+1 < len(rs) && (isEmojiBase(rs[i+1]) || rs[i+1] >= 0x2190):
			i += 2
		default:
			return ends[i-1]
		}
	}
	return ends[i-1]
}
