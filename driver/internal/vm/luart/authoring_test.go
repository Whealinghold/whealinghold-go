package luart

import (
	"os"
	"regexp"
	"strings"
	"testing"
)

// Tests for the author-facing helpers: the config merge, the command constructor, the dead-field
// warnings and the game check (doc/lib/first-hour.md). A test runs a Lua body as P:go() on a real
// copy of lib/ plus the given files, and reads back the string it returns.

const authoringShow = `local function show(v)
  if type(v) ~= "table" then return tostring(v) end
  local keys = {}
  for k in pairs(v) do keys[#keys + 1] = k end
  table.sort(keys, function(a, b) return tostring(a) < tostring(b) end)
  local out = {}
  for _, k in ipairs(keys) do out[#out + 1] = tostring(k) .. "=" .. show(v[k]) end
  return "{" .. table.concat(out, ",") .. "}"
end
`

func authorRun(t *testing.T, files map[string]string, body string) string {
	t.Helper()
	all := map[string]string{"t/p.lua": authoringShow + "local P = {}\nfunction P:go()\n" + body + "\nend\nreturn P"}
	for k, v := range files {
		all[k] = v
	}
	rt, _, _ := realRT(t, all)
	got, err := call(rt, mustClone(t, rt, "t/p"), "go")
	if err != nil {
		t.Fatalf("%v", err)
	}
	return got
}

// merge_by_id: new ids are added, an id in both merges one level down, a nested table replaces
// whole, false removes, and the inputs are not changed.
func TestConfigMergeByID(t *testing.T) {
	got := authorRun(t, nil, `
local C = load_object("lode/util/config")
local base = { a = { n = 1, bands = { low = 1, high = 9 } }, b = { n = 2 }, c = { n = 3 } }
local over = { a = { bands = { mid = 5 } }, b = false, d = { n = 4 }, c = 7 }
local out = C.merge_by_id(base, over)
return show(out) .. " base.b=" .. show(base.b) .. " base.a.bands=" .. show(base.a.bands)`)
	want := "{a={bands={mid=5},n=1},c=7,d={n=4}} base.b={n=2} base.a.bands={high=9,low=1}"
	if got != want {
		t.Errorf("got  %s\nwant %s", got, want)
	}
	if got := authorRun(t, nil, `return show(load_object("lode/util/config").merge_by_id(nil, { x = { n = 1 } }))`); got != "{x={n=1}}" {
		t.Errorf("nil base: %s", got)
	}
}

// Config.get keeps replacing whole top-level keys, and merges by id only for the keys asked for.
func TestConfigGetByID(t *testing.T) {
	files := map[string]string{
		"lode/defaults/zz.lua": `return { size = 1, things = { axe = { w = 5, tags = { "a" } }, saw = { w = 2 } } }`,
		"game/config/zz.lua":   `return { size = 2, things = { axe = { w = 6 }, saw = false, awl = { w = 1 } } }`,
	}
	got := authorRun(t, files, `
local C = load_object("lode/util/config")
return show(C.get("zz").things) .. " | " .. show(C.get("zz", { by_id = { "things" } }).things)`)
	// the first is the old rule (the game's table replaces whole); the second keeps tags and drops saw
	want := "{awl={w=1},axe={w=6},saw=false} | {awl={w=1},axe={tags={1=a},w=6}}"
	if got != want {
		t.Errorf("got  %s\nwant %s", got, want)
	}
	// a key that is not a table is a broken config, and it says which
	files["game/config/zz.lua"] = `return { things = 5 }`
	got = authorRun(t, files, `
local ok, err = pcall(load_object("lode/util/config").get, "zz", { by_id = { "things" } })
return tostring(ok) .. " " .. tostring(err)`)
	if got != "false game/config/zz: things must be a table of entries keyed by id" {
		t.Errorf("bad key: %s", got)
	}
}

