package luart

import (
	"strings"
	"testing"
	"time"

	lua "github.com/yuin/gopher-lua"
)

// Tests for the throttle key bound and the elevated-role flow. They use the
// world of accounts_lib_test.go.

// A typed name of any length costs one bounded key; the lockout still works
// and never touches a short real name.
func TestHardenThrottleKeyIsBounded(t *testing.T) {
	w := newWorld(t, "", nil)
	long := strings.Repeat("x", 200)
	for range 5 {
		w.svc("fail", lua.LString(long), lua.LString("10.0.0.1"))
	}
	names := w.rt.L.GetField(w.rt.L.GetField(w.accounts(), "throttle"), "names").(*lua.LTable)
	names.ForEach(func(k, _ lua.LValue) {
		if len(k.String()) > 64 {
			t.Errorf("key of %d bytes", len(k.String()))
		}
	})
	if w.svc("locked", lua.LString(long), lua.LString("other")).(lua.LNumber) <= 0 {
		t.Error("long name is not locked")
	}
	if w.svc("locked", lua.LString("xxx"), lua.LString("other")).(lua.LNumber) != 0 {
		t.Error("a short name shares the lock of a long one")
	}
	w.svc("succeeded", lua.LString(long))
	if w.svc("locked", lua.LString(long), lua.LString("other")).(lua.LNumber) != 0 {
		t.Error("succeeded does not clear the capped key")
	}
}

// Through the login: a 200-byte unknown name gets the same reply as a short one.
func TestHardenLongNameSameReply(t *testing.T) {
	w := newWorld(t, "", nil)
	short := probe(w, 21, "nobody", "bad")
	long := probe(w, 22, strings.Repeat("y", 150), "bad")
	if short != long {
		t.Errorf("short %s, long %s", short, long)
	}
}

// Elevated flow: an admin lock set after the password prompt still refuses the
// character, and a wrong password costs the same reply as at login.
func TestHardenElevatedChecks(t *testing.T) {
	w := lockWorld(t, `elevated_roles = { "wizard" },`)
	w.drop(3)
	w.setRole("vic", "vic", "wizard")
	w.connect(6)
	w.line(6, "vic")
	w.pass(6, pw)
	w.take(6)
	w.line(6, "vic")
	w.pass(6, "wrong")
	w.advance(3 * time.Second)
	if got := w.take(6); !failed(got) {
		t.Fatalf("wrong elevated password: %q", got)
	}
	w.line(6, "vic")
	w.passNoPump(6, pw)
	held := w.jobs
	w.jobs = nil
	w.line(1, "/lock vic")
	w.jobs = held
	w.pump()
	w.advance(11 * time.Second)
	if got := w.take(6); strings.Contains(got, "you are vic") {
		t.Errorf("locked account played an elevated character: %q", got)
	}
}
