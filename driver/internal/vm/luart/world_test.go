package luart

import (
	"maps"
	"os"
	"strings"
	"testing"
	"time"

	lua "github.com/yuin/gopher-lua"

	"github.com/Whealinghold/whealinghold-go/driver/internal/vm"
)

// These tests run the real lib's world: rooms, items, NPCs, the builder prelude and the save
// and rebuild of floors and belongings (doc/contracts/object-model.md, doc/lib/objects.md).

const hall = "areas/t/hall"

// A test area: the hall hands a player a coin (made by code, so not "spawned", so it persists).
var area = map[string]string{
	"lode/defaults/world.lua": `return { start = "areas/t/hall" }`,
	"areas/t/hall.lua": `return room {
  name = "Hall", desc = "A bare hall.", exits = { north = "yard", out = "/lode/examples/start/square" },
  spawn = { { "areas/t/rat", max = 1 } },
  on_enter = function(self, who)
    if who.is_player and #all_inventory(who) == 0 then clone_object("areas/t/coin"):move(who) end
  end,
}`,
	"areas/t/yard.lua": `return room { name = "Yard", desc = "A small yard.", exits = { south = "hall" } }`,
	"areas/t/rat.lua":  `return npc { name = "rat", desc = "A rat.", talk = { "Squeak." } }`,
	"areas/t/coin.lua": `return item {
  name = "coin", desc = "A coin.", persist = true,
  save_state = function(self) return { worn = self.worn } end,
  load_state = function(self, s) self.worn = s.worn end,
}`,
	"areas/t/probe.lua": `local P = {}
function P:rat() return all_inventory(get_object("areas/t/hall"))[1] end
function P:kill_rat() for _, o in ipairs(all_inventory(get_object("areas/t/hall"))) do if object_path(o) == "areas/t/rat" then destruct(o) end end end
function P:count(path) local n = 0 for _, o in ipairs(all_inventory(get_object("areas/t/hall"))) do if object_path(o) == path then n = n + 1 end end return n end
function P:destruct_yard() return destruct(get_object("areas/t/yard")) end
function P:clone_player() return clone_object("lode/std/player") end
function P:kill_player() for _, o in ipairs(all_inventory(get_object("areas/t/hall"))) do if o.is_player then return destruct(o) end end end
function P:save_world() return save_object("world/room/areas/t/hall", {}) end
function P:list_world() return list_objects("world/", self, "nope") end
function P:nope() end
return P`,
}

func areaWorld(t *testing.T) *world { t.Helper(); return newWorld(t, "", area) }

// restart boots a new runtime on the same lib directory and database.
func restart(t *testing.T, old *world) *world {
	t.Helper()
	w := &world{
		t: t, dir: old.dir, now: old.now, docs: map[string]string{}, sent: map[vm.ConnID]string{},
		secrets: map[vm.ConnID]*secretWait{}, prompts: map[vm.ConnID][]string{},
		kicked: map[vm.ConnID][]string{}, open: map[vm.ConnID]bool{},
	}
	maps.Copy(w.docs, old.docs)
	rt, err := New(Config{LibDir: w.dir, Master: "game/master", Argon2: cheap, Now: func() time.Time { return w.now }}, w)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { rt.Close() })
	w.rt = rt
	w.pump()
	return w
}

// probe calls method fn of areas/t/probe as lib code from a builder file and returns its first result.
func (w *world) probe(fn string) (lua.LValue, error) {
	w.t.Helper()
	ret := lua.LNil
	err := w.rt.guard(func() error {
		class, err := w.rt.load("areas/t/probe")
		if err != nil {
			return err
		}
		self := w.rt.L.NewTable()
		w.rt.L.SetMetatable(self, class)
		if err := w.rt.L.CallByParam(lua.P{Fn: w.rt.L.GetField(class, fn), NRet: 1, Protect: true}, self); err != nil {
			return err
		}
		ret = w.rt.L.Get(-1)
		w.rt.L.Pop(1)
		return nil
	})
	return ret, err
}

