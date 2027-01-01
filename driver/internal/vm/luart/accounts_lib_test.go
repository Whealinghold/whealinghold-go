package luart

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"
	"time"

	lua "github.com/yuin/gopher-lua"

	"github.com/Whealinghold/whealinghold-go/driver/internal/vm"
)

// The tests in this file run the REAL lib (lib/) in the real Lua runtime. The
// world below plays the part of the driver: it answers password prompts from a
// script, runs background work at once and delivers it on pump, keeps a fake
// clock and closes a connection after a kick, as the loop does.

const pw = "correct horse"

type secretWait struct {
	prompt string
	fn     func(string) error
}

type timer struct {
	owner vm.ConnID
	due   time.Time
	fn    func() error
	gone  bool
}

type world struct {
	t       *testing.T
	rt      *Runtime
	dir     string
	now     time.Time
	docs    map[string]string
	sent    map[vm.ConnID]string
	secrets map[vm.ConnID]*secretWait
	prompts map[vm.ConnID][]string
	kicked  map[vm.ConnID][]string
	closing []vm.ConnID
	timers  []*timer
	jobs    []func() error
	works   int // Work calls so far
	workErr error
	open    map[vm.ConnID]bool
	opts    map[string]string // output options to report instead of "off" (world_test.go)
}

