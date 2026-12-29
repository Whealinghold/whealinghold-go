package luart

import (
	"runtime"
	"testing"
	"time"

	"github.com/Whealinghold/whealinghold-go/driver/internal/vm"
)

// A closed runtime must be collectable, or repeated test runs (and reloads of the
// driver in one process) pile up live heap until the heap watcher trips.
func TestClosedRuntimeIsCollected(t *testing.T) {
	dir := t.TempDir()
	write(t, dir, "master.lua", `local M = {}
function M:input(id, line) keep = {} for i = 1, 1000000 do keep[i] = {i} end end
function M:connect(id) end
function M:disconnect(id) end
function M:heartbeat() end
return M`)
	gc := func() {
		for range 3 {
			runtime.GC()
			time.Sleep(10 * time.Millisecond) // cleanups run on their own goroutine
		}
	}
	gc()
	base := heapBytes()
	rt, err := New(Config{LibDir: dir, Timeout: 20 * time.Second}, &recorder{sent: map[vm.ConnID]string{}})
	if err != nil {
		t.Fatal(err)
	}
	if err := rt.Input(1, "fill"); err != nil {
		t.Fatal(err)
	}
	if grown := heapBytes() - base; grown < 50<<20 {
		t.Fatalf("test setup: heap grew only %d MiB", grown>>20)
	}
	rt.Close()
	rt = nil
	gc()
	if left := heapBytes() - base; left > 20<<20 {
		t.Errorf("%d MiB still live after Close", left>>20)
	}
}
