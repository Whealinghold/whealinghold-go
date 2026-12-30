package laws_test

import (
	"maps"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/Whealinghold/whealinghold-go/driver/internal/secret"
	"github.com/Whealinghold/whealinghold-go/driver/internal/vm"
	"github.com/Whealinghold/whealinghold-go/driver/internal/vm/luart"
)

// The object model end to end, from the contract's Persistence section: the real lib and the
// real runtime, players in rooms, a persistent item dropped on a floor, a restart on the same
// store. The floor is rebuilt from its saved document, the item is not made twice, a player
// returns to the room she left with what she carried.
var omAreaFiles = map[string]string{
	"lode/defaults/world.lua": `return { start = "areas/t/hall" }`,
	"areas/t/hall.lua": `return room {
  name = "Hall", desc = "A bare hall.", exits = { north = "yard" },
  on_enter = function(self, who)
    if who.is_player and #all_inventory(who) == 0 then clone_object("areas/t/coin"):move(who) end
  end,
}`,
	"areas/t/yard.lua": `return room { name = "Yard", desc = "A small yard.", exits = { south = "hall" } }`,
	"areas/t/coin.lua": `return item {
  name = "coin", desc = "A coin.", persist = true,
  save_state = function(self) return { worn = self.worn } end,
  load_state = function(self, s) self.worn = s.worn end,
}`,
}

const omPass = "correct horse battery"

func omBoot(t *testing.T, dir string, docs map[string]string, now time.Time) *accHost {
	t.Helper()
	h := &accHost{
		now: now, docs: map[string]string{}, buf: map[vm.ConnID]string{},
		secrets: map[vm.ConnID]func(string) error{}, prompts: map[vm.ConnID]string{},
		open: map[vm.ConnID]bool{}, used: map[vm.ConnID]bool{}, disc: map[vm.ConnID]int{},
	}
	maps.Copy(h.docs, docs)
	rt, err := luart.New(luart.Config{LibDir: dir, Master: "game/master", Argon2: secret.Params{Memory: 64, Time: 1, Threads: 1},
		Now: func() time.Time { return h.now }}, h)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { rt.Close() })
	h.rt = rt
	if err := h.pump(); err != nil {
		t.Fatal(err)
	}
	return h
}

func omDo(t *testing.T, err error) {
	t.Helper()
	if err != nil {
		t.Fatal(err)
	}
}

// omJoin registers (or logs in) an account whose character has the same name, and returns the first screen.
func omJoin(t *testing.T, h *accHost, id vm.ConnID, name string, create bool) string {
	t.Helper()
	omDo(t, h.connect(id))
	if create {
		omDo(t, h.line(id, "new"))
		omDo(t, h.line(id, name))
		omDo(t, h.pass(id, omPass))
		omDo(t, h.pass(id, omPass))
	} else {
		omDo(t, h.line(id, name))
		omDo(t, h.pass(id, omPass))
	}
	omDo(t, h.line(id, name))
	if h.secrets[id] != nil {
		omDo(t, h.pass(id, omPass))
	}
	return h.take(id)
}

func omSay(t *testing.T, h *accHost, id vm.ConnID, line string) string {
	t.Helper()
	omDo(t, h.line(id, line))
	return h.take(id)
}

func omWant(t *testing.T, got string, subs ...string) {
	t.Helper()
	for _, s := range subs {
		if !strings.Contains(got, s) {
			t.Errorf("want %q in %q", s, got)
		}
	}
}

func TestObjectModelE2E(t *testing.T) {
	dir := t.TempDir()
	if err := os.CopyFS(dir, os.DirFS("../../lib")); err != nil {
		t.Fatal(err)
	}
	if err := omWrite(dir, omAreaFiles); err != nil {
		t.Fatal(err)
	}
	start := time.Unix(1_700_000_000, 0)
	h := omBoot(t, dir, nil, start)

	omWant(t, omJoin(t, h, 1, "alice", true), "Hall")
	omWant(t, omSay(t, h, 1, "i"), "coin") // the hall's on_enter gave her one
	omWant(t, omSay(t, h, 1, "drop coin"), "You drop coin.")
	omWant(t, omSay(t, h, 1, "look"), "coin lies here.")
	if floor := h.docs["world/room/areas/t/hall"]; floor != "" {
		t.Errorf("the floor was saved at once, before the debounce: %q", floor) // contract rule 6
	}
	omDo(t, h.advance(11*time.Second))
	floor := h.docs["world/room/areas/t/hall"]
	omWant(t, floor, `"p":"areas/t/coin"`)
	omWant(t, omSay(t, h, 1, "n"), "Yard")
	omDo(t, h.line(1, "/quit"))
	omDo(t, h.pump())

	// A hard restart: new runtime, same store. Nothing else survives.
	h2 := omBoot(t, dir, h.docs, h.now)
	omWant(t, omJoin(t, h2, 1, "alice", false), "Yard") // the room she left
	omWant(t, omSay(t, h2, 1, "s"), "coin lies here.")  // rebuilt from the saved floor
	omWant(t, omSay(t, h2, 1, "get coin"), "You take coin.")
	omWant(t, omSay(t, h2, 1, "i"), "carrying: coin")
	if got := omSay(t, h2, 1, "look"); strings.Contains(got, "coin lies here.") {
		t.Errorf("the coin is on the floor twice: %q", got)
	}
}

// Brief mode: travel shows the title only, look is full, and the setting survives a restart
// while the login screen stays full.
func TestBriefTravelE2E(t *testing.T) {
	dir := t.TempDir()
	if err := os.CopyFS(dir, os.DirFS("../../lib")); err != nil {
		t.Fatal(err)
	}
	if err := omWrite(dir, omAreaFiles); err != nil {
		t.Fatal(err)
	}
	h := omBoot(t, dir, nil, time.Unix(1_700_000_000, 0))
	omWant(t, omJoin(t, h, 1, "bea", true), "A bare hall.")
	omWant(t, omSay(t, h, 1, "/brief on"), "Brief mode on.")
	got := omSay(t, h, 1, "n")
	omWant(t, got, "Yard")
	if strings.Contains(got, "A small yard.") {
		t.Errorf("brief move showed the description: %q", got)
	}
	omWant(t, omSay(t, h, 1, "look"), "A small yard.")
	omDo(t, h.line(1, "/quit"))
	omDo(t, h.pump())

	h2 := omBoot(t, dir, h.docs, h.now)
	omWant(t, omJoin(t, h2, 1, "bea", false), "A small yard.") // login is always full
	if got := omSay(t, h2, 1, "s"); strings.Contains(got, "A bare hall.") {
		t.Errorf("brief setting was lost: %q", got)
	}
}
