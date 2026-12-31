package luart

import (
	"strings"
	"testing"

	"github.com/Whealinghold/whealinghold-go/driver/internal/render"
)

// A game master with /pick (a menu), /nest (a menu that opens a menu), /broken (a handler that
// fails) and /stuck (a handler that keeps asking).
const modalMaster = `
local Base = inherit("lode/master")
local Game = setmetatable({}, { __index = Base })
Game.requires_lode = "0.1"
local Menu = load_object("lode/util/menu")
local Modal = load_object("lode/util/modal")

local COLOURS = {
  { key = "red", label = "Red {x}", value = 1 }, { key = "green", label = "Green" },
  { key = "blue", label = "Blue" }, { key = "black", label = "Black" },
}

function Game:create()
  Base.create(self)
  self:command("/pick", function(master, p) Menu.pick(p, { title = "Pick one", options = COLOURS }, master, "picked") end)
  self:command("/nest", function(master, p) Menu.pick(p, { title = "First", options = COLOURS }, master, "outer") end)
  self:command("/broken", function(master, p) Modal.push(p, master, "boom") end)
  self:command("/args", function(master, p)
    local good = { { key = "a", label = "A" } }
    local many = {}
    for i = 1, 51 do many[i] = { key = "k" .. i, label = "K" } end
    local calls = {
      function() Menu.pick(p, { options = {} }, master, "picked") end,
      function() Menu.pick(p, {}, master, "picked") end,
      function() Menu.pick(p, { options = good }, master, "nope") end,
      function() Menu.pick(p, { options = { { key = "q", label = "Quit" } } }, master, "picked") end,
      function() Menu.pick(p, { options = { { label = "no key" } } }, master, "picked") end,
      function() Menu.pick(p, { options = many }, master, "picked") end,
    }
    for i, f in ipairs(calls) do p:tell(i .. (pcall(f) and " accepted" or " refused") .. "\n") end
  end)
  self:command("/stuck", function(master, p) Modal.push(p, master, "again") end)
end

function Game:picked(p, option, line)
  p:tell("picked " .. (option and (option.key .. "/" .. tostring(option.value)) or "nothing") .. "\n")
end
function Game:outer(p, option)
  p:tell("outer " .. (option and option.key or "nothing") .. "\n")
  if option then Menu.pick(p, { title = "Second", options = COLOURS }, self, "picked") end
end
function Game:boom() error("handler bug") end
function Game:again(p, line) p:tell("again " .. line .. "\n"); return true end

return Game
`

func modalWorld(t *testing.T) *world {
	t.Helper()
	w := newWorld(t, "", map[string]string{"game/master.lua": modalMaster})
	w.register(1, "alice", "alice")
	w.register(2, "bobby", "bobby")
	w.take(1)
	w.take(2)
	return w
}

func TestMenuPickByNumberKeyAndPrefix(t *testing.T) {
	w := modalWorld(t)
	for answer, want := range map[string]string{
		"2": "picked green", "red": "picked red/1", "GREE": "picked green", "  3 ": "picked blue", "bla": "picked black",
	} {
		w.line(1, "/pick")
		list := w.take(1)
		for _, s := range []string{"1. Red {{x}", "2. Green", "Pick one", "or 'q' to cancel"} {
			if !strings.Contains(list, s) {
				t.Fatalf("list lacks %q: %q", s, list)
			}
		}
		w.line(1, answer)
		got := w.take(1)
		if !strings.Contains(got, want) {
			t.Errorf("answer %q: want %q in %q", answer, want, got)
		}
		w.expectNot(2, "alice: "+answer) // the answer was not said to the room
	}
}

func TestMenuBadAnswerKeepsAsking(t *testing.T) {
	w := modalWorld(t)
	w.line(1, "/pick")
	w.take(1)
	for _, bad := range []string{"9", "0", "-1", "1.5", "purple", "bl"} { // "bl" fits blue and black
		w.line(1, bad)
		if got := w.take(1); !strings.Contains(got, "No such choice") {
			t.Errorf("answer %q: %q", bad, got)
		}
	}
	w.line(1, "?")
	if got := w.take(1); !strings.Contains(got, "3. Blue") {
		t.Errorf("? did not show the list: %q", got)
	}
	w.line(1, "green")
	w.expect(1, "picked green")
	// Now it is over: the next line is chat again.
	w.line(1, "hello")
	w.expect(2, "alice: hello")
}

func TestMenuCancelAndQuit(t *testing.T) {
	w := modalWorld(t)
	w.line(1, "/pick")
	w.take(1)
	w.line(1, "q")
	w.expect(1, "picked nothing")
	w.line(1, "/pick")
	w.take(1)
	w.line(1, "Cancel")
	w.expect(1, "picked nothing")
	// /quit always works, even with a question open.
	w.line(1, "/pick")
	w.take(1)
	w.line(1, "/quit")
	if w.open[1] {
		t.Error("/quit did not close the connection during a question")
	}
}

func TestMenuNesting(t *testing.T) {
	w := modalWorld(t)
	w.line(1, "/nest")
	w.expect(1, "First")
	w.line(1, "blue")
	if got := w.take(1); !strings.Contains(got, "outer blue") || !strings.Contains(got, "Second") {
		t.Fatalf("the first answer opens the second menu: %q", got)
	}
	w.line(1, "1")
	w.expect(1, "picked red/1")
	w.line(1, "hello")
	w.expect(2, "alice: hello")
}

func TestModalHandlerThatFailsDoesNotTrap(t *testing.T) {
	w := modalWorld(t)
	w.line(1, "/broken")
	w.line(1, "anything")
	w.expect(1, "that question was cancelled")
	w.line(1, "hello")
	w.expect(2, "alice: hello")
}

func TestModalKeepsAskingOnlyWhileHandlerSaysSo(t *testing.T) {
	w := modalWorld(t)
	w.line(1, "/stuck")
	w.line(1, "one")
	w.expect(1, "again one")
	w.line(1, "two")
	w.expect(1, "again two")
	w.expectNot(2, "alice: one")
}

func TestMenuIsPerPlayer(t *testing.T) {
	w := modalWorld(t)
	w.line(1, "/pick")
	w.take(1)
	w.line(2, "hello") // bobby is not in a question
	w.expect(1, "bobby: hello")
	w.line(1, "red")
	w.expect(1, "picked red/1")
}

func TestMenuDegradesForClients(t *testing.T) {
	w := modalWorld(t)
	w.line(1, "/pick")
	list := w.take(1)
	if a := render.Render(list, render.Profile{}); strings.ContainsAny(a, "┌│─┐└┘") || !strings.Contains(a, "| 1. Red {x}") {
		t.Errorf("ascii: %q", a)
	}
	r := render.Render(list, render.Profile{Reader: true})
	if strings.ContainsAny(r, "┌│─┐└┘+|") || !strings.Contains(r, "Pick one:\r\n1. Red {x}\r\n2. Green") {
		t.Errorf("reader: %q", r)
	}
}

func TestMenuPickChecksItsArguments(t *testing.T) {
	w := modalWorld(t)
	w.line(1, "/args")
	got := w.take(1)
	for _, n := range []string{"1", "2", "3", "4", "5", "6"} {
		if !strings.Contains(got, n+" refused") {
			t.Errorf("call %s was not refused: %q", n, got)
		}
	}
	if strings.Contains(got, "accepted") {
		t.Errorf("a bad call was accepted: %q", got)
	}
	w.line(1, "hello") // none of them left a question open
	w.expect(2, "alice: hello")
}