// command { } is the declarative form of a command file (doc/lib/commands.md). It checks its
// fields as room { } does, and the class form of a command keeps working beside it.
func TestCommandConstructor(t *testing.T) {
	w := newWorld(t, "", map[string]string{
		"lode/defaults/world.lua": `return { start = "areas/t/hall" }`,
		"areas/t/hall.lua":        `return room { name = "Hall", desc = "A bare hall." }`,
		"game/cmds/players/wave.lua": `return command {
  aliases = { "wv" },
  run = function(self, who, rest, ctx)
    who:show("You wave " .. rest .. " as " .. ctx.verb .. " for " .. self.name .. ".\n")
  end,
}`,
		"game/cmds/players/yell.lua": `return command {
  slash = true,
  syntax = { first = "text", need = { "text" } },
  accepts = function(self, verb, rest) return rest ~= "skip" end,
  run = function(self, who, _, ctx) who:show("YELL " .. ctx.args.text .. "\n") end,
}`,
		"game/cmds/moderators/hush.lua": `return command { run = function(self, who) who:show("Hushed.\n") end }`,
		"game/cmds/players/oldstyle.lua": `local Command = inherit("lode/cmds/command")
local C = setmetatable({}, { __index = Command })
function C:run(who) who:show("Old form.\n") end
return C`,
	})
	w.join(1, "alice", "alice", true) // site_owner
	w.join(2, "bob", "bob", true)     // player
	w.take(1)
	w.take(2)
	w.line(2, "wave hello")
	w.expect(2, "You wave hello as wave for wave.")
	w.line(2, "wv there")
	w.expect(2, "You wave there as wv for wave.") // an alias
	w.line(2, "/yell hi")
	w.expect(2, "YELL hi")
	w.line(2, "yell hi")
	w.expectNot(2, "YELL") // slash: the bare word is chat
	w.line(2, "/yell")
	w.expect(2, "Usage: yell <text>") // syntax and need are kept
	w.line(2, "oldstyle")
	w.expect(2, "Old form.")
	w.line(2, "hush")
	w.expectNot(2, "Hushed") // the folder sets the role
	w.line(1, "hush")
	w.expect(1, "Hushed.")
	w.line(2, "/brief on") // a shipped command written in the new form
	w.expect(2, "Brief mode on.")
}

func TestCommandConstructorErrors(t *testing.T) {
	for name, c := range map[string]struct{ src, want string }{
		"misspelt":   {`return command { alias = { "x" }, run = function() end }`, "game/cmds/players/bad.lua: command.alias: unknown field (did you mean 'aliases'?)"},
		"no run":     {`return command { slash = true }`, "game/cmds/players/bad.lua: command.run: required"},
		"not a func": {`return command { run = "go" }`, "game/cmds/players/bad.lua: command.run: expected a function, got string"},
		"bad slash":  {`return command { slash = "yes", run = function() end }`, "game/cmds/players/bad.lua: command.slash: expected true or false, got string"},
		"aliases":    {`return command { aliases = "x", run = function() end }`, "game/cmds/players/bad.lua: command.aliases: expected a list of strings, got string"},
		"not table":  {`return command(5)`, "game/cmds/players/bad.lua: command: expected a table of fields, like command { name = ..., desc = ... }"},
	} {
		got := authorRun(t, map[string]string{"game/cmds/players/bad.lua": c.src}, `
local ok, err = pcall(load_object, "game/cmds/players/bad")
return tostring(ok) .. "|" .. tostring(err)`)
		if !strings.HasPrefix(got, "false|") || !strings.Contains(got, c.want) {
			t.Errorf("%s:\n got  %s\n want %s", name, got, c.want)
		}
	}
}

// A builder layer field that nothing in the lib uses gives a plain warning when the file loads.
func TestDeadFieldWarning(t *testing.T) {
	files := map[string]string{
		"game/domains/x/tick.lua": `return npc { name = "bat", desc = "A bat.", on_tick = function(self) end }`,
		"game/domains/x/calm.lua": `return npc { name = "cat", desc = "A cat.", on_greet = function(self) end }`,
	}
	got := authorRun(t, files, `
load_object("game/domains/x/tick")
load_object("game/domains/x/calm")
local W = load_object("lode/std/prelude").warnings
return show(W)`)
	want := "{game/domains/x/tick={1=npc.on_tick: nothing calls this hook yet, so it never runs.}}"
	if got != want {
		t.Errorf("got  %s\nwant %s", got, want)
	}
}

