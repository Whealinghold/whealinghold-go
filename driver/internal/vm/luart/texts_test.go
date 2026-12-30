package luart

import (
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
	"unicode/utf8"

	"github.com/Whealinghold/whealinghold-go/driver/internal/render"
	lua "github.com/yuin/gopher-lua"
)

// read_text, list_text and the help and screen lookup built on them (doc/lib/texts.md).

const textProbe = `local P = {}
function P:read(p) local t, why = read_text(p); return tostring(t) .. "|" .. tostring(why) end
function P:readerr(p) local ok = pcall(read_text, p); return tostring(ok) end
function P:list(d) return table.concat(list_text(d), ",") end
function P:progs(d) return table.concat(list_programs(d), ",") end
function P:progserr(d) local ok = pcall(list_programs, d); return tostring(ok) end
function P:listerr(d) local ok = pcall(list_text, d); return tostring(ok) end
function P:screen(n) return load_object("lode/util/texts").screen(n, "FALLBACK") end
function P:find(k, n) local t, root = load_object("lode/util/texts").find(k, n); return tostring(t) .. "|" .. tostring(root) end
function P:help(role, w) return load_object("lode/util/help").text(role, w) end
return P`

func textRT(t *testing.T, files map[string]string) (*Runtime, *lua.LTable, string) {
	t.Helper()
	files["t/p.lua"] = textProbe
	rt, _, dir := realRT(t, files)
	return rt, mustClone(t, rt, "t/p"), dir
}

func ask(t *testing.T, rt *Runtime, p *lua.LTable, method string, args ...string) string {
	t.Helper()
	var vs []lua.LValue
	for _, a := range args {
		vs = append(vs, lua.LString(a))
	}
	got, err := call(rt, p, method, vs...)
	if err != nil {
		t.Fatalf("%s%v: %v", method, args, err)
	}
	return got
}

func TestReadTextEfun(t *testing.T) {
	rt, p, dir := textRT(t, map[string]string{
		"game/x/a.txt":   "hello\n",
		"game/x/b.txt":   "b",
		"game/x/c.lua":   "return {}",
		"game/x/d.md":    "# d\n",
		"game/x/.md":     "no name",
		"game/big/z.txt": strings.Repeat("x", maxTextBytes+1),
	})
	if err := os.Symlink("/etc/hostname", filepath.Join(dir, "game/x/out.txt")); err != nil {
		t.Fatal(err)
	}
	for path, want := range map[string]string{
		"game/x/a.txt":   "hello\n|nil",
		"/game/x/a.txt":  "hello\n|nil",
		"game/x/no.txt":  "nil|not found",
		"game/x/out.txt": "nil|not found", // a symlink out of the lib
		"game/big/z.txt": "nil|too big",
	} {
		if got := ask(t, rt, p, "read", path); got != want {
			t.Errorf("read_text(%q) = %q, want %q", path, got, want)
		}
	}
	for _, bad := range []string{"game/x/c.lua", "../x.txt", "game//a.txt", "game/x/a.txt/..", ""} {
		if got := ask(t, rt, p, "readerr", bad); got != "false" {
			t.Errorf("read_text(%q) should raise, got ok=%s", bad, got)
		}
	}
	if got := ask(t, rt, p, "read", "game/x/d.md"); got != "# d\n|nil" {
		t.Errorf("read_text of a .md file = %q", got)
	}
	if got := ask(t, rt, p, "list", "game/x"); got != "a.txt,b.txt,d.md" { // sorted, .txt and .md only, symlink out skipped
		t.Errorf("list_text = %q", got)
	}
	if got := ask(t, rt, p, "list", "game/none"); got != "" {
		t.Errorf("missing dir should be empty, got %q", got)
	}
	if got := ask(t, rt, p, "listerr", "../x"); got != "false" {
		t.Errorf("list_text(../x) should raise")
	}
}

func TestListProgramsEfun(t *testing.T) {
	rt, p, dir := textRT(t, map[string]string{
		"game/c/b.lua": "return {}", "game/c/a.lua": "return {}", "game/c/n.txt": "x", "game/c/.lua": "return {}",
		"game/c/sub/z.lua": "return {}",
	})
	if err := os.Symlink("/etc/hostname", filepath.Join(dir, "game/c/out.lua")); err != nil {
		t.Fatal(err)
	}
	if got := ask(t, rt, p, "progs", "game/c"); got != "a,b" { // sorted, no extension, no text, no subdirectory, no symlink out
		t.Errorf("list_programs = %q", got)
	}
	if got := ask(t, rt, p, "progs", "/game/c"); got != "a,b" {
		t.Errorf("list_programs with a leading slash = %q", got)
	}
	if got := ask(t, rt, p, "progs", "game/none"); got != "" {
		t.Errorf("missing dir should be empty, got %q", got)
	}
	if got := ask(t, rt, p, "progserr", "../x"); got != "false" {
		t.Errorf("list_programs(../x) should raise")
	}
}

