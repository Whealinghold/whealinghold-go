package hist

import (
	"strings"
	"testing"
	"time"
)

func TestObserveAndWrite(t *testing.T) {
	h := New(0.01, 0.1)
	h.Observe(5 * time.Millisecond)
	h.Observe(10 * time.Millisecond) // on the bound: le is inclusive
	h.Observe(50 * time.Millisecond)
	h.Observe(time.Second)
	var b strings.Builder
	h.Write(&b, "x_seconds", `op="a"`)
	for _, want := range []string{
		`x_seconds_bucket{op="a",le="0.01"} 2`, `x_seconds_bucket{op="a",le="0.1"} 3`,
		`x_seconds_bucket{op="a",le="+Inf"} 4`, `x_seconds_count{op="a"} 4`, `x_seconds_sum{op="a"} 1.065`,
	} {
		if !strings.Contains(b.String(), want) {
			t.Errorf("missing %q in\n%s", want, b.String())
		}
	}
	var nilH *H
	nilH.Observe(time.Second) // must not panic
	if nilH.Count() != 0 {
		t.Error("nil count")
	}
}
