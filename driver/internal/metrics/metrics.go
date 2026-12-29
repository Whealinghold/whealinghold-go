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
	"sort"
	"strings"
	"sync/atomic"
	"time"

	"github.com/Whealinghold/whealinghold-go/driver/internal/applystats"
	"github.com/Whealinghold/whealinghold-go/driver/internal/hist"
	"github.com/Whealinghold/whealinghold-go/driver/internal/store"
)

// Set is the counters the game loop and server update. Fields are atomics, so any
// goroutine may read them. Beat is the time of the loop's last heartbeat tick, in
// Unix nanoseconds; NewSet starts it at now so a fresh driver is healthy.
type Set struct {
	Conns       atomic.Int64 // gauge: clients connected now
	ConnsTotal  atomic.Int64 // clients that reached the game loop, valid_connect refusals included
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

	PerIPRefusals atomic.Int64 // clients refused at accept by the per-address limit
	SlowDrops     atomic.Int64 // clients dropped because their output buffer was full

	// Applies the runtime killed, by reason; they are also counted in ApplyErrors.
	AbortTimeout, AbortMemory, AbortHeap, AbortPanic atomic.Int64

	MCCPStarts    atomic.Int64 // MCCP2 sessions started
	OutPlain      atomic.Int64 // bytes written to sockets outside a compressed stream
	OutZlib       atomic.Int64 // bytes written to sockets inside MCCP2 streams (after compression)
	OutZlibRaw    atomic.Int64 // the same text before compression, so raw/zlib is the ratio
	InBytes       atomic.Int64 // bytes read from sockets
	MSSPRequests  atomic.Int64
	GMCPInOK      atomic.Int64 // client GMCP messages passed to the lib
	GMCPInDropped atomic.Int64 // ... refused for a bad package name or body
	GMCPOutOK     atomic.Int64 // lib GMCP messages queued to a client
	GMCPOutDrop   atomic.Int64 // ... not sent: client did not ask for the package, or was dropped

	HTTPInFlight   atomic.Int64 // gauge: outbound requests being made now
	HTTPRejectRate atomic.Int64 // calls refused by the per-host rate limit
	HTTPRejectConc atomic.Int64 // ... by the concurrency cap
	HTTPRejectQ    atomic.Int64 // ... because the wait queue was full
	HTTPDur        *hist.H      // seconds per outbound call, denied and failed ones included

	EventsQueue atomic.Int64 // gauge: network events waiting for the loop
	EventsCap   atomic.Int64 // capacity of that queue
	LogWarn     atomic.Int64 // log records at WARN
	LogError    atomic.Int64 // log records at ERROR and above

	Start int64 // Unix seconds the driver started
	// StopAt is when a countdown ends, in Unix nanoseconds; 0 means no stop is under way.
	StopAt atomic.Int64
	// Loading is true while the lib loads. /healthz allows it for LoadGrace (a slow load is not a stall) and /readyz refuses it.
	Loading atomic.Bool
}

func NewSet() *Set {
	s := &Set{Start: time.Now().Unix(), HTTPDur: hist.New(0.01, 0.025, 0.05, 0.1, 0.25, 0.5, 1, 2.5, 5, 10)}
	s.Beat.Store(time.Now().UnixNano())
	return s
}

// Abort counts an apply the runtime killed. reason is "timeout", "memory", "heap" or "panic".
func (s *Set) Abort(reason string) {
	switch reason {
	case "timeout":
		s.AbortTimeout.Add(1)
	case "memory":
		s.AbortMemory.Add(1)
	case "heap":
		s.AbortHeap.Add(1)
	case "panic":
		s.AbortPanic.Add(1)
	}
}

// Sources are the other places figures come from. Any may be nil.
type Sources struct {
	Set     *Set
	Stats   *applystats.Stats
	Store   *store.Worker
	Tracker interface {
		Dropped() int64
		Failed() int64
	} // the error reporter's drop and send-failure counts
	// Heartbeat is the loop's tick; /healthz fails when Beat is older than 3 ticks.
	Heartbeat time.Duration
	Version   string // the driver version, for wheal_build_info
	HeapLimit int64  // bytes, for wheal_heap_limit_bytes; 0 omits it
}

// LoadGrace is how long /healthz tolerates a lib load; past it a hung load is unhealthy.
const LoadGrace = 2 * time.Minute

// Healthy reports whether the loop ticked recently, and how long ago. While the lib
// loads the loop is not ticking yet, so it is healthy for up to LoadGrace since the last beat.
func (s Sources) Healthy(now time.Time) (bool, time.Duration) {
	age := now.Sub(time.Unix(0, s.Set.Beat.Load()))
	return (s.Set.Loading.Load() && age <= LoadGrace) || age <= 3*s.Heartbeat, age
}

// Ready reports whether to route traffic here, and why not. Unlike Healthy it is
// false while the lib loads, while a shutdown countdown runs, and when the store queue is full.
func (s Sources) Ready() (ready bool, why string) {
	switch {
	case s.Set.Loading.Load():
		return false, "loading the lib"
	case s.Set.StopAt.Load() != 0:
		return false, "shutting down"
	case s.Store != nil && s.Store.Cap() > 0 && s.Store.Depth() >= s.Store.Cap():
		return false, "store queue full"
	}
	return true, ""
}

