package luart

import (
	"errors"
	"strings"
	"testing"
	"time"

	lua "github.com/yuin/gopher-lua"

	"github.com/Whealinghold/whealinghold-go/driver/internal/applystats"
	"github.com/Whealinghold/whealinghold-go/driver/internal/vm"
)

// masterWith is a master whose input(id, name) runs the method called name, so a
// test can put Lua in the file and trigger it. extra is more methods.
func masterWith(extra string) string {
	return `local M = {}
function M:create() self.id = 1 end
function M:connect(id) end
function M:disconnect(id) end
function M:heartbeat() end
function M:input(id, line) self.id = id; self[line](self) end
function M:say(...) local t = {} for i = 1, select("#", ...) do t[#t+1] = tostring((select(i, ...))) end send(self.id, table.concat(t, "|") .. ";") end
` + extra + "\nreturn M"
}

func TestSaveAndRestore(t *testing.T) {
	rt, h, _ := newRT(t, map[string]string{"master.lua": masterWith(`
function M:save() save_object("notes/ann", {name = "ann", n = 3, list = {1, 2, 3}, deep = {ok = true}}) end
function M:load() restore_object("notes/ann", self, "got") end
function M:missing() restore_object("notes/zed", self, "got") end
function M:got(key, data, err)
  if data then self:say(key, data.name, data.n, #data.list, data.deep.ok, err)
  else self:say(key, "no data", err) end
end`)}, time.Second)

	for _, cmd := range []string{"save", "load", "missing"} {
		if err := rt.Input(1, cmd); err != nil {
			t.Fatal(cmd, err)
		}
	}
	if got := h.docs["notes/ann"]; got != `{"deep":{"ok":true},"list":[1,2,3],"n":3,"name":"ann"}` {
		t.Fatalf("saved %s", got)
	}
	if h.sent[1] != "" {
		t.Fatalf("restore_object must not call back inside the same apply: %q", h.sent[1])
	}
	if err := h.flush(); err != nil {
		t.Fatal(err)
	}
	if want := "notes/ann|ann|3|3|true|nil;notes/zed|no data|nil;"; h.sent[1] != want {
		t.Fatalf("got %q, want %q", h.sent[1], want)
	}
}

func TestListObjects(t *testing.T) {
	rt, h, _ := newRT(t, map[string]string{"master.lua": masterWith(`
function M:fill() for _, k in ipairs({"item/sword", "item/axe", "room/a"}) do save_object(k, {}) end end
function M:list() list_objects("item/", self, "listed") end
function M:none() list_objects("zzz", self, "listed") end
function M:bad() self:say(pcall(list_objects, "Item", self, "listed")) end
function M:nomethod() self:say(pcall(list_objects, "item/", self, "nope")) end
function M:listed(prefix, keys, err) self:say(prefix, #keys, table.concat(keys, ","), err) end`)}, time.Second)
	for _, cmd := range []string{"fill", "list", "none", "bad", "nomethod"} {
		if err := rt.Input(1, cmd); err != nil {
			t.Fatal(cmd, err)
		}
	}
	if err := h.flush(); err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"item/|2|item/axe,item/sword|nil;", "zzz|0||nil;", "only a-z", `no method "nope"`} {
		if !strings.Contains(h.sent[1], want) {
			t.Errorf("missing %q in %q", want, h.sent[1])
		}
	}
}

// valid_list guards listing as valid_restore guards reading, and the real lib's
// policy hides player names from everything but lode/std/player.lua.
func TestListProtection(t *testing.T) {
	w := newWorld(t, "", map[string]string{"domains/evil.lua": `local E = {}; function E:peek(p) list_objects(p, self, "got") end; function E:got() end; return E`})
	peek := func(prefix string) error {
		return w.rt.guard(func() error {
			class, err := w.rt.load("domains/evil")
			if err != nil {
				return err
			}
			return w.rt.L.CallByParam(lua.P{Fn: w.rt.L.GetField(class, "peek"), Protect: true}, class, lua.LString(prefix))
		})
	}
	for _, p := range []string{"", "p", "player", "player/", "player/a"} {
		if err := peek(p); err == nil || !strings.Contains(err.Error(), "permission denied") {
			t.Errorf("builder listed %q: %v", p, err)
		}
	}
	for _, p := range []string{"item/", "x", "players"} { // cannot match a "player/" key
		if err := peek(p); err != nil {
			t.Errorf("builder could not list %q: %v", p, err)
		}
	}
	w.register(1, "user1", "user1")
	w.take(1)
	w.line(1, "/save mine")
	w.line(1, "/saved")
	if got := w.take(1); !strings.Contains(got, "1 saved under player/: player/user1") {
		t.Fatalf("got %q", got)
	}
}

