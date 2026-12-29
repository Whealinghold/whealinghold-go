package luart

import (
	"strings"
	"testing"
	"time"

	"github.com/Whealinghold/whealinghold-go/driver/internal/vm"
)

const hogMaster = `local M = {}
function M:input(id, line)
  if line == "rep" then local s = string.rep("x", 1e9) end
  if line == "double" then local s = "x" ; while true do s = s .. s end end
  if line == "table" then local t = {} ; local i = 0 ; while true do i = i + 1 ; t[i] = {i} end end
  if line == "churn" then for i = 1, 2000 do local s = string.rep("y", 100000) end send(id, "churned") end
  if line == "leak" then keep = {} ; local i = 0 ; while true do i = i + 1 ; keep[i] = {i} end end
  if line == "ok" then send(id, string.rep("ab", 3)) end
end
function M:connect(id) end
function M:disconnect(id) end
function M:heartbeat() end
return M`

func TestMemoryLimit(t *testing.T) {
	dir := t.TempDir()
	write(t, dir, "master.lua", hogMaster)
	h := &recorder{sent: map[vm.ConnID]string{}}
	rt, err := New(Config{LibDir: dir, Timeout: 20 * time.Second, Memory: 64 << 20}, h)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { rt.Close() })

	for line, want := range map[string]string{
		"rep":    "result too large",
		"double": "too much memory",
		"table":  "too much memory",
	} {
		start := time.Now()
		if err := rt.Input(1, line); err == nil || !strings.Contains(err.Error(), want) {
			t.Fatalf("%s: err = %v, want %q", line, err, want)
		}
		if time.Since(start) > 15*time.Second {
			t.Fatalf("%s: took %v", line, time.Since(start))
		}
	}

	// Lots of short-lived garbage is not "using memory", and the runtime still works.
	for _, line := range []string{"churn", "ok"} {
		if err := rt.Input(2, line); err != nil {
			t.Fatalf("%s: %v", line, err)
		}
	}
	if h.sent[2] != "churnedababab" {
		t.Fatalf("sent %q", h.sent[2])
	}
}

// Data an apply keeps counts too: a leak into a global ends on the total-heap limit,
// not the per-apply one, and short applies still run afterwards.
func TestHeapLimit(t *testing.T) {
	dir := t.TempDir()
	write(t, dir, "master.lua", hogMaster)
	h := &recorder{sent: map[vm.ConnID]string{}}
	rt, err := New(Config{LibDir: dir, Timeout: 30 * time.Second, Memory: 4 << 30, Heap: heapBytes() + 48<<20}, h)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { rt.Close() })

	if err := rt.Input(1, "leak"); err == nil || !strings.Contains(err.Error(), "heap is over") {
		t.Fatalf("leak: err = %v", err)
	}
	if err := rt.Input(1, "ok"); err != nil || h.sent[1] != "ababab" {
		t.Fatalf("after the leak: %v, %q", err, h.sent[1])
	}
}

// A per-apply memory kill reaches OnAbort as "memory".
func TestMemoryAbortReported(t *testing.T) {
	dir := t.TempDir()
	write(t, dir, "master.lua", hogMaster)
	var got []string
	h := &recorder{sent: map[vm.ConnID]string{}}
	rt, err := New(Config{LibDir: dir, Timeout: 20 * time.Second, Memory: 64 << 20, OnAbort: func(r string) { got = append(got, r) }}, h)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { rt.Close() })
	if err := rt.Input(1, "table"); err == nil {
		t.Fatal("want a memory error")
	}
	if len(got) != 1 || got[0] != "memory" {
		t.Fatalf("aborts %v, want [memory]", got)
	}
}
