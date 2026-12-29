package laws_test

import (
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/quodlex/lexlegis-go"
	"github.com/quodlex/lexlegis-go/gen"

	"github.com/Whealinghold/whealinghold-go/driver/internal/vm"
	"github.com/Whealinghold/whealinghold-go/driver/internal/vm/luart"
)

// These laws are written from doc/contracts/object-model.md, not from the code. They share a
// host that keeps saved documents and holds call_outs until the test fires them.

type omHost struct {
	docHost
	timers map[int64]func() error
	next   int64
}

func newOMHost() *omHost {
	return &omHost{
		docHost: docHost{libHost: libHost{sent: map[vm.ConnID]string{}}, docs: map[string]string{}},
		timers:  map[int64]func() error{},
	}
}

func (h *omHost) CallOut(_ vm.ConnID, _ time.Duration, fn func() error) (int64, error) {
	h.next++
	h.timers[h.next] = fn
	return h.next, nil
}
func (h *omHost) RemoveCallOut(n int64) bool { _, ok := h.timers[n]; delete(h.timers, n); return ok }

// fire runs every pending call_out in the order it was scheduled.
func (h *omHost) fire() error {
	hs := make([]int64, 0, len(h.timers))
	for k := range h.timers {
		hs = append(hs, k)
	}
	slices.Sort(hs)
	for _, k := range hs {
		fn, ok := h.timers[k]
		if !ok {
			continue
		}
		delete(h.timers, k)
		if err := fn(); err != nil {
			return err
		}
	}
	return nil
}

func omWrite(dir string, files map[string]string) error {
	for name, src := range files {
		p := filepath.Join(dir, name)
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			return err
		}
		if err := os.WriteFile(p, []byte(src), 0o644); err != nil {
			return err
		}
	}
	return nil
}

// omTally counts the rare outcomes each law really reached.
var omTally struct{ loop, full, deep, capped, flood, deadUse, dup, corrupt, noready atomic.Int64 }

const (
	omMaxObjects  = 20
	omMaxContents = 3
	omDepth       = 16
	omSlots       = 24
	omOutCap      = 256
)

const omModelMaster = `local M = {}
function M:create() self.o = {}; self.at = {}; self.bp = nil end
function M:connect() end
function M:disconnect() end
function M:heartbeat() end
function M:input(id, line)
  local op, a, b = line:match("^(%S+)%s*(%S*)%s*(%S*)$")
  a, b = tonumber(a), tonumber(b)
  local o = a and self.o[a]
  local r
  if op == "clone" then
    local ok, v = pcall(clone_object, "thing")
    if ok then v.slot = #self.o + 1; self.o[v.slot] = v; self.at[v] = v.slot; r = "ok"
    else r = tostring(v):find("too many objects", 1, true) and "capped" or ("err:" .. tostring(v)) end
  elseif op == "move" then
    local dest = b ~= 0 and self.o[b] or nil
    local ok, v, why = pcall(move_object, o, dest)
    r = not ok and "raise" or v == true and "true" or ("false:" .. tostring(why))
  elseif op == "destruct" then
    local ok, v = pcall(destruct, o); r = ok and tostring(v) or "raise"
  elseif op == "call" then
    r = pcall(call_out, o, "ping", 100) and "ok" or "raise"
  elseif op == "uncall" then
    local ok, v = pcall(remove_call_outs, o); r = ok and tostring(v) or "raise"
  elseif op == "flood" then
    local n = 0
    for i = 1, 260 do if pcall(call_out, o, "ping", 100) then n = n + 1 end end
    r = tostring(n)
  elseif op == "bpget" then
    local ok, b2 = pcall(get_object, "bp")
    if not ok then r = tostring(b2):find("too many objects", 1, true) and "capped" or ("err:" .. tostring(b2))
    else r = (self.bp ~= nil and rawequal(b2, self.bp)) and "same" or "new"; self.bp = b2 end
  elseif op == "bpfind" then
    local f = find_object("bp")
    r = f == nil and "nil" or (rawequal(f, self.bp) and "bp" or "other")
  elseif op == "bpkill" then
    r = self.bp == nil and "none" or tostring(destruct(self.bp))
  elseif op == "dump" then
    local t = {}
    for i, ob in ipairs(self.o) do
      if objectp(ob) then
        local e = environment(ob)
        local inv = {}
        for _, c in ipairs(all_inventory(ob)) do inv[#inv + 1] = self.at[c] end
        t[#t + 1] = i .. ":" .. (e and self.at[e] or 0) .. ":" .. table.concat(inv, ",")
      else
        local function p(f, ...) return (pcall(f, ...)) and "1" or "0" end
        local d, dv = pcall(destruct, ob)
        t[#t + 1] = i .. ":dead:" .. tostring(objectp(ob)) .. p(environment, ob) .. p(all_inventory, ob)
          .. p(move_object, ob, nil) .. p(call_out, ob, "ping", 1) .. p(function() return ob.slot end)
          .. p(setmetatable, ob, {}) .. p(remove_call_outs, ob) .. (d and tostring(dv) or "x")
      end
    end
    t[#t + 1] = "bp=" .. tostring(objectp(self.bp))
    r = table.concat(t, " ")
  end
  send(1, r .. "\n")
end
return M`

