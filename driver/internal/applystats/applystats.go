// Package applystats times lib applies by lib file and function. It keeps a bounded
// table (so builder code cannot grow it), logs applies slower than a threshold, and
// gives a snapshot that a metrics endpoint can read from any goroutine.
package applystats

import (
	"log/slog"
	"sort"
	"sync"
	"sync/atomic"
	"time"
)

// MaxKeys bounds the table. Keys past it are counted under OtherKey.
const (
	MaxKeys  = 256
	OtherKey = "(other)"
)

// Entry is the totals for one key, such as "std/login.lua:input".
type Entry struct {
	Key   string
	Count int64
	Total time.Duration
	Max   time.Duration
}

// Stats is safe for concurrent use. A nil *Stats records nothing.
type Stats struct {
	slow  time.Duration // log applies at least this long; 0 means never
	slows atomic.Int64  // applies at least slow long
	mu    sync.Mutex
	m     map[string]*Entry
}

// New makes a Stats that logs a warning for any apply of at least slow (0 means off).
func New(slow time.Duration) *Stats { return &Stats{slow: slow, m: map[string]*Entry{}} }

// Record adds one apply of length d under key.
func (s *Stats) Record(key string, d time.Duration) {
	if s == nil {
		return
	}
	if s.slow > 0 && d >= s.slow {
		s.slows.Add(1)
		slog.Warn("slow apply", "apply", key, "took", d, "threshold", s.slow)
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	e := s.m[key]
	if e == nil {
		if len(s.m) >= MaxKeys {
			key = OtherKey
			e = s.m[key]
		}
		if e == nil {
			e = &Entry{Key: key}
			s.m[key] = e
		}
	}
	e.Count++
	e.Total += d
	e.Max = max(e.Max, d)
}

// Snapshot is a copy of the table, the slowest total first.
func (s *Stats) Snapshot() []Entry {
	if s == nil {
		return nil
	}
	s.mu.Lock()
	out := make([]Entry, 0, len(s.m))
	for _, e := range s.m {
		out = append(out, *e)
	}
	s.mu.Unlock()
	sort.Slice(out, func(i, j int) bool {
		return out[i].Total > out[j].Total || out[i].Total == out[j].Total && out[i].Key < out[j].Key
	})
	return out
}

// Slow is how many applies took at least the threshold.
func (s *Stats) Slow() int64 {
	if s == nil {
		return 0
	}
	return s.slows.Load()
}
