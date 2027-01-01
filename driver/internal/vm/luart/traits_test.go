package luart

import (
	"os"
	"strings"
	"testing"
	"time"

	lua "github.com/yuin/gopher-lua"

	"github.com/Whealinghold/whealinghold-go/driver/internal/vm"
)

// realRT builds a runtime over a copy of the real lib plus extra files.
func realRT(t *testing.T, extra map[string]string) (*Runtime, *recorder, string) {
	t.Helper()
	return realRTTimeout(t, extra, 0)
}

// realRTTimeout is realRT with a limit for one apply (0: the default of 1 s). A test that does a lot
// of work in one apply gives itself more, because a CI runner under -race is several times slower.
func realRTTimeout(t *testing.T, extra map[string]string, limit time.Duration) (*Runtime, *recorder, string) {
	t.Helper()
	dir := t.TempDir()
	if err := os.CopyFS(dir, os.DirFS("../../../../lib")); err != nil {
		t.Fatal(err)
	}
	for name, src := range extra {
		write(t, dir, name, src)
	}
	h := &recorder{sent: map[vm.ConnID]string{}}
	rt, err := New(Config{LibDir: dir, Master: "game/master", Timeout: limit}, h)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { rt.Close() })
	return rt, h, dir
}

// call runs obj:method(args...) under the time limit and returns its result as a string.
func call(rt *Runtime, obj *lua.LTable, method string, args ...lua.LValue) (string, error) {
	var out string
	err := rt.guard(func() error {
		fn, ok := rt.L.GetField(obj, method).(*lua.LFunction)
		if !ok {
			return os.ErrNotExist
		}
		if err := rt.L.CallByParam(lua.P{Fn: fn, NRet: 1, Protect: true}, append([]lua.LValue{obj}, args...)...); err != nil {
			return err
		}
		out = rt.L.Get(-1).String()
		rt.L.Pop(1)
		return nil
	})
	return out, err
}

func mustClone(t *testing.T, rt *Runtime, path string) *lua.LTable {
	t.Helper()
	var obj *lua.LTable
	err := rt.guard(func() (err error) { obj, err = rt.make(path, false); return })
	if err != nil {
		t.Fatalf("clone %s: %v", path, err)
	}
	return obj
}

var traitFiles = map[string]string{
	"t/a.lua":      `local A = {}; function A:hello() return "a" end; function A:shared() return "A" end; return A`,
	"t/b.lua":      `local B = {}; function B:bye() return "b" end; return B`,
	"t/c.lua":      `local C = {}; function C:shared() return "C" end; return C`,
	"t/parent.lua": `local P = {}; function P:from_parent() return "p" end; return P`,
	"t/thing.lua": `local traits = load_object("lode/std/traits")
local Parent = inherit("t/parent")
local Thing = setmetatable({}, {__index = Parent})
function Thing:own() return "own" end
function Thing:hello() return "thing-hello" end
traits.uses(Thing, load_object("t/a"), load_object("t/b"))
return Thing`,
	"t/single.lua": `local traits = load_object("lode/std/traits")
local S = {}
traits.uses(S, load_object("t/b"))
return S`,
	"t/chosen.lua": `local traits = load_object("lode/std/traits")
local X = {}
function X:shared() return "mine" end
traits.uses(X, load_object("t/a"), load_object("t/c"))
return X`,
	"t/clash.lua": `local traits = load_object("lode/std/traits")
local X = {}
traits.uses(X, load_object("t/a"), load_object("t/c"))
return X`,
}

func TestTraitsCompose(t *testing.T) {
	rt, _, _ := realRT(t, traitFiles)
	thing := mustClone(t, rt, "t/thing")
	for method, want := range map[string]string{
		"own":         "own",         // the class's own method
		"hello":       "thing-hello", // the class wins over a trait
		"bye":         "b",           // from the second trait
		"shared":      "A",           // only the first trait has it here
		"from_parent": "p",           // the inherit parent is still searched
	} {
		if got, err := call(rt, thing, method); err != nil || got != want {
			t.Errorf("%s() = %q, %v; want %q", method, got, err, want)
		}
	}
	if got, err := call(rt, mustClone(t, rt, "t/single"), "bye"); err != nil || got != "b" {
		t.Errorf("single trait: %q, %v", got, err)
	}
	if got, err := call(rt, mustClone(t, rt, "t/chosen"), "shared"); err != nil || got != "mine" {
		t.Errorf("a class that defines the clashing method chooses: %q, %v", got, err)
	}
	if err := rt.guard(func() error { _, err := rt.load("t/clash"); return err }); err == nil || !strings.Contains(err.Error(), "'shared'") {
		t.Errorf("two traits defining shared() should be refused: %v", err)
	}
}

