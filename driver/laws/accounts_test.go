package laws_test

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/quodlex/lexlegis-go"
	"github.com/quodlex/lexlegis-go/gen"

	"github.com/Whealinghold/whealinghold-go/driver/internal/secret"
	"github.com/Whealinghold/whealinghold-go/driver/internal/vm"
	"github.com/Whealinghold/whealinghold-go/driver/internal/vm/luart"
)

// accHost plays the driver for the accounts laws: a fake clock and call_outs,
// an in-memory store, password prompts answered by the test, background work run
// at once but delivered on pump, and a connection closed after a kick (the loop
// then calls Disconnect, once).
type accHost struct {
	rt      *luart.Runtime
	now     time.Time
	docs    map[string]string
	buf     map[vm.ConnID]string // sent since the last take
	all     strings.Builder      // every byte sent to any client
	secrets map[vm.ConnID]func(string) error
	prompts map[vm.ConnID]string
	open    map[vm.ConnID]bool
	used    map[vm.ConnID]bool
	disc    map[vm.ConnID]int // Disconnect calls since the last connect
	closing []vm.ConnID
	timers  []*accTimer
	jobs    []func() error
}

type accTimer struct {
	due  time.Time
	fn   func() error
	gone bool
}

func (h *accHost) Send(id vm.ConnID, text string)            { h.buf[id] += text; h.all.WriteString(text) }
func (h *accHost) Option(vm.ConnID, string) (string, error)  { return "off", nil }
func (h *accHost) SetOption(vm.ConnID, string, string) error { return nil }
func (h *accHost) GMCP(vm.ConnID, string, string) (bool, error) {
	return false, nil
}
func (h *accHost) CallOut(_ vm.ConnID, d time.Duration, fn func() error) (int64, error) {
	h.timers = append(h.timers, &accTimer{due: h.now.Add(d), fn: fn})
	return int64(len(h.timers)), nil
}
func (h *accHost) RemoveCallOut(n int64) bool {
	tm := h.timers[n-1]
	was := !tm.gone
	tm.gone = true
	return was
}
func (h *accHost) Save(key string, data []byte) error { h.docs[key] = string(data); return nil }
func (h *accHost) Load(key string, fn func([]byte, bool, error) error) error {
	h.jobs = append(h.jobs, func() error { d, ok := h.docs[key]; return fn([]byte(d), ok, nil) })
	return nil
}
func (h *accHost) List(prefix string, fn func([]string, error) error) error {
	h.jobs = append(h.jobs, func() error {
		keys := []string{}
		for k := range h.docs {
			if strings.HasPrefix(k, prefix) {
				keys = append(keys, k)
			}
		}
		slices.Sort(keys)
		return fn(keys, nil)
	})
	return nil
}
func (h *accHost) ReadSecret(id vm.ConnID, prompt string, fn func(string) error) (bool, error) {
	h.prompts[id], h.secrets[id] = prompt, fn
	return true, nil
}
func (h *accHost) Kick(id vm.ConnID, text string) {
	if !h.open[id] {
		return
	}
	h.buf[id] += text
	h.all.WriteString(text)
	delete(h.secrets, id)
	h.open[id] = false
	h.closing = append(h.closing, id)
}

// PeerAddress: connections 1 and 2 share an address, so do 3 and 4.
func (h *accHost) PeerAddress(id vm.ConnID) string               { return accAddr(id) }
func (h *accHost) Shutdown(time.Duration) error                  { return nil }
func (h *accHost) SetIdleTimeout(vm.ConnID, time.Duration) error { return nil }
func (h *accHost) Work(run func() any, done func(any) error) error {
	res := run()
	h.jobs = append(h.jobs, func() error { return done(res) })
	return nil
}

func accAddr(id vm.ConnID) string { return fmt.Sprintf("198.51.100.%d", (id+1)/2) }

func (h *accHost) pump() error {
	for len(h.jobs) > 0 || len(h.closing) > 0 {
		if len(h.closing) > 0 {
			id := h.closing[0]
			h.closing = h.closing[1:]
			h.disc[id]++
			if err := h.rt.Disconnect(id); err != nil {
				return err
			}
			continue
		}
		j := h.jobs[0]
		h.jobs = h.jobs[1:]
		if err := j(); err != nil {
			return err
		}
	}
	return nil
}

func (h *accHost) take(id vm.ConnID) string { s := h.buf[id]; h.buf[id] = ""; return s }

func (h *accHost) connect(id vm.ConnID) error {
	h.open[id], h.used[id], h.disc[id], h.buf[id] = true, true, 0, ""
	delete(h.secrets, id)
	if err := h.rt.Connect(id); err != nil {
		return err
	}
	return h.pump()
}

func (h *accHost) line(id vm.ConnID, s string) error {
	if h.secrets[id] != nil {
		return fmt.Errorf("conn %d: typed %q while a password is asked for (%q)", id, s, h.prompts[id])
	}
	if err := h.rt.Input(id, s); err != nil {
		return err
	}
	return h.pump()
}

func (h *accHost) pass(id vm.ConnID, s string) error {
	fn := h.secrets[id]
	if fn == nil {
		return fmt.Errorf("conn %d: no password is asked for", id)
	}
	delete(h.secrets, id)
	if err := fn(s); err != nil {
		return err
	}
	return h.pump()
}

// drop is the client going away.
func (h *accHost) drop(id vm.ConnID) error {
	if !h.open[id] {
		return nil
	}
	h.open[id] = false
	delete(h.secrets, id)
	h.disc[id]++
	if err := h.rt.Disconnect(id); err != nil {
		return err
	}
	return h.pump()
}