// join is register and enter without checking the screen: it returns everything sent, the first look included.
func (w *world) join(id vm.ConnID, acct, char string, create bool) string {
	w.t.Helper()
	w.connect(id)
	if create {
		w.line(id, "new")
		w.line(id, acct)
		w.pass(id, pw)
		w.pass(id, pw)
	} else {
		w.line(id, acct)
		w.pass(id, pw)
	}
	w.line(id, char)
	if w.secrets[id] != nil {
		w.pass(id, pw)
	}
	return w.take(id)
}

func (w *world) floor() string { return w.docs["world/room/"+hall] }

func TestWorldEnterLookMoveTakeDrop(t *testing.T) {
	w := newWorld(t, "", nil) // the stock lib: the starting square
	out := w.join(1, "alice", "alice", true)
	for _, want := range []string{"Town Square", "fountain", "Exits: ", "north", "town guard is here.", "brass key lies here."} {
		if !strings.Contains(out, want) {
			t.Errorf("first look lacks %q: %q", want, out)
		}
	}
	w.line(1, "get key")
	w.expect(1, "You take brass key.")
	w.line(1, "i")
	w.expect(1, "You are carrying: brass key.")
	w.line(1, "n")
	w.expect(1, "Old Lane")
	w.line(1, "south")
	w.expect(1, "Town Square")
	w.line(1, "west")
	w.expect(1, "You can't go that way.")
	w.line(1, "drop key")
	w.expect(1, "You drop brass key.")
	w.line(1, "get sword")
	w.expect(1, "You see no sword here.")
	w.line(1, "look guard")
	w.expect(1, "A bored guard")
	w.line(1, "hello there") // not a command: still chat
	w.expect(1, "alice: hello there")
}

func TestWorldOthersSeeMovement(t *testing.T) {
	w := newWorld(t, "", nil)
	w.join(1, "alice", "alice", true)
	w.join(2, "bobby", "bobby", true)
	w.take(1)
	w.line(2, "n")
	w.expect(1, "bobby leaves.")
}

func TestWorldGuardGreets(t *testing.T) {
	w := newWorld(t, "", nil)
	w.join(1, "alice", "alice", true)
	w.line(1, "n")
	w.take(1)
	w.line(1, "s")
	w.expect(1, "town guard says: ")
}

func TestWorldReaderMode(t *testing.T) {
	w := newWorld(t, "", nil)
	w.opts = map[string]string{"reader": "on"}
	w.join(1, "alice", "alice", true)
	w.line(1, "look")
	got := w.take(1)
	if !strings.Contains(got, "You are in Town Square.") || !strings.Contains(got, "One exit: north.") || strings.Contains(got, "{bold}") || strings.Contains(got, "{cyan}north") {
		t.Errorf("reader mode: %q", got)
	}
	w.opts = nil
	w.line(1, "look")
	got = w.take(1)
	if !strings.Contains(got, "{bold}Town Square") || strings.Contains(got, "{reader}") {
		t.Errorf("visual mode: %q", got)
	}
}

func TestWorldWrapsToWidth(t *testing.T) {
	w := newWorld(t, "", nil)
	w.opts = map[string]string{"width": "20"}
	w.join(1, "alice", "alice", true)
	w.line(1, "look")
	for _, l := range strings.Split(w.take(1), "\n") {
		if len(strings.Fields(l)) > 1 && Visible(l) > 20 {
			t.Errorf("line over 20: %q", l)
		}
	}
}

// Visible is the length of a line without markup tags.
func Visible(s string) int {
	n, in := 0, false
	for _, r := range s {
		switch {
		case r == '{':
			in = true
		case r == '}' && in:
			in = false
		case !in:
			n++
		}
	}
	return n
}

