package luart

import (
	"strings"
	"testing"
	"unicode/utf8"

	"github.com/Whealinghold/whealinghold-go/driver/internal/render"
	"github.com/Whealinghold/whealinghold-go/driver/internal/vm"
)

func probeEmoji(t *testing.T, call string) string {
	t.Helper()
	rt, _, _ := realRT(t, map[string]string{
		"t/probe.lua": `local Box = load_object("lode/util/box")
local Text = load_object("lode/util/text")
local Emoji = load_object("lode/util/emoji")
local P = {}
function P:run() return tostring(` + call + `) end
return P`,
	})
	got, err := call_(rt, t)
	if err != nil {
		t.Fatalf("%s: %v", call, err)
	}
	return got
}

func TestEmojiWidth(t *testing.T) {
	for _, tc := range []struct{ in, want string }{
		{`a{emoji:smile}b`, "4"},
		{`{emoji:nosuchname}`, "2"},
		{`{emoji:Bad}`, "0"}, // not a tag: like any unknown tag, it counts nothing
		{`{{emoji:smile}}`, "14"},
		{"\u2764\uFE0F!", "3"},
		{"\U0001F44D\U0001F3FD", "2"},
		{"\U0001F469\u200D\U0001F4BB", "2"},
		{"\U0001F1E9\U0001F1EA", "2"},
		{"\U0001F600\U0001F600", "4"},
		{"caf\u00e9", "4"},
	} {
		if got := probeEmoji(t, `Text.width_of([[`+tc.in+`]])`); got != tc.want {
			t.Errorf("width_of(%q) = %s, want %s", tc.in, got, tc.want)
		}
	}
}

func TestEmojiExpand(t *testing.T) {
	for _, tc := range []struct{ in, want string }{
		{`hi :smile: and :wink:`, `hi {emoji:smile} and {emoji:wink}`},
		{`{red}x{reader}:smile:`, `{{red}x{{reader}{emoji:smile}`},
		{`:{red}:`, `:{{red}:`},
		{`:Smile: :a b: ::`, `:Smile: :a b: ::`},
		{`at 12:30:45 :smile:`, `at 12:30:45 {emoji:smile}`},
	} {
		if got := probeEmoji(t, `Emoji.expand([[`+tc.in+`]])`); got != tc.want {
			t.Errorf("expand(%q) = %q, want %q", tc.in, got, tc.want)
		}
	}
}

// Columns: an emoji glyph is 2, so count them the way the lib does.
func cols(s string) int {
	n := 0
	rs := []rune(s)
	for i, r := range rs {
		switch {
		case r == 0xFE0F:
		case r >= 0x1F300 || (i+1 < len(rs) && rs[i+1] == 0xFE0F):
			n += 2
		default:
			n++
		}
	}
	return n
}

func TestEmojiBoxAndWrapStayAligned(t *testing.T) {
	const text = "Party {emoji:party} time {emoji:heart} for all {emoji:smile} of you here"
	box := probeEmoji(t, `Box.draw([[`+text+`]], {title = "Fun", width = 24})`)
	wrapped := probeEmoji(t, `Text.wrap([[`+text+`]], 16)`)
	for name, p := range map[string]render.Profile{
		"emoji": {UTF8: true}, "ascii": {}, "noemoji": {UTF8: true, NoEmoji: true},
	} {
		lines := strings.Split(strings.TrimRight(render.Render(box, p), "\r\n"), "\r\n")
		for _, l := range lines {
			if n := cols(l); n != 24 {
				t.Errorf("%s box: %q is %d wide, want 24", name, l, n)
			}
		}
		for _, l := range strings.Split(render.Render(wrapped, p), "\r\n") {
			if n := cols(l); n > 16 {
				t.Errorf("%s wrap: %q is %d wide, want <= 16", name, l, n)
			}
		}
	}
	if utf8.RuneCountInString(render.Render(box, render.Profile{UTF8: true})) == 0 {
		t.Fatal("empty box")
	}
}

// Chat: a shortcode becomes the right rendering per client, typed markup stays text, the cap holds.
func TestEmojiChat(t *testing.T) {
	w := newWorld(t, "", nil)
	w.join(1, "alice", "alice", true)
	w.join(2, "bobby", "bobby", true)
	w.line(2, "/set reader on")
	w.join(3, "carol", "carol", true)
	w.line(3, "/set utf8 on")
	w.take(1)
	w.take(2)
	w.take(3)
	w.line(1, "hi :smile: {red}x{reader}y :nosuch:")
	for id, tc := range map[int]struct {
		p    render.Profile
		want string
	}{
		1: {render.Profile{}, "alice: hi :) {red}x{reader}y :nosuch:"},
		2: {render.Profile{Reader: true}, "alice: hi smiling face {red}x{reader}y :nosuch:"},
		3: {render.Profile{UTF8: true}, "alice: hi \U0001F642 {red}x{reader}y :nosuch:"},
	} {
		if got := render.Render(w.take(vm.ConnID(id)), tc.p); got != tc.want+"\r\n" {
			t.Errorf("conn %d: got %q, want %q", id, got, tc.want)
		}
	}
	w.line(1, strings.Repeat(":star:", 11))
	got := render.Render(w.take(3), render.Profile{UTF8: true})
	if want := "alice: " + strings.Repeat("\u2B50", 10) + ":star:\r\n"; got != want {
		t.Errorf("cap: got %q, want %q", got, want)
	}
}
