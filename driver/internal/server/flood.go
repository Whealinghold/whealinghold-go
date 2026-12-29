package server

import (
	"sync/atomic"
	"time"
)

// Flood is the input rate limit for one connection: a token Bucket that holds up to
// Burst lines and gains Rate lines a second. A nil *Flood means no limit.
type Flood struct {
	Rate  float64 // lines per second
	Burst int
	// Kicks, if set, counts the clients disconnected for flooding.
	Kicks *atomic.Int64
}

// floodKick is how many lines in a row (with no pause long enough to refill the
// Bucket) may be dropped before the client is disconnected.
const floodKick = 100

const (
	floodNotice = "You are sending too much. Slow down.\r\n"
	floodBye    = "Disconnected for flooding.\r\n"
)

// Bucket is one connection's state. Only the reader goroutine uses it.
type Bucket struct {
	f      Flood
	tokens float64
	last   time.Time
	drops  int // lines dropped since the Bucket was last full
}

func NewBucket(f Flood, now time.Time) *Bucket {
	return &Bucket{f: f, tokens: float64(f.Burst), last: now}
}

// Allow reports whether a line arriving at now may go on. A dropped line is counted.
func (b *Bucket) Allow(now time.Time) bool {
	burst := float64(b.f.Burst)
	b.tokens = min(burst, b.tokens+now.Sub(b.last).Seconds()*b.f.Rate)
	b.last = now
	if b.tokens >= burst {
		b.drops = 0 // the client paused: its abuse was not sustained
	}
	if b.tokens < 1 {
		b.drops++
		return false
	}
	b.tokens--
	return true
}
