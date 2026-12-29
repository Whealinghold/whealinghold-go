package store

import (
	"context"
	"log/slog"
	"sync"
	"sync/atomic"
	"time"
)

// Worker lets the game loop use a Store without waiting for it. Save and Load
// only queue a job and return at once. One goroutine runs the jobs in the order
// they were queued, so a Load always sees the Saves made before it. If the
// queue is full the call fails with ErrBusy rather than blocking the loop.
type Worker struct {
	s       Store
	timeout time.Duration
	jobs    chan job
	done    chan struct{}

	failed atomic.Int64 // saves that failed in the store
	busy   atomic.Int64 // jobs refused because the queue was full
	onFail atomic.Pointer[func(key string, err error)]

	mu     sync.RWMutex // guards closed, so Save never sends on a closed channel
	closed bool
}

type job struct {
	key  string
	data []byte
	load func(data []byte, err error)   // set for a Load
	list func(keys []string, err error) // set for a List; with neither, the job is a Save
}

// NewWorker starts the goroutine. depth is how many jobs may wait; timeout
// limits each store call.
func NewWorker(s Store, depth int, timeout time.Duration) *Worker {
	w := &Worker{s: s, timeout: timeout, jobs: make(chan job, depth), done: make(chan struct{})}
	go w.run()
	return w
}

func (w *Worker) run() {
	defer close(w.done)
	for j := range w.jobs {
		ctx, cancel := context.WithTimeout(context.Background(), w.timeout)
		if j.load != nil {
			j.load(w.s.Load(ctx, j.key))
		} else if j.list != nil {
			j.list(w.s.List(ctx, j.key))
		} else if err := w.s.Save(ctx, j.key, j.data); err != nil {
			// The lib was told "queued", so the log has the detail and a handler, if set, tells the lib.
			w.failed.Add(1)
			slog.Error("save failed, data lost", "key", j.key, "err", err)
			if f := w.onFail.Load(); f != nil {
				(*f)(j.key, err)
			}
		}
		cancel()
	}
}

func (w *Worker) enqueue(j job) error {
	check := CheckKey
	if j.list != nil {
		check = CheckPrefix // for a List, key holds the prefix
	}
	if err := check(j.key); err != nil {
		return err
	}
	w.mu.RLock()
	defer w.mu.RUnlock()
	if w.closed {
		return ErrClosed
	}
	select {
	case w.jobs <- j:
		return nil
	default:
		w.busy.Add(1)
		return ErrBusy
	}
}

// OnSaveFail sets a function that runs on the worker goroutine for each save that
// fails in the store (not for a save refused at queue time). Pass nil to remove it.
// It must not block for long.
func (w *Worker) OnSaveFail(fn func(key string, err error)) {
	if fn == nil {
		w.onFail.Store(nil)
		return
	}
	w.onFail.Store(&fn)
}

// Save queues a write. data must not be changed afterwards.
func (w *Worker) Save(key string, data []byte) error {
	if len(data) > MaxData {
		return ErrTooBig
	}
	return w.enqueue(job{key: key, data: data})
}

// Load queues a read. fn runs later on the worker goroutine with the result
// (err is ErrNotFound for a missing key), so it must not block for long.
func (w *Worker) Load(key string, fn func(data []byte, err error)) error {
	return w.enqueue(job{key: key, load: fn})
}

// List queues a listing of the keys that start with prefix. fn runs later on the
// worker goroutine with them sorted (err is ErrTooMany if there are too many).
func (w *Worker) List(prefix string, fn func(keys []string, err error)) error {
	return w.enqueue(job{key: prefix, list: fn})
}

// Close stops taking jobs, finishes the ones queued, and returns. Close the
// Store after this, not before, so no save is lost at shutdown.
func (w *Worker) Close() {
	w.mu.Lock()
	if !w.closed {
		w.closed = true
		close(w.jobs)
	}
	w.mu.Unlock()
	<-w.done
}

// Depth is how many jobs wait in the queue; Failed and Busy count failed saves and
// refused jobs since the start. Safe from any goroutine.
func (w *Worker) Depth() int    { return len(w.jobs) }
func (w *Worker) Failed() int64 { return w.failed.Load() }
func (w *Worker) Busy() int64   { return w.busy.Load() }
