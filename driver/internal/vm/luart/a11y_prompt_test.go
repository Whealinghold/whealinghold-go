package luart

import (
	"os"
	"testing"

	lua "github.com/yuin/gopher-lua"

	"github.com/Whealinghold/whealinghold-go/driver/internal/vm"
)

// optHost answers get_option from a map, over the recorder.
type optHost struct {
	*recorder
	opts map[string]string
}

func (o optHost) Option(_ vm.ConnID, name string) (string, error) { return o.opts[name], nil }

const fakeMaster = `local Master = {}
function Master:enter(id, name) self.players = self.players or {}; self.players[id] = {name = function() return name end} end
function Master:input(id, line) send(id, "[" .. line .. "]") end
function Master:disconnect(id) self.players[id] = nil end
load_object("lode/cmds/prompt").hook(Master)
return Master`

func a11yRT(t *testing.T, opts map[string]string, extra ...[2]string) (*Runtime, *recorder) {
	t.Helper()
	dir := t.TempDir()
	if err := os.CopyFS(dir, os.DirFS("../../../../lib")); err != nil {
		t.Fatal(err)
	}
	h := &recorder{sent: map[vm.ConnID]string{}}
	// The shipped default is a prompt line after every command. These tests read exact output
	// and start from "off"; a file in extra (game/config/prefs.lua) replaces this.
	write(t, dir, "game/config/prefs.lua", "return { prompt = false }")
	write(t, dir, "t/m.lua", fakeMaster)
	for _, f := range extra {
		write(t, dir, f[0], f[1])
	}
	write(t, dir, "t/probe.lua", `local Text = load_object("lode/util/text")
local P = {}
function P:run(s) return Text.wrap_for(1, s) end
return P`)
	rt, err := New(Config{LibDir: dir, Master: "game/master"}, optHost{h, opts})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { rt.Close() })
	return rt, h
}

func TestWrapForUsesWidthAndReaderMode(t *testing.T) {
	text := "{visual}[=====]{/visual}{reader}one two three{/reader} four"
	for _, tc := range []struct {
		opts map[string]string
		want string
	}{
		{map[string]string{"width": "0"}, "{visual}[=====]{/visual} four"},
		{map[string]string{"width": "8"}, "{visual}[=====]{/visual}\nfour"},
		{map[string]string{"width": "10", "reader": "on"}, "{reader}one two\nthree{/reader} four"},
		{map[string]string{"width": "off"}, "{visual}[=====]{/visual} four"},
	} {
		rt, _ := a11yRT(t, tc.opts)
		got, err := call(rt, mustClone(t, rt, "t/probe"), "run", lua.LString(text))
		if err != nil {
			t.Fatal(err)
		}
		if got != tc.want {
			t.Errorf("%v: got %q, want %q", tc.opts, got, tc.want)
		}
	}
}

// With no game override the prompt is on: every new character gets a prompt line after each
// command, and /prompt off turns it off for that character.
func TestPromptIsOnByDefault(t *testing.T) {
	rt, h := a11yRT(t, nil, [2]string{"game/config/prefs.lua", "return {}"})
	m := mustClone(t, rt, "t/m")
	if _, err := call(rt, m, "enter", lua.LNumber(1), lua.LString("bob"), lua.LString("player")); err != nil {
		t.Fatal(err)
	}
	settle(t, h)
	if got := h.sent[1]; got != "> " {
		t.Errorf("a new character starts with a prompt: %q", got)
	}
	h.sent[1] = ""
	if _, err := call(rt, m, "input", lua.LNumber(1), lua.LString("hello")); err != nil {
		t.Fatal(err)
	}
	settle(t, h)
	if got := h.sent[1]; got != "[hello]> " {
		t.Errorf("a line is followed by the prompt: %q", got)
	}
}

func TestPrompt(t *testing.T) {
	rt, h := a11yRT(t, nil)
	run := func(obj *lua.LTable, method string, args ...lua.LValue) {
		t.Helper()
		if _, err := call(rt, obj, method, args...); err != nil {
			t.Fatal(err)
		}
		if err := h.flush(); err != nil {
			t.Fatal(err)
		}
	}
	take := func() string { s := h.sent[1]; h.sent[1] = ""; return s }
	line := func(m *lua.LTable, s string) string { run(m, "input", lua.LNumber(1), lua.LString(s)); return take() }

	m := mustClone(t, rt, "t/m")
	run(m, "enter", lua.LNumber(1), lua.LString("bob"), lua.LString("player"))
	if got := take(); got != "" {
		t.Fatalf("the prompt starts off: %q", got)
	}
	for _, c := range [][2]string{
		{"hello", "[hello]"},
		{"/prompt", "Prompt is off. Use /prompt on, /prompt off, /prompt set <text> or /prompt reset.\n"},
		{"/prompt on", "Prompt on.\n> "},
		{"hello", "[hello]> "},
		{"/prompt set {red}x", "No such field there. Fields: name, role, room. Use {{{{ for a brace.\n> "},
		{"/prompt set {name}>", "Prompt set to {{name}>\nbob> "},
		{"/prompt set ", "Use 1 to 40 printable letters, digits or symbols.\nbob> "},
		{"/promptx", "[/promptx]bob> "},
		{"/prompt set {{x}", "Prompt set to {{{{x}\n{{x} "},
	} {
		if got := line(m, c[0]); got != c[1] {
			t.Errorf("%q: got %q, want %q", c[0], got, c[1])
		}
	}
	if got := line(m, "/prompt off"); got != "Prompt off.\n" {
		t.Errorf("off: %q", got)
	}
	if got := line(m, "hi"); got != "[hi]" {
		t.Errorf("off must stay quiet: %q", got)
	}
	line(m, "/prompt set HP>")

	// The setting survives a new session (a new master and connection) of the same character.
	run(m, "disconnect", lua.LNumber(1))
	m2 := mustClone(t, rt, "t/m")
	run(m2, "enter", lua.LNumber(1), lua.LString("bob"), lua.LString("player"))
	if got := take(); got != "HP> " {
		t.Errorf("saved text, but got %q", got)
	}
	if got := line(m2, "/prompt reset"); got != "Prompt off.\n" {
		t.Errorf("reset: %q", got)
	}
	// Another character is not affected, and a disconnect leaves nothing behind.
	run(m2, "enter", lua.LNumber(2), lua.LString("amy"), lua.LString("player"))
	if h.sent[2] != "" {
		t.Errorf("amy: %q", h.sent[2])
	}
	run(m2, "disconnect", lua.LNumber(2))
}
