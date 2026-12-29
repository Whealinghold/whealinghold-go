// Package hist is a fixed-bucket duration histogram made of atomics, so the game
// loop (or any goroutine) can record into it without a lock and a scrape can read it.
package hist

import (
	"fmt"
	"io"
	"sort"
	"sync/atomic"
	"time"
)

// H counts observations per bucket. The zero value is not usable; use New. A nil *H
// ignores Observe and writes nothing.
type H struct {
	bounds []float64 // upper bounds in seconds, ascending; the last bucket is +Inf
	counts []atomic.Int64
	sumNs  atomic.Int64
}

// New makes a histogram with the given ascending upper bounds in seconds.
func New(bounds ...float64) *H {
	return &H{bounds: bounds, counts: make([]atomic.Int64, len(bounds)+1)}
}

// Observe records one duration.
func (h *H) Observe(d time.Duration) {
	if h == nil {
		return
	}
	h.counts[sort.SearchFloat64s(h.bounds, d.Seconds())].Add(1) // first bound >= d: Prometheus "le"
	h.sumNs.Add(int64(d))
}

// Count is the number of observations.
func (h *H) Count() (n int64) {
	if h == nil {
		return 0
	}
	for i := range h.counts {
		n += h.counts[i].Load()
	}
	return n
}

// Write emits the _bucket, _sum and _count samples for name. labels is a label
// fragment such as `op="save"`, or empty. The caller writes the HELP and TYPE lines.
func (h *H) Write(w io.Writer, name, labels string) {
	if h == nil {
		return
	}
	sep := ""
	if labels != "" {
		sep = ","
	}
	var cum int64
	for i := range h.counts {
		cum += h.counts[i].Load()
		le := "+Inf"
		if i < len(h.bounds) {
			le = fmt.Sprintf("%g", h.bounds[i])
		}
		fmt.Fprintf(w, "%s_bucket{%s%sle=\"%s\"} %d\n", name, labels, sep, le, cum)
	}
	lb := ""
	if labels != "" {
		lb = "{" + labels + "}"
	}
	fmt.Fprintf(w, "%s_sum%s %g\n%s_count%s %d\n", name, lb, float64(h.sumNs.Load())/1e9, name, lb, cum)
}