// run calls a Lua snippet (a method body) and returns what it said.
func run(t *testing.T, files map[string]string, body string) (*recorder, string) {
	t.Helper()
	files["master.lua"] = masterWith(files["master.lua"] + "\nfunction M:t() " + body + " end")
	rt, h, _ := newRT(t, files, time.Second)
	if err := rt.Input(1, "t"); err != nil {
		t.Fatal(err)
	}
	return h, h.sent[1]
}

func TestSaveErrors(t *testing.T) {
	big := `string.rep("x", 1100000)`
	for _, c := range []struct{ name, body, want string }{
		{"bad key", `self:say(pcall(save_object, "Player/Ann", {}))`, "only a-z"},
		{"empty key", `self:say(pcall(save_object, "", {}))`, "false|"},
		{"not a table", `self:say(pcall(save_object, "a/b", "text"))`, "table expected"},
		{"function inside", `self:say(pcall(save_object, "a/b", {f = print or tostring}))`, "cannot encode a function"},
		{"cycle", `local t = {}; t.me = t; self:say(pcall(save_object, "a/b", t))`, "nested too deeply"},
		{"too big", `self:say(pcall(save_object, "a/b", {s = ` + big + `}))`, "too large"},
		{"mixed keys", `self:say(pcall(save_object, "a/b", {1, 2, x = 3}))`, "keys must be strings"},
	} {
		h, got := run(t, map[string]string{}, c.body)
		if !strings.Contains(got, c.want) || strings.HasPrefix(got, "true") {
			t.Errorf("%s: got %q, want it to fail with %q", c.name, got, c.want)
		}
		if len(h.docs) != 0 {
			t.Errorf("%s: something was saved (%d keys)", c.name, len(h.docs))
		}
	}

	// A refusal from the host (queue full, no store) reaches the lib as an error.
	rt, h, _ := newRT(t, map[string]string{"master.lua": masterWith(`function M:t() self:say(pcall(save_object, "a/b", {})) end`)}, time.Second)
	h.saveErr = errors.New("store: queue full, try again later")
	if err := rt.Input(1, "t"); err != nil || !strings.Contains(h.sent[1], "queue full") {
		t.Fatalf("%v %q", err, h.sent[1])
	}
}

func TestRestoreErrors(t *testing.T) {
	rt, h, _ := newRT(t, map[string]string{"master.lua": masterWith(`
function M:nomethod() self:say(pcall(restore_object, "a/b", self, "nope")) end
function M:badkey() self:say(pcall(restore_object, "A", self, "got")) end
function M:corrupt() restore_object("a/bad", self, "got") end
function M:got(key, data, err) self:say(key, data, err) end`)}, time.Second)
	h.docs = map[string]string{"a/bad": "not json"}
	for _, cmd := range []string{"nomethod", "badkey", "corrupt"} {
		if err := rt.Input(1, cmd); err != nil {
			t.Fatal(err)
		}
	}
	if err := h.flush(); err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{`object has no method "nope"`, "only a-z", "a/bad|nil|saved data is not valid JSON"} {
		if !strings.Contains(h.sent[1], want) {
			t.Errorf("missing %q in %q", want, h.sent[1])
		}
	}
}