func TestScreensGameWinsThenLode(t *testing.T) {
	rt, p, _ := textRT(t, map[string]string{
		"game/screens/welcome.txt": "{red}Our MUD{/}\n\n\n",
		"game/screens/motd.txt":    "  \n",
		"lode/screens/motd.txt":    "shipped motd\n",
	})
	if got := ask(t, rt, p, "screen", "welcome"); got != "{red}Our MUD{/}\n" {
		t.Errorf("game welcome: %q", got)
	}
	if got := ask(t, rt, p, "screen", "motd"); got != "" { // an emptied game file hides the shipped one
		t.Errorf("empty game motd should win: %q", got)
	}
	if got := ask(t, rt, p, "screen", "nope"); got != "FALLBACK" {
		t.Errorf("no file should give the fallback: %q", got)
	}
	if got := ask(t, rt, p, "screen", "../master"); got != "FALLBACK" {
		t.Errorf("a bad name should give the fallback: %q", got)
	}
}

// The shipped screens are valid markup for every kind of client, and a reader is told
// "Welcome." and does not get the art.
func TestShippedScreensRender(t *testing.T) {
	rt, p, _ := textRT(t, map[string]string{})
	welcome := ask(t, rt, p, "screen", "welcome")
	if !strings.HasPrefix(welcome, "{visual}") || !strings.Contains(welcome, "{/visual}\n{reader}Welcome.{/reader}") {
		t.Errorf("welcome must wrap the art in {visual} and give a reader a {reader} twin")
	}
	for name, prof := range map[string]render.Profile{
		"truecolor": {Colour: render.TrueColour, UTF8: true}, "256": {Colour: render.ANSI256},
		"16": {Colour: render.ANSI16}, "none": {}, "reader": {Reader: true},
	} {
		out := render.Render(welcome, prof)
		if strings.Contains(out, "{#") || strings.Contains(out, "{reader") || strings.Contains(out, "{visual") {
			t.Errorf("%s: a tag leaked into the output", name)
		}
		if esc := strings.Contains(out, "\x1b["); esc != (prof.Colour != render.None) {
			t.Errorf("%s: colour escapes present = %v", name, esc)
		}
	}
	if got := render.Render(welcome, render.Profile{Reader: true}); strings.TrimSpace(got) != "Welcome." &&
		!strings.HasPrefix(strings.TrimSpace(got), "Welcome.") {
		t.Errorf("reader should get Welcome. and no art: %q", got)
	}
	if got := ask(t, rt, p, "screen", "goodbye"); got == "FALLBACK" || strings.TrimSpace(got) == "" || !strings.HasSuffix(got, "\n") {
		t.Errorf("shipped goodbye should be a screen that ends in a newline: %q", got)
	}
}

// The driver topics (efuns, markup, limits) are for builders and not for players.
func TestDriverHelpIsForBuilders(t *testing.T) {
	rt, p, _ := textRT(t, map[string]string{"game/help/driver/extra.md": "Extra.\n"})
	for _, topic := range []string{"efuns", "markup", "box", "client", "limits", "extra"} {
		if got := ask(t, rt, p, "help", "player", topic); !strings.Contains(got, "There is no help on") {
			t.Errorf("a player must not read driver topic %s: %q", topic, got)
		}
		if got := ask(t, rt, p, "help", "wizard", topic); strings.Contains(got, "There is no help on") {
			t.Errorf("a wizard reads driver topic %s: %q", topic, got)
		}
	}
}