func TestWorldPlayerKeepsRoomAndBelongings(t *testing.T) {
	w := areaWorld(t)
	if out := w.join(1, "alice", "alice", true); !strings.Contains(out, "Hall") {
		t.Errorf("first look: %q", out)
	}
	w.line(1, "i")
	w.expect(1, "coin") // the hall gave her one
	w.line(1, "n")
	w.expect(1, "Yard")
	w.line(1, "/quit")
	w.pump()
	w2 := restart(t, w)
	out := w2.join(1, "alice", "alice", false)
	if !strings.Contains(out, "Yard") {
		t.Errorf("not back in the yard: %q", out)
	}
	w2.line(1, "i")
	w2.expect(1, "You are carrying: coin.")
	w2.line(1, "s")
	w2.take(1)
	w2.line(1, "i") // arriving in the hall did not give a second coin: she carries one
	w2.expect(1, "You are carrying: coin.")
}

func TestWorldFloorSurvivesRestart(t *testing.T) {
	w := areaWorld(t)
	w.join(1, "alice", "alice", true)
	w.line(1, "drop coin")
	w.expect(1, "You drop coin.")
	if w.floor() != "" {
		t.Fatal("saved before the debounce")
	}
	w.advance(11 * time.Second)
	if !strings.Contains(w.floor(), `"p":"areas/t/coin"`) {
		t.Fatalf("floor not saved: %q", w.floor())
	}
	if strings.Contains(w.floor(), "areas/t/rat") {
		t.Error("an NPC was saved")
	}
	w2 := restart(t, w)
	if out := w2.join(2, "bobby", "bobby", true); !strings.Contains(out, "coin lies here.") {
		t.Errorf("floor not rebuilt: %q", out)
	}
	w2.line(2, "get coin")
	w2.expect(2, "You take coin.")
}

func TestWorldRoomNotSavedBeforeRestoreAndBadDocumentKept(t *testing.T) {
	w := areaWorld(t)
	w.join(1, "alice", "alice", true)
	w.line(1, "drop coin")
	w.advance(11 * time.Second)
	w2 := restart(t, w)
	w2.docs["world/room/"+hall] = "{ not json"
	w3 := restart(t, w2) // the room cannot read its floor
	w3.join(1, "alice", "alice", false)
	w3.line(1, "drop coin") // refused: the floor never loaded
	w3.advance(60 * time.Second)
	if w3.floor() != "{ not json" {
		t.Errorf("stored data was touched: %q", w3.floor())
	}
}

func TestWorldDropIntoRoomNotReady(t *testing.T) {
	w := areaWorld(t)
	w.docs["world/room/"+hall] = "garbage"
	w2 := restart(t, w)
	w2.join(1, "alice", "alice", true)
	w2.line(1, "drop coin")
	w2.expect(1, "You cannot put that down here right now.")
}

func TestWorldLostNodesSurviveASave(t *testing.T) {
	w := areaWorld(t)
	w.docs["world/room/"+hall] = `{"v":1,"items":[{"p":"gone/thing","u":"u1"},{"p":"areas/t/coin","u":"u2"}]}`
	w2 := restart(t, w)
	if out := w2.join(1, "alice", "alice", true); !strings.Contains(out, "coin lies here.") {
		t.Errorf("good node not rebuilt: %q", out)
	}
	w2.line(1, "drop coin") // a change, so the floor is written again
	w2.advance(11 * time.Second)
	f := w2.floor()
	if !strings.Contains(f, `"lost":[{"p":"gone/thing"`) || !strings.Contains(f, "areas/t/coin") {
		t.Errorf("lost node dropped: %q", f)
	}
	// The program comes back: the next load rebuilds it.
	if err := os.MkdirAll(w2.dir+"/gone", 0o755); err != nil {
		t.Fatal(err)
	}
	write(t, w2.dir, "gone/thing.lua", `return item { name = "thing", desc = "x", persist = true }`)
	w3 := restart(t, w2)
	if out := w3.join(1, "bobby", "bobby", true); !strings.Contains(out, "thing lies here.") {
		t.Errorf("node not rebuilt once its program is back: %q", out)
	}
}

func TestWorldDuplicateIdIsKeptNotDuplicated(t *testing.T) {
	w := areaWorld(t)
	w.docs["world/room/"+hall] = `{"v":1,"items":[{"p":"areas/t/coin","u":"same"},{"p":"areas/t/coin","u":"same"}]}`
	w2 := restart(t, w)
	got := w2.join(1, "alice", "alice", true)
	if strings.Count(got, "coin lies here.") != 1 {
		t.Errorf("duplicate made: %q", got)
	}
}