var omModelFiles = map[string]string{
	"master.lua": omModelMaster,
	"thing.lua": `local T = {}
function T:ping() send(1, "p" .. self.slot .. ";") end
function T:remove() send(1, "r" .. self.slot .. ";") end
return T`,
	"bp.lua": `local B = {}; function B:create() send(1, "c;") end; return B`,
}

// ObjectModelLaw: random clone, move (to nowhere, to itself, into descendants, into a full
// container, too deep, onto a dead object), destruct, call_out, remove_call_outs, blueprint
// get, find and destruct, against a model written from the contract. After every step
// environment and all_inventory equal the model, a dead handle is unusable, no call_out of a
// dead or cancelled object fires, and the caps hold.
type ObjectModelLaw struct {
	dir  string
	rt   *luart.Runtime
	h    *omHost
	bad  string
	n    int
	env  []int
	inv  [][]int
	dead []bool
	outs []int
	seq  []int // slot of each pending call_out, in scheduling order
	bp   bool  // the blueprint is alive
	bps  bool  // the master holds a blueprint handle, alive or not
}

func (*ObjectModelLaw) Runs() int       { return 25 } // each run loads a Lua lib
func (*ObjectModelLaw) MaxActions() int { return 40 }

func (l *ObjectModelLaw) Given() error {
	var err error
	if l.dir, err = os.MkdirTemp("", "objmodel"); err != nil {
		return err
	}
	if err = omWrite(l.dir, omModelFiles); err != nil {
		return err
	}
	l.h = newOMHost()
	l.n, l.bad, l.bp, l.bps, l.seq = 0, "", false, false, nil
	l.env, l.inv, l.dead, l.outs = []int{0}, [][]int{nil}, []bool{false}, []int{0}
	l.rt, err = luart.New(luart.Config{LibDir: l.dir, MaxObjects: omMaxObjects, MaxContents: omMaxContents}, l.h)
	return err
}

func (l *ObjectModelLaw) AfterRun() error {
	if l.rt != nil {
		l.rt.Close()
	}
	return os.RemoveAll(l.dir)
}

func (l *ObjectModelLaw) failf(format string, args ...any) {
	if l.bad == "" {
		l.bad = fmt.Sprintf(format, args...)
	}
}

// ask sends one command to the test master and returns what it sent back.
func (l *ObjectModelLaw) ask(cmd string) string {
	l.h.sent[1] = ""
	if err := l.rt.Input(1, cmd); err != nil {
		l.failf("%q: %v", cmd, err)
	}
	s := l.h.sent[1]
	l.h.sent[1] = ""
	return s
}

// reply splits "events" + reply + "\n". It checks the events and returns the reply.
func (l *ObjectModelLaw) reply(cmd, events string) string {
	got := l.ask(cmd)
	rest, ok := strings.CutPrefix(got, events)
	if !ok || !strings.HasSuffix(rest, "\n") {
		l.failf("%q: the lib said %q, want events %q first", cmd, got, events)
		return ""
	}
	return strings.TrimSuffix(rest, "\n")
}

func (l *ObjectModelLaw) live() int {
	c := 0
	for s := 1; s <= l.n; s++ {
		if !l.dead[s] {
			c++
		}
	}
	if l.bp {
		c++
	}
	return c
}

func (l *ObjectModelLaw) unlink(s int) {
	if e := l.env[s]; e != 0 {
		l.inv[e] = slices.DeleteFunc(slices.Clone(l.inv[e]), func(c int) bool { return c == s })
	}
	l.env[s] = 0
}

