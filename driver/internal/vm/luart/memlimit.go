package luart

import (
	"context"
	"errors"
	"math"
	"runtime"
	"runtime/metrics"
	"time"

	lua "github.com/yuin/gopher-lua"
)

// Defaults: how much the heap may grow during one apply, and how large the whole
// heap may be while lib code runs. The second one catches data that applies keep
// (in globals, objects) adding up over many applies.
const (
	defaultMemory = 256 << 20
	defaultHeap   = 1 << 30
)

// memoryPoll is how often a running apply's heap growth is checked. A single Go
// allocation cannot be interrupted, so the limit is a little soft: the apply ends
// shortly after it passes the limit, not at the byte.
const memoryPoll = 5 * time.Millisecond

var (
	errMemory = errors.New("lib code used too much memory")
	errHeap   = errors.New("the heap is over its limit while lib code ran")
)

// heapBytes is the bytes held by Go heap objects, live or not yet collected.
func heapBytes() int64 {
	s := []metrics.Sample{{Name: "/memory/classes/heap/objects:bytes"}}
	metrics.Read(s)
	// a heap past MaxInt64 bytes is not real; clamp so the conversion cannot wrap
	return int64(min(s[0].Value.Uint64(), math.MaxInt64))
}

// watch ends the apply once the heap has grown by more than limit since base
// (errMemory) or is larger than total (errHeap). The heap holds dead objects until
// the next collection, so a breach is confirmed after a forced collection before it
// counts. Once the kept data alone is over total, every apply that runs longer than
// one poll fails until the lib is fixed or the driver restarted. It returns when
// ctx ends.
func watch(ctx context.Context, cancel context.CancelCauseFunc, base, limit, total int64) {
	t := time.NewTicker(memoryPoll)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-t.C:
			if h := heapBytes(); h-base > limit || h > total {
				runtime.GC()
				switch h = heapBytes(); {
				case h-base > limit:
					cancel(errMemory)
					return
				case h > total:
					cancel(errHeap)
					return
				}
			}
		}
	}
}

// limitStringRep makes string.rep refuse a result larger than limit. It is the one
// library call that builds a huge value in a single step, before watch can look.
func limitStringRep(ls *lua.LState, limit int64) {
	str, ok := ls.GetGlobal("string").(*lua.LTable)
	if !ok {
		return
	}
	orig, ok := str.RawGetString("rep").(*lua.LFunction)
	if !ok {
		return
	}
	str.RawSetString("rep", ls.NewFunction(func(ls *lua.LState) int {
		s, n := ls.CheckString(1), ls.CheckInt64(2)
		if n > 0 && s != "" && n > limit/int64(len(s)) {
			ls.RaiseError("string.rep: result too large")
		}
		ls.Push(orig)
		ls.Push(lua.LString(s))
		ls.Push(lua.LNumber(n))
		ls.Call(2, 1)
		return 1
	}))
}
