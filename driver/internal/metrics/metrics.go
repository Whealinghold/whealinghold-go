// Package metrics holds the driver's counters and serves them over HTTP: Prometheus
// text at /metrics and a liveness check at /healthz. The loop only does atomic adds
// and stores; the HTTP server runs on its own goroutines and reads them, so it can
// never block the game loop.
package metrics

import (
	"context"
	"fmt"
	"io"
	"net"
	"net/http"
	"runtime"
	"strings"
	"sync/atomic"
	"time"

	"github.com/Whealinghold/whealinghold-go/driver/internal/applystats"
	"github.com/Whealinghold/whealinghold-go/driver/internal/store"
)

// Set is the counters the game loop and server update. Fields are atomics, so any
// goroutine may read them. Beat is the time of the loop's last heartbeat tick, in
// Unix nanoseconds; NewSet starts it at now so a fresh driver is healthy.
type Set struct {
	Conns       atomic.Int64 // gauge: clients connected now
	ConnsTotal  atomic.Int64 // clients that connected, including refused ones
	Events      atomic.Int64 // network events the loop handled
	Applies     atomic.Int64
	ApplyErrors atomic.Int64
	CallOuts    atomic.Int64 // gauge: pending call_outs
	WorkBusy    atomic.Int64 // Work calls refused because the pool queue was full
	HTTPCalls   atomic.Int64 // http_request calls that ran
	HTTPDenied  atomic.Int64 // ... refused by the host or address policy
	HTTPFailed  atomic.Int64 // ... that ended in any error, denied ones included
	FloodDrops  atomic.Int64 // clients disconnected for flooding
	IdleKicks   atomic.Int64
	BanRefusals atomic.Int64 // clients valid_connect refused
	Beat        atomic.Int64
}

func NewSet() *Set {
	s := new(Set)
	s.Beat.Store(time.Now().UnixNano())
	return s
}

// Sources are the other places figures come from. Any may be nil.
type Sources struct {
	Set     *Set
	Stats   *applystats.Stats
	Store   *store.Worker
	Tracker interface{ Dropped() int64 } // the error reporter's drop count
	// Heartbeat is the loop's tick; /healthz fails when Beat is older than 3 ticks.
	Heartbeat time.Duration
}

// Healthy reports whether the loop ticked recently, and how long ago.
func (s Sources) Healthy(now time.Time) (bool, time.Duration) {
	age := now.Sub(time.Unix(0, s.Set.Beat.Load()))
	return age <= 3*s.Heartbeat, age
}

func esc(s string) string {
	// Prometheus label values must be valid UTF-8; one bad byte makes a scraper reject the whole scrape.
	return strings.NewReplacer(`\`, `\\`, `"`, `\"`, "\n", `\n`).Replace(strings.ToValidUTF8(s, "\uFFFD"))
}

// Write renders the Prometheus text exposition. Labels are only apply keys, which
// applystats bounds to MaxKeys+1.
func (s Sources) Write(w io.Writer) {
	m := func(name, typ, help string, v any) {
		fmt.Fprintf(w, "# HELP %s %s\n# TYPE %s %s\n%s %v\n", name, help, name, typ, name, v)
	}
	c, g := "counter", "gauge"
	set := s.Set
	m("wheal_connections", g, "Clients connected now.", set.Conns.Load())
	m("wheal_connections_total", c, "Clients that connected, including refused ones.", set.ConnsTotal.Load())
	m("wheal_events_total", c, "Network events handled by the game loop.", set.Events.Load())
	m("wheal_applies_total", c, "Lib applies run.", set.Applies.Load())
	m("wheal_apply_errors_total", c, "Lib applies that failed.", set.ApplyErrors.Load())
	if s.Stats != nil {
		m("wheal_slow_applies_total", c, "Lib applies slower than -slow-apply.", s.Stats.Slow())
		fmt.Fprint(w, "# HELP wheal_apply_seconds_total Time spent in lib applies, by lib file and function.\n# TYPE wheal_apply_seconds_total counter\n")
		snap := s.Stats.Snapshot()
		for _, e := range snap {
			fmt.Fprintf(w, "wheal_apply_seconds_total{apply=\"%s\"} %g\n", esc(e.Key), e.Total.Seconds())
		}
		fmt.Fprint(w, "# HELP wheal_apply_calls_total Lib applies run, by lib file and function.\n# TYPE wheal_apply_calls_total counter\n")
		for _, e := range snap {
			fmt.Fprintf(w, "wheal_apply_calls_total{apply=\"%s\"} %d\n", esc(e.Key), e.Count)
		}
	}
	if s.Store != nil {
		m("wheal_save_queue_depth", g, "Store jobs waiting.", s.Store.Depth())
		m("wheal_save_failures_total", c, "Saves that failed in the database; the data was lost.", s.Store.Failed())
		m("wheal_store_busy_total", c, "Store calls refused because the queue was full.", s.Store.Busy())
	}
	m("wheal_work_busy_total", c, "Work calls refused because the pool queue was full.", set.WorkBusy.Load())
	m("wheal_http_requests_total", c, "Outbound http_request calls that ran.", set.HTTPCalls.Load())
	m("wheal_http_denied_total", c, "Outbound http_request calls refused by the host or address policy.", set.HTTPDenied.Load())
	m("wheal_http_failures_total", c, "Outbound http_request calls that ended in an error, denied ones included.", set.HTTPFailed.Load())
	m("wheal_flood_disconnects_total", c, "Clients disconnected for flooding.", set.FloodDrops.Load())
	m("wheal_idle_disconnects_total", c, "Clients disconnected for being idle.", set.IdleKicks.Load())
	m("wheal_refused_connections_total", c, "Clients refused by valid_connect.", set.BanRefusals.Load())
	m("wheal_call_outs_pending", g, "Pending call_outs.", set.CallOuts.Load())
	if s.Tracker != nil {
		m("wheal_tracker_dropped_total", c, "Error reports dropped because the tracker queue was full.", s.Tracker.Dropped())
	}
	var ms runtime.MemStats
	runtime.ReadMemStats(&ms)
	m("wheal_heap_bytes", g, "Go heap in use.", ms.HeapAlloc)
	_, age := s.Healthy(time.Now())
	m("wheal_loop_heartbeat_age_seconds", g, "Seconds since the game loop last ticked.", age.Seconds())
}

// Handler serves /metrics and /healthz.
func (s Sources) Handler() http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /metrics", func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "text/plain; version=0.0.4")
		s.Write(w)
	})
	mux.HandleFunc("GET /healthz", func(w http.ResponseWriter, _ *http.Request) {
		ok, age := s.Healthy(time.Now())
		if !ok {
			w.WriteHeader(http.StatusServiceUnavailable)
			fmt.Fprintf(w, "game loop stalled: no heartbeat for %v\n", age.Round(time.Millisecond))
			return
		}
		fmt.Fprintln(w, "ok")
	})
	return mux
}

// Serve listens on ln until ctx ends. Timeouts keep a slow scraper from holding a goroutine.
func Serve(ctx context.Context, ln net.Listener, s Sources) error {
	srv := &http.Server{Handler: s.Handler(), ReadHeaderTimeout: 5 * time.Second, WriteTimeout: 10 * time.Second}
	go func() { <-ctx.Done(); srv.Close() }()
	if err := srv.Serve(ln); err != http.ErrServerClosed {
		return err
	}
	return nil
}