func (l *ObjectModelLaw) height(s int) int {
	h := 0
	for _, c := range l.inv[s] {
		h = max(h, l.height(c))
	}
	return h + 1
}

func (l *ObjectModelLaw) depth(s int) int {
	d := 0
	for ; s != 0; s = l.env[s] {
		d++
	}
	return d
}

func (l *ObjectModelLaw) cloneStep() {
	if l.n >= omSlots {
		return
	}
	live := l.live()
	got := l.reply("clone", "")
	switch {
	case got == "ok" && live >= omMaxObjects:
		l.failf("clone succeeded with %d live objects, cap %d", live, omMaxObjects)
	case got == "ok":
		l.n++
		l.env, l.inv, l.dead, l.outs = append(l.env, 0), append(l.inv, nil), append(l.dead, false), append(l.outs, 0)
	case got != "capped":
		l.failf("clone: %s", got)
	default: // refused at the soft cap, with one object of slack: the contract does not say whether the master counts
		if live < omMaxObjects-1 {
			l.failf("clone refused with only %d live objects (cap %d)", live, omMaxObjects)
		}
		omTally.capped.Add(1)
	}
}

func (l *ObjectModelLaw) moveStep(s, d int) {
	if s > l.n || d > l.n {
		return
	}
	got := l.reply(fmt.Sprintf("move %d %d", s, d), "")
	if l.dead[s] || (d != 0 && l.dead[d]) {
		omTally.deadUse.Add(1)
		if got != "raise" {
			l.failf("move %d -> %d on a dead object: %s, want a raise", s, d, got)
		}
		return
	}
	if d == l.env[s] {
		if got != "true" {
			l.failf("move %d -> its own environment %d: %s, want true", s, d, got)
		}
		return
	}
	reasons := map[string]bool{}
	for e := d; e != 0; e = l.env[e] {
		if e == s {
			reasons["loop"] = true
		}
	}
	if d != 0 && len(l.inv[d]) >= omMaxContents {
		reasons["full"] = true
	}
	if d != 0 && l.depth(d)+l.height(s)-1 > omDepth { // depth counts containers above an object, so a chain of 17 objects is depth 16
		reasons["deep"] = true
	}
	if len(reasons) == 0 {
		if got != "true" {
			l.failf("move %d -> %d refused (%s) but nothing forbids it", s, d, got)
			return
		}
		l.unlink(s)
		if d != 0 {
			l.env[s] = d
			l.inv[d] = append(l.inv[d], s)
		}
		return
	}
	reason, ok := strings.CutPrefix(got, "false:")
	if !ok || !reasons[reason] {
		l.failf("move %d -> %d: %s, want false with one of %v", s, d, got, reasons)
		return
	}
	for r := range reasons {
		switch r {
		case "loop":
			omTally.loop.Add(1)
		case "full":
			omTally.full.Add(1)
		case "deep":
			omTally.deep.Add(1)
		}
	}
}

func (l *ObjectModelLaw) destructStep(s int) {
	if s > l.n {
		return
	}
	if !l.dead[s] {
		// Spilled contents are not capped, and all_inventory is: keep a state the contract states.
		if e := l.env[s]; e != 0 && len(l.inv[e])-1+len(l.inv[s]) > omMaxContents {
			return
		}
	}
	events, want := "", "false"
	if !l.dead[s] {
		events, want = fmt.Sprintf("r%d;", s), "true"
		e := l.env[s]
		l.unlink(s)
		for _, c := range l.inv[s] {
			l.env[c] = e
			if e != 0 {
				l.inv[e] = append(l.inv[e], c)
			}
		}
		l.inv[s], l.dead[s], l.outs[s] = nil, true, 0
		l.seq = slices.DeleteFunc(l.seq, func(x int) bool { return x == s })
	} else {
		omTally.deadUse.Add(1)
	}
	if got := l.reply(fmt.Sprintf("destruct %d", s), events); got != want {
		l.failf("destruct %d: %s, want %s", s, got, want)
	}
}

func (l *ObjectModelLaw) callStep(s int) {
	if s > l.n {
		return
	}
	got, want := l.reply(fmt.Sprintf("call %d", s), ""), "raise" // dead, or 256 already pending
	if !l.dead[s] && l.outs[s] < omOutCap {
		want = "ok"
		l.outs[s]++
		l.seq = append(l.seq, s)
	}
	if got != want {
		l.failf("call_out on %d: %s, want %s", s, got, want)
	}
}