// advance moves the clock and fires the call_outs that are due, in order.
func (h *accHost) advance(d time.Duration) error {
	h.now = h.now.Add(d)
	for {
		var next *accTimer
		for _, tm := range h.timers {
			if !tm.gone && !tm.due.After(h.now) && (next == nil || tm.due.Before(next.due)) {
				next = tm
			}
		}
		if next == nil {
			return nil
		}
		next.gone = true
		if err := next.fn(); err != nil {
			return err
		}
		if err := h.pump(); err != nil {
			return err
		}
	}
}

// flow is one scripted client. The first failed expectation is kept and the
// rest of the script is skipped.
type flow struct {
	l   *AccountsLaw
	id  vm.ConnID
	err error
	out string
}

func (f *flow) fail(format string, args ...any) {
	if f.err == nil {
		f.err = fmt.Errorf("conn %d: "+format, append([]any{f.id}, args...)...)
	}
}
func (f *flow) do(err error) {
	if f.err == nil && err != nil {
		f.err = err
	}
}
func (f *flow) connect() { f.do(f.l.h.connect(f.id)) }
func (f *flow) line(s string) {
	if f.err == nil {
		f.do(f.l.h.line(f.id, s))
	}
}
func (f *flow) pass(s string) {
	if f.err == nil {
		f.do(f.l.h.pass(f.id, s))
	}
}
func (f *flow) advance(d time.Duration) {
	if f.err == nil {
		f.do(f.l.h.advance(d))
	}
}

// want checks that the output since the last want or not has all of subs.
func (f *flow) want(subs ...string) {
	f.out += f.l.h.take(f.id)
	for _, s := range subs {
		if !strings.Contains(f.out, s) {
			f.fail("want %q in %q", s, f.out)
		}
	}
	f.out = ""
}

// not checks that the output since the last want or not has none of subs.
func (f *flow) not(subs ...string) {
	f.out += f.l.h.take(f.id)
	for _, s := range subs {
		if strings.Contains(f.out, s) {
			f.fail("%q must not be in %q", s, f.out)
		}
	}
	f.out = ""
}

// asks checks that a hidden password prompt is pending.
func (f *flow) asks(prompt string) {
	if f.err == nil && (f.l.h.secrets[f.id] == nil || f.l.h.prompts[f.id] != prompt) {
		f.fail("want the prompt %q, have %q (pending: %v)", prompt, f.l.h.prompts[f.id], f.l.h.secrets[f.id] != nil)
	}
}

// leave ends the connection from the client side (unless it ended already).
func (f *flow) leave() error {
	f.do(f.l.h.drop(f.id))
	if f.err == nil && f.l.h.disc[f.id] != 1 {
		f.fail("Disconnect ran %d times", f.l.h.disc[f.id])
	}
	return f.err
}

// accCfg is the part of lib/lode/defaults/accounts.lua the model needs.
type accCfg struct {
	order     []string
	perms     map[string][]string
	elevated  []string
	first     string
	maxFail   int
	lockout   int64
	resetMax  int
	maxChars  int
	configSrc string // "" means the real lib/lode/defaults/accounts.lua
	multiplay string // "" means "characters"; "one" refuses a second character of an account
	loginTmo  int64  // login_timeout in seconds; 0 means 120
}

func (c accCfg) timeout() time.Duration {
	if c.loginTmo == 0 {
		return 120 * time.Second
	}
	return time.Duration(c.loginTmo) * time.Second
}

// accTally counts what the laws really exercised, so a test can tell a vacuous run.
var accTally struct{ takeovers, joins, leaves, refusals, timeouts atomic.Int64 }

var accDefaultCfg = accCfg{
	order: []string{"player", "moderator", "wizard", "arch_wizard", "admin", "site_owner"},
	perms: map[string][]string{
		"site_owner": {"build", "account.reset", "account.lock", "role.set"}, "admin": {"build", "account.reset", "account.lock"},
		"arch_wizard": {"build"}, "wizard": {"build"}, "moderator": {"account.lock"},
	},
	first: "site_owner", maxFail: 5, lockout: 300, resetMax: 5, maxChars: 5,
}

// A MUD where every ordinary character may /reset, so equal and higher ranks matter.
var accRankCfg = accCfg{
	order:    []string{"wizard", "admin"},
	perms:    map[string][]string{"admin": {"account.reset", "role.set"}, "wizard": {"account.reset"}},
	elevated: []string{"admin"}, first: "admin", maxFail: 3, lockout: 120, resetMax: 3, maxChars: 2,
	configSrc: `return {
  roles = { wizard = { "account.reset" }, admin = { "account.reset", "role.set" } },
  role_order = { "wizard", "admin" },
  max_failures = 3, lockout_seconds = 120, reset_limit = 3, max_characters = 2,
  elevated_roles = { "admin" },
}`,
}

func (c accCfg) rank(role string) int       { return slices.Index(c.order, role) + 1 }
func (c accCfg) can(role, perm string) bool { return slices.Contains(c.perms[role], perm) }

type accChar struct{ name, role string }
type accRec struct {
	login, pw  string
	chars      []accChar
	boot, must bool
	expires    int64
}
type accSess struct {
	acct       *accRec
	name, role string
}
type accEnt struct {
	count        int
	last, locked int64
}

const accGood1, accGood2, accWrong = "alpha-passphrase-1", "beta-passphrase-22", "wrong-pw-zzz"

var accPW = map[string]string{"good1": accGood1, "good2": accGood2, "short": "sh0rt-pw", "long": strings.Repeat("L", 201), "wrong": accWrong}

var (
	accLogins  = []string{"alice", "bobby", "carol", "nobody", "Alice", "no"}
	accChars   = []string{"alice", "bobby", "carol", "dave", "system", "back", "Dave", "erin", "gwen", "hank"}
	accTargets = []string{"alice", "bobby", "carol", "nobody", "Alice", "dave", "ghost", "system"}
	accConns   = []vm.ConnID{1, 2, 3, 4}
)

