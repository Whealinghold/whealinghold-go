package metrics

import (
	"fmt"
	"io"
	"sort"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/Whealinghold/whealinghold-go/driver/internal/hist"
)

// maxSeries bounds one family, so a label that turns out to be unbounded cannot grow
// memory or the scrape without limit. Past it, new label values count under "other".
const maxSeries = 128

// Vec is a family of counters with named labels. Callers pass label values from a small
// fixed set (an enum, an allow-listed host). The zero value is not usable; use NewVec.
type Vec struct {
	names []string
	mu    sync.Mutex
	m     map[string]*atomic.Int64
}

func NewVec(labels ...string) *Vec { return &Vec{names: labels, m: map[string]*atomic.Int64{}} }

func vkey(vals []string) string {
	if len(vals) == 1 {
		return vals[0]
	}
	return strings.Join(vals, "\x00")
}

// Add adds n to the series for vals, one value per label.
func (v *Vec) Add(n int64, vals ...string) {
	k := vkey(vals)
	v.mu.Lock()
	c, ok := v.m[k]
	if !ok {
		if len(v.m) >= maxSeries {
			k = strings.Repeat("other\x00", len(v.names)-1) + "other"
			c = v.m[k]
		}
		if c == nil {
			c = new(atomic.Int64)
			v.m[k] = c
		}
	}
	v.mu.Unlock()
	c.Add(n)
}

// Get is the count of one series, 0 if never added.
func (v *Vec) Get(vals ...string) int64 {
	v.mu.Lock()
	defer v.mu.Unlock()
	if c := v.m[vkey(vals)]; c != nil {
		return c.Load()
	}
	return 0
}

func labelFrag(names []string, key string) string {
	vals := strings.Split(key, "\x00")
	var b strings.Builder
	for i, n := range names {
		if i > 0 {
			b.WriteByte(',')
		}
		val := ""
		if i < len(vals) {
			val = vals[i]
		}
		fmt.Fprintf(&b, `%s="%s"`, n, esc(val))
	}
	return b.String()
}

func (v *Vec) write(w io.Writer, name string, extra ...[2]any) {
	v.mu.Lock()
	keys := make([]string, 0, len(v.m))
	vals := map[string]int64{}
	for k, c := range v.m {
		keys = append(keys, k)
		vals[k] = c.Load()
	}
	v.mu.Unlock()
	sort.Strings(keys)
	for _, k := range keys {
		fmt.Fprintf(w, "%s{%s} %d\n", name, labelFrag(v.names, k), vals[k])
	}
}

// HistVec is a family of duration histograms keyed by one label.
type HistVec struct {
	label  string
	bounds []float64
	mu     sync.Mutex
	m      map[string]*hist.H
}

func NewHistVec(label string, bounds ...float64) *HistVec {
	return &HistVec{label: label, bounds: bounds, m: map[string]*hist.H{}}
}

func (v *HistVec) Observe(val string, d time.Duration) {
	v.mu.Lock()
	h, ok := v.m[val]
	if !ok {
		if len(v.m) >= maxSeries {
			val = "other"
			h = v.m[val]
		}
		if h == nil {
			h = hist.New(v.bounds...)
			v.m[val] = h
		}
	}
	v.mu.Unlock()
	h.Observe(d)
}

func (v *HistVec) write(w io.Writer, name string) {
	v.mu.Lock()
	keys := make([]string, 0, len(v.m))
	hs := map[string]*hist.H{}
	for k, h := range v.m {
		keys = append(keys, k)
		hs[k] = h
	}
	v.mu.Unlock()
	sort.Strings(keys)
	for _, k := range keys {
		hs[k].Write(w, name, fmt.Sprintf(`%s="%s"`, v.label, esc(k)))
	}
}
