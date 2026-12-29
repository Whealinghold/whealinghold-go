package luart

import (
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/Whealinghold/whealinghold-go/driver/internal/vm"
	lua "github.com/yuin/gopher-lua"
)

type recorder struct {
	sent    map[vm.ConnID]string
	gmcp    []string
	outs    []func() error // call_outs, in the order scheduled
	owners  []vm.ConnID
	delays  []time.Duration
	removed map[int64]bool
	docs    map[string]string // saved documents by key
	loads   []func() error    // queued restore_object loads
	saveErr error

	secretFn  func(string) error // the pending ReadSecret callback
	secretErr error              // ReadSecret fails with this
	noHide    bool               // ReadSecret reports hidden=false
	prompts   []string
	kicked    []string // "id:text"
	idle      map[vm.ConnID]time.Duration
	stopped   []time.Duration
	peers     map[vm.ConnID]string
	works     []func() error // queued Work, delivered by flush
	workErr   error          // Work fails with this
}

func (r *recorder) CallOut(owner vm.ConnID, d time.Duration, fn func() error) (int64, error) {
	r.outs, r.owners, r.delays = append(r.outs, fn), append(r.owners, owner), append(r.delays, d)
	return int64(len(r.outs)), nil
}
func (r *recorder) RemoveCallOut(h int64) bool {
	if r.removed == nil {
		r.removed = map[int64]bool{}
	}
	ok := h >= 1 && h <= int64(len(r.outs)) && !r.removed[h]
	r.removed[h] = true
	return ok
}

// Save and Load keep documents in a map. A Load is queued in r.outs-style order
// and runs when the test calls flush, standing in for the loop delivering it.
func (r *recorder) Save(key string, data []byte) error {
	if r.saveErr != nil {
		return r.saveErr
	}
	if r.docs == nil {
		r.docs = map[string]string{}
	}
	r.docs[key] = string(data)
	return nil
}

func (r *recorder) Load(key string, fn func([]byte, bool, error) error) error {
	r.loads = append(r.loads, func() error {
		d, ok := r.docs[key]
		return fn([]byte(d), ok, nil)
	})
	return nil
}

func (r *recorder) List(prefix string, fn func([]string, error) error) error {
	r.loads = append(r.loads, func() error {
		keys := []string{}
		for k := range r.docs {
			if strings.HasPrefix(k, prefix) {
				keys = append(keys, k)
			}
		}
		slices.Sort(keys)
		return fn(keys, nil)
	})
	return nil
}

func (r *recorder) ReadSecret(id vm.ConnID, prompt string, fn func(string) error) (bool, error) {
	if r.secretErr != nil {
		return false, r.secretErr
	}
	r.prompts, r.secretFn = append(r.prompts, prompt), fn
	return !r.noHide, nil
}
func (r *recorder) Kick(id vm.ConnID, text string) {
	r.kicked = append(r.kicked, strconv.Itoa(int(id))+":"+text)
}
func (r *recorder) PeerAddress(id vm.ConnID) string { return r.peers[id] }

func (r *recorder) Shutdown(d time.Duration) error {
	r.stopped = append(r.stopped, d)
	return nil
}

func (r *recorder) SetIdleTimeout(id vm.ConnID, d time.Duration) error {
	if r.idle == nil {
		r.idle = map[vm.ConnID]time.Duration{}
	}
	r.idle[id] = d
	return nil
}

// Work runs run at once (it is cheap in tests) but delivers done on flush.
func (r *recorder) Work(run func() any, done func(any) error) error {
	if r.workErr != nil {
		return r.workErr
	}
	res := run()
	r.works = append(r.works, func() error { return done(res) })
	return nil
}

// flush delivers every queued load and Work result, as the loop would.
func (r *recorder) flush() error {
	loads := append(r.loads, r.works...)
	r.loads, r.works = nil, nil
	for _, f := range loads {
		if err := f(); err != nil {
			return err
		}
	}
	return nil
}

func (r *recorder) GMCP(_ vm.ConnID, pkg, json string) (bool, error) {
	r.gmcp = append(r.gmcp, pkg+" "+json)
	return pkg != "Not.Asked", nil
}