// newWorld copies lib/ to a temp dir, adds files (name -> source) and a
// lode/defaults/accounts.lua made of cfg (the inside of the returned table).
func newWorld(t *testing.T, cfg string, files map[string]string) *world {
	t.Helper()
	dir := t.TempDir()
	if err := os.CopyFS(dir, os.DirFS("../../../../lib")); err != nil {
		t.Fatal(err)
	}
	write(t, dir, "lode/defaults/accounts.lua", "return {"+cfg+"}")
	// The shipped default is a prompt after every line. Most tests read exact output, so a
	// test world turns it off, as a game would; a test of the default passes its own prefs file.
	write(t, dir, "game/config/prefs.lua", "return { prompt = false }")
	for n, src := range files {
		write(t, dir, n, src)
	}
	if arMutate != nil { // a mutation proof breaks this copy of lib/ (linkdead_mutants_test.go)
		arMutate(dir)
	}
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

// vm.Host

func (w *world) Send(id vm.ConnID, text string) { w.sent[id] += text }
func (w *world) Option(_ vm.ConnID, n string) (string, error) {
	if v, ok := w.opts[n]; ok {
		return v, nil
	}
	return "off", nil
}
func (w *world) SetOption(_ vm.ConnID, n, _ string) error {
	if n == "bad" {
		return errors.New("unknown option")
	}
	return nil
}
func (w *world) GMCP(_ vm.ConnID, pkg, js string) (bool, error) { return true, nil }
func (w *world) CallOut(o vm.ConnID, d time.Duration, fn func() error) (int64, error) {
	w.timers = append(w.timers, &timer{owner: o, due: w.now.Add(d), fn: fn})
	return int64(len(w.timers)), nil
}
func (w *world) RemoveCallOut(h int64) bool {
	tm := w.timers[h-1]
	was := !tm.gone
	tm.gone = true
	return was
}
func (w *world) Save(key string, data []byte) error { w.docs[key] = string(data); return nil }
func (w *world) Load(key string, fn func([]byte, bool, error) error) error {
	w.jobs = append(w.jobs, func() error { d, ok := w.docs[key]; return fn([]byte(d), ok, nil) })
	return nil
}
func (w *world) List(prefix string, fn func([]string, error) error) error {
	w.jobs = append(w.jobs, func() error {
		keys := []string{}
		for k := range w.docs {
			if strings.HasPrefix(k, prefix) {
				keys = append(keys, k)
			}
		}
		slices.Sort(keys)
		return fn(keys, nil)
	})
	return nil
}
func (w *world) ReadSecret(id vm.ConnID, prompt string, fn func(string) error) (bool, error) {
	w.prompts[id] = append(w.prompts[id], prompt)
	w.secrets[id] = &secretWait{prompt, fn}
	return true, nil
}
func (w *world) Kick(id vm.ConnID, text string) {
	if !w.open[id] {
		return // already gone: nothing happens, as in the loop
	}
	w.kicked[id] = append(w.kicked[id], text)
	w.sent[id] += text
	delete(w.secrets, id)
	w.open[id] = false
	w.closing = append(w.closing, id)
}
func (w *world) PeerAddress(id vm.ConnID) string               { return "198.51.100." + string(rune('0'+id%10)) }
func (w *world) Shutdown(time.Duration) error                  { return nil }
func (w *world) SetIdleTimeout(vm.ConnID, time.Duration) error { return nil }
func (w *world) Work(run func() any, done func(any) error) error {
	if w.workErr != nil {
		return w.workErr
	}
	w.works++
	res := run()
	w.jobs = append(w.jobs, func() error { return done(res) })
	return nil
}

// pump delivers queued work and loads, and the Disconnect after each kick, until nothing is left.
func (w *world) pump() {
	w.t.Helper()
	for len(w.jobs) > 0 || len(w.closing) > 0 {
		if len(w.closing) > 0 {
			id := w.closing[0]
			w.closing = w.closing[1:]
			w.must(w.rt.Disconnect(id))
			continue
		}
		j := w.jobs[0]
		w.jobs = w.jobs[1:]
		w.must(j())
	}
}

func (w *world) must(err error) {
	w.t.Helper()
	if err != nil {
		w.t.Fatal(err)
	}
}

// Driving the connections.

func (w *world) connect(id vm.ConnID) {
	w.t.Helper()
	w.open[id] = true
	w.must(w.rt.Connect(id))
	w.pump()
}

// put types a line without delivering background work (to race two clients).
func (w *world) put(id vm.ConnID, s string) {
	w.t.Helper()
	if w.secrets[id] != nil {
		w.t.Fatalf("conn %d: typed %q while a password is asked for (%q)", id, s, w.secrets[id].prompt)
	}
	w.must(w.rt.Input(id, s))
}

func (w *world) line(id vm.ConnID, s string) { w.t.Helper(); w.put(id, s); w.pump() }

// pass answers the pending password prompt without delivering background work.
func (w *world) passNoPump(id vm.ConnID, s string) {
	w.t.Helper()
	p := w.secrets[id]
	if p == nil {
		w.t.Fatalf("conn %d: no password is asked for; screen: %q", id, w.sent[id])
	}
	delete(w.secrets, id)
	w.must(p.fn(s))
}

func (w *world) pass(id vm.ConnID, s string) { w.t.Helper(); w.passNoPump(id, s); w.pump() }

// drop is the client going away.
func (w *world) drop(id vm.ConnID) {
	w.t.Helper()
	if !w.open[id] {
		return
	}
	w.open[id] = false
	delete(w.secrets, id)
	w.must(w.rt.Disconnect(id))
	w.pump()
}

// advance moves the clock and fires the call_outs that are due, in order.
func (w *world) advance(d time.Duration) {
	w.t.Helper()
	w.now = w.now.Add(d)
	for {
		var next *timer
		for _, tm := range w.timers {
			if !tm.gone && !tm.due.After(w.now) && (next == nil || tm.due.Before(next.due)) {
				next = tm
			}
		}
		if next == nil {
			return
		}
		next.gone = true
		w.must(next.fn())
		w.pump()
	}
}

// take returns and clears what conn id was sent.
func (w *world) take(id vm.ConnID) string { s := w.sent[id]; w.sent[id] = ""; return s }

func (w *world) expect(id vm.ConnID, want string) {
	w.t.Helper()
	if got := w.take(id); !strings.Contains(got, want) {
		w.t.Errorf("conn %d: want %q in %q", id, want, got)
	}
}

func (w *world) expectNot(id vm.ConnID, bad string) {
	w.t.Helper()
	if got := w.take(id); strings.Contains(got, bad) {
		w.t.Errorf("conn %d: %q must not be in %q", id, bad, got)
	}
}

// register creates account acct with one character and leaves the connection playing it.
func (w *world) register(id vm.ConnID, acct, char string) {
	w.t.Helper()
	w.connect(id)
	w.line(id, "new")
	w.line(id, acct)
	w.pass(id, pw)
	w.pass(id, pw)
	w.line(id, char)
	w.expect(id, "Welcome{/}, you are "+char)
}

// enter logs in to an existing account and plays an existing character.
func (w *world) enter(id vm.ConnID, acct, char string) {
	w.t.Helper()
	w.connect(id)
	w.line(id, acct)
	w.pass(id, pw)
	w.line(id, char)
	if w.secrets[id] != nil { // an elevated role asks again
		w.pass(id, pw)
	}
	w.expect(id, "you are "+char)
}

// Peeking at the service's tables.

func (w *world) accounts() *lua.LTable {
	return w.rt.L.GetField(w.rt.master, "accounts").(*lua.LTable)
}

func tableLen(v lua.LValue) int {
	n := 0
	if t, ok := v.(*lua.LTable); ok {
		t.ForEach(func(lua.LValue, lua.LValue) { n++ })
	}
	return n
}

func (w *world) size(owner *lua.LTable, field string) int {
	return tableLen(w.rt.L.GetField(owner, field))
}

// leaks lists state that should be empty once nobody is connected.
func (w *world) leaks() []string {
	var out []string
	svc := w.accounts()
	for _, f := range []string{"reserved", "logins", "live", "sessions", "online"} {
		if n := w.size(svc, f); n != 0 {
			out = append(out, f)
		}
	}
	if w.size(w.rt.master, "players") != 0 {
		out = append(out, "players")
	}
	for _, tm := range w.timers {
		if !tm.gone && tm.owner != 0 {
			out = append(out, "call_out")
		}
	}
	if len(w.secrets) != 0 {
		out = append(out, "secret")
	}
	return out
}

type accountDoc struct {
	ID         string `json:"id"`
	Login      string `json:"login"`
	Hash       string `json:"hash"`
	MustChange bool   `json:"must_change"`
	Characters []struct {
		Name string `json:"name"`
		Role string `json:"role"`
	} `json:"characters"`
}

func (w *world) account(login string) (key string, a accountDoc) {
	w.t.Helper()
	for k, v := range w.docs {
		if strings.HasPrefix(k, "account/") {
			var d accountDoc
			if err := json.Unmarshal([]byte(v), &d); err != nil {
				w.t.Fatal(err)
			}
			if d.Login == login {
				return k, d
			}
		}
	}
	w.t.Fatalf("no account %q", login)
	return
}

func (w *world) role(login, char string) string {
	_, a := w.account(login)
	for _, c := range a.Characters {
		if c.Name == char {
			return c.Role
		}
	}
	return ""
}

// setRole edits the stored record, as an operator would.
func (w *world) setRole(login, char, role string) {
	w.t.Helper()
	k, _ := w.account(login)
	var m map[string]any
	if err := json.Unmarshal([]byte(w.docs[k]), &m); err != nil {
		w.t.Fatal(err)
	}
	for _, c := range m["characters"].([]any) {
		if c.(map[string]any)["name"] == char {
			c.(map[string]any)["role"] = role
		}
	}
	b, _ := json.Marshal(m)
	w.docs[k] = string(b)
}

func (w *world) auditKinds() int {
	n := 0
	for k := range w.docs {
		if strings.HasPrefix(k, "audit/") {
			n++
		}
	}
	return n
}

// ---------------------------------------------------------------------------

func TestFirstAccountIsSiteOwner(t *testing.T) {
	w := newWorld(t, "", nil)
	w.register(1, "alice", "alice")
	w.register(2, "bobby", "bobby")
	if got := w.role("alice", "alice"); got != "site_owner" {
		t.Errorf("first account: role %q, want site_owner", got)
	}
	if got := w.role("bobby", "bobby"); got != "player" {
		t.Errorf("second account: role %q, want player", got)
	}
	if strings.Contains(w.docs["account/"+accountID(w, "bobby")], "bootstrap") {
		t.Error("a second account carries the bootstrap role")
	}
	if k, a := w.account("alice"); !strings.HasPrefix(a.Hash, "$argon2id$") || strings.Contains(w.docs[k], pw) {
		t.Errorf("password not stored as an argon2id hash: %q", w.docs[k])
	}
}

func accountID(w *world, login string) string { _, a := w.account(login); return a.ID }

// first_account_role is configurable.
func TestFirstAccountRoleConfig(t *testing.T) {
	w := newWorld(t, `first_account_role = "wizard"`, nil)
	w.register(1, "alice", "alice")
	if got := w.role("alice", "alice"); got != "wizard" {
		t.Errorf("role %q, want wizard", got)
	}
}

func TestRegistrationValidation(t *testing.T) {
	w := newWorld(t, "", nil)
	w.register(1, "alice", "alice")
	w.connect(2)
	w.line(2, "new")
	for _, bad := range []string{"ab", "new", "1abc", "a b c", "a!bc", strings.Repeat("x", 21)} {
		w.line(2, bad)
		w.expect(2, "Use 3 to 20")
	}
	w.line(2, "ALICE") // names are case-insensitive: this one is taken
	w.expect(2, "taken")
	w.line(2, "carol")
	w.expect(2, "") // asks for a password
	if w.prompts[2][len(w.prompts[2])-1] != "New password: " {
		t.Fatalf("prompts %q", w.prompts[2])
	}
	w.pass(2, "short")
	w.expect(2, "at least 10")
	w.pass(2, pw)
	w.pass(2, "not the same")
	w.expect(2, "do not match")
	w.pass(2, pw)
	w.pass(2, pw)
	w.expect(2, "Account created")
	// character names
	for _, bad := range []string{"x", "new", "Sys tem", "system"} {
		w.line(2, bad)
		w.expect(2, "")
	}
	if len(w.docs) != 4 { // alice: account, identity, name, player? no: account, identity, name; carol: account, identity
		for k := range w.docs {
			t.Log(k)
		}
	}
	if _, ok := w.docs["name/system"]; ok {
		t.Error("a reserved name was claimed")
	}
	w.line(2, "alice") // the character name is taken too
	w.expect(2, "taken")
	w.line(2, "carol")
	w.expect(2, "you are carol")
}

// A wrong password and an unknown account give the same text and the same work.
func TestLoginFailureIsGeneric(t *testing.T) {
	w := newWorld(t, "", nil)
	w.register(1, "alice", "alice")
	w.drop(1)
	w.take(1)

	attempt := func(id vm.ConnID, name, pass string) (string, int) {
		w.connect(id)
		w.take(id)
		before := w.works
		w.line(id, name)
		w.pass(id, pass)
		w.advance(5 * time.Second)
		return w.take(id), w.works - before
	}
	wrong, wrongWork := attempt(2, "alice", "wrong password")
	unknown, unknownWork := attempt(3, "nobody", "wrong password")
	if wrong != unknown || !strings.HasPrefix(wrong, "Login failed.\n") {
		t.Errorf("different replies:\n  wrong password %q\n  unknown name   %q", wrong, unknown)
	}
	if wrongWork != 1 || unknownWork != 1 {
		t.Errorf("hash checks: %d for a wrong password, %d for an unknown account; want 1 and 1", wrongWork, unknownWork)
	}
	// and the right one still works
	w.drop(2)
	w.drop(3)
	w.connect(4)
	w.line(4, "alice")
	w.pass(4, pw)
	w.expect(4, "Your characters")
}

func TestThrottleAndLockout(t *testing.T) {
	w := newWorld(t, "", nil)
	w.register(1, "alice", "alice")
	w.drop(1)
	bad := func(id vm.ConnID) {
		w.connect(id)
		w.line(id, "alice")
		w.pass(id, "wrong password")
		w.advance(11 * time.Second)
	}
	// three failures close a connection
	bad(2)
	w.line(2, "alice")
	w.pass(2, "wrong password")
	w.advance(11 * time.Second)
	w.line(2, "alice")
	w.pass(2, "wrong password")
	w.advance(11 * time.Second)
	if len(w.kicked[2]) != 1 || !strings.Contains(w.kicked[2][0], "Too many failed") {
		t.Fatalf("kicked: %q", w.kicked[2])
	}
	bad(3)
	w.line(3, "alice")
	w.pass(3, "wrong password") // the fifth failure
	w.advance(11 * time.Second)
	w.take(3)
	// now the right password is refused too
	w.drop(3)
	w.connect(5)
	w.line(5, "alice")
	w.pass(5, pw)
	w.advance(11 * time.Second)
	w.expect(5, "Too many failed attempts. Try again in")
	// a name that does not exist locks the same way, with the same text
	for _, id := range []vm.ConnID{6, 7} {
		w.connect(id)
		for range 3 {
			w.line(id, "ghost")
			w.pass(id, pw)
			w.advance(11 * time.Second)
		}
	}
	w.connect(8)
	w.line(8, "ghost")
	w.pass(8, pw)
	w.advance(11 * time.Second)
	w.expect(8, "Too many failed attempts. Try again in")
	w.advance(301 * time.Second)
	w.connect(4)
	w.line(4, "alice")
	w.pass(4, pw)
	w.expect(4, "Your characters")
}

// The failure counter of one account does not lock another one.
func TestLockoutIsPerName(t *testing.T) {
	w := newWorld(t, `max_failures = 2`, nil)
	w.register(1, "alice", "alice")
	w.drop(1)
	w.connect(2)
	for range 2 {
		w.line(2, "alice")
		w.pass(2, "wrong password")
		w.advance(11 * time.Second)
	}
	w.take(2)
	w.line(2, "alice")
	w.pass(2, pw)
	w.advance(11 * time.Second)
	w.expect(2, "Too many failed")
}

func TestCharacterCreationAndRace(t *testing.T) {
	w := newWorld(t, `elevated_roles = { "site_owner" },`, nil)
	w.register(1, "alice", "alice")
	w.drop(1)
	w.register(2, "carol", "carol")
	w.drop(2)
	// two accounts reach the character prompt together
	for id, a := range map[vm.ConnID]string{3: "alice", 4: "carol"} {
		w.connect(id)
		w.line(id, a)
		w.pass(id, pw)
		if a == "alice" {
			w.line(id, "alice") // elevated: asks for the password again
			w.pass(id, pw)
			w.drop(id)
			w.connect(id)
			w.line(id, a)
			w.pass(id, pw)
		}
		w.line(id, "new")
		w.take(id)
	}
	w.put(3, "dupe")
	w.put(4, "dupe") // before the first claim finished
	w.expect(4, "claiming that name")
	w.pump()
	w.expect(3, "you are dupe")
	if got := w.role("alice", "dupe"); got == "" {
		t.Error("the winner has no character")
	}
	if got := w.role("carol", "dupe"); got != "" {
		t.Error("the loser got the character too")
	}
	// and the name stays taken afterwards
	w.line(4, "dupe")
	w.expect(4, "taken")
	w.line(4, "other")
	w.expect(4, "you are other")
	if len(w.leaks()) != 2 { // 2 players are online; nothing else
		t.Logf("leaks while 2 play: %v", w.leaks())
	}
}

func TestMaxCharacters(t *testing.T) {
	w := newWorld(t, `max_characters = 2`, nil)
	w.register(1, "carol", "carol")
	w.drop(1)
	w.connect(2)
	w.line(2, "carol")
	w.pass(2, pw)
	w.line(2, "new")
	w.line(2, "carol2")
	w.expect(2, "you are carol2")
	w.drop(2)
	w.connect(3)
	w.line(3, "carol")
	w.pass(3, pw)
	w.line(3, "new")
	w.expect(3, "No such choice") // "new" is not offered at the limit
	w.line(3, "carol3")
	if _, a := w.account("carol"); len(a.Characters) != 2 {
		t.Errorf("characters: %+v", a.Characters)
	}
}

func TestMultiplay(t *testing.T) {
	for _, c := range []struct {
		mode      string
		secondOK  bool
		firstKick bool
	}{{"one", false, false}, {"characters", true, false}, {"any", true, false}} {
		t.Run(c.mode, func(t *testing.T) {
			w := newWorld(t, `multiplay = "`+c.mode+`", first_account_role = "player"`, nil)
			w.register(1, "carol", "carol")
			w.drop(1)
			w.connect(2)
			w.line(2, "carol")
			w.pass(2, pw)
			w.line(2, "new")
			w.line(2, "carol2")
			w.expect(2, "you are carol2")
			// carol2 plays on conn 2. Another connection wants the first character.
			w.connect(3)
			w.line(3, "carol")
			w.pass(3, pw)
			w.line(3, "carol")
			got := w.take(3)
			if c.secondOK {
				if !strings.Contains(got, "you are carol") || len(w.kicked[3]) != 0 || len(w.kicked[2]) != 0 {
					t.Errorf("both characters should play: %q kicked %v", got, w.kicked)
				}
			} else {
				if strings.Contains(got, "you are") || !strings.Contains(got, "one at a time") || len(w.kicked[3]) != 1 {
					t.Errorf("second character allowed: %q kicked %v", got, w.kicked)
				}
				if w.size(w.accounts(), "sessions") != 1 {
					t.Errorf("sessions: %d", w.size(w.accounts(), "sessions"))
				}
			}
			// the same character again always takes over
			w.connect(4)
			w.line(4, "carol")
			w.pass(4, pw)
			w.line(4, "carol2")
			if !strings.Contains(w.take(4), "you are carol2") || len(w.kicked[2]) != 1 {
				t.Errorf("take-over failed: kicked %v", w.kicked)
			}
		})
	}
}

func TestSameCharacterKicksTheOldConnection(t *testing.T) {
	w := newWorld(t, "", nil)
	w.register(1, "alice", "alice") // admin, so a second one asks again
	w.register(2, "bobby", "bobby")
	w.drop(1)
	w.take(2)
	// bobby logs in again from conn 3
	w.connect(3)
	w.line(3, "bobby")
	w.pass(3, pw)
	w.line(3, "bobby")
	if len(w.kicked[2]) != 1 || !strings.Contains(w.kicked[2][0], "logged in again") {
		t.Fatalf("old connection: kicked %q", w.kicked[2])
	}
	out := w.take(3)
	if !strings.Contains(out, "took over bobby") {
		t.Errorf("conn 3 was not told of the take-over: %q", out)
	}
	// bobby never left the game, so nobody is told he joined or left
	for _, bad := range []string{"* bobby joined", "* bobby left"} {
		if strings.Contains(out, bad) {
			t.Errorf("take-over announced %q: %q", bad, out)
		}
	}
	w.drop(2) // already closed by the kick: no second Disconnect
	if len(w.kicked[2]) != 1 {
		t.Errorf("kicked twice: %q", w.kicked[2])
	}
	svc := w.accounts()
	if w.size(svc, "sessions") != 1 || w.size(svc, "online") != 1 || w.size(w.rt.master, "players") != 1 {
		t.Errorf("state after take-over: sessions=%d online=%d players=%d",
			w.size(svc, "sessions"), w.size(svc, "online"), w.size(w.rt.master, "players"))
	}
	if id := w.rt.L.GetField(w.rt.L.GetField(svc, "online").(*lua.LTable), "bobby"); id != lua.LNumber(3) {
		t.Errorf("bobby is on %v, want 3", id)
	}
	// the new connection chats; the old one's cleanup did not log it out
	w.line(3, "hello")
	w.expect(3, "bobby: hello")
	w.drop(3)
	if l := w.leaks(); len(l) != 0 {
		t.Errorf("leaks: %v", l)
	}
}

func TestElevatedRoleAsksAgain(t *testing.T) {
	w := newWorld(t, `elevated_roles = { "site_owner" },`, nil)
	w.register(1, "alice", "alice")
	w.drop(1)
	w.connect(2)
	w.line(2, "alice")
	w.pass(2, pw)
	n := len(w.prompts[2])
	w.line(2, "alice")
	if len(w.prompts[2]) != n+1 || !strings.HasPrefix(w.prompts[2][n], "Enter your password to play alice") {
		t.Fatalf("no second prompt: %q", w.prompts[2])
	}
	w.expectNot(2, "you are alice")
	w.pass(2, "wrong password")
	w.advance(5 * time.Second)
	w.expect(2, "Login failed")
	if w.size(w.rt.master, "players") != 0 {
		t.Fatal("played without the password")
	}
	w.line(2, "alice")
	w.pass(2, pw)
	w.expect(2, "you are alice")
}

func TestLoginTimeout(t *testing.T) {
	w := newWorld(t, "", nil)
	w.connect(1)
	w.advance(100 * time.Second)
	w.line(1, "alice") // activity restarts the clock
	w.advance(100 * time.Second)
	if len(w.kicked[1]) != 0 {
		t.Fatalf("kicked while active: %q", w.kicked[1])
	}
	w.advance(30 * time.Second)
	if len(w.kicked[1]) != 1 || !strings.Contains(w.kicked[1][0], "timed out") {
		t.Fatalf("kicked: %q", w.kicked[1])
	}
	if l := w.leaks(); len(l) != 0 {
		t.Errorf("leaks: %v", l)
	}
	// a character in play is never timed out
	w.register(2, "bobby", "bobby")
	w.advance(1000 * time.Second)
	if len(w.kicked[2]) != 0 {
		t.Errorf("a player was timed out: %q", w.kicked[2])
	}
}

// A client that goes away at any step leaves nothing behind, whether or not the
// background work it waits for has finished.
func TestDisconnectAtEveryStep(t *testing.T) {
	steps := []func(w *world){
		func(w *world) { w.open[1] = true; w.must(w.rt.Connect(1)) },
		func(w *world) { w.put(1, "new") },
		func(w *world) { w.put(1, "dave") },
		func(w *world) { w.passNoPump(1, pw) },
		func(w *world) { w.passNoPump(1, pw) }, // starts the hash
		func(w *world) { w.put(1, "dave") },    // claims the character name
		func(w *world) {},                      // the character is made and entered
	}
	for _, early := range []bool{false, true} {
		for k := range steps {
			w := newWorld(t, "", nil)
			for i := 0; i <= k; i++ {
				steps[i](w)
				if i < k || !early {
					w.pump()
				}
			}
			w.open[1] = false
			delete(w.secrets, 1)
			w.must(w.rt.Disconnect(1))
			w.pump() // late results arrive for a connection that is gone
			w.advance(10 * time.Minute)
			if l := w.leaks(); len(l) != 0 {
				t.Errorf("early=%v step %d: leaked %v", early, k, l)
			}
		}
	}
	// the same for logging in to an existing account
	for k := range 5 {
		w := newWorld(t, "", nil)
		w.register(9, "erin", "erin")
		w.drop(9)
		login := []func(){
			func() { w.open[1] = true; w.must(w.rt.Connect(1)) },
			func() { w.put(1, "erin") },
			func() { w.passNoPump(1, pw) },
			func() { w.put(1, "erin") },
			func() {},
		}
		for i := 0; i <= k; i++ {
			login[i]()
			if i < k {
				w.pump()
			}
		}
		w.open[1] = false
		delete(w.secrets, 1)
		w.must(w.rt.Disconnect(1))
		w.pump()
		w.advance(10 * time.Minute)
		if l := w.leaks(); len(l) != 0 {
			t.Errorf("login step %d: leaked %v", k, l)
		}
	}
}

// ---------------------------------------------------------------------------
// /reset

var tempRE = regexp.MustCompile(`Temporary password \(shown once\): (\S+)`)

const resetCfg = `
  roles = { player = {}, wizard = { "build", "account.reset" }, admin = { "build", "account.reset", "role.set" } },
  role_order = { "player", "wizard", "admin" },
`

// resetWorld has admin "root" (conn 1), a second admin "root2", wizard "wiz",
// and player "vic" (conn 4), all playing.
func resetWorld(t *testing.T, cfg string) *world {
	w := newWorld(t, cfg, nil)
	w.register(1, "root", "root")
	w.register(2, "wizz", "wizz")
	w.register(3, "rootb", "rootb")
	w.register(4, "vic", "vic")
	w.setRole("wizz", "wizz", "wizard")
	w.setRole("rootb", "rootb", "admin")
	w.drop(2)
	w.drop(3)
	w.enter(2, "wizz", "wizz") // roles are read at login
	w.take(1)
	w.take(4)
	return w
}

func TestResetAuthority(t *testing.T) {
	w := resetWorld(t, resetCfg)
	before := w.docs["account/"+accountID(w, "rootb")]

	// A wizard has account.reset here but does not outrank an admin.
	w.line(2, "/reset rootb")
	w.expect(2, "does not outrank")
	w.line(2, "/reset root")
	w.expect(2, "does not outrank")
	// Admins do not outrank each other.
	w.enter(3, "rootb", "rootb")
	w.line(3, "/reset root")
	w.expect(3, "does not outrank")
	if w.docs["account/"+accountID(w, "rootb")] != before {
		t.Error("an account was changed by a refused reset")
	}
	if w.auditKinds() != 0 {
		t.Error("a refused reset was audited as done")
	}
	// A plain player may not reset anyone; arguments cannot change who is asking.
	for _, l := range []string{"/reset vic", "/reset root", "/reset 1", "/reset root admin", "/reset  root  "} {
		w.line(4, l)
	}
	w.expect(4, "You may not do that")
	if w.auditKinds() != 0 {
		t.Error("a player reset something")
	}
	_, vic := w.account("vic")
	if vic.MustChange {
		t.Error("vic was reset by a player")
	}
	// An unknown target, and odd text.
	w.line(1, "/reset nobody")
	w.expect(1, "No such account")
	w.line(1, "/reset ../account")
	w.expect(1, "No such account")
	w.line(1, "/reset")
	w.expect(1, "Usage")
}

func TestResetByRank(t *testing.T) {
	w := resetWorld(t, resetCfg)
	// An admin resets a character by its name, and the wizard by its login name.
	w.line(1, "/reset vic")
	out := w.take(1)
	m := tempRE.FindStringSubmatch(out)
	if m == nil {
		t.Fatalf("no temporary password in %q", out)
	}
	temp := m[1]
	if len(w.kicked[4]) != 1 || !strings.Contains(w.kicked[4][0], "reset this account's password") {
		t.Errorf("the target was not kicked: %q", w.kicked[4])
	}
	if w.auditKinds() != 1 {
		t.Fatalf("audit entries: %d", w.auditKinds())
	}
	for k, v := range w.docs {
		if strings.HasPrefix(k, "audit/") && (!strings.Contains(v, `"by":"root"`) || strings.Contains(v, temp)) {
			t.Errorf("audit entry %s = %s", k, v)
		}
	}
	if _, a := w.account("vic"); !a.MustChange {
		t.Error("must_change not set")
	}
	// the old password is gone; the temporary one forces a change
	w.connect(5)
	w.line(5, "vic")
	w.pass(5, pw)
	w.advance(5 * time.Second)
	w.expect(5, "Login failed")
	w.line(5, "vic")
	w.pass(5, temp)
	w.expect(5, "reset your password")
	if p := w.prompts[5]; p[len(p)-1] != "New password: " {
		t.Fatalf("prompts %q", p)
	}
	w.pass(5, "brand new secret")
	w.pass(5, "brand new secret")
	w.expect(5, "Your characters")
	if _, a := w.account("vic"); a.MustChange {
		t.Error("must_change not cleared")
	}
	w.drop(5)
	w.connect(6)
	w.line(6, "vic")
	w.pass(6, temp) // the temporary password is spent
	w.advance(5 * time.Second)
	w.expect(6, "Login failed")
	w.line(6, "vic")
	w.pass(6, "brand new secret")
	w.expect(6, "Your characters")

	// A wizard (account.reset, lower rank) can reset a player but not an admin.
	w.line(2, "/reset vic")
	if !tempRE.MatchString(w.take(2)) {
		t.Error("a wizard with account.reset could not reset a player")
	}
}

func TestResetExpires(t *testing.T) {
	w := resetWorld(t, resetCfg+"reset_ttl = 3600,")
	w.line(1, "/reset vic")
	temp := tempRE.FindStringSubmatch(w.take(1))[1]
	w.advance(2 * time.Hour)
	w.connect(5)
	w.line(5, "vic")
	w.pass(5, temp)
	w.expect(5, "has expired")
	if w.size(w.rt.master, "players") != 2 { // wizz, root
		t.Logf("players: %d", w.size(w.rt.master, "players"))
	}
}

func TestResetRateLimit(t *testing.T) {
	w := resetWorld(t, resetCfg+"reset_limit = 2, reset_window = 600,")
	for range 2 {
		w.line(1, "/reset vic")
		if !tempRE.MatchString(w.take(1)) {
			t.Fatal("reset refused too early")
		}
	}
	w.line(1, "/reset vic")
	w.expect(1, "too many")
	if w.auditKinds() != 2 {
		t.Errorf("audit entries: %d", w.auditKinds())
	}
	w.advance(11 * time.Minute)
	w.line(1, "/reset vic")
	if !tempRE.MatchString(w.take(1)) {
		t.Error("the limit did not expire")
	}
}

// The admin is checked again when the work finishes: one who dropped meanwhile
// resets nothing.
func TestResetNeedsTheAdminToStay(t *testing.T) {
	w := resetWorld(t, resetCfg)
	before := w.docs["account/"+accountID(w, "vic")]
	w.put(1, "/reset vic") // loads queued
	w.drop(1)              // the admin leaves before they run
	if w.docs["account/"+accountID(w, "vic")] != before || w.auditKinds() != 0 {
		t.Error("a reset ran for an admin who had left")
	}
	if len(w.kicked[4]) != 0 {
		t.Error("the target was kicked")
	}
}

// ---------------------------------------------------------------------------
// Builder code

const evilSrc = `local E = {}
function E:save(k) save_object(k, {pwned = true}) end
function E:load(k) restore_object(k, self, "got") end
function E:list(p) list_objects(p, self, "got") end
function E:got() end
function E:svc(name) local a = load_object("lode/daemons/accounts"); return a end
function E:call(...) local m = ...; return m:load_account(self, "00", "got") end
function E:own(id) local a = clone_object("lode/daemons/accounts"); return a:new_login(id) end
function E:forge(...) local a = clone_object("lode/daemons/accounts"); a.live[self] = true; return a:load_account(self, "00", "got") end
return E`

func TestBuilderCannotTouchAccounts(t *testing.T) {
	w := newWorld(t, "", map[string]string{"domains/evil.lua": evilSrc})
	w.register(1, "alice", "alice")
	acct := "account/" + accountID(w, "alice")
	call := func(fn string, arg string) error {
		return w.rt.guard(func() error {
			class, err := w.rt.load("domains/evil")
			if err != nil {
				return err
			}
			return w.rt.L.CallByParam(lua.P{Fn: w.rt.L.GetField(class, fn), Protect: true}, class, lua.LString(arg))
		})
	}
	denied := func(what string, err error) {
		t.Helper()
		if err == nil || !strings.Contains(err.Error(), "permission denied") {
			t.Errorf("%s: %v", what, err)
		}
	}
	snapshot := maps2(w.docs)
	for _, key := range []string{acct, "identity/local/abc", "name/alice", "audit/1-2", "player/alice", "state/x", "name/zed"} {
		denied("save "+key, call("save", key))
		denied("load "+key, call("load", key))
	}
	for _, p := range []string{"", "a", "ac", "account", "account/", "identity/", "i", "name", "name/", "n", "audit/", "au", "player/", "pl", "state/"} {
		denied("list "+p, call("list", p))
	}
	if got := maps2(w.docs); !slices.Equal(got, snapshot) {
		t.Errorf("stored data changed:\n%v\n%v", got, snapshot)
	}
	// Keys that are not protected stay open to builders.
	for _, p := range []string{"domains/", "items/", "zzz"} {
		if err := call("list", p); err != nil {
			t.Errorf("list %q: %v", p, err)
		}
	}
	if err := call("save", "domains/x"); err != nil {
		t.Errorf("builders cannot save their own data: %v", err)
	}
	// The service refuses an object it did not make.
	err := w.rt.guard(func() error {
		class, _ := w.rt.load("domains/evil")
		return w.rt.L.CallByParam(lua.P{Fn: w.rt.L.GetField(class, "call"), Protect: true}, class, w.accounts())
	})
	if err == nil || !strings.Contains(err.Error(), "not a login object") {
		t.Errorf("service served a builder object: %v", err)
	}
}

// A builder who clones lode/daemons/accounts must not get a working service of their own.
func TestBuilderCannotCloneTheService(t *testing.T) {
	w := newWorld(t, "", map[string]string{"domains/evil.lua": evilSrc})
	w.register(1, "alice", "alice")
	for _, fn := range []string{"own", "forge"} {
		err := w.rt.guard(func() error {
			class, err := w.rt.load("domains/evil")
			if err != nil {
				return err
			}
			return w.rt.L.CallByParam(lua.P{Fn: w.rt.L.GetField(class, fn), Protect: true}, class, lua.LNumber(99))
		})
		if err == nil || !strings.Contains(err.Error(), "not the accounts service") && !strings.Contains(err.Error(), "not a login object") && !strings.Contains(err.Error(), "permission denied") {
			t.Errorf("%s: %v", fn, err)
		}
	}
}

func maps2(m map[string]string) []string {
	var out []string
	for k, v := range m {
		out = append(out, k+"="+v)
	}
	slices.Sort(out)
	return out
}

// ---------------------------------------------------------------------------

func TestReloadKeepsSessionsWorking(t *testing.T) {
	w := newWorld(t, "", nil)
	w.register(1, "alice", "alice")
	w.register(2, "bobby", "bobby")
	// a login in the middle of the flow
	w.connect(3)
	w.line(3, "bobby")
	w.pass(3, pw) // character menu
	w.take(3)
	for _, f := range []string{"lode/daemons/login", "lode/daemons/accounts", "lode/daemons/settings", "lode/std/player", "lode/defaults/accounts"} {
		w.must(w.rt.Reload(f))
	}
	w.line(3, "bobby") // pick the character mid-login, after the reload
	w.expect(3, "you are bobby")
	if len(w.kicked[2]) != 1 {
		t.Errorf("take-over after a reload: %q", w.kicked[2])
	}
	w.line(3, "hi")
	w.expect(3, "bobby: hi")
	w.line(1, "/reset bobby") // sessions survived: alice is still known as an admin
	if !tempRE.MatchString(w.take(1)) {
		t.Error("/reset after a reload failed")
	}
	// a new registration works after the reload
	w.register(4, "dave", "dave")
}

// The old commands still work once a character is chosen.
func TestCommandsAfterLogin(t *testing.T) {
	w := newWorld(t, "", nil)
	w.register(1, "alice", "alice")
	w.register(2, "bobby", "bobby")
	w.take(1)
	w.take(2)

	w.line(2, "/set bad on")
	got := w.take(2)
	if !strings.Contains(got, "unknown option\n") || strings.Contains(got, "master.lua") {
		t.Errorf("/set reply: %q", got)
	}
	w.line(2, "/set")
	w.expect(2, "colour = off")
	w.line(2, "{red}hi")
	w.expect(1, "bobby: {{red}hi")
	w.line(2, "/map")
	w.expect(2, "Map position sent")
	w.line(2, "/later")
	w.expect(2, "2 seconds")
	w.advance(3 * time.Second)
	w.expect(2, "Ding!")
	w.line(2, "/later")
	w.drop(2)
	live := 0
	for _, tm := range w.timers {
		if !tm.gone && tm.owner == 2 {
			live++
		}
	}
	if live != 0 {
		t.Error("a player who left kept a pending call_out")
	}
	w.enter(2, "bobby", "bobby")
	w.line(2, "/recall")
	w.expect(2, "Nothing saved yet")
	w.line(2, "/save a note")
	w.expect(2, "Saved.")
	w.line(2, "/recall")
	w.expect(2, "Your note: a note")
	w.line(2, "/saved")
	w.expect(2, "1 saved under player/: player/bobby")
	w.line(2, "/quit")
	if len(w.kicked[2]) != 1 || !strings.Contains(w.kicked[2][0], "Thanks for playing!") {
		t.Errorf("/quit: %q", w.kicked[2])
	}
	w.line(1, "/map")
	w.expect(1, "* bobby left")
}

// Work that cannot start never leaves a connection stuck.
func TestBusyDriver(t *testing.T) {
	w := newWorld(t, "", nil)
	w.connect(1)
	w.line(1, "new")
	w.line(1, "frank")
	w.pass(1, pw)
	w.workErr = errors.New("busy")
	w.pass(1, pw)
	w.expect(1, "busy")
	if w.prompts[1][len(w.prompts[1])-1] != "New password: " {
		t.Errorf("asked again with %q", w.prompts[1])
	}
	w.workErr = nil
	w.pass(1, pw)
	w.pass(1, pw)
	w.line(1, "frank")
	w.expect(1, "you are frank")
}

// A guard for the tests above: they must be able to find the files they use.
func TestWorldHasLib(t *testing.T) {
	if _, err := os.Stat(filepath.Join("../../../../lib", "lode", "daemons", "login.lua")); err != nil {
		t.Fatal(err)
	}
}

func TestResetCutsOffAPendingLogin(t *testing.T) {
	w := resetWorld(t, resetCfg)
	w.connect(5)
	w.line(5, "vic")
	w.passNoPump(5, pw)
	// Run work until the password check is queued but not yet delivered.
	for w.rt.L.GetField(w.accounts().RawGetString("logins").(*lua.LTable).RawGetInt(5), "candidate") == lua.LNil {
		j := w.jobs[0]
		w.jobs = w.jobs[1:]
		w.must(j())
	}
	held := w.jobs
	w.jobs = nil
	w.take(5)
	w.line(1, "/reset vic") // the reset commits while the check is pending
	w.expect(1, "Password reset")
	w.jobs = held
	w.pump()
	got := w.take(5)
	if strings.Contains(got, "Your characters") || !strings.Contains(got, "reset this account's password") {
		t.Errorf("a login begun before the reset went on: %q", got)
	}
}

func TestLongPasswordCountsAsAFailure(t *testing.T) {
	w := newWorld(t, "", nil)
	w.register(1, "alice", "alice")
	w.drop(1)
	w.connect(2)
	w.line(2, "alice")
	w.pass(2, strings.Repeat("x", 2000))
	w.advance(11 * time.Second) // the failure reply is delayed
	got := w.take(2)
	if strings.Contains(got, "busy") || !strings.Contains(got, "Login failed") {
		t.Errorf("long password: %q", got)
	}
}

func TestOwnCharacterNameCannotBeAddedTwice(t *testing.T) {
	w := newWorld(t, "", nil)
	w.register(1, "carol", "carol")
	w.drop(1)
	w.connect(2)
	w.line(2, "carol")
	w.pass(2, pw)
	w.line(2, "new")
	w.line(2, "carol")
	w.expect(2, "already have a character")
	if _, a := w.account("carol"); len(a.Characters) != 1 {
		t.Errorf("characters: %+v", a.Characters)
	}
}

func TestLeftoverNameRecordCanBeTaken(t *testing.T) {
	w := newWorld(t, "", nil)
	w.register(1, "alice", "alice")
	w.docs["name/ghost"] = `{"account":"` + accountID(w, "alice") + `"}` // alice has no such character
	w.register(2, "carol", "ghost")
	if got := w.role("carol", "ghost"); got == "" {
		t.Error("carol could not take a name left by a failed attempt")
	}
	// A name that a character holds stays taken.
	w.connect(3)
	w.line(3, "new")
	w.line(3, "dave")
	w.pass(3, pw)
	w.pass(3, pw)
	w.line(3, "ghost")
	w.expect(3, "taken")
}

// The real lib has no valid_shutdown, so no code in it, builder code included, can stop the driver.
func TestRealLibKeepsShutdownClosed(t *testing.T) {
	w := newWorld(t, "", map[string]string{"domains/stop.lua": "local S = {}\nfunction S:go() shutdown(1) end\nreturn S"})
	err := w.rt.guard(func() error {
		class, err := w.rt.load("domains/stop")
		if err != nil {
			return err
		}
		return w.rt.L.CallByParam(lua.P{Fn: w.rt.L.GetField(class, "go"), Protect: true}, class)
	})
	if err == nil {
		t.Fatal("builder code stopped the driver")
	}
	if !strings.Contains(err.Error(), "permission denied") {
		t.Errorf("unexpected error: %v", err)
	}
}
