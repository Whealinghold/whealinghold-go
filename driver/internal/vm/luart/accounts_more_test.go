package luart

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	lua "github.com/yuin/gopher-lua"

	"github.com/Whealinghold/whealinghold-go/driver/internal/secret"
	"github.com/Whealinghold/whealinghold-go/driver/internal/vm"
)

// Tests for what the random laws cannot reach: timers, races between a login and
// an admin reset, hash upgrades, table sweeping, a full work pool, overrides and
// the real argon2 cost. They use the world in accounts_lib_test.go.

var errBusy = errors.New("busy")

// svc calls a method of the accounts service from the test.
func (w *world) svc(method string, args ...lua.LValue) lua.LValue {
	w.t.Helper()
	s := w.accounts()
	err := w.rt.L.CallByParam(lua.P{Fn: w.rt.L.GetField(s, method), NRet: 1, Protect: true}, append([]lua.LValue{s}, args...)...)
	if err != nil {
		w.t.Fatal(err)
	}
	v := w.rt.L.Get(-1)
	w.rt.L.Pop(1)
	return v
}

// (1) A client left at a prompt is kicked once, and nothing of it stays behind.
func TestMoreLoginTimeoutAtPasswordPrompt(t *testing.T) {
	w := newWorld(t, "", nil)
	w.connect(1)
	w.line(1, "alice") // now at the password prompt
	w.connect(2)
	w.line(2, "new")
	w.line(2, "carol") // holds the name "carol", at the new-password prompt
	w.advance(119 * time.Second)
	if len(w.kicked[1])+len(w.kicked[2]) != 0 {
		t.Fatalf("kicked early: %q %q", w.kicked[1], w.kicked[2])
	}
	w.advance(2 * time.Second)
	for _, id := range []vm.ConnID{1, 2} {
		if len(w.kicked[id]) != 1 || !strings.Contains(w.kicked[id][0], "timed out") {
			t.Errorf("conn %d kicked: %q", id, w.kicked[id])
		}
	}
	w.advance(10000 * time.Second)
	if len(w.kicked[1]) != 1 || len(w.kicked[2]) != 1 {
		t.Errorf("kicked more than once: %q %q", w.kicked[1], w.kicked[2])
	}
	if l := w.leaks(); len(l) != 0 {
		t.Errorf("leaks: %v", l)
	}
	// the held name is free again
	w.register(3, "carol", "carol")
}

// (2) The password check of a login that began before an admin reset must not
// succeed, even when its read of the account was stale (the reset's kick cannot
// see a login that had not yet read the account).
func TestMoreResetLandsDuringLoginWithStaleRead(t *testing.T) {
	w := resetWorld(t, resetCfg)
	key, _ := w.account("vic")
	old := w.docs[key]

	w.connect(5)
	w.line(5, "vic")
	w.passNoPump(5, pw) // the lookup of the account is queued
	held := w.jobs
	w.jobs = nil
	w.take(5)

	w.line(1, "/reset vic")
	m := tempRE.FindStringSubmatch(w.take(1))
	if m == nil {
		t.Fatal("no temporary password")
	}
	fresh := w.docs[key]
	w.docs[key] = old // the lookup read the account before the reset wrote it
	w.jobs = held
	w.pump()
	w.docs[key] = fresh
	w.advance(11 * time.Second)
	got := w.take(5)
	if strings.Contains(got, "Your characters") || strings.Contains(got, "Account created") || !strings.Contains(got, "Login failed") {
		t.Errorf("the old password got through a reset: %q", got)
	}
	// the new flow: the temporary password works and forces a change
	w.connect(6)
	w.line(6, "vic")
	w.pass(6, m[1])
	w.expect(6, "reset your password")
}