func (r *recorder) Send(id vm.ConnID, text string)           { r.sent[id] += text }
func (r *recorder) Option(vm.ConnID, string) (string, error) { return "", nil }
func (r *recorder) SetOption(_ vm.ConnID, name, _ string) error {
	if name == "bad" {
		return errors.New("unknown option")
	}
	return nil
}

func write(t *testing.T, dir, name, src string) {
	t.Helper()
	p := filepath.Join(dir, name)
	if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(p, []byte(src), 0o644); err != nil {
		t.Fatal(err)
	}
}

// newRT builds a runtime over a temp lib made of files (name -> source).
func newRT(t *testing.T, files map[string]string, timeout time.Duration) (*Runtime, *recorder, string) {
	t.Helper()
	dir := t.TempDir()
	for name, src := range files {
		write(t, dir, name, src)
	}
	h := &recorder{sent: map[vm.ConnID]string{}}
	rt, err := New(Config{LibDir: dir, Timeout: timeout}, h)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { rt.Close() })
	return rt, h, dir
}

// stubs for the applies a master must have; tests override what they need.
const stubs = `
function M:connect(id) end
function M:input(id, line) end
function M:disconnect(id) end
function M:heartbeat() end
return M`

func TestRealLib(t *testing.T) {
	w := newWorld(t, "", nil)
	w.register(1, "user1", "user1")
	w.register(2, "user2", "user2")
	w.take(2)
	w.line(1, "hi")
	w.drop(1)
	w.must(w.rt.Heartbeat())

	if got := w.take(2); !strings.Contains(got, "user1: hi\n") || !strings.Contains(got, "* user1 left\n") || !strings.Contains(got, "* tick 1\n") {
		t.Fatalf("user2 got %q", got)
	}
	if strings.Contains(w.sent[1], "left") {
		t.Fatalf("a departed user must not hear their own leaving: %q", w.sent[1])
	}
}

func TestInheritAndClone(t *testing.T) {
	rt, h, _ := newRT(t, map[string]string{
		"master.lua": `local M = {}
function M:create() self.o = clone_object("std/child") end
function M:connect(id) send(id, self.o:describe()) end
` + stubs[strings.Index(stubs, "function M:input"):],
		"std/base.lua":  `local B = {}; function B:describe() return "base:" .. self:name() end; function B:name() return "b" end; return B`,
		"std/child.lua": `local Base = inherit("std/base"); local C = setmetatable({}, {__index = Base}); function C:name() return "c+" .. Base.name(self) end; return C`,
	}, time.Second)

	if err := rt.Connect(1); err != nil {
		t.Fatal(err)
	}
	// describe() comes from Base, name() is overridden and calls the parent.
	if got := h.sent[1]; got != "base:c+b" {
		t.Fatalf("got %q", got)
	}
}

func TestHotReload(t *testing.T) {
	greeter := func(word string) string {
		return `local G = {}; function G:greet() return "` + word + `" end; return G`
	}
	rt, h, dir := newRT(t, map[string]string{
		"master.lua": `local M = {}
function M:create() self.g = clone_object("greeter") end
function M:connect(id) send(id, self.g:greet() .. ";") end
` + stubs[strings.Index(stubs, "function M:input"):],
		"greeter.lua": greeter("v1"),
	}, time.Second)

	rt.Connect(1)
	write(t, dir, "greeter.lua", greeter("v2"))
	if err := rt.Reload("greeter"); err != nil {
		t.Fatal(err)
	}
	rt.Connect(2) // same live object self.g, new code
	if h.sent[1] != "v1;" || h.sent[2] != "v2;" {
		t.Fatalf("sent %v", h.sent)
	}

	// A broken file must leave the running code alone.
	write(t, dir, "greeter.lua", `this is not lua`)
	if err := rt.Reload("greeter"); err == nil {
		t.Fatal("expected an error")
	}
	rt.Connect(3)
	if h.sent[3] != "v2;" {
		t.Fatalf("after failed reload got %q", h.sent[3])
	}
}