// A builder file, called from the config on every settings read, that tries to
// save, read and list protected keys. It reports each result to connection 0.
const accEvilSrc = `local E = {}
local KEYS = {"account/aa", "identity/local/aa", "name/alice", "audit/1-aa", "player/alice", "domains/x"}
local PREFIXES = {"", "a", "ac", "account/", "i", "identity/", "n", "name/", "au", "audit/", "pl", "player/", "state/", "domains/", "zzz"}
function E:got() end
local function try(op, key, fn)
  local ok, err = pcall(fn)
  send(0, "P " .. op .. " " .. key .. " " .. (ok and "ok" or (tostring(err):find("permission denied") and "denied" or "error")) .. ";")
end
function E:probe()
  local t = time()
  if self.last == t then return end
  self.last = t
  for _, k in ipairs(KEYS) do
    try("save", k, function() save_object(k, {pwned = true}) end)
    try("load", k, function() restore_object(k, self, "got") end)
  end
  for _, p in ipairs(PREFIXES) do try("list", p, function() list_objects(p, self, "got") end) end
end
return E`

// quietWorld makes the start room say nothing, so a law about accounts, chat or bug reports sees
// only its own text. The world itself is tested in luart/world_test.go.
func quietWorld(dir string) error {
	files := map[string]string{
		"lode/defaults/world.lua": `return { start = "quiet" }`,
		"quiet.lua": `local Q = setmetatable({ name = "an unknown place", no_persist = true }, { __index = inherit("lode/std/room") })
function Q:describe() return "" end
function Q:tell_room() end
function Q:_enter() end
function Q:_leave() end
return Q`,
	}
	for name, body := range files {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(body), 0o644); err != nil {
			return err
		}
	}
	return nil
}