// The master's valid_* hook decides; the file that called the efun is the
// caller, and lib code cannot change that.
func TestKeyProtection(t *testing.T) {
	files := map[string]string{
		"master.lua": `
function M:valid_save(caller, key)
  self.calls = (self.calls or "") .. caller .. ">" .. key .. ";"
  if key:find("^player/") then return caller == "lode/std/player.lua" end
  return true
end
function M:valid_restore(caller, key)
  return not key:find("^player/") or caller == "lode/std/player.lua"
end
function M:create() self.id = 1; self.p = clone_object("lode/std/player"); self.e = clone_object("domains/evil") end
function M:player() self.p:save("player/ann") end
function M:evil() self:say(pcall(self.e.save, self.e, "player/ann")) end
function M:evilpcall() self:say(pcall(save_object, "player/ann", {admin = true})) end
function M:evilnotes() self:say(pcall(self.e.save, self.e, "notes/ann")) end
function M:evilrestore() self:say(pcall(self.e.restore, self.e, "player/ann")) end
function M:playerrestore() self.p:restore("player/ann") end
function M:got() self:say("got") end
function M:seen() self:say(self.calls) end`,
		"lode/std/player.lua": `local P = {}; function P:save(k) save_object(k, {admin = false}) end; function P:restore(k) restore_object(k, self, "got") end; function P:got() self.got_it = true end; return P`,
		"domains/evil.lua":    `local E = {}; function E:save(k) save_object(k, {admin = true}) end; function E:restore(k) restore_object(k, self, "got") end; function E:got() end; return E`,
	}
	files["master.lua"] = masterWith(files["master.lua"])
	rt, h, _ := newRT(t, files, time.Second)
	say := func(cmd string) string {
		t.Helper()
		before := len(h.sent[1])
		if err := rt.Input(1, cmd); err != nil {
			t.Fatal(cmd, err)
		}
		return h.sent[1][before:]
	}

	if say("player"); h.docs["player/ann"] != `{"admin":false}` {
		t.Fatalf("lode/std/player.lua could not save its own key: %v", h.docs)
	}
	for _, cmd := range []string{"evil", "evilpcall"} {
		if got := say(cmd); !strings.HasPrefix(got, "false|") || !strings.Contains(got, "permission denied") {
			t.Errorf("%s: got %q, want a permission error", cmd, got)
		}
	}
	if h.docs["player/ann"] != `{"admin":false}` {
		t.Fatalf("a builder file overwrote a player: %s", h.docs["player/ann"])
	}
	if got := say("evilnotes"); !strings.HasPrefix(got, "true") || h.docs["notes/ann"] == "" {
		t.Errorf("a key outside the protected prefix should be allowed: %q", got)
	}

	if got := say("evilrestore"); !strings.Contains(got, "permission denied") || len(h.loads) != 0 {
		t.Errorf("evil restore: %q, %d loads queued", got, len(h.loads))
	}
	say("playerrestore")
	if len(h.loads) != 1 {
		t.Errorf("lode/std/player.lua should be allowed to restore, loads=%d", len(h.loads))
	}

	// The hook saw the real file names, including through pcall.
	if got := say("seen"); !strings.Contains(got, "domains/evil.lua>player/ann;") ||
		!strings.Contains(got, "lode/std/player.lua>player/ann;") {
		t.Errorf("hook calls: %q", got)
	}
}

func TestHookFailsClosed(t *testing.T) {
	for _, c := range []struct {
		name, hook string
		saved      bool
	}{
		{"no hook", ``, true},
		{"true", `function M:valid_save() return true end`, true},
		{"false", `function M:valid_save() return false end`, false},
		{"nil", `function M:valid_save() end`, false},
		{"truthy string", `function M:valid_save() return "yes" end`, false},
		{"number", `function M:valid_save() return 1 end`, false},
		{"error", `function M:valid_save() error("boom") end`, false},
		{"saves inside", `function M:valid_save() save_object("x/y", {}) return true end`, false},
		{"loops forever", `function M:valid_save() while true do end end`, false},
	} {
		rt, h, _ := newRT(t, map[string]string{"master.lua": masterWith(c.hook + `
function M:t() self:say(pcall(save_object, "a/b", {})) end`)}, 100*time.Millisecond)
		err := rt.Input(1, "t")
		if _, saved := h.docs["a/b"]; saved != c.saved {
			t.Errorf("%s: saved=%v, want %v (input err %v, said %q)", c.name, saved, c.saved, err, h.sent[1])
		}
		if _, other := h.docs["x/y"]; other {
			t.Errorf("%s: a hook saved something", c.name)
		}
	}
}