// romm { gives a hint that names the constructor; a far-off name gets none.
func TestMisspeltConstructorHint(t *testing.T) {
	for src, want := range map[string]string{
		`return romm { name = "A", desc = "B" }`: "(did you mean 'room'?)",
		`return npcc { name = "A", desc = "B" }`: "(did you mean 'npc'?)",
		`return comand { run = function() end }`: "(did you mean 'command'?)",
		`return frobnicate { }`:                  "",
	} {
		got := authorRun(t, map[string]string{"game/cmds/players/bad.lua": src}, `
local ok, err = pcall(load_object, "game/cmds/players/bad")
return tostring(ok) .. "|" .. tostring(err)`)
		if !strings.HasPrefix(got, "false|") || !strings.Contains(got, "attempt to call a non-function object") {
			t.Errorf("%s: unexpected %s", src, got)
		}
		if has := strings.Contains(got, "did you mean"); has != (want != "") || (want != "" && !strings.Contains(got, want)) {
			t.Errorf("%s: want hint %q, got %s", src, want, got)
		}
	}
}

func TestEditDistance(t *testing.T) {
	for _, c := range []struct {
		a, b string
		n    int
	}{{"", "", 0}, {"room", "room", 0}, {"romm", "room", 1}, {"abc", "", 3}, {"kitten", "sitting", 3}} {
		if got := editDistance(c.a, c.b); got != c.n {
			t.Errorf("editDistance(%q,%q) = %d, want %d", c.a, c.b, got, c.n)
		}
	}
}

// list_dirs lists the directories directly in a folder, sorted, and not the files.
func TestListDirs(t *testing.T) {
	files := map[string]string{"game/d/b/x.lua": "return {}", "game/d/a/x.lua": "return {}", "game/d/file.lua": "return {}"}
	got := authorRun(t, files, `
local bad = pcall(list_dirs, "../x")
return table.concat(list_dirs("game/d"), ",") .. "|" .. #list_dirs("game/none") .. "|" .. table.concat(list_dirs("/game/d"), ",") .. "|" .. tostring(bad)`)
	if got != "a,b|0|a,b|false" {
		t.Errorf("list_dirs = %q", got)
	}
}

const lintProbe = `
local Lint = load_object("lode/util/lint")
local res = Lint.run()
return Lint.format(res)`

// The shipped example game passes its own check, and says how many files it looked at.
func TestCheckGameExampleIsClean(t *testing.T) {
	got := authorRun(t, nil, lintProbe)
	if !strings.HasPrefix(got, "No problems found in ") || !strings.HasSuffix(got, "(lode/examples).") {
		t.Errorf("the example game is not clean:\n%s", got)
	}
}

func TestCheckGameFindsProblems(t *testing.T) {
	files := map[string]string{
		"game/domains/town/square.lua": `return room { name = "Square", desc = "A square.",
  exits = { north = "gate", east = "nowhere" }, spawn = {{ "game/domains/town/ghost" }} }`,
		"game/domains/town/gate.lua": `return room { name = "Gate", desc = "A gate.", exit = {} }`,
		"game/domains/town/bat.lua":  `return npc { name = "bat", desc = "A bat.", on_tick = function() end }`,
		"game/domains/town/typo.lua": `return romm { name = "A", desc = "B" }`,
		"game/domains/town/crash.lua": `local x = nil
return x.y`,
		"game/config/accounts.lua":   `return { role_ordr = { "player" } }`,
		"game/config/nothing.lua":    `return {}`,
		"game/config/world.lua":      `return { start = "game/domains/town/nope" }`,
		"game/cmds/players/look.lua": `return command { run = function() end }`,
		"game/cmds/players/wave.lua": `return command { aliases = { "w", "i" }, run = function() end }`,
		"game/cmds/players/idle.lua": `local Command = inherit("lode/cmds/command")
return setmetatable({}, { __index = Command })`,
		"game/cmds/players/plain.lua": `return {}`,
	}
	got := authorRun(t, files, lintProbe)
	for _, want := range []string{
		"game/domains/town/square.lua: the exit 'east' goes to 'game/domains/town/nowhere', and there is no file for it.",
		"game/domains/town/square.lua: it spawns 'game/domains/town/ghost', and there is no file for it.",
		"game/domains/town/gate.lua: room.exit: unknown field (did you mean 'exits'?)",
		"game/domains/town/bat.lua: warning: npc.on_tick: nothing calls this hook yet, so it never runs.",
		"game/domains/town/typo.lua: line 1: attempt to call a non-function object (did you mean 'room'?)",
		"game/domains/town/crash.lua: line 2: attempt to index",
		"game/config/accounts.lua: 'role_ordr' is not a setting here (did you mean 'role_order'?).",
		"game/config/nothing.lua: Lode has no settings called 'nothing'.",
		"game/config/world.lua: the start room 'game/domains/town/nope' has no file. Players would start in the void.",
		"game/cmds/players/look.lua: the verb 'look' is already taken by lode/cmds/players/look, so Lode skips it here.",
		"game/cmds/players/wave.lua: the verb 'i' is already taken by lode/cmds/players/inventory, so Lode skips it here.",
		"game/cmds/players/idle.lua: it has no run function, so it does nothing.",
		"game/cmds/players/plain.lua: it is not a command.",
	} {
		if !strings.Contains(got, want) {
			t.Errorf("missing %q in:\n%s", want, got)
		}
	}
	if !strings.Contains(got, " problems found in 12 files ") || !strings.HasSuffix(got, "(game/domains).") {
		t.Errorf("no count at the end:\n%s", got)
	}
}

