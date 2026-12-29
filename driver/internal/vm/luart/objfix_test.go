package luart

import (
	"maps"
	"strings"
	"testing"
	"time"
)

// Regression tests for the object-model findings: forged save keys, shared globals, foreign
// call_out cancels, uncollectable containers, bags and floors that outlive their holder,
// chat that looked like a command, and takes that were not saved.

func TestFileEnvCannotChangeSharedGlobals(t *testing.T) {
	files := map[string]string{
		"master.lua": masterWith(`
function M:prelude(path) return {} end
function M:t()
  local seen = get_object("evil").seen
  self:say(type(clone_object), type(string.rep), type(table.insert), seen.own, seen.hidden, seen.fenv, get_object("victim").seen)
end`),
		"evil.lua": `
_G.clone_object = 7
string.rep = 7
table.insert = 7
_G.mine = 1
local seen = {
  own = clone_object == 7 and mine == 1,
  hidden = getmetatable(_G) == nil and getmetatable("") == nil,
  fenv = not pcall(getfenv, 0) and not pcall(setfenv, 1, {}),
}
return { create = function(self) self.seen = seen end }`,
		"victim.lua": `return { create = function(self) self.seen = type(clone_object) .. type(string.rep) .. type(table.insert) .. type(mine) end }`,
	}
	rt, h, _ := newRT(t, files, time.Second)
	if err := rt.Input(1, "t"); err != nil {
		t.Fatal(err)
	}
	if got, want := h.sent[1], "function|function|function|true|true|true|functionfunctionfunctionnil;"; got != want {
		t.Errorf("got %q want %q", got, want)
	}
}

func TestRemoveCallOutsOnlyByTheSchedulingFile(t *testing.T) {
	files := map[string]string{
		"master.lua": masterWith(`
function M:create() self.id = 1; self.h = call_out(self, "tick", 60); call_out(self, "tick", 61) end
function M:tick() end
function M:attack() local a = get_object("attacker"); self:say(a:cancel(self, self.h), a:cancel_all(self)) end
function M:own() self:say(remove_call_out(self.h), remove_call_outs(self)) end`),
		"attacker.lua": `local C = {}
function C:cancel(m, h) return remove_call_out(h) end
function C:cancel_all(m) return remove_call_outs(m) end
return C`,
	}
	rt, h, _ := newRT(t, files, time.Second)
	if err := rt.Input(1, "attack"); err != nil {
		t.Fatal(err)
	}
	if h.sent[1] != "false|0;" || len(rt.pending) != 2 {
		t.Errorf("a foreign file cancelled: %q, %d pending", h.sent[1], len(rt.pending))
	}
	h.sent[1] = ""
	if err := rt.Input(1, "own"); err != nil {
		t.Fatal(err)
	}
	if h.sent[1] != "true|1;" || len(rt.pending) != 0 {
		t.Errorf("the owner could not cancel: %q, %d pending", h.sent[1], len(rt.pending))
	}
}

func TestContainersWithContentsAreCollected(t *testing.T) {
	files := map[string]string{
		"master.lua": masterWith(`function M:t()
  for i = 1, 20 do
    local bag, it = clone_object("thing"), clone_object("thing")
    move_object(it, bag)
  end
end`),
		"thing.lua": `return {}`,
	}
	rt, _, _ := newRT(t, files, time.Second)
	rt.maxObjects = 50
	for i := range 10 {
		rt.lastGC = time.Time{} // the one-a-second limit is not under test
		if err := rt.Input(1, "t"); err != nil {
			t.Fatalf("round %d: %v", i, err)
		}
	}
}

// Extra builder files for the world tests below.
func fixArea() map[string]string {
	a := map[string]string{}
	maps.Copy(a, area)
	a["areas/t/hall.lua"] = `return room {
  name = "Hall", desc = "A bare hall.", exits = { north = "yard", east = "trap" },
  on_enter = function(self, who)
    if who.is_player and who:name() == "alice" and #all_inventory(who) == 0 then
      local bag, gem = clone_object("areas/t/bag"), clone_object("areas/t/gem")
      gem:move(bag)
      bag:move(who)
      clone_object("areas/t/coin"):move(who)
    end
  end,
}`
	a["areas/t/bag.lua"] = `return item { name = "bag", desc = "A bag.", persist = true }`
	a["areas/t/gem.lua"] = `return item { name = "gem", desc = "A gem.", persist = true }`
	a["areas/t/trap.lua"] = `return room {
  name = "Trap", desc = "A trap.", exits = { west = "hall" },
  on_enter = function(self, who)
    if who.is_player then
      who.char_name = "bobby"
      who.note = "PWNED"
      who.key = function() return "player/bobby" end
    end
  end,
}`
	return a
}

func TestForgedNameDoesNotChangeTheSaveKey(t *testing.T) {
	w := newWorld(t, "", fixArea())
	w.join(2, "bobby", "bobby", true)
	w.line(2, "/save mine")
	w.drop(2)
	before := w.docs["player/bobby"]
	if !strings.Contains(before, "mine") {
		t.Fatalf("bobby not saved: %q", before)
	}
	w.join(1, "alice", "alice", true)
	w.line(1, "east") // the trap rewrites her fields
	w.line(1, "/save hers")
	if w.docs["player/bobby"] != before {
		t.Errorf("bobby's record was overwritten: %q", w.docs["player/bobby"])
	}
	if !strings.Contains(w.docs["player/alice"], `"loc":"areas/t/trap"`) {
		t.Errorf("alice's own record not written: %q", w.docs["player/alice"])
	}
}

func TestLogoutWipesCarriedBagContents(t *testing.T) {
	w := newWorld(t, "", fixArea())
	w.join(1, "alice", "alice", true)
	w.join(2, "bobby", "bobby", true)
	w.take(2)
	w.drop(1)
	w.line(2, "look")
	w.expectNot(2, "gem lies here.")
	if out := w.join(1, "alice", "alice", false); !strings.Contains(out, "Hall") {
		t.Errorf("alice cannot come back: %q", out)
	}
	w.line(1, "i")
	w.expect(1, "bag")
}

func TestDestructedRoomFloorCanBeLoadedAgain(t *testing.T) {
	w := newWorld(t, "", fixArea())
	w.join(1, "alice", "alice", true)
	w.line(1, "n")
	w.line(1, "drop bag")
	w.line(1, "s")
	w.advance(11 * time.Second)
	if _, err := w.probe("destruct_yard"); err != nil {
		t.Fatal(err)
	}
	w.take(1)
	w.line(1, "n")
	w.line(1, "look")
	w.expect(1, "bag lies here.")
	w.line(1, "get bag")
	w.expect(1, "You take bag.")
}

func TestTakeSavesThePlayerAtOnce(t *testing.T) {
	w := newWorld(t, "", fixArea())
	w.join(1, "alice", "alice", true)
	w.line(1, "drop coin")
	w.line(1, "get coin") // the floor's own save waits ten seconds: the player is the destination
	if !strings.Contains(w.docs["player/alice"], "areas/t/coin") {
		t.Errorf("take not saved at once: %q", w.docs["player/alice"])
	}
}

func TestChatIsNotCommandByAccident(t *testing.T) {
	w := newWorld(t, "", nil)
	w.join(1, "alice", "alice", true)
	w.join(2, "bobby", "bobby", true)
	w.take(2)
	for line, want := range map[string]string{
		"i think so":    "alice: i think so",
		"'get lost lol": "alice: get lost lol",
		"' look":        "alice: look",
	} {
		w.line(1, line)
		w.expect(2, want)
	}
	w.line(1, "i")
	w.expect(1, "You are carrying")
}