func (l *ObjectModelLaw) uncallStep(s int) {
	if s > l.n {
		return
	}
	want := "raise"
	if !l.dead[s] {
		want = fmt.Sprint(l.outs[s])
		l.outs[s] = 0
		l.seq = slices.DeleteFunc(l.seq, func(x int) bool { return x == s })
	}
	if got := l.reply(fmt.Sprintf("uncall %d", s), ""); got != want {
		l.failf("remove_call_outs %d: %s, want %s", s, got, want)
	}
}

// floodStep asks for 260 call_outs on one object: 256 may be pending, the rest must raise.
func (l *ObjectModelLaw) floodStep(s int) {
	if s > l.n {
		return
	}
	want := 0
	if !l.dead[s] {
		want = max(0, min(260, omOutCap-l.outs[s]))
		for range want {
			l.seq = append(l.seq, s)
		}
		l.outs[s] += want
		if want < 260 {
			omTally.flood.Add(1)
		}
	}
	if got := l.reply(fmt.Sprintf("flood %d", s), ""); got != fmt.Sprint(want) {
		l.failf("flood %d: %s call_outs accepted, want %d", s, got, want)
	}
}

func (l *ObjectModelLaw) tickStep() {
	l.h.sent[1] = ""
	if err := l.h.fire(); err != nil {
		l.failf("firing call_outs: %v", err)
	}
	var want strings.Builder
	for _, s := range l.seq {
		fmt.Fprintf(&want, "p%d;", s)
	}
	if got := l.h.sent[1]; got != want.String() {
		l.failf("call_outs fired %q, want %q", got, want.String())
	}
	l.h.sent[1], l.seq = "", nil
	clear(l.outs)
}

func (l *ObjectModelLaw) bpStep(op string) {
	switch op {
	case "bpget":
		live := l.live()
		got := l.ask("bpget")
		if got == "capped\n" {
			if l.bp || live < omMaxObjects-1 {
				l.failf("get_object refused with %d live objects (blueprint exists: %v)", live, l.bp)
			}
			omTally.capped.Add(1)
			return
		}
		want := "same\n"
		if !l.bp {
			want = "c;new\n" // create() runs once, before get_object returns
		}
		if got != want {
			l.failf("get_object said %q, want %q", got, want)
		}
		l.bp, l.bps = true, true
	case "bpfind":
		want := "nil"
		if l.bp {
			want = "bp"
		}
		if got := l.reply("bpfind", ""); got != want {
			l.failf("find_object: %s, want %s", got, want)
		}
	case "bpkill":
		want := "none"
		switch {
		case l.bp:
			want = "true"
		case l.bps:
			want = "false" // a dead handle
		}
		if got := l.reply("bpkill", ""); got != want {
			l.failf("destruct blueprint: %s, want %s", got, want)
		}
		l.bp = false
	}
}

func (l *ObjectModelLaw) Actions() []lexlegis.ActionDef {
	slot := lexlegis.In("slot", gen.Int(1, omSlots))
	dest := lexlegis.In("dest", gen.Int(0, omSlots))
	one := func(name string, f func(int)) lexlegis.ActionDef {
		return lexlegis.Action(name, lexlegis.Inputs{slot}, f)
	}
	return []lexlegis.ActionDef{
		lexlegis.Action("clone", lexlegis.Inputs{}, l.cloneStep),
		lexlegis.Action("move", lexlegis.Inputs{slot, dest}, l.moveStep),
		lexlegis.Action("chain", lexlegis.Inputs{}, func() {
			for s := 2; s <= l.n; s++ {
				l.moveStep(s, s-1)
			}
		}),
		one("destruct", l.destructStep),
		one("call_out", l.callStep),
		one("remove_call_outs", l.uncallStep),
		one("flood", l.floodStep),
		lexlegis.Action("tick", lexlegis.Inputs{}, l.tickStep),
		lexlegis.Action("get_object", lexlegis.Inputs{}, func() { l.bpStep("bpget") }),
		lexlegis.Action("find_object", lexlegis.Inputs{}, func() { l.bpStep("bpfind") }),
		lexlegis.Action("destruct_blueprint", lexlegis.Inputs{}, func() { l.bpStep("bpkill") }),
	}
}