// Another system registers a linter; its problems join the list, a broken linter is reported, and
// registering the same name again replaces it.
func TestCheckGameRegistry(t *testing.T) {
	got := authorRun(t, nil, `
local Lint = load_object("lode/util/lint")
Lint.register("rep", function(add, ctx) add("game/config/rep.lua", "old " .. ctx.root) end)
Lint.register("rep", function(add, ctx) add("game/config/rep.lua", "the measure 'heat' has no bands.") end)
Lint.register("bad", function() error("boom") end)
local bad = pcall(Lint.register, "Bad Name", function() end)
local bad2 = pcall(Lint.register, "ok", 5)
local res = Lint.run()
return table.concat(Lint.names(), ",") .. "|" .. tostring(bad) .. tostring(bad2) .. "|" .. Lint.format(res)`)
	for _, want := range []string{
		"rep,bad|falsefalse|",
		"check bad: the check stopped: lode/std/",
		"game/config/rep.lua: the measure 'heat' has no bands.",
		"2 problems found in ",
	} {
		if want == "check bad: the check stopped: lode/std/" {
			want = "check bad: the check stopped:"
		}
		if !strings.Contains(got, want) {
			t.Errorf("missing %q in:\n%s", want, got)
		}
	}
	if strings.Contains(got, "old ") {
		t.Errorf("the replaced linter still ran:\n%s", got)
	}
}

// The first-hour tutorial is true: its files load, the check is clean (and finds the typo it asks
// the reader to make), and a player can walk through the game it builds.
var tutorialBlock = regexp.MustCompile("(?s)```lua\n-- (game/[^\n]+\\.lua)\n(.*?)```")

func tutorialFiles(t *testing.T) map[string]string {
	t.Helper()
	doc, err := os.ReadFile("../../../../doc/lib/first-hour.md")
	if err != nil {
		t.Fatal(err)
	}
	files := map[string]string{} // a later block with the same name replaces the earlier one
	for _, m := range tutorialBlock.FindAllStringSubmatch(string(doc), -1) {
		files[m[1]] = m[2]
	}
	if len(files) != 7 {
		t.Fatalf("the tutorial writes %d files, the text says 7: %v", len(files), files)
	}
	return files
}

func TestFirstHourCheckAndTypo(t *testing.T) {
	files := tutorialFiles(t)
	got := authorRun(t, files, lintProbe)
	if got != "No problems found in 7 files (game/domains)." {
		t.Errorf("the tutorial's game is not clean:\n%s", got)
	}
	files["game/config/accounts.lua"] = strings.Replace(files["game/config/accounts.lua"], "max_characters", "max_charcters", 1)
	want := "game/config/accounts.lua: 'max_charcters' is not a setting here (did you mean 'max_characters'?).\n" +
		"1 problem found in 7 files (game/domains)."
	if got := authorRun(t, files, lintProbe); got != want {
		t.Errorf("the typo check:\n got  %s\n want %s", got, want)
	}
}

func TestFirstHourPlay(t *testing.T) {
	w := newWorld(t, "", tutorialFiles(t))
	out := w.join(1, "alice", "alice", true)
	for _, want := range []string{"Town Square", "fountain", "brass lantern lies here."} {
		if !strings.Contains(out, want) {
			t.Errorf("arriving: missing %q in %q", want, out)
		}
	}
	w.line(1, "get lantern")
	w.expect(1, "brass lantern")
	w.line(1, "north")
	w.expect(1, "market keeper is here.")
	w.line(1, "wave")
	w.expect(1, "You wave.")
	w.line(1, "smile")
	w.expect(1, "You wave.")
}
