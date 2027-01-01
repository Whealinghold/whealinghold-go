package luart

import (
	"regexp"
	"strings"
	"testing"
	"time"

	lua "github.com/yuin/gopher-lua"
)

// Link dead (R102, doc/contracts/accounts.md) and /pace (R101), on the real master and accounts.

const ldLong = `local E = inherit("lode/std/encounter")
function E:absent_rounds() return 1000 end -- the time limit, not the rounds, lets go
return E`

func ldWorld(t *testing.T, cfg string) *world {
	t.Helper()
	return newWorld(t, cfg, map[string]string{"areas/t/plain.lua": encPlainClass, "areas/t/long.lua": ldLong})
}

// ev runs Lua with M (the master) and answers its last value as text.
func (w *world) ev(src string) string {
	w.t.Helper()
	var out string
	err := w.rt.guard(func() error {
		L := w.rt.L
		L.SetGlobal("M", w.rt.master)
		if err := L.DoString(src); err != nil {
			return err
		}
		out = lua.LVAsString(L.Get(-1))
		L.Pop(1)
		return nil
	})
	if err != nil {
		w.t.Fatalf("%s: %v", src, err)
	}
	return out
}

func (w *world) check(src, want string) {
	w.t.Helper()
	if got := w.ev(src); got != want {
		w.t.Errorf("%s = %q, want %q", src, got, want)
	}
}

// fight starts a running fight (class areas/t/<class>) of the players on the given connections.
func (w *world) fight(class string, ids ...int) {
	w.t.Helper()
	src := `E = clone_object("areas/t/` + class + `") E:start()`
	for _, id := range ids {
		src += ` E:add(M.players[` + string(rune('0'+id)) + `])`
	}
	w.ev(src + ` return 1`)
}

// beat moves the clock on n seconds, a second at a time, with a heartbeat every 2 seconds.
func (w *world) beat(n int) {
	w.t.Helper()
	for i := range n {
		w.advance(time.Second)
		if i%2 == 1 {
			w.must(w.rt.Heartbeat())
			w.pump()
		}
	}
}

func TestLinkdeadKeptInAFight(t *testing.T) { // R102
	w := ldWorld(t, "")
	w.register(1, "alice", "alice")
	w.register(2, "bobby", "bobby")
	w.fight("plain", 1, 2)
	w.take(2)
	delete(w.docs, "player/alice")
	w.drop(1)
	w.check("return tostring(M.linkdead.alice.linkdead) .. tostring(M.players[1])", "truenil")
	w.check("return tostring(E:has(M.linkdead.alice)) .. tostring(E:present(M.linkdead.alice))", "truefalse")
	if w.docs["player/alice"] == "" {
		t.Error("a kept character is saved at once")
	}
	svc := w.accounts()
	if w.size(svc, "sessions") != 1 || w.size(svc, "online") != 1 || w.size(w.rt.master, "players") != 1 {
		t.Errorf("session state: sessions=%d online=%d players=%d", w.size(svc, "sessions"), w.size(svc, "online"), w.size(w.rt.master, "players"))
	}
	if got := w.take(2); strings.Contains(got, "alice left") {
		t.Errorf("a kept character has not left: %q", got)
	}
	w.take(1)
	w.ev(`M.linkdead.alice:tell("x") M.linkdead.alice:show("y") return 1`)
	if got := w.take(1); got != "" {
		t.Errorf("a link-dead player is sent nothing: %q", got)
	}
}

func TestLinkdeadOnlyInAFight(t *testing.T) { // R102: nothing to hold outside a fight
	w := ldWorld(t, "")
	w.register(1, "alice", "alice")
	w.register(2, "bobby", "bobby")
	w.drop(1)
	w.check("return tostring(next(M.linkdead))", "nil")
	w.expect(2, "alice left")
	w.drop(2)
	if l := w.leaks(); len(l) != 0 {
		t.Errorf("leaks: %v", l)
	}
}

func TestLinkdeadOff(t *testing.T) { // linkdead_seconds = 0 is today's behaviour
	w := ldWorld(t, "linkdead_seconds = 0")
	w.register(1, "alice", "alice")
	w.register(2, "bobby", "bobby")
	w.fight("plain", 1, 2)
	w.drop(1)
	w.check("return tostring(next(M.linkdead))", "nil")
}