// accLib copies the real lib, and wraps its account settings so the builder file runs.
func accLib(t *testing.T, cfg accCfg) string {
	dir := t.TempDir()
	if err := os.CopyFS(dir, os.DirFS("../../lib")); err != nil {
		t.Fatal(err)
	}
	if err := quietWorld(dir); err != nil {
		t.Fatal(err)
	}
	src := cfg.configSrc
	if src == "" {
		b, err := os.ReadFile("../../lib/lode/defaults/accounts.lua")
		if err != nil {
			t.Fatal(err)
		}
		src = string(b)
	}
	wrapped := "local function real()\n" + src + "\nend\nlocal cfg = real()\n" +
		"return setmetatable({}, {__index = function(_, k)\n" +
		"  pcall(function() load_object(\"domains/evil\"):probe() end)\n  return cfg[k]\nend})\n"
	for name, body := range map[string]string{"lode/defaults/accounts.lua": wrapped, "domains/evil.lua": accEvilSrc} {
		if err := os.MkdirAll(filepath.Dir(filepath.Join(dir, name)), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(dir, name), []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	return dir
}

// AccountsLaw: the real lib/lode/daemons/accounts.lua, lode/daemons/login.lua and master.lua, in
// the real Lua runtime with an in-memory store, match a model of accounts:
// who can register and log in, the lockouts, roles, takeovers and /reset, and
// no password is ever sent to a client or stored in plain text. Every action is
// one whole client script (connect ... disconnect), so no login is left half done.
type AccountsLaw struct {
	dir string
	cfg accCfg

	h       *accHost
	accts   map[string]*accRec // by login name
	owner   map[string]*accRec // character name -> account
	first   *accRec            // the first account ever made
	any     bool               // an account exists
	playing map[vm.ConnID]*accSess
	online  map[string]vm.ConnID
	names   map[string]*accEnt
	peers   map[string]*accEnt
	resets  map[string][]int64
	temps   []string
	audits  int
	inputs  int
}

type AccountsRanksLaw struct{ AccountsLaw }

func (l *AccountsLaw) Given() error {
	l.h = &accHost{
		now: time.Unix(1_700_000_000, 0), docs: map[string]string{}, buf: map[vm.ConnID]string{},
		secrets: map[vm.ConnID]func(string) error{}, prompts: map[vm.ConnID]string{},
		open: map[vm.ConnID]bool{}, used: map[vm.ConnID]bool{}, disc: map[vm.ConnID]int{},
	}
	l.accts, l.owner, l.playing, l.online = map[string]*accRec{}, map[string]*accRec{}, map[vm.ConnID]*accSess{}, map[string]vm.ConnID{}
	l.names, l.peers, l.resets = map[string]*accEnt{}, map[string]*accEnt{}, map[string][]int64{}
	rt, err := luart.New(luart.Config{LibDir: l.dir, Master: "game/master", Argon2: secret.Params{Memory: 64, Time: 1, Threads: 1},
		Now: func() time.Time { return l.h.now }}, l.h)
	l.h.rt = rt
	if err != nil {
		return err
	}
	return l.h.pump()
}

func (l *AccountsLaw) AfterRun() error {
	if l.h != nil && l.h.rt != nil {
		return l.h.rt.Close()
	}
	return nil
}

// The throttle, as documented: failures per name and per address.

func (l *AccountsLaw) clock() int64 { return l.h.now.Unix() }

func (l *AccountsLaw) ent(m map[string]*accEnt, key string) *accEnt {
	e := m[key]
	if e != nil && l.clock()-e.last > l.cfg.lockout && l.clock() >= e.locked {
		return nil // stale
	}
	return e
}

func (l *AccountsLaw) bump(m map[string]*accEnt, key string, limit int) {
	e := l.ent(m, key)
	if e == nil {
		e = &accEnt{last: l.clock()}
		m[key] = e
	}
	e.count++
	e.last = l.clock()
	if e.count >= limit {
		e.locked, e.count = l.clock()+l.cfg.lockout, 0
	}
}

// lockLeft is the seconds left on a lockout of this name (if name is not "") or address.
func (l *AccountsLaw) lockLeft(name, addr string) int64 {
	var left int64
	if e := l.ent(l.names, name); name != "" && e != nil {
		left = max(left, e.locked-l.clock())
	}
	if e := l.ent(l.peers, addr); e != nil {
		left = max(left, e.locked-l.clock())
	}
	return left
}

// judge is what a password prompt for account name key does to the throttle.
// It returns "locked", "ok" or "bad".
func (l *AccountsLaw) judge(key string, a *accRec, typed, addr string) (string, int64) {
	if wait := l.lockLeft(key, addr); wait > 0 {
		return "locked", wait
	}
	if a != nil && a.pw == typed {
		return "ok", 0
	}
	l.bump(l.names, key, l.cfg.maxFail)
	l.bump(l.peers, addr, l.cfg.maxFail*4)
	return "bad", 0
}

var accWord = regexp.MustCompile(`^[a-z][a-z0-9_-]*$`)

func accWordOK(s string, lo, hi int) bool {
	return len(s) >= lo && len(s) <= hi && accWord.MatchString(s)
}

func (l *AccountsLaw) charProblem(name string) string {
	if !accWordOK(name, 3, 16) {
		return "Use 3 to 16 lower-case letters"
	}
	if slices.Contains([]string{"new", "quit", "system", "guest"}, name) {
		return "That name is not available."
	}
	return ""
}

func (l *AccountsLaw) role(a *accRec) string {
	if a.boot {
		a.boot = false
		return l.cfg.first
	}
	return l.cfg.order[0]
}

// enter checks and records a connection that starts playing ch of account a.
func (l *AccountsLaw) enter(f *flow, a *accRec, ch accChar, extra ...string) {
	if l.cfg.multiplay == "one" {
		for oid, s := range l.playing {
			if s.acct == a && s.name != ch.name && oid != f.id {
				accTally.refusals.Add(1)
				f.want(append(extra, "Another character on this account is already playing, and this MUD allows one at a time.")...)
				f.not("Welcome{/}")
				if f.err == nil && l.h.open[f.id] {
					f.fail("still connected after the refusal")
				}
				f.do(f.leave())
				for c := range l.playing {
					if got := l.h.take(c); strings.Contains(got, "joined") {
						f.fail("conn %d heard a join after a refused entry: %q", c, got)
					}
				}
				return
			}
		}
	}
	want := append(extra, "{green}Welcome{/}, you are "+ch.name+".")
	old, had := l.online[ch.name]
	joined, left := "* "+ch.name+" joined\n", "* "+ch.name+" left\n"
	if had {
		accTally.takeovers.Add(1)
		want = append(want, "You took over "+ch.name)
		if got := l.h.take(old); !strings.Contains(got, "You logged in again from another connection") {
			f.fail("conn %d was not told of the takeover: %q", old, got)
		}
		if l.h.open[old] || l.h.disc[old] != 1 {
			f.fail("old conn %d: open=%v Disconnect calls=%d, want closed and 1", old, l.h.open[old], l.h.disc[old])
		}
		delete(l.playing, old)
		f.out += l.h.take(f.id) // a takeover is not a join, and the old connection closing is not a leave
		for _, m := range []string{joined, left} {
			if strings.Contains(f.out, m) {
				f.fail("takeover of %s announced %q: %q", ch.name, m, f.out)
			}
		}
	} else {
		accTally.joins.Add(1)
		want = append(want, joined) // the new connection hears its own join too
	}
	// Everyone else hears "joined" exactly when the character was not online elsewhere.
	for c := range l.playing {
		got := l.h.take(c)
		if strings.Contains(got, joined) == had || strings.Contains(got, left) {
			f.fail("conn %d heard %q; takeover=%v, want joined=%v and no left", c, got, had, !had)
		}
	}
	f.want(want...)
	l.playing[f.id] = &accSess{a, ch.name, ch.role}
	l.online[ch.name] = f.id
}

// newChar types a character name for account a. It returns true if playing.
func (l *AccountsLaw) newChar(f *flow, a *accRec, raw string) bool {
	key := strings.ToLower(strings.TrimSpace(raw))
	f.line(raw)
	switch o := l.owner[key]; {
	case key == "back" && len(a.chars) > 0:
		f.want("Your characters:")
	case l.charProblem(key) != "":
		f.want(l.charProblem(key))
	case o == a:
		f.want("You already have a character with that name.")
	case o != nil:
		f.want("That name is taken.")
	default:
		ch := accChar{key, l.role(a)}
		a.chars = append(a.chars, ch)
		l.owner[key] = a
		l.enter(f, a, ch, "Character "+key+" created.")
		return true
	}
	return false
}

// doRegister: connect, "new", an account name, a password twice, a character name.
// Anything that goes wrong ends the script by disconnecting.
func (l *AccountsLaw) doRegister(id vm.ConnID, raw, pwKind string, match bool, charName string) error {
	l.inputs++
	f := &flow{l: l, id: id}
	f.connect()
	f.line("new")
	f.want("Choose an account name")
	key := strings.ToLower(strings.TrimSpace(raw))
	f.line(raw)
	addr := accAddr(id)
	switch {
	case key == "new" || !accWordOK(key, 3, 20):
		f.want("Use 3 to 20 lower-case letters")
	case l.lockLeft("", addr) > 0:
		f.want("Too many attempts. Try again later.")
	case l.accts[key] != nil:
		l.bump(l.peers, addr, l.cfg.maxFail*4) // probing names counts against the address
		f.want("That name is taken.")
	default:
		f.asks("New password: ")
		pw1 := accPW[pwKind]
		pw2 := pw1
		if !match {
			pw2 = accWrong
		}
		f.pass(pw1)
		switch {
		case len(pw1) < 10:
			f.want("Use at least 10 characters.")
		case len(pw1) > 200:
			f.want("Use at most 200 characters.")
		default:
			f.asks("Repeat the password: ")
			f.pass(pw2)
			if pw2 != pw1 {
				f.want("The passwords do not match.")
				break
			}
			a := &accRec{login: key, pw: pw1, boot: !l.any}
			if !l.any {
				l.first = a
			}
			l.any = true
			l.accts[key] = a
			f.want("Account created.", "Name for your new character")
			if l.newChar(f, a, charName) {
				return f.err
			}
			return f.leave()
		}
		// The password was refused or did not match: asked again. Giving up now
		// must free the account name that was held.
		f.asks("New password: ")
		f.do(f.leave())
		l.probeFree(key)
		return f.err
	}
	return f.leave()
}

// probeFree checks that no one still holds the account name: a new client gets to the password.
func (l *AccountsLaw) probeFree(key string) {
	f := &flow{l: l, id: 9}
	f.connect()
	f.line("new")
	f.line(key)
	f.asks("New password: ")
	if f.err != nil {
		f.err = fmt.Errorf("account name %q is still held after its registration was abandoned: %w", key, f.err)
	}
	f.do(f.leave())
	if f.err != nil {
		panic(f.err) // surfaced by the caller through recover
	}
}

// doLogin: connect and try tries-1 wrong passwords then pwKind for one account
// name on one connection, and if that gets in, pick a character.
func (l *AccountsLaw) doLogin(id vm.ConnID, raw, pwKind string, tries, pick int, elevWrong bool, charName string) error {
	l.inputs++
	f := &flow{l: l, id: id}
	f.connect()
	key := strings.ToLower(strings.TrimSpace(raw))
	a := l.accts[key]
	addr := accAddr(id)
	fails := 0
	for i := 0; i < tries && f.err == nil; i++ {
		typed := accWrong
		if i == tries-1 {
			typed = accPW[pwKind]
			if pwKind == "right" {
				typed = accGood1
				if a != nil {
					typed = a.pw
				}
			}
		}
		f.not()
		f.line(raw)
		f.asks("Password: ")
		res, wait := l.judge(key, a, typed, addr)
		now := l.clock()
		f.pass(typed)
		if res == "ok" {
			delete(l.names, key) // a good login clears the failures
			if a.must {
				if now > a.expires {
					f.want("temporary password has expired")
					return f.leave()
				}
				f.want("reset your password", "Choose a new one")
				f.asks("New password: ")
				f.pass(accGood2)
				f.asks("Repeat the password: ")
				f.pass(accGood2)
				a.pw, a.must = accGood2, false
			}
			return l.menu(f, a, pick, elevWrong, charName)
		}
		f.not("Your characters:", "Name for your new character", "Welcome{/}")
		f.advance(10 * time.Second)
		fails++
		text := "Login failed."
		if res == "locked" {
			text = fmt.Sprintf("Too many failed attempts. Try again in %d minutes.", (wait+59)/60)
		}
		if fails >= 3 {
			f.want(text, "Too many failed attempts.\n")
			if f.err == nil && l.h.open[id] {
				f.fail("still connected after three failures")
			}
			return f.leave()
		}
		f.want(text, "Account name, 'new' to register")
	}
	return f.leave()
}

// menu is what follows a good login: pick a character, make one, or give up.
func (l *AccountsLaw) menu(f *flow, a *accRec, pick int, elevWrong bool, charName string) error {
	if len(a.chars) == 0 {
		f.want("Name for your new character")
		if !l.newChar(f, a, charName) {
			return f.leave()
		}
		return f.err
	}
	lines := []string{"Your characters:"}
	for i, ch := range a.chars {
		lines = append(lines, fmt.Sprintf("%d. %s (%s)", i+1, ch.name, ch.role))
	}
	f.want(lines...)
	n := len(a.chars)
	sel := pick % (n + 2)
	switch sel {
	case n + 1:
		f.line("nosuchcharacter")
		f.want("No such choice.")
	case n:
		f.line("new")
		if n >= l.cfg.maxChars { // "new" is not offered at the limit
			f.want("No such choice.")
			break
		}
		f.want("Name for your new character")
		if l.newChar(f, a, charName) {
			return f.err
		}
	default:
		ch := a.chars[sel]
		if pick%2 == 1 {
			f.line(fmt.Sprint(sel + 1))
		} else {
			f.line(ch.name)
		}
		if !slices.Contains(l.cfg.elevated, ch.role) {
			l.enter(f, a, ch)
			return f.err
		}
		// An elevated role asks for the password again, and counts failures.
		f.asks("Enter your password to play " + ch.name + ": ")
		typed := a.pw
		if elevWrong {
			typed = accWrong
		}
		res, wait := l.judge(a.login, a, typed, accAddr(f.id))
		f.pass(typed)
		if res == "ok" {
			l.enter(f, a, ch)
			return f.err
		}
		f.not("Welcome{/}")
		f.advance(10 * time.Second)
		text := "Login failed."
		if res == "locked" {
			text = fmt.Sprintf("Too many failed attempts. Try again in %d minutes.", (wait+59)/60)
		}
		f.want(text, "Your characters:")
	}
	return f.leave()
}

var accTemp = regexp.MustCompile(`Temporary password \(shown once\): ([0-9a-f]+)\n`)

// doReset: a playing connection types /reset target.
func (l *AccountsLaw) doReset(id vm.ConnID, target string) error {
	l.inputs++
	s := l.playing[id]
	f := &flow{l: l, id: id}
	f.not()
	f.line("/reset " + target)
	t := strings.ToLower(target)
	now := l.clock()
	switch {
	case !l.cfg.can(s.role, "account.reset"):
		f.want("You may not do that.")
		return f.err
	case len(t) > 40 || !regexp.MustCompile(`^[a-z0-9_-]+$`).MatchString(t):
		f.want("No such account or character.")
		return f.err
	}
	var recent []int64
	for _, at := range l.resets[s.name] {
		if now-at < 3600 {
			recent = append(recent, at)
		}
	}
	if len(recent) >= l.cfg.resetMax {
		l.resets[s.name] = recent
		f.want("You have reset too many accounts recently.")
		return f.err
	}
	l.resets[s.name] = append(recent, now)
	a := l.owner[t]
	if a == nil {
		a = l.accts[t]
	}
	top := 0
	if a != nil {
		for _, ch := range a.chars {
			top = max(top, l.cfg.rank(ch.role))
		}
	}
	switch {
	case a == nil:
		f.want("No such account or character.")
		return f.err
	case l.cfg.rank(s.role) <= top:
		f.want("Your role does not outrank every character on that account.")
		f.not("Temporary password")
		return f.err
	}
	// Each character of the account that is playing is kicked, and the others hear it left.
	wants := []string{"Password reset for account '" + a.login + "'."}
	for _, o := range l.playing {
		if o.acct == a {
			wants = append(wants, "* "+o.name+" left\n")
			accTally.leaves.Add(1)
		}
	}
	f.want(wants...)
	// f.want cleared the text; read the temporary password from the log instead.
	all := l.h.all.String()
	m := accTemp.FindAllStringSubmatch(all, -1)
	if len(m) != len(l.temps)+1 || len(m[len(m)-1][1]) != 16 {
		return fmt.Errorf("reset reply has no fresh 16-digit temporary password: %q", all[max(0, len(all)-300):])
	}
	temp := m[len(m)-1][1]
	l.temps = append(l.temps, temp)
	l.audits++
	a.pw, a.must, a.expires = temp, true, now+86400
	for cid, o := range l.playing {
		if o.acct != a {
			continue
		}
		if got := l.h.take(cid); !strings.Contains(got, "An administrator reset this account's password") {
			return fmt.Errorf("conn %d (account %s) was not told of the reset: %q", cid, a.login, got)
		}
		if l.h.open[cid] || l.h.disc[cid] != 1 {
			return fmt.Errorf("conn %d: open=%v Disconnect calls=%d after its account was reset", cid, l.h.open[cid], l.h.disc[cid])
		}
		delete(l.playing, cid)
		delete(l.online, o.name)
	}
	for c := range l.playing {
		if c == id {
			continue // the admin's own output was checked above
		}
		got := l.h.take(c)
		for _, m := range wants[1:] {
			if !strings.Contains(got, m) {
				return fmt.Errorf("conn %d did not hear %q after the reset: %q", c, m, got)
			}
		}
	}
	return f.err
}

func (l *AccountsLaw) pickConns(open bool) func() []vm.ConnID {
	return func() []vm.ConnID {
		var out []vm.ConnID
		for _, id := range accConns {
			if (l.playing[id] != nil) == open {
				out = append(out, id)
			}
		}
		return out
	}
}

// doLeave: a playing connection drops, and the others hear that its character left.
func (l *AccountsLaw) doLeave(id vm.ConnID) error {
	s := l.playing[id]
	delete(l.playing, id)
	delete(l.online, s.name)
	for _, c := range accConns {
		l.h.take(c)
	}
	if err := l.h.drop(id); err != nil {
		return err
	}
	accTally.leaves.Add(1)
	for c := range l.playing { // the character was not online elsewhere, so the rest hear it left
		if got := l.h.take(c); !strings.Contains(got, "* "+s.name+" left\n") {
			return fmt.Errorf("conn %d did not hear that %s left: %q", c, s.name, got)
		}
	}
	if l.h.disc[id] != 1 {
		return fmt.Errorf("Disconnect ran %d times", l.h.disc[id])
	}
	return nil
}

// accTakeoverScenario plays one takeover and one leave by hand (alice plays on connection 1, logs in
// again as the same character on connection 2, then connection 2 drops), so a run does not depend on
// the random search reaching them. The same model checks every step.
func accTakeoverScenario(t *testing.T, dir string, cfg accCfg) {
	t.Helper()
	l := &AccountsLaw{dir: dir, cfg: cfg}
	if err := l.Given(); err != nil {
		t.Fatal(err)
	}
	defer func() {
		if err := l.AfterRun(); err != nil {
			t.Error(err)
		}
	}()
	takeovers, leaves := accTally.takeovers.Load(), accTally.leaves.Load()
	err := func() (err error) {
		defer l.recoverFlow(&err)
		if err = l.doRegister(1, "alice", "good1", true, "alice"); err != nil {
			return err
		}
		if err = l.doLogin(2, "alice", "right", 1, 0, false, ""); err != nil {
			return err
		}
		return l.doLeave(2)
	}()
	if err != nil {
		t.Fatal(err)
	}
	if accTally.takeovers.Load() != takeovers+1 || accTally.leaves.Load() != leaves+1 {
		t.Fatal("the scripted takeover and leave were not reached")
	}
}

func (l *AccountsLaw) Actions() []lexlegis.ActionDef {
	free, busy := gen.Choice(l.pickConns(false)), gen.Choice(l.pickConns(true))
	return []lexlegis.ActionDef{
		lexlegis.Action("register", lexlegis.Inputs{
			lexlegis.In("id", free), lexlegis.In("login", gen.Choice(accLogins)),
			lexlegis.In("pw", gen.Choice([]string{"good1", "good2", "short", "long"})),
			lexlegis.In("match", gen.Bool()), lexlegis.In("char", gen.Choice(accChars)),
		}, func(id vm.ConnID, login, pw string, match bool, char string) (err error) {
			defer l.recoverFlow(&err)
			return l.doRegister(id, login, pw, match, char)
		}),
		lexlegis.Action("login", lexlegis.Inputs{
			lexlegis.In("id", free), lexlegis.In("login", gen.Choice(accLogins)),
			lexlegis.In("pw", gen.Choice([]string{"right", "right", "wrong", "good1", "good2"})),
			lexlegis.In("tries", gen.Int(1, 4)), lexlegis.In("pick", gen.Int(0, 9)),
			lexlegis.In("elevWrong", gen.Bool()), lexlegis.In("char", gen.Choice(accChars)),
		}, func(id vm.ConnID, login, pw string, tries, pick int, elevWrong bool, char string) (err error) {
			defer l.recoverFlow(&err)
			return l.doLogin(id, login, pw, tries, pick, elevWrong, char)
		}),
		lexlegis.Action("say", lexlegis.Inputs{lexlegis.In("id", busy)}, func(id vm.ConnID) error {
			l.inputs++
			for _, c := range accConns {
				l.h.take(c)
			}
			if err := l.h.line(id, "ping"); err != nil {
				return err
			}
			// Who hears the chat is who the lib thinks is playing: one per character.
			for _, c := range accConns {
				heard := strings.Contains(l.h.take(c), l.playing[id].name+": ping\n")
				if heard != (l.playing[c] != nil) {
					return fmt.Errorf("conn %d heard the chat = %v, but the model says it plays = %v", c, heard, l.playing[c] != nil)
				}
			}
			return nil
		}),
		lexlegis.Action("leave", lexlegis.Inputs{lexlegis.In("id", busy)}, l.doLeave),
		lexlegis.Action("reset", lexlegis.Inputs{lexlegis.In("id", busy), lexlegis.In("target", gen.Choice(accTargets))},
			func(id vm.ConnID, target string) error { return l.doReset(id, target) }),
		// Log in again to an account that is playing: as the same character (a takeover), as
		// another one of its characters, or as a new one (refused when multiplay is "one").
		lexlegis.Action("relogin", lexlegis.Inputs{lexlegis.In("id", free), lexlegis.In("who", gen.Choice(l.onlineNames)),
			lexlegis.In("mode", gen.Int(0, 3)), lexlegis.In("char", gen.Choice(accChars))},
			func(id vm.ConnID, who string, mode int, char string) (err error) {
				defer l.recoverFlow(&err)
				a := l.owner[who]
				n := len(a.chars)
				pick := slices.IndexFunc(a.chars, func(c accChar) bool { return c.name == who })
				switch mode {
				case 1:
					pick += n + 2 // the same character, typed the other way
				case 2:
					pick = (pick + 1) % n
				case 3:
					pick = n // "new"
				}
				return l.doLogin(id, a.login, "right", 1, pick, false, char)
			}),
		// A client that stops mid-login must be kicked at login_timeout and leave nothing held.
		lexlegis.Action("stall", lexlegis.Inputs{lexlegis.In("id", free), lexlegis.In("stage", gen.Int(0, 4)), lexlegis.In("login", gen.Choice(accLogins))},
			func(id vm.ConnID, stage int, login string) (err error) {
				defer l.recoverFlow(&err)
				return l.doStall(id, stage, login)
			}),
		lexlegis.Action("wait", lexlegis.Inputs{lexlegis.In("secs", gen.Int(1, 4000))}, func(secs int) error {
			return l.h.advance(time.Duration(secs) * time.Second)
		}),
	}
}

func (l *AccountsLaw) onlineNames() []string {
	names := make([]string, 0, len(l.online))
	for n := range l.online {
		names = append(names, n)
	}
	slices.Sort(names)
	return names
}

// doStall: connect, get to one of five stages of a login and go quiet. Stage 0 is
// just connected, 1 a typed account name (password asked), 2 a new name (password
// asked, name held), 3 first password typed (repeat asked), 4 account made and the
// character name asked. The connection must stay open until login_timeout and
// then be kicked, with Disconnect once and no held name.
func (l *AccountsLaw) doStall(id vm.ConnID, stage int, raw string) error {
	l.inputs++
	f := &flow{l: l, id: id}
	f.connect()
	key := strings.ToLower(strings.TrimSpace(raw))
	held := false
	switch {
	case stage == 1:
		f.line(raw)
		f.asks("Password: ")
	case stage >= 2 && key != "new" && accWordOK(key, 3, 20) && l.lockLeft("", accAddr(id)) == 0 && l.accts[key] == nil:
		f.line("new")
		f.line(raw)
		f.asks("New password: ")
		held = true
		if stage >= 3 {
			f.pass(accGood1)
			f.asks("Repeat the password: ")
		}
		if stage == 4 {
			f.pass(accGood1)
			f.want("Account created.", "Name for your new character")
			a := &accRec{login: key, pw: accGood1, boot: !l.any}
			if !l.any {
				l.first = a
			}
			l.any = true
			l.accts[key] = a
			held = false // the account exists now; its name is no longer held
		}
	}
	f.advance(l.cfg.timeout() - time.Second)
	if f.err == nil && !l.h.open[id] {
		f.fail("kicked before login_timeout")
	}
	f.advance(2 * time.Second)
	accTally.timeouts.Add(1)
	f.want("Login timed out.")
	if f.err == nil && l.h.open[id] {
		f.fail("still connected after login_timeout")
	}
	f.do(f.leave())
	if held {
		l.probeFree(key)
	}
	return f.err
}

// recoverFlow turns probeFree's panic into the action's error.
func (l *AccountsLaw) recoverFlow(err *error) {
	if r := recover(); r != nil {
		if e, ok := r.(error); ok {
			*err = e
			return
		}
		panic(r)
	}
}

func (l *AccountsLaw) Check(c *lexlegis.C) {
	// Disconnect runs once per closed connection and never for an open one.
	for _, id := range accConns {
		want := 0
		if l.h.used[id] && !l.h.open[id] {
			want = 1
		}
		c.Verify(l.h.disc[id] == want || !l.h.used[id], "conn %d: Disconnect ran %d times, want %d", id, l.h.disc[id], want)
	}
	// No password is sent to a client or stored in plain text.
	all := l.h.all.String()
	var stored strings.Builder
	for _, v := range l.h.docs {
		stored.WriteString(v)
	}
	for _, pw := range accPW {
		c.Verify(!strings.Contains(all, pw), "a password was sent to a client")
		c.Verify(!strings.Contains(stored.String(), pw), "a password was stored in plain text")
	}
	for _, tmp := range l.temps {
		c.Verify(strings.Count(all, tmp) == 1, "temporary password %s was sent %d times, want once (to the admin)", tmp, strings.Count(all, tmp))
		c.Verify(!strings.Contains(stored.String(), tmp), "a temporary password was stored in plain text")
	}
	l.checkStore(c)
	l.checkProbes(c, all)
}

// The store holds exactly the accounts of the model, with hashes, and roles by the first-account rule.
func (l *AccountsLaw) checkStore(c *lexlegis.C) {
	count := map[string]int{}
	seen := map[string]bool{}
	for k, v := range l.h.docs {
		fam, _, _ := strings.Cut(k, "/")
		count[fam]++
		if fam != "account" {
			continue
		}
		var d struct {
			Login      string          `json:"login"`
			Hash       string          `json:"hash"`
			MustChange bool            `json:"must_change"`
			Characters json.RawMessage `json:"characters"`
		}
		if err := json.Unmarshal([]byte(v), &d); err != nil {
			c.Verify(false, "bad account document %s: %v", k, err)
			continue
		}
		var chars []struct{ Name, Role string }
		if len(d.Characters) > 0 && d.Characters[0] == '[' { // an empty Lua table is saved as {}
			if err := json.Unmarshal(d.Characters, &chars); err != nil {
				c.Verify(false, "bad characters in %s: %v", k, err)
			}
		}
		a := l.accts[d.Login]
		seen[d.Login] = true
		if a == nil {
			c.Verify(false, "the store has account %q the model does not", d.Login)
			continue
		}
		c.Verify(strings.HasPrefix(d.Hash, "$argon2id$"), "account %s: hash %q is not an argon2id hash", d.Login, d.Hash)
		c.Verify(d.MustChange == a.must, "account %s: must_change = %v, want %v", d.Login, d.MustChange, a.must)
		c.Verify(len(chars) == len(a.chars), "account %s: characters %v, want %v", d.Login, chars, a.chars)
		for i, ch := range chars {
			if i < len(a.chars) {
				c.Verify(ch.Name == a.chars[i].name && ch.Role == a.chars[i].role, "account %s: character %d is %v, want %v", d.Login, i, ch, a.chars[i])
				// Only the first character of the first account gets the first-account role.
				special := a == l.first && i == 0
				c.Verify((ch.Role == l.cfg.first) == special || l.cfg.first == l.cfg.order[0], "account %s: %s has role %s", d.Login, ch.Name, ch.Role)
			}
		}
	}
	c.Verify(count["account"] == len(l.accts), "%d account documents, want %d", count["account"], len(l.accts))
	c.Verify(count["identity"] == len(l.accts), "%d identity documents, want %d", count["identity"], len(l.accts))
	c.Verify(count["name"] == len(l.owner), "%d name documents, want %d", count["name"], len(l.owner))
	c.Verify(count["audit"] == l.audits, "%d audit documents, want %d", count["audit"], l.audits)
	for name := range l.owner {
		_, ok := l.h.docs["name/"+name]
		c.Verify(ok, "no name/%s document", name)
	}
}

// The builder file's attempts on protected keys all failed, and the rest worked.
func (l *AccountsLaw) checkProbes(c *lexlegis.C, _ string) {
	probes := l.h.buf[0]
	if l.inputs == 0 {
		return
	}
	c.Verify(strings.Contains(probes, "P save "), "the builder probe never ran")
	protected := []string{"account/", "identity/", "name/", "audit/", "player/", "state/"}
	for _, p := range strings.Split(probes, ";") {
		f := strings.Fields(p)
		if len(f) != 4 {
			continue
		}
		op, key, res := f[1], f[2], f[3]
		deny := false
		for _, pre := range protected {
			// A listing is refused when its prefix could match a protected key.
			deny = deny || strings.HasPrefix(key, pre) || (op == "list" && strings.HasPrefix(pre, key))
		}
		want := "ok"
		if deny {
			want = "denied"
		}
		c.Verify(res == want, "builder code: %s %q gave %s, want %s", op, key, res, want)
	}
}

func (*AccountsLaw) Runs() int            { return 30 } // each run loads the whole lib
func (*AccountsLaw) MaxActions() int      { return 16 }
func (*AccountsRanksLaw) Runs() int       { return 30 }
func (*AccountsRanksLaw) MaxActions() int { return 16 }

func TestAccountsLaw(t *testing.T) {
	dir := accLib(t, accDefaultCfg)
	accTakeoverScenario(t, dir, accDefaultCfg)
	reach(t, func() { lexlegis.Run(t, func() *AccountsLaw { return &AccountsLaw{dir: dir, cfg: accDefaultCfg} }) }, func() bool {
		return accTally.takeovers.Load() > 0 && accTally.joins.Load() > 0 && accTally.leaves.Load() > 0 && accTally.timeouts.Load() > 0
	})
	accSeen(t, map[string]int64{"takeovers": accTally.takeovers.Load(), "joins": accTally.joins.Load(),
		"leaves": accTally.leaves.Load(), "timeouts": accTally.timeouts.Load()})
}

// accSeen fails a test that never exercised what it claims to check.
func accSeen(t *testing.T, counts map[string]int64) {
	t.Helper()
	for what, n := range counts {
		t.Logf("%s: %d", what, n)
		if n == 0 {
			t.Errorf("the law never exercised %s, so it checks nothing about it", what)
		}
	}
}

func TestAccountsRanksLaw(t *testing.T) {
	dir := accLib(t, accRankCfg)
	lexlegis.Run(t, func() *AccountsRanksLaw { return &AccountsRanksLaw{AccountsLaw{dir: dir, cfg: accRankCfg}} })
}
