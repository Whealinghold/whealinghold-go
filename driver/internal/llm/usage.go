package llm

import (
	"context"
	"log/slog"
	"sync"
	"time"

	"github.com/Whealinghold/whealinghold-go/driver/internal/store"
)

// UsageStore keeps the daily totals. *store.SQL implements it.
type UsageStore interface {
	LoadUsage(ctx context.Context, day string) (map[string]store.Usage, error)
	AddUsage(ctx context.Context, day, alias string, u store.Usage) error
}

const (
	flushEvery   = time.Second
	flushTimeout = 5 * time.Second
)

type usageKey struct{ day, alias string }

// sink collects usage and writes it on its own goroutine, so the loop and the workers
// never wait for the database. A crash loses at most one flush interval.
type sink struct {
	st   UsageStore
	fail func() // called for each failed write; may be nil
	mu   sync.Mutex
	acc  map[usageKey]store.Usage
	stop chan struct{}
	done chan struct{}
}

func newSink(st UsageStore, fail func()) *sink {
	s := &sink{st: st, fail: fail, acc: map[usageKey]store.Usage{}, stop: make(chan struct{}), done: make(chan struct{})}
	go s.run()
	return s
}

func (s *sink) add(day, alias string, u store.Usage) {
	s.mu.Lock()
	k := usageKey{day, alias}
	o := s.acc[k]
	s.acc[k] = store.Usage{Calls: o.Calls + u.Calls, Prompt: o.Prompt + u.Prompt, Completion: o.Completion + u.Completion}
	s.mu.Unlock()
}

func (s *sink) run() {
	defer close(s.done)
	t := time.NewTicker(flushEvery)
	defer t.Stop()
	for {
		select {
		case <-t.C:
			s.flush()
		case <-s.stop:
			s.flush()
			return
		}
	}
}

// flush writes what is pending. A failed write goes back into the pending set.
func (s *sink) flush() {
	s.mu.Lock()
	batch := s.acc
	s.acc = map[usageKey]store.Usage{}
	s.mu.Unlock()
	for k, u := range batch {
		ctx, cancel := context.WithTimeout(context.Background(), flushTimeout)
		err := s.st.AddUsage(ctx, k.day, k.alias, u)
		cancel()
		if err != nil {
			slog.Warn("llm usage not saved", "alias", k.alias)
			if s.fail != nil {
				s.fail()
			}
			s.add(k.day, k.alias, u)
		}
	}
}

// close stops the goroutine after a last flush. It is bounded by flushTimeout per row.
func (s *sink) close() {
	close(s.stop)
	<-s.done
}