func TestLinkdeadNotBeforeTheRecord(t *testing.T) { // an unplaced character has nothing to keep
	w := ldWorld(t, "")
	w.register(1, "alice", "alice")
	w.register(2, "bobby", "bobby")
	w.fight("plain", 1, 2)
	w.ev(`M.players[1].placed = nil return 1`)
	w.drop(1)
	w.check("return tostring(next(M.linkdead))", "nil")
}

func TestLinkdeadQuitInAFight(t *testing.T) { // /quit is a drop: a fight does not end by leaving it
	w := ldWorld(t, "")
	w.register(1, "alice", "alice")
	w.register(2, "bobby", "bobby")
	w.fight("plain", 1, 2)
	w.line(1, "/quit")
	w.check("return tostring(M.linkdead.alice.linkdead)", "true")
}

func TestLinkdeadResume(t *testing.T) { // R102: the same object, a new connection, no "joined"
	w := ldWorld(t, "")
	w.register(1, "alice", "alice")
	w.register(2, "bobby", "bobby")
	w.fight("plain", 1, 2)
	w.ev(`A = M.linkdead and M.players[1] return 1`)
	w.drop(1)
	w.beat(14) // a round passes while it is gone
	w.expect(2, "A fighter has gone quiet.")
	out := w.join(3, "alice", "alice", false)
	if !strings.Contains(out, "Welcome back. Your connection was lost.") {
		t.Errorf("no welcome back: %q", out)
	}
	if got := w.take(2); strings.Contains(got, "joined") || strings.Contains(got, "left") {
		t.Errorf("a return is not a join: %q", got)
	}
	w.check("return tostring(M.players[3] == A) .. tostring(A.linkdead) .. A.id .. tostring(next(M.linkdead))", "truenil3nil")
	w.check("return tostring(E:present(A)) .. tostring(E:has(A))", "truetrue")
	w.take(2)
	w.beat(12) // the next round sees it back
	w.expect(2, "A fighter is back.")
	// a third login takes over from the returned one: one object, one connection
	w.enter(4, "alice", "alice")
	w.check("return tostring(M.players[4] ~= A) .. tostring(M.players[3])", "truenil")
	svc := w.accounts()
	if w.size(svc, "sessions") != 2 || w.size(svc, "online") != 2 {
		t.Errorf("sessions=%d online=%d", w.size(svc, "sessions"), w.size(svc, "online"))
	}
}

func TestLinkdeadTakeoverKeepsNothing(t *testing.T) { // the old connection's late Disconnect destroys its own object
	w := ldWorld(t, "")
	w.register(1, "alice", "alice")
	w.fight("plain", 1)
	w.enter(3, "alice", "alice")
	w.check("return tostring(next(M.linkdead))", "nil")
	w.check("return tostring(M.players[1]) .. tostring(M.players[3] ~= nil)", "niltrue")
}

func TestLinkdeadTimeLimit(t *testing.T) { // not kept forever
	w := ldWorld(t, "")
	w.register(1, "alice", "alice")
	w.register(2, "bobby", "bobby")
	w.fight("long", 1, 2)
	w.drop(1)
	w.take(2)
	w.beat(100)
	w.check("return tostring(M.linkdead.alice ~= nil)", "true")
	delete(w.docs, "player/alice")
	w.beat(24)
	w.check("return tostring(next(M.linkdead))", "nil")
	if w.docs["player/alice"] == "" {
		t.Error("a character let go is saved")
	}
	w.expect(2, "alice left")
	w.drop(2)
	if l := w.leaks(); len(l) != 0 {
		t.Errorf("leaks: %v", l)
	}
}

func TestLinkdeadLimitClamp(t *testing.T) { // a positive limit below 10 counts as 10
	w := ldWorld(t, "linkdead_seconds = 3")
	w.check("return load_object('lode/daemons/settings').get().linkdead_seconds", "10")
}