// (2b) The same race while a logged-in client confirms an elevated character.
func TestMoreResetLandsDuringElevatedConfirmation(t *testing.T) {
	w := resetWorld(t, resetCfg+`elevated_roles = { "wizard" },`)
	w.drop(4)
	w.setRole("vic", "vic", "wizard")
	w.connect(6)
	w.line(6, "vic")
	w.pass(6, pw)
	w.line(6, "vic") // asks the password again
	w.passNoPump(6, pw)
	held := w.jobs
	w.jobs = nil
	w.take(6)
	w.line(1, "/reset vic")
	w.expect(1, "Password reset")
	w.jobs = held
	w.pump()
	w.advance(11 * time.Second)
	if got := w.take(6); strings.Contains(got, "you are vic") {
		t.Errorf("elevated character played after a reset: %q", got)
	}
	if w.size(w.accounts(), "sessions") != 2 { // root and wizz only
		t.Errorf("sessions: %d", w.size(w.accounts(), "sessions"))
	}
}

// (3) A stored hash with weaker parameters is upgraded by a good login only.
func TestMoreRehashOnLogin(t *testing.T) {
	w := newWorld(t, "", nil)
	w.register(1, "alice", "alice")
	w.drop(1)
	key, a := w.account("alice")
	if !strings.Contains(a.Hash, "m=64,t=1,p=1") {
		t.Fatalf("setup hash %q", a.Hash)
	}
	w.rt.argon2 = secret.Params{Memory: 128, Time: 2, Threads: 1} // the author raised the cost

	w.connect(2)
	w.line(2, "alice")
	w.pass(2, "wrong password")
	w.advance(11 * time.Second)
	if _, now := w.account("alice"); now.Hash != a.Hash {
		t.Fatalf("a wrong password changed the hash: %q", now.Hash)
	}

	w.line(2, "alice")
	w.pass(2, pw)
	w.expect(2, "Your characters")
	_, up := w.account("alice")
	if up.Hash == a.Hash || !strings.Contains(up.Hash, "m=128,t=2,p=1") {
		t.Errorf("hash not upgraded: %q", up.Hash)
	}
	w.drop(2)

	// the upgraded hash works, and a second login does not write again
	saved := w.docs[key]
	w.connect(3)
	w.line(3, "alice")
	w.pass(3, pw)
	w.expect(3, "Your characters")
	if w.docs[key] != saved {
		t.Error("a login with current parameters rewrote the record")
	}
	w.drop(3)
	if l := w.leaks(); len(l) != 0 {
		t.Errorf("leaks: %v", l)
	}
}

// (4) The throttle table is swept above 2000 entries, and sweeping only drops
// entries that are old and no longer locked.
func TestMoreThrottleSweepKeepsLockedEntries(t *testing.T) {
	w := newWorld(t, "", nil)
	fail := func(name, addr string) { w.svc("fail", lua.LString(name), lua.LString(addr)) }
	locked := func(name string) float64 {
		return float64(w.svc("locked", lua.LString(name), lua.LString("other")).(lua.LNumber))
	}
	names := func() int { return w.size(w.rt.L.GetField(w.accounts(), "throttle").(*lua.LTable), "names") }
	peers := func() int { return w.size(w.rt.L.GetField(w.accounts(), "throttle").(*lua.LTable), "peers") }
	wave := func(prefix string, n int) {
		for i := range n {
			fail(prefix+string(rune('a'+i%26))+string(rune('a'+i/26%26))+string(rune('a'+i/676)), "10.0."+prefix+string(rune('a'+i%26))+string(rune('a'+i/26%26))+string(rune('a'+i/676)))
		}
	}

	for range 5 {
		fail("victim", "v-addr")
	}
	if locked("victim") <= 0 {
		t.Fatal("victim is not locked")
	}
	wave("w1", 1200) // all fresh: nothing may be dropped, however big the table gets
	if names() != 1201 || locked("victim") <= 0 {
		t.Fatalf("fresh entries dropped: names %d", names())
	}

	w.advance(100 * time.Second)
	wave("w2", 50) // a sweep runs now (size > 2000) and finds nothing old
	if names() != 1251 || locked("victim") <= 0 {
		t.Fatalf("a sweep dropped fresh entries: names %d", names())
	}

	w.advance(250 * time.Second) // w1 is old now, w2 is not; victim's lock (300 s) has ended
	for range 5 {
		fail("victim", "v-addr") // locked again, from now
	}
	if n := names(); n > 200 || peers() > 200 {
		t.Errorf("old entries survive the sweep: names %d, peers %d", n, peers())
	}
	if locked("victim") <= 0 {
		t.Fatal("victim lost its lock")
	}

	// 299 s on, fill the table again so it is swept: w2 goes, the lock must stay
	w.advance(299 * time.Second)
	wave("w3", 1100)
	if locked("victim") <= 0 {
		t.Errorf("a sweep dropped an entry that is still locked")
	}
	if names() > 1100+10 {
		t.Errorf("sweep left %d names", names())
	}
	// the table size stays bounded when time passes between bursts
	for r := range 4 {
		w.advance(400 * time.Second)
		wave("w4", 900)
		if n := names() + peers(); n > 2*900+2 { // this wave only: the one before was swept
			t.Fatalf("round %d: %d entries", r, n)
		}
	}
	if locked("victim") != 0 {
		t.Error("an old lock survives")
	}
}

