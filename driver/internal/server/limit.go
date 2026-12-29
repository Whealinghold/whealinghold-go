package server

import "sync"

// Limiter caps the connections open at once from one address. It is safe for
// concurrent use. A nil *Limiter allows everything.
type Limiter struct {
	max int
	mu  sync.Mutex
	n   map[string]int
}

// NewLimiter allows limit connections per address. limit <= 0 means no limit (nil).
func NewLimiter(limit int) *Limiter {
	if limit <= 0 {
		return nil
	}
	return &Limiter{max: limit, n: make(map[string]int)}
}

// Acquire counts a connection from ip and reports whether it is allowed. A
// refused connection is not counted.
func (l *Limiter) Acquire(ip string) bool {
	if l == nil {
		return true
	}
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.n[ip] >= l.max {
		return false
	}
	l.n[ip]++
	return true
}

// Release ends a connection that Acquire allowed.
func (l *Limiter) Release(ip string) {
	if l == nil {
		return
	}
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.n[ip] <= 1 {
		delete(l.n, ip) // keeps the map small
		return
	}
	l.n[ip]--
}