func TestSandboxAndLimits(t *testing.T) {
	rt, h, _ := newRT(t, map[string]string{
		"master.lua": `local M = {}
function M:input(id, line)
  if line == "spin" then while true do end end
  if line == "boom" then error("boom") end
  if line == "escape" then load_object("../outside") end
  if line == "libs" then send(id, tostring(os) .. tostring(io) .. tostring(dofile)) end
end
function M:connect(id) end
function M:disconnect(id) end
function M:heartbeat() end
return M`,
	}, 100*time.Millisecond)

	cases := map[string]string{
		"spin":   "context deadline exceeded",
		"boom":   "boom",
		"escape": "bad path",
	}
	for line, want := range cases {
		start := time.Now()
		err := rt.Input(1, line)
		if err == nil || !strings.Contains(err.Error(), want) {
			t.Fatalf("%s: err = %v, want %q", line, err, want)
		}
		if time.Since(start) > 2*time.Second {
			t.Fatalf("%s: took %v", line, time.Since(start))
		}
	}

	if err := rt.Input(7, "libs"); err != nil {
		t.Fatal(err)
	}
	if h.sent[7] != "nilnilnil" {
		t.Fatalf("os, io and dofile must not exist, got %q", h.sent[7])
	}
	// After errors the runtime still works.
	if err := rt.Heartbeat(); err != nil {
		t.Fatal(err)
	}
}

func TestMissingMaster(t *testing.T) {
	_, err := New(Config{LibDir: t.TempDir()}, &recorder{})
	if err == nil {
		t.Fatal("expected an error")
	}
}

func TestOutputEfuns(t *testing.T) {
	rt, rec, _ := newRT(t, map[string]string{"master.lua": `
local M = {}
function M:connect(id)
  send(id, escape("{red}") .. "|" .. tostring(select(2, pcall(set_option, id, "bad", "x"))) .. "|")
  set_option(id, "colour", "16")
end
function M:input() end
function M:disconnect() end
function M:heartbeat() end
return M
`}, time.Second)
	if err := rt.Connect(1); err != nil {
		t.Fatal(err)
	}
	if got, want := rec.sent[1], "{{red}|master.lua:4: unknown option|"; !strings.Contains(got, want) {
		t.Errorf("sent %q, want it to contain %q", got, want)
	}
}

func TestRealLibSetAndEscape(t *testing.T) {
	w := newWorld(t, "", nil)
	w.register(1, "user1", "user1")
	w.take(1)
	w.line(1, "/set bad on")
	w.line(1, "{red}hi")
	got := w.take(1)
	if !strings.Contains(got, "unknown option\n") || strings.Contains(got, "master.lua") {
		t.Errorf("error reply should be clean, got %q", got)
	}
	if !strings.Contains(got, "user1: {{red}hi") { // player text arrives escaped
		t.Errorf("player text not escaped, got %q", got)
	}
}

func TestGMCPEfun(t *testing.T) {
	rt, rec, _ := newRT(t, map[string]string{"master.lua": `
local M = {}
function M:connect(id)
  gmcp(id, "Room.Info", {name = "Start", exits = {"n", "e"}, pos = {x = 1, y = -2}, dark = false, n = 1.5})
  gmcp(id, "Char.Empty", {})
  gmcp(id, "Char.Name", "Bob")
  send(id, tostring(gmcp(id, "Not.Asked", 1)) .. "|")
  local loop = {}; loop.me = loop
  send(id, tostring(select(2, pcall(gmcp, id, "A.B", loop))) .. "|")
  send(id, tostring(select(2, pcall(gmcp, id, "A.B", tostring))) .. "|")
  send(id, tostring(select(2, pcall(gmcp, id, "A.B", {[1] = "a", [3] = "c"}))) .. "|")
end
function M:input() end
function M:disconnect() end
function M:heartbeat() end
return M
`}, time.Second)
	if err := rt.Connect(1); err != nil {
		t.Fatal(err)
	}
	want := []string{
		`Room.Info {"dark":false,"exits":["n","e"],"n":1.5,"name":"Start","pos":{"x":1,"y":-2}}`,
		`Char.Empty {}`,
		`Char.Name "Bob"`,
		`Not.Asked 1`,
	}
	if got := strings.Join(rec.gmcp, "\n"); got != strings.Join(want, "\n") {
		t.Errorf("gmcp sent:\n%s\nwant:\n%s", got, strings.Join(want, "\n"))
	}
	out := rec.sent[1]
	for _, s := range []string{"false|", "nested too deeply", "cannot encode a function", "object keys must be strings"} {
		if !strings.Contains(out, s) {
			t.Errorf("output %q missing %q", out, s)
		}
	}
}

