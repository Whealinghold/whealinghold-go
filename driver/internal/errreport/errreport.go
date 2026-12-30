// Package errreport forwards error-level log records to an external tracker. The
// slog handler only queues a scrubbed Event on a buffered channel; its own
// goroutine sends it through a Sink. A full queue drops the event and counts it, so
// logging never blocks the game loop.
package errreport

import (
	"context"
	"log/slog"
	"regexp"
	"strings"
	"sync"
	"sync/atomic"
	"time"
)

// Event is what a Sink receives: no addresses, secrets or free-form attributes.
type Event struct {
	Time    time.Time
	Message string // the log message, scrubbed
	Apply   string // the lib apply, when the record had one
	File    string // the lib file, when the error text had one
	Err     string // the error text, scrubbed and cut short
}

// Sink delivers one event. It runs on the reporter's goroutine and must honour ctx.
type Sink interface {
	Send(ctx context.Context, e Event) error
}

const (
	queueDepth = 64
	maxErrLen  = 1024
)

// Reporter owns the queue and the sender goroutine.
type Reporter struct {
	sink    Sink
	q       chan Event
	done    chan struct{}
	cancel  context.CancelFunc
	dropped atomic.Int64
	failed  atomic.Int64

	mu     sync.RWMutex // guards closed, so a record never sends on the closed channel
	closed bool
}

// New starts the sender goroutine.
func New(sink Sink) *Reporter {
	ctx, cancel := context.WithCancel(context.Background())
	r := &Reporter{sink: sink, q: make(chan Event, queueDepth), done: make(chan struct{}), cancel: cancel}
	go func() {
		defer close(r.done)
		for e := range r.q {
			if err := r.sink.Send(ctx, e); err != nil {
				r.failed.Add(1) // not logged at error level: that would report itself
				slog.Warn("error report not sent", "err", err)
			}
		}
	}()
	return r
}

// Dropped counts events lost because the queue was full or the reporter was closed.
func (r *Reporter) Dropped() int64 { return r.dropped.Load() }

// Failed counts events the sink could not deliver.
func (r *Reporter) Failed() int64 { return r.failed.Load() }

// Close sends what is queued, waiting at most wait, then stops.
func (r *Reporter) Close(wait time.Duration) {
	r.mu.Lock()
	if !r.closed {
		r.closed = true
		close(r.q)
	}
	r.mu.Unlock()
	t := time.AfterFunc(wait, r.cancel)
	defer t.Stop()
	<-r.done
	r.cancel()
}

func (r *Reporter) enqueue(e Event) {
	r.mu.RLock()
	defer r.mu.RUnlock()
	if r.closed {
		r.dropped.Add(1)
		return
	}
	select {
	case r.q <- e:
	default:
		r.dropped.Add(1)
	}
}

// Handler wraps inner: every record goes to inner, and error-level ones are also reported.
func (r *Reporter) Handler(inner slog.Handler) slog.Handler { return &handler{inner: inner, r: r} }

type handler struct {
	inner slog.Handler
	r     *Reporter
	pre   []slog.Attr
}

func (h *handler) Enabled(ctx context.Context, l slog.Level) bool {
	return l >= slog.LevelError || h.inner.Enabled(ctx, l)
}

func (h *handler) Handle(ctx context.Context, rec slog.Record) error {
	if rec.Level >= slog.LevelError {
		e := Event{Time: rec.Time, Message: scrub(rec.Message)}
		take := func(a slog.Attr) {
			switch a.Key { // an allow list: any other attribute may hold personal data
			case "apply":
				e.Apply = scrub(a.Value.String())
			case "err":
				raw := a.Value.String()
				if f, _, _ := strings.Cut(raw, ":"); libFile.MatchString(f) { // before scrubbing: ":12:" looks like an address
					e.File = f
				}
				e.Err = scrub(raw)
			}
		}
		for _, a := range h.pre {
			take(a)
		}
		rec.Attrs(func(a slog.Attr) bool { take(a); return true })
		// A hidden-input handler's error may quote the line the player typed.
		if e.Apply == "secret" {
			e.Err, e.File = "(withheld)", ""
		}
		h.r.enqueue(e)
	}
	if h.inner.Enabled(ctx, rec.Level) {
		return h.inner.Handle(ctx, rec)
	}
	return nil
}

func (h *handler) WithAttrs(as []slog.Attr) slog.Handler {
	return &handler{inner: h.inner.WithAttrs(as), r: h.r, pre: append(h.pre[:len(h.pre):len(h.pre)], as...)}
}

func (h *handler) WithGroup(name string) slog.Handler {
	return &handler{inner: h.inner.WithGroup(name), r: h.r, pre: h.pre}
}

// libFile matches a lib path such as "lode/daemons/login.lua".
var libFile = regexp.MustCompile(`^[\w./-]+\.lua$`)

var (
	ipv4     = regexp.MustCompile(`\b\d{1,3}(\.\d{1,3}){3}\b(:\d+)?`)
	ipv6     = regexp.MustCompile(`(?i)(?:[0-9a-f]{1,4}:){2,7}[0-9a-f]{1,4}\b|(?:[0-9a-f]{1,4}:)*:(?::?[0-9a-f]{1,4})+\b`)
	secret   = regexp.MustCompile(`(?i)(password|passwd|secret|token|key|dsn|authorization)(["']?\s*[:=]\s*)\S+`)
	userinfo = regexp.MustCompile(`://[^/@\s]+@`)
	email    = regexp.MustCompile(`[\w.+-]+@[\w-]+(\.[\w-]+)+`)
)

// scrub removes addresses, e-mail addresses and key=value secrets, and cuts the text short.
func scrub(s string) string {
	s = ipv4.ReplaceAllString(s, "[addr]")
	s = ipv6.ReplaceAllString(s, "[addr]")
	s = userinfo.ReplaceAllString(s, "://[hidden]@")
	s = email.ReplaceAllString(s, "[email]")
	s = secret.ReplaceAllString(s, "${1}${2}[hidden]")
	if len(s) > maxErrLen {
		s = strings.ToValidUTF8(s[:maxErrLen], "")
	}
	return s
}