// Reloading a trait changes every object that uses it. This is what copying
// functions into the class would get wrong.
func TestTraitSeesReload(t *testing.T) {
	rt, _, dir := realRT(t, traitFiles)
	thing := mustClone(t, rt, "t/thing")
	if got, _ := call(rt, thing, "bye"); got != "b" {
		t.Fatalf("before: %q", got)
	}
	write(t, dir, "t/b.lua", `local B = {}; function B:bye() return "b2" end; return B`)
	if err := rt.Reload("t/b"); err != nil {
		t.Fatal(err)
	}
	if got, err := call(rt, thing, "bye"); err != nil || got != "b2" {
		t.Fatalf("after reloading the trait: %q, %v", got, err)
	}
}

var persistFiles = map[string]string{
	"t/box.lua": `local traits = load_object("lode/std/traits")
local Box = {}
function Box:state_id() return self.id or "box1" end
function Box:on_restore(found, err) send(1, "restored " .. tostring(found) .. " " .. tostring(self:state().n) .. " " .. tostring(err) .. ";") end
traits.uses(Box, load_object("lode/std/persistent"))
return Box`,
	// Another program that picks the same id as t/box.
	"t/twin.lua": `local traits = load_object("lode/std/traits")
local Twin = {}
function Twin:state_id() return "box1" end
traits.uses(Twin, load_object("lode/std/persistent"))
return Twin`,
	"t/evil.lua": `local E = {}
function E:write() save_object("state/box1", {n = 99}) end
function E:peek() list_objects("state/", self, "got") end
function E:got() end
return E`,
}

func TestPersistentTrait(t *testing.T) {
	rt, h, _ := realRT(t, persistFiles)

	box := mustClone(t, rt, "t/box")
	if err := rt.guard(func() error { box.RawSetString("n", lua.LNumber(0)); return nil }); err != nil {
		t.Fatal(err)
	}
	if _, err := call(rt, box, "state"); err != nil {
		t.Fatal(err)
	}
	rt.guard(func() error { // box:state().n = 7
		st := rt.L.GetField(box, "state").(*lua.LFunction)
		rt.L.CallByParam(lua.P{Fn: st, NRet: 1, Protect: true}, box)
		rt.L.SetField(rt.L.Get(-1), "n", lua.LNumber(7))
		rt.L.Pop(1)
		return nil
	})
	if _, err := call(rt, box, "save"); err != nil {
		t.Fatal(err)
	}
	if got := h.docs["state/t/box/box1"]; got != `{"n":7}` {
		t.Fatalf("saved %q", got)
	}

	// A new object with the same id gets the state back; another id finds nothing.
	fresh := mustClone(t, rt, "t/box")
	other := mustClone(t, rt, "t/box")
	rt.guard(func() error { other.RawSetString("id", lua.LString("box2")); return nil })
	call(rt, fresh, "restore")
	call(rt, other, "restore")
	if err := h.flush(); err != nil {
		t.Fatal(err)
	}
	if want := "restored true 7 nil;restored false nil nil;"; h.sent[1] != want {
		t.Fatalf("got %q, want %q", h.sent[1], want)
	}

	// A bad id is an error, not a bad key.
	rt.guard(func() error { other.RawSetString("id", lua.LString("Bad Id")); return nil })
	if _, err := call(rt, other, "save"); err == nil || !strings.Contains(err.Error(), "only a-z") {
		t.Errorf("bad id: %v", err)
	}
}

// Only the trait's file may use "state/" keys, so a builder's object cannot
// overwrite or list another object's state.
func TestPersistentKeysAreProtected(t *testing.T) {
	rt, h, _ := realRT(t, persistFiles)
	box := mustClone(t, rt, "t/box")
	call(rt, box, "save")
	before := h.docs["state/t/box/box1"]

	evil := mustClone(t, rt, "t/evil")
	for _, m := range []string{"write", "peek"} {
		if _, err := call(rt, evil, m); err == nil || !strings.Contains(err.Error(), "permission denied") {
			t.Errorf("builder %s was not refused: %v", m, err)
		}
	}
	if h.docs["state/t/box/box1"] != before {
		t.Fatalf("state changed: %q", h.docs["state/t/box/box1"])
	}
}

// Two programs with the same state_id get different keys, and an object that
// did not come from clone_object cannot save at all.
func TestPersistentIdsDoNotCollide(t *testing.T) {
	rt, h, _ := realRT(t, persistFiles)
	call(rt, mustClone(t, rt, "t/box"), "save")
	call(rt, mustClone(t, rt, "t/twin"), "save")
	if h.docs["state/t/box/box1"] == "" || h.docs["state/t/twin/box1"] == "" {
		t.Fatalf("keys: %v", h.docs)
	}

	// A hand-made object borrowing the trait has no recorded program.
	rt.guard(func() error {
		trait, _ := rt.load("lode/std/persistent")
		fake := rt.L.NewTable()
		rt.L.SetMetatable(fake, trait)
		rt.L.SetField(fake, "state_id", rt.L.NewFunction(func(L *lua.LState) int { L.Push(lua.LString("box1")); return 1 }))
		_, err := call(rt, fake, "save")
		if err == nil || !strings.Contains(err.Error(), "clone_object") {
			t.Errorf("forged object: %v", err)
		}
		return nil
	})
}
