package applystats

import (
	"fmt"
	"testing"
	"time"
)

func TestBoundedAndTotals(t *testing.T) {
	s := New(0)
	for i := range MaxKeys + 50 {
		s.Record(fmt.Sprintf("f%d.lua:x", i), time.Millisecond)
	}
	s.Record("f0.lua:x", 5*time.Millisecond)
	snap := s.Snapshot()
	if len(snap) != MaxKeys+1 { // the table plus (other)
		t.Fatalf("got %d keys", len(snap))
	}
	var n int64
	var f0 Entry
	for _, e := range snap {
		n += e.Count
		if e.Key == "f0.lua:x" {
			f0 = e
		}
		if e.Key == OtherKey && e.Count != 50 {
			t.Fatalf("other = %d", e.Count)
		}
	}
	if n != MaxKeys+51 || f0.Max != 5*time.Millisecond || f0.Count != 2 {
		t.Fatalf("n=%d f0=%+v", n, f0)
	}
	var nilStats *Stats
	nilStats.Record("x", 1) // must not panic
}
