package luart

import (
	"strings"
	"testing"

	lua "github.com/yuin/gopher-lua"
)

// Colour themes (lode/util/colour.lua, lode/util/theme.lua): the colour words, /colour, presets,
// the room and box using them, and copying between the characters of an account.

func TestColourParse(t *testing.T) {
	rt, _ := a11yRT(t, nil, [2]string{"t/probe2.lua", `local Colour = load_object("lode/util/colour")
local P = {}
function P:open(s)
  local spec, why = Colour.parse(s)
  if not spec then return "ERR " .. why end
  if spec.none then return "none" end
  return Colour.open(spec) or ""
end
function P:hex(s) return Colour.hex(s) or "nil" end
function P:count() return tostring(Colour.xterm_count) end
return P`})
	p := mustClone(t, rt, "t/probe2")
	open := func(s string) string {
		t.Helper()
		got, err := call(rt, p, "open", lua.LString(s))
		if err != nil {
			t.Fatal(err)
		}
		return got
	}
	for in, want := range map[string]string{
		"red": "{red}", "BRIGHT_CYAN": "{c14}", "brightred": "{c9}", "grey": "{c8}", "bold": "{bold}",
		"bold Deep_Sky_Blue1": "{bold}{c39}", "orange1": "{c214}", "grey93": "{c255}", "Grey0": "{c16}",
		"cornsilk1": "{c230}", "c200": "{c200}", "208": "{c208}", "c0": "{c0}", "#33AAFF": "{#33aaff}",
		"#ff0000 #00ff00": "{#ff0000}", "none": "none", "default": "none", "  red  ": "{red}",
	} {
		if got := open(in); got != want {
			t.Errorf("%q: got %q, want %q", in, got, want)
		}
	}
	// A refusal is a fixed sentence, so it is safe to show to a player.
	for _, in := range []string{"", "blorp", "c256", "c007", "#12345", "#gggggg", "red bold", "{red}", "none red",
		"a b c d e f g h i"} {
		if got := open(in); !strings.HasPrefix(got, "ERR That is not a colour.") {
			t.Errorf("%q: got %q", in, got)
		}
	}
	hex := func(s string) string {
		t.Helper()
		got, err := call(rt, p, "hex", lua.LString(s))
		if err != nil {
			t.Fatal(err)
		}
		return got
	}
	for in, want := range map[string]string{
		"c39": "#00afff", "c244": "#808080", "red": "#800000", "c9": "#ff0000", "c16": "#000000", "c231": "#ffffff",
		"c196": "#ff0000", "#abcdef": "#abcdef", "bogus": "nil",
	} {
		if got := hex(in); got != want {
			t.Errorf("hex %q: got %q, want %q", in, got, want)
		}
	}
	if got, _ := call(rt, p, "count"); got != "240" {
		t.Errorf("xterm names: %s, want 240 (indexes 16 to 255)", got)
	}
}