func TestWorldPlayerFallsBackToStartRoom(t *testing.T) {
	w := areaWorld(t)
	w.docs["player/alice"] = `{"v":1,"loc":"gone/room"}`
	if out := w.join(1, "alice", "alice", true); !strings.Contains(out, "Hall") {
		t.Errorf("not in the start room: %q", out)
	}
}

func TestWorldPlayerWithBrokenRecordDoesNotOverwriteIt(t *testing.T) {
	w := areaWorld(t)
	w.docs["player/alice"] = "garbage"
	if out := w.join(1, "alice", "alice", true); !strings.Contains(out, "Hall") { // login never refused
		t.Errorf("not in the start room: %q", out)
	}
	w.line(1, "/quit")
	w.pump()
	if w.docs["player/alice"] != "garbage" {
		t.Errorf("record overwritten: %q", w.docs["player/alice"])
	}
}

func TestWorldResetTopsUpNPCs(t *testing.T) {
	w := areaWorld(t)
	w.join(1, "alice", "alice", true)
	if _, err := w.probe("kill_rat"); err != nil {
		t.Fatal(err)
	}
	w.line(1, "look")
	w.expectNot(1, "rat is here")
	w.advance(301 * time.Second)
	w.line(1, "look")
	w.expect(1, "rat is here.")
}

func TestWorldDestructRemovesRoomTimers(t *testing.T) {
	w := areaWorld(t)
	live := func() int {
		n := 0
		for _, tm := range w.timers {
			if !tm.gone {
				n++
			}
		}
		return n
	}
	w.join(1, "alice", "alice", true)
	w.line(1, "n") // loads the yard, which sets its reset timer
	before := live()
	if r, err := w.probe("destruct_yard"); err != nil || r != lua.LTrue {
		t.Fatalf("destruct: %v %v", r, err)
	}
	if got := live(); got != before-1 {
		t.Errorf("timers %d -> %d, want one fewer", before, got)
	}
	w.line(1, "look") // alice spilled out of the yard to nowhere
	w.expect(1, "still arriving")
}

func TestWorldBuilderErrorsNameTheField(t *testing.T) {
	cases := map[string]struct{ src, want string }{
		"exit type": {`return room { name = "x", desc = "y", exits = { north = 5 } }`, "room.exits.north: expected a room path or { to = ... }, got number"},
		"typo":      {`return room { name = "x", desc = "y", exit = {} }`, "room.exit: unknown field (did you mean 'exits'?)"},
		"hook typo": {`return room { name = "x", desc = "y", on_entr = function() end }`, "room.on_entr: unknown field (did you mean 'on_enter'?)"},
		"func desc": {`return room { name = "x", desc = function() end }`, "room.desc: expected a string, got function"},
		"missing":   {`return item { name = "x" }`, "item.desc: required"},
		"not table": {`return room "x"`, "room: expected a table of fields"},
		"bad exit":  {`return room { name = "x", desc = "y", exits = { up = "../../../../x" } }`, "room.exits.up: '../../../../x' is not a valid room path"},
		"spawn max": {`return room { name = "x", desc = "y", spawn = { { "a/b", max = 0 } } }`, "room.spawn[1].max: expected a whole number from 1 to 20"},
		"npc talk":  {`return npc { name = "x", desc = "y", talk = { 1 } }`, "npc.talk[1]: expected a short string, got number"},
	}
	files := map[string]string{}
	for n, c := range cases {
		files["bad/"+strings.ReplaceAll(n, " ", "_")+".lua"] = c.src
	}
	w := newWorld(t, "", files)
	for n, c := range cases {
		err := w.rt.guard(func() error {
			_, err := w.rt.load("bad/" + strings.ReplaceAll(n, " ", "_"))
			return err
		})
		if err == nil || !strings.Contains(err.Error(), c.want) || !strings.Contains(err.Error(), "bad/") {
			t.Errorf("%s: %v\nwant %q (and the file)", n, err, c.want)
		}
	}
}