func (l *ObjectModelLaw) wantDump() string {
	var t []string
	for s := 1; s <= l.n; s++ {
		if l.dead[s] {
			t = append(t, fmt.Sprintf("%d:dead:false0000000false", s))
			continue
		}
		ids := make([]string, len(l.inv[s]))
		for i, c := range l.inv[s] {
			ids[i] = fmt.Sprint(c)
		}
		t = append(t, fmt.Sprintf("%d:%d:%s", s, l.env[s], strings.Join(ids, ",")))
	}
	return strings.Join(append(t, fmt.Sprintf("bp=%v", l.bp)), " ")
}

func (l *ObjectModelLaw) Check(c *lexlegis.C) {
	c.Verify(l.bad == "", "%s", l.bad)
	got := l.reply("dump", "")
	c.Verify(got == l.wantDump(), "state is\n  %s\nmodel says\n  %s", got, l.wantDump())
	c.Verify(len(l.h.timers) == len(l.seq), "%d call_outs are pending in the host, the model says %d", len(l.h.timers), len(l.seq))
	// An object is in one inventory only, and no one is its own ancestor.
	for s := 1; s <= l.n; s++ {
		in := 0
		for e := 1; e <= l.n; e++ {
			if slices.Contains(l.inv[e], s) {
				in++
			}
		}
		c.Verify(in <= 1, "object %d is in %d inventories", s, in)
		steps := 0
		for e := s; e != 0 && steps <= omSlots; e = l.env[e] {
			steps++
		}
		c.Verify(steps <= omSlots, "containment cycle at %d", s)
	}
}

func TestObjectModelLaw(t *testing.T) {
	lexlegis.Run(t, func() *ObjectModelLaw { return &ObjectModelLaw{} })
}

// The rare cases, as fixed scenarios, so every run reaches them.
func omScenario(t *testing.T, f func(l *ObjectModelLaw)) {
	t.Helper()
	l := &ObjectModelLaw{}
	if err := l.Given(); err != nil {
		t.Fatal(err)
	}
	defer l.AfterRun()
	f(l)
	if l.bad != "" {
		t.Fatal(l.bad)
	}
	if got, want := l.reply("dump", ""), l.wantDump(); got != want {
		t.Fatalf("state is\n  %s\nmodel says\n  %s", got, want)
	}
}

func TestObjectModelRareCases(t *testing.T) {
	omScenario(t, func(l *ObjectModelLaw) { // loop, full, dead use, call_out cap, destruct spill
		for range 6 {
			l.cloneStep()
		}
		l.moveStep(2, 1)
		l.moveStep(1, 2) // loop
		l.moveStep(1, 1) // itself
		l.moveStep(3, 1)
		l.moveStep(4, 1)
		l.moveStep(5, 1) // 1 now holds 2, 3 and 4: full
		l.floodStep(1)
		l.callStep(1) // over the per-object cap
		l.tickStep()
		l.callStep(2)
		l.destructStep(2)
		l.callStep(2) // dead
		l.moveStep(2, 1)
		l.moveStep(1, 2)
		l.destructStep(6)
		l.destructStep(1) // spills its contents to nowhere
	})
	omScenario(t, func(l *ObjectModelLaw) { // a chain of 18 objects is too deep
		for range 18 {
			l.cloneStep()
		}
		for s := 2; s <= 18; s++ {
			l.moveStep(s, s-1)
		}
	})
	omScenario(t, func(l *ObjectModelLaw) { // the object cap, then room again after a destruct
		for range omMaxObjects + 2 {
			l.cloneStep()
		}
		l.destructStep(1)
		l.cloneStep()
	})
	omScenario(t, func(l *ObjectModelLaw) { // a blueprint is one object, and made again after destruct
		l.bpStep("bpfind")
		l.bpStep("bpget")
		l.bpStep("bpget")
		l.bpStep("bpfind")
		l.bpStep("bpkill")
		l.bpStep("bpfind")
		l.bpStep("bpget")
	})
	for what, n := range map[string]int64{"loop": omTally.loop.Load(), "full": omTally.full.Load(), "deep": omTally.deep.Load(),
		"capped": omTally.capped.Load(), "flood": omTally.flood.Load(), "dead use": omTally.deadUse.Load()} {
		if n == 0 {
			t.Errorf("the rare-case scenarios never reached %s", what)
		}
	}
}
