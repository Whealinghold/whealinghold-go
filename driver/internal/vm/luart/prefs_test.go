package luart

import (
	"encoding/json"
	"strings"
	"testing"

	lua "github.com/yuin/gopher-lua"
)

// Player preferences (lode/util/prefs.lua): /pref, the prompt template, game defaults, and the
// move of the old /prompt state and the old brief flag into the new store.

// settle runs the queued loads until none are left (a restore can queue another).
func settle(t *testing.T, h *recorder) {
	t.Helper()
	for i := 0; i < 10 && len(h.loads)+len(h.works) > 0; i++ {
		if err := h.flush(); err != nil {
			t.Fatal(err)
		}
	}
}

func prefsMaster(t *testing.T, docs map[string]string, files ...[2]string) (*Runtime, *recorder, *lua.LTable, func(string) string, func(string)) {
	t.Helper()
	rt, h := a11yRT(t, nil, files...)
	for k, v := range docs {
		if h.docs == nil {
			h.docs = map[string]string{}
		}
		h.docs[k] = v
	}
	m := mustClone(t, rt, "t/m")
	line := func(s string) string {
		t.Helper()
		if _, err := call(rt, m, "input", lua.LNumber(1), lua.LString(s)); err != nil {
			t.Fatal(err)
		}
		settle(t, h)
		got := h.sent[1]
		h.sent[1] = ""
		return got
	}
	enter := func(name string) {
		t.Helper()
		if _, err := call(rt, m, "enter", lua.LNumber(1), lua.LString(name), lua.LString("player")); err != nil {
			t.Fatal(err)
		}
		settle(t, h)
	}
	return rt, h, m, line, enter
}

func TestPrefsMovesOldPromptState(t *testing.T) {
	rt, h, m, line, enter := prefsMaster(t, map[string]string{
		"state/lode/cmds/prompt/bob": `{"mode":"on","text":"HP {x}>"}`,
	})
	enter("bob")
	if got := h.sent[1]; got != "HP {{x}> " {
		t.Fatalf("the old prompt text should carry over, braces literal: %q", got)
	}
	h.sent[1] = ""
	var st struct {
		V        map[string]any `json:"v"`
		Migrated bool           `json:"migrated"`
	}
	if err := json.Unmarshal([]byte(h.docs["state/lode/util/prefstore/bob"]), &st); err != nil {
		t.Fatalf("no prefs document: %v (%v)", err, h.docs)
	}
	if !st.Migrated || st.V["prompt"] != true || st.V["prompt_format"] != "HP {{x}>" {
		t.Errorf("stored %+v", st)
	}
	// Once moved, the old document is not read again: dropping it changes nothing.
	delete(h.docs, "state/lode/cmds/prompt/bob")
	if _, err := call(rt, m, "disconnect", lua.LNumber(1)); err != nil {
		t.Fatal(err)
	}
	m2 := mustClone(t, rt, "t/m")
	if _, err := call(rt, m2, "enter", lua.LNumber(1), lua.LString("bob"), lua.LString("player")); err != nil {
		t.Fatal(err)
	}
	settle(t, h)
	if got := h.sent[1]; got != "HP {{x}> " {
		t.Errorf("second session: %q", got)
	}
	_ = line
}

func TestPrefCommand(t *testing.T) {
	_, h, _, line, enter := prefsMaster(t, nil)
	enter("amy")
	h.sent[1] = ""
	list := line("/pref")
	for _, want := range []string{"brief = off", "prompt = off", "prompt_format = >", "game default"} {
		if !strings.Contains(list, want) {
			t.Errorf("/pref lacks %q: %q", want, list)
		}
	}
	for _, c := range [][2]string{
		{"/pref brief yes", "brief is now on.\n"},
		{"/pref brief", "brief = on  (game default off) - Moving shows only the room name and exits (look shows it all).\n"},
		{"/pref brief maybe", "Use on or off.\n"},
		{"/pref nope 1", "No such option 'nope'. Type /pref to list them.\n"},
		{"/pref {red} 1", "No such option '{{red}'. Type /pref to list them.\n"},
		{"/pref reset brief", "brief is back to off.\n"},
		{"/pref reset zzz", "No such option 'zzz'. Type /pref to list them.\n"},
		{"/pref prompt_format {nope}", "No such field there. Fields: name, role, room. Use {{{{ for a brace.\n"},
		{"/pref prompt_format {name}>", "prompt_format is now {{name}>.\namy> "}, // setting a format turns the prompt on
		{"/preference", "[/preference]amy> "},
	} {
		if got := line(c[0]); got != c[1] {
			t.Errorf("%q: got %q, want %q", c[0], got, c[1])
		}
	}
}

func TestPrefsFieldsAndGameDefaults(t *testing.T) {
	rt, _, _, line, enter := prefsMaster(t, nil,
		[2]string{"game/config/prefs.lua", `return { prompt = true, prompt_format = "{name}:{hp}>", brief = true }`},
		[2]string{"t/pp.lua", `local P = {}
function P:run()
  local Prefs = load_object("lode/util/prefs")
  Prefs.field("hp", function() return 7 end)
  Prefs.field("bad", function() error("boom") end)
  Prefs.field("ctl", function() return "a\27[31m{b}\n" end)
  local who = { name = function() return "bob" end }
  return table.concat({
    Prefs.render("{hp}/{name} {{x}", who), Prefs.render("{bad}|{nope}|}", who), Prefs.render("{ctl}", who),
    tostring((Prefs.check_template("{hp} {{"))), tostring(Prefs.check_template("{zz}") ~= nil),
  }, ";")
end
return P`})
	p := mustClone(t, rt, "t/pp")
	got, err := call(rt, p, "run")
	if err != nil {
		t.Fatal(err)
	}
	if want := "7/bob {{x};|{{nope}|};a[31m{{b};nil;true"; got != want {
		t.Errorf("render: got %q, want %q", got, want)
	}
	// The game's prompt default is on, so a new player gets a prompt from the game's format
	// (the first one, from entering, is still waiting in the output).
	enter("cat")
	if out := line("hi"); out != "cat:7> [hi]cat:7> " {
		t.Errorf("game default prompt: %q", out)
	}
}

// The old brief flag in the player record moves into preferences once, and the record stops
// carrying it.
func TestPrefsMovesOldBriefFlag(t *testing.T) {
	w := newWorld(t, "", nil)
	w.register(1, "alice", "alice")
	w.drop(1)
	rec := map[string]any{}
	if err := json.Unmarshal([]byte(w.docs["player/alice"]), &rec); err != nil {
		t.Fatal(err)
	}
	rec["brief"] = true
	b, _ := json.Marshal(rec)
	w.docs["player/alice"] = string(b)
	delete(w.docs, "state/lode/util/prefstore/alice")
	w.enter(1, "alice", "alice")
	w.take(1)
	w.line(1, "/pref brief")
	w.expect(1, "brief = on")
	if strings.Contains(w.docs["player/alice"], `"brief"`) {
		w.line(1, "/save x")
		w.take(1)
	}
	if strings.Contains(w.docs["player/alice"], `"brief"`) {
		t.Errorf("the record still carries brief: %s", w.docs["player/alice"])
	}
	// /brief and /pref are the same setting.
	w.line(1, "/brief off")
	w.line(1, "/pref brief")
	w.expect(1, "brief = off")
}