// Every way a builder can hang or exhaust the stack must end in an error within
// the limit, including inside a call_out callback.
func TestTimeLimitVariants(t *testing.T) {
	rt, rec, _ := newRT(t, map[string]string{"master.lua": `
local M = {}
local function deep(n) return 1 + deep(n + 1) end
function M:spin() while true do end end
function M:input(id, line)
  if line == "while" then while true do end end
  if line == "repeat" then repeat until false end
  if line == "recurse" then deep(1) end
  if line == "pcall" then while true do pcall(function() while true do end end) end end
  if line == "later" then call_out(self, "spin", 0) end
end
function M:connect() end
function M:disconnect() end
function M:heartbeat() end
return M
`}, 100*time.Millisecond)

	for _, line := range []string{"while", "repeat", "recurse", "pcall"} {
		start := time.Now()
		if err := rt.Input(1, line); err == nil {
			t.Errorf("%s: no error", line)
		}
		if d := time.Since(start); d > 2*time.Second {
			t.Errorf("%s: took %v", line, d)
		}
	}
	if err := rt.Input(1, "later"); err != nil {
		t.Fatal(err)
	}
	start := time.Now()
	if err := rec.outs[0](); err == nil || !strings.Contains(err.Error(), "deadline") {
		t.Errorf("spinning call_out: err = %v, want a deadline error", err)
	}
	if d := time.Since(start); d > 2*time.Second {
		t.Errorf("spinning call_out took %v", d)
	}
	if err := rt.Heartbeat(); err != nil { // the runtime survives all of it
		t.Fatal(err)
	}
}

func TestCallOutEfun(t *testing.T) {
	rt, rec, _ := newRT(t, map[string]string{"master.lua": `
local M = {}
function M:create() self.n = 0 end
function M:ding(a, b) self.n = self.n + 1; send(1, "ding" .. self.n .. ":" .. tostring(a) .. tostring(b) .. "|") end
function M:boom() error("boom") end
function M:connect(id)
  local h = call_out(self, "ding", 1.5, "x", 2)
  call_out(self, "boom", -3)        -- negative delay means now
  call_out(self, "ding", 1e30)      -- clamped, not an error
  send(id, "h=" .. h .. "|")
  for _, bad in ipairs({
    function() call_out(self, "nope", 1) end,
    function() call_out(self, "ding", 0/0) end,
    function() call_out("text", "ding", 1) end,
    function() call_out(self, "ding", 1, 1,2,3,4,5,6,7,8,9,10,11,12,13,14,15,16,17) end,
  }) do send(id, tostring(select(2, pcall(bad))) .. "|") end
end
function M:input(id, line)
  if line == "cancel" then send(id, "n=" .. remove_call_outs(self) .. "|" .. tostring(remove_call_out(3)) .. "|") end
end
function M:disconnect() end
function M:heartbeat() end
return M
`}, time.Second)
	if err := rt.Connect(1); err != nil {
		t.Fatal(err)
	}
	if len(rec.outs) != 3 || rec.delays[0] != 1500*time.Millisecond || rec.delays[1] != 0 || rec.delays[2] != 365*24*time.Hour {
		t.Fatalf("scheduled %d calls, delays %v", len(rec.outs), rec.delays)
	}
	for _, s := range []string{"h=1|", `no method "nope"`, "finite number", "live object expected", "at most 16"} {
		if !strings.Contains(rec.sent[1], s) {
			t.Errorf("output %q missing %q", rec.sent[1], s)
		}
	}
	if err := rec.outs[0](); err != nil { // runs obj:ding("x", 2)
		t.Fatal(err)
	}
	if !strings.HasSuffix(rec.sent[1], "ding1:x2|") {
		t.Errorf("callback sent %q", rec.sent[1])
	}
	if err := rec.outs[1](); err == nil || !strings.Contains(err.Error(), "boom") {
		t.Errorf("a failing callback should return its error, got %v", err)
	}
	// Cancelling by object: the two calls still pending go, the one that ran does not count.
	if err := rt.Input(1, "cancel"); err != nil {
		t.Fatal(err)
	}
	if !strings.HasSuffix(rec.sent[1], "n=1|false|") { // 1 and 2 already ran; 3 was pending, so it is cancelled once
		t.Errorf("cancel sent %q", rec.sent[1])
	}
}