// (5) A full work pool gives a clear message, keeps nothing, and the client retries.
func TestMoreBusyPoolOnLoginAndRegistration(t *testing.T) {
	w := newWorld(t, "", nil)
	w.register(1, "alice", "alice")
	w.drop(1)

	w.connect(2)
	w.line(2, "alice")
	w.workErr = errBusy
	for range 8 { // busy never counts as a failed password
		w.pass(2, pw)
		if got := w.take(2); !strings.Contains(got, "The server is busy. Try again in a moment.") || !strings.Contains(got, "'quit':") {
			t.Fatalf("busy reply: %q", got)
		}
		w.line(2, "alice")
	}
	w.workErr = nil
	w.pass(2, pw)
	w.expect(2, "Your characters")
	w.drop(2)

	// registration: busy at the hash, then retry
	w.connect(3)
	w.line(3, "new")
	w.line(3, "dave")
	w.pass(3, pw)
	w.workErr = errBusy
	w.pass(3, pw)
	w.expect(3, "busy")
	w.workErr = nil
	w.pass(3, pw)
	w.pass(3, pw)
	w.expect(3, "Account created")
	w.drop(3)

	// busy, then the client goes away: nothing is left, and the name is free
	w.connect(4)
	w.line(4, "new")
	w.line(4, "erin")
	w.pass(4, pw)
	w.workErr = errBusy
	w.pass(4, pw)
	w.drop(4)
	w.workErr = nil
	if l := w.leaks(); len(l) != 0 {
		t.Errorf("leaks: %v", l)
	}
	w.register(5, "erin", "erin")
}

// (6) A subclass of lode/daemons/login overrides the documented hooks; the accounts
// service overrides the name checks. Exactly as doc/lib/accounts.md says.
func TestMoreLoginTraitOverrides(t *testing.T) {
	login := `local traits = load_object("lode/std/traits")
local Mine = {}
function Mine:greeting() self:say("Welcome to Mine.\n") end
function Mine:say(text) pcall(send, self.id, (text:gsub("\n", "<eol>\n"))) end
function Mine:check_password_text(p) if p:lower():find("password") then return "Pick something less obvious." end end
traits.uses(Mine, load_object("lode/daemons/login"))
return Mine
`
	dir := t.TempDir()
	if err := os.CopyFS(dir, os.DirFS("../../../../lib")); err != nil {
		t.Fatal(err)
	}
	write(t, dir, "lode/defaults/accounts.lua", "return {}")
	write(t, dir, "mud/login.lua", login)
	master := filepath.Join(dir, "lode", "master.lua")
	src, err := os.ReadFile(master)
	if err != nil {
		t.Fatal(err)
	}
	patched := strings.Replace(string(src), "self.accounts.master = self\n", `self.accounts.master = self
  self.accounts.login_path = "mud/login"
  local base_login, base_char = self.accounts.check_login_name, self.accounts.check_char_name
  self.accounts.check_login_name = function(s, n) if n:find("^ban") then return "No ban names." end return base_login(s, n) end
  self.accounts.check_char_name = function(s, n) if n:find("^orc") then return "No orcs." end return base_char(s, n) end
`, 1)
	if patched == string(src) {
		t.Fatal("master.lua changed shape; update the test")
	}
	if err := os.WriteFile(master, []byte(patched), 0o644); err != nil {
		t.Fatal(err)
	}
	w2 := newWorldIn(t, dir)

	w2.connect(1)
	if got := w2.take(1); !strings.Contains(got, "Welcome to Mine.<eol>") || strings.Contains(got, "{green}Welcome") {
		t.Fatalf("greeting/say not overridden: %q", got)
	}
	w2.line(1, "new")
	w2.line(1, "banner")
	w2.expect(1, "No ban names.")
	w2.line(1, "carol")
	w2.pass(1, "my Password 1234")
	w2.expect(1, "Pick something less obvious.")
	w2.pass(1, pw)
	w2.pass(1, pw)
	w2.expect(1, "Account created")
	w2.line(1, "orcish")
	w2.expect(1, "No orcs.")
	w2.line(1, "bob")
	w2.expect(1, "you are bob")
}