// The real lib: its policy keeps builder code away from player files.
func TestRealLibKeyProtection(t *testing.T) {
	w := newWorld(t, "", map[string]string{"domains/evil.lua": `local E = {}; function E:grab(id) save_object("player/user1", {note = "pwned"}) end; return E`})
	w.register(1, "user1", "user1")
	w.take(1)
	w.line(1, "/save mine")
	if w.docs["player/user1"] == "" {
		t.Fatalf("the player could not save: %v", w.docs)
	}
	before := w.docs["player/user1"]

	err := w.rt.guard(func() error {
		class, err := w.rt.load("domains/evil")
		if err != nil {
			return err
		}
		return w.rt.L.CallByParam(lua.P{Fn: w.rt.L.GetField(class, "grab"), Protect: true}, class, lua.LNumber(1))
	})
	if err == nil || !strings.Contains(err.Error(), "permission denied") {
		t.Fatalf("builder code was not refused: %v", err)
	}
	if w.docs["player/user1"] != before {
		t.Fatalf("player file changed: %s", w.docs["player/user1"])
	}

	w.line(1, "/recall")
	if got := w.take(1); !strings.Contains(got, "Your note: mine") {
		t.Fatalf("got %q", got)
	}
}

func TestSaveFailedApply(t *testing.T) {
	rt, h, _ := newRT(t, map[string]string{"master.lua": masterWith(`
function M:save_failed(key, reason) self:say("failed", key, reason) end
function M:go() self.id = 5 end`)}, 0)
	if err := rt.SaveFailed("notes/ann", "timeout"); err != nil {
		t.Fatal(err)
	}
	if err := rt.Input(5, "go"); err != nil { // sets the id save_failed sends to
		t.Fatal(err)
	}
	if err := rt.SaveFailed("notes/bob", "database error"); err != nil {
		t.Fatal(err)
	}
	if got := h.sent[5]; got != "failed|notes/bob|database error;" {
		t.Fatalf("sent %q", got)
	}

	// A master without save_failed() is not an error.
	rt2, _, _ := newRT(t, map[string]string{"master.lua": masterWith("")}, 0)
	if err := rt2.SaveFailed("k", "timeout"); err != nil {
		t.Fatalf("no hook: %v", err)
	}
}

func TestLibErrorApply(t *testing.T) {
	rt, h, _ := newRT(t, map[string]string{"master.lua": masterWith(`
function M:lib_error(file, line, msg, conn) self.id = 5; self:say("err", file, line, msg, conn) end`)}, 0)
	err := errors.New("lode/std/player.lua:12: boom: x")
	if e := rt.LibError(7, err); e != nil {
		t.Fatal(e)
	}
	if got := h.sent[5]; got != "err|lode/std/player.lua|12|boom: x|7;" {
		t.Fatalf("sent %q", got)
	}
	// No position (a timeout): empty file, line 0. A long message is cut.
	h.sent = map[vm.ConnID]string{}
	rt.LibError(0, errors.New(strings.Repeat("a", 5000)))
	if got := h.sent[5]; len(got) > 1100 || !strings.HasPrefix(got, "err||0|aaaa") {
		t.Fatalf("sent %d bytes: %.30q", len(got), got)
	}
	// No hook is not an error; an error inside the hook is returned, not recursed.
	rt2, _, _ := newRT(t, map[string]string{"master.lua": masterWith("")}, 0)
	if e := rt2.LibError(1, err); e != nil {
		t.Fatalf("no hook: %v", e)
	}
	rt3, _, _ := newRT(t, map[string]string{"master.lua": masterWith(`function M:lib_error() error("again") end`)}, 0)
	if e := rt3.LibError(1, err); e == nil || !strings.Contains(e.Error(), "again") {
		t.Fatalf("got %v", e)
	}
}

func TestApplyStats(t *testing.T) {
	st := applystats.New(0)
	dir := t.TempDir()
	write(t, dir, "master.lua", masterWith(""))
	rt, err := New(Config{LibDir: dir, Stats: st}, &recorder{sent: map[vm.ConnID]string{}})
	if err != nil {
		t.Fatal(err)
	}
	defer rt.Close()
	rt.Connect(1)
	rt.Heartbeat()
	rt.Heartbeat()
	got := map[string]int64{}
	for _, e := range st.Snapshot() {
		got[e.Key] = e.Count
	}
	if got["master.lua:heartbeat"] != 2 || got["master.lua:connect"] != 1 {
		t.Fatalf("got %v", got)
	}
}