// The reason for the name form: a reload between scheduling and firing is seen.
func TestCallOutSeesReload(t *testing.T) {
	target := func(word string) string {
		return `local T = {}; function T:hit() send(1, "` + word + `") end; return T`
	}
	rt, rec, dir := newRT(t, map[string]string{
		"target.lua": target("old"),
		"master.lua": `local M = {}
function M:create() self.t = clone_object("target") end
function M:connect(id) call_out(self.t, "hit", 1) end
` + stubs[strings.Index(stubs, "function M:input"):],
	}, time.Second)
	if err := rt.Connect(1); err != nil {
		t.Fatal(err)
	}
	write(t, dir, "target.lua", target("new"))
	if err := rt.Reload("target"); err != nil {
		t.Fatal(err)
	}
	if err := rec.outs[0](); err != nil || rec.sent[1] != "new" {
		t.Errorf("err=%v sent=%q, want the reloaded code", err, rec.sent[1])
	}
}

func TestRealLibLater(t *testing.T) {
	w := newWorld(t, "", nil)
	w.register(1, "user1", "user1")
	w.take(1)
	w.line(1, "/later")
	w.advance(time.Second)
	if strings.Contains(w.sent[1], "Ding!") {
		t.Fatal("fired early")
	}
	w.advance(2 * time.Second)
	if !strings.HasSuffix(w.take(1), "Ding!\n") {
		t.Error("call_out did not fire")
	}
	// A player who leaves takes their pending calls with them.
	w.line(1, "/later")
	w.drop(1)
	w.advance(time.Hour)
	if strings.Contains(w.sent[1], "Ding!") {
		t.Error("a pending call_out fired after the player left")
	}
}

func TestClientGMCPApplyAndJSONDecode(t *testing.T) {
	rt, rec, _ := newRT(t, map[string]string{"master.lua": `
local M = {}
function M:gmcp(id, pkg, data)
  local v, err = json_decode(data)
  send(id, pkg .. ":" .. tostring(v and v.a and v.a[2]) .. ":" .. tostring(err) .. "|")
end
function M:connect() end
function M:input() end
function M:disconnect() end
function M:heartbeat() end
function M:probe(id)
  local deep = string.rep("[", 40) .. string.rep("]", 40)
  send(id, tostring(select(2, json_decode(deep))) .. "|" .. tostring(select(2, json_decode("{} x"))) ..
    "|" .. tostring(select(2, json_decode(string.rep(" ", 70000) .. "1"))) .. "|" .. tostring(json_decode("null")))
end
return M
`}, time.Second)
	if err := rt.GMCP(1, "My.Pkg", `{"a":[1,7]}`); err != nil {
		t.Fatal(err)
	}
	if err := rt.GMCP(1, "My.Bad", `{nope`); err != nil {
		t.Fatal(err)
	}
	if err := rt.call("probe", lua.LNumber(1)); err != nil {
		t.Fatal(err)
	}
	out := rec.sent[1]
	for _, s := range []string{"My.Pkg:7:nil|", "My.Bad:nil:", "too deeply", "text over 65536", "|nil"} {
		if !strings.Contains(out, s) {
			t.Errorf("output %q missing %q", out, s)
		}
	}
	// A master without gmcp() ignores client messages.
	rt2, _, _ := newRT(t, map[string]string{"master.lua": "return {}"}, time.Second)
	if err := rt2.GMCP(1, "A.B", "1"); err != nil {
		t.Errorf("no gmcp apply should be skipped, got %v", err)
	}
}
