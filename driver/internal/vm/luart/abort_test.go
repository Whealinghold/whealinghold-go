package luart

import (
	"errors"
	"testing"
	"time"

	lua "github.com/yuin/gopher-lua"

	"github.com/Whealinghold/whealinghold-go/driver/internal/vm"
)

// OnAbort hears why an apply was stopped: a timeout, a lib panic-free error is not an abort.
func TestOnAbortReasons(t *testing.T) {
	dir := t.TempDir()
	write(t, dir, "master.lua", `local M = {}
function M:input(id, line)
  if line == "spin" then while true do end end
  if line == "err" then error("plain lib error") end
end
function M:connect(id) end
function M:disconnect(id) end
function M:heartbeat() end
return M`)
	var got []string
	h := &recorder{sent: map[vm.ConnID]string{}}
	rt, err := New(Config{LibDir: dir, Timeout: 100 * time.Millisecond, OnAbort: func(r string) { got = append(got, r) }}, h)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { rt.Close() })
	if err := rt.Input(1, "err"); err == nil {
		t.Fatal("want a lib error")
	}
	if len(got) != 0 {
		t.Fatalf("an ordinary error() is not an abort: %v", got)
	}
	if err := rt.Input(1, "spin"); err == nil {
		t.Fatal("want a timeout")
	}
	if len(got) != 1 || got[0] != "timeout" {
		t.Fatalf("aborts %v, want [timeout]", got)
	}
}

// An error that merely returns after the deadline is not a timeout abort.
func TestLateOrdinaryErrorIsNotTimeout(t *testing.T) {
	var got []string
	rt := &Runtime{timeout: 20 * time.Millisecond, memory: 1 << 30, heap: 1 << 40, L: lua.NewState(), onAbort: func(r string) { got = append(got, r) }}
	defer rt.L.Close()
	_ = rt.guard(func() error { time.Sleep(60 * time.Millisecond); return errors.New("plain") })
	if len(got) != 0 {
		t.Fatalf("aborts %v, want none", got)
	}
}
