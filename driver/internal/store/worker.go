package store

import (
	"context"
	"errors"
	"log/slog"
	"sync"
	"sync/atomic"
	"time"

	"github.com/Whealinghold/whealinghold-go/driver/internal/hist"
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

	failed     atomic.Int64 // saves that failed in the store
	loadFailed atomic.Int64 // loads and lists that failed for a reason other than a missing key
	dur        [3]*hist.H   // how long each store call took, by Op
	busy       atomic.Int64 // jobs refused because the queue was full
	wait       *hist.H      // how long jobs sat in the queue
	bytes      atomic.Int64 // data bytes handed to saves
	timeouts   [3]atomic.Int64
	onFail     atomic.Pointer[func(key string, err error)]

	mu     sync.RWMutex // guards closed, so Save never sends on a closed channel
	closed bool
}

type job struct {
	key    string
	data   []byte
	queued time.Time
	load   func(data []byte, err error)   // set for a Load
	list   func(keys []string, err error) // set for a List; with neither, the job is a Save
}

// NewWorker starts the goroutine. depth is how many jobs may wait; timeout
// limits each store call.
func NewWorker(s Store, depth int, timeout time.Duration) *Worker {
	w := &Worker{s: s, timeout: timeout, wait: hist.New(0.001, 0.005, 0.01, 0.05, 0.1, 0.5, 1, 5), jobs: make(chan job, depth), done: make(chan struct{})}
	for i := range w.dur {
		w.dur[i] = hist.New(0.001, 0.005, 0.01, 0.05, 0.1, 0.5, 1, 5) // the call timeout is 5s by default
	}
	go w.run()
	return w
}

func (w *Worker) run() {
	defer close(w.done)
	for j := range w.jobs {
		ctx, cancel := context.WithTimeout(context.Background(), w.timeout)
		start := time.Now()
		w.wait.Observe(start.Sub(j.queued))
		if j.load != nil {
			data, err := w.s.Load(ctx, j.key)
			w.finish(OpLoad, start, err)
			j.load(data, err)
		} else if j.list != nil {
			keys, err := w.s.List(ctx, j.key)
			w.finish(OpList, start, err)
			j.list(keys, err)
		} else if err := w.s.Save(ctx, j.key, j.data); err != nil {
			w.dur[OpSave].Observe(time.Since(start))
			w.timedOut(OpSave, err)
			// The lib was told "queued", so the log has the detail and a handler, if set, tells the lib.
			w.failed.Add(1)
			slog.Error("save failed, data lost", "key", j.key, "err", err)
			if f := w.onFail.Load(); f != nil {
				(*f)(j.key, err)
			}
		} else {
			w.dur[OpSave].Observe(time.Since(start))
		}
		cancel()
	}
}

// Op names a kind of store call, for the duration histograms.
type Op int

const (
	OpSave Op = iota
	OpLoad
	OpList
)

// String is the label value used in metrics.
func (o Op) String() string { return [...]string{"save", "load", "list"}[o] }

// finish records a load or list: its time, and a failure unless the key was just missing.
func (w *Worker) finish(op Op, start time.Time, err error) {
	w.dur[op].Observe(time.Since(start))
	w.timedOut(op, err)
	if err != nil && !errors.Is(err, ErrNotFound) {
		w.loadFailed.Add(1)
	}
}

func (w *Worker) timedOut(op Op, err error) {
	if errors.Is(err, context.DeadlineExceeded) {
		w.timeouts[op].Add(1)
	}
}

// Wait is the histogram of how long jobs waited in the queue. SavedBytes counts the data
// handed to saves, Timeouts the calls of kind op that hit the call timeout.
func (w *Worker) Wait() *hist.H        { return w.wait }
func (w *Worker) SavedBytes() int64    { return w.bytes.Load() }
func (w *Worker) Timeouts(op Op) int64 { return w.timeouts[op].Load() }

// Durations is the histogram of how long calls of kind op took. Safe from any goroutine.
func (w *Worker) Durations(op Op) *hist.H { return w.dur[op] }

// LoadFailed counts loads and lists that failed for a reason other than a missing key.
func (w *Worker) LoadFailed() int64 { return w.loadFailed.Load() }

// Cap is how many jobs may wait.
func (w *Worker) Cap() int { return cap(w.jobs) }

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
	j.queued = time.Now()
	select {
	case w.jobs <- j:
		w.bytes.Add(int64(len(j.data)))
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