func TestColourCommandAndRoom(t *testing.T) {
	w := newWorld(t, "", nil)
	w.register(1, "alice", "alice")
	w.take(1)
	// Unset: the room looks as it always did.
	if got := w.say(1, "look"); !strings.Contains(got, "{bold}") || !strings.Contains(got, "{cyan}") {
		t.Fatalf("default room: %q", got)
	}
	// The list is a box: the title (spoken for a reader), one row per role, the usage line outside.
	w.want(1, "/colour", " Your colours (preset: none) ", "{reader}Your colours (preset: none):{/reader}",
		"{bold}room_title{/}    bold  default", "{cyan}exits{/}         cyan  default",
		"box_border    -     default", "┘", "{/visual}Use /colour <role> <colour>")
	for _, c := range [][2]string{
		{"/colour exits bright_green", "exits is now bright_green. {c10}Like this.{/}\n"},
		{"/color exits", "exits is bright_green (yours).\n"},
		{"/colour exits blorp", "That is not a colour."},
		{"/colour exits red blue", "That one takes a single colour.\n"},
		{"/colour box_border #ff0000 c33", "box_border is now #ff0000 c33. "},
		{"/colour nope red", "No such colour role 'nope'. Type /colour to list them.\n"},
		{"/colour preset ice9", "No such preset."},
	} {
		got := w.say(1, c[0])
		if !strings.Contains(got, c[1]) {
			t.Errorf("%q: got %q, want %q", c[0], got, c[1])
		}
	}
	// A player's own value wins over a preset; "none" gives the role's default and skips it.
	w.want(1, "/colour preset fire", "Preset is now fire.")
	if got := w.say(1, "look"); !strings.Contains(got, "{c10}") {
		t.Errorf("own exits colour: %q", got)
	}
	if got := w.say(1, "look"); !strings.Contains(got, "{bold}{c202}") {
		t.Errorf("fire title: %q", got)
	}
	w.want(1, "/colour exits none", "exits is now the default. {cyan}Like this.{/}")
	if got := w.say(1, "look"); !strings.Contains(got, "{cyan}") {
		t.Errorf("none should give the role default: %q", got)
	}
	w.want(1, "/colour reset exits", "back to the preset")
	if got := w.say(1, "look"); !strings.Contains(got, "{c214}") {
		t.Errorf("preset exits after reset: %q", got)
	}
	w.want(1, "/colour presets", "ice - Frosty blues.", "fire (in use)", "poison", "lode")
	w.want(1, "/colour reset", "All your colour settings are cleared.")
	w.want(1, "/colour", "Your colours (preset: none) ", "{cyan}exits{/}         cyan  default")
	// The choices are saved with the character and come back.
	w.want(1, "/colour exits c33", "exits is now c33.")
	w.drop(1)
	w.login(1, "alice", "alice")
	if got := w.say(1, "/colour exits"); !strings.Contains(got, "exits is c33 (yours).") {
		t.Errorf("after a new login: %q", got)
	}
	// /pref does not list the colour options.
	if got := w.say(1, "/pref"); strings.Contains(got, "colour_") {
		t.Errorf("/pref lists hidden options: %q", got)
	}
}

func TestColourGamePresetAndRoles(t *testing.T) {
	w := newWorld(t, "", map[string]string{
		"game/config/theme.lua": `return { preset = "swamp" }`,
		"game/config/box.lua":   `return { border = false }`,
		"game/master.lua": `local Base = inherit("lode/master")
local Master = setmetatable({}, {__index = Base})
function Master:create()
  Base.create(self)
  local Theme = load_object("lode/util/theme")
  Theme.role("shop_name", { default = "bright_magenta", help = "Shop names." })
  Theme.preset("swamp", { exits = "darkolivegreen3", shop_name = "#9cff00" }, "Mud and moss.")
end
return Master`,
	})
	w.register(1, "alice", "alice")
	w.take(1)
	// The game's preset applies until the player picks.
	if got := w.say(1, "look"); !strings.Contains(got, "{c107}") {
		t.Errorf("game preset exits: %q", got)
	}
	w.want(1, "/colour", "Your colours (preset: swamp) ", "shop_name", "#9cff00          preset")
	w.want(1, "/colour presets", "swamp (in use) - Mud and moss.", "ice")
	w.want(1, "/colour shop_name bold bright_red", "shop_name is now bold bright_red.")
	w.want(1, "/colour preset none", "Preset is now none.")
	if got := w.say(1, "look"); !strings.Contains(got, "{cyan}") {
		t.Errorf("preset none: %q", got)
	}
	w.want(1, "/colour preset reset", "Preset is swamp")
}