func TestWorldBuilderCannotTouchProtectedThings(t *testing.T) {
	w := areaWorld(t)
	w.join(1, "alice", "alice", true)
	for _, fn := range []string{"clone_player", "kill_player", "save_world", "list_world"} {
		if _, err := w.probe(fn); err == nil || !strings.Contains(err.Error(), "denied") {
			t.Errorf("%s was allowed", fn)
		}
	}
	w.line(1, "look") // alice is still there
	w.expect(1, "Hall")
	if _, ok := w.docs["world/room/"+hall]; ok {
		t.Error("a builder wrote a floor")
	}
}

func TestWorldBriefMode(t *testing.T) {
	w := newWorld(t, "", nil)
	w.opts = map[string]string{"reader": "on"}
	first := w.join(1, "alice", "alice", true)
	if !strings.Contains(first, "A cobbled square") || !strings.Contains(first, "Tip: /brief on") {
		t.Errorf("login is the full room plus a tip: %q", first)
	}
	w.line(1, "/brief")
	w.expect(1, "Brief mode is off.")
	w.line(1, "/brief on")
	w.expect(1, "Brief mode on.")
	w.line(1, "n")
	got := w.take(1)
	if !strings.Contains(got, "One exit: south.") || strings.Contains(got, "\n\n") || !strings.Contains(got, "Lane") {
		t.Errorf("brief move: %q", got)
	}
	w.line(1, "n") // no exit north from the lane: the reason only
	w.expect(1, "You can't go that way.")
	w.line(1, "look")
	w.expect(1, "One exit: south.") // look is always full
	w.line(1, "/brief off")
	w.line(1, "s")
	w.expect(1, "A cobbled square")
}

// The tip is for readers only, and it is told once: a relogin or a choice silences it.
func TestWorldBriefTipOnce(t *testing.T) {
	w := newWorld(t, "", nil)
	if got := w.join(1, "bob", "bob", true); strings.Contains(got, "Tip:") {
		t.Errorf("a non-reader got the tip: %q", got)
	}
	w = newWorld(t, "", nil)
	w.opts = map[string]string{"reader": "on"}
	w.join(1, "alice", "alice", true)
	w.line(1, "/quit")
	w2 := restart(t, w)
	w2.opts = map[string]string{"reader": "on"}
	if got := w2.join(1, "alice", "alice", false); strings.Contains(got, "Tip:") || !strings.Contains(got, "A cobbled square") {
		t.Errorf("the tip repeated or login was not full: %q", got)
	}
}

// Brief mode for a non-reader (visual markup), and a bad argument leaves the setting alone.
func TestWorldBriefVisualAndBadArg(t *testing.T) {
	w := newWorld(t, "", nil)
	w.join(1, "alice", "alice", true)
	w.line(1, "/brief on")
	w.take(1)
	w.line(1, "/brief maybe")
	w.expect(1, "Brief mode is on.")
	w.line(1, "n")
	got := w.take(1)
	if !strings.Contains(got, "Exits: ") || strings.Contains(got, "You are in") || strings.Contains(got, "\x1b") || !strings.Contains(got, "Lane") {
		t.Errorf("visual brief move: %q", got)
	}
	w.line(1, "look")
	w.expect(1, "south")
}

func TestWorldUnresolvedSpeciesIsNotErasedBySave(t *testing.T) {
	w := areaWorld(t)
	w.join(1, "alice", "alice", true)
	w.line(1, "/quit")
	w.pump()
	rec := strings.Replace(w.docs["player/alice"], `"v":1`, `"v":1,"species":"ghost"`, 1)
	if rec == w.docs["player/alice"] {
		t.Skipf("record format changed: %q", rec)
	}
	w.docs["player/alice"] = rec
	w.join(1, "alice", "alice", false)
	w.line(1, "/quit")
	w.pump()
	if w.docs["player/alice"] != rec {
		t.Errorf("record rewritten: %q", w.docs["player/alice"])
	}
}