func TestValidConnectHook(t *testing.T) {
	rt, _, _ := newRT(t, map[string]string{"master.lua": masterWith(`
function M:valid_connect(ip)
  if ip == "10.0.0.1" then return true end
  if ip == "10.0.0.2" then error("boom") end
  if ip == "10.0.0.3" then save_object("x/y", {}) return true end
  if ip == "10.0.0.4" then return 1 end
  return false
end`)}, time.Second)
	for ip, want := range map[string]bool{"10.0.0.1": true, "10.0.0.2": false, "10.0.0.3": false, "10.0.0.4": false, "10.0.0.5": false} {
		got, err := rt.ValidConnect(ip)
		if got != want {
			t.Errorf("ValidConnect(%s) = %v, %v; want %v", ip, got, err, want)
		}
	}
	rt2, _, _ := newRT(t, map[string]string{"master.lua": masterWith("")}, time.Second)
	if ok, err := rt2.ValidConnect("10.0.0.9"); !ok || err != nil {
		t.Errorf("no hook must allow: %v %v", ok, err)
	}
}

func TestSetIdleTimeoutEfun(t *testing.T) {
	rt, h, _ := newRT(t, map[string]string{"master.lua": masterWith(`
function M:a() set_idle_timeout(3, 90) end
function M:b() set_idle_timeout(3, 0) end
function M:c() set_idle_timeout(3, -1) end
function M:d() set_idle_timeout(3, 1e12) end`)}, time.Second)
	if err := rt.Input(1, "a"); err != nil || h.idle[3] != 90*time.Second {
		t.Errorf("a: %v %v", err, h.idle)
	}
	if err := rt.Input(1, "b"); err != nil || h.idle[3] != 0 {
		t.Errorf("b: %v %v", err, h.idle)
	}
	for _, c := range []string{"c", "d"} {
		if rt.Input(1, c) == nil {
			t.Errorf("%s: bad seconds accepted", c)
		}
	}
}

func TestShutdownEfunAndApply(t *testing.T) {
	rt, h, _ := newRT(t, map[string]string{"master.lua": masterWith(`
function M:valid_shutdown(caller) return caller == "master.lua" end
function M:shutdown(n) self:say("left " .. n) end
function M:a() shutdown(30) end
function M:b() shutdown(-1) end
function M:c() shutdown(7200) end`)}, time.Second)
	if err := rt.Input(1, "a"); err != nil || len(h.stopped) != 1 || h.stopped[0] != 30*time.Second {
		t.Errorf("a: %v %v", err, h.stopped)
	}
	for _, c := range []string{"b", "c"} {
		if rt.Input(1, c) == nil {
			t.Errorf("%s: bad seconds accepted", c)
		}
	}
	if err := rt.Shutdown(5); err != nil {
		t.Error(err)
	}

	// No hook, or a hook that says no, means no: the efun is closed by default.
	for name, hook := range map[string]string{"no hook": "", "false": "function M:valid_shutdown() return false end"} {
		rt, h, _ := newRT(t, map[string]string{"master.lua": masterWith(hook + "\nfunction M:a() shutdown(1) end")}, time.Second)
		if rt.Input(1, "a") == nil || len(h.stopped) != 0 {
			t.Errorf("%s: shutdown was allowed", name)
		}
	}
}

// A shutdown apply that never returns is cut off by the time limit like any other apply,
// and the runtime still answers afterwards, so the countdown can go on.
func TestShutdownApplyThatHangsIsStopped(t *testing.T) {
	rt, _, _ := newRT(t, map[string]string{"master.lua": masterWith(`
function M:shutdown(n) while true do end end
function M:a() end`)}, 200*time.Millisecond)
	start := time.Now()
	if err := rt.Shutdown(5); err == nil {
		t.Error("a hanging shutdown apply returned no error")
	}
	if d := time.Since(start); d > 5*time.Second {
		t.Errorf("shutdown apply ran %v", d)
	}
	if err := rt.Input(1, "a"); err != nil {
		t.Errorf("runtime unusable after the abort: %v", err)
	}
}