func TestHelpLookupOrderAndRoles(t *testing.T) {
	rt, p, _ := textRT(t, map[string]string{
		"game/help/player/movement.md": "Our movement rules.\n",
		"game/help/player/magic.md":    "Magic.\n",
		"game/help/builder/rooms.md":   "Our room rules.\n",
	})
	if got := ask(t, rt, p, "help", "player", "movement"); got != "Our movement rules.\n" {
		t.Errorf("game should replace lode: %q", got)
	}
	if got := ask(t, rt, p, "help", "player", "Brief"); !strings.Contains(got, "# /brief on|off") {
		t.Errorf("lode topic, any case: %q", got)
	}
	if got := ask(t, rt, p, "help", "player", "/brief"); !strings.Contains(got, "# /brief on|off") {
		t.Errorf("leading slash: %q", got)
	}
	if got := ask(t, rt, p, "help", "player", "rooms"); !strings.Contains(got, "There is no help on 'rooms'") {
		t.Errorf("a player must not read builder topics: %q", got)
	}
	if got := ask(t, rt, p, "help", "wizard", "rooms"); got != "Our room rules.\n" {
		t.Errorf("a wizard reads builder topics, game first: %q", got)
	}
	if got := ask(t, rt, p, "help", "wizard", "magic"); got != "Magic.\n" {
		t.Errorf("a wizard also reads player topics: %q", got)
	}
	index := ask(t, rt, p, "help", "player", "")
	if !strings.Contains(index, "magic") || !strings.Contains(index, "movement") || strings.Contains(index, "rooms") {
		t.Errorf("player index: %q", index)
	}
	if got := ask(t, rt, p, "help", "wizard", ""); !strings.Contains(got, "rooms") {
		t.Errorf("wizard index lists builder topics: %q", got)
	}
}

func TestHelpEscapesWhatThePlayerTyped(t *testing.T) {
	rt, p, _ := textRT(t, map[string]string{})
	got := ask(t, rt, p, "help", "player", "{red}../x")
	if !strings.Contains(got, "'{{red}../x'") {
		t.Errorf("the topic must be escaped: %q", got)
	}
}

// The screens and help reach a real login: the welcome screen, the motd, help and goodbye.
func TestScreensAndHelpInPlay(t *testing.T) {
	w := newWorld(t, "", map[string]string{
		"game/screens/welcome.txt": "{red}Hello from our MUD{/}\n",
		"game/screens/motd.txt":    "News: the fountain works.\n",
		"game/screens/goodbye.txt": "See you in the mines.\n",
		"game/help/player/mine.md": "Mining is hard.\n",
	})
	w.connect(1)
	w.expect(1, "Hello from our MUD")
	w.line(1, "new")
	w.line(1, "acct")
	w.pass(1, pw)
	w.pass(1, pw)
	w.line(1, "Gimli")
	w.expect(1, "News: the fountain works.")
	w.line(1, "help mine")
	w.expect(1, "Mining is hard.")
	w.line(1, "help brief")
	w.expect(1, "# /brief on|off")
	w.line(1, "help")
	w.expect(1, "Help topics:")
	w.line(1, "/quit")
	if got := w.kicked[1]; len(got) == 0 || got[0] != "See you in the mines.\n" {
		t.Errorf("goodbye screen: %q", got)
	}
}

// Help is markdown with lines of at most 80 characters (doc/contributing.md, "Docs").
func TestShippedHelpIsMarkdownAndWrapped(t *testing.T) {
	n := 0
	err := filepath.WalkDir(filepath.Join(libRoot, "lode/help"), func(p string, d os.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return err
		}
		n++
		if filepath.Ext(p) != ".md" {
			t.Errorf("%s: help files are markdown (.md)", p)
		}
		b, err := os.ReadFile(p)
		if err != nil {
			return err
		}
		if !strings.HasPrefix(string(b), "# ") {
			t.Errorf("%s: start with a # heading", p)
		}
		for i, l := range strings.Split(string(b), "\n") {
			if utf8.RuneCountInString(l) > 80 {
				t.Errorf("%s:%d: %d characters, the limit is 80", p, i+1, utf8.RuneCountInString(l))
			}
		}
		return nil
	})
	if err != nil || n == 0 {
		t.Fatalf("walk: %v, %d files", err, n)
	}
}

// A FIFO named like a text file must not hang the VM: read_text checks the kind before it opens.
func TestReadTextRefusesFIFO(t *testing.T) {
	rt, p, dir := textRT(t, map[string]string{"game/x/a.txt": "a"})
	if err := syscall.Mkfifo(filepath.Join(dir, "game/x/pipe.txt"), 0o600); err != nil {
		t.Skip("no FIFOs here:", err)
	}
	if got := ask(t, rt, p, "read", "game/x/pipe.txt"); got != "nil|not found" {
		t.Errorf("read_text(fifo) = %q", got)
	}
}