func esc(s string) string {
	// Prometheus label values must be valid UTF-8; one bad byte makes a scraper reject the whole scrape.
	return strings.NewReplacer(`\`, `\\`, `"`, `\"`, "\n", `\n`).Replace(strings.ToValidUTF8(s, "\uFFFD"))
}

// Write renders the Prometheus text exposition. Every label has a fixed set of
// values (reason, op, level, direction, outcome, compressed, version, go_version)
// except apply, whose values applystats bounds to MaxKeys+1.
func (s Sources) Write(w io.Writer) {
	head := func(name, typ, help string) {
		fmt.Fprintf(w, "# HELP %s %s\n# TYPE %s %s\n", name, help, name, typ)
	}
	m := func(name, typ, help string, v any) {
		head(name, typ, help)
		fmt.Fprintf(w, "%s %v\n", name, v)
	}
	// lm writes one metric with a fixed label name and a list of (value, count) pairs.
	type lv struct {
		val string
		n   int64
	}
	lm := func(name, typ, help, label string, rows ...lv) {
		head(name, typ, help)
		for _, r := range rows {
			fmt.Fprintf(w, "%s{%s=\"%s\"} %d\n", name, label, r.val, r.n)
		}
	}
	c, g := "counter", "gauge"
	set := s.Set
	head("wheal_build_info", g, "Driver version and Go version; the value is always 1.")
	fmt.Fprintf(w, "wheal_build_info{version=\"%s\",go_version=\"%s\"} 1\n", esc(s.Version), esc(runtime.Version()))
	m("wheal_start_time_seconds", g, "Unix time the driver started.", set.Start)
	stopping, left := 0, 0.0
	if at := set.StopAt.Load(); at != 0 {
		stopping, left = 1, max(0, time.Until(time.Unix(0, at)).Seconds())
	}
	m("wheal_shutting_down", g, "1 while a shutdown countdown runs.", stopping)
	m("wheal_shutdown_remaining_seconds", g, "Seconds left in the shutdown countdown, 0 when none runs.", left)
	m("wheal_connections", g, "Clients connected now.", set.Conns.Load())
	m("wheal_connections_total", c, "Clients that reached the game loop, including those valid_connect refused. Per-address limit refusals never reach it; see wheal_refused_connections_total.", set.ConnsTotal.Load())
	m("wheal_events_total", c, "Network events handled by the game loop.", set.Events.Load())
	m("wheal_events_queue_depth", g, "Network events waiting for the game loop.", set.EventsQueue.Load())
	m("wheal_events_queue_capacity", g, "How many network events may wait for the game loop.", set.EventsCap.Load())
	m("wheal_applies_total", c, "Lib applies run.", set.Applies.Load())
	m("wheal_apply_errors_total", c, "Lib applies that failed, for any reason.", set.ApplyErrors.Load())
	lm("wheal_apply_aborts_total", c, "Lib applies the runtime stopped, by reason; they are also in wheal_apply_errors_total.", "reason",
		lv{"timeout", set.AbortTimeout.Load()}, lv{"memory", set.AbortMemory.Load()}, lv{"heap", set.AbortHeap.Load()}, lv{"panic", set.AbortPanic.Load()})
	if s.Stats != nil {
		m("wheal_slow_applies_total", c, "Lib applies slower than -slow-apply.", s.Stats.Slow())
		head("wheal_apply_duration_seconds", "histogram", "How long lib applies took, all applies together.")
		s.Stats.Durations().Write(w, "wheal_apply_duration_seconds", "")
		snap := s.Stats.Snapshot()
		sort.Slice(snap, func(i, j int) bool { return snap[i].Key < snap[j].Key }) // stable series order between scrapes
		head("wheal_apply_seconds_total", c, "Time spent in lib applies, by lib file and function.")
		for _, e := range snap {
			fmt.Fprintf(w, "wheal_apply_seconds_total{apply=\"%s\"} %g\n", esc(e.Key), e.Total.Seconds())
		}
		head("wheal_apply_calls_total", c, "Lib applies run, by lib file and function.")
		for _, e := range snap {
			fmt.Fprintf(w, "wheal_apply_calls_total{apply=\"%s\"} %d\n", esc(e.Key), e.Count)
		}
	}
	if s.Store != nil {
		m("wheal_save_queue_depth", g, "Store jobs waiting.", s.Store.Depth())
		m("wheal_save_failures_total", c, "Saves that failed in the database; the data was lost.", s.Store.Failed())
		m("wheal_load_failures_total", c, "Loads and lists that failed in the database, not counting missing keys.", s.Store.LoadFailed())
		m("wheal_store_busy_total", c, "Store calls refused because the queue was full.", s.Store.Busy())
		head("wheal_store_duration_seconds", "histogram", "How long database calls took, by operation.")
		for _, op := range []store.Op{store.OpSave, store.OpLoad, store.OpList} {
			s.Store.Durations(op).Write(w, "wheal_store_duration_seconds", `op="`+op.String()+`"`)
		}
	}
	m("wheal_work_busy_total", c, "Work calls refused because the pool queue was full.", set.WorkBusy.Load())
	m("wheal_http_requests_total", c, "Outbound http_request calls that ran.", set.HTTPCalls.Load())
	m("wheal_http_denied_total", c, "Outbound http_request calls refused by the host or address policy.", set.HTTPDenied.Load())
	m("wheal_http_failures_total", c, "Outbound http_request calls that ended in an error, denied ones included.", set.HTTPFailed.Load())
	m("wheal_http_in_flight", g, "Outbound http_request calls being made now.", set.HTTPInFlight.Load())
	lm("wheal_http_rejected_total", c, "Outbound http_request calls refused by the driver's own limits, by reason.", "reason",
		lv{"rate", set.HTTPRejectRate.Load()}, lv{"concurrency", set.HTTPRejectConc.Load()}, lv{"queue", set.HTTPRejectQ.Load()})
	head("wheal_http_request_duration_seconds", "histogram", "How long outbound http_request calls took, denied and failed ones included.")
	set.HTTPDur.Write(w, "wheal_http_request_duration_seconds", "")
	m("wheal_flood_disconnects_total", c, "Clients disconnected for flooding.", set.FloodDrops.Load())
	m("wheal_idle_disconnects_total", c, "Clients disconnected for being idle.", set.IdleKicks.Load())
	m("wheal_slow_client_disconnects_total", c, "Clients dropped because their output buffer was full.", set.SlowDrops.Load())
	lm("wheal_refused_connections_total", c, "Clients refused, by reason: ban is valid_connect, per_ip_limit is -max-conn-per-ip.", "reason",
		lv{"ban", set.BanRefusals.Load()}, lv{"per_ip_limit", set.PerIPRefusals.Load()})
	m("wheal_mccp_connections_total", c, "MCCP2 compressed sessions started.", set.MCCPStarts.Load())
	lm("wheal_output_bytes_total", c, "Bytes written to client sockets; compressed=\"true\" is what left the socket inside MCCP2 streams.", "compressed",
		lv{"false", set.OutPlain.Load()}, lv{"true", set.OutZlib.Load()})
	m("wheal_mccp_uncompressed_bytes_total", c, "Bytes fed to MCCP2 streams before compression; divide by wheal_output_bytes_total{compressed=\"true\"} for the ratio.", set.OutZlibRaw.Load())
	m("wheal_input_bytes_total", c, "Bytes read from client sockets.", set.InBytes.Load())
	m("wheal_mssp_requests_total", c, "MSSP requests answered.", set.MSSPRequests.Load())
	head("wheal_gmcp_messages_total", c, "GMCP messages by direction and outcome. In, dropped: bad package name or body. Out, dropped: the client did not ask for the package, or was dropped.")
	for _, r := range []struct {
		dir, out string
		n        int64
	}{{"in", "delivered", set.GMCPInOK.Load()}, {"in", "dropped", set.GMCPInDropped.Load()}, {"out", "delivered", set.GMCPOutOK.Load()}, {"out", "dropped", set.GMCPOutDrop.Load()}} {
		fmt.Fprintf(w, "wheal_gmcp_messages_total{direction=\"%s\",outcome=\"%s\"} %d\n", r.dir, r.out, r.n)
	}
	m("wheal_call_outs_pending", g, "Pending call_outs.", set.CallOuts.Load())
	lm("wheal_log_messages_total", c, "Log records at WARN and at ERROR or above.", "level",
		lv{"warn", set.LogWarn.Load()}, lv{"error", set.LogError.Load()})
	if s.Tracker != nil {
		m("wheal_tracker_dropped_total", c, "Error reports dropped because the tracker queue was full.", s.Tracker.Dropped())
		m("wheal_tracker_failed_total", c, "Error reports the tracker could not be sent.", s.Tracker.Failed())
	}
	var ms runtime.MemStats
	runtime.ReadMemStats(&ms)
	m("wheal_heap_bytes", g, "Go heap in use.", ms.HeapAlloc)
	if s.HeapLimit > 0 {
		m("wheal_heap_limit_bytes", g, "The -heap setting in bytes; wheal_heap_bytes over this is heap pressure.", s.HeapLimit)
	}
	m("wheal_goroutines", g, "Goroutines now; a number that only climbs is a leak.", runtime.NumGoroutine())
	m("wheal_gc_pause_seconds_total", c, "Time the Go collector paused the program.", float64(ms.PauseTotalNs)/1e9)
	_, age := s.Healthy(time.Now())
	m("wheal_loop_heartbeat_age_seconds", g, "Seconds since the last heartbeat tick; normally 0 up to the tick period (-heartbeat, 2s), so it measures staleness, not loop latency.", age.Seconds())
}

// Handler serves /metrics, /healthz (liveness) and /readyz (readiness).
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
	mux.HandleFunc("GET /readyz", func(w http.ResponseWriter, _ *http.Request) {
		if ok, why := s.Ready(); !ok {
			w.WriteHeader(http.StatusServiceUnavailable)
			fmt.Fprintln(w, "not ready: "+why)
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