func TestColourBoxBorder(t *testing.T) {
	w := newWorld(t, "", map[string]string{"t/probe3.lua": `local Box = load_object("lode/util/box")
local P = {}
function P:draw(id, border) return Box.draw_for(id, "hi", { border = border }) end
return P`})
	w.register(1, "alice", "alice")
	w.take(1)
	probe := mustClone(t, w.rt, "t/probe3")
	draw := func(id lua.LValue, border lua.LValue) string {
		t.Helper()
		got, err := call(w.rt, probe, "draw", id, border)
		if err != nil {
			t.Fatal(err)
		}
		return got
	}
	// Nothing set: the game's border (Lode's blue to purple), for a player and for a login screen.
	if got := draw(lua.LNumber(1), lua.LNil); !strings.Contains(got, "{#3b82f6}") {
		t.Errorf("default border: %q", got)
	}
	w.want(1, "/colour box_border #ff0000 c33", "box_border is now #ff0000 c33.")
	if got := draw(lua.LNumber(1), lua.LNil); !strings.Contains(got, "{#ff0000}") || !strings.Contains(got, "{#0087ff}") || strings.Contains(got, "{#3b82f6}") {
		t.Errorf("player gradient (c33 is #0087ff): %q", got)
	}
	if got := draw(lua.LNumber(999), lua.LNil); !strings.Contains(got, "{#3b82f6}") {
		t.Errorf("another connection must keep the default: %q", got)
	}
	// A caller's own border wins, and so does a border of false.
	if got := draw(lua.LNumber(1), lua.LString("green")); !strings.Contains(got, "{green}") {
		t.Errorf("caller border: %q", got)
	}
	if got := draw(lua.LNumber(1), lua.LFalse); strings.Contains(got, "{#") || strings.Contains(got, "{green}") {
		t.Errorf("border=false: %q", got)
	}
	w.want(1, "/colour box_border cyan", "box_border is now cyan.")
	if got := draw(lua.LNumber(1), lua.LNil); !strings.Contains(got, "{cyan}") {
		t.Errorf("single colour: %q", got)
	}
	w.want(1, "/colour box_border none", "box_border is now the default.")
	if got := draw(lua.LNumber(1), lua.LNil); !strings.Contains(got, "{#3b82f6}") {
		t.Errorf("none gives the box default: %q", got)
	}
}

func TestColourCopyBetweenCharacters(t *testing.T) {
	w := newWorld(t, `first_account_role = "player"`, nil)
	w.register(1, "carol", "carol")
	w.want(1, "/colour exits c33", "exits is now c33.")
	w.want(1, "/colour preset ice", "Preset is now ice.")
	w.want(1, "/colour box_border #ff0000 #0000ff", "box_border is now")
	w.want(1, "/colour copy carol", "No other character on your account is called that.")
	w.drop(1)
	before := w.docs["state/lode/util/prefstore/carol"]
	if before == "" {
		t.Fatal("carol's preferences were not saved")
	}
	w.connect(2)
	w.line(2, "carol")
	w.pass(2, pw)
	w.line(2, "new")
	w.line(2, "carol2")
	w.expect(2, "you are carol2")
	w.want(2, "/colour exits", "exits is cyan (default).")
	w.want(2, "/colour copy", "Use /colour copy <character>")
	w.want(2, "/colour copy carol2", "Yours: carol.")
	w.want(2, "/colour copy {red}", "No other character on your account is called that.")
	got := w.say(2, "/colour copy CAROL")
	if !strings.Contains(got, "Copying the colour settings of carol...") || !strings.Contains(got, "Copied the colour settings of carol.") {
		t.Fatalf("copy: %q", got)
	}
	w.want(2, "/colour exits", "exits is c33 (yours).")
	w.want(2, "/colour preset", "Your preset is ice.")
	w.want(2, "/colour box_border", "box_border is #ff0000 #0000ff (yours).")
	if after := w.docs["state/lode/util/prefstore/carol"]; after != before {
		t.Errorf("copying changed the source character's document:\n%s\n%s", before, after)
	}
	if !strings.Contains(w.docs["state/lode/util/prefstore/carol2"], "c33") {
		t.Errorf("the copy was not saved: %s", w.docs["state/lode/util/prefstore/carol2"])
	}
	// Copying makes the two the same: a role the source never set is cleared.
	w.want(2, "/colour room_desc #123456", "room_desc is now")
	w.say(2, "/colour copy carol")
	w.want(2, "/colour room_desc", "room_desc is lightsteelblue1 (preset).")
	// Another account's character is never reachable.
	w.drop(2)
	w.register(3, "dan", "dan")
	w.want(3, "/colour copy carol", "No other character on your account is called that.")
}