func TestLinkdeadLetGoWithTheFight(t *testing.T) { // dropped out after three missed rounds: gone at the next heartbeat
	w := ldWorld(t, "")
	w.register(1, "alice", "alice")
	w.register(2, "bobby", "bobby")
	w.fight("plain", 1, 2)
	w.drop(1)
	w.beat(40)
	w.check("return tostring(next(M.linkdead))", "nil")
	w.check("return #E.fighters", "1")
}

func TestLinkdeadShutdownSaves(t *testing.T) {
	w := ldWorld(t, "")
	w.register(1, "alice", "alice")
	w.register(2, "bobby", "bobby")
	w.fight("plain", 1, 2)
	w.drop(1)
	delete(w.docs, "player/alice")
	w.ev(`M:shutdown(0) return 1`)
	if w.docs["player/alice"] == "" {
		t.Error("shutdown saves a kept character")
	}
}

// /pace

func TestPaceCommand(t *testing.T) { // R101, S88
	w := ldWorld(t, "")
	w.register(1, "alice", "alice")
	w.register(2, "bobby", "bobby")
	w.take(1)
	ticks := regexp.MustCompile(`\* tick \d+\n`)
	say := func(line, want string) {
		t.Helper()
		w.line(1, line)
		got := ticks.ReplaceAllString(w.take(1), "")
		if got != want {
			t.Errorf("%q: got %q, want %q", line, got, want)
		}
	}
	say("/pace", "You have no pace.\n")
	say("/pace 8", "Pace set to 8 seconds.\n")
	say("/pace", "Your pace is 8 seconds.\n")
	say("/pace 1", "Pace set to 1 second.\n")
	say("/pace 20", "Pace set to 20 seconds.\n")
	for _, bad := range []string{"21", "-1", "7.5", "abc", "0x10", "8 9"} {
		say("/pace "+bad, "Use /pace, /pace <seconds from 0 to 20> or /pace off.\n")
	}
	say("/pace", "Your pace is 20 seconds.\n") // nothing stored by the bad ones
	say("/pace off", "Pace cleared.\n")
	say("/pace 5", "Pace set to 5 seconds.\n")
	say("/pace 0", "Pace cleared.\n")
	w.fight("plain", 1, 2)
	say("/pace", "You have no pace.\nIn this fight, rounds have no minimum length.\n")
	say("/pace 8", "Pace set to 8 seconds.\nIt takes effect from the next round.\n")
	w.take(2)
	w.beat(6)
	w.expect(2, "Rounds now last at least 8 seconds.")
	w.take(1)
	say("/pace", "Your pace is 8 seconds.\nIn this fight, rounds last at least 8 seconds.\n")
	w.line(2, "/pref pace 1")
	w.take(2)
	say("/pace off", "Pace cleared.\nIt takes effect from the next round.\n")
}

func TestChooseCommand(t *testing.T) { // R22, R68: /choose in and out of a fight
	w := ldWorld(t, "")
	w.register(1, "alice", "alice")
	w.take(1)
	say := func(line, want string) {
		t.Helper()
		w.line(1, line)
		got := regexp.MustCompile(`\* tick \d+\n`).ReplaceAllString(w.take(1), "")
		if got != want {
			t.Errorf("%q: got %q, want %q", line, got, want)
		}
	}
	say("/choose", "Use /choose <action>.\n")
	say("/choose shoot", "You are not in a fight.\n")
	w.fight("plain", 1)
	say("/choose shoot", "You will shoot this round.\n")
	say("/choose hide", "You change your choice. You will hide this round.\n")
}

func TestLeftCommand(t *testing.T) { // R69: /left says it in one sentence, only when asked
	w := ldWorld(t, "")
	w.register(1, "alice", "alice")
	w.take(1)
	ticks := regexp.MustCompile(`\* tick \d+\n`)
	say := func(line, want string) {
		t.Helper()
		w.line(1, line)
		if got := ticks.ReplaceAllString(w.take(1), ""); got != want {
			t.Errorf("%q: got %q, want %q", line, got, want)
		}
	}
	say("/left", "You are not in a fight.\n")
	w.fight("plain", 1)
	say("/left", "About 6 seconds are left in this round.\n")
	w.advance(4 * time.Second)
	say("/left", "About 2 seconds are left in this round.\n")
}