// newWorldIn is newWorld for a lib directory that is already set up.
func newWorldIn(t *testing.T, dir string) *world {
	t.Helper()
	w := &world{
		t: t, dir: dir, now: fixedNow, docs: map[string]string{}, sent: map[vm.ConnID]string{},
		secrets: map[vm.ConnID]*secretWait{}, prompts: map[vm.ConnID][]string{},
		kicked: map[vm.ConnID][]string{}, open: map[vm.ConnID]bool{},
	}
	rt, err := New(Config{LibDir: dir, Master: "game/master", Argon2: cheap, Now: func() time.Time { return w.now }}, w)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { rt.Close() })
	w.rt = rt
	w.pump()
	return w
}

// (7) Without "local" among the providers nobody can log in or register.
func TestMoreNoLocalProvider(t *testing.T) {
	for _, cfg := range []string{`providers = { "ldap" }`, `providers = {}`} {
		w := newWorld(t, cfg, nil)
		base := w.works // the start-up dummy hash
		for id, line := range map[vm.ConnID]string{1: "alice", 2: "new"} {
			w.connect(id)
			w.line(id, line)
			if len(w.kicked[id]) != 1 || !strings.Contains(w.kicked[id][0], "No login method is available") {
				t.Errorf("%s / %q: kicked %q", cfg, line, w.kicked[id])
			}
			if w.works != base || w.secrets[id] != nil || len(w.prompts[id]) != 0 {
				t.Errorf("%s / %q: a password was asked for or checked", cfg, line)
			}
		}
		delete(w.docs, "time/clocks") // the clocks write their own first record at boot
		if len(w.docs) != 0 {
			t.Errorf("%s: wrote %v", cfg, w.docs)
		}
		if l := w.leaks(); len(l) != 0 {
			t.Errorf("%s: leaks %v", cfg, l)
		}
	}
}

// (8) With the default (real) argon2 parameters.
func TestMoreRealArgon2Defaults(t *testing.T) {
	if testing.Short() {
		t.Skip("real argon2 cost")
	}
	w := newWorld(t, "", nil)
	w.rt.argon2 = secret.Params{} // zero value: the driver default
	start := time.Now()
	w.register(1, "alice", "alice")
	w.drop(1)
	w.enter(2, "alice", "alice")
	if d := time.Since(start); d > 10*time.Second {
		t.Errorf("register and login took %v", d)
	}
	_, a := w.account("alice")
	want := "$argon2id$v=19$m=19456,t=2,p=1$"
	if !strings.HasPrefix(a.Hash, want) {
		t.Errorf("hash %q does not carry the default parameters %q", a.Hash, want)
	}
	// a wrong password is refused with the real cost too
	w.drop(2)
	w.connect(3)
	w.line(3, "alice")
	w.pass(3, "wrong password")
	w.advance(11 * time.Second)
	w.expect(3, "Login failed")
}
